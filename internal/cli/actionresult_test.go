package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/testtmp"

	"github.com/mschulkind-oss/goldfish/pkg/decision"
)

// actionDoc is the subset of an ActionResult or DecisionEnvelope these tests read.
type actionDoc struct {
	OK        *bool    `json:"ok"`
	Steps     []string `json:"steps"`
	Schema    int      `json:"schema_version"`
	Decision  string   `json:"decision"`
	Layer     string   `json:"layer"`
	Why       string   `json:"why"`
	Actor     string   `json:"actor"`
	AgentNext []string `json:"agent_next"`
	HumanNext []string `json:"human_next"`
}

func parseOneDocument(t *testing.T, s string) actionDoc {
	t.Helper()
	var d actionDoc
	dec := json.NewDecoder(strings.NewReader(s))
	if err := dec.Decode(&d); err != nil {
		t.Fatalf("stdout is not one JSON object: %v\n%s", err, s)
	}
	if dec.More() {
		t.Fatalf("stdout holds more than one document:\n%s", s)
	}
	return d
}

// TestRunActionVerbPartialFailure is c2: a real multi-step change that fails partway reports
// ok:false with exactly the steps it completed. The change is `programs remove --apply` over two
// orphans; the second cannot be unlinked because its parent directory is read-only, so the first
// is removed, the second fails, and the steps must say only the first.
// TestRunActionVerbPartialFailure is c2: a real multi-step removal that fails partway. The
// scenario runs in its own process (re-executing this test binary) because it drives the
// pack loader's process-wide state, which would otherwise leak into tests that share a shard.
func TestRunActionVerbPartialFailure(t *testing.T) {
	if os.Getenv(partialChildEnv) == "1" {
		t.Skip("child helper")
	}
	own := t.TempDir()
	cmd := exec.Command(os.Args[0], "-test.run=^TestRunActionVerbPartialFailureChild$", "-test.v")
	cmd.Env = testtmp.ChildEnv(append(os.Environ(), partialChildEnv+"=1", "TMPDIR="+own))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("partial-failure child failed: %v\n%s", err, out)
	}
	if strings.Contains(string(out), "--- SKIP: TestRunActionVerbPartialFailureChild") {
		t.Skip("the partial-failure scenario needs a non-root user; see the child's skip reason")
	}
	if !strings.Contains(string(out), "--- PASS: TestRunActionVerbPartialFailureChild") {
		t.Fatalf("child did not pass:\n%s", out)
	}
}

const partialChildEnv = "YOLO_PARTIAL_FAILURE_CHILD"

func TestRunActionVerbPartialFailureChild(t *testing.T) {
	if os.Getenv(partialChildEnv) != "1" {
		t.Skip("runs only as the child of TestRunActionVerbPartialFailure")
	}
	home := programsJail(t)
	first := seedProgramsNpm(t, home, "aaa-orphan", 64)
	second := seedProgramsNpm(t, home, "zzz-orphan", 64)
	// zzz-orphan holds a directory the process cannot write into, so unlinking its contents fails
	// partway through RemoveAll. aaa-orphan, removed first, has no such directory.
	locked := filepath.Join(second, "locked")
	if err := os.MkdirAll(locked, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(locked, "data"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })
	if f, err := os.CreateTemp(locked, "probe"); err == nil {
		// Root writes anywhere, so the lock would not stop the removal; the test cannot prove
		// partial failure there, so it says so rather than passing.
		f.Close()
		os.Remove(f.Name())
		t.Skip("the locked directory is writable by this user (running as root?); run as a non-root user to exercise the failure")
	}

	var out, errw bytes.Buffer
	rc := runActionVerb("programs remove", []string{"--json", "--apply"}, &out, &errw,
		func(rest []string, o, e io.Writer) int {
			return programsMain(append([]string{"remove"}, rest...), o, e, false)
		})
	if rc != 1 {
		t.Fatalf("exit = %d, want 1 (stderr %q)", rc, errw.String())
	}
	d := parseOneDocument(t, out.String())
	if d.OK == nil || *d.OK {
		t.Fatalf("ok must be false, got %s", out.String())
	}
	if len(d.Steps) != 1 || !strings.Contains(d.Steps[0], "aaa-orphan") {
		t.Fatalf("steps = %q, want exactly the one completed removal of aaa-orphan", d.Steps)
	}
	if _, err := os.Stat(first); err == nil {
		t.Fatal("the completed removal did not happen")
	}
	if !strings.Contains(errw.String(), "zzz-orphan") {
		t.Fatalf("the failure must stay on stderr, got %q", errw.String())
	}
}

