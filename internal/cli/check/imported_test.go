package check

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
)

func TestCheckReadsImportedLayerAndReportsIt(t *testing.T) {
	tmp := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(tmp); err == nil {
		tmp = resolved
	}
	home := filepath.Join(tmp, "home")
	ws := filepath.Join(tmp, "ws")
	if err := os.MkdirAll(filepath.Join(home, ".config", "yolo-jail", "workspaces"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("XDG_DATA_HOME", "")

	// Workspace config sets workspace_readonly to [] — required source locks must still survive.
	if err := os.WriteFile(filepath.Join(ws, "yolo-jail.jsonc"), []byte(`{"workspace_readonly": []}`), 0o600); err != nil {
		t.Fatal(err)
	}
	impPath := config.ImportedFilePath(ws)
	impBody := `workspace = "` + ws + `"
packs = ["codex"]
workspace_readonly = [".safehouse"]

[imported]
tool = "safehouse"
version = "1.0.0"
date = "2026-12-07"
[imported.lock_hashes]
".safehouse" = "deadbeef"
`
	if err := os.WriteFile(impPath, []byte(impBody), 0o600); err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	r := newReporter(&buf, false)
	opts := NewDefaultOptions()
	opts.Workspace = ws
	opts.Getenv = func(string) string { return "" }
	opts.PathExists = func(p string) bool { _, err := os.Stat(p); return err == nil }
	userCfg, wsCfg, src, failed := opts.sectionConfigFilesWithStrictness(r, ws, true)
	if failed {
		t.Fatalf("sectionConfigFilesWithStrictness failed:\n%s", stripANSI(buf.String()))
	}
	if !strings.Contains(stripANSI(buf.String()), "Parsed imported config:") || !strings.Contains(stripANSI(buf.String()), filepath.Base(impPath)) {
		t.Fatalf("expected Parsed imported config report:\n%s", stripANSI(buf.String()))
	}
	merged := mergeScopes(userCfg, wsCfg, src, ws)
	if v, ok := merged.Get("workspace_readonly"); !ok {
		t.Fatalf("merged config missing required source lock in workspace_readonly")
	} else {
		list, _ := v.([]any)
		if len(list) != 1 || list[0] != ".safehouse" {
			t.Fatalf("merged workspace_readonly = %v, want [.safehouse]", list)
		}
	}

	// sectionPacks sees codex from .imported.toml (no no-packs warning).
	buf.Reset()
	r2 := newReporter(&buf, false)
	opts.sectionPacks(r2, jsonx.NewOrderedMap())
	if strings.Contains(stripANSI(buf.String()), config.NoPacksMessage) {
		t.Fatalf("sectionPacks did not see imported codex pack:\n%s", stripANSI(buf.String()))
	}
}
