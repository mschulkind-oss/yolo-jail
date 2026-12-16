package prune

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

func TestPruneTempRootRespectsLeasesSymlinksAndAge(t *testing.T) {
	root := t.TempDir()
	now := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	oldTime := now.Add(-48 * time.Hour)
	recentTime := now.Add(-2 * time.Hour)

	// 1. Stale unleased dir (>24h) -> reaped.
	staleDir := filepath.Join(root, "yolo-skills-stale")
	if err := os.MkdirAll(staleDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(staleDir, "data"), []byte("12345"), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(staleDir, oldTime, oldTime)

	// 2. Young unleased dir (<24h) -> kept.
	youngDir := filepath.Join(root, "yolo-pack-young")
	if err := os.MkdirAll(youngDir, 0o700); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(youngDir, recentTime, recentTime)

	// 3. Leased dir with active flock (even if old) -> kept.
	liveDir := filepath.Join(root, "yolo-workspace-skills-live")
	if err := os.MkdirAll(liveDir, 0o700); err != nil {
		t.Fatal(err)
	}
	leaseFile, err := os.OpenFile(filepath.Join(liveDir, packload.EmbeddedLeaseName), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer leaseFile.Close()
	if err := syscall.Flock(int(leaseFile.Fd()), syscall.LOCK_SH|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(liveDir, oldTime, oldTime)

	// 4. Leased dir with free flock and >embeddedReapFloor -> reaped.
	deadLeasedDir := filepath.Join(root, "yolo-workspace-skills-dead")
	if err := os.MkdirAll(deadLeasedDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(deadLeasedDir, packload.EmbeddedLeaseName), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(deadLeasedDir, recentTime, recentTime)

	// 5. Symlink -> skipped (never followed or removed).
	target := t.TempDir()
	link := filepath.Join(root, "yolo-link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}

	// Dry run first.
	dry := PruneTempRoot(root, false, now)
	if dry.RemovedCount() != 2 {
		t.Fatalf("dry RemovedCount = %d, want 2 (%+v)", dry.RemovedCount(), dry.Removed)
	}
	if _, err := os.Stat(staleDir); err != nil {
		t.Errorf("dry run removed staleDir: %v", err)
	}

	// Apply.
	applied := PruneTempRoot(root, true, now)
	if applied.RemovedCount() != 2 {
		t.Fatalf("applied RemovedCount = %d, want 2", applied.RemovedCount())
	}
	if _, err := os.Stat(staleDir); !os.IsNotExist(err) {
		t.Errorf("staleDir still exists after apply")
	}
	if _, err := os.Stat(deadLeasedDir); !os.IsNotExist(err) {
		t.Errorf("deadLeasedDir still exists after apply")
	}
	if _, err := os.Stat(youngDir); err != nil {
		t.Errorf("youngDir was removed: %v", err)
	}
	if _, err := os.Stat(liveDir); err != nil {
		t.Errorf("liveDir with held lease was removed: %v", err)
	}
	if _, err := os.Lstat(link); err != nil {
		t.Errorf("symlink was removed: %v", err)
	}
}
