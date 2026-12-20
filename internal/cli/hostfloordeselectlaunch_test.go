package cli

import (
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/hostfloor"
	"github.com/mschulkind-oss/yolo-jail/internal/notty"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/testtmp"
)

// hostfloordeselectlaunch_test.go pins the quiet launch housekeeping (housekeepHostFloor): it
// removes a deselected entry, never the bin the launch names (cmd0), declines on an incomplete
// selection, and is debounced by its stamp so a second launch within the hour does nothing.

// The other host-launch tests must not race a background housekeeping pass against their fixtures:
// the default is a no-op here, and only the no-wait test below starts the real background pass.
func init() { launchHousekeeping = func(string) {} }

// deselectedEntry lays down a launcher and record for bin in the machine's floor.
func deselectedEntry(t *testing.T, bin string) string {
	t.Helper()
	dir := paths.HostFloorDir()
	launcher := filepath.Join(dir, "bin", bin)
	record := filepath.Join(dir, "records", bin+".json")
	for _, p := range []string{launcher, record} {
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return launcher
}

func stubHousekeepingSelection(t *testing.T, err error) {
	t.Helper()
	orig := hostfloor.DeselectionDefault
	hostfloor.DeselectionDefault = func(dir string) (*hostfloor.Floor, []hostfloor.Program, error) {
		if err != nil {
			return nil, nil, err
		}
		return &hostfloor.Floor{Dir: dir}, nil, nil
	}
	t.Cleanup(func() { hostfloor.DeselectionDefault = orig })
}

func TestHostLaunchHousekeepingRemovesDeselectedButNeverCmd0(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	stubHousekeepingSelection(t, nil)
	cmd0 := deselectedEntry(t, "cmd0bin")
	oldtool := deselectedEntry(t, "oldtool")

	housekeepHostFloor("cmd0bin")

	if _, err := os.Stat(oldtool); !os.IsNotExist(err) {
		t.Fatal("housekeeping left the deselected launcher")
	}
	if _, err := os.Stat(cmd0); err != nil {
		t.Fatal("housekeeping removed cmd0's launcher")
	}
}

func TestHostLaunchHousekeepingIsDebounced(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	stubHousekeepingSelection(t, nil)
	housekeepHostFloor("nothing")
	later := deselectedEntry(t, "later")
	housekeepHostFloor("nothing")
	if _, err := os.Stat(later); err != nil {
		t.Fatal("a second launch inside the debounce window reconciled the floor")
	}
}

func TestHostLaunchHousekeepingDeclinesOnAnIncompleteSelection(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	stubHousekeepingSelection(t, errors.New("a selected pack did not resolve"))
	launcher := deselectedEntry(t, "oldtool")
	housekeepHostFloor("cmd0bin")
	if _, err := os.Stat(launcher); err != nil {
		t.Fatal("an incomplete selection removed a floor entry")
	}
}

// TestDeselectionDeclinesOnAPackThatDoesNotResolve pins the real resolver's fail-closed rule
// (deselectionFloor, UserScopeSelectedPackResolution): a selected local pack whose manifest is a
// directory does not resolve, so the selection is incomplete and the deselection pass declines and
// removes nothing.
func TestDeselectionDeclinesOnAPackThatDoesNotResolve(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("YOLO_VERSION", "")
	root := filepath.Join(t.TempDir(), "broken")
	if err := os.MkdirAll(filepath.Join(root, "pack.toml"), 0o700); err != nil {
		t.Fatal(err)
	}
	cfgDir := filepath.Join(home, ".config", "yolo-jail")
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	body := `{"packs":["` + root + `"]}`
	if err := os.WriteFile(filepath.Join(cfgDir, "config.jsonc"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	launcher := deselectedEntry(t, "oldtool")
	if _, _, err := deselectionFloor(paths.HostFloorDir()); err == nil {
		t.Fatal("a pack that does not resolve was accepted as a complete selection")
	}
	if _, err := os.Stat(launcher); err != nil {
		t.Fatal("a declined selection removed a deselected launcher")
	}
}

// A malformed `packs` entry is a problem, not a silent drop: the selection that remains is never
// judged complete, so the launcher and record of a deselected program survive.
func TestDeselectionDeclinesOnAMalformedPacksEntry(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("YOLO_VERSION", "")
	cfgDir := filepath.Join(home, ".config", "yolo-jail")
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "config.jsonc"), []byte(`{"packs":[42]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	launcher := deselectedEntry(t, "oldtool")
	if _, _, err := deselectionFloor(paths.HostFloorDir()); err == nil {
		t.Fatal("a malformed packs entry was accepted as a complete selection")
	}
	if _, err := os.Stat(launcher); err != nil {
		t.Fatal("a declined selection removed a deselected launcher")
	}
}

// THE LAUNCH CALL SITE: hostExec starts the housekeeping with the launch's cmd0 (and this pins that
// the call is made at all: deleting it fails here, not only in the helper tests above).
func TestHostLaunchStartsTheHousekeepingWithCmd0(t *testing.T) {
	floorHostFixture(t, "")
	got := captureHostExec(t)
	var named string
	orig := launchHousekeeping
	launchHousekeeping = func(cmd0 string) { named = cmd0 }
	t.Cleanup(func() { launchHousekeeping = orig })
	var errw bytes.Buffer
	if rc := hostExec([]string{}, []string{"floorcli"}, io.Discard, &errw, nil); rc != 0 || !got.execed {
		t.Fatalf("rc=%d execed=%v\n%s", rc, got.execed, errw.String())
	}
	if named != "floorcli" {
		t.Fatalf("housekeeping was started for %q, want the launch's cmd0 floorcli", named)
	}
}

// A launch does not wait on housekeeping and the housekeeping survives the launch's exec. The
// helper process starts a detached child that is parked on a FIFO, then really syscall.Execs. Only
// after the helper has exited does the parent open the gate: the child must still be alive to
// finish. A goroutine would have died with the exec and never written the done FIFO.
func TestHousekeepingChildSurvivesARealExec(t *testing.T) {
	if os.Getenv("YOLO_TEST_EXEC_SURVIVE_HELPER") == "1" {
		execSurviveHelper()
		return
	}
	dir := t.TempDir()
	gate, done := filepath.Join(dir, "gate"), filepath.Join(dir, "done")
	for _, f := range []string{gate, done} {
		if err := syscall.Mkfifo(f, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	helper := exec.Command(os.Args[0], "-test.run=^TestHousekeepingChildSurvivesARealExec$")
	helper.Env = testtmp.ChildEnv(append(os.Environ(), "YOLO_TEST_EXEC_SURVIVE_HELPER=1",
		"YOLO_TEST_GATE="+gate, "YOLO_TEST_DONE="+done, "TMPDIR="+t.TempDir()))
	helper.Stdout, helper.Stderr = io.Discard, io.Discard
	if err := helper.Run(); err != nil {
		t.Fatalf("the helper did not exec cleanly: %v", err)
	}
	gw, err := os.OpenFile(gate, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := gw.Write([]byte("go\n")); err != nil {
		t.Fatal(err)
	}
	gw.Close()
	dr, err := os.Open(done)
	if err != nil {
		t.Fatal(err)
	}
	defer dr.Close()
	line, err := io.ReadAll(dr)
	if err != nil || string(line) != "done\n" {
		t.Fatalf("the detached child did not finish after the exec: %q, %v", line, err)
	}
}

// execSurviveHelper is the exec'ing side: it starts the detached child, then execs true.
func execSurviveHelper() {
	child := exec.Command("/bin/sh", "-c", `read _ < "$YOLO_TEST_GATE"; echo done > "$YOLO_TEST_DONE"`)
	child.Env = os.Environ()
	if err := notty.StartDetached(child); err != nil {
		os.Exit(3)
	}
	trueBin, err := exec.LookPath("true")
	if err != nil {
		os.Exit(4)
	}
	_ = syscall.Exec(trueBin, []string{"true"}, os.Environ())
	os.Exit(5)
}
