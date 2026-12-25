package prune

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/capture"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// captures_test.go covers the superseded-install-capture section of `yolo prune`.
//
// What is pinned HERE is the section: that Run reaches the store under the global storage
// root, honors dry-run, folds the reclaimed bytes into the total, and declines loudly when the
// front door did not hand it a receipt reader. The RULE it applies is internal/capture's and is
// measured there; the receipt reader is internal/cli's and is measured there.
//
// Delete the section from Run and every test in this file fails.

// admitCapture stages and admits a one-file entry in the store, returning its key and its
// entry root. Distinct bodies mean distinct keys (the key is the tree's content address).
func admitCapture(t *testing.T, store *capture.Store, id, body string) (string, string) {
	t.Helper()
	staged, err := store.Stage(id)
	if err != nil {
		t.Fatal(err)
	}
	tree := capture.TreeDir(staged)
	if err := os.MkdirAll(tree, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tree, "probetool"), []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := capture.WriteManifest(staged, &capture.Manifest{Schema: capture.ManifestSchema, Entries: []capture.ManifestEntry{}, AbsoluteRefs: []capture.AbsoluteRef{}}); err != nil {
		t.Fatal(err)
	}
	entry, err := store.AdmitEntry(staged)
	if err != nil {
		t.Fatal(err)
	}
	return entry.Key, entry.Root
}

// records is the capture.Records seam as a table — the same shape internal/cli's real adapter
// returns, without this package having to import the receipt schema (see
// Options.CaptureRecords for why it must not).
func records(table map[string][]capture.Record) capture.Records {
	return func(dir string) ([]capture.Record, error) { return table[dir], nil }
}

// The section reaps what the resolver would not select — dry-run reports it and touches
// nothing, --apply removes the tree and the bytes land in the reclaim total.
func TestSupersededCaptureSectionReportsThenReaps(t *testing.T) {
	o, gs := baseOpts(t)
	store := &capture.Store{Dir: filepath.Join(gs, "captures")}
	oldKey, oldRoot := admitCapture(t, store, "old", "OLD-BODY\n")
	newKey, newRoot := admitCapture(t, store, "new", "NEW-BODY\n")
	when := time.Date(2026, 9, 1, 12, 0, 0, 0, time.UTC)
	probetool := capture.Record{Bin: "probetool", Platform: "linux/amd64"}
	o.CaptureRecords = records(map[string][]capture.Record{
		oldRoot: {{Bin: probetool.Bin, Platform: probetool.Platform, Time: when.Add(-time.Hour)}},
		newRoot: {{Bin: probetool.Bin, Platform: probetool.Platform, Time: when}},
	})

	var buf bytes.Buffer
	o.Out = &buf
	if rc := Run(o); rc != 0 {
		t.Fatalf("rc=%d", rc)
	}
	out := buf.String()
	if !strings.Contains(out, "Superseded install captures") {
		t.Fatalf("no section header in:\n%s", out)
	}
	if !strings.Contains(out, "would remove: 9 B across 1 entry(ies)") {
		t.Errorf("dry run did not report the superseded entry:\n%s", out)
	}
	if !strings.Contains(out, oldKey) || !strings.Contains(out, "probetool (linux/amd64) superseded by "+newKey) {
		t.Errorf("the report does not name what would go and why:\n%s", out)
	}
	if !strings.Contains(out, "would reclaim 9 B") {
		t.Errorf("the summary does not carry the capture bytes:\n%s", out)
	}
	if _, err := store.Resolve(oldKey); err != nil {
		t.Errorf("the dry run reaped %s: %v", oldKey, err)
	}

	// --apply removes it for real; the selected entry survives.
	o.Apply = true
	buf.Reset()
	if rc := Run(o); rc != 0 {
		t.Fatalf("apply rc=%d", rc)
	}
	if !strings.Contains(buf.String(), "removed: 9 B across 1 entry(ies)") {
		t.Errorf("apply did not report the removal:\n%s", buf.String())
	}
	if _, err := os.Stat(capture.TreeDir(oldRoot)); !os.IsNotExist(err) {
		t.Errorf("the superseded tree survived --apply: %v", err)
	}
	if _, err := store.Resolve(newKey); err != nil {
		t.Errorf("--apply took the entry the resolver would return: %v", err)
	}
}