// TestRunActionVerbConflictingFormatsExitBeforeChanging: --json with --format text is a misuse,
// so the verb exits 2 and nothing on stdout, and the subcommand never runs.
func TestRunActionVerbConflictingFormatsExitBeforeChanging(t *testing.T) {
	called := false
	var out, errw bytes.Buffer
	rc := runActionVerb("pack add", []string{"--json", "--format", "text"}, &out, &errw,
		func(rest []string, o, e io.Writer) int { called = true; return 0 })
	if rc != 2 || called || out.Len() != 0 {
		t.Fatalf("rc %d, called %v, stdout %q; want 2, not called, nothing on stdout", rc, called, out.String())
	}
	if !strings.Contains(errw.String(), "disagree") {
		t.Fatalf("stderr must name the conflict, got %q", errw.String())
	}
}

// TestProgramsRemoveDryRunSaysNothingWasRemoved: the no-op outcome has an explicit summary and no
// steps, so it does not read as a change.
func TestProgramsRemoveDryRunSaysNothingWasRemoved(t *testing.T) {
	home := programsJail(t)
	seedProgramsNpm(t, home, "leftover-agent", 64)
	var out, errw bytes.Buffer
	rc := runActionVerb("programs remove", []string{"--json"}, &out, &errw,
		func(rest []string, o, e io.Writer) int {
			return programsMain(append([]string{"remove"}, rest...), o, e, false)
		})
	if rc != 0 {
		t.Fatalf("exit = %d (%s)", rc, errw.String())
	}
	var doc struct {
		OK      *bool  `json:"ok"`
		Summary string `json:"summary"`
		Steps   []string
	}
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
		t.Fatalf("not one JSON object: %v\n%s", err, out.String())
	}
	if doc.OK == nil || !*doc.OK || len(doc.Steps) != 0 || !strings.Contains(doc.Summary, "Nothing was removed") {
		t.Fatalf("want ok:true, no steps, and a summary saying nothing was removed; got %s", out.String())
	}
}

func TestRunActionVerbSuccessAndTextMode(t *testing.T) {
	call := func(rest []string, o, e io.Writer) int {
		io.WriteString(o, "set key\n")
		actionStep("set key")
		return 0
	}
	var out, errw bytes.Buffer
	if rc := runActionVerb("config set", []string{"--format", "json"}, &out, &errw, call); rc != 0 {
		t.Fatalf("exit = %d", rc)
	}
	d := parseOneDocument(t, out.String())
	if d.OK == nil || !*d.OK || len(d.Steps) != 1 {
		t.Fatalf("want ok:true with one step, got %s", out.String())
	}
	out.Reset()
	if rc := runActionVerb("config set", nil, &out, &errw, call); rc != 0 || out.String() != "set key\n" {
		t.Fatalf("text mode must stream unchanged, got %q (rc %d)", out.String(), rc)
	}
}

