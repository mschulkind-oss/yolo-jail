package testutil

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// startupRepoRoot is resolved once at package initialization from os.Getwd(),
// before any test can chdir into a temporary directory.
var startupRepoRoot = func() string {
	wd, err := os.Getwd()
	if err != nil {
		return ""
	}
	return walkUpForGoMod(wd)
}()

func walkUpForGoMod(start string) string {
	dir, err := filepath.Abs(start)
	if err != nil {
		return ""
	}
	for {
		if info, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil && !info.IsDir() {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

// FindRepoRoot returns the repository root directory by walking up from the
// working directory until a directory containing go.mod is found, falling back
// to runtime.Caller(0) when built without -trimpath.
func FindRepoRoot() (string, error) {
	if startupRepoRoot != "" {
		return startupRepoRoot, nil
	}
	if wd, err := os.Getwd(); err == nil {
		if root := walkUpForGoMod(wd); root != "" {
			return root, nil
		}
	}
	if _, thisFile, _, ok := runtime.Caller(0); ok && filepath.IsAbs(thisFile) {
		if root := walkUpForGoMod(filepath.Dir(thisFile)); root != "" {
			return root, nil
		}
	}
	if envRoot := os.Getenv("YOLO_TEST_REPO_ROOT"); envRoot != "" {
		if root := walkUpForGoMod(envRoot); root != "" {
			return root, nil
		}
	}
	return "", fmt.Errorf("cannot locate repository root (no go.mod found from working directory or caller path)")
}

// RepoRoot returns the repository root directory or fails the test.
func RepoRoot(t testing.TB) string {
	t.Helper()
	root, err := FindRepoRoot()
	if err != nil {
		t.Fatalf("locate repo root: %v", err)
	}
	return root
}
