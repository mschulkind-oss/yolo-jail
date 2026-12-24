//go:build darwin

package macosuser

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
)

// The layouts openPaths reads are the kernel's, so only the kernel can check them: this test
// process's own cwd, executable and an open file must come back by path.
func TestOpenPathsNamesCwdExecutableAndOpenFiles(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(dir, "held"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	cwd := filepath.Join(dir, "cwd")
	if err := os.Mkdir(cwd, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(cwd)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		t.Fatal(err)
	}
	got := openPaths(os.Getpid())
	for _, want := range []string{f.Name(), cwd, exe} {
		if !slices.Contains(got, want) {
			t.Errorf("openPaths does not name %s: %q", want, got)
		}
	}
}

// The reader's own wiring: a platform binary this process started, whose environment macOS may
// hide, is the run-as-you sandbox's, and is named by its cwd in the staging root.
func TestSelfModeReaderTiesAChildToTheSandboxAndReadsItsCwd(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	prev := openPathsRoot
	openPathsRoot = dir
	t.Cleanup(func() { openPathsRoot = prev })

	child := exec.Command("/bin/sleep", "30")
	child.Dir = dir
	// Marked, so the child counts whether or not macOS lets its environment be read.
	child.Env = []string{entrypoint.DarwinMachineHomeEnv + "=" + LaunchHomes(ModeSelf, "", os.Getenv("HOME")).Machine}
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = child.Process.Kill(); _ = child.Wait() }()

	procs, err := guestProcessesReal(ModeSelf)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(procs, func(p GuestProc) bool { return p.PID == child.Process.Pid })
	if i < 0 || !procs[i].Sandbox || !slices.Contains(procs[i].Open, dir) {
		t.Errorf("child %d not read as a sandbox process with %s open (index %d)", child.Process.Pid, dir, i)
	}
}
