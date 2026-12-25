package packdecl

// worktreeroots.go is `worktree_roots`: a pack-wide declaration of the workspace-relative
// directories where this pack's tools create git worktrees, and the single-segment glob that
// names those worktrees' directories beneath each root (docs/design/pack-worktree-visibility-and-pruning.md
// PW-D1). Core storage commands read it instead of hardcoding any agent's paths.
//
// PACK-WIDE, like workspace_mcp_sources: a top-level key, so an older reader ignores it instead
// of dropping a program contribution.

import (
	"fmt"
	"path/filepath"
	"strings"
)

// WorktreeRoot declares one directory a pack's tool creates git worktrees in. Path names the
// directory (workspace-relative, POSIX separators) that holds the worktrees; Pattern is the
// single-segment glob matching their immediate child directory names; Label is an optional
// human-readable description for `yolo stores` output.
type WorktreeRoot struct {
	Path    string `json:"path"`
	Pattern string `json:"pattern"`
	Label   string `json:"label,omitempty"`
}

// WorktreeRoots returns the pack's worktree-root declarations in declaration order, copied so a
// consumer cannot reach back into the manifest.
func (m *Manifest) WorktreeRoots() []WorktreeRoot {
	if len(m.WorktreeRootDecls) == 0 {
		return nil
	}
	return append([]WorktreeRoot(nil), m.WorktreeRootDecls...)
}

// validateWorktreeRoots reports every structural problem with `worktree_roots`: each path is a
// safe workspace-relative directory outside git and yolo's own state, each pattern is one
// non-wildcard-only path segment glob, and no (path, pattern) pair is declared twice.
func (m *Manifest) validateWorktreeRoots() []string {
	var problems []string
	seen := map[[2]string]int{}
	for i, r := range m.WorktreeRootDecls {
		label := fmt.Sprintf("worktree_roots[%d]", i)
		problems = append(problems, validateWorktreeRootPath(label+".path", r.Path)...)
		problems = append(problems, validateWorktreeRootPattern(label+".pattern", r.Pattern)...)
		key := [2]string{r.Path, r.Pattern}
		if first, dup := seen[key]; dup {
			problems = append(problems, fmt.Sprintf("%s: duplicates worktree_roots[%d] (path %q, pattern %q)", label, first, r.Path, r.Pattern))
		} else {
			seen[key] = i
		}
	}
	return problems
}

// validateWorktreeRootPath names every reason a worktree-root path is unsafe. A valid path is
// relative, uses "/" only, has no ".." segment, is not "." , and is not inside .git or .yolo.
func validateWorktreeRootPath(field, p string) []string {
	switch {
	case p == "":
		return []string{field + ": is required — give a workspace-relative directory (e.g. \".claude/worktrees\")"}
	case strings.HasPrefix(p, "/"):
		return []string{fmt.Sprintf("%s: must be relative, not absolute (%q)", field, p)}
	case hasWindowsDrive(p):
		return []string{fmt.Sprintf("%s: must be relative, not a drive path (%q)", field, p)}
	case strings.Contains(p, `\`):
		return []string{fmt.Sprintf("%s: %q must be a POSIX path using \"/\" separators", field, p)}
	case p == ".":
		return []string{field + `: must not be "." — name the directory that holds the worktrees`}
	}
	segments := strings.Split(p, "/")
	for _, seg := range segments {
		if seg == ".." {
			return []string{fmt.Sprintf("%s: must not contain \"..\" (%q)", field, p)}
		}
	}
	switch segments[0] {
	case ".git":
		return []string{fmt.Sprintf("%s: must not be .git or beneath it (%q); git internals are not a worktree root", field, p)}
	case ".yolo":
		return []string{fmt.Sprintf("%s: must not be .yolo or beneath it (%q); yolo's durable state is not a worktree root", field, p)}
	}
	return nil
}

// validateWorktreeRootPattern names every reason a worktree-root pattern is unusable: it must be
// one path segment, not a reserved name, not a bare wildcard that would sweep every directory
// under a shared root, and valid filepath.Match syntax.
func validateWorktreeRootPattern(field, pat string) []string {
	switch {
	case pat == "":
		return []string{field + ": is required — give a single-segment glob (e.g. \"agent-*\")"}
	case strings.ContainsAny(pat, `/\`):
		return []string{fmt.Sprintf("%s: %q must be a single path segment", field, pat)}
	case pat == ".":
		return []string{field + `: must not be "."`}
	case pat == "..":
		return []string{field + `: must not be ".."`}
	case pat == "*":
		return []string{field + `: must not be a bare "*" — it would match every directory under the root; add a literal prefix (e.g. "agent-*")`}
	}
	if _, err := filepath.Match(pat, ""); err != nil {
		return []string{fmt.Sprintf("%s: %q is not a valid glob (%v)", field, pat, err)}
	}
	return nil
}

// hasWindowsDrive reports a leading drive designator such as "C:" or "C:/", which is absolute
// on Windows even though it does not begin with "/".
func hasWindowsDrive(p string) bool {
	if len(p) < 2 || p[1] != ':' {
		return false
	}
	c := p[0]
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}
