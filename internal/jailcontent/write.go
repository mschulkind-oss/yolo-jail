package jailcontent

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/mschulkind-oss/yolo-jail/internal/jailcontent/builtinskills"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/provision"
)

// builtinSkillSet holds the rendered/loaded and prefixed built-in skill files once per
// PrepareSkills pass so multi-target staging does not re-render templates or re-walk the
// embedded FS for every destination.
type builtinSkillSet struct {
	files     map[string][]byte
	prefix    string
	mechanics string
	bareOf    map[string]string
	names     []string
}

func prepareBuiltinSkillSet(facts *FactSheet, preserveMechanics bool) (*builtinSkillSet, error) {
	var files map[string][]byte
	if facts != nil {
		var err error
		files, err = renderBuiltinSkillFiles(*facts)
		if err != nil {
			return nil, err
		}
	} else {
		files = map[string][]byte{}
		if err := fs.WalkDir(builtinskills.FS, ".", func(p string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil || d.IsDir() || p == "." || strings.HasPrefix(p, "templates/") {
				return walkErr
			}
			data, err := builtinskills.FS.ReadFile(p)
			if err == nil {
				files[p] = data
			}
			return err
		}); err != nil {
			return nil, err
		}
	}
	// Under the user's shipped_skill_prefix each skill is delivered as `<prefix>-<skill>`
	// (shippedprefix.go). A pack's skill overrides a built-in one by either name, as on main; yolo's
	// rendered mechanics overrides the pack's skill at the name it is delivered under.
	prefix := shippedSkillPrefix()
	files = PrefixBuiltinSkillFiles(files, prefix)
	mechanics := BuiltinSkillName(prefix, mechanicsSkill)
	bareOf := map[string]string{}
	for _, name := range builtinSkillBareNames {
		bareOf[BuiltinSkillName(prefix, name)] = name
	}
	return &builtinSkillSet{
		files:     files,
		prefix:    prefix,
		mechanics: mechanics,
		bareOf:    bareOf,
		names:     builtinSkillNamesWithPrefix(prefix, facts != nil, preserveMechanics),
	}, nil
}

// writeBuiltinSkills copies the embedded built-in skill trees into dst, the private scratch
// tree a destination's skills are composed in (prepareSkillTarget), which then syncs the result
// into the bound staging dir — every one except those whose top-level name is in taken, which a
// higher layer (a pack's skill of the same name, a reserved child) already holds.
func writeBuiltinSkills(dst string, taken map[string]string, facts *FactSheet, preserveMechanics bool) ([]string, error) {
	set, err := prepareBuiltinSkillSet(facts, preserveMechanics)
	if err != nil {
		return nil, err
	}
	return writeBuiltinSkillsFromSet(dst, taken, set, preserveMechanics)
}

func writeBuiltinSkillsFromSet(dst string, taken map[string]string, set *builtinSkillSet, preserveMechanics bool) ([]string, error) {
	files := set.files
	mechanics := set.mechanics
	bareOf := set.bareOf
	var overridden []string
	removedMechanics := false
	// yolo's mechanics wins at the name it is delivered under, so a pack's skill at its bare name
	// under a prefix is removed, never delivered beside it.
	if mechanics != mechanicsSkill && taken[mechanicsSkill] != "" && (preserveMechanics || hasTop(files, mechanics)) {
		if err := os.RemoveAll(filepath.Join(dst, mechanicsSkill)); err != nil {
			return nil, err
		}
		overridden = append(overridden, mechanicsSkill)
	}
	for p, data := range files {
		top, _, _ := strings.Cut(p, "/")
		if preserveMechanics && top == mechanics {
			continue
		}
		if top != mechanics && (taken[top] != "" || (bareOf[top] != "" && taken[bareOf[top]] != "")) {
			continue
		}
		if top == mechanics && taken[top] != "" && !removedMechanics {
			if err := os.RemoveAll(filepath.Join(dst, top)); err != nil {
				return nil, err
			}
			removedMechanics = true
			overridden = append(overridden, top)
		}
		target := filepath.Join(dst, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return nil, err
		}
		if err := os.WriteFile(target, data, 0o644); err != nil {
			return nil, err
		}
	}
	return overridden, nil
}

