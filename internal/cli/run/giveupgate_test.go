package run

import (
	"bufio"
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// notifyWriter buffers writes and signals ch on the first write containing substr,
// allowing event-driven synchronization without sleeps.
type notifyWriter struct {
	mu     sync.Mutex
	buf    bytes.Buffer
	substr string
	ch     chan struct{}
	once   sync.Once
}

func (w *notifyWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	n, err := w.buf.Write(p)
	matched := strings.Contains(w.buf.String(), w.substr)
	w.mu.Unlock()
	if matched {
		w.once.Do(func() { close(w.ch) })
	}
	return n, err
}

func (w *notifyWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.String()
}

// TestEnumeratedLifecycleBoundedWaitsReportOnGiveUp is the DB-D4 enumerated-list
// call-site regression gate (docs/design/diagnostics-past-the-boundary.md §4.4, DB-D4).
// Every bounded wait in lifecycle and teardown paths is listed here and exercised through
// its production call site so deleting a report fails this test.
//
// The companion entry for supervisor.waitTimeout is pinned live through supervisor.Run in
// internal/supervisor/supervisorlog_test.go
// (TestSupervisorWaitTimeoutReportsUnsettledDaemonsToSupervisorLog).
func TestEnumeratedLifecycleBoundedWaitsReportOnGiveUp(t *testing.T) {
	cases := []struct {
		name string
		run  func(t *testing.T)
	}{
		{
			name: "loopholesruntime.awaitFrontClosed",
			run: func(t *testing.T) {
				var stderr bytes.Buffer
				o := &Options{Stderr: &stderr}
				neverClosed := make(chan struct{})
				o.awaitFrontClosed("host service", "demo", "/tmp/demo.endpoint", neverClosed, 10*time.Millisecond)
				got := stderr.String()
				for _, want := range []string{"Warning:", "demo", "did not close within", "/tmp/demo.endpoint"} {
					if !strings.Contains(got, want) {
						t.Errorf("awaitFrontClosed output missing %q: %q", want, got)
					}
				}
			},
		},
		{
			name: "loopholesruntime.killServiceGroup",
			run: func(t *testing.T) {
				cmd := exec.Command("sh", "-c", `trap "" TERM; printf "ready\n"; sleep 60`)
				cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
				pr, err := cmd.StdoutPipe()
				if err != nil {
					t.Fatalf("StdoutPipe: %v", err)
				}
				if err := cmd.Start(); err != nil {
					t.Fatalf("Start: %v", err)
				}
				exited := make(chan struct{})
				go func() {
					defer close(exited)
					_ = cmd.Wait()
				}()
				t.Cleanup(func() {
					if cmd.Process != nil {
						_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
					}
					select {
					case <-exited:
					case <-time.After(5 * time.Second):
					}
				})

				// Wait for the child to install its SIGTERM trap (event-driven).
				line, err := bufio.NewReader(pr).ReadString('\n')
				if err != nil || !strings.Contains(line, "ready") {
					t.Fatalf("child readiness: line=%q err=%v", line, err)
				}

				var stderr bytes.Buffer
				o := &Options{Stderr: &stderr}
				killServiceGroup(o.pr(&stderr), "stubborn-svc", 20*time.Millisecond, cmd, exited)

				select {
				case <-exited:
				case <-time.After(5 * time.Second):
					t.Fatal("killServiceGroup did not kill the stubborn process group")
				}
				got := stderr.String()
				for _, want := range []string{"Warning:", "stubborn-svc", "ignored SIGTERM"} {
					if !strings.Contains(got, want) {
						t.Errorf("killServiceGroup output missing %q: %q", want, got)
					}
				}
			},
		},
		{
			name: "flock.holdLaunchLock production waiting notice wiring",
			run: func(t *testing.T) {
				t.Setenv("XDG_DATA_HOME", t.TempDir())
				ws := t.TempDir()
				cname := "yolo-gate-launch-lock"
				lockPath := launchLockPath(cname)
				if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
					t.Fatalf("mkdir lock dir: %v", err)
				}
				holder, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o644)
				if err != nil {
					t.Fatalf("open lock file: %v", err)
				}
				if err := syscall.Flock(int(holder.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
					holder.Close()
					t.Fatalf("flock holder: %v", err)
				}
				released := false
				release := func() {
					if !released {
						released = true
						_ = syscall.Flock(int(holder.Fd()), syscall.LOCK_UN)
						_ = holder.Close()
					}
				}
				t.Cleanup(release)

				nw := &notifyWriter{substr: "Waiting for concurrent jail launch", ch: make(chan struct{})}
				o := &Options{Workspace: ws, Stderr: nw}
				done := make(chan struct{})
				go func() {
					defer close(done)
					o.holdLaunchLock(cname)
					o.releaseLaunchLock()
				}()

				select {
				case <-nw.ch:
				case <-time.After(5 * time.Second):
					release()
					t.Fatalf("holdLaunchLock did not emit waiting notice while lock was held; stderr=%q", nw.String())
				}
				release()
				select {
				case <-done:
				case <-time.After(5 * time.Second):
					t.Fatal("holdLaunchLock did not return after lock release")
				}
			},
		},
		{
			name: "keeperspawn.takeArrivalLock production waiting notice wiring",
			run: func(t *testing.T) {
				t.Setenv("XDG_DATA_HOME", t.TempDir())
				ws := t.TempDir()
				key := "gate-arrival-lock-key"
				lockPath := arrivalLockPath(key)
				if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
					t.Fatalf("mkdir arrival lock dir: %v", err)
				}
				holder, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o644)
				if err != nil {
					t.Fatalf("open arrival lock file: %v", err)
				}
				if err := syscall.Flock(int(holder.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
					holder.Close()
					t.Fatalf("flock holder: %v", err)
				}
				released := false
				release := func() {
					if !released {
						released = true
						_ = syscall.Flock(int(holder.Fd()), syscall.LOCK_UN)
						_ = holder.Close()
					}
				}
				t.Cleanup(release)

				nw := &notifyWriter{substr: "Waiting for concurrent jail launch", ch: make(chan struct{})}
				o := &Options{Workspace: ws, Stderr: nw}
				done := make(chan struct{})
				go func() {
					defer close(done)
					lk := o.takeArrivalLock(key)
					lk.Close()
				}()

				select {
				case <-nw.ch:
				case <-time.After(5 * time.Second):
					release()
					t.Fatalf("takeArrivalLock did not emit waiting notice while lock was held; stderr=%q", nw.String())
				}
				release()
				select {
				case <-done:
				case <-time.After(5 * time.Second):
					t.Fatal("takeArrivalLock did not return after lock release")
				}
			},
		},
		{
			name: "run.go fallback acquireWorkspaceLock wires waiting notice",
			run: func(t *testing.T) {
				src, err := os.ReadFile("run.go")
				if err != nil {
					t.Fatalf("read run.go: %v", err)
				}
				idx := strings.Index(string(src), "acquireWorkspaceLock(")
				if idx < 0 {
					t.Fatal("run.go does not call acquireWorkspaceLock")
				}
				window := string(src[idx:])
				if len(window) > 400 {
					window = window[:400]
				}
				if !strings.Contains(window, "waiting:") {
					t.Errorf("run.go acquireWorkspaceLock call site does not wire lockNotices.waiting:\n%s", window)
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, tc.run)
	}
}
