package packsrc

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// launchfrozen_test.go pins the launch's O(1) fast path for frozen packs at the store: a
// commit-pinned refresh that succeeded is held (no git, no network), and every doubt is a miss.
// The call site (run.refreshConfiguredPacks) is pinned in internal/cli/run/packrefresh_test.go.

// refreshAndRecord is what a launch does: refresh the packs, then record the frozen stamp.
func (f *refreshFixture) refreshAndRecord(t *testing.T, packs ...RefreshPack) {
	t.Helper()
	outs, err := f.store.Refresh(packs, RefreshOptions{LockPath: f.lock, Now: func() time.Time { return f.now }})
	f.store.RecordLaunchFrozen(packs, f.lock, outs, err)
}

func TestLaunchFrozenHoldsAPinnedCommitWithoutGit(t *testing.T) {
	f := newRefreshFixture(t)
	sha := f.head(t)
	packs := []RefreshPack{{Name: "p", Source: f.source(sha)}}
	f.refreshAndRecord(t, packs...)
	f.breakRemote(t)
	if !f.store.LaunchFrozenHeld(packs, f.lock) {
		t.Fatal("a pinned commit whose refresh succeeded is not held: the warm launch would refresh again")
	}
}

func TestLaunchFrozenNeverHoldsABranchPack(t *testing.T) {
	f := newRefreshFixture(t)
	packs := []RefreshPack{{Name: "p", Source: f.source("main")}}
	f.refreshAndRecord(t, packs...)
	if f.store.LaunchFrozenHeld(packs, f.lock) {
		t.Fatal("a branch pack is held: LPC-D1 requires a branch to be probed at every launch")
	}
}

func TestLaunchFrozenMissesWhenTheLockfileChanges(t *testing.T) {
	f := newRefreshFixture(t)
	sha := f.head(t)
	packs := []RefreshPack{{Name: "p", Source: f.source(sha)}}
	f.refreshAndRecord(t, packs...)
	if err := os.WriteFile(f.lock, []byte(`{"schema":1,"packs":{}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if f.store.LaunchFrozenHeld(packs, f.lock) {
		t.Fatal("a changed lockfile is held: the stamp must bind the lockfile's bytes")
	}
}

func TestLaunchFrozenMissesWhenTheMirrorIsGone(t *testing.T) {
	f := newRefreshFixture(t)
	sha := f.head(t)
	packs := []RefreshPack{{Name: "p", Source: f.source(sha)}}
	f.refreshAndRecord(t, packs...)
	if err := os.RemoveAll(filepath.Dir(f.store.mirrorPath(f.repo))); err != nil {
		t.Fatal(err)
	}
	if f.store.LaunchFrozenHeld(packs, f.lock) {
		t.Fatal("a pack with no mirror is held: nothing can stand in for it, so it must be fetched")
	}
}

func TestLaunchFrozenRecordsNothingAfterAFailedRefresh(t *testing.T) {
	f := newRefreshFixture(t)
	sha := f.head(t)
	packs := []RefreshPack{{Name: "p", Source: f.source(sha)}}
	f.refreshAndRecord(t, packs...)
	f.store.RecordLaunchFrozen(packs, f.lock, nil, os.ErrDeadlineExceeded)
	if f.store.LaunchFrozenHeld(packs, f.lock) {
		t.Fatal("a failed refresh left the stamp in place, so the next launch skipped the refresh it owed")
	}
}
