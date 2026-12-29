package prune

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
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
