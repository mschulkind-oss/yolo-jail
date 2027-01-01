package run

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/image"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// A warm launch's image step takes the identity the launch has already evaluated (identityMemo) rather
// than asking nix again, and asks the runtime for the image once.
func TestAWarmLaunchEvaluatesAndInspectsItsImageOnce(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("YOLO_EXTRA_PACKAGES", "")
	if err := os.MkdirAll(paths.BuildDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	countingImageLoads(t, "") // an empty memo and a restored loader; the real loader runs below
	identity := "sha256:" + strings.Repeat("ab", 32)
	const storePath = "/nix/store/sealtest-image"
	if err := image.RecordStockStorePath(paths.BuildDir(), identity, storePath); err != nil {
		t.Fatal(err)
	}
	evals := 0
	prevEval := identityEval
	identityEval = func(context.Context, string) (string, bool) {
		evals++
		return identity, true
	}
	t.Cleanup(func() { identityEval = prevEval })
	inspects := 0
	imageAutoLoad = func(opts image.AutoLoadOptions) image.LoadResult {
		opts.Run = func(argv []string) (int, bool) {
			if len(argv) >= 3 && argv[1] == "image" && argv[2] == "inspect" {
				inspects++
			}
			return 0, true
		}
		opts.StorePathValid = func(string) bool { return true }
		opts.RegisterRoot = func(string) {}
		opts.BuildStorePath = func(string, []any, string) (string, []string) {
			t.Error("a warm launch built the image")
			return "", nil
		}
		return image.AutoLoadImage(opts)
	}

	present := true
	repo := t.TempDir()
	o := memoLaunch(t, &present, nil)
	o.imageIdentity = &identityMemo{}
	if id, ok := o.imageIdentity.eval(repo); !ok || id != identity { // the programs' step asks first
		t.Fatalf("the identity memo answered (%q, %v)", id, ok)
	}
	res := o.autoLoadImage(jsonx.NewOrderedMap(), "podman", repo, storePackagesPlan{})
	if !res.OK || res.StorePath != storePath {
		t.Fatalf("the warm image came back %+v, want the one built from %s", res, storePath)
	}
	if evals != 1 {
		t.Errorf("one launch evaluated the image identity %d times, want once", evals)
	}
	if inspects != 1 {
		t.Errorf("one warm launch inspected its image %d times, want once", inspects)
	}
}
