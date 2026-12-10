package packsrc

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/testsupport"
)

// TestLocalCloneGitStatusExceedingOldFiveSecondDeadlineSucceedsWhenNotCanceled pins that:
//  1. LocalCopyDeadline is widened significantly beyond the old 5s cap (pinned to 30s).
//  2. Under the old 5s deadline, an expired budget causes git status to fail with the exact
//     timeout error: "its status could not be read (git status did not finish within 5s, so yolo stopped it)".
//  3. Under the widened 30s deadline, git status does not abort after 5s and succeeds cleanly.
func TestLocalCloneGitStatusExceedingOldFiveSecondDeadlineSucceedsWhenNotCanceled(t *testing.T) {
	if LocalCopyDeadline <= 5*time.Second {
		t.Fatalf("LocalCopyDeadline = %v, want > 5s (widened from old 5s threshold)", LocalCopyDeadline)
	}

	t.Run("expired old 5s deadline causes status read failure", func(t *testing.T) {
		f := newLocalCopyFixture(t)
		mctx := newManualDeadlineCtx(context.Background())
		f.store.localBudgetHook = func(parent context.Context, d time.Duration) (budget, context.CancelFunc) {
			return budget{ctx: mctx, d: 5 * time.Second}, func() { mctx.finish(context.Canceled) }
		}

		ready := filepath.Join(t.TempDir(), "status.ready")
		release := filepath.Join(t.TempDir(), "status.release")
		f.store.Env = append(gitTestEnv(), "YOLO_TEST_READY="+ready, "YOLO_TEST_RELEASE="+release)

		var statusPID fixtureProcess
		t.Cleanup(func() {
			mctx.finish(context.Canceled)
			_ = os.WriteFile(release, []byte("release"), 0o600)
			killFixtureProcess(t, statusPID)
		})

		f.store.Git = writeScript(t, pidReadinessShell()+`
for a in "$@"; do
  if [ "$a" = "status" ]; then
    publish_pid_ready "$$"
    while [ ! -e "$YOLO_TEST_RELEASE" ]; do sleep 0.01; done
  fi
done
exec git "$@"
`)

		type runRes struct {
			outcome Outcome
			err     error
		}
		done := make(chan runRes, 1)
		go func() {
			outs, err := f.store.Refresh([]RefreshPack{{Name: "tillr", Source: f.source, Local: f.clone}},
				RefreshOptions{LockPath: f.lock, Now: func() time.Time { return f.now }})
			if err != nil {
				done <- runRes{err: err}
				return
			}
			done <- runRes{outcome: outs[0]}
		}()

		pid, err := awaitFixturePID(ready, testsupport.ReadinessBudget(t))
		if err != nil {
			mctx.finish(context.Canceled)
			_ = os.WriteFile(release, []byte("release"), 0o600)
			t.Fatal(err)
		}
		statusPID = pid

		// Expire the old 5s deadline while status is in-flight.
		mctx.finish(context.DeadlineExceeded)
		_ = os.WriteFile(release, []byte("release"), 0o600)

		select {
		case res := <-done:
			if res.err != nil {
				t.Fatalf("Refresh: %v", res.err)
			}
			d := res.outcome.Local
			if d == nil {
				t.Fatal("decision is nil")
			}
			if d.Copy != CopyOrigin {
				t.Errorf("Copy = %s, want %s on expired deadline", d.Copy, CopyOrigin)
			}
			if !d.Warn {
				t.Errorf("Warn = false, want true")
			}
			if want := "git status did not finish within 5s"; !strings.Contains(d.Line, want) {
				t.Errorf("Line = %q, want containing %q", d.Line, want)
			}
		case <-time.After(testsupport.ReadinessBudget(t)):
			t.Fatal("Refresh did not return after deadline expired")
		}
	})

	t.Run("widened deadline succeeds beyond old 5s cap", func(t *testing.T) {
		f := newLocalCopyFixture(t)
		var observedBudget time.Duration
		f.store.localBudgetHook = func(parent context.Context, d time.Duration) (budget, context.CancelFunc) {
			observedBudget = d
			ctx, cancel := context.WithTimeout(parent, d)
			return budget{ctx: ctx, d: d}, cancel
		}

		// When git status runs under the widened deadline, it completes normally without being aborted by the old 5s cap.
		out := f.launch(t, f.source, f.clone)
		if observedBudget != LocalCopyDeadline || observedBudget <= 5*time.Second {
			t.Errorf("observed budget = %v, want LocalCopyDeadline (%v > 5s)", observedBudget, LocalCopyDeadline)
		}
		d := out.Local
		if d == nil {
			t.Fatal("decision is nil")
		}
		if d.Copy != CopyWorkingTree {
			t.Errorf("Copy = %s, want %s (clone is usable)", d.Copy, CopyWorkingTree)
		}
		if d.Warn {
			t.Errorf("Warn = true (%q), want false", d.Line)
		}
		if strings.Contains(d.Line, "did not finish within") {
			t.Errorf("Line unexpectedly timed out: %q", d.Line)
		}
	})
}

