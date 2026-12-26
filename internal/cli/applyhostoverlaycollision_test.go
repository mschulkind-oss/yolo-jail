package cli

// applyhostoverlaycollision_test.go pins the host notch's refusal of a cross-pack config-overlay
// leaf collision (docs/plans/BACKLOG.md, OQ-CO): a writing `yolo host apply` stops before its loss
// confirmation and before any write, and names both packs, the surface and the key.

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

// overlayOnlyPackDir writes a pack whose one contribution is a config-overlay on claude/settings
// setting key to the pack's own name.
func overlayOnlyPackDir(t *testing.T, name, key string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), name)
	writeFile(t, filepath.Join(dir, "pack.json"), `{"name":"`+name+`","description":"d","contributes":[`+
		`{"kind":"config-overlay","surface":"claude/settings","config":{"managed":{"`+key+`":"`+name+`"}}}]}`)
	return dir
}

func TestApplyHostAssertStopsOnAnOverlayCollisionBeforeWriting(t *testing.T) {
	restoreStrict := packload.OverrideSkewTolerance(false)
	t.Cleanup(restoreStrict)
	home := t.TempDir()
	alpha := overlayOnlyPackDir(t, "alpha", "shared")
	beta := overlayOnlyPackDir(t, "beta", "shared")
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("YOLO_PACK_ROOT", "")
	t.Chdir(t.TempDir())
	selectPacksWith(t, home, `"claude",{"source":"file://`+alpha+`","name":"alpha"},`+
		`{"source":"file://`+beta+`","name":"beta"}`, "")
	before := hashTree(t, home)

	rc, report := applyWith(t, true, strings.NewReader("y\n"))
	if rc == 0 {
		t.Fatalf("--assert over a cross-pack overlay collision must refuse; rc=0\n%s", report)
	}
	if after := hashTree(t, home); after != before {
		t.Fatalf("a refused apply wrote into the home\n%s", report)
	}
	for _, want := range []string{"alpha", "beta", "claude/settings", "shared", "Nothing was written"} {
		if !strings.Contains(report, want) {
			t.Errorf("the refusal must contain %q:\n%s", want, report)
		}
	}
	if strings.Contains(report, "Re-run and answer") {
		t.Errorf("the collision stops before the loss confirmation, so it must not ask for one:\n%s", report)
	}
}
