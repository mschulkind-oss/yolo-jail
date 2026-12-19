package homepath

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

func canonicalTempDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if canon, err := filepath.EvalSymlinks(dir); err == nil {
		return canon
	}
	return dir
}

func TestValidateHomeRel(t *testing.T) {
	valid := map[string]string{
		".gemini/antigravity-cli":  ".gemini/antigravity-cli",
		"./.pi/agent/sessions/":    ".pi/agent/sessions",
		"go/pkg/mod":               "go/pkg/mod",
		".local/share/tillr/items": ".local/share/tillr/items",
	}
	for in, want := range valid {
		got, err := ValidateHomeRel(in)
		if err != nil {
			t.Errorf("ValidateHomeRel(%q) unexpected error: %v", in, err)
			continue
		}
		if got != want {
			t.Errorf("ValidateHomeRel(%q) = %q, want %q", in, got, want)
		}
	}

	invalid := []string{
		"",
		"   ",
		"/etc/passwd",
		"~",
		"~/.gemini",
		".",
		"..",
		"../outside",
		".gemini/../../outside",
	}
	for _, in := range invalid {
		if _, err := ValidateHomeRel(in); err == nil {
			t.Errorf("ValidateHomeRel(%q) expected error, got nil", in)
		} else {
			var verr *ValidationError
			if !errors.As(err, &verr) {
				t.Errorf("ValidateHomeRel(%q) expected ValidationError, got %T", in, err)
			}
		}
	}
}

func TestResolveLayoutsAndDeduplication(t *testing.T) {
	ws := canonicalTempDir(t)

	// 1. Unified home (dotted).
	unifiedTarget := filepath.Join(paths.UnifiedHome(ws), ".gemini", "antigravity-cli")
	if err := os.MkdirAll(unifiedTarget, 0o755); err != nil {
		t.Fatal(err)
	}

	// 2. Per-setup podman-self trimmed-dot + symlinked duplicate into unified-home.
	podmanHome := paths.SetupHomeState(ws, "podman-self")
	podmanLocal := filepath.Join(podmanHome, "local", "share", "tillr")
	if err := os.MkdirAll(podmanLocal, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(podmanHome, "gemini"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(unifiedTarget, filepath.Join(podmanHome, "gemini", "antigravity-cli")); err != nil {
		t.Fatal(err)
	}

	// 3. Per-setup apple-container-self dotted layout.
	acHome := paths.SetupHomeState(ws, "apple-container-self")
	acTarget := filepath.Join(acHome, ".gemini", "antigravity-cli")
	if err := os.MkdirAll(acTarget, 0o755); err != nil {
		t.Fatal(err)
	}

	// 4. writable_home_dirs backing subtree.
	writableTarget := filepath.Join(podmanHome, config.WritableHomeBackingSubdir, ".custom-agent", "sessions")
	if err := os.MkdirAll(writableTarget, 0o755); err != nil {
		t.Fatal(err)
	}

	// 5. Legacy .yolo/home layout.
	legacyTarget := filepath.Join(paths.LegacyHomeState(ws), "pi", "agent", "sessions")
	if err := os.MkdirAll(legacyTarget, 0o755); err != nil {
		t.Fatal(err)
	}

	res, err := Resolve(ws, ".gemini/antigravity-cli")
	if err != nil {
		t.Fatalf("Resolve(.gemini/antigravity-cli): %v", err)
	}
	if res.SchemaVersion != 1 {
		t.Errorf("SchemaVersion = %d, want 1", res.SchemaVersion)
	}
	if len(res.Paths) != 2 {
		t.Fatalf("got %d paths (%+v), want 2 (unified + apple-container, deduplicating podman symlink)", len(res.Paths), res.Paths)
	}
	if res.Paths[0].HostPath != unifiedTarget || res.Paths[1].HostPath != acTarget {
		t.Errorf("unexpected paths: %+v", res.Paths)
	}

	resLocal, err := Resolve(ws, ".local/share/tillr")
	if err != nil {
		t.Fatalf("Resolve(.local/share/tillr): %v", err)
	}
	if len(resLocal.Paths) != 1 || resLocal.Paths[0].HostPath != podmanLocal {
		t.Errorf("local/share/tillr = %+v, want [%s]", resLocal.Paths, podmanLocal)
	}

	resWritable, err := Resolve(ws, ".custom-agent/sessions")
	if err != nil {
		t.Fatalf("Resolve(.custom-agent/sessions): %v", err)
	}
	if len(resWritable.Paths) != 1 || resWritable.Paths[0].HostPath != writableTarget {
		t.Errorf("writable = %+v, want [%s]", resWritable.Paths, writableTarget)
	}

	resLegacy, err := Resolve(ws, ".pi/agent/sessions")
	if err != nil {
		t.Fatalf("Resolve(.pi/agent/sessions): %v", err)
	}
	if len(resLegacy.Paths) != 1 || resLegacy.Paths[0].HostPath != legacyTarget {
		t.Errorf("legacy = %+v, want [%s]", resLegacy.Paths, legacyTarget)
	}
}

func TestResolveEmptyAndErrors(t *testing.T) {
	ws := canonicalTempDir(t)

	// No .yolo dir -> empty non-nil slice.
	res, err := Resolve(ws, ".gemini/antigravity-cli")
	if err != nil {
		t.Fatalf("Resolve with no .yolo: %v", err)
	}
	if res.Paths == nil || len(res.Paths) != 0 {
		t.Errorf("expected empty non-nil slice, got %#v", res.Paths)
	}

	// Symlinked .yolo -> error.
	outside := canonicalTempDir(t)
	if err := os.Symlink(outside, paths.WorkspaceStateDir(ws)); err != nil {
		t.Fatal(err)
	}
	if _, err := Resolve(ws, ".gemini/antigravity-cli"); err == nil {
		t.Fatal("expected error for symlinked .yolo")
	}

	// Missing workspace -> error.
	if _, err := Resolve(filepath.Join(ws, "does-not-exist"), ".gemini/antigravity-cli"); err == nil {
		t.Fatal("expected error for missing workspace")
	}
}
