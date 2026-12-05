package capture

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

func retireFixture(t *testing.T) (*Store, *Entry) {
	t.Helper()
	s := &Store{Dir: t.TempDir()}
	e, _, _ := admitAutoFixture(t, s, "r-1", "tool", "payload", t0)
	return s, e
}

func exists(p string) bool { _, err := os.Lstat(p); return err == nil }

func TestRetirementRunsTheProtocolAndKeepsMetadata(t *testing.T) {
	s, e := retireFixture(t)
	res, err := s.RetireEntryBudgeted(context.Background(), e.Key, RetireOptions{})
	must(t, err)
	if !res.Authorized || !res.Done {
		t.Fatalf("result = %+v, want authorized+done", res)
	}
	if exists(TreeDir(e.Root)) || exists(filepath.Join(e.Root, completeMarker)) {
		t.Fatal("payload or marker survived retirement")
	}
	if !exists(ReceiptsPath(e.Root)) || !exists(ManifestPath(e.Root)) {
		t.Fatal("receipts and manifest must survive")
	}
	if exists(s.retiringPath(e.Key)) {
		t.Fatal("completed bookkeeping must delete the intent")
	}
}

// A failed intent write (ENOSPC) must refuse before anything is deleted.
func TestENOSPCOnIntentWriteDeletesNothing(t *testing.T) {
	s, e := retireFixture(t)
	s.faults = &storeFaults{writeMeta: func(string) error { return syscall.ENOSPC }}
	res, err := s.RetireEntryBudgeted(context.Background(), e.Key, RetireOptions{})
	if !errors.Is(err, syscall.ENOSPC) {
		t.Fatalf("err = %v, want ENOSPC", err)
	}
	if res.Authorized || res.Done {
		t.Fatalf("result = %+v, want unauthorized", res)
	}
	if _, err := s.Resolve(e.Key); err != nil {
		t.Fatalf("entry must still resolve: %v", err)
	}
	if !exists(filepath.Join(TreeDir(e.Root), "bin", "tool")) {
		t.Fatal("payload touched despite failed intent write")
	}
}

// A crash after the intent is durable but before the marker goes: the next pass resumes.
func TestCrashAfterIntentResumes(t *testing.T) {
	s, e := retireFixture(t)
	marker := filepath.Join(e.Root, completeMarker)
	s.faults = &storeFaults{remove: func(p string) error {
		if p == marker {
			return errors.New("simulated crash")
		}
		return nil
	}}
	if _, err := s.RetireEntryBudgeted(context.Background(), e.Key, RetireOptions{}); err == nil {
		t.Fatal("want crash error")
	}
	if !exists(s.retiringPath(e.Key)) || !exists(TreeDir(e.Root)) {
		t.Fatal("intent must be durable and payload untouched")
	}
	restarted := &Store{Dir: s.Dir}
	res, err := restarted.RetireEntryBudgeted(context.Background(), e.Key, RetireOptions{})
	must(t, err)
	if !res.Resumed || !res.Done {
		t.Fatalf("result = %+v, want resumed+done", res)
	}
}

// Budget exhaustion leaves the entry durably retiring; later calls finish it, and the intent's
// immutable fields never change.
func TestBoundedBudgetResumesAcrossCalls(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	staged, err := s.Stage("big")
	must(t, err)
	out := filepath.Join(staged, "out")
	for i := 0; i < 40; i++ {
		d := filepath.Join(out, "tree", fmt.Sprintf("d%02d", i))
		must(t, os.MkdirAll(d, 0o755))
		must(t, os.WriteFile(filepath.Join(d, "f"), []byte(fmt.Sprint(i)), 0o644))
	}
	must(t, os.WriteFile(ManifestPath(out), []byte(`{"schema":1,"home":"/home/agent","platform":"linux/amd64","refScan":"x","relocatable":true,"entries":[]}`), 0o644))
	e, pub, err := s.AdmitEntryWithPublication(context.Background(), out, nil, nil)
	must(t, err)
	must(t, pub.Release())

	var first retiringRecord
	calls := 0
	for {
		calls++
		res, err := s.RetireEntryBudgeted(context.Background(), e.Key, RetireOptions{Budget: 25})
		must(t, err)
		if res.Ops > 25 {
			t.Fatalf("call spent %d ops over budget 25", res.Ops)
		}
		if res.Done {
			break
		}
		rec, found, rerr := s.readRetiring(e.Key)
		must(t, rerr)
		if !found {
			t.Fatal("partial retirement must keep its intent")
		}
		if calls == 1 {
			first = rec
		} else if rec.Generation != first.Generation || !rec.StartedAt.Equal(first.StartedAt) || rec.Provenance != first.Provenance || rec.Key != first.Key {
			t.Fatalf("immutable provenance changed: %+v vs %+v", rec, first)
		}
		if calls > 100 {
			t.Fatal("never finished")
		}
	}
	if calls < 3 {
		t.Fatalf("finished in %d calls; budget was not bounding the work", calls)
	}
	if exists(TreeDir(e.Root)) {
		t.Fatal("tree remains")
	}
}

