package run

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/prune"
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

// The pack-trees family reclaims an unused checkout beyond the keep-3 window (BGC-D1) through the
// real store-gc pass, and reapPackTrees reports VerdictUnknown with nothing removed when the
// user's packs.lock.json cannot be read (fail-closed, automatic-store-gc.md P1).
func TestRunStoreGCPassPackTreesReclaimsUnusedAndDeclinesOnBadLock(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("YOLO_VERSION", "")

	trees := filepath.Join(paths.PacksDir(), "trees")
	old := time.Now().Add(-30 * 24 * time.Hour).UTC()
	names := []string{"aaa0-sub", "aaa1-sub", "aaa2-sub", "aaa3-sub"}
	for i, name := range names {
		dir := filepath.Join(trees, name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		meta := []byte(`{"repo_slug":"org-repo","subdir_key":"sub","last_used":"` + old.Add(time.Duration(i)*time.Minute).Format(time.RFC3339) + `"}`)
		for file, data := range map[string][]byte{packsrc.TreeCompleteMarker: []byte(name + "\n"), packsrc.TreeMetaFile: meta} {
			if err := os.WriteFile(filepath.Join(dir, file), data, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		// The sweep re-checks the tree under the deletion guard: its mtime must be past the 1h grace.
		if err := os.Chtimes(dir, old, old); err != nil {
			t.Fatal(err)
		}
	}

	// Corrupt user lock: the reaper declines, so every tree must survive the pass.
	lockPath := packsrc.LockPath(paths.UserConfigPath())
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lockPath, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	o := &Options{Now: time.Now, Getenv: os.Getenv}
	if r := o.reapPackTrees(nil); r.Verdict != storegc.VerdictUnknown {
		t.Fatalf("reapPackTrees with corrupt lock: verdict %v, want VerdictUnknown", r.Verdict)
	}
	if _, err := os.Stat(filepath.Join(trees, "aaa3-sub")); err != nil {
		t.Fatalf("tree removed while lock unreadable: %v", err)
	}

	if err := os.Remove(lockPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(HousekeepingStampPath("pack-trees")); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	// The pass reclaims the oldest tree beyond the keep-3 window and keeps the rest.
	pass := storegc.New(time.Now).NewPass()
	if _, err := o.runStoreGCPassWithRuntime("", pass, func() bool { return false }); err != nil {
		t.Fatalf("runStoreGCPassWithRuntime: %v", err)
	}
	if _, err := os.Stat(filepath.Join(trees, "aaa0-sub")); !os.IsNotExist(err) {
		t.Errorf("oldest unused tree should be reclaimed, stat err=%v", err)
	}
	for _, keep := range names[1:] {
		if _, err := os.Stat(filepath.Join(trees, keep)); err != nil {
			t.Errorf("kept tree %s missing: %v", keep, err)
		}
	}
}

// TestStoreGCPassCapsTheSharedCacheBySize pins c5: `yolo internal store-gc` (this pass) reaches the
// OQ-GSM2 byte cap over the allowlisted shared cache/, evicting the oldest file over the line and
// leaving an ad-hoc top-level dir under cache/ alone.
func TestStoreGCPassCapsTheSharedCacheBySize(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("YOLO_VERSION", "")
	origHigh, origTarget := prune.CacheSizeHighBytes, prune.CacheSizeTargetBytes
	prune.CacheSizeHighBytes, prune.CacheSizeTargetBytes = 150, 100
	t.Cleanup(func() { prune.CacheSizeHighBytes, prune.CacheSizeTargetBytes = origHigh, origTarget })

	cache := filepath.Join(paths.GlobalStorage(), "cache")
	write := func(rel string, age time.Duration) string {
		p := filepath.Join(cache, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, make([]byte, 100), 0o600); err != nil {
			t.Fatal(err)
		}
		when := time.Now().Add(-age)
		if err := os.Chtimes(p, when, when); err != nil {
			t.Fatal(err)
		}
		return p
	}
	oldest := write("uv/a/oldest", 3*time.Hour)
	newest := write("uv/a/newest", time.Minute)
	adhoc := write("adhoc-tool/big", 48*time.Hour)

	o := &Options{Now: time.Now, Getenv: os.Getenv, IsMacOS: false}
	pass := storegc.New(o.Now).NewPass()
	if _, err := o.runStoreGCPassWithRuntime("", pass, func() bool { return false }); err != nil {
		t.Fatalf("runStoreGCPassWithRuntime: %v", err)
	}
	if _, err := os.Stat(oldest); !os.IsNotExist(err) {
		t.Errorf("the oldest allowlisted file over the cap should be evicted, stat err=%v", err)
	}
	if _, err := os.Stat(newest); err != nil {
		t.Errorf("the newest file should survive once the target is met: %v", err)
	}
	if _, err := os.Stat(adhoc); err != nil {
		t.Errorf("an ad-hoc top-level dir under cache/ must never be swept: %v", err)
	}
}
