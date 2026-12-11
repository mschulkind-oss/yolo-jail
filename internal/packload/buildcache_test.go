package packload

import (
	"reflect"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
)

func TestBuildCachesProjectedOntoForksAndInstalls(t *testing.T) {
	caches := []packdecl.BuildCache{{
		Key:         `v1-node-{{ .Platform }}-{{ checksum "package-lock.json" }}`,
		RestoreKeys: []string{"v1-node-{{ .Platform }}-"},
		Paths:       []string{"node_modules"},
	}}

	base := claimPack(t, "pi", packdecl.Contribution{
		Kind:    packdecl.KindProgram,
		Bin:     "pi",
		Via:     "npm",
		Package: "@mariozechner/pi-coding-agent",
	})
	forkPack := claimPack(t, "pi-fork", packdecl.Contribution{
		Kind:        packdecl.KindProgram,
		Bin:         "pi",
		Via:         packdecl.ViaSource,
		ForkOf:      "pi",
		Source:      "git+https://github.com/example/pi-fork?ref=main",
		Build:       "npm ci && npm run build",
		Produces:    []string{".npm-global/bin/pi"},
		BuildCaches: caches,
	})
	extPack := claimPack(t, "ext", packdecl.Contribution{
		Kind:        packdecl.KindFiles,
		Into:        ".pi/extensions/ext",
		Source:      "git+https://github.com/example/ext?ref=main",
		Patches:     "patches",
		Build:       "npm ci",
		Produces:    []string{"dist/index.js"},
		BuildCaches: caches,
	})
	treePack := claimPack(t, "tree", packdecl.Contribution{
		Kind:        packdecl.KindProgram,
		Bin:         "tree-tool",
		Via:         packdecl.ViaPack,
		From:        "src",
		Run:         "bin/tree-tool",
		Build:       "make",
		BuildCaches: caches,
	})

	packs := []*Pack{base, forkPack, extPack, treePack}
	forks := Forks(packs)
	if len(forks) != 1 || !reflect.DeepEqual(forks[0].BuildCaches, caches) {
		t.Fatalf("Forks BuildCaches = %#v, want %#v", forks, caches)
	}
	trees := PatchedTrees(packs)
	if len(trees) != 1 || !reflect.DeepEqual(trees[0].BuildCaches, caches) {
		t.Fatalf("PatchedTrees BuildCaches = %#v, want %#v", trees, caches)
	}
	packTrees := PackTreePrograms(packs)
	if len(packTrees) != 1 || !reflect.DeepEqual(packTrees[0].BuildCaches, caches) {
		t.Fatalf("PackTreePrograms BuildCaches = %#v, want %#v", packTrees, caches)
	}

	rewritten, err := ApplyForks(packs)
	if err != nil {
		t.Fatalf("ApplyForks: %v", err)
	}
	var piInstall *packdecl.Install
	for _, p := range rewritten {
		for _, in := range p.Decl.InstallContributions() {
			if in.Bin == "pi" {
				c := in
				piInstall = &c
			}
		}
	}
	if piInstall == nil || !reflect.DeepEqual(piInstall.BuildCaches, caches) {
		t.Fatalf("rewritten Install BuildCaches = %#v, want %#v", piInstall, caches)
	}
}
