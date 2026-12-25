package packdecl

import (
	"reflect"
	"strings"
	"testing"
)

func TestWorktreeRootsDecodeTOMLAndJSON(t *testing.T) {
	want := []WorktreeRoot{
		{Path: ".claude/worktrees", Pattern: "agent-*", Label: "Claude agent worktrees"},
		{Path: "work/trees", Pattern: "task-[0-9]*"},
	}

	toml := `
name = "t"
worktree_roots = [
  { path = ".claude/worktrees", pattern = "agent-*", label = "Claude agent worktrees" },
  { path = "work/trees", pattern = "task-[0-9]*" },
]
`
	m, problems := DecodeTOML([]byte(toml))
	if len(problems) > 0 {
		t.Fatalf("TOML: unexpected problems: %v", problems)
	}
	if got := m.WorktreeRoots(); !reflect.DeepEqual(got, want) {
		t.Fatalf("TOML: WorktreeRoots() = %+v, want %+v", got, want)
	}

	jsonBody := `{"name":"t","worktree_roots":[
	  {"path":".claude/worktrees","pattern":"agent-*","label":"Claude agent worktrees"},
	  {"path":"work/trees","pattern":"task-[0-9]*"}
	]}`
	m, problems = Decode([]byte(jsonBody))
	if len(problems) > 0 {
		t.Fatalf("JSON: unexpected problems: %v", problems)
	}
	if got := m.WorktreeRoots(); !reflect.DeepEqual(got, want) {
		t.Fatalf("JSON: WorktreeRoots() = %+v, want %+v", got, want)
	}
}

func TestWorktreeRootsAccessorCopies(t *testing.T) {
	m, problems := DecodeTOML([]byte(`
name = "t"
worktree_roots = [{ path = ".claude/worktrees", pattern = "agent-*" }]
`))
	if len(problems) > 0 {
		t.Fatalf("unexpected problems: %v", problems)
	}
	got := m.WorktreeRoots()
	got[0].Path = "mutated"
	if m.WorktreeRoots()[0].Path != ".claude/worktrees" {
		t.Fatal("WorktreeRoots() aliased the manifest")
	}
}

func TestWorktreeRootsAbsentIsNil(t *testing.T) {
	m, problems := DecodeTOML([]byte(`name = "t"`))
	if len(problems) > 0 {
		t.Fatalf("unexpected problems: %v", problems)
	}
	if got := m.WorktreeRoots(); got != nil {
		t.Fatalf("WorktreeRoots() = %+v, want nil", got)
	}
}

func TestWorktreeRootsClaudePackDeclaresClaudeWorktrees(t *testing.T) {
	const body = `worktree_roots = [{ path = ".claude/worktrees", pattern = "agent-*", label = "Claude agent worktrees" }]`
	// Guards the declaration's shape against the shipped pack: the same line must decode
	// cleanly as a top-level pack-wide key, which is how packs/claude/pack.toml carries it.
	m, problems := DecodeTOML([]byte("name = \"claude\"\n" + body + "\n"))
	if len(problems) > 0 {
		t.Fatalf("unexpected problems: %v", problems)
	}
	want := []WorktreeRoot{{Path: ".claude/worktrees", Pattern: "agent-*", Label: "Claude agent worktrees"}}
	if got := m.WorktreeRoots(); !reflect.DeepEqual(got, want) {
		t.Fatalf("WorktreeRoots() = %+v, want %+v", got, want)
	}
}

