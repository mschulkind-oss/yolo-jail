package stores

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/buildledger"
)

// runWithLedger runs `yolo stores` against a build ledger holding entries (no file at all when
// nil) and returns the report: text, or the JSON document when jsonOut.
func runWithLedger(t *testing.T, entries []buildledger.Entry, jsonOut bool) string {
	t.Helper()
	o, _ := testOptions(t)
	ledger := o.BuildLedger()
	for _, e := range entries {
		if err := buildledger.Append(ledger, e); err != nil {
			t.Fatal(err)
		}
	}
	o.NoRecord = true
	o.JSON = jsonOut
	out := o.Out.(*strings.Builder)
	if rc := Run(o); rc != 0 {
		t.Fatalf("Run = %d, want 0", rc)
	}
	return out.String()
}

func TestStoresReportsDuplicateBuildsFromTheLedger(t *testing.T) {
	entries := []buildledger.Entry{
		{Bin: "tillr", InputTreeSHA: "t1", Platform: "linux/amd64", DurationMS: 4000, Workspace: "/w/a"},
		{Bin: "tillr", InputTreeSHA: "t1", Platform: "linux/amd64", DurationMS: 5000, Workspace: "/w/b"},
		{Bin: "tillr", InputTreeSHA: "t1", Platform: "linux/amd64", CacheHit: true},
	}
	text := runWithLedger(t, entries, false)
	for _, want := range []string{"Duplicate pack builds", "tillr", "built 2 times", "9s total", "/w/a, /w/b"} {
		if !strings.Contains(text, want) {
			t.Errorf("text report lacks %q:\n%s", want, text)
		}
	}

	raw := runWithLedger(t, entries, true)
	var rep Report
	if err := json.Unmarshal([]byte(raw), &rep); err != nil {
		t.Fatalf("JSON report: %v\n%s", err, raw)
	}
	if len(rep.DuplicateBuilds) != 1 || rep.DuplicateBuilds[0].Builds != 2 || rep.DuplicateBuilds[0].Bin != "tillr" {
		t.Fatalf("duplicate_builds = %+v; want one tillr group of 2 builds", rep.DuplicateBuilds)
	}
}

func TestStoresStaysSilentAboutDuplicatesWhenNoneExist(t *testing.T) {
	clean := []buildledger.Entry{
		{Bin: "tillr", InputTreeSHA: "t1", Platform: "linux/amd64"},
		{Bin: "cdx", InputTreeSHA: "t2", Platform: "linux/amd64"},
	}
	for name, entries := range map[string][]buildledger.Entry{"no ledger": nil, "single builds": clean} {
		t.Run(name, func(t *testing.T) {
			text := runWithLedger(t, entries, false)
			if strings.Contains(text, "Duplicate pack builds") {
				t.Fatalf("text report mentions duplicates with none present:\n%s", text)
			}
			raw := runWithLedger(t, entries, true)
			if strings.Contains(raw, "duplicate_builds") {
				t.Fatalf("JSON report carries duplicate_builds with none present:\n%s", raw)
			}
		})
	}
}