// Marker loss with an intact intent resumes; marker loss with no intent never deletes.
func TestMarkerLossResumesOnlyWithVerifiableIdentity(t *testing.T) {
	s, e := retireFixture(t)
	// Intent exists but the entry is mid-way: simulate by a budget-limited first call.
	_, err := s.RetireEntryBudgeted(context.Background(), e.Key, RetireOptions{Budget: 3})
	must(t, err)
	if !exists(s.retiringPath(e.Key)) {
		t.Fatal("expected a partial retirement")
	}
	// A changed manifest makes the identity unverifiable: retain.
	must(t, os.WriteFile(ManifestPath(e.Root), []byte(`{"schema":1,"tampered":true}`), 0o644))
	_, err = s.RetireEntryBudgeted(context.Background(), e.Key, RetireOptions{})
	if !errors.Is(err, ErrRetirementIdentity) {
		t.Fatalf("err = %v, want ErrRetirementIdentity", err)
	}

	// No intent and no marker: unexplained, retained.
	s2, e2 := retireFixture(t)
	must(t, os.Remove(filepath.Join(e2.Root, completeMarker)))
	res, err := s2.RetireEntryBudgeted(context.Background(), e2.Key, RetireOptions{})
	must(t, err)
	if res.Authorized || !exists(TreeDir(e2.Root)) {
		t.Fatalf("markerless tree with no intent was touched: %+v", res)
	}
}

// A protection that appears before the marker is removed cancels the retirement.
func TestProtectionAppearingCancelsPendingRetirement(t *testing.T) {
	s, e := retireFixture(t)
	marker := filepath.Join(e.Root, completeMarker)
	s.faults = &storeFaults{remove: func(p string) error {
		if p == marker {
			return errors.New("simulated crash")
		}
		return nil
	}}
	_, _ = s.RetireEntryBudgeted(context.Background(), e.Key, RetireOptions{})
	s.faults = nil
	must(t, s.Pin(context.Background(), e.Key, "keep"))
	res, err := s.RetireEntryBudgeted(context.Background(), e.Key, RetireOptions{})
	must(t, err)
	if res.Authorized {
		t.Fatalf("pinned entry authorized: %+v", res)
	}
	if exists(s.retiringPath(e.Key)) {
		t.Fatal("cancelled retirement must drop its intent")
	}
	if _, err := s.Resolve(e.Key); err != nil {
		t.Fatalf("entry must stay available: %v", err)
	}
}

// Same-key re-admission mid-retirement supersedes the intent; the new payload survives.
func TestSameKeyReadmissionSupersedesRetirement(t *testing.T) {
	s, e := retireFixture(t)
	_, err := s.RetireEntryBudgeted(context.Background(), e.Key, RetireOptions{Budget: 4})
	must(t, err)
	if !exists(s.retiringPath(e.Key)) {
		t.Fatal("expected partial retirement")
	}
	e2, _, _ := admitAutoFixture(t, s, "r-2", "tool", "payload", t0.Add(time.Hour))
	if e2.Key != e.Key {
		t.Fatalf("same bytes must give the same key: %s vs %s", e2.Key, e.Key)
	}
	if exists(s.retiringPath(e.Key)) {
		t.Fatal("re-admission must supersede the intent")
	}
	keys, err := s.ResumeRetirements(context.Background(), RetireOptions{})
	must(t, err)
	if len(keys) != 0 {
		t.Fatalf("resumed %v after re-admission", keys)
	}
	if _, err := s.Resolve(e.Key); err != nil || !exists(filepath.Join(TreeDir(e2.Root), "bin", "tool")) {
		t.Fatalf("re-admitted payload lost: %v", err)
	}
}

// A failed progress write on resume refuses before deleting more.
func TestENOSPCOnResumeProgressWriteRefuses(t *testing.T) {
	s, e := retireFixture(t)
	_, err := s.RetireEntryBudgeted(context.Background(), e.Key, RetireOptions{Budget: 5})
	must(t, err)
	s.faults = &storeFaults{writeMeta: func(string) error { return syscall.ENOSPC }}
	res, err := s.RetireEntryBudgeted(context.Background(), e.Key, RetireOptions{})
	if !errors.Is(err, syscall.ENOSPC) || res.Done || res.Authorized {
		t.Fatalf("res=%+v err=%v, want refusal on ENOSPC", res, err)
	}
	if !exists(s.retiringPath(e.Key)) {
		t.Fatal("intent must survive the failed write")
	}
	// Space returns: the next pass finishes.
	s.faults = nil
	res, err = s.RetireEntryBudgeted(context.Background(), e.Key, RetireOptions{})
	must(t, err)
	if !res.Done {
		t.Fatalf("res=%+v, want done", res)
	}
}

