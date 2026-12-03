package cli

// applyhostlistprune_test.go pins PK-D2 at the prune's command seam: the list entries yolo
// inserted for a dropped surface owner ride pruneDroppedPackOutput's ONE confirmation, and
// nothing is written before a yes. The mechanism is entrypoint's; here the plan, the prompt and
// the commit are driven through planOverlayKeyRetirement and pruneDroppedPackOutput over a
// constructed home (a t.TempDir(); the real $HOME is never touched).

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/richtext"
)

const listPruneRecordJSON = `{"/packages":{"inserted":["npm:dropped"],"declined":[]}}`

func listPruneFixture(t *testing.T) (home string, candidates []*packload.Pack, settings string) {
	t.Helper()
	home = t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	dir := filepath.Join(t.TempDir(), "acme")
	writeFile(t, filepath.Join(dir, "pack.json"),
		`{"name":"acme","description":"d","contributes":[
		  {"kind":"config","config":[{"agent":"acme","name":"settings","codec":"json",
		   "path":"~/.acme/settings.json","mode":"rmw","managed":{"telemetry":false}}]}]}`)
	writeFile(t, filepath.Join(dir, "AGENTS.md"), "prose\n")
	p, problems := packload.LoadDir(dir, "acme")
	if p == nil {
		t.Fatalf("fixture pack did not load: %v", problems)
	}
	settings = filepath.Join(home, ".acme", "settings.json")
	writeFile(t, settings, `{"packages":["npm:mine","npm:dropped"]}`)
	writeFile(t, filepath.Join(home, ".local", "share", "yolo-jail", "host-provenance",
		"acme-settings.list-record.json"), listPruneRecordJSON)
	return home, []*packload.Pack{p}, settings
}

func runListPrune(t *testing.T, home string, candidates []*packload.Pack, configured map[string]bool,
	stdin string, write bool) (int, string) {
	t.Helper()
	var out bytes.Buffer
	pr := richtext.Printer{W: &out}
	plan := planOverlayKeyRetirement(pr, candidates, configured, nil, home)
	var in *strings.Reader
	if stdin != "" {
		in = strings.NewReader(stdin)
	}
	var rc int
	if in == nil {
		rc = pruneDroppedPackOutput(pr, &out, nil, candidates, configured, home, "20261203-000000",
			write, plan, nil)
	} else {
		rc = pruneDroppedPackOutput(pr, &out, in, candidates, configured, home, "20261203-000000",
			write, plan, nil)
	}
	return rc, out.String()
}

func TestListEntryPruneDryRunNamesEntriesAndWritesNothing(t *testing.T) {
	home, cands, settings := listPruneFixture(t)
	before := mustReadFile(t, settings)
	rc, report := runListPrune(t, home, cands, map[string]bool{}, "", false)
	if rc != 0 {
		t.Fatalf("rc=%d\n%s", rc, report)
	}
	for _, want := range []string{"would remove list entry", "npm:dropped", "/packages", "acme"} {
		if !strings.Contains(report, want) {
			t.Errorf("dry run must name %q:\n%s", want, report)
		}
	}
	if mustReadFile(t, settings) != before {
		t.Errorf("a dry run wrote the file")
	}
}

func TestListEntryPruneDeclineWritesNothing(t *testing.T) {
	home, cands, settings := listPruneFixture(t)
	before := mustReadFile(t, settings)
	rc, report := runListPrune(t, home, cands, map[string]bool{}, "n\n", true)
	if rc != 0 {
		t.Fatalf("rc=%d\n%s", rc, report)
	}
	if !strings.Contains(report, "list entry") || !strings.Contains(report, "npm:dropped") {
		t.Errorf("the prompt must show the entry:\n%s", report)
	}
	if mustReadFile(t, settings) != before {
		t.Errorf("a declined prompt wrote the file")
	}
}

func TestListEntryPruneConfirmRemovesAndNextApplyIsANoOp(t *testing.T) {
	home, cands, settings := listPruneFixture(t)
	if rc, report := runListPrune(t, home, cands, map[string]bool{}, "y\n", true); rc != 0 {
		t.Fatalf("rc=%d\n%s", rc, report)
	}
	got := mustReadFile(t, settings)
	if strings.Contains(got, "npm:dropped") || !strings.Contains(got, "npm:mine") {
		t.Errorf("want only the inserted entry withdrawn:\n%s", got)
	}
	rc, report := runListPrune(t, home, cands, map[string]bool{}, "", true)
	if rc != 0 || strings.Contains(report, "npm:dropped") {
		t.Errorf("the second apply must find nothing, rc=%d:\n%s", rc, report)
	}
}

func TestListEntryPruneSkipsALiveOwner(t *testing.T) {
	home, cands, settings := listPruneFixture(t)
	rc, report := runListPrune(t, home, cands, map[string]bool{"acme": true}, "y\n", true)
	if rc != 0 || strings.Contains(report, "list entry") {
		t.Errorf("a live owner is not pruned, rc=%d:\n%s", rc, report)
	}
	if !strings.Contains(mustReadFile(t, settings), "npm:dropped") {
		t.Errorf("a live owner's entry was removed")
	}
}

func TestListEntryPruneRefusesNilConfiguredSet(t *testing.T) {
	home, cands, settings := listPruneFixture(t)
	var out bytes.Buffer
	pr := richtext.Printer{W: &out}
	plan := planOverlayKeyRetirement(pr, cands, nil, nil, home)
	if !plan.Failed {
		t.Errorf("a nil configured set must fail the plan:\n%s", out.String())
	}
	if _, err := os.Stat(settings); err != nil || !strings.Contains(mustReadFile(t, settings), "npm:dropped") {
		t.Errorf("a refused plan touched the file")
	}
}
