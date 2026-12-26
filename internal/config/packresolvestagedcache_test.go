package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

func TestResolvePackForProcessSharesFilteredContentWithoutTempEntries(t *testing.T) {
	packload.ReleaseEmbedded()
	t.Cleanup(packload.ReleaseEmbedded)
	root, tmp := t.TempDir(), t.TempDir()
	t.Setenv("TMPDIR", tmp)
	if err := os.WriteFile(filepath.Join(root, "pack.toml"), []byte("schema = 1\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "data"), []byte("first"), 0644); err != nil {
		t.Fatal(err)
	}
	entry := PackEntry{Source: "file://" + root, Name: "cached", Exclude: []string{"absent"}}
	resolve := func() string {
		t.Helper()
		res, err := ResolvePackForProcess(entry, ResolvePackSpec{})
		if err != nil || res.Pack == nil {
			t.Fatalf("resolve: %+v, %v", res, err)
		}
		return res.Pack.Root
	}
	first := resolve()
	for range 20 {
		if got := resolve(); got != first {
			t.Fatalf("duplicate staging: %s != %s", got, first)
		}
	}
	// A second reader re-adopts the on-disk tree after the first reader releases its hold.
	packload.ReleaseEmbedded()
	if got := resolve(); got != first {
		t.Fatalf("second reader did not share: %s != %s", got, first)
	}
	hashDir := filepath.Dir(first)
	dirs, err := os.ReadDir(hashDir)
	if err != nil || len(dirs) != 2 {
		t.Fatalf("hash inventory: %v, %v", dirs, err)
	}
	// Other tests may hold other keys in $WORK; our key has exactly one slug and lease.
	if got, err := unsharedTempEntries(tmp); err != nil || len(got) != 0 {
		t.Fatalf("TMPDIR writes: %v, %v", got, err)
	}
	if err := os.WriteFile(filepath.Join(root, "data"), []byte("other"), 0644); err != nil {
		t.Fatal(err)
	}
	edited := resolve()
	if edited == first {
		t.Fatal("local content edit reused stale hash")
	}
	entry.Exclude = []string{"data"}
	if got := resolve(); got == edited || got == first {
		t.Fatal("filter edit reused stale hash")
	}
}
