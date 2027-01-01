package prune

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
	pruneGrandchildSignalChildEnv = "YOLO_PRUNE_GRANDCHILD_SIGNAL_CHILD"
	pruneGrandchildSignalProgEnv  = "YOLO_PRUNE_GRANDCHILD_SIGNAL_PROG"
)

// TestASignalToPruneEndsItsProbesGrandchild: a SIGTERM sent to prune alone, while its non-nix probe
// (a group-leading program) runs, ends that group's grandchild too. The probe runs in a child process
// under the signal arm Run installs (nixchildren.StopOnSignal).
func TestASignalToPruneEndsItsProbesGrandchild(t *testing.T) {
	if os.Getenv(pruneGrandchildSignalChildEnv) == "1" {
		defer nixchildren.StopOnSignal()()
		realProbeExec([]string{os.Getenv(pruneGrandchildSignalProgEnv)}, time.Minute)
		os.Exit(0)
	}
	h := procgrouptest.NewHolder(t)
	prog := filepath.Join(t.TempDir(), "git")
	if err := os.WriteFile(prog, []byte(fmt.Sprintf("#!/bin/sh\nsleep 600 3>'%s'\n", h.Path)), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestASignalToPruneEndsItsProbesGrandchild$")
	cmd.Env = append(os.Environ(), pruneGrandchildSignalChildEnv+"=1", pruneGrandchildSignalProgEnv+"="+prog)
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
