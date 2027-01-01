package launchservice

import (
	"os"
	"os/exec"
	"syscall"
	"testing"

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
