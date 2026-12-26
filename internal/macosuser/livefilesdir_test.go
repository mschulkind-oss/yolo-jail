package macosuser

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// TestStagedLiveFilesDirLayoutAndParamOrder pins StagedLiveFilesDir's parameter order
// (cname, launchID, sd) and its layout under sd, beside StagedLiveProgramsDir (LPU-D4, OQ-LPU1).
func TestStagedLiveFilesDirLayoutAndParamOrder(t *testing.T) {
	sd := t.TempDir()
	const cname, launchID = "yolo-proj-1234", "L-test"
	want := filepath.Join(sd, "live-files", cname, launchID)
	if got := StagedLiveFilesDir(cname, launchID, sd); got != want {
		t.Fatalf("StagedLiveFilesDir = %q, want %q", got, want)
	}
	if got := StagedLiveFilesDir(cname, launchID, sd); filepath.Dir(got) == filepath.Dir(StagedLiveProgramsDir(cname, launchID, sd)) {
		t.Fatalf("live-files and live-programs share a parent %q; they must be separate anchors", filepath.Dir(got))
	}
}

// TestEnsureLiveFilesDirCreates0755HostOwnedDir pins EnsureLiveFilesDir: it creates the directory
// at 0755 (readable by the sandboxed account, not writable by it) and is idempotent.
func TestEnsureLiveFilesDirCreates0755HostOwnedDir(t *testing.T) {
	sd := t.TempDir()
	dir := StagedLiveFilesDir("yolo-proj-1234", "L-test", sd)
	for i := 0; i < 2; i++ {
		if err := EnsureLiveFilesDir(dir); err != nil {
			t.Fatalf("EnsureLiveFilesDir(%q) call %d: %v", dir, i, err)
		}
	}
	fi, err := os.Stat(dir)
	if err != nil || !fi.IsDir() {
		t.Fatalf("EnsureLiveFilesDir left no directory at %q: %v", dir, err)
	}
	if got := fi.Mode().Perm(); got != 0o755 {
		t.Fatalf("live-files dir mode = %o, want 0755", got)
	}
}

// TestSessionTeardownRemovesOnlyEndedLiveDirs pins teardown: removing a launch's live-programs and
// live-files anchors leaves another launch's anchors in the same state dir untouched.
func TestSessionTeardownRemovesOnlyEndedLiveDirs(t *testing.T) {
	sd := t.TempDir()
	const cname = "yolo-proj-1234"
	for _, id := range []string{"L-old", "L-new"} {
		if err := EnsureLiveProgramsDir(StagedLiveProgramsDir(cname, id, sd)); err != nil {
			t.Fatal(err)
		}
		if err := EnsureLiveFilesDir(StagedLiveFilesDir(cname, id, sd)); err != nil {
			t.Fatal(err)
		}
	}
	teardown := sessionTeardown{deps: Deps{RemovePath: func(p string, recursive bool) error {
		if !recursive {
			t.Fatal("live dirs require recursive removal")
		}
		return os.RemoveAll(p)
	}}}
	teardown.remove(LiveDirsRemoveCommands(cname, "L-old", sd))
	if len(teardown.failed) != 0 {
		t.Fatal(teardown.failed)
	}
	for _, p := range []string{StagedLiveProgramsDir(cname, "L-old", sd), StagedLiveFilesDir(cname, "L-old", sd)} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("%q survived teardown: %v", p, err)
		}
	}
	for _, p := range []string{StagedLiveProgramsDir(cname, "L-new", sd), StagedLiveFilesDir(cname, "L-new", sd)} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("another launch's %q was removed: %v", p, err)
		}
	}
}

func TestLiveDirsRemoveCommandsValidatesLaunchID(t *testing.T) {
	for _, id := range []string{"", "..", "../other", "/absolute", "nested/id"} {
		if got := LiveDirsRemoveCommands("workspace", id, "state"); got != nil {
			t.Errorf("id %q: %v", id, got)
		}
	}
	want := [][]string{{rmBin, "-rf", StagedLiveProgramsDir("workspace", "L-ended", "state"), StagedLiveFilesDir("workspace", "L-ended", "state")}}
	if got := LiveDirsRemoveCommands("workspace", "L-ended", "state"); !reflect.DeepEqual(got, want) {
		t.Fatalf("%v != %v", got, want)
	}
	if got := StagedLiveFilesDir("workspace", "L-ended", ""); got != filepath.Join(StagingRoot(), "live-files", "workspace", "L-ended") {
		t.Fatal(got)
	}
}
