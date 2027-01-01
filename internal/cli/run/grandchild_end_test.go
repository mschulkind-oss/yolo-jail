package run

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/procgroup/procgrouptest"
	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
)

// TestRealExecTimeoutEndsTheGrandchild: a timed-out probe's grandchild ends with it, since the
// call ends the whole process group (procgroup.KillTree), not the probe alone.
func TestRealExecTimeoutEndsTheGrandchild(t *testing.T) {
	h := procgrouptest.NewHolder(t)
	prog := filepath.Join(t.TempDir(), "probe")
	procgrouptest.WriteProgram(t, prog, h, "")
	done := make(chan struct{})
	go func() {
		defer close(done)
		realExec([]string{prog}, "", nil, 300*time.Millisecond)
	}()
	procgrouptest.AwaitGrandchildEnd(t, h, func() {}, done)
}

// TestRealExecTimeoutOfAContainerRuntimeKeepsItsGrandchild: a container runtime keeps only the
// process it started killed at the timeout (procgroup.ContainerRuntime), so its grandchild, here
// a stand-in podman's, runs on past the call and writes its mark.
func TestRealExecTimeoutOfAContainerRuntimeKeepsItsGrandchild(t *testing.T) {
	mark := filepath.Join(t.TempDir(), "mark")
	script := "(sleep 1; : > " + shquote.Quote(mark) + ") >/dev/null 2>&1 & exec sleep 60"
	res, _ := realExecWithin(t, 10*time.Second, []string{containerStandIn(t, script)}, 300*time.Millisecond)
	if !res.Timeout {
		t.Fatalf("result = %+v, want a timeout", res)
	}
	for give := time.Now().Add(10 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if _, err := os.Stat(mark); err == nil {
			return
		}
		if time.Now().After(give) {
			t.Fatal("the stand-in podman's grandchild did not survive the timeout")
		}
	}
}
