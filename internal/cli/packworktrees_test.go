package cli

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/packworktree"
)

// localWorktreePack writes a local directory pack that declares one worktree root.
func localWorktreePack(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "mypack")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := "name = \"mypack\"\nworktree_roots = [{ path = \".mytool/wt\", pattern = \"w-*\" }]\n"
	if err := os.WriteFile(filepath.Join(dir, "pack.toml"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func pwPackNames(roots []packworktree.PackRoots) map[string]bool {
	out := map[string]bool{}
	for _, r := range roots {
		out[r.Pack] = true
	}
	return out
}

// A local pack the workspace selects contributes its declaration, read in place, beside the
// shipped packs.
func TestPackWorktreeRootsIncludesSelectedLocalPack(t *testing.T) {
	dir := localWorktreePack(t)
	selected := func(string) ([]config.PackEntry, error) {
		return []config.PackEntry{{Name: "mypack", Source: "file://" + dir, LocalPath: dir}}, nil
	}
	got := packWorktreeRoots(selected)(t.TempDir())
	names := pwPackNames(got)
	if !names["mypack"] {
		t.Fatalf("roots = %+v, want the selected local pack's declaration", got)
	}
	if !names["claude"] {
		t.Fatalf("roots = %+v, want the shipped claude declaration too", got)
	}
}

// When the workspace's selection cannot be read, the shipped packs are still the answer and
// nothing fails.
func TestPackWorktreeRootsFallsBackToShippedPacks(t *testing.T) {
	selected := func(string) ([]config.PackEntry, error) { return nil, errors.New("unreadable config") }
	names := pwPackNames(packWorktreeRoots(selected)(t.TempDir()))
	if !names["claude"] || len(names) != 1 {
		t.Fatalf("fallback roots = %v, want only the shipped claude declaration", names)
	}
}

// Pin the call site: storesOptions must hand yolo stores a provider that finds the shipped
// claude root in a real workspace.
func TestStoresOptionsWiresPackWorktreeRoots(t *testing.T) {
	stubStoresDiscover(t)
	opts, rc := storesOptions([]string{"stores"}, io.Discard)
	if rc != 0 {
		t.Fatalf("rc=%d", rc)
	}
	if opts.PackWorktreeRoots == nil {
		t.Fatal("storesOptions did not inject the pack worktree root provider")
	}
	if !pwPackNames(opts.PackWorktreeRoots(t.TempDir()))["claude"] {
		t.Fatal("the injected provider does not yield the shipped claude declaration")
	}
}
