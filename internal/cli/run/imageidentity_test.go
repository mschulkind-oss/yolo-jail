package run

import (
	"context"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
)

// TestStartupDAGImageLoadOptionsContext pins the image context's path: imageLoadOptions hands the
// launch's imageContext to the image load as its Context, so a context set on the launch ends the
// load's nix build.
func TestStartupDAGImageLoadOptionsContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	noEnv := func(string) string { return "" }
	noPath := func(string) bool { return false }
	o := &Options{Workspace: t.TempDir(), Getenv: noEnv, PathExists: noPath, imageContext: ctx}
	opts := o.imageLoadOptions(jsonx.NewOrderedMap(), "podman", "/repo", storePackagesPlan{})
	if opts.Context != ctx {
		t.Fatalf("imageLoadOptions Context = %v, want the launch's imageContext", opts.Context)
	}
}
