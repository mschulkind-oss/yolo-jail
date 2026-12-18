package packdecl

// isolatedhome.go is the top-level `isolated_home` declaration: a pack's statement of the
// home-relative directory to isolate when a caller opts into a named bucket via YOLO_AGENT_HOME,
// which entries inside that directory stay symlinked to the live jail home (credentials/settings),
// which paths elsewhere in $HOME stay symlinked (e.g. .gemini/config), and which subdirectories
// inside the isolated directory are created as writable local directories.

import (
	"fmt"
	"path"
	"strings"
)

// IsolatedHome declares how a pack's program home is isolated into a named bucket under
// $YOLO_DURABLE_DIR/agent-homes/<bucket>/.
type IsolatedHome struct {
	// Dir is the home-relative directory to isolate (for example ".gemini/antigravity-cli").
	// Required; must be relative and at or under one of this pack's `state` dirs.
	Dir string `json:"dir"`
	// Shared are relative entries inside Dir symlinked to the real jail home's Dir
	// (credentials, settings, MCP config). Optional; must not be `*.lock`.
	Shared []string `json:"shared,omitempty"`
	// SharedHome are relative entries elsewhere in $HOME symlinked to the real jail home
	// (for example ".gemini/config"). Optional; must not overlap Dir or be `*.lock`.
	SharedHome []string `json:"shared_home,omitempty"`
	// LocalDirs are relative subdirectories inside Dir created as writable local directories
	// in the isolated bucket (for example "brain", "conversations"). Optional.
	LocalDirs []string `json:"local_dirs,omitempty"`
}

// IsolatedHome returns a defensive copy of the pack's `isolated_home` declaration, or nil.
func (m *Manifest) IsolatedHome() *IsolatedHome {
	if m.IsolatedHomeDecl == nil {
		return nil
	}
	cp := &IsolatedHome{
		Dir: m.IsolatedHomeDecl.Dir,
	}
	if len(m.IsolatedHomeDecl.Shared) > 0 {
		cp.Shared = append([]string(nil), m.IsolatedHomeDecl.Shared...)
	}
	if len(m.IsolatedHomeDecl.SharedHome) > 0 {
		cp.SharedHome = append([]string(nil), m.IsolatedHomeDecl.SharedHome...)
	}
	if len(m.IsolatedHomeDecl.LocalDirs) > 0 {
		cp.LocalDirs = append([]string(nil), m.IsolatedHomeDecl.LocalDirs...)
	}
	return cp
}

func (m *Manifest) validateIsolatedHome() []string {
	h := m.IsolatedHomeDecl
	if h == nil {
		return nil
	}
	var problems []string
	var stateDirs []string
	for _, c := range m.Contributions() {
		if c.Kind == KindState && c.At != "" {
			stateDirs = append(stateDirs, strings.TrimSuffix(c.At, "/"))
		}
	}
	const label = "isolated_home"
	dir := strings.TrimSuffix(path.Clean(h.Dir), "/")
	if strings.TrimSpace(h.Dir) == "" {
		problems = append(problems, label+".dir: is required — the home-relative directory to isolate")
		dir = ""
	} else {
		before := len(problems)
		problems = appendPathProblems(problems, label+".dir", strings.TrimSuffix(h.Dir, "/"))
		if len(problems) == before && !atOrUnderAny(dir, stateDirs) {
			problems = append(problems, fmt.Sprintf("%s.dir: %q is not under or equal to one of this pack's state dirs %v",
				label, dir, stateDirs))
		}
	}
	sharedSet := make(map[string]bool, len(h.Shared))
	for i, s := range h.Shared {
		field := fmt.Sprintf("%s.shared[%d]", label, i)
		clean := strings.TrimSuffix(s, "/")
		if clean == "" || clean == "." {
			problems = append(problems, fmt.Sprintf("%s: %q must be a non-empty relative path", field, s))
			continue
		}
		problems = appendPathProblems(problems, field, clean)
		if strings.HasSuffix(clean, ".lock") {
			problems = append(problems, fmt.Sprintf("%s: %q is a lock file and cannot be shared across homes", field, s))
		}
		sharedSet[path.Clean(clean)] = true
	}
	for i, s := range h.SharedHome {
		field := fmt.Sprintf("%s.shared_home[%d]", label, i)
		clean := strings.TrimSuffix(s, "/")
		if clean == "" || clean == "." {
			problems = append(problems, fmt.Sprintf("%s: %q must be a non-empty relative path", field, s))
			continue
		}
		before := len(problems)
		problems = appendPathProblems(problems, field, clean)
		if strings.HasSuffix(clean, ".lock") {
			problems = append(problems, fmt.Sprintf("%s: %q is a lock file and cannot be shared across homes", field, s))
		}
		if len(problems) == before && dir != "" {
			norm := path.Clean(clean)
			if norm == dir || strings.HasPrefix(norm, dir+"/") {
				problems = append(problems, fmt.Sprintf("%s: %q overlaps isolated_home.dir %q (use shared instead)", field, s, dir))
			}
		}
	}
	for i, d := range h.LocalDirs {
		field := fmt.Sprintf("%s.local_dirs[%d]", label, i)
		clean := strings.TrimSuffix(d, "/")
		if clean == "" || clean == "." {
			problems = append(problems, fmt.Sprintf("%s: %q must be a non-empty relative path", field, d))
			continue
		}
		problems = appendPathProblems(problems, field, clean)
		if sharedSet[path.Clean(clean)] {
			problems = append(problems, fmt.Sprintf("%s: %q collides with isolated_home.shared", field, d))
		}
	}
	return problems
}
