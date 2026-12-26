package run

import (
	"os"
	"path/filepath"
	"testing"
)

// TestRoutedFileIsLinkedNotCopied pins the overlay: a routed files item becomes a symlink at its
// destination pointing into the anchor, the digest changes with the route, and an unrouted
// item keeps its copy path (no link).
func TestRoutedFileIsLinkedNotCopied(t *testing.T) {
	anchor := filepath.Join(t.TempDir(), "live-files", "alpha", "current", "slot")
	items := []overlayItem{
		{kind: "files", dest: ".config/alpha/a.md", pack: "alpha"},
		{kind: "files", dest: ".config/beta/b.md", pack: "beta"},
	}
	before, _, err := homeOverlayDigestWithItems(items)
	if err != nil {
		t.Fatal(err)
	}
	items = linkRoutedFiles(items, map[string]string{".config/alpha/a.md": anchor})
	if items[0].link != anchor || items[1].link != "" {
		t.Fatalf("links = %q, %q; want %q and empty", items[0].link, items[1].link, anchor)
	}
	after, _, err := homeOverlayDigestWithItems(items)
	if err != nil {
		t.Fatal(err)
	}
	if before == after {
		t.Fatal("digest did not change when a destination became a link")
	}

	overlay := t.TempDir()
	root, err := os.OpenRoot(overlay)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := root.MkdirAll(filepath.Dir(filepath.FromSlash(items[0].dest)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := root.Symlink(items[0].link, filepath.FromSlash(items[0].dest)); err != nil {
		t.Fatal(err)
	}
	got, err := os.Readlink(filepath.Join(overlay, filepath.FromSlash(items[0].dest)))
	if err != nil || got != anchor {
		t.Fatalf("overlay link = %q, %v; want %q", got, err, anchor)
	}
}

// TestBuilderLinksRoutedFileThroughLaunchPath drives the real builder with a live-files dir:
// the routed destination is a symlink into the anchor (not a copy), and the file's bytes are
// reachable through it.
func TestBuilderLinksRoutedFileThroughLaunchPath(t *testing.T) {
	src := t.TempDir()
	file := filepath.Join(src, "a.md")
	if err := os.WriteFile(file, []byte("routed"), 0o644); err != nil {
		t.Fatal(err)
	}
	staging := t.TempDir()
	anchor := filepath.Join(t.TempDir(), "live-files")
	files := []packFilesTarget{{Pack: "alpha", Src: file, Dest: ".config/alpha/a.md"}}
	routed, err := stageMacosLiveFiles(anchor, files, nil)
	if err != nil {
		t.Fatal(err)
	}
	links := routedAnchorPaths(anchor, files, routed)
	tree, _, err := buildMacosHomeOverlayRouted(staging, nil, nil, files, nil, nil, links, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if tree == "" {
		t.Fatal("no overlay built")
	}
	dst := filepath.Join(tree, ".config", "alpha", "a.md")
	fi, err := os.Lstat(dst)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("routed destination is a copy, want a symlink into the anchor")
	}
	got, err := os.Readlink(dst)
	if err != nil || got != filepath.Join(anchor, "alpha", "current", LiveFilesSlot(".config/alpha/a.md")) {
		t.Fatalf("link = %q, %v", got, err)
	}
	body, err := os.ReadFile(dst)
	if err != nil || string(body) != "routed" {
		t.Fatalf("read through link = %q, %v", body, err)
	}
}
