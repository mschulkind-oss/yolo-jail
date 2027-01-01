package run

import (
	"encoding/json"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/perf"
)

// TestFinalizeEndsAnOpenHousekeepingSlotAsCancelledByProcessExit pins that a housekeeping slot still
// running when the launcher returns is closed on the trace by InvocationScope.Finalize, as cancelled
// by process exit, rather than left open. The slot is paused inside its hook, so Finalize runs while
// the span is open; the slot's own End then finds the span already ended.
func TestFinalizeEndsAnOpenHousekeepingSlotAsCancelledByProcessExit(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	o := goldenOptions("/ws", t.TempDir())
	recordingOn(o)
	o.InvocationScope = NewInvocationScope()
	o.HousekeepingBudget = time.Nanosecond
	o.initPerf("yolo-ws-abcd1234")
	o.initLauncherTrace()
	if o.InvocationScope.claim == nil {
		t.Fatal("no launcher trace was acquired")
	}
	entered := make(chan struct{})
	release := make(chan struct{})
	o.HousekeepingSlotHook = func() {
		close(entered)
		<-release
	}
	var done sync.WaitGroup
	done.Add(1)
	go func() {
		defer done.Done()
		o.runHousekeeping("podman", reclaimConsent{}, "yolo-test")
	}()
	<-entered
	o.InvocationScope.Finalize()
	close(release)
	done.Wait()

	tt := readLaunchTrace(t)
	var found bool
	for _, m := range tt.lane {
		if m["k"] != "end" || m["name"] != "housekeeping.slot" {
			continue
		}
		found = true
		attrs, _ := m["attrs"].(map[string]any)
		if attrs["status"] != "cancelled" || attrs["reason"] != "process_exit" {
			b, _ := json.Marshal(m)
			t.Fatalf("housekeeping.slot ended without cancelled/process_exit: %s", b)
		}
	}
	if !found {
		t.Fatal("housekeeping.slot was never closed on the trace")
	}
}

// TestShutdownOOMCheckSpanOnlyOnExit137 pins that shutdown.oom_check is emitted for a 137 exit and
// not for any other exit status of a session that did not see its jail end.
func TestShutdownOOMCheckSpanOnlyOnExit137(t *testing.T) {
	for _, tc := range []struct {
		rc   int
		want bool
	}{{137, true}, {1, false}, {0, false}} {
		names := endSessionSpanNames(t, tc.rc)
		got := false
		for _, n := range names {
			if n == "shutdown.oom_check" {
				got = true
			}
		}
		if got != tc.want {
			t.Errorf("rc=%d: shutdown.oom_check emitted=%t, want %t (spans %v)", tc.rc, got, tc.want, names)
		}
	}
}

// endSessionSpanNames runs an unkept jail's quitting session with rc and returns the names of the
// spans it ended, in order.
func endSessionSpanNames(t *testing.T, rc int) []string {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	emptyLoopholeDirs(t)
	const cname = "yolo-oom-span"
	if err := writeKeeperRecord(cname, keeperRecord{PID: 999999}); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(ownerPIDDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ownerPIDFile(cname), []byte("999999\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	session, _, err := takeSessionLock(cname)
	if err != nil {
		t.Fatal(err)
	}
	o := goldenOptions("/ws", t.TempDir())
	o.sessionLock = session
	o.Exec = func(argv []string, _ string, _ []string, _ time.Duration) ExecResult {
		if len(argv) > 1 && argv[1] == "ps" {
			return ExecResult{Ran: true, Stdout: "abc123\n"}
		}
		return ExecResult{Ran: true}
	}
	var mu sync.Mutex
	var names []string
	o.Perf = perf.New(nil, func(e perf.Event) {
		if e.Kind == perf.KindEnd {
			mu.Lock()
			names = append(names, e.Name)
			mu.Unlock()
		}
	})
	o.endSession(cname, "podman", rc, time.Now(), 0, false)
	mu.Lock()
	defer mu.Unlock()
	return append([]string(nil), names...)
}

// TestSlotSpanStartedAfterFinalizeLeavesNoOpenSpan pins the ordering Finalize must win against a
// slot that starts as the launcher returns: span creation and registration happen under the scope
// lock, so a slot that asks for its span once Finalize has closed the trace gets none. A span that
// started there would emit an unmatched start, since the writer is already closed.
func TestSlotSpanStartedAfterFinalizeLeavesNoOpenSpan(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	o := goldenOptions("/ws", t.TempDir())
	recordingOn(o)
	o.InvocationScope = NewInvocationScope()
	o.initPerf("yolo-ws-abcd1234")
	o.initLauncherTrace()
	if o.InvocationScope.claim == nil {
		t.Fatal("no launcher trace was acquired")
	}
	o.InvocationScope.Finalize()
	if sp := o.startSlotSpan(); sp != nil {
		t.Fatal("a housekeeping slot span started after the trace was finalized")
	}

	tt := readLaunchTrace(t)
	for _, m := range tt.lane {
		if m["name"] == "housekeeping.slot" {
			b, _ := json.Marshal(m)
			t.Fatalf("housekeeping.slot reached the trace after Finalize: %s", b)
		}
	}
}

// TestSlotSpanBeforeFinalizeIsRegistered pins the other side of the same ordering: a slot span
// started while the scope is open is registered, so Finalize ends it.
func TestSlotSpanBeforeFinalizeIsRegistered(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	o := goldenOptions("/ws", t.TempDir())
	recordingOn(o)
	o.InvocationScope = NewInvocationScope()
	o.initPerf("yolo-ws-abcd1234")
	o.initLauncherTrace()
	if o.InvocationScope.claim == nil {
		t.Fatal("no launcher trace was acquired")
	}
	sp := o.startSlotSpan()
	if sp == nil {
		t.Fatal("no housekeeping slot span started while the scope was open")
	}
	o.InvocationScope.Finalize()

	tt := readLaunchTrace(t)
	var started, ended bool
	for _, m := range tt.lane {
		if m["name"] != "housekeeping.slot" {
			continue
		}
		switch m["k"] {
		case "start":
			started = true
		case "end":
			ended = true
			attrs, _ := m["attrs"].(map[string]any)
			if attrs["status"] != "cancelled" || attrs["reason"] != "process_exit" {
				b, _ := json.Marshal(m)
				t.Fatalf("housekeeping.slot ended without cancelled/process_exit: %s", b)
			}
		}
	}
	if !started || !ended {
		t.Fatalf("housekeeping.slot start=%t end=%t; want both on the trace", started, ended)
	}
}
