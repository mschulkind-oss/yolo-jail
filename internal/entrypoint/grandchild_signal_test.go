package entrypoint

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/procgroup"
	"github.com/mschulkind-oss/yolo-jail/internal/procgroup/procgrouptest"
)

const (
	miseGrandchildSignalChildEnv = "YOLO_MISE_GRANDCHILD_SIGNAL_CHILD"
	miseGrandchildSignalProgEnv  = "YOLO_MISE_GRANDCHILD_SIGNAL_PROG"
)

// TestASignalToTheEntrypointEndsItsMiseUninstallsGrandchild: an interrupt to the entrypoint while its
// mise uninstall runs ends that uninstall's group, and so its grandchild. The uninstall runs in a
// child process under the production arm in runWithTimeout, which miseUninstallTools calls, and the
// child then ends by the signal as before.
func TestASignalToTheEntrypointEndsItsMiseUninstallsGrandchild(t *testing.T) {
	if os.Getenv(miseGrandchildSignalChildEnv) == "1" {
		cmd := exec.Command(os.Getenv(miseGrandchildSignalProgEnv))
		procgroup.LeadGroup(cmd)
		_ = runWithTimeout(cmd, time.Minute)
		os.Exit(0)
	}
	h := procgrouptest.NewHolder(t)
	prog := filepath.Join(t.TempDir(), "mise")
	if err := os.WriteFile(prog, []byte(fmt.Sprintf("#!/bin/sh\nsleep 600 3>'%s'\n", h.Path)), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestASignalToTheEntrypointEndsItsMiseUninstallsGrandchild$")
	cmd.Env = append(os.Environ(), miseGrandchildSignalChildEnv+"=1", miseGrandchildSignalProgEnv+"="+prog)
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
