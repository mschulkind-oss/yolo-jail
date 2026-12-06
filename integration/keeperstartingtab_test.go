package integration

// keeperstartingtab_test.go is the end-to-end pin on JL-D90 (settling OQ-JL10's starting-tab
// case, docs/reference/jail-keeper.md): when the tab that is starting a container
// jail receives SIGINT after the keeper has released the launch lock and another tab has already
// joined (holding the session lock), the keeper finishes starting the jail for the waiting tab,
// marks unbegun provisioning abandoned at ready (`yolo-entrypoint --yolo-abandon-provisioning`),
// the waiting tab takes over provisioning well under claimWaitLimit (2 min) and runs its command,
// and the jail tears down once that second tab exits.

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// TestStartingTabSIGINTAfterLaunchLockReleaseKeepsJailForWaitingTab starts a fresh launch, holds
// it paused (SIGSTOP) right after its keeper starts so it stays in its pre-ready arm, and starts a
// second terminal session of the same workspace. Once the second tab has attached (proving the
// keeper released the launch lock at awaitRunning and the second tab holds the session lock), the
// first tab receives SIGINT + SIGCONT. The first tab must exit 130 promptly saying the jail stays
// up, the second tab must take over provisioning well under claimWaitLimit (2 min) and run its
// command, and the keeper and container must tear down once the second tab exits.
func TestStartingTabSIGINTAfterLaunchLockReleaseKeepsJailForWaitingTab(t *testing.T) {
	requireJail(t)
	started := regexp.MustCompile(`Started the background yolo process \(pid (\d+)\)\.`)
	dir := writeProject(t, `{}`)
	cname := jailName(dir)
	logPath := filepath.Join(paths.GlobalStorage(), "logs", "jail-keeper-"+cname+".log")

	// Hold the launch-record lock while stopping the first launch (same barrier as
	// holdAtReadyWithAnother) so the paused first launch never strands the second tab on that lock.
	recordPath := run.MachineLaunchLogPath() + ".lock"
	if err := os.MkdirAll(filepath.Dir(recordPath), 0o755); err != nil {
		t.Fatal(err)
	}
	recordLock, err := os.OpenFile(recordPath, os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer recordLock.Close()
	if err := syscall.Flock(int(recordLock.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatalf("holding the launch-record lock before stopping the launch: %v", err)
	}

	first := startYoloBackground(t, "starting", dir, `echo FIRST-IN-$((1+1)); sleep 600`)
	var m []string
	for deadline := time.Now().Add(jailTimeout()); ; time.Sleep(2 * time.Millisecond) {
		if m = started.FindStringSubmatch(first.combined()); m != nil {
			break
		}
		select {
		case err := <-first.done:
			t.Fatalf("starting launch exited (%v) before its keeper started:\n%s", err, first.combined())
		default:
		}
		if time.Now().After(deadline) {
			t.Fatalf("starting launch did not start its keeper within %s:\n%s", jailTimeout(), first.combined())
		}
	}
	keeper, _ := strconv.Atoi(m[1])
	if err := syscall.Kill(first.pid, syscall.SIGSTOP); err != nil {
		t.Fatalf("stopping the starting launch: %v", err)
	}
	for deadline := time.Now().Add(jailTimeout()); ; time.Sleep(time.Millisecond) {
		stopped, err := readyWindowLaunchStopped(first.pid)
		if err != nil || time.Now().After(deadline) {
			_ = syscall.Kill(first.pid, syscall.SIGCONT)
			t.Fatalf("starting launch did not stop before releasing the record lock (%v):\n%s", err, first.combined())
		}
		if stopped {
			break
		}
	}
	if err := recordLock.Close(); err != nil {
		t.Fatalf("releasing the stopped launch's record barrier: %v", err)
	}

	// Launch the second tab with a terminal so it can take over provisioning once the starting tab
	// is interrupted. Keep it alive until we release it so it still holds the session lock when
	// the starting tab handles SIGINT.
	other := startYoloAtTerminal(t, "waiting", dir,
		`echo WAITING-TAB-OK-$((20+22)); while [ ! -e /workspace/.release-other ]; do sleep 0.05; done`)
	for deadline := time.Now().Add(jailTimeout()); !strings.Contains(other.combined(), "Attaching to "); time.Sleep(10 * time.Millisecond) {
		select {
		case err := <-other.done:
			_ = syscall.Kill(first.pid, syscall.SIGCONT)
			t.Fatalf("waiting tab exited (%v) before attaching:\n%s\nstarting tab:\n%s", err, other.combined(), first.combined())
		default:
		}
		if time.Now().After(deadline) {
			_ = syscall.Kill(first.pid, syscall.SIGCONT)
			t.Fatalf("waiting tab never attached within %s:\n%s\nstarting tab:\n%s", jailTimeout(), other.combined(), first.combined())
		}
	}

	// Interrupt the starting tab while the waiting tab holds the session lock.
	_ = syscall.Kill(first.pid, syscall.SIGINT)
	sent := time.Now()
	if err := syscall.Kill(first.pid, syscall.SIGCONT); err != nil {
		t.Fatalf("resuming starting tab: %v", err)
	}
	if rc := first.wait(t, jailTimeout()); rc != 128+int(syscall.SIGINT) {
		t.Errorf("starting tab exited %d, want %d:\n%s", rc, 128+int(syscall.SIGINT), first.combined())
	}
	const promptBound = 10 * time.Second
	if took := time.Since(sent); took >= promptBound {
		t.Errorf("starting tab took %s to exit after SIGINT (bound %s):\n%s", took.Round(10*time.Millisecond), promptBound, first.combined())
	}
	if !strings.Contains(first.combined(), "stays up") {
		t.Errorf("starting tab did not print stays-up line:\n%s", first.combined())
	}

	// The waiting tab must finish provisioning and print its marker well under claimWaitLimit (2 min).
	const claimTakeoverBound = 45 * time.Second
	for deadline := time.Now().Add(claimTakeoverBound); !strings.Contains(other.combined(), "WAITING-TAB-OK-42"); time.Sleep(20 * time.Millisecond) {
		select {
		case err := <-other.done:
			raw, _ := os.ReadFile(logPath)
			t.Fatalf("waiting tab exited (%v) before printing marker:\n%s\nkeeper log:\n%s", err, other.combined(), raw)
		default:
		}
		if time.Now().After(deadline) {
			raw, _ := os.ReadFile(logPath)
			t.Fatalf("waiting tab did not take over provisioning and print marker within %s:\n%s\nkeeper log:\n%s",
				claimTakeoverBound, other.combined(), raw)
		}
	}

	// Release the waiting tab; once it exits (the last session), the keeper and container must tear down.
	if err := os.WriteFile(filepath.Join(dir, ".release-other"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if otherRC := other.wait(t, jailTimeout()); otherRC != 0 {
		raw, _ := os.ReadFile(logPath)
		t.Fatalf("waiting tab exited %d, want 0:\n%s\nkeeper log:\n%s", otherRC, other.combined(), raw)
	}
	if !awaitProcessGone(keeper, 2*time.Minute) {
		raw, _ := os.ReadFile(logPath)
		t.Fatalf("keeper (pid %d) did not exit after waiting tab left:\n%s", keeper, raw)
	}
	if n := runningContainers(t, cname); n != 0 {
		t.Fatalf("%d containers named %s still running after last session left", n, cname)
	}
}
