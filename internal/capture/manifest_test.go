package capture

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// The manifest round-trips through disk unchanged, and it lands at the documented name in the
// ENTRY root — the path slice 4's materialize and slice 5's GC will both address it by.
func TestManifestRoundTripsAtTheDocumentedPath(t *testing.T) {
	root := t.TempDir()
	m := &Manifest{
		Schema:   ManifestSchema,
		Home:     "/var/folders/yolo-capture-staging",
		Surfaces: []string{".npm-global", ".local", "go"},
		Entries: []ManifestEntry{
			{Path: ".local/bin", Kind: KindDir, Mode: "0755"},
			{Path: ".local/bin/claude", Kind: KindSymlink, Target: "/var/folders/yolo-capture-staging/.local/share/claude/versions/1/claude"},
			{Path: ".local/share/claude/versions/1/claude", Kind: KindFile, Mode: "0755", Size: 12},
		},
		AbsoluteRefs: []AbsoluteRef{{
			Path:  ".local/bin/claude",
			Kind:  RefSymlinkTarget,
			Value: "/var/folders/yolo-capture-staging/.local/share/claude/versions/1/claude",
		}},
	}
	must(t, WriteManifest(root, m))

	if got, want := ManifestPath(root), filepath.Join(root, "capture-manifest.json"); got != want {
		t.Errorf("ManifestPath = %q, want %q", got, want)
	}
	if _, err := os.Stat(filepath.Join(TreeDir(root), ManifestName)); !os.IsNotExist(err) {
		t.Errorf("the manifest must live BESIDE tree/, not inside it: %v", err)
	}
	back, err := ReadManifest(root)
	must(t, err)
	if len(back.Entries) != 3 || back.Entries[1].Target != m.Entries[1].Target ||
		back.Home != m.Home || len(back.AbsoluteRefs) != 1 {
		t.Errorf("round trip lost data: %+v", back)
	}
}

// A manifest written by a NEWER yolo is a hard error, not a best-effort parse — the same
// discipline packsrc's lockfile takes, for the same reason: an unknown field may change what
// the known ones mean, and materialize acts on this file.
func TestReadManifestRefusesAHigherSchema(t *testing.T) {
	root := t.TempDir()
	raw, err := json.Marshal(map[string]any{"schema": ManifestSchema + 1, "home": "/home/agent"})
	must(t, err)
	must(t, os.WriteFile(ManifestPath(root), raw, 0o644))

	_, rerr := ReadManifest(root)
	if rerr == nil || !strings.Contains(rerr.Error(), "run `yolo update`") {
		t.Fatalf("want a refusal naming `yolo update`, got %v", rerr)
	}
}

// underPrefix is component-aware in both directions: a sibling directory whose name merely
// starts with the prefix is not a reference into it, and a relative target is never one at all
// (it is already relocatable, and rewriting it would break the very thing it got right).
func TestUnderPrefixIsComponentAwareAndIgnoresRelativeTargets(t *testing.T) {
	cases := []struct {
		prefix, ref string
		want        bool
	}{
		{"/home/agent", "/home/agent/.local/bin/x", true},
		{"/home/agent", "/home/agent", true},
		{"/home/agent", "/home/agentx/.local/bin/x", false},
		{"/home/agent", "../share/x", false},
		{"/home/agent", "x", false},
		{"", "/home/agent/x", false},
	}
	for _, tc := range cases {
		if got := underPrefix(tc.prefix, tc.ref); got != tc.want {
			t.Errorf("underPrefix(%q, %q) = %v, want %v", tc.prefix, tc.ref, got, tc.want)
		}
	}
}

