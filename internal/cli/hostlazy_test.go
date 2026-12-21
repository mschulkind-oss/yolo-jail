package cli

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/hostfloor/floortest"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/testtmp"
)

// OQ-JHL1 at the call site (docs/design/jit-host-launches.md): a host launch installs ONLY the
// command it launches. Every other program a selected pack declares is installed on its first use,
// through the launcher the launch writes in paths.HostLazyBinDir.

// A launch whose command no pack declares installs none of the declared programs it does not run,
// and runs the command from the PATH as before (c1). Delete the narrowing in hostReadinessAct and
// the declared programs are installed here.
func TestAHostLaunchInstallsNoDeclaredProgramItDoesNotRun(t *testing.T) {
	_, sometool := twoProgramFixture(t, "")
	got := captureHostExec(t)
	var errw bytes.Buffer
	if rc := hostExec(nil, []string{"sometool"}, io.Discard, &errw, nil); rc != 0 || got.target != sometool {
		t.Fatalf("rc=%d target=%s, want the PATH's %s\n%s", rc, got.target, sometool, errw.String())
	}
	for _, bin := range []string{"floorcli", "othercli"} {
		if floorHolds(bin) {
			t.Errorf("the launch of sometool installed %s, which it does not run", bin)
		}
		if strings.Contains(errw.String(), "installing "+bin) {
			t.Errorf("the launch said it installs %s:\n%s", bin, errw.String())
		}
	}
}

// c3: every selected pack's floor command has a first-use launcher in paths.HostLazyBinDir, a thin
// `exec <yolo> host -- <bin> "$@"`, so an unprovisioned command installs on the first use that
// reaches it.
func TestEveryFloorCommandHasAFirstUseLauncher(t *testing.T) {
	twoProgramFixture(t, "")
	if _, err := os.Stat(paths.HostLazyBinDir()); err == nil {
		t.Fatalf("the launcher dir exists before any launch")
	}
	got := captureHostExec(t)
	var errw bytes.Buffer
	if rc := hostExec(nil, []string{"sometool"}, io.Discard, &errw, nil); rc != 0 || !got.execed {
		t.Fatalf("rc=%d execed=%v\n%s", rc, got.execed, errw.String())
	}
	for _, bin := range []string{"floorcli", "othercli"} {
		body, err := os.ReadFile(filepath.Join(paths.HostLazyBinDir(), bin))
		if err != nil {
			t.Fatalf("no first-use launcher for %s: %v", bin, err)
		}
		if !strings.Contains(string(body), "host -- "+bin+` "$@"`) {
			t.Errorf("launcher for %s does not run `yolo host -- %s`:\n%s", bin, bin, body)
		}
	}
	if fi, err := os.Stat(filepath.Join(paths.HostLazyBinDir(), "othercli")); err != nil || fi.Mode()&0o111 == 0 {
		t.Errorf("launcher for othercli is not executable: %v", err)
	}
}

