package entrypoint

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestWriteDevOverrideAtomicUsesPrivateModesAndLeavesNoTemp pins c6's storage modes: the record directory
// is 0700, the record is 0600, and the temporary file the atomic rename consumed is gone.
func TestWriteDevOverrideAtomicUsesPrivateModesAndLeavesNoTemp(t *testing.T) {
	home := t.TempDir()
	rec := NewDevOverrideRecord("pi", "fork-pack", "/bin/sh", time.Unix(0, 0))
	if err := WriteDevOverrideAtomic(home, rec); err != nil {
		t.Fatal(err)
	}
	dirInfo, err := os.Stat(DevOverrideDir(home))
	if err != nil {
		t.Fatal(err)
	}
	if got := dirInfo.Mode().Perm(); got != 0o700 {
		t.Errorf("record directory mode = %o, want 0700", got)
	}
	fileInfo, err := os.Stat(DevOverrideFile(home, "pi"))
	if err != nil {
		t.Fatal(err)
	}
	if got := fileInfo.Mode().Perm(); got != 0o600 {
		t.Errorf("record file mode = %o, want 0600", got)
	}
	entries, err := os.ReadDir(DevOverrideDir(home))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "pi.json" {
		var names []string
		for _, de := range entries {
			names = append(names, de.Name())
		}
		t.Fatalf("record directory holds %v, want only pi.json", names)
	}
	got, err := ReadDevOverrideFile(home, "pi")
	if err != nil {
		t.Fatal(err)
	}
	if got.Target != "/bin/sh" || got.OwnerPack != "fork-pack" {
		t.Fatalf("round-trip = %+v, want the record written", got)
	}
}

// TestReadDevOverrideRefusesSymlinkRecord pins c6's O_NOFOLLOW read: a record that is a symlink is refused,
// and the file it points at is never read as a record, by either the single read or the directory read.
func TestReadDevOverrideRefusesSymlinkRecord(t *testing.T) {
	home := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside.json")
	if err := os.WriteFile(outside, []byte(`{"version":1,"bin":"pi","owner_pack":"fork-pack","target":"/bin/sh","set_at":"x"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(DevOverrideDir(home), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, DevOverrideFile(home, "pi")); err != nil {
		t.Fatal(err)
	}

	if _, err := ReadDevOverrideFile(home, "pi"); err == nil {
		t.Fatal("ReadDevOverrideFile followed a symlinked record")
	}
	entries, err := ReadDevOverrideEntries(home)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].ReadErr == nil || entries[0].Data != nil {
		t.Fatalf("directory read = %+v, want one unreadable entry carrying no data", entries)
	}
	plan := PlanDevOverrideReconcile(entries, map[string]string{"pi": "fork-pack"})
	if len(plan.Keep) != 0 || len(plan.Prune) != 0 || len(plan.Corrupt) != 1 {
		t.Fatalf("reconcile of a symlink record = %+v, want it corrupt and neither kept nor pruned", plan)
	}
}

// TestReadDevOverrideRefusesOversizedRecord pins the 64 KiB cap on the file read itself.
func TestReadDevOverrideRefusesOversizedRecord(t *testing.T) {
	home := t.TempDir()
	if err := os.MkdirAll(DevOverrideDir(home), 0o700); err != nil {
		t.Fatal(err)
	}
	big := bytes.Repeat([]byte(" "), devOverrideMaxRecordBytes+1)
	if err := os.WriteFile(DevOverrideFile(home, "pi"), big, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadDevOverrideFile(home, "pi"); err == nil || !strings.Contains(err.Error(), "limit") {
		t.Fatalf("oversized record read err = %v, want the size limit", err)
	}
}

// TestReadDevOverrideMissingIsNotExist pins the absent-record contract the resolver's exit 10 relies on.
func TestReadDevOverrideMissingIsNotExist(t *testing.T) {
	_, err := ReadDevOverrideFile(t.TempDir(), "pi")
	if !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing record err = %v, want fs.ErrNotExist", err)
	}
}
