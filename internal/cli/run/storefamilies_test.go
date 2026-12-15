package run

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/storegc"
)

func TestRunStoreGCPassArchivesPreserveConfigAndIsolateFamilies(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("YOLO_VERSION", "")

	gs := paths.GlobalStorage()
	// Seed archive/config/ (adoption archive, OQ-CO7: must never be touched) and
	// 5 stamped archive buckets under archive/files/ (keep 3 => oldest 2 removed).
	cfgArchive := filepath.Join(gs, "archive", "config", "claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(cfgArchive), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgArchive, []byte(`{"keep":true}`), 0o644); err != nil {
		t.Fatal(err)
	}

	stamps := []string{
		"20260101-000000",
		"20260102-000000",
		"20260103-000000",
		"20260104-000000",
		"20260105-000000",
	}
	for _, st := range stamps {
		p := filepath.Join(gs, "archive", "files", st, "item")
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	o := &Options{
		Now:     time.Now,
		Getenv:  os.Getenv,
		IsMacOS: false,
	}
	coord := storegc.New(o.Now)
	pass := coord.NewPass()
	if _, err := o.runStoreGCPassWithRuntime("", pass, func() bool { return false }); err != nil {
		t.Fatalf("runStoreGCPassWithRuntime: %v", err)
	}

	// Adoption archive must remain untouched.
	if _, err := os.Stat(cfgArchive); err != nil {
		t.Fatalf("adoption archive %s was deleted: %v", cfgArchive, err)
	}
	// Oldest 2 stamped buckets should be pruned; newest 3 should remain.
	for _, old := range stamps[:2] {
		if _, err := os.Stat(filepath.Join(gs, "archive", "files", old)); !os.IsNotExist(err) {
			t.Errorf("old archive bucket %s should have been pruned, stat err=%v", old, err)
		}
	}
	for _, keep := range stamps[2:] {
		if _, err := os.Stat(filepath.Join(gs, "archive", "files", keep)); err != nil {
			t.Errorf("kept archive bucket %s missing: %v", keep, err)
		}
	}
}
