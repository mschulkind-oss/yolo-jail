package run

import (
	"bytes"
	"flag"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
)

// updateScopePresentationGolden rewrites internal/cli/run/testdata/scope_approval/*.golden. Run it
// only after reading the new output: the goldens are the reviewed rendering.
var updateScopePresentationGolden = flag.Bool("update-scope-golden", false, "rewrite internal/cli/run/testdata/scope_approval/*.golden")

// hostileTarget carries a terminal escape and markup brackets in a repository name. The typed card
// (ScopeChanges) escapes and wraps it; none of it may reach the reader as a live control byte.
const hostileTarget = "evil/\x1b[31mrepo[/bold]"

// presentationReport is the scope and config change every surface is rendered from: a repository
// added beside an unchanged one, a changed config file, and a hostile repository name.
func presentationReport() config.ChangeReport {
	return config.ChangeReport{
		ScopeChanged:  true,
		ConfigChanged: true,
		ScopeChanges: &config.ScopeChangeSet{Brokers: []config.BrokerScopeChange{{
			Label:        "github-broker",
			ResourceKind: "repositories",
			Added: []config.ResourceDelta{
				{Target: "acme/infra", Origins: []config.ScopeOrigin{config.OriginGitRemote{Name: "origin", GitConfig: ".git/config"}}},
				{Target: hostileTarget},
			},
			Unchanged: []config.ResourceDelta{{Target: "acme/web"}},
		}}},
		ScopeBlock:  []string{"github-broker (repositories)", "  + acme/infra"},
		ScopeCounts: []string{"github-broker: 2 repositories added"},
		DiffLines: []string{
			"--- approved/yolo-jail.toml",
			"+++ yolo-jail.toml",
			"+[repos]",
			"+\"acme/infra\" = true",
		},
		NonRepoScope: false,
	}
}

// presentationOptions is the stderr a launch prints to: NO_COLOR (Color off) and a TTY of the
// given width, so the wrap width the presenter reads is the one under test.
func presentationOptions(width int, stdin string) (*Options, *bytes.Buffer) {
	var buf bytes.Buffer
	o := &Options{
		Stderr:      &buf,
		Stdin:       strings.NewReader(stdin),
		IsTTYStderr: func() bool { return true },
		StderrWidth: func() int { return width },
	}
	return o, &buf
}

// cliScopeInvariantViolations is the CLI half of the negative-invariant guard (c3). It names the
// same leaks the config layer guards: provenance that reads empty, zero-count clauses, raw
// declaration plumbing, and a live escape byte. Empty means clean.
func cliScopeInvariantViolations(out string) []string {
	var v []string
	for _, f := range []string{"read from :", "from :", "0 added", "0 removed", "0 now read from a different place",
		"declaration_sha256=", "http declaration_sha256=", "classifier_argv_json=", "front=", "executor=", "\x1b"} {
		if strings.Contains(out, f) {
			v = append(v, "contains "+strconv.Quote(f))
		}
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.HasSuffix(strings.TrimRight(line, " "), "was:") {
			v = append(v, "empty provenance colon in "+strconv.Quote(line))
		}
	}
	return v
}

// assertCLIScopeNegativeInvariants is the shared guard every CLI scope output must pass.
func assertCLIScopeNegativeInvariants(t *testing.T, name, out string) {
	t.Helper()
	for _, msg := range cliScopeInvariantViolations(out) {
		t.Errorf("%s: %s\n%s", name, msg, out)
	}
}

// checkScopeGolden compares out with testdata/scope_approval/<name>.golden, or rewrites it.
func checkScopeGolden(t *testing.T, name, out string) {
	t.Helper()
	path := filepath.Join("testdata", "scope_approval", name+".golden")
	if *updateScopePresentationGolden {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(out), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("missing golden %s (run with -update-scope-golden): %v", path, err)
	}
	if string(want) != out {
		t.Errorf("%s differs from the golden.\nwant:\n%s\ngot:\n%s", path, want, out)
	}
}

var presentationWidths = []int{40, 60, 80}

func TestScopePresentationGoldenPrompt(t *testing.T) {
	for _, w := range presentationWidths {
		t.Run("width"+strconv.Itoa(w), func(t *testing.T) {
			o, buf := presentationOptions(w, "n\n")
			p := &changePrompter{o: o}
			if p.PromptReport(presentationReport()) {
				t.Fatal("a n answer approved the change")
			}
			out := buf.String()
			assertCLIScopeNegativeInvariants(t, "prompt", out)
			checkScopeGolden(t, "prompt_w"+strconv.Itoa(w), out)
		})
	}
}

func TestScopePresentationGoldenRefusal(t *testing.T) {
	for _, w := range presentationWidths {
		t.Run("width"+strconv.Itoa(w), func(t *testing.T) {
			o, buf := presentationOptions(w, "")
			r := presentationReport()
			o.printChangeRefusal(&config.ChangedNonInteractiveError{
				WorkspaceConfig: "yolo-jail.toml",
				SnapshotPath:    "approved/yolo-jail.json",
				ScopePath:       "approved/yolo-jail.scope.json",
				ScopeChanges:    r.ScopeChanges,
				ScopeChanged:    r.ScopeChanged,
				ConfigChanged:   r.ConfigChanged,
				ScopeBlock:      r.ScopeBlock,
				ScopeCounts:     r.ScopeCounts,
				DiffLines:       r.DiffLines,
			})
			out := buf.String()
			assertCLIScopeNegativeInvariants(t, "refusal", out)
			checkScopeGolden(t, "refusal_w"+strconv.Itoa(w), out)
		})
	}
}

func TestScopePresentationGoldenAccepted(t *testing.T) {
	for _, w := range presentationWidths {
		t.Run("width"+strconv.Itoa(w), func(t *testing.T) {
			o, buf := presentationOptions(w, "")
			p := &changePrompter{o: o}
			p.ReportAccepted(presentationReport())
			out := buf.String()
			assertCLIScopeNegativeInvariants(t, "accepted", out)
			checkScopeGolden(t, "accepted_w"+strconv.Itoa(w), out)
		})
	}
}
