package packdecl

import (
	"fmt"
	"path"
	"strings"
)

// hostViewProblems validates the optional `host_view` table on a `[[hook]]` contribution
// (docs/design/universal-login-sharing.md §4.1, ULS-D1).
func hostViewProblems(label string, c Contribution) []string {
	if c.HostView == nil {
		return nil
	}
	if c.Hook != "shared_credentials" {
		return []string{fmt.Sprintf(
			"%s: host_view is only valid on a %q hook (got %q)",
			label, "shared_credentials", c.Hook)}
	}
	var problems []string
	switch c.HostView.Mode {
	case HostViewModeSessionHome:
		if strings.TrimSpace(c.HostView.Env) != "" {
			problems = append(problems, fmt.Sprintf(
				"%s: host_view.env is not allowed when host_view.mode is %q",
				label, HostViewModeSessionHome))
		}
	case HostViewModeEnv:
		env := c.HostView.Env
		if env == "" {
			problems = append(problems, fmt.Sprintf(
				"%s: host_view.env is required when host_view.mode is %q",
				label, HostViewModeEnv))
		} else if !isValidEnvVarName(env) {
			problems = append(problems, fmt.Sprintf(
				"%s: host_view.env %q is not a valid environment variable name",
				label, env))
		}
	default:
		problems = append(problems, fmt.Sprintf(
			"%s: host_view.mode must be %q or %q (got %q)",
			label, HostViewModeSessionHome, HostViewModeEnv, c.HostView.Mode))
	}
	return problems
}

// validateHookHostViews checks manifest-wide invariants on `host_view` declarations:
//   - a `mode = "session_home"` declaration must match one of the pack's declared `session_homes`
//     whose `dir` is the parent directory of `from`;
//   - no two `shared_credentials` hooks in the same pack may claim the same host_view target
//     (same `env` for `mode = "env"`, or same `from` for `mode = "session_home"`).
func (m *Manifest) validateHookHostViews() []string {
	var problems []string
	sessionHomeDirs := map[string]bool{}
	for _, sh := range m.SessionHomes() {
		d := cleanSlashRel(sh.Dir)
		if d != "" {
			sessionHomeDirs[d] = true
		}
	}
	seenEnv := map[string]int{}
	seenFrom := map[string]int{}
	for i, c := range m.Contributes {
		if c.Kind != KindHook || c.Hook != "shared_credentials" || c.HostView == nil {
			continue
		}
		label := fmt.Sprintf("contributes[%d]", i)
		switch c.HostView.Mode {
		case HostViewModeSessionHome:
			fromClean := cleanSlashRel(c.From)
			if fromClean != "" {
				parent := path.Dir(fromClean)
				if !sessionHomeDirs[parent] {
					problems = append(problems, fmt.Sprintf(
						"%s: host_view.mode %q requires a session_homes declaration for %q (parent of %q)",
						label, HostViewModeSessionHome, parent, c.From))
				}
				if prev, dup := seenFrom[fromClean]; dup {
					problems = append(problems, fmt.Sprintf(
						"%s: duplicate host_view session_home target %q (already declared at contributes[%d])",
						label, fromClean, prev))
				} else {
					seenFrom[fromClean] = i
				}
			}
		case HostViewModeEnv:
			if c.HostView.Env != "" {
				if prev, dup := seenEnv[c.HostView.Env]; dup {
					problems = append(problems, fmt.Sprintf(
						"%s: duplicate host_view env target %q (already declared at contributes[%d])",
						label, c.HostView.Env, prev))
				} else {
					seenEnv[c.HostView.Env] = i
				}
			}
		}
	}
	return problems
}

func cleanSlashRel(p string) string {
	p = strings.TrimSpace(p)
	p = strings.TrimPrefix(p, "./")
	p = strings.TrimSuffix(p, "/")
	if p == "" || p == "." {
		return ""
	}
	return path.Clean(p)
}

func isValidEnvVarName(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if i == 0 {
			if !((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || c == '_') {
				return false
			}
		} else {
			if !((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_') {
				return false
			}
		}
	}
	return true
}
