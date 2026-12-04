package circleciclassify

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/callbroker"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
)

const root = "gh/acme/app"

func declaration(t *testing.T) *loopholedecl.CallBroker {
	t.Helper()
	m, err := loopholedecl.LoadDir(filepath.Join("..", "..", "packs", "circleci", "loopholes", "circleci-broker"))
	if err != nil {
		t.Fatal(err)
	}
	return m.CallBroker
}

// validChain applies the declared resource tree exactly as core does: declared types, declared
// parents leaf first, ending in an approved root.
func validChain(t *testing.T, d *loopholedecl.CallBroker, chain []callbroker.Resource) {
	t.Helper()
	parent := map[string]string{}
	for _, r := range d.Resources {
		parent[r.Type] = r.Parent
	}
	if len(chain) == 0 {
		t.Fatal("empty chain")
	}
	for i, r := range chain {
		p, ok := parent[r.Type]
		if !ok || r.ID == "" {
			t.Fatalf("undeclared resource %+v", r)
		}
		if i+1 < len(chain) && p != chain[i+1].Type || i+1 == len(chain) && (p != "" || r.ID != root) {
			t.Fatalf("chain %+v is not rooted in %s through declared parents", chain, root)
		}
	}
}

func classify(argv ...string) callbroker.Answer {
	in := classifierInput(argv...)
	in.Version = typedProtocolVersion
	return Classify(in)
}

// resolved answers the lookup an id verb asks for with the given fact and classifies again.
func resolved(t *testing.T, argv []string, factJSON string) callbroker.Answer {
	t.Helper()
	first := classify(argv...)
	if len(first.Lookups) != 1 || first.Classification != nil || first.Refused != nil {
		t.Fatalf("%v did not ask exactly one lookup: %+v", argv, first)
	}
	in := classifierInput(argv...)
	in.Version = typedProtocolVersion
	in.Facts = []callbroker.LookupFact{{Name: first.Lookups[0].Name, Arguments: first.Lookups[0].Arguments, Value: json.RawMessage(factJSON)}}
	return Classify(in)
}

func TestVerbMatrixReadsAreTypedReadsOfDeclaredCells(t *testing.T) {
	d := declaration(t)
	readCells := map[string]bool{}
	for _, c := range d.Cells {
		readCells[c.Name] = c.IsRead()
	}
	for _, argv := range [][]string{
		{"run", "list", "--project", root},
		{"run", "get", "run1", "--project", root, "--json"},
		{"run", "watch", "run1", "--project", root},
		{"workflow", "list", "--project", root, "-b", "main"},
		{"workflow", "get", "wf1", "--json"},
		{"job", "get", "job1"},
		{"pipeline", "list", "--project", root},
		{"envvar", "list", "--project", root},
		{"context", "list", "--project", root},
		{"context", "get", "ctx", "--project", root},
		{"context", "secret", "list", "ctx", "--project", root},
	} {
		a := classify(argv...)
		if a.Refused != nil || a.Classification == nil || len(a.Classification.Writes) != 0 || len(a.Classification.ReadDescriptors) == 0 {
			t.Fatalf("%v is not a typed read: %+v", argv, a)
		}
		for _, r := range a.Classification.ReadDescriptors {
			if !readCells[r.Cell] {
				t.Fatalf("%v read names cell %q that is not a declared read cell", argv, r.Cell)
			}
			validChain(t, d, r.Chain)
		}
	}
}

func TestVerbMatrixIdReadsResolveByLookup(t *testing.T) {
	d := declaration(t)
	job := `{"project_slug":"gh/acme/app","pipeline_id":"p1","workflow_id":"w1"}`
	for _, argv := range [][]string{
		{"job", "output", "job1"}, {"job", "artifact", "job1", "--json"},
		{"testresult", "list", "job1"}, {"testresult", "get", "job1"},
	} {
		a := resolved(t, argv, job)
		if a.Refused != nil || a.Classification == nil || len(a.Classification.Writes) != 0 {
			t.Fatalf("%v not a read after lookup: %+v", argv, a)
		}
		validChain(t, d, a.Classification.ReadDescriptors[0].Chain)
	}
}

