package run

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

// TestStageMacosLiveFilesRoutesOnlyEligibleTargets pins the anchor: an eligible single-pack
// file lands at <pack>/current/<slot> with a .routes.json naming it, while a built tree and a
// destination shared by two packs stay out of the routes (they remain overlay copies).
func TestStageMacosLiveFilesRoutesOnlyEligibleTargets(t *testing.T) {
	src := t.TempDir()
	file := filepath.Join(src, "a.md")
	if err := os.WriteFile(file, []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "live-files")
	targets := []packFilesTarget{
		{Pack: "alpha", Src: file, Dest: ".config/alpha/a.md"},
		{Pack: "beta", Src: file, Dest: ".config/beta/tree", Tree: "t1"},
		{Pack: "gamma", Src: file, Dest: ".config/shared/x"},
		{Pack: "delta", Src: file, Dest: ".config/shared/x"},
	}
	routed, err := stageMacosLiveFiles(dir, targets, []*packload.Pack{})
	if err != nil {
		t.Fatal(err)
	}
	if !routed[".config/alpha/a.md"] || len(routed) != 1 {
		t.Fatalf("routed = %v, want only .config/alpha/a.md", routed)
	}
	slot := LiveFilesSlot(".config/alpha/a.md")
	if _, err := os.Stat(filepath.Join(dir, "alpha", "current", slot)); err != nil {
		t.Fatalf("routed copy missing: %v", err)
	}
	routes, err := ReadLiveFilesRoutes(dir)
	if err != nil {
		t.Fatalf("ReadLiveFilesRoutes: %v", err)
	}
	if len(routes.Routes) != 1 || routes.Routes[0].Dest != ".config/alpha/a.md" || routes.Routes[0].Pack != "alpha" {
		t.Fatalf("routes = %+v, want one alpha route", routes.Routes)
	}
}

// TestStageMacosLiveFilesDirPerms pins the anchor's directory: host-owned 0755 as created.
func TestStageMacosLiveFilesDirPerms(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "live-files")
	if _, err := stageMacosLiveFiles(dir, nil, nil); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o755 {
		t.Fatalf("mode = %o, want 0755", fi.Mode().Perm())
	}
	if _, err := os.Stat(filepath.Join(dir, LiveFilesRoutesFilename)); err != nil {
		t.Fatalf("no routes file written for an empty selection: %v", err)
	}
}
