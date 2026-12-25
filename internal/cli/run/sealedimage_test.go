package run

// sealedimage_test.go pins roadmap #9: a sealed build jail asks for the PARENT launch's image
// packages (FP-D9), not the packages of its own scratch config, so the two launches build one image.

import (
	"reflect"
	"testing"
)

func TestSealedBuildAsksForTheParentsImagePackages(t *testing.T) {
	// The scratch config a build jail loads carries only the user's own `packages`.
	scratch := mapOf(t, `{"install": {"nix": ["fzf"]}}`)
	parent := []any{"fzf", "just"}

	noEnv := func(string) string { return "" }
	noPath := func(string) bool { return false }
	sealed := &Options{Workspace: t.TempDir(), Getenv: noEnv, PathExists: noPath, Sealed: true, SealedImagePackages: parent}
	if got := sealed.imageLoadOptions(scratch, "podman", "/repo", storePackagesPlan{}).ExtraPackages; !reflect.DeepEqual(got, parent) {
		t.Fatalf("sealed build image packages = %v, want the parent's %v", got, parent)
	}

	// A launch that carries no parent packages keeps its own config's: the seal is not widened.
	own := &Options{Workspace: t.TempDir(), Getenv: noEnv, PathExists: noPath}
	if got := own.imageLoadOptions(scratch, "podman", "/repo", storePackagesPlan{}).ExtraPackages; !reflect.DeepEqual(got, []any{"fzf"}) {
		t.Fatalf("ordinary launch image packages = %v, want its own [fzf]", got)
	}
}