func TestVerbMatrixWritesNameDeclaredWriteCellsAndChains(t *testing.T) {
	d := declaration(t)
	writeCells := map[string]loopholedecl.CallBrokerCell{}
	for _, c := range d.Cells {
		if !c.IsRead() {
			writeCells[c.Name] = c
		}
	}
	wf := `{"project_slug":"gh/acme/app","pipeline_id":"p1"}`
	job := `{"project_slug":"gh/acme/app","pipeline_id":"p1","workflow_id":"w1"}`
	cases := []struct {
		argv []string
		cell string
		fact string
		leaf string
	}{
		{[]string{"run", "trigger", "--project", root}, "trigger_pipelines", "", "project"},
		{[]string{"pipeline", "run", "--project", root, "--branch", "main"}, "trigger_pipelines", "", "project"},
		{[]string{"run", "cancel", "run1", "--project", root}, "cancel", "", "pipeline"},
		{[]string{"workflow", "rerun", "wf1", "--from-failed"}, "rerun_workflows", wf, "workflow"},
		{[]string{"workflow", "cancel", "wf1"}, "cancel", wf, "workflow"},
		{[]string{"run", "approve", "job1"}, "approve_holds", job, "job"},
		{[]string{"pipeline", "create", "--project", root, "--name", "x"}, "project_settings", "", "project"},
		{[]string{"envvar", "set", "NAME", "VALUE", "--project", root}, "project_envvars", "", "project"},
		{[]string{"envvar", "delete", "NAME", "--project", root}, "project_envvars", "", "project"},
		{[]string{"context", "create", "ctx", "--project", root}, "contexts", "", "context"},
		{[]string{"context", "delete", "ctx", "--project", root}, "contexts", "", "context"},
		{[]string{"context", "secret", "set", "ctx", "NAME", "--project", root}, "contexts", "", "context"},
		{[]string{"context", "secret", "delete", "ctx", "NAME", "--project", root}, "contexts", "", "context"},
	}
	for _, tc := range cases {
		a := classify(tc.argv...)
		if tc.fact != "" {
			a = resolved(t, tc.argv, tc.fact)
		}
		if a.Refused != nil || a.Classification == nil || len(a.Classification.Reads) != 0 || len(a.Classification.Writes) != 1 {
			t.Fatalf("%v is not exactly one write: %+v", tc.argv, a)
		}
		w := a.Classification.Writes[0]
		if _, ok := writeCells[w.Cell]; !ok || w.Cell != tc.cell || w.Chain[0].Type != tc.leaf || w.Description == "" {
			t.Fatalf("%v wrote cell %q leaf %q desc %q", tc.argv, w.Cell, w.Chain[0].Type, w.Description)
		}
		validChain(t, d, w.Chain)
		if strings.Contains(w.Description, "VALUE") {
			t.Fatalf("a secret value leaked into the description: %q", w.Description)
		}
	}
	// A hold, a context and a project setting have no working-set table: they ask.
	for _, name := range []string{"approve_holds", "contexts", "project_envvars", "project_settings"} {
		if !slices.Equal(writeCells[name].Tables, []string{"all"}) {
			t.Fatalf("%s must be the all table only: %+v", name, writeCells[name])
		}
	}
}

func TestLookupsAreRootedInEveryApprovedRoot(t *testing.T) {
	d := declaration(t)
	if len(d.Lookups) != 2 {
		t.Fatalf("declared lookups: %+v", d.Lookups)
	}
	for _, l := range d.Lookups {
		argv := strings.Split(strings.ReplaceAll(strings.Join(l.CLI, "\x00"), "{id}", "id1"), "\x00")
		in := classifierInput(argv...)
		in.Version = typedProtocolVersion
		in.Roots = []string{"gh/acme/app", "gh/acme/other"}
		a := Classify(in)
		if a.Refused != nil || a.Classification == nil || len(a.Classification.Reads) != 2 || len(a.Classification.Writes) != 0 || !slices.Equal(a.Classification.Argv, argv) {
			t.Fatalf("lookup %s is not a rooted exact read: %+v", l.Name, a)
		}
		if a.Classification.Reads[0][0].ID != "gh/acme/app" || a.Classification.Reads[1][0].ID != "gh/acme/other" {
			t.Fatalf("lookup %s is not rooted in the approved roots: %+v", l.Name, a.Classification.Reads)
		}
		in.Roots = nil
		if a := Classify(in); a.Refused == nil || a.Classification != nil {
			t.Fatalf("lookup %s read without an approved root: %+v", l.Name, a)
		}
	}
}

func TestResolvedWritesRefuseAForeignOrUnresolvedProject(t *testing.T) {
	for _, fact := range []string{
		`{"project_slug":"gh/elsewhere/app","pipeline_id":"p1"}`,
		`{"project_slug":"bb/acme/app","pipeline_id":"p1"}`,
		`{"pipeline_id":"p1"}`,
		`{"project_slug":"gh/acme/app"}`,
		`[]`,
	} {
		a := resolved(t, []string{"workflow", "rerun", "wf1"}, fact)
		if a.Refused == nil || a.Refused.NextStep == "" || a.Classification != nil {
			t.Fatalf("fact %s was accepted: %+v", fact, a)
		}
	}
	in := classifierInput("workflow", "cancel", "wf1")
	in.Version = typedProtocolVersion
	in.Facts = []callbroker.LookupFact{{Name: "workflow-project", Arguments: []string{"wf1"}, Status: "withheld"}}
	if a := Classify(in); a.Refused == nil || a.Classification != nil {
		t.Fatalf("a withheld lookup classified: %+v", a)
	}
}