func TestWorktreeRootsValidation(t *testing.T) {
	cases := []struct {
		name string
		path string
		pat  string
		want string
	}{
		// path rules
		{name: "empty path", path: "", pat: "agent-*", want: "worktree_roots[0].path: is required"},
		{name: "absolute path", path: "/abs/worktrees", pat: "agent-*", want: "worktree_roots[0].path: must be relative"},
		{name: "backslash path", path: `.claude\worktrees`, pat: "agent-*", want: `must be a POSIX path using "/" separators`},
		{name: "dot path", path: ".", pat: "agent-*", want: `worktree_roots[0].path: must not be "."`},
		{name: "dotdot segment", path: "../worktrees", pat: "agent-*", want: `worktree_roots[0].path: must not contain ".."`},
		{name: "nested dotdot segment", path: ".claude/../../worktrees", pat: "agent-*", want: `worktree_roots[0].path: must not contain ".."`},
		{name: "git dir", path: ".git", pat: "agent-*", want: `worktree_roots[0].path: must not be .git`},
		{name: "beneath git dir", path: ".git/worktrees", pat: "agent-*", want: `worktree_roots[0].path: must not be .git`},
		{name: "yolo dir", path: ".yolo", pat: "agent-*", want: `worktree_roots[0].path: must not be .yolo`},
		{name: "beneath yolo dir", path: ".yolo/durable/trees", pat: "agent-*", want: `worktree_roots[0].path: must not be .yolo`},
		// pattern rules
		{name: "empty pattern", path: ".claude/worktrees", pat: "", want: "worktree_roots[0].pattern: is required"},
		{name: "slash pattern", path: ".claude/worktrees", pat: "a/b", want: `worktree_roots[0].pattern: "a/b" must be a single path segment`},
		{name: "backslash pattern", path: ".claude/worktrees", pat: `a\b`, want: `worktree_roots[0].pattern: "a\\b" must be a single path segment`},
		{name: "dot pattern", path: ".claude/worktrees", pat: ".", want: `worktree_roots[0].pattern: must not be "."`},
		{name: "dotdot pattern", path: ".claude/worktrees", pat: "..", want: `worktree_roots[0].pattern: must not be ".."`},
		{name: "bare star pattern", path: ".claude/worktrees", pat: "*", want: `worktree_roots[0].pattern: must not be a bare "*"`},
		{name: "malformed glob", path: ".claude/worktrees", pat: "agent-[", want: "worktree_roots[0].pattern: \"agent-[\" is not a valid glob"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body := `{"name":"t","worktree_roots":[{"path":` + wtJSONString(tc.path) + `,"pattern":` + wtJSONString(tc.pat) + `}]}`
			_, problems := Decode([]byte(body))
			if !wtProblemContains(problems, tc.want) {
				t.Fatalf("problems = %v, want one containing %q", problems, tc.want)
			}
		})
	}
}

func TestWorktreeRootsValidationAlsoRunsForTOML(t *testing.T) {
	_, problems := DecodeTOML([]byte(`
name = "t"
worktree_roots = [{ path = "../escape", pattern = "agent-*" }]
`))
	if !wtProblemContains(problems, `worktree_roots[0].path: must not contain ".."`) {
		t.Fatalf("problems = %v, want a dotdot refusal", problems)
	}
}

func TestWorktreeRootsRejectsDuplicatePairs(t *testing.T) {
	_, problems := DecodeTOML([]byte(`
name = "t"
worktree_roots = [
  { path = ".claude/worktrees", pattern = "agent-*" },
  { path = ".claude/worktrees", pattern = "agent-*", label = "again" },
]
`))
	if !wtProblemContains(problems, "worktree_roots[1]: duplicates worktree_roots[0]") {
		t.Fatalf("problems = %v, want a duplicate refusal", problems)
	}
}

func TestWorktreeRootsSamePathDifferentPatternIsAllowed(t *testing.T) {
	m, problems := DecodeTOML([]byte(`
name = "t"
worktree_roots = [
  { path = ".claude/worktrees", pattern = "agent-*" },
  { path = ".claude/worktrees", pattern = "task-*" },
]
`))
	if len(problems) > 0 {
		t.Fatalf("unexpected problems: %v", problems)
	}
	if got := len(m.WorktreeRoots()); got != 2 {
		t.Fatalf("WorktreeRoots() has %d entries, want 2", got)
	}
}

// wtJSONString quotes s as a JSON string for the table above. Backslashes must be doubled.
func wtJSONString(s string) string {
	return `"` + strings.ReplaceAll(s, `\`, `\\`) + `"`
}

func wtProblemContains(problems []string, want string) bool {
	for _, p := range problems {
		if strings.Contains(p, want) {
			return true
		}
	}
	return false
}
