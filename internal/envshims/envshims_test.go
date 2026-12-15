package envshims

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBodyForAndNamedTargetRoundTrip(t *testing.T) {
	for _, yolo := range []string{"/usr/local/bin/yolo", "/path with spaces/yolo"} {
		body := BodyFor(yolo, "triage", "claude")
		got, ok := NamedTarget(body, "triage", "claude")
		if !ok || got != yolo {
			t.Fatalf("NamedTarget(%q) = (%q, %v), want (%q, true)", yolo, got, ok, yolo)
		}
	}
	if _, ok := NamedTarget("#!/bin/sh\necho hi\n", "triage", "claude"); ok {
		t.Error("NamedTarget accepted non-yolo script")
	}
}

func TestGenerateAndSyncShims(t *testing.T) {
	home := t.TempDir()
	yolo := "/opt/bin/yolo"

	binDir, res, err := GenerateShims(home, "triage", []string{"claude", "gh"}, yolo)
	if err != nil {
		t.Fatalf("GenerateShims: %v", err)
	}
	wantDir := filepath.Join(home, ".local", "share", "yolo-jail", "envs", "triage", "bin")
	if binDir != wantDir {
		t.Fatalf("binDir = %q, want %q", binDir, wantDir)
	}
	if len(res.Written) != 2 {
		t.Fatalf("Written = %v, want 2 entries", res.Written)
	}

	for _, cmd := range []string{"claude", "gh"} {
		p := filepath.Join(binDir, cmd)
		info, err := os.Stat(p)
		if err != nil {
			t.Fatalf("stat %s: %v", p, err)
		}
		if info.Mode()&0o111 == 0 {
			t.Errorf("%s is not executable: mode %v", p, info.Mode())
		}
	}

	// Re-sync with only ["claude"] -> "gh" is removed, "claude" is unchanged.
	_, res2, err := GenerateShims(home, "triage", []string{"claude"}, yolo)
	if err != nil {
		t.Fatalf("second GenerateShims: %v", err)
	}
	if len(res2.Unchanged) != 1 || res2.Unchanged[0] != "claude" {
		t.Errorf("Unchanged = %v, want [claude]", res2.Unchanged)
	}
	if len(res2.Removed) != 1 || res2.Removed[0] != "gh" {
		t.Errorf("Removed = %v, want [gh]", res2.Removed)
	}
	if _, err := os.Stat(filepath.Join(binDir, "gh")); !os.IsNotExist(err) {
		t.Errorf("stale shim gh was not removed")
	}
}

func TestSyncShimsRefusesToOverwriteForeignFile(t *testing.T) {
	home := t.TempDir()
	binDir := filepath.Join(home, ".local", "share", "yolo-jail", "envs", "triage", "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	foreign := filepath.Join(binDir, "claude")
	if err := os.WriteFile(foreign, []byte("#!/bin/sh\necho custom\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, _, err := GenerateShims(home, "triage", []string{"claude"}, "/opt/bin/yolo"); err == nil {
		t.Fatal("expected error overwriting foreign file, got nil")
	}
}
