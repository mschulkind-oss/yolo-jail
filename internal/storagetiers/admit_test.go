//go:build linux

package storagetiers

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fakeMount(t *testing.T, id uint64, mountPoint, fstype, opts string, mountinfo string) {
	t.Helper()
	oldStatx, oldInfo := statxMountID, readMountinfo
	t.Cleanup(func() { statxMountID, readMountinfo = oldStatx, oldInfo })
	statxMountID = func(int) (uint64, error) { return id, nil }
	readMountinfo = func() ([]byte, error) {
		if mountinfo != "" {
			return []byte(mountinfo), nil
		}
		return []byte(fmt.Sprintf("%d 25 0:32 / ", id) + mountPoint + " rw,relatime shared:1 - " + fstype + " /dev/x " + opts + "\n"), nil
	}
}

func tierRoot(t *testing.T) (root, state string) {
	t.Helper()
	dir := t.TempDir()
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	// The test host may itself be a container, so pin the host-only probe to the host; the jail
	// refusal test overrides it.
	oldJail := insideJail
	insideJail = func() bool { return false }
	t.Cleanup(func() { insideJail = oldJail })
	return dir, filepath.Join(t.TempDir(), "tiers-state.json")
}

func TestInitThenAdmitRecordsAndVerifies(t *testing.T) {
	root, state := tierRoot(t)
	fakeMount(t, 7, root, "ext4", "rw", "")
	rec, err := Init("big", root, state)
	if err != nil {
		t.Fatalf("init: %v", err)
	}
	if rec.MountPoint != root || rec.FSType != "ext4" || !rec.Caps.Links || !rec.Caps.Exec {
		t.Fatalf("record %+v", rec)
	}
	e, err := Admit("big", state)
	if err != nil {
		t.Fatalf("admit: %v", err)
	}
	if e.ID != rec.TierID {
		t.Fatalf("admitted id %q != %q", e.ID, rec.TierID)
	}
}

func TestAdmitRefusesUnmountedMountpoint(t *testing.T) {
	root, state := tierRoot(t)
	fakeMount(t, 7, root, "ext4", "rw", "")
	if _, err := Init("big", root, state); err != nil {
		t.Fatal(err)
	}
	// The mount ID is gone from mountinfo: the disk is no longer mounted here.
	fakeMount(t, 7, "/elsewhere", "tmpfs", "rw", "1 1 0:1 / / rw - tmpfs none rw\n")
	if _, err := Admit("big", state); err == nil || !strings.Contains(err.Error(), "not in /proc/self/mountinfo") {
		t.Fatalf("want unmounted refusal, got %v", err)
	}
}

func TestAdmitRefusesReplacedDisk(t *testing.T) {
	root, state := tierRoot(t)
	fakeMount(t, 7, root, "ext4", "rw", "")
	if _, err := Init("big", root, state); err != nil {
		t.Fatal(err)
	}
	// A reformat or swap: same root, different filesystem type on the mount.
	fakeMount(t, 9, root, "xfs", "rw", "")
	_, err := Admit("big", state)
	if err == nil || !strings.Contains(err.Error(), "tier init step") {
		t.Fatalf("want drift refusal naming the init step, got %v", err)
	}
}

func TestAdmitRefusesMarkerDriftAndSymlinkMarker(t *testing.T) {
	root, state := tierRoot(t)
	fakeMount(t, 7, root, "ext4", "rw", "")
	if _, err := Init("big", root, state); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(root, dirName, MarkerName)
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(marker, []byte("someone-else\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Admit("big", state); err == nil || !strings.Contains(err.Error(), "marker identity changed") {
		t.Fatalf("want marker drift refusal, got %v", err)
	}

	// A symlink marker is refused, never followed.
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(root, "elsewhere")
	if err := os.WriteFile(target, []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, marker); err != nil {
		t.Fatal(err)
	}
	if _, err := readMarkerNoFollow(filepath.Join(root, dirName)); err == nil || !strings.Contains(err.Error(), "symbolic link") {
		t.Fatalf("symlink marker not refused: %v", err)
	}
}

func TestInitRefusesNoexecProbeResultAndCapabilityIsRecorded(t *testing.T) {
	root, state := tierRoot(t)
	fakeMount(t, 7, root, "vfat", "rw,noexec", "")
	rec, err := Init("big", root, state)
	if err != nil {
		t.Fatal(err)
	}
	if rec.Caps.Exec {
		t.Fatalf("noexec mount recorded as exec-capable: %+v", rec.Caps)
	}
}

func TestInitRefusesUnreadableMountinfo(t *testing.T) {
	root, state := tierRoot(t)
	fakeMount(t, 7, root, "ext4", "rw", "")
	readMountinfo = func() ([]byte, error) { return nil, errors.New("permission denied") }
	if _, err := Init("big", root, state); err == nil || !strings.Contains(err.Error(), "mountinfo") {
		t.Fatalf("unreadable mountinfo must refuse init: %v", err)
	}
}

func TestInitRefusesInsideAJailBeforeAnyWrite(t *testing.T) {
	root, state := tierRoot(t)
	fakeMount(t, 7, root, "ext4", "rw", "")
	oldJail := insideJail
	insideJail = func() bool { return true }
	t.Cleanup(func() { insideJail = oldJail })
	if _, err := Init("big", root, state); err == nil || !strings.Contains(err.Error(), "host-only") {
		t.Fatalf("init inside a jail must refuse as host-only, got %v", err)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("refused init wrote into the tier root: %v", entries)
	}
	if _, err := os.Lstat(state); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("refused init wrote the state path: %v", err)
	}
}
