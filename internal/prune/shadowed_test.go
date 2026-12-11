package prune

import (
	"os"
	"path/filepath"
	"testing"
)

func seedShadowed(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	for _, rel := range ShadowedHomePaths {
		d := filepath.Join(home, rel, "sub")
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "f"), []byte("data"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return home
}

func TestPruneShadowedHomeApplyEmptiesButPreservesAnchors(t *testing.T) {
	home := seedShadowed(t)
	_, n := PruneShadowedHome(home, false)
	if n != len(ShadowedHomePaths) {
		t.Fatalf("dry-run before apply counted %d, want %d", n, len(ShadowedHomePaths))
	}
	if _, n := PruneShadowedHome(home, true); n != len(ShadowedHomePaths) {
		t.Fatalf("apply counted %d, want %d", n, len(ShadowedHomePaths))
	}
	for _, rel := range ShadowedHomePaths {
		ents, err := os.ReadDir(filepath.Join(home, rel))
		if err != nil || len(ents) != 0 {
			t.Fatalf("%s: anchor must remain and be empty (err=%v, entries=%d)", rel, err, len(ents))
		}
	}
}

func TestPruneShadowedHomeDryRunAfterApplyReportsNothing(t *testing.T) {
	home := seedShadowed(t)
	PruneShadowedHome(home, true)
	b, n := PruneShadowedHome(home, false)
	if b != 0 || n != 0 {
		t.Fatalf("dry-run after apply = (%d, %d), want (0, 0)", b, n)
	}
	if b, n := PruneShadowedHome(home, true); b != 0 || n != 0 {
		t.Fatalf("second apply = (%d, %d), want (0, 0)", b, n)
	}
}
