package prune

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReapWorkspaceSessionStrays(t *testing.T) {
	ws := t.TempDir()
	agentDir := filepath.Join(ws, ".yolo", "setups", "podman-self", "home", "pi", "agent")
	if err := os.MkdirAll(agentDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(agentDir, "settings.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	strayDir := filepath.Join(ws, ".yolo", "setups", "podman-self", "home", "pi", ".yolo-sessions", "abc123", "agent")
	if err := os.MkdirAll(strayDir, 0o755); err != nil {
		t.Fatal(err)
	}
	strayFile := filepath.Join(strayDir, "or-route-cache.jsonl")
	if err := os.WriteFile(strayFile, []byte("12345\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Dry-run finds and counts bytes without removing.
	dry := ReapWorkspaceSessionStrays(ws, false, false)
	if len(dry.Found) != 1 || dry.Bytes != 6 || len(dry.Removed) != 0 {
		t.Fatalf("dry run = %+v, want 1 found, 6 bytes, 0 removed", dry)
	}
	if _, err := os.Stat(strayFile); err != nil {
		t.Fatalf("dry run removed stray file: %v", err)
	}

	// Running jail skips removal even when apply=true.
	running := ReapWorkspaceSessionStrays(ws, true, true)
	if !running.SkippedRunning || len(running.Removed) != 0 {
		t.Fatalf("running jail = %+v, want SkippedRunning=true, 0 removed", running)
	}
	if _, err := os.Stat(strayFile); err != nil {
		t.Fatalf("running jail removed stray file: %v", err)
	}

	// Stopped jail with apply=true removes the session home while preserving agent/.
	applied := ReapWorkspaceSessionStrays(ws, false, true)
	if len(applied.Removed) != 1 || len(applied.Errors) != 0 {
		t.Fatalf("applied = %+v, want 1 removed, 0 errors", applied)
	}
	if _, err := os.Stat(filepath.Join(ws, ".yolo", "setups", "podman-self", "home", "pi", ".yolo-sessions", "abc123")); !os.IsNotExist(err) {
		t.Fatalf("stray session dir still exists: %v", err)
	}
	if _, err := os.Stat(filepath.Join(agentDir, "settings.json")); err != nil {
		t.Fatalf("shared agent settings.json was harmed: %v", err)
	}
}
