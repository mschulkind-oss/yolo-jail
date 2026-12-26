package run

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

func TestBuildMacosHomeOverlayDeliveringStagesLiveFiles(t *testing.T) {
	root := t.TempDir()
	write := func(p, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
	}
	manifest := `name = "alpha"
[[files]]
from = "support"
into = ".local/share/alpha"
[[files]]
from = "shared"
into = ".cache/alpha"
[[files]]
from = "merge"
into = ".config/merged"
[[files]]
source = "npm:example@1.0.0"
into = ".config/built"
`
	write(filepath.Join(root, "pack.toml"), manifest)
	write(filepath.Join(root, "support/revision"), "initial")
	write(filepath.Join(root, "shared/cache"), "cached")
	write(filepath.Join(root, "merge/alpha"), "alpha")
	betaRoot := t.TempDir()
	write(filepath.Join(betaRoot, "pack.toml"), `name = "beta"
[[files]]
from = "merge"
into = ".config/merged"
`)
	write(filepath.Join(betaRoot, "merge/beta"), "beta")
	beta, problems := packload.LoadDir(betaRoot, "beta")
	if len(problems) != 0 {
		t.Fatal(problems)
	}
	built := t.TempDir()
	write(filepath.Join(built, "extension"), "built")
	p, problems := packload.LoadDir(root, "alpha")
	if len(problems) != 0 {
		t.Fatal(problems)
	}
	// Use the declaration's extension key, as Options.patchedTreeDirs does.
	trees := map[string]string{}
	for _, c := range p.Decl.Contributions() {
		if c.IsBuiltTree() {
			trees[p.Name+"/"+c.ExtensionName()] = built
		}
	}
	staging, anchor := t.TempDir(), t.TempDir()
	overlay, err := buildMacosHomeOverlayDelivering(staging, []*packload.Pack{p, beta}, trees, nil, nil, anchor, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	routes, err := ReadLiveFilesRoutes(anchor)
	if err != nil {
		t.Fatal(err)
	}
	if len(routes.Routes) != 1 || routes.Routes[0].Dest != ".local/share/alpha" {
		t.Fatalf("routes: %+v", routes)
	}
	slot := LiveFilesSlot(".local/share/alpha")
	if body, err := os.ReadFile(filepath.Join(anchor, "alpha/gen-0", slot, "revision")); err != nil || string(body) != "initial" {
		t.Fatalf("%q %v", body, err)
	}
	if link, err := os.Readlink(filepath.Join(anchor, "alpha/current")); err != nil || link != "gen-0" {
		t.Fatalf("%s %v", link, err)
	}
	if link, err := os.Readlink(filepath.Join(overlay.Tree, ".local/share/alpha")); err != nil || link != filepath.Join(anchor, "alpha/current", slot) {
		t.Fatalf("%s %v", link, err)
	}
	for _, dest := range []string{".cache/alpha", ".config/built", ".config/merged"} {
		if fi, err := os.Lstat(filepath.Join(overlay.Tree, dest)); err != nil || !fi.IsDir() {
			t.Fatalf("copy %s: %v %v", dest, fi, err)
		}
	}
	// Joining a keeper after a live upgrade must not rewrite gen-0 or flip current back.
	write(filepath.Join(root, "support/revision"), "changed-after-boot")
	if err := os.MkdirAll(filepath.Join(anchor, "alpha/gen-1"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(anchor, "alpha/current")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("gen-1", filepath.Join(anchor, "alpha/current")); err != nil {
		t.Fatal(err)
	}
	if _, err := buildMacosHomeOverlayDelivering(staging, []*packload.Pack{p, beta}, trees, nil, nil, anchor, nil, nil); err != nil {
		t.Fatal(err)
	}
	if link, _ := os.Readlink(filepath.Join(anchor, "alpha/current")); link != "gen-1" {
		t.Fatal(link)
	}
	if body, _ := os.ReadFile(filepath.Join(anchor, "alpha/gen-0", slot, "revision")); string(body) != "initial" {
		t.Fatalf("restaged: %q", body)
	}
}
