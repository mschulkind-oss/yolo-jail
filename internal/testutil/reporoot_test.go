package testutil

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRepoRootFindsGoModAcrossChdir(t *testing.T) {
	root := RepoRoot(t)
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("RepoRoot(%q) missing go.mod: %v", root, err)
	}

	tmp := t.TempDir()
	t.Chdir(tmp)
	if got := RepoRoot(t); got != root {
		t.Fatalf("RepoRoot after chdir = %q, want %q", got, root)
	}
}
