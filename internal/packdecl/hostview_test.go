package packdecl

import (
	"strings"
	"testing"
)

func TestHostViewValidSessionHomeAndEnvTOML(t *testing.T) {
	tomlSessionHome := `
name = "pi-like"
session_homes = [{ dir = ".tool/agent", env = "TOOL_DIR", shared = ["auth.json"] }]

[[state]]
at = ".tool"

[[state]]
at = ".tool-shared-creds"
scope = "machine"
because = "shared login"

[[hook]]
hook = "shared_credentials"
from = ".tool/agent/auth.json"
at = ".tool-shared-creds"
host_view = { mode = "session_home" }
`
	m, problems := DecodeTOML([]byte(tomlSessionHome))
	if len(problems) != 0 {
		t.Fatalf("unexpected problems: %v", problems)
	}
	hooks := m.HookContributions()
	if len(hooks) != 1 || hooks[0].HostView == nil || hooks[0].HostView.Mode != HostViewModeSessionHome {
		t.Fatalf("hooks = %+v, want HostView mode=session_home", hooks)
	}

	tomlEnv := `
name = "env-like"

[[state]]
at = ".tool-shared-creds"
scope = "machine"
because = "shared login"

[[hook]]
hook = "shared_credentials"
from = ".tool/auth.json"
at = ".tool-shared-creds"
host_view = { mode = "env", env = "TOOL_CRED_DIR" }
`
	m2, problems2 := DecodeTOML([]byte(tomlEnv))
	if len(problems2) != 0 {
		t.Fatalf("unexpected env problems: %v", problems2)
	}
	hooks2 := m2.HookContributions()
	if len(hooks2) != 1 || hooks2[0].HostView == nil || hooks2[0].HostView.Mode != HostViewModeEnv || hooks2[0].HostView.Env != "TOOL_CRED_DIR" {
		t.Fatalf("hooks2 = %+v, want HostView mode=env env=TOOL_CRED_DIR", hooks2)
	}
}

func TestHostViewValidationRejectsInvalidDeclarations(t *testing.T) {
	cases := []struct {
		name    string
		toml    string
		wantSub string
	}{
		{
			name: "host_view on non-shared_credentials hook",
			toml: `
name = "bad"
[[hook]]
hook = "per_jail_history"
from = ".tool/history.jsonl"
host_view = { mode = "env", env = "TOOL_DIR" }
`,
			wantSub: `host_view is only valid on a "shared_credentials" hook`,
		},
		{
			name: "invalid mode",
			toml: `
name = "bad"
[[state]]
at = ".s"
scope = "machine"
because = "creds"
[[hook]]
hook = "shared_credentials"
from = ".tool/auth.json"
at = ".s"
host_view = { mode = "symlink" }
`,
			wantSub: `host_view.mode must be`,
		},
		{
			name: "env mode missing env",
			toml: `
name = "bad"
[[state]]
at = ".s"
scope = "machine"
because = "creds"
[[hook]]
hook = "shared_credentials"
from = ".tool/auth.json"
at = ".s"
host_view = { mode = "env" }
`,
			wantSub: `host_view.env is required`,
		},
		{
			name: "env mode invalid var name",
			toml: `
name = "bad"
[[state]]
at = ".s"
scope = "machine"
because = "creds"
[[hook]]
hook = "shared_credentials"
from = ".tool/auth.json"
at = ".s"
host_view = { mode = "env", env = "123-BAD" }
`,
			wantSub: `not a valid environment variable name`,
		},
		{
			name: "session_home mode rejects env",
			toml: `
name = "bad"
session_homes = [{ dir = ".tool/agent", env = "TOOL_DIR", shared = ["auth.json"] }]
[[state]]
at = ".s"
scope = "machine"
because = "creds"
[[hook]]
hook = "shared_credentials"
from = ".tool/agent/auth.json"
at = ".s"
host_view = { mode = "session_home", env = "EXTRA" }
`,
			wantSub: `host_view.env is not allowed`,
		},
		{
			name: "session_home mode without matching session_homes",
			toml: `
name = "bad"
[[state]]
at = ".s"
scope = "machine"
because = "creds"
[[hook]]
hook = "shared_credentials"
from = ".tool/agent/auth.json"
at = ".s"
host_view = { mode = "session_home" }
`,
			wantSub: `requires a session_homes declaration`,
		},
		{
			name: "duplicate env target",
			toml: `
name = "bad"
[[state]]
at = ".s"
scope = "machine"
because = "creds"
[[hook]]
hook = "shared_credentials"
from = ".tool/a.json"
at = ".s"
host_view = { mode = "env", env = "SAME_VAR" }
[[hook]]
hook = "shared_credentials"
from = ".tool/b.json"
at = ".s"
host_view = { mode = "env", env = "SAME_VAR" }
`,
			wantSub: `duplicate host_view env target`,
		},
		{
			name: "duplicate session_home target",
			toml: `
name = "bad"
session_homes = [{ dir = ".tool/agent", env = "TOOL_DIR", shared = ["auth.json"] }]
[[state]]
at = ".s"
scope = "machine"
because = "creds"
[[hook]]
hook = "shared_credentials"
from = ".tool/agent/auth.json"
at = ".s"
host_view = { mode = "session_home" }
[[hook]]
hook = "shared_credentials"
from = ".tool/agent/auth.json"
at = ".s"
host_view = { mode = "session_home" }
`,
			wantSub: `duplicate host_view session_home target`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, problems := DecodeTOML([]byte(tc.toml))
			joined := strings.Join(problems, "\n")
			if !strings.Contains(joined, tc.wantSub) {
				t.Errorf("problems = %q, want substring %q", joined, tc.wantSub)
			}
		})
	}
}

func TestHostViewWorkspacePackRefusedThroughSharedCredentials(t *testing.T) {
	m := &Manifest{
		Name: "ws-cred",
		Contributes: []Contribution{{
			Kind:     KindHook,
			Hook:     "shared_credentials",
			From:     ".tool/auth.json",
			At:       ".tool-shared",
			HostView: &HostViewDecl{Mode: HostViewModeEnv, Env: "TOOL_CRED"},
		}},
	}
	refusals := CheckWorkspaceAdmission(m, nil)
	if len(refusals) == 0 {
		t.Fatal("expected workspace pack with shared_credentials + host_view to be refused")
	}
}