// With entries but no superseded one, the section says so and names how many it kept — the
// number that makes "reaped nothing" auditable rather than a claim.
func TestSupersededCaptureSectionKeepsTheOnlyEntry(t *testing.T) {
	o, gs := baseOpts(t)
	store := &capture.Store{Dir: filepath.Join(gs, "captures")}
	key, root := admitCapture(t, store, "only", "ONLY\n")
	o.CaptureRecords = records(map[string][]capture.Record{
		root: {{Bin: "probetool", Platform: "linux/amd64", Time: time.Now()}},
	})
	o.Apply = true
	var buf bytes.Buffer
	o.Out = &buf
	if rc := Run(o); rc != 0 {
		t.Fatalf("rc=%d", rc)
	}
	if !strings.Contains(buf.String(), "none  (1 entry(ies) kept — the newest per program)") {
		t.Errorf("the kept count is missing:\n%s", buf.String())
	}
	if _, err := store.Resolve(key); err != nil {
		t.Errorf("the only entry was reaped: %v", err)
	}
}

// UNWIRED IS A REFUSAL, NOT SILENCE. Without a reader every entry reads as attributed to
// nothing, and the complement of an empty selection is the entire store — so the section
// declines, says who has to fix it, and removes nothing.
func TestSupersededCaptureSectionDeclinesWithoutAReader(t *testing.T) {
	o, gs := baseOpts(t)
	store := &capture.Store{Dir: filepath.Join(gs, "captures")}
	key, _ := admitCapture(t, store, "only", "ONLY\n")
	o.Apply = true
	o.CaptureRecords = nil
	var buf bytes.Buffer
	o.Out = &buf
	if rc := Run(o); rc != 0 {
		t.Fatalf("rc=%d", rc)
	}
	if !strings.Contains(buf.String(), "skipped — no capture-receipt reader wired") {
		t.Errorf("the unwired section did not say so:\n%s", buf.String())
	}
	if _, err := store.Resolve(key); err != nil {
		t.Errorf("an unwired section reaped %s: %v", key, err)
	}
}

// The section derives the store from the global storage root, so its leaf must be the one
// paths.CapturesDir() uses. A drifted spelling here reports "none" forever while the real
// store grows — the failure mode with no symptom.
func TestCapturesLeafMatchesPathsSpelling(t *testing.T) {
	home := t.TempDir()
	want := paths.CapturesDirUnder(home)
	got := joinPath(paths.GlobalStorageUnder(home), capturesLeaf)
	if got != want {
		t.Errorf("prune looks in %s, the store lives at %s", got, want)
	}
}

// An interrupted retirement (a durable intent, the marker gone, payload left) is continued by
// the next --apply through the same guarded protocol, and the report says so. Deleting the
// resume call from capture.PruneSupersededCapturesWithOptions fails this test.
func TestSupersededCaptureApplyResumesAnInterruptedRetirement(t *testing.T) {
	o, gs := baseOpts(t)
	store := &capture.Store{Dir: filepath.Join(gs, "captures")}
	oldKey, oldRoot := admitCapture(t, store, "old", "OLD-BODY\n")
	_, newRoot := admitCapture(t, store, "new", "NEW-BODY\n")
	when := time.Date(2026, 9, 1, 12, 0, 0, 0, time.UTC)
	o.CaptureRecords = records(map[string][]capture.Record{
		oldRoot: {{Bin: "probetool", Platform: "linux/amd64", Time: when.Add(-time.Hour)}},
		newRoot: {{Bin: "probetool", Platform: "linux/amd64", Time: when}},
	})
	res, err := store.RetireEntryBudgeted(context.Background(), oldKey, capture.RetireOptions{Budget: 2})
	if err != nil || !res.Authorized || res.Done {
		t.Fatalf("setup: res=%+v err=%v, want a partial retirement", res, err)
	}
	o.Apply = true
	var buf bytes.Buffer
	o.Out = &buf
	if rc := Run(o); rc != 0 {
		t.Fatalf("rc=%d", rc)
	}
	if !strings.Contains(buf.String(), "continued 1 interrupted retirement(s): "+oldKey) {
		t.Errorf("the report does not name the resumed retirement:\n%s", buf.String())
	}
	if _, err := os.Stat(capture.TreeDir(oldRoot)); !os.IsNotExist(err) {
		t.Errorf("the interrupted retirement's payload survived --apply: %v", err)
	}
	if keys, _ := store.RetiringKeys(); len(keys) != 0 {
		t.Errorf("the retirement was not completed: %v", keys)
	}
}