// Repeated manifestUsable and Store.EntryKeys calls on an unchanged manifest must hit the
// in-process stat cache without re-reading or re-validating JSON (YOLO-JAIL-176).
func TestManifestUsableCachesUnchangedManifest(t *testing.T) {
	t.Run("direct manifestUsable valid", func(t *testing.T) {
		root := t.TempDir()
		writeTestManifest(t, root)

		before := manifestUsableReads.Load()
		must(t, manifestUsable(root))
		if got := manifestUsableReads.Load() - before; got != 1 {
			t.Fatalf("first manifestUsable reads = %d, want 1", got)
		}

		for i := 0; i < 5; i++ {
			must(t, manifestUsable(root))
		}
		if got := manifestUsableReads.Load() - before; got != 1 {
			t.Fatalf("repeated manifestUsable reads = %d, want 1 (cache hit)", got)
		}
	})

	t.Run("direct manifestUsable invalid", func(t *testing.T) {
		root := t.TempDir()
		must(t, os.WriteFile(ManifestPath(root), []byte(`{"schema":`), 0o644))

		before := manifestUsableReads.Load()
		if err := manifestUsable(root); err == nil {
			t.Fatal("expected error for truncated manifest")
		}
		if got := manifestUsableReads.Load() - before; got != 1 {
			t.Fatalf("first invalid manifestUsable reads = %d, want 1", got)
		}
		if err := manifestUsable(root); err == nil {
			t.Fatal("expected cached error for unchanged truncated manifest")
		}
		if got := manifestUsableReads.Load() - before; got != 1 {
			t.Fatalf("repeated invalid manifestUsable reads = %d, want 1 (cache hit)", got)
		}
	})

	t.Run("Store.EntryKeys hits cache across calls", func(t *testing.T) {
		s := &Store{Dir: t.TempDir()}
		entry := admitFixture(t, s, "run-1", "BODY\n")

		// First EntryKeys warms the cache (or reuses whatever Admit warmed).
		keys, err := s.EntryKeys()
		must(t, err)
		if !slices.Contains(keys, entry.Key) {
			t.Fatalf("EntryKeys = %v, want %q", keys, entry.Key)
		}

		before := manifestUsableReads.Load()
		for i := 0; i < 3; i++ {
			keys, err = s.EntryKeys()
			must(t, err)
			if !slices.Contains(keys, entry.Key) {
				t.Fatalf("EntryKeys[%d] = %v, want %q", i, keys, entry.Key)
			}
		}
		if got := manifestUsableReads.Load() - before; got != 0 {
			t.Fatalf("repeated EntryKeys triggered %d manifest reads, want 0", got)
		}
	})
}

// Modifying a manifest (size, mtime, or content) or removing it must invalidate the cached result
// so valid->invalid, invalid->valid, and removal transitions are never masked.
func TestManifestUsableInvalidatesOnChangeAndRemoval(t *testing.T) {
	root := t.TempDir()
	path := ManifestPath(root)
	baseTime := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)

	// Start valid.
	must(t, os.WriteFile(path, []byte(`{"schema":1}`), 0o644))
	must(t, os.Chtimes(path, baseTime, baseTime))
	must(t, manifestUsable(root))

	// Valid -> invalid with a size change.
	must(t, os.WriteFile(path, []byte(`{"schema":`), 0o644))
	must(t, os.Chtimes(path, baseTime, baseTime))
	if err := manifestUsable(root); err == nil {
		t.Fatal("size change from valid to invalid must invalidate cache")
	}

	// Invalid -> valid with a size change.
	must(t, os.WriteFile(path, []byte(`{"schema":1}`), 0o644))
	must(t, os.Chtimes(path, baseTime, baseTime))
	must(t, manifestUsable(root))

	// Valid -> invalid with identical size (12 bytes) and updated mtime.
	t2 := baseTime.Add(time.Second)
	must(t, os.WriteFile(path, []byte(`{"schema":!]`), 0o644))
	must(t, os.Chtimes(path, t2, t2))
	if err := manifestUsable(root); err == nil {
		t.Fatal("mtime change from valid to invalid (same size) must invalidate cache")
	}

	// Invalid -> valid with identical size (12 bytes) and updated mtime.
	t3 := baseTime.Add(2 * time.Second)
	must(t, os.WriteFile(path, []byte(`{"schema":2}`), 0o644))
	must(t, os.Chtimes(path, t3, t3))
	must(t, manifestUsable(root))

	// Removal must return an error and evict the cached entry.
	must(t, os.Remove(path))
	if err := manifestUsable(root); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("removed manifest: got err=%v, want os.ErrNotExist", err)
	}

	// Recreating the file with the same size and mtime as before removal must be validated fresh.
	must(t, os.WriteFile(path, []byte(`{"schema":!]`), 0o644))
	must(t, os.Chtimes(path, t3, t3))
	if err := manifestUsable(root); err == nil {
		t.Fatal("recreated invalid manifest with prior mtime/size must not reuse evicted valid cache entry")
	}
}

func TestManifestUsableConcurrentAccess(t *testing.T) {
	root := t.TempDir()
	writeTestManifest(t, root)

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				if err := manifestUsable(root); err != nil {
					t.Errorf("concurrent manifestUsable error: %v", err)
					return
				}
			}
		}()
	}
	wg.Wait()
}