// TestLocalCloneGitStatusHonorsParentContextCancellation pins that cancelling the parent context
// (Store.parentCtx) promptly aborts any in-flight git status subprocess.
func TestLocalCloneGitStatusHonorsParentContextCancellation(t *testing.T) {
	f := newLocalCopyFixture(t)
	parentCtx, parentCancel := context.WithCancel(context.Background())
	f.store.Ctx = parentCtx

	ready := filepath.Join(t.TempDir(), "status.ready")
	f.store.Env = append(gitTestEnv(), "YOLO_TEST_READY="+ready)

	var statusPID fixtureProcess
	t.Cleanup(func() {
		parentCancel()
		killFixtureProcess(t, statusPID)
	})

	f.store.Git = writeScript(t, pidReadinessShell()+`
for a in "$@"; do
  if [ "$a" = "status" ]; then
    publish_pid_ready "$$"
    exec sleep 30
  fi
done
exec git "$@"
`)

	type runRes struct {
		outcome Outcome
		err     error
	}
	done := make(chan runRes, 1)
	go func() {
		outs, err := f.store.Refresh([]RefreshPack{{Name: "tillr", Source: f.source, Local: f.clone}},
			RefreshOptions{LockPath: f.lock, Now: func() time.Time { return f.now }})
		if err != nil {
			done <- runRes{err: err}
			return
		}
		done <- runRes{outcome: outs[0]}
	}()

	pid, err := awaitFixturePID(ready, testsupport.ReadinessBudget(t))
	if err != nil {
		parentCancel()
		t.Fatal(err)
	}
	statusPID = pid

	// Cancel parent context while git status is running.
	cancelAt := time.Now()
	parentCancel()

	select {
	case res := <-done:
		if took := time.Since(cancelAt); took >= 2*time.Second {
			t.Errorf("cancellation took %s, want < 2s", took)
		}
		if res.err != nil {
			t.Fatalf("Refresh: %v", res.err)
		}
		d := res.outcome.Local
		if d == nil {
			t.Fatal("decision is nil")
		}
		if d.Copy != CopyOrigin {
			t.Errorf("Copy = %s, want %s (cancelled clone falls back to origin)", d.Copy, CopyOrigin)
		}
		if !d.Warn {
			t.Errorf("Warn = false, want true")
		}
		if !strings.Contains(d.Line, "its status could not be read") {
			t.Errorf("Line = %q, want containing 'its status could not be read'", d.Line)
		}
	case <-time.After(testsupport.ReadinessBudget(t)):
		t.Fatal("Refresh did not return after parent context was canceled")
	}

	if !awaitFixtureStopped(statusPID, testsupport.ReadinessBudget(t)) {
		t.Errorf("git status subprocess %d remained live after parent context cancellation", statusPID.pid)
	}
}
