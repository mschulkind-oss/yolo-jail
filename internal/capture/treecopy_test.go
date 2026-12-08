package capture

// treecopy_test.go pins CopyTree (docs/reference/pi-extensions.md §8.1, PPX-D7): one subtree of an
// admitted entry copied into a directory of its own, with the prefix cut and the manifest's modes,
// by reflink or copy and NEVER by hardlink — the arm Materialize tries second, and the one that
// would hand a jail that can write its mount the store's own inode.

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestCopyTreeCopiesOneSubtreeAndNeverHardlinks(t *testing.T) {
	home := t.TempDir()
	_, entry := entryFixture(t, home, Platform(), nil)
	links := 0
	restore := forceChain(t,
		func(src, dst string, perm fs.FileMode) error { return errCloneUnsupported },
		func(src, dst string) error { links++; return os.Link(src, dst) })
	defer restore()

	dest := filepath.Join(t.TempDir(), "copies", "vendor")
	var errw bytes.Buffer
	res, err := CopyTree(CopyTreeOptions{Entry: entry, Prefix: ".local/share/vendor", Dest: dest, Stderr: &errw})
	if err != nil {
		t.Fatalf("CopyTree: %v", err)
	}
	if links != 0 || res.Linked != 0 {
		t.Fatalf("CopyTree hardlinked %d files — a tree is never hardlinked out of the store", links)
	}
	if res.Copied != 2 {
		t.Errorf("copied %d files, want the subtree's 2", res.Copied)
	}
	src := statT(t, filepath.Join(entry.Tree, ".local", "share", "vendor", "1.0", "vendor"))
	dst := statT(t, filepath.Join(dest, "1.0", "vendor"))
	if src.Ino == dst.Ino {
		t.Error("the copy shares the store's inode")
	}
	fi, err := os.Stat(filepath.Join(dest, "1.0", "vendor"))
	if err != nil || fi.Mode().Perm() != 0o755 {
		t.Errorf("the copied program's mode is %v (%v), want the manifest's 0755, not the store's frozen one", fi.Mode(), err)
	}
	if _, err := os.Lstat(filepath.Join(dest, "bin")); err == nil {
		t.Error("CopyTree placed an entry from outside its prefix")
	}
	if _, err := os.Lstat(filepath.Join(dest, ".local")); err == nil {
		t.Error("CopyTree kept the prefix instead of cutting it")
	}
	// A copy is made whole into a directory of its own, never over another.
	if _, err := CopyTree(CopyTreeOptions{Entry: entry, Prefix: ".local/share/vendor", Dest: dest}); err == nil {
		t.Error("CopyTree copied over an existing directory")
	}
	// A prefix the entry does not hold is an error, not an empty copy.
	if _, err := CopyTree(CopyTreeOptions{Entry: entry, Prefix: ".local/share/other",
		Dest: filepath.Join(t.TempDir(), "x")}); err == nil {
		t.Error("CopyTree of a prefix the entry lacks succeeded")
	}
}

// With reflink available CopyTree uses it, and the copy is still its own inode.
func TestCopyTreeReflinksWhenItCan(t *testing.T) {
	home := t.TempDir()
	_, entry := entryFixture(t, home, Platform(), nil)
	dest := filepath.Join(t.TempDir(), "vendor")
	res, err := CopyTree(CopyTreeOptions{Entry: entry, Prefix: ".local/share/vendor", Dest: dest})
	if err != nil {
		t.Fatalf("CopyTree: %v", err)
	}
	if res.Reflinked+res.Copied != 2 || res.Linked != 0 {
		t.Errorf("counters %+v", res)
	}
	var st syscall.Stat_t
	if err := syscall.Stat(filepath.Join(dest, "1.0", "data.txt"), &st); err != nil {
		t.Fatal(err)
	}
	if src := statT(t, filepath.Join(entry.Tree, ".local", "share", "vendor", "1.0", "data.txt")); src.Ino == st.Ino {
		t.Error("the copy shares the store's inode")
	}
}

