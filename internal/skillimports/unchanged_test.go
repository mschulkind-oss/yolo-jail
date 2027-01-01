package skillimports

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/gitbroker"
)

// swapImportFetch makes the launch's brokered fetch observable for one test.
func swapImportFetch(t *testing.T, fetch func(context.Context, gitbroker.ImportFetchRequest) (gitbroker.ImportFetchResult, error)) {
	t.Helper()
	previous := ImportFetch
	ImportFetch = fetch
	t.Cleanup(func() { ImportFetch = previous })
}

func TestUnmovedBranchIsSelectedWithOneListingAndNoStoreLock(t *testing.T) {
	f := newLaunchCheckFixture(t, 3*time.Minute)
	var got gitbroker.ImportFetchRequest
	calls := 0
	swapImportFetch(t, func(_ context.Context, request gitbroker.ImportFetchRequest) (gitbroker.ImportFetchResult, error) {
		calls++
		got = request
		return gitbroker.ImportFetchResult{Commit: f.commit, ResolvedRef: "refs/heads/main", AccessClass: AccessAuthenticated, Unchanged: true}, nil
	})
	before, err := os.ReadFile(f.store.RecordPath(f.entry.Handle))
	if err != nil {
		t.Fatal(err)
	}
	// Another holder of the store lock must not stop an unmoved branch from being selected.
	var sel LaunchSelection
	var ok bool
	var selErr error
	if err := f.store.WithLock(func() error {
		done := make(chan struct{})
		go func() {
			defer close(done)
			sel, ok, selErr = f.store.SelectUnchanged(context.Background(), f.entry, f.authority)
		}()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Fatal("SelectUnchanged waited for the store lock held by another holder")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if selErr != nil || !ok || sel.Resolution.Commit != f.commit || sel.Warning != "" {
		t.Fatalf("SelectUnchanged = (%+v, %v, %v), want the recorded commit", sel, ok, selErr)
	}
	if calls != 1 || !got.ListOnly || got.UnchangedIf != f.commit {
		t.Fatalf("branch check calls = %d with %+v, want one listing-only check against %s", calls, got, f.commit)
	}
	after, err := os.ReadFile(f.store.RecordPath(f.entry.Handle))
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatal("an unmoved branch rewrote its record")
	}
}

func TestPinAndTagWithUsableRecordContactNoRemote(t *testing.T) {
	f := newLaunchCheckFixture(t, 3*time.Minute)
	pinned := config.SkillImport{Handle: "pinned", Git: f.entry.Git, Rev: f.commit, Ref: "main", Path: "skills"}
	tagged := config.SkillImport{Handle: "tagged", Git: f.entry.Git, Ref: "v1", Path: "skills"}
	for _, e := range []config.SkillImport{pinned, tagged} {
		record := Resolution{Version: resolutionVersion, Handle: e.Handle, Git: e.Git, Rev: e.Rev, Ref: e.Ref,
			ResolvedRef: "refs/tags/v1", Repo: "fixture.test/o/r", Commit: f.commit, AccessClass: AccessAuthenticated,
			ResolvedAt: f.now.Add(-time.Minute)}
		if e.Rev != "" {
			record.ResolvedRef = ""
		}
		if err := f.store.WriteResolution(record); err != nil {
			t.Fatal(err)
		}
		swapImportFetch(t, func(context.Context, gitbroker.ImportFetchRequest) (gitbroker.ImportFetchResult, error) {
			t.Fatalf("%s with a usable record made a transport call", e.Handle)
			return gitbroker.ImportFetchResult{}, nil
		})
		sel, ok, err := f.store.SelectUnchanged(context.Background(), e, f.authority)
		if err != nil || !ok || sel.Resolution.Commit != f.commit {
			t.Fatalf("%s SelectUnchanged = (%+v, %v, %v), want the recorded commit", e.Handle, sel, ok, err)
		}
	}
}

func TestMovedOrUnusableSelectionFallsThroughToSelectLaunch(t *testing.T) {
	f := newLaunchCheckFixture(t, 3*time.Minute)
	swapImportFetch(t, func(context.Context, gitbroker.ImportFetchRequest) (gitbroker.ImportFetchResult, error) {
		return gitbroker.ImportFetchResult{Commit: "1111111111111111111111111111111111111111", ResolvedRef: "refs/heads/main", AccessClass: AccessAuthenticated}, nil
	})
	if _, ok, err := f.store.SelectUnchanged(context.Background(), f.entry, f.authority); ok || err != nil {
		t.Fatalf("moved branch SelectUnchanged = (ok %v, %v), want fall-through", ok, err)
	}
	// A record whose commit is not stored is unusable: the step falls through without asking the remote.
	missing := f.entry
	missing.Handle = "missing"
	if err := f.store.WriteResolution(Resolution{Version: resolutionVersion, Handle: missing.Handle, Git: missing.Git,
		Ref: missing.Ref, ResolvedRef: "refs/heads/main", Repo: "fixture.test/o/r",
		Commit: "2222222222222222222222222222222222222222", AccessClass: AccessAuthenticated, ResolvedAt: f.now}); err != nil {
		t.Fatal(err)
	}
	swapImportFetch(t, func(context.Context, gitbroker.ImportFetchRequest) (gitbroker.ImportFetchResult, error) {
		t.Fatal("an unusable record made a transport call before SelectLaunch")
		return gitbroker.ImportFetchResult{}, nil
	})
	if _, ok, err := f.store.SelectUnchanged(context.Background(), missing, f.authority); ok || err != nil {
		t.Fatalf("unusable record SelectUnchanged = (ok %v, %v), want fall-through", ok, err)
	}
}

func TestFailedBranchCheckKeepsTheRecordedCommitWithoutASecondRequest(t *testing.T) {
	f := newLaunchCheckFixture(t, 3*time.Minute)
	calls := 0
	swapImportFetch(t, func(context.Context, gitbroker.ImportFetchRequest) (gitbroker.ImportFetchResult, error) {
		calls++
		return gitbroker.ImportFetchResult{}, errors.New("remote timed out")
	})
	sel, ok, err := f.store.SelectUnchanged(context.Background(), f.entry, f.authority)
	if err != nil || !ok || sel.Resolution.Commit != f.commit || sel.Warning == "" {
		t.Fatalf("failed check SelectUnchanged = (%+v, %v, %v), want the recorded commit with a warning", sel, ok, err)
	}
	if calls != 1 {
		t.Fatalf("failed check made %d remote requests, want one", calls)
	}
}

func TestRefusedAccessIsDecidedOnceAndNoRemoteIsContacted(t *testing.T) {
	f := newLaunchCheckFixture(t, 3*time.Minute)
	swapImportFetch(t, func(context.Context, gitbroker.ImportFetchRequest) (gitbroker.ImportFetchResult, error) {
		t.Fatal("a refused import contacted the remote")
		return gitbroker.ImportFetchResult{}, nil
	})
	refused := f.authority
	refused.ApprovedRemotes = nil
	if _, ok, err := f.store.SelectUnchanged(context.Background(), f.entry, refused); !ok || err == nil {
		t.Fatalf("refused SelectUnchanged = (ok %v, %v), want a withheld selection", ok, err)
	}
}
