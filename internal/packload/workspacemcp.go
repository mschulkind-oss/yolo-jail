package packload

import (
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/mschulkind-oss/yolo-jail/internal/json5"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonptr"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
)

const maxWorkspaceMCPFileBytes = 4 << 20

// WorkspaceMCPCollision is one name collision between the host-composed canonical
// `mcp_servers` table and a selected pack's declared `workspace_mcp_sources` file
// (docs/design/workspace-mcp-sources.md WM-D1).
type WorkspaceMCPCollision struct {
	Path   string
	Server string
}

// FindWorkspaceMCPCollisions returns every deduplicated (path, server) collision between active
// entries in composed and the workspace_mcp_sources declared by packs, sorted by Path then
// Server. Missing, symlinked, non-regular, or unparseable workspace files are skipped silently.
func FindWorkspaceMCPCollisions(workspaceRoot string, packs []*Pack, composed *jsonx.OrderedMap) []WorkspaceMCPCollision {
	if workspaceRoot == "" || composed == nil || composed.Len() == 0 {
		return nil
	}
	active := make(map[string]bool, composed.Len())
	for _, name := range composed.Keys() {
		if v, ok := composed.Get(name); ok && v != nil {
			active[name] = true
		}
	}
	if len(active) == 0 {
		return nil
	}

	keysByPath := make(map[string][]string)
	seenKeys := make(map[string]map[string]bool)
	for _, p := range packs {
		if p == nil || p.Decl == nil {
			continue
		}
		for _, src := range p.Decl.WorkspaceMCPSources() {
			set := seenKeys[src.Path]
			if set == nil {
				set = make(map[string]bool)
				seenKeys[src.Path] = set
			}
			for _, ptr := range src.Keys {
				if !set[ptr] {
					set[ptr] = true
					keysByPath[src.Path] = append(keysByPath[src.Path], ptr)
				}
			}
		}
	}
	if len(keysByPath) == 0 {
		return nil
	}

	paths := make([]string, 0, len(keysByPath))
	for p := range keysByPath {
		paths = append(paths, p)
	}
	sort.Strings(paths)

	var out []WorkspaceMCPCollision
	for _, relPath := range paths {
		data, ok := readWorkspaceRegularFile(workspaceRoot, relPath)
		if !ok {
			continue
		}
		doc, err := json5.Decode(data)
		if err != nil {
			continue
		}
		matched := make(map[string]bool)
		for _, ptr := range keysByPath[relPath] {
			obj := resolveJSONPointerObject(doc, ptr)
			if obj == nil {
				continue
			}
			for _, name := range obj.Keys() {
				if active[name] && !matched[name] {
					matched[name] = true
					out = append(out, WorkspaceMCPCollision{Path: relPath, Server: name})
				}
			}
		}
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].Path != out[j].Path {
			return out[i].Path < out[j].Path
		}
		return out[i].Server < out[j].Server
	})
	return out
}

// FormatWorkspaceMCPCollision formats one collision for the launch stream
// (docs/design/workspace-mcp-sources.md §4.3).
func FormatWorkspaceMCPCollision(c WorkspaceMCPCollision) string {
	return fmt.Sprintf(
		"mcp_servers.%s also declared in %s; the agent's own merge order applies (usually workspace wins).\n  yolo config set mcp_servers.%s off\n",
		c.Server, c.Path, c.Server,
	)
}

func resolveJSONPointerObject(doc any, ptr string) *jsonx.OrderedMap {
	tokens, err := jsonptr.Parse(ptr)
	if err != nil || len(tokens) == 0 {
		return nil
	}
	cur := doc
	for _, tok := range tokens {
		switch node := cur.(type) {
		case *jsonx.OrderedMap:
			v, ok := node.Get(tok)
			if !ok {
				return nil
			}
			cur = v
		case []any:
			idx, ok := parseRFC6901ArrayIndex(tok, len(node))
			if !ok {
				return nil
			}
			cur = node[idx]
		default:
			return nil
		}
	}
	obj, _ := cur.(*jsonx.OrderedMap)
	return obj
}

func parseRFC6901ArrayIndex(tok string, length int) (int, bool) {
	if tok == "" {
		return 0, false
	}
	if len(tok) > 1 && tok[0] == '0' {
		return 0, false
	}
	idx, err := strconv.Atoi(tok)
	if err != nil || idx < 0 || idx >= length {
		return 0, false
	}
	return idx, true
}

// readWorkspaceRegularFile reads relPath strictly inside workspaceRoot using a descriptor-relative
// O_NOFOLLOW walk so symlinks and special files inside the workspace are never followed or opened.
func readWorkspaceRegularFile(workspaceRoot, relPath string) ([]byte, bool) {
	if workspaceRoot == "" || relPath == "" {
		return nil, false
	}
	parts := strings.Split(relPath, "/")
	for _, seg := range parts {
		if seg == "" || seg == "." || seg == ".." {
			return nil, false
		}
	}

	const dirFlags = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_NONBLOCK | unix.O_CLOEXEC
	fd, err := unix.Open(workspaceRoot, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, false
	}
	defer func() {
		if fd >= 0 {
			_ = unix.Close(fd)
		}
	}()

	for _, seg := range parts[:len(parts)-1] {
		next, openErr := unix.Openat(fd, seg, dirFlags, 0)
		if openErr != nil {
			return nil, false
		}
		_ = unix.Close(fd)
		fd = next
	}

	leafName := parts[len(parts)-1]
	leaf, err := unix.Openat(fd, leafName, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, false
	}
	f := os.NewFile(uintptr(leaf), leafName)
	defer f.Close()

	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() < 0 || info.Size() > maxWorkspaceMCPFileBytes {
		return nil, false
	}
	data, err := io.ReadAll(io.LimitReader(f, maxWorkspaceMCPFileBytes+1))
	if err != nil || len(data) > maxWorkspaceMCPFileBytes {
		return nil, false
	}
	return data, true
}