// GC-D6: `yolo prune` also runs the GC-D3 pass. A sole entry the superseded sweep keeps is
// still planned once its unused window passes; dry-run plans it read-only, --apply removes it
// through the guarded path, and a handed key is retained and named as retained.
func TestCaptureGCD3SectionPlansUnusedWindowAndHonorsHandedKeys(t *testing.T) {
	o, gs := baseOpts(t)
	store := &capture.Store{Dir: filepath.Join(gs, "captures")}
	staleKey, staleRoot := admitManagedCapture(t, store, "stale", "probetool", "STALE-BODY\n")
	handedKey, handedRoot := admitManagedCapture(t, store, "handed", "otherbin", "HANDED-BODY\n")
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	o.Now = func() time.Time { return now }
	old := now.Add(-60 * 24 * time.Hour)
	probetool := capture.Record{Bin: "probetool", Platform: "linux/amd64", Time: old}
	o.CaptureRecords = records(map[string][]capture.Record{
		staleRoot:  {probetool},
		handedRoot: {{Bin: "otherbin", Platform: "linux/amd64", Time: old}},
	})
	for _, k := range []string{staleKey, handedKey} {
		if err := os.Remove(filepath.Join(store.AutoDir(), "gc", "use", k+".json")); err != nil {
			t.Fatal(err)
		}
	}
	for _, root := range []string{staleRoot, handedRoot} {
		if err := os.Chtimes(filepath.Join(root, ".yolo-capture-complete"), old, old); err != nil {
			t.Fatal(err)
		}
	}
	o.ProtectedCaptureKeys = func() (map[string]bool, error) {
		return map[string]bool{handedKey: true}, nil
	}

	var buf bytes.Buffer
	o.Out = &buf
	if rc := Run(o); rc != 0 {
		t.Fatalf("rc=%d", rc)
	}
	out := buf.String()
	if !strings.Contains(out, "would remove") || !strings.Contains(out, staleKey) || !strings.Contains(out, "(GC-D3)") {
		t.Fatalf("dry run did not plan the GC-D3 retirement of %s:\n%s", staleKey, out)
	}
	if _, err := os.Stat(capture.TreeDir(staleRoot)); err != nil {
		t.Fatalf("dry run removed %s: %v", staleKey, err)
	}

	o.Apply = true
	buf.Reset()
	if rc := Run(o); rc != 0 {
		t.Fatalf("apply rc=%d", rc)
	}
	if _, err := os.Stat(capture.TreeDir(staleRoot)); !os.IsNotExist(err) {
		t.Errorf("apply did not retire %s: %v", staleKey, err)
	}
	if _, err := os.Stat(capture.TreeDir(handedRoot)); err != nil {
		t.Errorf("apply retired the handed key %s: %v", handedKey, err)
	}
}

// admitManagedCapture admits an entry with a manifest, so it is a managed (planable) entry
// rather than an unattributed legacy tree the GC-D3 pass conservatively retains.
func admitManagedCapture(t *testing.T, store *capture.Store, id, bin, body string) (string, string) {
	t.Helper()
	staged, err := store.Stage(id)
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(staged, "out")
	if err := os.MkdirAll(filepath.Join(out, "tree", "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(out, "tree", "bin", bin), []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := fmt.Sprintf(`{"schema":1,"home":"/home/agent","platform":"linux/amd64","refScan":"full","relocatable":true,"entries":[{"path":"bin","kind":"dir"},{"path":"bin/%s","kind":"file","size":%d}]}`, bin, len(body))
	if err := os.WriteFile(capture.ManifestPath(out), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	entry, pub, err := store.AdmitEntryWithPublication(context.Background(), out, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	receipt := fmt.Sprintf(`{"schema":1,"kind":"capture","bin":%q,"resolved":%q,"platform":"linux/amd64","act":"record","time":%q}`+"\n",
		bin, entry.Key, time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC).Format("2006-01-02T15:04:05Z"))
	if err := os.WriteFile(capture.ReceiptsPath(entry.Root), []byte(receipt), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := pub.Release(); err != nil {
		t.Fatal(err)
	}
	return entry.Key, entry.Root
}
