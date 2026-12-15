package prune

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

func TestDefaultPruneNeverTouchesWorkspaceDurableOrState(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ws := filepath.Join(base, "proj")
	now := time.Date(2026, 7, 18, 12, 0, 0, 0, time.UTC)
	old := now.Add(-90 * 24 * time.Hour)

	durableFile := filepath.Join(ws, ".yolo", "durable", "scratch", "keep.bin")
	setupFile := filepath.Join(ws, ".yolo", "setups", "podman-self", "home", "keep.dat")
	uhFile := filepath.Join(ws, ".yolo", "unified-home", ".cache", "keep.blob")
	for _, p := range []string{durableFile, setupFile, uhFile} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, make([]byte, 512), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}

	o, _ := baseOpts(t)
	o.Workspace = ws
	o.Apply = true
	o.Now = func() time.Time { return now }
	var out bytes.Buffer
	o.Out = &out

	if rc := Run(o); rc != 0 {
		t.Fatalf("default prune --apply rc = %d\n%s", rc, out.String())
	}

	for _, p := range []string{durableFile, setupFile, uhFile} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("default `yolo prune --apply` touched %s: %v", p, err)
		}
	}
	if strings.Contains(out.String(), "Workspace durable dirs") {
		t.Errorf("default prune should not run opt-in workspace durable section:\n%s", out.String())
	}
}

func TestOptInWorkspacePruneDryRunAndApply(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ws := filepath.Join(base, "proj")
	now := time.Date(2026, 7, 18, 12, 0, 0, 0, time.UTC)
	old := now.Add(-45 * 24 * time.Hour)
	fresh := now.Add(-2 * 24 * time.Hour)

	oldDurable := filepath.Join(ws, ".yolo", "durable", "scratch", "old.bin")
	freshDurable := filepath.Join(ws, ".yolo", "durable", "scratch", "fresh.bin")
	oldSetup := filepath.Join(ws, ".yolo", "setups", "podman-self", "home", "old.dat")
	freshHome := filepath.Join(ws, ".yolo", "setups", "podman-self", paths.FreshHomePrefix+"123", "old-in-fresh.dat")
	prismFile := filepath.Join(ws, ".yolo", "setups", "podman-self", "prism", "old-prism.dat")
	oldUH := filepath.Join(ws, ".yolo", "unified-home", ".cache", "old.blob")
	transcript := filepath.Join(ws, ".yolo", "unified-home", ".claude", "projects", "-workspace", "s.jsonl")

	for p, mtime := range map[string]time.Time{
		oldDurable:   old,
		freshDurable: fresh,
		oldSetup:     old,
		freshHome:    old,
		prismFile:    old,
		oldUH:        old,
		transcript:   old,
	} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, make([]byte, 1000), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, mtime, mtime); err != nil {
			t.Fatal(err)
		}
	}

	// 1. Dry-run: nothing deleted.
	o, _ := baseOpts(t)
	o.Workspace = ws
	o.Now = func() time.Time { return now }
	o.WorkspaceDurableAge = 30
	o.WorkspaceSetupsAge = 30
	o.WorkspaceUnifiedHomeAge = 30
	var dryOut bytes.Buffer
	o.Out = &dryOut

	if rc := Run(o); rc != 0 {
		t.Fatalf("dry-run rc = %d\n%s", rc, dryOut.String())
	}
	for _, p := range []string{oldDurable, oldSetup, oldUH} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("dry-run removed %s: %v", p, err)
		}
	}
	if !strings.Contains(dryOut.String(), "would remove 1000 B across 1 file(s)") {
		t.Errorf("dry-run output missing expected summary:\n%s", dryOut.String())
	}

	// 2. Apply with JSON: old targets removed, fresh and protected files preserved.
	o.Apply = true
	o.Format = "json"
	var jsonOut bytes.Buffer
	o.Out = &jsonOut
	if rc := Run(o); rc != 0 {
		t.Fatalf("apply rc = %d\n%s", rc, jsonOut.String())
	}

	for _, gone := range []string{oldDurable, oldSetup, oldUH} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Errorf("apply should have removed %s (err=%v)", gone, err)
		}
	}
	for _, kept := range []string{freshDurable, freshHome, prismFile, transcript} {
		if _, err := os.Stat(kept); err != nil {
			t.Errorf("apply must preserve %s: %v", kept, err)
		}
	}

	var rep Report
	if err := json.Unmarshal(jsonOut.Bytes(), &rep); err != nil {
		t.Fatalf("json.Unmarshal: %v\n%s", err, jsonOut.String())
	}
	cats := map[string]int64{}
	for _, c := range rep.Categories {
		cats[c.Name] = c.Bytes
	}
	for _, key := range []string{"workspace_durable", "workspace_setups", "workspace_unified_home"} {
		if cats[key] != 1000 {
			t.Errorf("JSON category %q = %d, want 1000", key, cats[key])
		}
	}
}

func TestOptInWorkspacePruneRefusesAndSkipsSymlinks(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 7, 18, 12, 0, 0, 0, time.UTC)
	old := now.Add(-60 * 24 * time.Hour)

	outside := filepath.Join(base, "outside")
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	outsideFile := filepath.Join(outside, "victim.bin")
	if err := os.WriteFile(outsideFile, make([]byte, 2048), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(outsideFile, old, old)

	// Case 1: .yolo/durable is a symlink to outside -> refused, outsideFile untouched.
	ws1 := filepath.Join(base, "ws1")
	if err := os.MkdirAll(filepath.Join(ws1, ".yolo"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(ws1, ".yolo", "durable")); err != nil {
		t.Fatal(err)
	}
	res1 := PruneWorkspaceDurable([]string{ws1}, 30, true, now)
	if len(res1.Errors) == 0 {
		t.Errorf("expected symlink refusal error for symlinked .yolo/durable")
	}
	if _, err := os.Stat(outsideFile); err != nil {
		t.Errorf("symlinked .yolo/durable deleted outside file: %v", err)
	}

	// Case 2: real .yolo/durable containing a symlink to outside -> symlink skipped, outsideFile untouched.
	ws2 := filepath.Join(base, "ws2")
	dur2 := filepath.Join(ws2, ".yolo", "durable")
	if err := os.MkdirAll(dur2, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dur2, "escape-dir")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideFile, filepath.Join(dur2, "escape-file")); err != nil {
		t.Fatal(err)
	}
	res2 := PruneWorkspaceDurable([]string{ws2}, 30, true, now)
	if res2.SkippedSymlinks != 2 {
		t.Errorf("SkippedSymlinks = %d, want 2", res2.SkippedSymlinks)
	}
	if _, err := os.Stat(outsideFile); err != nil {
		t.Errorf("internal symlink deleted outside file: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(dur2, "escape-dir")); err != nil {
		t.Errorf("symlink entry itself should not be followed/removed: %v", err)
	}
}
