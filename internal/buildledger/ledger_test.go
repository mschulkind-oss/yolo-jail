package buildledger

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestBuildLedgerAppendReadRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "build-ledger.jsonl")
	want := []Entry{
		{Timestamp: "2026-10-01T00:00:00Z", Bin: "tillr", Pack: "tillr", Source: "fork", CommitSHA: "c1",
			InputTreeSHA: "t1", Recipe: "r1", Platform: "linux/amd64", CGO: "0", Trimpath: true,
			DurationMS: 4200, Workspace: "/w/a"},
		{Timestamp: "2026-10-01T00:01:00Z", Bin: "tillr", CacheHit: true, DurationMS: 3},
	}
	for _, e := range want {
		if err := Append(path, e); err != nil {
			t.Fatalf("Append: %v", err)
		}
	}
	got, err := Read(path)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("round trip mismatch:\n got %+v\nwant %+v", got, want)
	}
}

func TestBuildLedgerReadMissingFileIsEmpty(t *testing.T) {
	got, err := Read(filepath.Join(t.TempDir(), "absent.jsonl"))
	if err != nil || got != nil {
		t.Fatalf("Read(missing) = %v, %v; want nil, nil", got, err)
	}
}

func TestBuildLedgerReadSkipsCorruptLines(t *testing.T) {
	path := filepath.Join(t.TempDir(), "build-ledger.jsonl")
	good, err := json.Marshal(Entry{Bin: "tillr", Timestamp: "2026-10-01T00:00:00Z"})
	if err != nil {
		t.Fatal(err)
	}
	body := "{not json\n\n" + string(good) + "\n[1,2\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := Read(path)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if len(got) != 1 || got[0].Bin != "tillr" {
		t.Fatalf("Read kept %+v; want only the one good line", got)
	}
}

func TestBuildLedgerAppendTrimsToLatestWhenOverBound(t *testing.T) {
	path := filepath.Join(t.TempDir(), "build-ledger.jsonl")
	// Pre-fill past the byte bound with numbered lines, then append one more.
	pad := strings.Repeat("x", 200)
	var b strings.Builder
	for i := 0; i < maxBytes/200+8; i++ {
		b.WriteString(`{"bin":"old","pad":"` + pad + `"}` + "\n")
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Append(path, Entry{Bin: "new", Timestamp: "2026-10-02T00:00:00Z"}); err != nil {
		t.Fatalf("Append: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() > maxBytes {
		t.Fatalf("ledger is %d bytes after trim; bound is %d", info.Size(), maxBytes)
	}
	got, err := Read(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != keepLines {
		t.Fatalf("kept %d entries; want the latest %d", len(got), keepLines)
	}
	if last := got[len(got)-1]; last.Bin != "new" {
		t.Fatalf("newest entry lost: last is %+v", last)
	}
	leftovers, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".build-ledger-*"))
	if len(leftovers) != 0 {
		t.Fatalf("trim left temp files behind: %v", leftovers)
	}
}

func TestDuplicateSummaryIgnoresCacheHits(t *testing.T) {
	entries := []Entry{
		{Bin: "tillr", InputTreeSHA: "t1", Platform: "linux/amd64", DurationMS: 100},
		{Bin: "tillr", InputTreeSHA: "t1", Platform: "linux/amd64", CacheHit: true, DurationMS: 1},
	}
	if got := SummarizeDuplicates(entries); len(got) != 0 {
		t.Fatalf("a cache hit counted as a duplicate build: %+v", got)
	}
}

func TestDuplicateSummaryGroupsByTreeThenCommit(t *testing.T) {
	entries := []Entry{
		{Bin: "tillr", InputTreeSHA: "t1", Platform: "linux/amd64", CommitSHA: "c1", DurationMS: 100, Workspace: "/w/b"},
		{Bin: "tillr", InputTreeSHA: "t1", Platform: "linux/amd64", CommitSHA: "c2", DurationMS: 250, Workspace: "/w/a"},
		{Bin: "tillr", InputTreeSHA: "t1", Platform: "linux/amd64", DurationMS: 50, Workspace: "/w/b"},
		{Bin: "cdx", CommitSHA: "c9", Platform: "linux/arm64", DurationMS: 10, Workspace: "/w/z"},
		{Bin: "cdx", CommitSHA: "c9", Platform: "linux/arm64", DurationMS: 20, Workspace: "/w/z"},
		{Bin: "solo", InputTreeSHA: "t7", Platform: "linux/amd64", DurationMS: 5},
		{Bin: "noid", Platform: "linux/amd64", DurationMS: 5},
		{Bin: "noid", Platform: "linux/amd64", DurationMS: 5},
	}
	want := []DuplicateGroup{
		{Bin: "tillr", Key: "t1", Platform: "linux/amd64", Builds: 3, TotalDurationMS: 400,
			Workspaces: []string{"/w/a", "/w/b"}},
		{Bin: "cdx", Key: "c9", Platform: "linux/arm64", Builds: 2, TotalDurationMS: 30,
			Workspaces: []string{"/w/z"}},
	}
	got := SummarizeDuplicates(entries)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("SummarizeDuplicates:\n got %+v\nwant %+v", got, want)
	}
}

func TestDuplicateSummarySortsByBuildsThenBin(t *testing.T) {
	var entries []Entry
	for _, bin := range []string{"zeta", "alpha"} {
		for i := 0; i < 2; i++ {
			entries = append(entries, Entry{Bin: bin, InputTreeSHA: "t", Platform: "p"})
		}
	}
	for i := 0; i < 3; i++ {
		entries = append(entries, Entry{Bin: "mid", InputTreeSHA: "t", Platform: "p"})
	}
	got := SummarizeDuplicates(entries)
	var order []string
	for _, g := range got {
		order = append(order, g.Bin)
	}
	if !reflect.DeepEqual(order, []string{"mid", "alpha", "zeta"}) {
		t.Fatalf("order = %v; want builds desc then bin asc", order)
	}
}
