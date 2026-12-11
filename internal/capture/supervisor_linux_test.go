//go:build linux

package capture

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// A CANCELLED CAPTURE WHOSE SUPERVISOR NEVER ANSWERS FAILS CLOSED, within a bound: the installer
// stops its own supervisor, so descendant ownership is unknown, and the capture neither waits
// forever nor publishes a manifest. The wait is shrunk (supervisorCancelWait); the production
// one is the supervisor's own cleanup bound and a second.
func TestProgramCaptureDriverCancellationWithStoppedSupervisorFailsClosed(t *testing.T) {
	saved := supervisorCancelWait
	supervisorCancelWait = 200 * time.Millisecond
	t.Cleanup(func() { supervisorCancelWait = saved })
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	out := filepath.Join(t.TempDir(), "out")
	start := time.Now()
	_, err := Run(Options{Context: ctx, Home: t.TempDir(), Out: out, Artifacts: []string{".local/bin/probe"},
		Command: []string{"/bin/sh", "-c", `kill -STOP $PPID`}})
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 7*time.Second {
		t.Fatalf("stopped ownership: %v after %v", err, time.Since(start))
	}
	if _, err := os.Stat(ManifestPath(out)); !os.IsNotExist(err) {
		t.Fatal("unknown ownership published manifest")
	}
}

// readyWriter signals once a line "ready <pid>" has been written, so a test cancels on the event
// (the descendant exists) rather than after a delay.
type readyWriter struct {
	mu    sync.Mutex
	buf   []byte
	ready chan int
	sent  bool
}

func (w *readyWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.buf = append(w.buf, p...)
	if !w.sent {
		if i := bytes.IndexByte(w.buf, '\n'); i >= 0 {
			f := strings.Fields(string(w.buf[:i]))
			if len(f) == 2 && f[0] == "ready" {
				if pid, err := strconv.Atoi(f[1]); err == nil {
					w.sent = true
					w.ready <- pid
				}
			}
		}
	}
	return len(p), nil
}

func processGone(pid int) bool {
	if errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
		return true
	}
	st, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return true
	}
	i := bytes.LastIndexByte(st, ')')
	return i >= 0 && i+2 < len(st) && st[i+2] == 'Z'
}

// A CANCELLED SUPERVISED INSTALLER LEAVES NO ESCAPED DESCENDANT: a program the installer detached from its
// own process (a double fork, so it is reparented away) is still the supervisor's to kill, the cancelled capture returns the
// context's error promptly, and no manifest is written. Cancelled on the descendant's readiness line.
func TestProgramCaptureDriverCancellationKillsDetachedDescendants(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	w := &readyWriter{ready: make(chan int, 1)}
	out := filepath.Join(t.TempDir(), "out")
	type result struct{ err error }
	done := make(chan result, 1)
	go func() {
		_, err := Run(Options{Context: ctx, Home: t.TempDir(), Out: out, Artifacts: []string{".local/bin/probe"}, Stdout: w,
			Command: []string{"/bin/sh", "-c", `(sh -c 'echo ready $$; exec sleep 300' &); exec sleep 300`}})
		done <- result{err}
	}()
	var pid int
	select {
	case pid = <-w.ready:
	case r := <-done:
		t.Fatalf("capture ended before the descendant was ready: %v", r.err)
	case <-time.After(30 * time.Second):
		t.Fatal("descendant never reported ready")
	}
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
	cancel()
	select {
	case r := <-done:
		if !errors.Is(r.err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", r.err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("cancelled capture never returned")
	}
	if !processGone(pid) {
		t.Fatalf("detached descendant %d survived the cancelled capture", pid)
	}
	if _, err := os.Stat(ManifestPath(out)); !os.IsNotExist(err) {
		t.Fatal("cancelled capture published a manifest")
	}
}
