package packload

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestSweepDeadLeasedTempRemovesDeadKeepsLive(t *testing.T) {
	base := t.TempDir()
	dead, deadLease, err := MkdirLeasedTemp(base, WorkspaceSkillsScratchPrefix)
	if err != nil {
		t.Fatal(err)
	}
	live, liveLease, err := MkdirLeasedTemp(base, WorkspaceSkillsScratchPrefix)
	if err != nil {
		t.Fatal(err)
	}
	defer liveLease.Close()
	other := filepath.Join(base, "unrelated")
	if err := os.Mkdir(other, 0o700); err != nil {
		t.Fatal(err)
	}
	// The owner "dies": the kernel drops its lock.
	_ = deadLease.Close()
	later := time.Now().Add(2 * embeddedReapFloor)
	for _, d := range []string{dead, live, other} {
		_ = os.Chtimes(d, later.Add(-time.Hour), later.Add(-time.Hour))
	}
	SweepDeadLeasedTemp(base, WorkspaceSkillsScratchPrefix, later)
	if _, err := os.Stat(dead); !os.IsNotExist(err) {
		t.Errorf("dead-owner tree kept: %v", err)
	}
	if _, err := os.Stat(live); err != nil {
		t.Errorf("live-owner tree removed: %v", err)
	}
	if _, err := os.Stat(other); err != nil {
		t.Errorf("unrelated dir removed: %v", err)
	}
}

func TestTempSpaceErrorNamesTheTempDirAndTheFix(t *testing.T) {
	err := TempSpaceError("/tmp", &os.PathError{Op: "mkdir", Path: "/tmp/yolo-embedded-lease-1", Err: syscall.ENOSPC})
	for _, want := range []string{"/tmp", "out of space or inodes", "TMPDIR"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("%q missing %q", err, want)
		}
	}
	plain := os.ErrPermission
	if TempSpaceError("/tmp", plain) != plain {
		t.Error("a non-ENOSPC error must pass through unchanged")
	}
}
