package packdecl

// sessionpaths.go is the `session_paths` declaration (docs/design/unified-workspace-home.md §11,
// docs/design/unified-workspace-home-plan.md UHP-D33): a pack's statement of which children of one
// of its workspace state directories are SESSIONS, the only paths a workspace set shares. A set
// shares sessions and not plugins or settings (UH-D12), so the list is the pack's, the one place a
// list is needed. A launch that is a member of a set composes these paths to the set's store
// instead of to the workspace's unified home.
//
// It is a TOP-LEVEL key for the reason `per_setup_state` is (persetupstate.go): an older reader
// ignores it and shares nothing across a set.
//
//	session_paths = [{ dir = ".tool", paths = ["projects", "history.jsonl"] }]

import "fmt"

// SessionPaths is one declaration: paths beneath one state directory.
type SessionPaths struct {
	// Dir is a state directory of this pack, spelled exactly as its `state` contribution's `at`.
	Dir string `json:"dir"`
	// Paths are the session children, each Dir-relative and exact (the same rules as
	// `per_setup_state` paths).
	Paths []string `json:"paths"`
}

// SessionPaths returns the pack's declarations in declaration order, copied. THE accessor.
func (m *Manifest) SessionPaths() []SessionPaths {
	if len(m.SessionPathsDecls) == 0 {
		return nil
	}
	out := make([]SessionPaths, len(m.SessionPathsDecls))
	for i, d := range m.SessionPathsDecls {
		out[i] = SessionPaths{Dir: d.Dir, Paths: append([]string(nil), d.Paths...)}
	}
	return out
}

func (m *Manifest) validateSessionPaths() []string {
	var problems []string
	var stateDirs []string
	for _, c := range m.Contributions() {
		if c.Kind == KindState && c.At != "" {
			stateDirs = append(stateDirs, trimSlash(c.At))
		}
	}
	seen := map[string]bool{}
	for i, d := range m.SessionPathsDecls {
		label := fmt.Sprintf("session_paths[%d]", i)
		dir := trimSlash(d.Dir)
		switch {
		case dir == "":
			problems = append(problems, label+".dir: is required — the state directory the paths are in, home-relative")
		case !containsString(stateDirs, dir):
			problems = append(problems, fmt.Sprintf("%s.dir: %q is not one of this pack's state dirs %v — "+
				"declare the `state` contribution that holds it", label, dir, stateDirs))
		case seen[dir]:
			problems = append(problems, fmt.Sprintf("%s.dir: %q is declared twice — list every path in one declaration", label, dir))
		}
		seen[dir] = true
		if len(d.Paths) == 0 {
			problems = append(problems, label+".paths: is required — name at least one path, or declare nothing")
		}
		for j, p := range d.Paths {
			if why := PerSetupStatePathProblem(p); why != "" {
				problems = append(problems, fmt.Sprintf("%s.paths[%d]: %q %s", label, j, p, why))
			}
		}
	}
	return problems
}

func trimSlash(s string) string {
	for len(s) > 0 && s[len(s)-1] == '/' {
		s = s[:len(s)-1]
	}
	return s
}
