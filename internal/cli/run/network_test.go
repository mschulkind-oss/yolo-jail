package run

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"testing"
	"time"
)

func TestStartHostPortForwardingEmpty(t *testing.T) {
	o := &Options{}
	fillDefaults(o)
	if got := o.startPortForwards(o.planPortForwards(nil), "c", t.TempDir()); got != nil {
		t.Errorf("expected nil for no forwards, got %v", got)
	}
}

func TestStartHostPortForwardingSpawnsSocat(t *testing.T) {
	// The fake socat lives in hostforwardgate_test.go now that a second test needs
	// it: two hand-written copies of one shell script is the drift this package's
	// shared-predicate comments are about, at the fixture level.
	fakeSocatOnPath(t)

	home := t.TempDir()
	t.Setenv("HOME", home)

	o := &Options{}
	fillDefaults(o)
	socketDir := filepath.Join(t.TempDir(), "yolo-fwd-test")
	procs := o.startPortForwards(o.planPortForwards([]any{8080, "9090:5432"}), "test", socketDir)
	t.Cleanup(func() { cleanupPortForwarding(procs, socketDir) })

	if len(procs) != 2 {
		t.Fatalf("expected 2 socat procs, got %d", len(procs))
	}
	// Both socket files should exist (the fake socat created them).
	for _, port := range []int{8080, 9090} {
		sock := filepath.Join(socketDir, "port-"+strconv.Itoa(port)+".sock")
		if _, err := os.Stat(sock); err != nil {
			t.Errorf("socket %s missing: %v", sock, err)
		}
	}
}

func TestCleanupPortForwardingRemovesDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "yolo-fwd-x")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	cleanupPortForwarding(nil, dir)
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("expected socket dir removed, err=%v", err)
	}
}

func TestCleanupPortForwardingStopsProcsConcurrently(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "yolo-fwd-concurrent")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}

	p1 := &forwardProc{cmd: &exec.Cmd{Process: &os.Process{Pid: 101}}, exited: make(chan struct{})}
	p2 := &forwardProc{cmd: &exec.Cmd{Process: &os.Process{Pid: 102}}, exited: make(chan struct{})}

	var mu sync.Mutex
	sigs := map[*forwardProc][]syscall.Signal{}
	term1 := make(chan struct{})
	term2 := make(chan struct{})

	after := func(time.Duration) <-chan time.Time {
		return make(chan time.Time) // never fires; procs exit cleanly once both receive SIGTERM
	}
	signalProc := func(fp *forwardProc, sig syscall.Signal) {
		mu.Lock()
		sigs[fp] = append(sigs[fp], sig)
		mu.Unlock()
		if sig == syscall.SIGTERM {
			if fp == p1 {
				close(term1)
			} else if fp == p2 {
				close(term2)
			}
		}
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		cleanupPortForwardingWith([]*forwardProc{nil, p1, p2}, dir, 2*time.Second, after, signalProc)
	}()

	// Both procs must receive SIGTERM before either exits; sequential cleanup would deadlock here.
	guard := time.After(5 * time.Second)
	for _, ch := range []chan struct{}{term1, term2} {
		select {
		case <-ch:
		case <-guard:
			t.Fatal("timed out waiting for concurrent SIGTERM to all procs")
		}
	}

	close(p1.exited)
	close(p2.exited)

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for cleanupPortForwardingWith to return")
	}

	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("expected socket dir removed, err=%v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	for _, p := range []*forwardProc{p1, p2} {
		if len(sigs[p]) != 1 || sigs[p][0] != syscall.SIGTERM {
			t.Errorf("proc %v signals = %v, want [SIGTERM]", p.cmd.Process.Pid, sigs[p])
		}
	}
}

func TestCleanupPortForwardingEscalatesToSIGKILLAfterGrace(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "yolo-fwd-grace")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}

	cleanProc := &forwardProc{cmd: &exec.Cmd{Process: &os.Process{Pid: 201}}, exited: make(chan struct{})}
	stubbornProc := &forwardProc{cmd: &exec.Cmd{Process: &os.Process{Pid: 202}}, exited: make(chan struct{})}

	var mu sync.Mutex
	sigs := map[*forwardProc][]syscall.Signal{}
	cleanTerm := make(chan struct{})
	stubbornTerm := make(chan struct{})
	stubbornKill := make(chan struct{})
	graceCh := make(chan time.Time, 1)

	after := func(time.Duration) <-chan time.Time {
		return graceCh
	}
	signalProc := func(fp *forwardProc, sig syscall.Signal) {
		mu.Lock()
		sigs[fp] = append(sigs[fp], sig)
		mu.Unlock()
		switch {
		case fp == cleanProc && sig == syscall.SIGTERM:
			close(cleanTerm)
		case fp == stubbornProc && sig == syscall.SIGTERM:
			close(stubbornTerm)
		case fp == stubbornProc && sig == syscall.SIGKILL:
			close(stubbornKill)
		}
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		cleanupPortForwardingWith([]*forwardProc{cleanProc, stubbornProc}, dir, 2*time.Second, after, signalProc)
	}()

	guard := time.After(5 * time.Second)
	for _, ch := range []chan struct{}{cleanTerm, stubbornTerm} {
		select {
		case <-ch:
		case <-guard:
			t.Fatal("timed out waiting for SIGTERM")
		}
	}

	// cleanProc exits on SIGTERM; stubbornProc ignores it until grace expires.
	close(cleanProc.exited)
	graceCh <- time.Time{}

	select {
	case <-stubbornKill:
	case <-guard:
		t.Fatal("timed out waiting for SIGKILL escalation")
	}

	select {
	case <-done:
	case <-guard:
		t.Fatal("timed out waiting for cleanupPortForwardingWith to return")
	}

	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("expected socket dir removed, err=%v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if got := sigs[cleanProc]; len(got) != 1 || got[0] != syscall.SIGTERM {
		t.Errorf("cleanProc signals = %v, want [SIGTERM]", got)
	}
	if got := sigs[stubbornProc]; len(got) != 2 || got[0] != syscall.SIGTERM || got[1] != syscall.SIGKILL {
		t.Errorf("stubbornProc signals = %v, want [SIGTERM SIGKILL]", got)
	}
}
