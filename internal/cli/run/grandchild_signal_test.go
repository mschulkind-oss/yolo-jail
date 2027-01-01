package run

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/procgroup/procgrouptest"
)

const (
	runGrandchildSignalChildEnv = "YOLO_RUN_GRANDCHILD_SIGNAL_CHILD"
	runGrandchildSignalProgEnv  = "YOLO_RUN_GRANDCHILD_SIGNAL_PROG"
)

// TestASignalToRunEndsItsProbesGrandchild: a SIGTERM sent to a launch alone, while its non-nix probe
// (a group-leading program) runs, ends that group's grandchild too. The launch runs in a child
// process under the production launch arm (armLaunchSignalsWith, which the launch guard installs).
func TestASignalToRunEndsItsProbesGrandchild(t *testing.T) {
	if os.Getenv(runGrandchildSignalChildEnv) == "1" {
		armLaunchSignalsWith(nil, os.Exit)
		realExec([]string{os.Getenv(runGrandchildSignalProgEnv)}, "", nil, time.Minute)
		os.Exit(0)
	}
	h := procgrouptest.NewHolder(t)
	prog := filepath.Join(t.TempDir(), "git")
	if err := os.WriteFile(prog, []byte(fmt.Sprintf("#!/bin/sh\nsleep 600 3>'%s'\n", h.Path)), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestASignalToRunEndsItsProbesGrandchild$")
	cmd.Env = append(os.Environ(), runGrandchildSignalChildEnv+"=1", runGrandchildSignalProgEnv+"="+prog)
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
