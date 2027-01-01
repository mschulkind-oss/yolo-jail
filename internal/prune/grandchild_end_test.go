package prune

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/procgroup/procgrouptest"
	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
)

// TestRealProbeExecTimeoutEndsTheGrandchild: a timed-out probe's grandchild ends with it.
func TestRealProbeExecTimeoutEndsTheGrandchild(t *testing.T) {
	h := procgrouptest.NewHolder(t)
	prog := filepath.Join(t.TempDir(), "probe")
	procgrouptest.WriteProgram(t, prog, h, "")
	done := make(chan struct{})
	go func() {
		defer close(done)
		realProbeExec([]string{prog}, 300*time.Millisecond)
	}()
	procgrouptest.AwaitGrandchildEnd(t, h, func() {}, done)
}

// TestRealProbeExecTimeoutOfAContainerRuntimeKeepsItsGrandchild: a stand-in podman's grandchild
// survives the timeout, which kills the started process alone (procgroup.ContainerRuntime).
func TestRealProbeExecTimeoutOfAContainerRuntimeKeepsItsGrandchild(t *testing.T) {
	mark := filepath.Join(t.TempDir(), "mark")
	path := filepath.Join(t.TempDir(), "podman")
	script := "#!/bin/sh\n(sleep 1; : > " + shquote.Quote(mark) + ") >/dev/null 2>&1 &\nexec sleep 60\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if res := realProbeExec([]string{path}, 300*time.Millisecond); res.Ran {
		t.Fatalf("result = %+v, want the probe degraded by its timeout", res)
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
