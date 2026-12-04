package entrypoint

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
)

// TestGuestHistoryLinkIsRelative pins UHP-D29: the per_jail_history link names its
// target relative to its own directory, so it still resolves after the workspace
// that holds the home is renamed.
func TestGuestHistoryLinkIsRelative(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ws := filepath.Join(root, "ws")
	home := filepath.Join(ws, "home")
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	e := NewEnv(map[string]string{"JAIL_HOME": home, "YOLO_HOST_DIR": "/host/project"})
	e.Home = home
	h := packdecl.Hook{Name: HookPerJailHistory, File: ".tool/history.jsonl"}
	if err := os.MkdirAll(filepath.Join(home, ".tool"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := e.isolateHistoryFile(h); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(home, ".tool", "history.jsonl")
	target, err := os.Readlink(link)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.IsAbs(target) {
		t.Fatalf("history link target %q is absolute", target)
	}
	moved := filepath.Join(root, "moved")
	if err := os.Rename(ws, moved); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(moved, "home", ".tool", "history.jsonl")); err != nil {
		t.Fatalf("link dangles after the workspace moved: %v", err)
	}
}