// TestRunActionVerbRefusalEnvelope is the refusal half of c1: nothing printed means nothing
// changed, so the refusal is a DecisionEnvelope that passes decision.Validate.
func TestRunActionVerbRefusalEnvelope(t *testing.T) {
	var out, errw bytes.Buffer
	rc := runActionVerb("nix-roots keep", []string{"--json"}, &out, &errw, func(rest []string, o, e io.Writer) int {
		io.WriteString(e, "nix-roots keep: link is not under the workspace\n")
		return 1
	})
	if rc != 1 {
		t.Fatalf("exit = %d, want 1", rc)
	}
	d := parseOneDocument(t, out.String())
	if d.Schema != 1 || d.Decision != "deny" {
		t.Fatalf("want a DecisionEnvelope, got %s", out.String())
	}
	var env decision.DecisionEnvelope
	if err := json.Unmarshal(out.Bytes(), &env); err != nil {
		t.Fatal(err)
	}
	if errs := decision.Validate(&env); len(errs) != 0 {
		t.Fatalf("refusal fails decision.Validate: %v", errs)
	}
	if len(d.AgentNext) == 0 || !strings.Contains(d.AgentNext[0], "nix-roots list") {
		t.Fatalf("refusal must name the inspecting command, got %v", d.AgentNext)
	}
}

func TestRunActionVerbWrongArgumentsPrintNothing(t *testing.T) {
	var out, errw bytes.Buffer
	rc := runActionVerb("pack add", []string{"--json"}, &out, &errw, func(rest []string, o, e io.Writer) int {
		io.WriteString(e, "usage\n")
		return 2
	})
	if rc != 2 || out.Len() != 0 {
		t.Fatalf("exit %d, stdout %q; want 2 and nothing on stdout", rc, out.String())
	}
}

// TestChangingPackSubcommandMisuseIsSilentOnStdout runs a real changing subcommand with
// misuse, where it has no side effects, to pin that the wrapper reaches the call site.
func TestChangingPackSubcommandMisuseIsSilentOnStdout(t *testing.T) {
	var out, errw bytes.Buffer
	rc := actionDispatch("pack", []string{"add", "--json", "--no-such-flag-xyz"}, &out, &errw,
		func(r []string, o, e io.Writer) int { return packMain(r, o, e, false) })
	if rc != 2 {
		t.Fatalf("exit = %d, want 2 (stderr %q)", rc, errw.String())
	}
	if out.Len() != 0 {
		t.Fatalf("stdout must be empty on misuse, got %q", out.String())
	}
}

// TestActionSubcommandsAreClassified is c3: every subcommand the dispatchers of the four verbs
// switch on is marked changing, reporting or another kind, and no marking is stale.
func TestActionSubcommandsAreClassified(t *testing.T) {
	dispatch := map[string]struct{ file, fn string }{
		"pack":      {"pack.go", "packMain"},
		"config":    {"config.go", "configRunW"},
		"nix-roots": {"nixroots.go", "nixRootsMain"},
		"programs":  {"programs.go", "programsMain"},
	}
	for group, where := range dispatch {
		found := switchLabels(t, where.file, where.fn)
		if group == "config" {
			for k := range configColorVerbs {
				found[k] = true
			}
		}
		table := actionSubcommands[group]
		var unclassified, stale []string
		for sub := range found {
			if _, ok := table[sub]; !ok {
				unclassified = append(unclassified, sub)
			}
		}
		for sub := range table {
			if !found[sub] {
				stale = append(stale, sub)
			}
		}
		sort.Strings(unclassified)
		sort.Strings(stale)
		if len(unclassified) > 0 {
			t.Errorf("yolo %s: subcommands not marked changing or reporting in actionSubcommands: %v", group, unclassified)
		}
		if len(stale) > 0 {
			t.Errorf("yolo %s: actionSubcommands lists subcommands the dispatcher no longer has: %v", group, stale)
		}
	}
}