func largeTreeEntry(tb testing.TB, fileCount int) *Entry {
	tb.Helper()
	const prefix = ".pi/agent/extensions/large"
	store := &Store{Dir: tb.TempDir()}
	staged, err := store.Stage("large")
	if err != nil {
		tb.Fatal(err)
	}
	tree := TreeDir(staged)
	entries := []ManifestEntry{
		dirEntry(".pi"),
		dirEntry(".pi/agent"),
		dirEntry(".pi/agent/extensions"),
		dirEntry(prefix),
	}
	const dirs = 20
	for d := range dirs {
		rel := fmt.Sprintf("%s/d%02d", prefix, d)
		if err := os.MkdirAll(filepath.Join(tree, filepath.FromSlash(rel)), 0o755); err != nil {
			tb.Fatal(err)
		}
		entries = append(entries, dirEntry(rel))
	}
	body := []byte("package content for large tree copy test\n")
	for i := range fileCount {
		rel := fmt.Sprintf("%s/d%02d/f%04d.js", prefix, i%dirs, i)
		if err := os.WriteFile(filepath.Join(tree, filepath.FromSlash(rel)), body, 0o644); err != nil {
			tb.Fatal(err)
		}
		mode := "0644"
		if i%10 == 0 {
			mode = "0755"
		}
		entries = append(entries, ManifestEntry{
			Path: rel,
			Kind: KindFile,
			Mode: mode,
			Size: int64(len(body)),
		})
	}
	if err := WriteManifest(staged, &Manifest{
		Schema: ManifestSchema, Home: "/home/agent", Platform: Platform(),
		Surfaces: []string{".pi"}, Excluded: []string{}, Entries: entries,
		AbsoluteRefs: []AbsoluteRef{}, RefScan: RefScanFull, Relocatable: true,
	}); err != nil {
		tb.Fatal(err)
	}
	entry, err := store.AdmitEntry(staged)
	if err != nil {
		tb.Fatal(err)
	}
	return entry
}

func TestCopyTreeParallelLargeTreePreservesIsolationAndModes(t *testing.T) {
	const fileCount = 200
	entry := largeTreeEntry(t, fileCount)
	for _, forceCopy := range []bool{false, true} {
		name := "reflink_or_copy"
		if forceCopy {
			name = "forced_copy"
		}
		t.Run(name, func(t *testing.T) {
			links := 0
			if forceCopy {
				restore := forceChain(t,
					func(src, dst string, perm fs.FileMode) error { return errCloneUnsupported },
					func(src, dst string) error { links++; return os.Link(src, dst) })
				defer restore()
			}
			dest := filepath.Join(t.TempDir(), "out")
			res, err := CopyTree(CopyTreeOptions{
				Entry:  entry,
				Prefix: ".pi/agent/extensions/large",
				Dest:   dest,
			})
			if err != nil {
				t.Fatalf("CopyTree: %v", err)
			}
			if links != 0 || res.Linked != 0 {
				t.Fatalf("hardlinked %d files (%+v), want 0", links, res)
			}
			if res.Files != fileCount {
				t.Fatalf("files = %d, want %d", res.Files, fileCount)
			}
			if res.Reflinked+res.Copied != fileCount {
				t.Fatalf("reflinked+copied = %d, want %d (%+v)", res.Reflinked+res.Copied, fileCount, res)
			}
			for _, idx := range []int{0, 1, 10, fileCount - 1} {
				rel := fmt.Sprintf("d%02d/f%04d.js", idx%20, idx)
				srcIno := statT(t, filepath.Join(entry.Tree, ".pi/agent/extensions/large", rel)).Ino
				dstPath := filepath.Join(dest, rel)
				dstIno := statT(t, dstPath).Ino
				if srcIno == dstIno {
					t.Fatalf("%s shares store inode %d", rel, srcIno)
				}
				fi, err := os.Stat(dstPath)
				if err != nil {
					t.Fatal(err)
				}
				wantPerm := fs.FileMode(0o644)
				if idx%10 == 0 {
					wantPerm = 0o755
				}
				if fi.Mode().Perm() != wantPerm {
					t.Fatalf("%s perm = %v, want %v", rel, fi.Mode().Perm(), wantPerm)
				}
			}
		})
	}
}

func BenchmarkCopyTreeLargeTree(b *testing.B) {
	const fileCount = 4471
	entry := largeTreeEntry(b, fileCount)
	base := b.TempDir()
	b.ResetTimer()
	for i := range b.N {
		dest := filepath.Join(base, fmt.Sprintf("run-%d", i))
		res, err := CopyTree(CopyTreeOptions{
			Entry:  entry,
			Prefix: ".pi/agent/extensions/large",
			Dest:   dest,
		})
		if err != nil {
			b.Fatalf("CopyTree: %v", err)
		}
		if res.Files != fileCount {
			b.Fatalf("files = %d, want %d", res.Files, fileCount)
		}
	}
}
