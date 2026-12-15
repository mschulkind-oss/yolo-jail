package configmigrate

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWorkspaceMigrationBackupsGoUnderDotYolo(t *testing.T) {
	env(t)
	ws := realDir(t)
	userDir := realDir(t)

	write(t, filepath.Join(userDir, "config.jsonc"), "{\n  \"packs\": []\n}\n")
	write(t, filepath.Join(ws, "yolo-jail.jsonc"), "{\n  \"include_if_found\": [\"sub/extra.jsonc\"],\n  \"network\": {\"mode\": \"bridge\"}\n}\n")
	write(t, filepath.Join(ws, "sub", "extra.jsonc"), "{\n  \"mise_tools\": {\"lua\": \"5.4.9\"}\n}\n")

	p := plan(t, Request{UserConfigDir: userDir, Workspace: ws})
	if _, err := Apply(p, ApplyOptions{}); err != nil {
		t.Fatalf("Apply: %v", err)
	}

	// User-scope backup stays beside the original.
	if !exists(filepath.Join(userDir, "config.jsonc.pre-migrate")) {
		t.Errorf("user-scope backup missing at %s", filepath.Join(userDir, "config.jsonc.pre-migrate"))
	}

	// Workspace-scope backups must NOT be in the repo root or sub/ directory.
	for _, unwanted := range []string{
		filepath.Join(ws, "yolo-jail.jsonc.pre-migrate"),
		filepath.Join(ws, "sub", "extra.jsonc.pre-migrate"),
	} {
		if exists(unwanted) {
			t.Errorf("workspace backup left outside .yolo/: %s", unwanted)
		}
	}

	// Workspace-scope backups must be mirrored under .yolo/pre-migrate/.
	for _, want := range []string{
		filepath.Join(ws, ".yolo", "pre-migrate", "yolo-jail.jsonc.pre-migrate"),
		filepath.Join(ws, ".yolo", "pre-migrate", "sub", "extra.jsonc.pre-migrate"),
		filepath.Join(ws, ".yolo", ".gitignore"),
	} {
		if !exists(want) {
			t.Errorf("expected workspace backup/state file missing: %s", want)
		}
	}
}

func TestWorkspaceMigrationSymlinkBackupPreservesLinkTextUnderDotYolo(t *testing.T) {
	env(t)
	root := realDir(t)
	ws := filepath.Join(root, "ws")
	dots := filepath.Join(root, "dots")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	const orig = "{\n  \"network\": {\"mode\": \"bridge\"}\n}\n"
	write(t, filepath.Join(dots, "ws.jsonc"), orig)
	if err := os.Symlink("../dots/ws.jsonc", filepath.Join(ws, "yolo-jail.jsonc")); err != nil {
		t.Fatal(err)
	}

	p := plan(t, Request{Workspace: ws})
	if _, err := Apply(p, ApplyOptions{}); err != nil {
		t.Fatalf("Apply: %v", err)
	}

	if lexists(filepath.Join(ws, "yolo-jail.jsonc.pre-migrate")) {
		t.Fatalf("symlink backup left in workspace root")
	}
	backup := filepath.Join(ws, ".yolo", "pre-migrate", "yolo-jail.jsonc.pre-migrate")
	linkText, err := os.Readlink(backup)
	if err != nil {
		t.Fatalf("Readlink(%s): %v", backup, err)
	}
	if linkText != "../dots/ws.jsonc" {
		t.Errorf("backup symlink text = %q, want %q", linkText, "../dots/ws.jsonc")
	}
	if got, _ := os.ReadFile(filepath.Join(dots, "ws.jsonc")); string(got) != orig {
		t.Errorf("symlink target was modified: %q", got)
	}
}