// switchLabels returns the string labels of the top-level switch statements in fn.
func switchLabels(t *testing.T, file, fn string) map[string]bool {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, file, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	labels := map[string]bool{}
	for _, decl := range f.Decls {
		fd, ok := decl.(*ast.FuncDecl)
		if !ok || fd.Name.Name != fn {
			continue
		}
		// Labels of the top-level switch, and `verb == "x"` / `sub == "x"` tests for verbs
		// dispatched by an if (config's dump).
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.CaseClause:
				for _, e := range x.List {
					if lit, ok := e.(*ast.BasicLit); ok && lit.Kind == token.STRING {
						labels[strings.Trim(lit.Value, "\"")] = true
					}
				}
			case *ast.BinaryExpr:
				id, ok := x.X.(*ast.Ident)
				lit, ok2 := x.Y.(*ast.BasicLit)
				if ok && ok2 && x.Op == token.EQL && (id.Name == "verb" || id.Name == "sub") && lit.Kind == token.STRING {
					labels[strings.Trim(lit.Value, "\"")] = true
				}
			}
			return true
		})
	}
	if len(labels) == 0 {
		t.Fatalf("no switch labels found in %s %s", file, fn)
	}
	return labels
}

// TestOwnJSONVerbsAreByteForByteUnchanged is c4: a subcommand that prints its own JSON reaches
// the dispatcher unchanged, so stdout is the same bytes as calling it directly. The fake
// subcommand never touches the pack loader, so it cannot leak decoder state into other tests.
func TestOwnJSONVerbsAreByteForByteUnchanged(t *testing.T) {
	own := func(_ []string, o, _ io.Writer) int {
		fmt.Fprint(o, "{\"own\":true,\"n\":1}\n")
		return 0
	}
	var direct, via bytes.Buffer
	own([]string{"ls", "--json"}, &direct, io.Discard)
	actionDispatch("programs", []string{"ls", "--json"}, &via, io.Discard, own)
	if via.String() != direct.String() {
		t.Fatalf("own JSON changed through the dispatcher:\nwant %q\n got %q", direct.String(), via.String())
	}
}

// TestRunActionVerbRefusalWithPriorProseIsAnEnvelope: a command that prints informational text and
// then refuses before recording anything is still a refusal. The decision follows the outcome, not
// the presence of stdout prose, and the prose moves to stderr so stdout holds one document.
func TestRunActionVerbRefusalWithPriorProseIsAnEnvelope(t *testing.T) {
	var out, errw bytes.Buffer
	rc := runActionVerb("config set", []string{"--json"}, &out, &errw, func(rest []string, o, e io.Writer) int {
		io.WriteString(o, "Checking the current value first...\n")
		io.WriteString(e, "yolo config set: key is locked by the host\n")
		return 1
	})
	if rc != 1 {
		t.Fatalf("exit = %d, want 1", rc)
	}
	d := parseOneDocument(t, out.String())
	if d.Schema != 1 || d.Decision != "deny" {
		t.Fatalf("want a DecisionEnvelope after prose, got %s", out.String())
	}
	if !strings.Contains(errw.String(), "Checking the current value") {
		t.Fatalf("prose must move to stderr, got %q", errw.String())
	}
}

// TestProgramsOverrideClearAbsentIsNoChange: clearing an override that is not there is idempotent,
// so it reports a no-change summary and no step; clearing a real one records a step.
func TestProgramsOverrideClearAbsentIsNoChange(t *testing.T) {
	programsJail(t)
	var out, errw bytes.Buffer
	rc := runActionVerb("programs override", []string{"--json", "clear", "nothing-here"}, &out, &errw,
		func(rest []string, o, e io.Writer) int {
			return programsOverrideMain(rest, o, e, false)
		})
	if rc != 0 {
		t.Fatalf("exit = %d, want 0 (stderr %q)", rc, errw.String())
	}
	d := parseOneDocument(t, out.String())
	if d.OK == nil || !*d.OK || len(d.Steps) != 0 {
		t.Fatalf("want ok:true with no steps, got %s", out.String())
	}
	if !strings.Contains(out.String(), "nothing to clear") {
		t.Fatalf("summary must say nothing was cleared, got %s", out.String())
	}
}