// c3: a launcher for a command no selected pack delivers any more is removed on the next launch, so a
// retired program cannot be run through a stale launcher.
func TestAStaleFirstUseLauncherIsRemovedByTheNextLaunch(t *testing.T) {
	twoProgramFixture(t, "")
	captureHostExec(t)
	var errw bytes.Buffer
	if rc := hostExec(nil, []string{"sometool"}, io.Discard, &errw, nil); rc != 0 {
		t.Fatalf("rc=%d\n%s", rc, errw.String())
	}
	stale := filepath.Join(paths.HostLazyBinDir(), "retiredcli")
	if err := os.WriteFile(stale, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	errw.Reset()
	if rc := hostExec(nil, []string{"sometool"}, io.Discard, &errw, nil); rc != 0 {
		t.Fatalf("rc=%d\n%s", rc, errw.String())
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Errorf("the stale launcher for retiredcli survived the next launch: %v", err)
	}
}

// c4: the launch ensures cmd0's projected MCP server program eagerly (the agent install below), but
// that program gets no first-use launcher: the MCP server is not a command a child invokes by name.
func TestAHostLaunchWritesNoLauncherForAnMCPServerProgram(t *testing.T) {
	dist := agentWithChromeFixture(t, "")
	dist.Publish("chrome-devtools-mcp", "1.2.3", "bin=chrome-devtools-mcp")
	captureHostExec(t)
	var errw bytes.Buffer
	if rc := hostExec(nil, []string{"floorcli"}, io.Discard, &errw, nil); rc != 0 {
		t.Fatalf("rc=%d\n%s", rc, errw.String())
	}
	if _, err := os.Stat(filepath.Join(paths.HostLazyBinDir(), "floorcli")); err != nil {
		t.Errorf("no launcher for the launched command floorcli: %v", err)
	}
	if _, err := os.Stat(filepath.Join(paths.HostLazyBinDir(), "chrome-devtools-mcp")); !os.IsNotExist(err) {
		t.Errorf("the MCP server program has a first-use launcher (%v), want none", err)
	}
}

// hostLazyChild runs `sh -c bin` the way an agent under `yolo host` does: PATH is childPath, the
// launch's own, and the child is a real process. A first-use launcher on that PATH execs the
// stand-in yolo (a test binary run as yolo, TestMain) with the floor fixture at fixture, so the
// install runs hermetically against the parent test's fake Node distribution and npm registry.
func hostLazyChild(t *testing.T, childPath, fixture, bin string) (string, error) {
	t.Helper()
	cmd := exec.Command("sh", "-c", bin)
	cmd.Env = testtmp.ChildEnv([]string{
		"PATH=" + childPath,
		"HOME=" + os.Getenv("HOME"),
		"XDG_CONFIG_HOME=" + os.Getenv("XDG_CONFIG_HOME"),
		"YOLO_VERSION=",
		testFloorFixtureEnv + "=" + fixture,
	})
	cmd.Dir = t.TempDir()
	var out, errw bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errw
	err := cmd.Run()
	if err != nil {
		t.Logf("child `%s` stderr:\n%s", bin, errw.String())
	}
	return out.String(), err
}

// hostLazyLaunchPath launches sometool and returns the PATH its child gets.
func hostLazyLaunchPath(t *testing.T) string {
	t.Helper()
	got := captureHostExec(t)
	var errw bytes.Buffer
	if rc := hostExec(nil, []string{"sometool"}, io.Discard, &errw, nil); rc != 0 || !got.execed {
		t.Fatalf("launch: rc=%d execed=%v\n%s", rc, got.execed, errw.String())
	}
	return envValue(got.env, "PATH")
}

func installsOf(dist *floortest.Dist, pkg string) int {
	n := 0
	for _, call := range dist.NpmCalls("install") {
		if strings.Contains(call, pkg) {
			n++
		}
	}
	return n
}

// c3 at first use: a child that runs an unprovisioned selected command reaches its launcher through
// the launch's PATH, which installs the program (once) and runs the installed copy.
func TestHostLaunchFirstUseLauncherInstallsItsProgramOnce(t *testing.T) {
	dist, _ := twoProgramFixture(t, "")
	fixture := writeTestFloorFixture(t, dist, 0)
	childPath := hostLazyLaunchPath(t)
	if floorHolds("othercli") {
		t.Fatalf("premise: othercli installed before its first use")
	}
	for i := 0; i < 2; i++ {
		out, err := hostLazyChild(t, childPath, fixture, "othercli")
		if err != nil || !strings.HasPrefix(out, "node:") {
			t.Fatalf("use %d of othercli: err=%v out=%q, want the installed copy to run", i+1, err, out)
		}
	}
	if !floorHolds("othercli") {
		t.Errorf("first use did not install othercli")
	}
	if n := installsOf(dist, "othercli-pkg"); n != 1 {
		t.Errorf("othercli's package was installed %d times over two uses, want once", n)
	}
}

// c4: a child that runs a provisioned command whose newer version the vendor now publishes updates it
// on that use, through the launcher, and runs the updated copy.
func TestHostLaunchStaleProvisionedCommandIsUpdatedOnItsUse(t *testing.T) {
	dist, _ := twoProgramFixture(t, "")
	childPath := hostLazyLaunchPath(t)
	if _, err := hostLazyChild(t, childPath, writeTestFloorFixture(t, dist, 0), "othercli"); err != nil || !floorHolds("othercli") {
		t.Fatalf("setup: first use of othercli: err=%v", err)
	}
	dist.Publish("othercli-pkg", "2.0.0", "bin=othercli")
	stale := writeTestFloorFixture(t, dist, time.Nanosecond)
	if out, err := hostLazyChild(t, childPath, stale, "othercli"); err != nil || !strings.HasPrefix(out, "node:") {
		t.Fatalf("use of stale othercli: err=%v out=%q", err, out)
	}
	if n := installsOf(dist, "othercli-pkg"); n != 2 {
		t.Errorf("othercli-pkg installs = %d, want the first-use install then the update on the stale use", n)
	}
}

// userStub is an executable `bin` in a new dir that prints "user <bin>".
func userStub(t *testing.T, bin string) string {
	t.Helper()
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, bin), "#!/bin/sh\necho user "+bin+"\n")
	if err := os.Chmod(filepath.Join(dir, bin), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

// c4: a same-named executable on the ambient PATH runs directly: the child PATH the launch hands out
// resolves the user's command before the first-use launcher, so yolo host is never entered for it.
func TestHostChildPathAmbientCopyOfAFirstUseCommandRunsDirectly(t *testing.T) {
	dist, _ := twoProgramFixture(t, "")
	t.Setenv("PATH", userStub(t, "othercli")+string(os.PathListSeparator)+os.Getenv("PATH"))
	childPath := hostLazyLaunchPath(t)
	out, err := hostLazyChild(t, childPath, writeTestFloorFixture(t, dist, 0), "othercli")
	if err != nil || out != "user othercli\n" {
		t.Errorf("child ran othercli: err=%v out=%q, want the user's own copy", err, out)
	}
	if floorHolds("othercli") || installsOf(dist, "othercli-pkg") != 0 {
		t.Errorf("the user's copy ran, yet yolo installed othercli")
	}
}

// c4: the same for a copy in a host_path folder.
func TestHostChildPathHostPathCopyOfAFirstUseCommandRunsDirectly(t *testing.T) {
	hostDir := userStub(t, "othercli")
	dist, _ := twoProgramFixture(t, `,"host_path":["`+hostDir+`"]`)
	childPath := hostLazyLaunchPath(t)
	out, err := hostLazyChild(t, childPath, writeTestFloorFixture(t, dist, 0), "othercli")
	if err != nil || out != "user othercli\n" {
		t.Errorf("child ran othercli: err=%v out=%q, want the host_path copy", err, out)
	}
	if floorHolds("othercli") || installsOf(dist, "othercli-pkg") != 0 {
		t.Errorf("the host_path copy ran, yet yolo installed othercli")
	}
}
