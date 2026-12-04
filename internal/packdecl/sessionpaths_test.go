package packdecl

import (
	"reflect"
	"strings"
	"testing"
)

func TestSessionPathsDecodeFromJSONAndTOML(t *testing.T) {
	want := []SessionPaths{{Dir: ".tool", Paths: []string{"projects", "history.jsonl"}}}
	m, problems := Decode([]byte(`{"session_paths":[{"dir":".tool","paths":["projects","history.jsonl"]}],"contributes":[` + perSetupStateState + `]}`))
	if len(problems) != 0 {
		t.Fatal(problems)
	}
	if got := m.SessionPaths(); !reflect.DeepEqual(got, want) {
		t.Fatalf("SessionPaths() = %+v, want %+v", got, want)
	}
	got := m.SessionPaths()
	got[0].Paths[0] = "x"
	if m.SessionPaths()[0].Paths[0] != "projects" {
		t.Error("SessionPaths() aliases the manifest")
	}
	tm, problems := DecodeTOML([]byte(`name = "s"
session_paths = [{ dir = ".tool", paths = ["projects", "history.jsonl"] }]

[[state]]
at = ".tool"
`))
	if len(problems) != 0 {
		t.Fatal(problems)
	}
	if got := tm.SessionPaths(); !reflect.DeepEqual(got, want) {
		t.Fatalf("TOML SessionPaths() = %+v, want %+v", got, want)
	}
}

func TestSessionPathsRefuseBadDecls(t *testing.T) {
	for _, c := range []struct{ name, decls, want string }{
		{"dotdot", `[{"dir":".tool","paths":["a/../x"]}]`, `session_paths[0].paths[0]: "a/../x"`},
		{"glob", `[{"dir":".tool","paths":["*.db"]}]`, `session_paths[0].paths[0]`},
		{"no paths", `[{"dir":".tool"}]`, `session_paths[0].paths: is required`},
		{"no dir", `[{"paths":["a"]}]`, `session_paths[0].dir: is required`},
		{"not a state dir", `[{"dir":".other","paths":["a"]}]`, `session_paths[0].dir: ".other" is not one of`},
		{"duplicate", `[{"dir":".tool","paths":["a"]},{"dir":".tool","paths":["b"]}]`, `session_paths[1].dir: ".tool" is declared twice`},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, problems := Decode([]byte(`{"session_paths":` + c.decls + `,"contributes":[` + perSetupStateState + `]}`))
			if !strings.Contains(strings.Join(problems, "\n"), c.want) {
				t.Fatalf("problems = %v, want one containing %q", problems, c.want)
			}
		})
	}
}
