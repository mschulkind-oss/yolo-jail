package darwinpkg

import (
	"os"
	"os/exec"
	"syscall"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/nixchildren"
	"github.com/mschulkind-oss/yolo-jail/internal/procgroup/procgrouptest"
	"github.com/mschulkind-oss/yolo-jail/internal/testtmp"
)

const (
	skippedSignalChildEnv = "YOLO_DARWINPKG_SKIPPED_SIGNAL_CHILD"
	skippedSignalHeldEnv  = "YOLO_DARWINPKG_SKIPPED_SIGNAL_HELD"
)

// TestASigtermToSkippedNamesEndsItsNixGrandchild: a SIGTERM sent to a process running skippedNames
// alone ends the nix eval it tracks and the grandchild that eval forked. The process runs in a child
// under the production signal arm (nixchildren.StopOnSignal), and the signal goes to that child's pid
// only. The stand-in nix runs its grandchild in the foreground: a background job of a non-interactive
// sh ignores SIGINT.
func TestASigtermToSkippedNamesEndsItsNixGrandchild(t *testing.T) {
	if os.Getenv(skippedSignalChildEnv) == "1" {
		defer nixchildren.StopOnSignal()()
		standInNix(t, "sleep 600 3>'"+os.Getenv(skippedSignalHeldEnv)+"'", "exit 0")
		skippedNames(t.TempDir(), nil, "aarch64-darwin")
		os.Exit(0)
	}
	h := procgrouptest.NewHolder(t)
	cmd := exec.Command(os.Args[0], "-test.run=^TestASigtermToSkippedNamesEndsItsNixGrandchild$")
	cmd.Env = append(os.Environ(), skippedSignalChildEnv+"=1", skippedSignalHeldEnv+"="+h.Path)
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

// TestMain gives the binary one private TMPDIR. The signal tests re-exec this binary as the child
// that the arm ends, and that child exits without running its t.TempDir cleanups; the parent removes
// the directory at exit (testtmp.Isolate).
func TestMain(m *testing.M) {
	release := testtmp.Isolate()
	os.Exit(release(m.Run()))
}
