package prune

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestYoloPruneReportsAndDeletesRetainedHostTreesWithWarning pins the `yolo prune` call site for
// retained older patched-extension builds: dry run reports them with the running-session warning
// and keeps disk untouched; --apply deletes only unlinked builds while keeping the linked build
// recorded in host-skills-manifest.json.
func TestYoloPruneReportsAndDeletesRetainedHostTreesWithWarning(t *testing.T) {
	o, gs := baseOpts(t)
	treesDir := filepath.Join(gs, hostTreesLeaf)
	slugDir := filepath.Join(treesDir, "pi-ext")
	older := filepath.Join(slugDir, "v1")
	current := filepath.Join(slugDir, "v2")
	must(t, os.MkdirAll(older, 0o700))
	must(t, os.MkdirAll(current, 0o700))
	must(t, os.WriteFile(filepath.Join(older, "ext.js"), []byte("1234567890"), 0o600))
	must(t, os.WriteFile(filepath.Join(current, "ext.js"), []byte("current"), 0o600))

	linkPath := filepath.Join(t.TempDir(), "pi-ext")
	must(t, os.Symlink(current, linkPath))
	manBytes, err := json.Marshal(map[string]any{
		"entries": map[string]string{linkPath: "pi"},
	})
	must(t, err)
	must(t, os.WriteFile(filepath.Join(gs, "host-skills-manifest.json"), manBytes, 0o600))

	var buf bytes.Buffer
	o.Out = &buf
	if rc := Run(o); rc != 0 {
		t.Fatalf("dry run rc = %d:\n%s", rc, buf.String())
	}
	wantWarn := "  Warning: a running host session may still read these bytes" + "; automatic lease-gated reclaim removes superseded versions no host session holds a lease on, and `yolo prune --apply` can reclaim more of them, never one a host session holds a lease on"
	wantLine := "  would remove: " + FmtBytes(10) + " across 1 older patched-extension build(s) in host-trees/"
	if !hasLine(&buf, wantWarn) {
		t.Errorf("missing running-session warning %q in:\n%s", wantWarn, buf.String())
	}
	if !hasLine(&buf, wantLine) {
		t.Errorf("missing %q in:\n%s", wantLine, buf.String())
	}
	if _, err := os.Stat(older); err != nil {
		t.Fatal("the dry run removed the retained older patched-extension build")
	}

	o.Apply = true
	buf.Reset()
	if rc := Run(o); rc != 0 {
		t.Fatalf("--apply rc = %d:\n%s", rc, buf.String())
	}
	wantApplied := "  removed: " + FmtBytes(10) + " across 1 older patched-extension build(s) in host-trees/"
	if !hasLine(&buf, wantWarn) || !hasLine(&buf, wantApplied) {
		t.Errorf("missing warning or removed line in:\n%s", buf.String())
	}
	if _, err := os.Stat(older); !os.IsNotExist(err) {
		t.Errorf("--apply left the retained older build in place:\n%s", buf.String())
	}
	if _, err := os.Stat(current); err != nil {
		t.Errorf("--apply removed the live linked build: %v", err)
	}
}

// TestPruneHostTreesFailsClosedOnCorruptManifest ensures an unreadable or corrupt
// host-skills-manifest.json never deletes any patched-extension build.
func TestPruneHostTreesFailsClosedOnCorruptManifest(t *testing.T) {
	o, gs := baseOpts(t)
	older := filepath.Join(gs, hostTreesLeaf, "pi-ext", "v1")
	must(t, os.MkdirAll(older, 0o700))
	must(t, os.WriteFile(filepath.Join(older, "ext.js"), []byte("12345"), 0o600))
	must(t, os.WriteFile(filepath.Join(gs, "host-skills-manifest.json"), []byte("{corrupt"), 0o600))

	o.Apply = true
	var buf bytes.Buffer
	o.Out = &buf
	if rc := Run(o); rc == 0 {
		t.Fatalf("rc = 0 on corrupt manifest, want non-zero:\n%s", buf.String())
	}
	if !strings.Contains(buf.String(), "FAILED") {
		t.Errorf("expected FAILED line on corrupt manifest:\n%s", buf.String())
	}
	if _, err := os.Stat(older); err != nil {
		t.Errorf("corrupt manifest caused build deletion: %v", err)
	}
}
