package paths

// worktreegit.go discovers whether a workspace is a linked git worktree whose common
// .git directory lies outside the workspace, and checks the credential boundary and
// container-path collision rules for mounting it (docs/reference/herdr-integration.md#linked-git-worktrees,
// HR-D12).
//
// Pure vs. effectful split:
//   - ParseGitFileDir, ResolveWorktreeCommonDir, PathWithin, and
//     ContainerPathCollidesReserved are pure functions over paths and file bytes.
//   - DiscoverLinkedWorktreeGit reads `<workspace>/.git`, `<gitdir>/commondir`, and
//     optionally `<gitdir>/gitdir` without following symlinks on the metadata files,
//     resolves the common directory, and checks WritableSourceScopeBreach.

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
)

// maxGitMetaFileBytes bounds reads of `.git`, `commondir`, and `gitdir` files so a
// hostile or corrupt file cannot exhaust host memory.
const maxGitMetaFileBytes = 8192

// reservedContainerPaths are the container paths that a second-bind checkout mount at its
// host path must never collide with (HR-D12). A host path collides if it equals, sits
// inside, or contains any of these paths.
var reservedContainerPaths = []string{
	"/workspace",
	"/home/agent",
	"/opt/yolo-jail",
	"/run",
	"/tmp",
	"/etc",
	"/usr",
	"/bin",
	"/sbin",
	"/lib",
	"/lib64",
	"/var",
	"/proc",
	"/sys",
	"/dev",
}

// LinkedWorktreeGit describes a linked git worktree whose common .git directory sits
// outside the workspace.
type LinkedWorktreeGit struct {
	// CommonDir is the symlink-resolved absolute host path to the main repository's
	// common .git directory (for example /home/u/code/repo/.git).
	CommonDir string
	// GitDir is the symlink-resolved absolute host path to this worktree's own gitdir
	// (for example /home/u/code/repo/.git/worktrees/slug).
	GitDir string
	// CheckoutHostPath is the host path recorded for this worktree checkout (derived
	// from `<gitdir>/gitdir` when it resolves to the workspace, else the resolved
	// workspace path). Used for the second-bind guard against `git worktree prune`.
	CheckoutHostPath string
	// ScopeBreach is non-nil when CommonDir breaches the credential boundary
	// (WritableSourceScopeBreach). Callers must refuse the extra mount/allowance and
	// emit the actionable warning instead.
	ScopeBreach *ScopeBreach
}

// ParseGitFileDir parses a git `.git` file (`gitdir: <path>`) and returns the cleaned
// absolute path to the gitdir, resolving relative paths against workspace.
func ParseGitFileDir(content []byte, workspace string) (string, bool) {
	line := firstLine(content)
	// git's read_gitfile_gently matches the exact lowercase "gitdir:" prefix.
	rest, ok := strings.CutPrefix(line, "gitdir:")
	if !ok {
		return "", false
	}
	target := strings.TrimSpace(rest)
	if target == "" || strings.ContainsRune(target, 0) {
		return "", false
	}
	if !filepath.IsAbs(target) {
		if workspace == "" {
			return "", false
		}
		target = filepath.Join(workspace, target)
	}
	return filepath.Clean(target), true
}

// ResolveWorktreeCommonDir resolves the contents of `<gitdir>/commondir` against gitDir.
func ResolveWorktreeCommonDir(gitDir string, content []byte) (string, bool) {
	target := strings.TrimSpace(firstLine(content))
	if target == "" || strings.ContainsRune(target, 0) {
		return "", false
	}
	if !filepath.IsAbs(target) {
		if gitDir == "" {
			return "", false
		}
		target = filepath.Join(gitDir, target)
	}
	return filepath.Clean(target), true
}

// PathWithin reports whether child is equal to parent or strictly inside parent.
// Both paths are cleaned before comparison.
func PathWithin(parent, child string) bool {
	p := filepath.Clean(parent)
	c := filepath.Clean(child)
	if p == c {
		return true
	}
	rel, err := filepath.Rel(p, c)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// ContainerPathCollidesReserved reports whether hostPath cannot be bind-mounted at its
// own host path inside a container without colliding with a reserved container path
// (HR-D12). A non-absolute path, `/`, any path equal to or inside a reserved path, or any
// path that contains a reserved path collides.
func ContainerPathCollidesReserved(hostPath string) bool {
	if hostPath == "" || !filepath.IsAbs(hostPath) {
		return true
	}
	clean := filepath.Clean(hostPath)
	if clean == "/" {
		return true
	}
	for _, reserved := range reservedContainerPaths {
		if PathWithin(reserved, clean) || PathWithin(clean, reserved) {
			return true
		}
	}
	return false
}

// DiscoverLinkedWorktreeGit inspects workspace to determine whether it is a linked git
// worktree whose common .git directory lives outside the workspace. Returns nil when
// workspace is not a linked worktree, when its common .git directory is already inside
// workspace, or when any metadata file is missing, non-regular, or unreadable.
func DiscoverLinkedWorktreeGit(workspace string) *LinkedWorktreeGit {
	if workspace == "" {
		return nil
	}
	ws := resolveScopePath(workspace)
	dotGit := filepath.Join(ws, ".git")
	gitFileBytes, ok := readSmallRegularFile(dotGit)
	if !ok {
		return nil
	}
	gitDirRaw, ok := ParseGitFileDir(gitFileBytes, ws)
	if !ok {
		return nil
	}
	gitDir := resolveScopePath(gitDirRaw)
	if fi, err := os.Stat(gitDir); err != nil || !fi.IsDir() {
		return nil
	}

	commonDirBytes, ok := readSmallRegularFile(filepath.Join(gitDir, "commondir"))
	if !ok {
		return nil
	}
	commonDirRaw, ok := ResolveWorktreeCommonDir(gitDir, commonDirBytes)
	if !ok {
		return nil
	}
	commonDir := resolveScopePath(commonDirRaw)
	if fi, err := os.Stat(commonDir); err != nil || !fi.IsDir() {
		return nil
	}
	if PathWithin(ws, commonDir) {
		return nil
	}

	// Prefer the exact host path recorded in `<gitdir>/gitdir` when it resolves to ws,
	// so `git worktree prune` sees the exact spelling git checks.
	checkoutPath := ws
	if gitdirBackBytes, ok := readSmallRegularFile(filepath.Join(gitDir, "gitdir")); ok {
		recorded := strings.TrimSpace(firstLine(gitdirBackBytes))
		if recorded != "" && filepath.IsAbs(recorded) {
			recordedDir := filepath.Clean(filepath.Dir(recorded))
			if resolveScopePath(recordedDir) == ws {
				checkoutPath = recordedDir
			}
		}
	}

	return &LinkedWorktreeGit{
		CommonDir:        commonDir,
		GitDir:           gitDir,
		CheckoutHostPath: checkoutPath,
		ScopeBreach:      WritableSourceScopeBreach(commonDir),
	}
}

func firstLine(b []byte) string {
	if idx := bytes.IndexByte(b, '\n'); idx >= 0 {
		b = b[:idx]
	}
	return strings.TrimRight(string(b), "\r")
}

// readSmallRegularFile reads a non-symlink regular file up to maxGitMetaFileBytes.
func readSmallRegularFile(path string) ([]byte, bool) {
	fi, err := os.Lstat(path)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > maxGitMetaFileBytes {
		return nil, false
	}
	data, err := os.ReadFile(path)
	if err != nil || len(data) > maxGitMetaFileBytes {
		return nil, false
	}
	return data, true
}
