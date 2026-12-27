package check

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/buildledger"
)

func runDuplicateBuildsSection(t *testing.T, entries []buildledger.Entry, write bool) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "build-ledger.jsonl")
	if write {
		for _, e := range entries {
			if err := buildledger.Append(path, e); err != nil {
				t.Fatal(err)
			}
		}
	}
	o := &Options{BuildLedgerPath: path}
	var buf bytes.Buffer
	o.sectionDuplicateBuilds(newReporter(&buf, false))
	return buf.String()
}

func TestDuplicateBuildsNamesRebuiltPacks(t *testing.T) {
	var entries []buildledger.Entry
	for i := 0; i < 3; i++ {
		entries = append(entries, buildledger.Entry{Bin: "tillr", InputTreeSHA: "t1", Platform: "linux/amd64"})
	}
	entries = append(entries,
		buildledger.Entry{Bin: "cdx", CommitSHA: "c1", Platform: "linux/amd64"},
		buildledger.Entry{Bin: "cdx", CommitSHA: "c1", Platform: "linux/amd64"},
		buildledger.Entry{Bin: "tillr", InputTreeSHA: "t1", Platform: "linux/amd64", CacheHit: true})
	got := runDuplicateBuildsSection(t, entries, true)
	for _, want := range []string{"Pack builds (build ledger)", "Duplicate pack builds: 2 key(s) rebuilt multiple times",
		"tillr x3", "cdx x2"} {
		if !strings.Contains(got, want) {
			t.Errorf("output lacks %q:\n%s", want, got)
		}
	}
}

func TestDuplicateBuildsSilentWhenAbsentOrClean(t *testing.T) {
	cases := map[string][]buildledger.Entry{
		"missing ledger": nil,
		"single builds":  {{Bin: "tillr", InputTreeSHA: "t1", Platform: "linux/amd64"}},
		"hits only":      {{Bin: "tillr", InputTreeSHA: "t1", CacheHit: true}, {Bin: "tillr", InputTreeSHA: "t1", CacheHit: true}},
	}
	for name, entries := range cases {
		t.Run(name, func(t *testing.T) {
			if got := runDuplicateBuildsSection(t, entries, name != "missing ledger"); got != "" {
				t.Fatalf("expected silence, got:\n%s", got)
			}
		})
	}
}
