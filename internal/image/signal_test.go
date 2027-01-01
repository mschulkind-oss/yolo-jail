package image

import (
	"context"
	"io"
	"os"
	"os/exec"
	"syscall"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/nixchildren"
	"github.com/mschulkind-oss/yolo-jail/internal/procgroup/procgrouptest"
	"github.com/mschulkind-oss/yolo-jail/internal/testtmp"
)

const (
	imageSignalChildEnv = "YOLO_IMAGE_SIGNAL_CHILD"
	imageSignalModeEnv  = "YOLO_IMAGE_SIGNAL_MODE"
	imageSignalHeldEnv  = "YOLO_IMAGE_SIGNAL_HELD"
)

// imageSignalChild runs, in a child process under the production signal arm, the function the mode
// names, with a stand-in nix that holds the FIFO through a foreground grandchild. The stand-in runs
// its grandchild in the foreground: a background job of a non-interactive sh ignores SIGINT.
func imageSignalChild(t *testing.T) {
	t.Helper()
	defer nixchildren.StopOnSignal()()
	standInNix(t, "sleep 600 3>'"+os.Getenv(imageSignalHeldEnv)+"'")
	repo := t.TempDir()
	switch os.Getenv(imageSignalModeEnv) {
	case "build":
		runNixBuildContext(context.Background(), []string{"nix", "build"}, repo, os.Environ(),
			repo+"/out", io.Discard)
	case "eval":
		EvalImageIdentityContext(context.Background(), repo)
	default:
		t.Fatalf("unknown mode %q", os.Getenv(imageSignalModeEnv))
	}
	os.Exit(0)
}

// runImageSignalChild starts this test binary as a child running the named test in mode, and sends
// it a SIGTERM alone once its stand-in nix's grandchild is running; the grandchild must end.
func runImageSignalChild(t *testing.T, testName, mode string) {
	t.Helper()
	h := procgrouptest.NewHolder(t)
	cmd := exec.Command(os.Args[0], "-test.run=^"+testName+"$")
	cmd.Env = append(os.Environ(), imageSignalChildEnv+"=1", imageSignalModeEnv+"="+mode, imageSignalHeldEnv+"="+h.Path)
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

// TestASigtermEndsTheImageBuildsNixGrandchild: a SIGTERM sent to a process running runNixBuildContext
// alone ends the nix build it tracks and that build's grandchild. SIGTERM, not SIGINT: runNixBuildContext
// also cancels on SIGINT through procgroup.InterruptContext, so SIGINT would pass with the arm removed.
func TestASigtermEndsTheImageBuildsNixGrandchild(t *testing.T) {
	if os.Getenv(imageSignalChildEnv) == "1" {
		imageSignalChild(t)
	}
	runImageSignalChild(t, "TestASigtermEndsTheImageBuildsNixGrandchild", "build")
}

// TestASigtermEndsTheImageIdentityEvalsNixGrandchild: the same for EvalImageIdentityContext's nix eval.
func TestASigtermEndsTheImageIdentityEvalsNixGrandchild(t *testing.T) {
	if os.Getenv(imageSignalChildEnv) == "1" {
		imageSignalChild(t)
	}
	runImageSignalChild(t, "TestASigtermEndsTheImageIdentityEvalsNixGrandchild", "eval")
}

// TestMain gives the binary one private TMPDIR. The signal tests re-exec this binary as the child
// that the arm ends, and that child exits without running its t.TempDir cleanups; the parent removes
// the directory at exit (testtmp.Isolate).
func TestMain(m *testing.M) {
	release := testtmp.Isolate()
	os.Exit(release(m.Run()))
}