func TestProjectVerbsRefuseUnscopedAndForeignProjects(t *testing.T) {
	for _, argv := range [][]string{
		{"run", "trigger"}, {"envvar", "set", "NAME", "--project", "gh/elsewhere/app"},
		{"context", "create", "ctx"}, {"pipeline", "list", "--project", "bb/acme/app"},
		{"run", "get", "--project", root}, {"run", "cancel", "a", "b", "--project", root},
		{"workflow", "rerun", "wf1", "--project", root},
	} {
		a := classify(argv...)
		if a.Refused == nil || a.Refused.NextStep == "" || a.Classification != nil || len(a.Lookups) != 0 {
			t.Fatalf("%v was not refused with a next step: %+v", argv, a)
		}
	}
}

func TestTriggerJoinsWorkingSetAndOffersTheBranchFact(t *testing.T) {
	d := declaration(t)
	var cell, follows bool
	for _, j := range d.Joins {
		cell = cell || j.Cell == "trigger_pipelines" && j.Resource == "pipeline"
		follows = follows || j.FollowSource == "git" && j.FollowFact == "branch"
	}
	if !cell || !follows {
		t.Fatalf("joins_working_set is not wired: %+v", d.Joins)
	}
	a := classify("run", "trigger", "--project", root, "--branch", "feat/x")
	if w := a.Classification.Writes[0]; w.Facts["branch"] != "feat/x" {
		t.Fatalf("branch fact missing: %+v", w)
	}
	// The extraction round names the created pipeline, leaf first, in the approved root.
	in := classifierInput("run", "trigger", "--project", root, "--json")
	in.Version = typedProtocolVersion
	in.Execution = &callbroker.ExecutionOutput{Stdout: `{"id":"pipe-9"}`}
	got := Classify(in)
	want := []callbroker.JoinedResource{{Cell: "trigger_pipelines", Chain: []callbroker.Resource{{Type: "pipeline", ID: "pipe-9"}, {Type: "project", ID: root}}}}
	if got.Refused != nil || len(got.Joined) != 1 || got.Joined[0].Cell != want[0].Cell || !slices.Equal(got.Joined[0].Chain, want[0].Chain) {
		t.Fatalf("extraction: %+v", got)
	}
	validChain(t, d, got.Joined[0].Chain)
	for _, out := range []string{`not json`, `{}`} {
		in.Execution = &callbroker.ExecutionOutput{Stdout: out}
		if a := Classify(in); len(a.Joined) != 0 || a.Refused == nil {
			t.Fatalf("output %q joined: %+v", out, a)
		}
	}
	in.Argv = []string{"envvar", "set", "N", "--project", root}
	in.Execution = &callbroker.ExecutionOutput{Stdout: `{"id":"x"}`}
	if a := Classify(in); len(a.Joined) != 0 {
		t.Fatalf("a non-trigger call joined: %+v", a)
	}
}

func TestExplicitRefusalsNameTheNextStepAndNeverFallBack(t *testing.T) {
	for _, argv := range [][]string{
		{"api", "/me"}, {"auth", "login"}, {"setting", "list"}, {"env", "subst"},
		{"extension", "install", "x"}, {"mcp", "start"}, {"preflight", "run"},
		{"runner", "token", "create"}, {"runner", "config"}, {"orb", "publish", "x"},
		{"namespace", "delete", "x"}, {"completion", "install"}, {"update"},
		{"config", "generate"}, {"migrate", "actions"}, {"project", "link"},
		{"run", "list", "--project", root, "-o", "f"}, {"run", "get", "r", "--project", root, "--output=f"},
		{"workflow", "get", "w", "--out", "f"}, {"run", "list", "--project", root, "--host", "https://x"},
		{"run", "list", "--project", root, "--token", "t"},
	} {
		for _, version := range []string{protocolVersion, typedProtocolVersion} {
			in := classifierInput(argv...)
			in.Version = version
			a := Classify(in)
			if a.Refused == nil || a.Refused.NextStep == "" || a.Refused.Reason == "" || a.Classification != nil || len(a.Lookups) != 0 || len(a.Joined) != 0 {
				t.Fatalf("%v was not refused with a next step: %+v", argv, a)
			}
			if strings.Contains(strings.ToLower(a.Refused.NextStep), "http") && !strings.Contains(a.Refused.NextStep, "host") {
				t.Fatalf("%v refusal offers an HTTP route: %q", argv, a.Refused.NextStep)
			}
		}
	}
}
