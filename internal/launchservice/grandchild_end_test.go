package launchservice

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/procgroup/procgrouptest"
)

// TestTerminateEndsTheServicesGroup: a service leads its own group (spawn), so terminate's signal
// reaches the grandchild it forked, which ends with it.
func TestTerminateEndsTheServicesGroup(t *testing.T) {
	h := procgrouptest.NewHolder(t)
	prog := t.TempDir() + "/svc"
	procgrouptest.WriteProgram(t, prog, h, "")
	cmd := exec.Command(prog)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	p := &serviceProcess{cmd: cmd, lifeline: w, exited: make(chan struct{})}
	go func() {
		p.err = cmd.Wait()
		close(p.exited)
	}()
	finished := make(chan struct{})
	procgrouptest.AwaitGrandchildEnd(t, h, func() {
		terminate(p)
		close(finished)
	}, finished)
	_ = os.Remove(prog)
}

// stubReadyWait replaces the readiness wait for the test: spawn ends its wait when expire is
// closed, not after ReadyTimeout, so a test decides when a service that never reports ready is
// given up on.
func stubReadyWait(t *testing.T, expire chan time.Time) {
	t.Helper()
	orig := readyWait
	readyWait = func() <-chan time.Time { return expire }
	t.Cleanup(func() { readyWait = orig })
}

// TestReadyTimeoutEndsTheServicesGrandchild: a service that never reports ready is given up on when
// the readiness wait ends, and terminate ends the grandchild it forked with it. The wait ends only
// after the grandchild is known to run, so the test does not depend on ReadyTimeout's length.
func TestReadyTimeoutEndsTheServicesGrandchild(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	h := procgrouptest.NewHolder(t)
	prog := filepath.Join(t.TempDir(), "svc")
	procgrouptest.WriteProgram(t, prog, h, "")
	expire := make(chan time.Time)
	stubReadyWait(t, expire)
	plan := &Plan{Declared: Declared{Service: "svc", Pack: "p", Cmd: []string{prog}},
		TokenEnv: paths.ServiceCallerTokenEnv("svc"), Token: strings.Repeat("ab", 32)}
	errc := make(chan error, 1)
	started := make(chan struct{})
	go func() {
		defer close(started)
		_, err := Start(plan, nil)
		errc <- err
	}()
	procgrouptest.AwaitGrandchildEnd(t, h, func() { close(expire) }, started)
	err := <-errc
	if err == nil || !strings.Contains(err.Error(), "was not listening within") {
		t.Fatalf("Start must refuse a service that never reports ready, got %v", err)
	}
}

// TestStopBeforeReadyEndsTheRestartedServicesGrandchild: a supervised service that dies is restarted,
// and the restarted process never reports ready. Stop arrives while it is still starting; spawn's
// wait ends on the stop, and terminate ends the restarted process's grandchild with it.
func TestStopBeforeReadyEndsTheRestartedServicesGrandchild(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	mark := filepath.Join(dir, "first-run")
	h := procgrouptest.NewHolder(t)
	prog := filepath.Join(dir, "svc")
	// The first run reports ready and then is a single process (exec), so the test can kill it
	// alone; the restarted run never reports ready and holds the grandchild open.
	body := "#!/bin/sh\n" +
		"if [ -e '" + mark + "' ]; then sleep 600 3>'" + h.Path + "' & wait; fi\n" +
		": > '" + mark + "'\nprintf 'ready svc\\n' >&3\nexec sleep 600\n"
	if err := os.WriteFile(prog, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	expire := make(chan time.Time)
	stubReadyWait(t, expire)
	stubRestartSleep(t, nil)
	plan := &Plan{Declared: Declared{Service: "svc", Pack: "p", Cmd: []string{prog}},
		TokenEnv: paths.ServiceCallerTokenEnv("svc"), Token: strings.Repeat("ab", 32)}
	r, err := Start(plan, nil)
	if err != nil {
		t.Fatal(err)
	}
	var out lockedBuilder
	r.Supervise("claude", &out, "")
	if err := syscall.Kill(r.PID(), syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	stopped := make(chan struct{})
	procgrouptest.AwaitGrandchildEnd(t, h, func() {
		r.Stop()
		close(stopped)
	}, stopped)
}
