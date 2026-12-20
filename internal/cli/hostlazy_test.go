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

	"github.com/mschulkind-oss/yolo-jail/internal/hostfloor"
	"github.com/mschulkind-oss/yolo-jail/internal/hostpath"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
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

// c3 at first use: the launcher's command, run by an agent that reaches it through the child PATH,
// installs its program and then runs it. Running `othercli` through the launch is that path.
func TestAFirstUseLauncherInstallsItsProgramOnce(t *testing.T) {
	dist, _ := twoProgramFixture(t, "")
	got := captureHostExec(t)
	var errw bytes.Buffer
	if rc := hostExec(nil, []string{"sometool"}, io.Discard, &errw, nil); rc != 0 {
		t.Fatalf("rc=%d\n%s", rc, errw.String())
	}
	if floorHolds("othercli") {
		t.Fatalf("premise: othercli installed before its first use")
	}
	errw.Reset()
	if rc := hostExec(nil, []string{"othercli"}, io.Discard, &errw, nil); rc != 0 || !got.execed {
		t.Fatalf("first use of othercli: rc=%d execed=%v\n%s", rc, got.execed, errw.String())
	}
	if !floorHolds("othercli") {
		t.Errorf("first use did not install othercli:\n%s", errw.String())
	}
	n := 0
	for _, call := range dist.NpmCalls("install") {
		if strings.Contains(call, "othercli-pkg") {
			n++
		}
	}
	if n != 1 {
		t.Errorf("othercli's package was installed %d times, want once", n)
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

// c4: a same-named executable earlier on the ambient PATH runs directly: the child PATH the launch
// hands out resolves the user's own command before the first-use launcher, so yolo host is never
// entered for it.
func TestAnAmbientPATHCopyOfAFirstUseCommandRunsDirectly(t *testing.T) {
	twoProgramFixture(t, "")
	userDir := stubBins(t, "othercli")
	ambient := userDir + string(os.PathListSeparator) + "/usr/bin"
	childPath := hostChildPath(hostpath.New(ambient, nil, nil, paths.Home()), paths.HostFloorDir()+"/bin")
	t.Setenv("PATH", childPath)
	got, err := exec.LookPath("othercli")
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(userDir, "othercli"); got != want {
		t.Errorf("othercli resolves to %s on the child PATH, want the user's %s", got, want)
	}
}

// c4: the same for a copy the user keeps in a host_path folder: it comes before the launcher dir, so
// the child runs that copy directly.
func TestAHostPathCopyOfAFirstUseCommandRunsDirectly(t *testing.T) {
	twoProgramFixture(t, "")
	hostDir := stubBins(t, "othercli")
	childPath := hostChildPath(hostpath.New("/usr/bin", []string{hostDir}, nil, paths.Home()), paths.HostFloorDir()+"/bin")
	t.Setenv("PATH", childPath)
	got, err := exec.LookPath("othercli")
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(hostDir, "othercli"); got != want {
		t.Errorf("othercli resolves to %s on the child PATH, want the host_path copy %s", got, want)
	}
}

// c4: a child that invokes a provisioned command whose newer version the vendor now publishes
// updates it on that first use, through the launcher, and runs the updated copy.
func TestAStaleProvisionedFirstUseCommandIsUpdatedOnItsUse(t *testing.T) {
	dist, _ := twoProgramFixture(t, "")
	captureHostExec(t)
	var errw bytes.Buffer
	if rc := hostExec(nil, []string{"othercli"}, io.Discard, &errw, nil); rc != 0 || !floorHolds("othercli") {
		t.Fatalf("setup: first use of othercli: rc=%d\n%s", rc, errw.String())
	}
	dist.Publish("othercli-pkg", "2.0.0", "bin=othercli")
	orig := newHostFloor
	newHostFloor = func(out io.Writer, progs []hostfloor.Program) *hostfloor.Floor {
		f := orig(out, progs)
		f.UpdateInterval = time.Nanosecond
		return f
	}
	t.Cleanup(func() { newHostFloor = orig })
	got := captureHostExec(t)
	errw.Reset()
	if rc := hostExec(nil, []string{"othercli"}, io.Discard, &errw, nil); rc != 0 || !got.execed {
		t.Fatalf("use of stale othercli: rc=%d execed=%v\n%s", rc, got.execed, errw.String())
	}
	var installs []string
	for _, call := range dist.NpmCalls("install") {
		if strings.Contains(call, "othercli-pkg") {
			installs = append(installs, call)
		}
	}
	if len(installs) != 2 {
		t.Errorf("othercli-pkg installs = %q, want the first-use install then the update on the stale use", installs)
	}
}
