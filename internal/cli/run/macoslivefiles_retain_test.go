package run

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

// TestBuiltTreeAndSharedDestStayOverlayCopies pins overlay retention: a built tree (Tree set) and
// a destination two packs share are never routed, so the launch's overlay keeps a real copy and
// the anchor holds no route for them.
func TestBuiltTreeAndSharedDestStayOverlayCopies(t *testing.T) {
	src := t.TempDir()
	file := filepath.Join(src, "f.txt")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	anchor := filepath.Join(t.TempDir(), "live-files")
	targets := []packFilesTarget{
		{Pack: "built", Src: file, Dest: ".config/built/f", Tree: "t1"},
		{Pack: "one", Src: file, Dest: ".config/shared/f"},
		{Pack: "two", Src: file, Dest: ".config/shared/f"},
		{Pack: "excluded", Src: file, Dest: ".cache/tool"},
	}
	routed, err := stageMacosLiveFiles(anchor, targets, []*packload.Pack{})
	if err != nil {
		t.Fatal(err)
	}
	if len(routed) != 0 {
		t.Fatalf("routed = %v, want no routes for a built tree or a shared dest", routed)
	}
	links := routedAnchorPaths(anchor, targets, routed)
	staging := t.TempDir()
	tree, _, err := buildMacosHomeOverlayRouted(staging, nil, nil, targets, nil, nil, links, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if tree == "" {
		t.Fatal("no overlay built")
	}
	for _, dest := range []string{".config/built/f", ".config/shared/f", ".cache/tool"} {
		fi, err := os.Lstat(filepath.Join(tree, filepath.FromSlash(dest)))
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			t.Fatalf("%s was linked, want a copy", dest)
		}
	}
	routes, err := ReadLiveFilesRoutes(anchor)
	if err != nil || len(routes.Routes) != 0 {
		t.Fatalf("routes: %+v, %v", routes, err)
	}
}
