package check

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/nixchildren"
	"github.com/mschulkind-oss/yolo-jail/internal/procgroup/procgrouptest"
)

const (
	grandchildSignalChildEnv = "YOLO_CHECK_GRANDCHILD_SIGNAL_CHILD"
	grandchildSignalProgEnv  = "YOLO_CHECK_GRANDCHILD_SIGNAL_PROG"
)

// TestASignalToCheckEndsItsProbesGrandchild: a SIGTERM sent to a check alone, while its non-nix probe
// (a git-like program leading its own group) runs, ends that group's grandchild too. The check runs
// in a child process under the production signal arm (nixchildren.StopOnSignal, which Check arms),
// and the signal is sent to that child's pid only.
func TestASignalToCheckEndsItsProbesGrandchild(t *testing.T) {
	if os.Getenv(grandchildSignalChildEnv) == "1" {
		defer nixchildren.StopOnSignal()()
		realExec([]string{os.Getenv(grandchildSignalProgEnv)}, "", nil, time.Minute)
		os.Exit(0)
	}
	h := procgrouptest.NewHolder(t)
	prog := filepath.Join(t.TempDir(), "git")
	if err := os.WriteFile(prog, []byte(fmt.Sprintf("#!/bin/sh\nsleep 600 3>'%s'\n", h.Path)), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestASignalToCheckEndsItsProbesGrandchild$")
	cmd.Env = append(os.Environ(), grandchildSignalChildEnv+"=1", grandchildSignalProgEnv+"="+prog)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = cmd.Wait()
	}()
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	procgrouptest.AwaitGrandchildEnd(t, h, func() {
		if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
			t.Fatal(err)
		}
	}, done)
}