// Completion is never reported when a tree member cannot be removed.
func TestRemovalFailureNeverCompletes(t *testing.T) {
	s, e := retireFixture(t)
	s.faults = &storeFaults{remove: func(p string) error {
		if strings.HasSuffix(p, filepath.Join("bin", "tool")) {
			return syscall.EIO
		}
		return nil
	}}
	res, err := s.RetireEntryBudgeted(context.Background(), e.Key, RetireOptions{})
	if err == nil || res.Done {
		t.Fatalf("res=%+v err=%v, want failure without completion", res, err)
	}
	if !exists(s.retiringPath(e.Key)) {
		t.Fatal("intent removed although payload remains")
	}
}

// Rootless permission failures go through Store.InNamespace and nothing else.
func TestPermissionFailureUsesInNamespace(t *testing.T) {
	s, e := retireFixture(t)
	called := ""
	s.InNamespace = func(dir string) error { called = dir; return os.RemoveAll(dir) }
	denied := true
	s.faults = &storeFaults{remove: func(p string) error {
		if denied && strings.HasSuffix(p, filepath.Join("bin", "tool")) {
			return syscall.EACCES
		}
		return nil
	}}
	res, err := s.RetireEntryBudgeted(context.Background(), e.Key, RetireOptions{})
	must(t, err)
	if !res.Done || called != TreeDir(e.Root) {
		t.Fatalf("res=%+v InNamespace(%q)", res, called)
	}
}

func TestCursorsAreIndependentAndWrapFairly(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	for _, n := range []string{"a", "b", "c", "d", "e"} {
		must(t, os.MkdirAll(filepath.Join(s.AutoDir(), stagingLeaf, n), 0o755))
	}
	must(t, os.MkdirAll(filepath.Join(s.Dir, entriesLeaf, "leg1"), 0o755))
	p1, err := s.NextPage(ClassStaging, 2)
	must(t, err)
	p2, err := s.NextPage(ClassStaging, 2)
	must(t, err)
	p3, err := s.NextPage(ClassStaging, 2)
	must(t, err)
	got := strings.Join(append(append(p1, p2...), p3...), "")
	if got != "abcdea" {
		t.Fatalf("pages = %q, want abcdea (fair wrap)", got)
	}
	l, err := s.NextPage(ClassLegacy, 2)
	must(t, err)
	if len(l) != 1 || l[0] != "leg1" {
		t.Fatalf("legacy cursor moved with staging: %v", l)
	}
	// A fresh Store on the same dir continues from the persisted position.
	again, err := (&Store{Dir: s.Dir}).NextPage(ClassStaging, 1)
	must(t, err)
	if again[0] != "b" {
		t.Fatalf("persisted cursor lost: %v", again)
	}
}

func TestCursorSurvivesFailedPositionWrite(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	for _, n := range []string{"a", "b", "c"} {
		must(t, os.MkdirAll(filepath.Join(s.AutoDir(), stagingLeaf, n), 0o755))
	}
	s.faults = &storeFaults{writeMeta: func(string) error { return syscall.ENOSPC }}
	p1, err := s.NextPage(ClassStaging, 1)
	if !errors.Is(err, syscall.ENOSPC) || len(p1) != 1 {
		t.Fatalf("p1=%v err=%v", p1, err)
	}
	p2, _ := s.NextPage(ClassStaging, 1)
	if p2[0] == p1[0] {
		t.Fatalf("full disk pinned the cursor to %v", p1)
	}
}

func TestPassContinuesRetirementAndLabelsUnknown(t *testing.T) {
	s, e := retireFixture(t)
	_, err := s.RetireEntryBudgeted(context.Background(), e.Key, RetireOptions{Budget: 3})
	must(t, err)
	// An unexplained markerless tree with payload, and a legacy entry.
	stray := filepath.Join(s.AutoDir(), entriesLeaf, "stray")
	must(t, os.MkdirAll(filepath.Join(stray, treeLeaf), 0o755))
	must(t, os.WriteFile(filepath.Join(stray, treeLeaf, "x"), []byte("x"), 0o644))
	must(t, os.MkdirAll(s.LegacyEntryDir("old"), 0o755))
	must(t, os.MkdirAll(s.StagingDir("s1"), 0o755))

	rep, err := s.Pass(context.Background(), PassOptions{PerEntryOps: 1000})
	must(t, err)
	if len(rep.Completed) != 1 || rep.Completed[0] != e.Key {
		t.Fatalf("completed = %v", rep.Completed)
	}
	labels := map[string]CursorClass{}
	for _, u := range rep.Unknown {
		labels[u.Name] = u.Class
	}
	if labels["stray"] != ClassMarkerless || labels["old"] != ClassLegacy {
		t.Fatalf("unknown = %+v", rep.Unknown)
	}
	if !exists(TreeDir(stray)) {
		t.Fatal("unexplained tree must be retained")
	}
	if !exists(s.StagingDir("s1")) || rep.Retained["s1"] == "" {
		t.Fatal("staging without producer evidence must be retained")
	}
	rep, err = s.Pass(context.Background(), PassOptions{StagingAbandoned: func(string) (bool, error) { return true, nil }})
	must(t, err)
	if exists(s.StagingDir("s1")) || !strings.Contains(strings.Join(rep.StagingRemoved, ","), "s1") {
		t.Fatalf("abandoned staging not cleared: %+v", rep)
	}
}