// hasTop reports whether files holds an entry under the top-level directory top.
func hasTop(files map[string][]byte, top string) bool {
	for p := range files {
		if strings.HasPrefix(p, top+"/") {
			return true
		}
	}
	return false
}

// WriteBriefing writes content to path, truncating in place to preserve the
// inode a running jail's bind mount captured — EXCEPT when the file is
// multi-linked (st_nlink > 1, e.g. after a `yolo prune` hardlink-dedup), in
// which case it unlinks first so a fresh inode is allocated (breaking the link
// rather than clobbering every fused sibling).
//
// A briefing that already holds exactly this content is NOT rewritten. Every invocation writes
// every briefing, an attach to a running jail included, and a rewrite in place is a truncation
// the live agent can read between (docs/reference/pack-system.md#concurrent-launches-of-one-workspace):
// skipping the unchanged write is what makes an attach with an unchanged config invisible to
// the jail it attaches to. A changed briefing is still rewritten in place, since that is how the
// live bind sees it.
//
// changed reports whether the file was written. The comparison is against the bytes on disk, not
// a stored digest: a digest kept beside the file can go stale under a jail that holds the file
// writable, and a stale "unchanged" would skip the write that repairs it. A missing or unreadable
// file is written, which is the fail-closed direction.
func WriteBriefing(path, content string) (changed bool, err error) {
	if fi, err := os.Lstat(path); err == nil {
		st, ok := fi.Sys().(*syscall.Stat_t)
		if ok && st.Nlink > 1 {
			_ = os.Remove(path) // best-effort: ignore removal errors
		} else if fi.Mode().IsRegular() && fi.Size() == int64(len(content)) {
			if have, rerr := os.ReadFile(path); rerr == nil && string(have) == content {
				return false, nil
			}
		}
	}
	return true, os.WriteFile(path, []byte(content), 0o644)
}

// ReadProvisioningFailed reports whether the workspace's provisioning log exists and
// records a failure. A read error → false.
//
// THE PATH AND THE LITERAL BOTH COME FROM THE PRODUCER'S PACKAGE, and that is the point
// of importing it for two one-line values: this reader and the stage that writes the log
// run in different processes on different backends, so nothing but a shared definition
// can make them agree. Both used to be spelled out here, beside a second spelling in
// internal/cli/run — a rename on either side would have left the briefing reporting a
// failed provision as healthy, with every test green.
func ReadProvisioningFailed(workspace string) bool {
	data, err := os.ReadFile(provision.StartupLog(workspace))
	if err != nil {
		return false
	}
	return containsSub(string(data), provision.FailedMarker)
}

func containsSub(haystack, needle string) bool {
	return len(needle) == 0 || indexOf(haystack, needle) >= 0
}

func indexOf(s, sub string) int {
	n, m := len(s), len(sub)
	for i := 0; i+m <= n; i++ {
		if s[i:i+m] == sub {
			return i
		}
	}
	return -1
}

// intString returns the base-10 string of v when v is an integer value (a
// jsonx-decoded int or a native Go int/int64) — used to classify a
// forward_host_ports entry.
func intString(v any) (string, bool) {
	if jsonx.IsInt(v) {
		n, _ := jsonx.AsInt(v)
		return strconv.FormatInt(n, 10), true
	}
	switch n := v.(type) {
	case int:
		return strconv.Itoa(n), true
	case int64:
		return strconv.FormatInt(n, 10), true
	}
	return "", false
}

// pyValue renders a resources map value as it appears in the briefing: strings
// verbatim; ints without ".0"; anything else via a plain format.
func pyValue(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	if s, ok := intString(v); ok {
		return s
	}
	return fmt.Sprintf("%v", v)
}
