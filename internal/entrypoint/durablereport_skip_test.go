package entrypoint

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/durable"
)

// emptyDurableFixture is a workspace whose durable dir exists and holds nothing.
func emptyDurableFixture(t *testing.T) (ws, dir string) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ws = filepath.Join(base, "ws")
	if err := os.MkdirAll(filepath.Join(ws, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	dir, err = durable.Ensure(ws)
	if err != nil {
		t.Fatal(err)
	}
	return ws, dir
}

// countDurableWork swaps the background count for a counter, restored on cleanup. The boot
// never walks the dir, so the count is the only size work a launch can start.
func countDurableWork(t *testing.T) (measures, background *int) {
	t.Helper()
	var m, b int
	oldStart, oldLook := startDurableCountFn, lookJaild
	t.Cleanup(func() { startDurableCountFn, lookJaild = oldStart, oldLook })
	startDurableCountFn = func(string, string, string) error { b++; return nil }
	lookJaild = func(string) (string, error) { return "/fake/yolo-jaild", nil }
	return &m, &b
}

// An empty durable dir has nothing the size could change in the report, so neither the
// synchronous walk nor the detached count runs; the launch still says it holds nothing.
func TestAnEmptyDurableDirSkipsTheWalkAndTheBackgroundCount(t *testing.T) {
	ws, dir := emptyDurableFixture(t)
	measures, background := countDurableWork(t)
	var log bytes.Buffer
	e := NewEnv(map[string]string{durable.EnvVar: dir})
	e.Workspace = ws
	e.LogOnly = &log
	reportDurableDir(e, time.Now)
	if *measures != 0 || *background != 0 {
		t.Errorf("walks = %d, background counts = %d; want none for an empty durable dir", *measures, *background)
	}
	if want := "durable dir: " + dir + " holds nothing to report"; log.String() != want+"\n" {
		t.Errorf("logged %q, want %q", log.String(), want)
	}
}

// A registration whose directory is gone is still reported, and so the background count still
// starts: the empty-dir skip never hides a disclosure the scan found.
func TestAGoneRegistrationInAnEmptyDurableDirStillCountsAndReports(t *testing.T) {
	ws, dir := emptyDurableFixture(t)
	gone := filepath.Join(ws, ".claude", "worktrees", "gone-land")
	admin := filepath.Join(ws, ".git", "worktrees", "gone")
	if err := os.MkdirAll(admin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(admin, "gitdir"), []byte(gone+"/.git\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(admin, "HEAD"), []byte("ref: refs/heads/gone\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, background := countDurableWork(t)
	var stderr bytes.Buffer
	e := NewEnv(map[string]string{durable.EnvVar: dir})
	e.Workspace = ws
	e.Stderr = &stderr
	reportDurableDir(e, time.Now)
	if *background != 1 {
		t.Errorf("background counts = %d, want 1 when a registration is prunable", *background)
	}
	if !strings.Contains(stderr.String(), "worktree registration points at paths that no longer exist ("+gone+")") {
		t.Errorf("the gone registration is not reported:\n%s", stderr.String())
	}
}
