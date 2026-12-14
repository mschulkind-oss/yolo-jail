package macosuser

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestBuildForkBuildPlanSelfModeWiresPersistentBuildCache verifies that a run-as-you
// fork/tree build given a persistent BuildCacheDir opens that directory read-write in its
// Seatbelt profile (while keeping homes.Machine, homes.Shared, loopback, and nix daemon denied
// last) and exports GOCACHE/GOMODCACHE/npm/pnpm/uv cache paths plus -modcacherw.
func TestBuildForkBuildPlanSelfModeWiresPersistentBuildCache(t *testing.T) {
	cacheDir := "/Users/you/.local/share/yolo-jail/build-cache"

	for _, tc := range []struct {
		name    string
		treeDir string
	}{
		{"fork build", ""},
		{"tree build", ".pi/agent/extensions/foo"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts := testSelfForkBuildOptions()
			opts.TreeDir = tc.treeDir
			opts.BuildCacheDir = cacheDir
			plan := BuildForkBuildPlan(opts)
			if probs := ForkBuildPlanInvariants(plan); len(probs) > 0 {
				t.Fatalf("ForkBuildPlanInvariants failed:\n  %s", strings.Join(probs, "\n  "))
			}
			if plan.BuildCacheDir != cacheDir {
				t.Fatalf("plan.BuildCacheDir = %q, want %q", plan.BuildCacheDir, cacheDir)
			}
			if !strings.Contains(plan.Seatbelt, `(subpath "`+cacheDir+`")`) {
				t.Errorf("Seatbelt profile missing build-cache subpath %q", cacheDir)
			}
			script := plan.DriverArgv[len(plan.DriverArgv)-1]
			for _, want := range []string{
				"GOCACHE=" + shQuote(filepath.Join(cacheDir, "go-build")),
				"GOMODCACHE=" + shQuote(filepath.Join(cacheDir, "go-mod")),
				"NPM_CONFIG_CACHE=" + shQuote(filepath.Join(cacheDir, "npm")),
				"PNPM_STORE_DIR=" + shQuote(filepath.Join(cacheDir, "pnpm-store")),
				"UV_CACHE_DIR=" + shQuote(filepath.Join(cacheDir, "uv")),
				"-modcacherw",
			} {
				if !strings.Contains(script, want) {
					t.Errorf("build script missing %q:\n%s", want, script)
				}
			}
		})
	}

	t.Run("account mode ignores host BuildCacheDir", func(t *testing.T) {
		opts := testForkBuildOptions()
		opts.BuildCacheDir = cacheDir
		plan := BuildForkBuildPlan(opts)
		if probs := ForkBuildPlanInvariants(plan); len(probs) > 0 {
			t.Fatalf("ForkBuildPlanInvariants failed:\n  %s", strings.Join(probs, "\n  "))
		}
		if plan.BuildCacheDir != "" {
			t.Errorf("account mode plan.BuildCacheDir = %q, want empty", plan.BuildCacheDir)
		}
		script := plan.DriverArgv[len(plan.DriverArgv)-1]
		if strings.Contains(script, "GOCACHE=") || strings.Contains(script, "GOMODCACHE=") {
			t.Errorf("account mode build script must not point GOCACHE/GOMODCACHE at host user dir:\n%s", script)
		}
	})
}

// TestRemoveCaptureScratchMakesReadOnlyGoModCacheWritableBeforeRm verifies that
// removeCaptureScratch makes read-only Go module cache directories (0555) and files (0444)
// writable before invoking rm -rf, so teardown succeeds on the first pass with zero
// "Permission denied" lines on stderr and never follows symlinks outside the staging tree.
func TestRemoveCaptureScratchMakesReadOnlyGoModCacheWritableBeforeRm(t *testing.T) {
	root := t.TempDir()
	staging := filepath.Join(root, "fork-abc")
	modDir := filepath.Join(staging, "tmp", "gomodcache", "example.com", "mod@v1.0.0")
	if err := os.MkdirAll(modDir, 0o755); err != nil {
		t.Fatal(err)
	}
	modFile := filepath.Join(modDir, "go.mod")
	if err := os.WriteFile(modFile, []byte("module example.com/mod\n"), 0o444); err != nil {
		t.Fatal(err)
	}
	// Symlink to an outside read-only file: makeTreeWritable must not chmod the target.
	outside := filepath.Join(root, "outside.txt")
	if err := os.WriteFile(outside, []byte("keep-ro"), 0o444); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(staging, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(modDir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = os.Chmod(modDir, 0o755)
		_ = os.Chmod(outside, 0o644)
	})

	var stderr bytes.Buffer
	var runs int
	deps := Deps{
		Run: func(argv []string) int {
			runs++
			cmd := exec.Command(argv[0], argv[1:]...)
			cmd.Stderr = &stderr
			if err := cmd.Run(); err != nil {
				return 1
			}
			return 0
		},
	}
	plan := CapturePlan{StagingRoot: staging}
	if ok := removeCaptureScratch(deps, plan); !ok {
		t.Fatalf("removeCaptureScratch returned false; stderr=%q", stderr.String())
	}
	if runs != 1 {
		t.Errorf("removeCaptureScratch ran %d commands, want 1 (first-pass rm -rf)", runs)
	}
	if stderr.Len() != 0 {
		t.Errorf("rm -rf emitted stderr noise:\n%s", stderr.String())
	}
	if _, err := os.Stat(staging); !os.IsNotExist(err) {
		t.Errorf("staging tree still exists after removeCaptureScratch: %v", err)
	}
	fi, err := os.Stat(outside)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o444 {
		t.Errorf("symlink target perm = %o, want 0444 (must not follow symlinks)", fi.Mode().Perm())
	}
}
