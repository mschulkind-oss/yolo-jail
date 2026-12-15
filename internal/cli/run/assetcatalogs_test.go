package run

import (
	"bytes"
	"path/filepath"
	"slices"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/assetcatalog"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

func TestAssembleRunCmdDeliversReadOnlyAssetCatalogMountsAndPins(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("eval temp dir: %v", err)
	}
	store := assetcatalog.NewStore(filepath.Join(dir, "catalogs"))
	pins := assetcatalog.NewSessionPins(filepath.Join(dir, "pins"))

	if _, err := store.Publish("models", "gen-1", map[string][]byte{"weights.bin": []byte("v1")}); err != nil {
		t.Fatalf("publish gen-1: %v", err)
	}
	fgDelivery, err := pins.PinForeground(store, "models", "fg-1", filepath.Join(paths.AssetCatalogsContainerDir, "models"))
	if err != nil {
		t.Fatalf("pin foreground: %v", err)
	}
	if _, err := store.Publish("models", "gen-2", map[string][]byte{"weights.bin": []byte("v2")}); err != nil {
		t.Fatalf("publish gen-2: %v", err)
	}
	workerDelivery, err := assetcatalog.LookupWorker(store, "models", filepath.Join(paths.AssetCatalogsContainerDir, "models-worker"))
	if err != nil {
		t.Fatalf("lookup worker: %v", err)
	}

	home := filepath.Join(dir, "home")
	t.Setenv("HOME", home)
	emptyLoopholeDirs(t)
	ws := filepath.Join(dir, "ws")
	for _, rt := range []string{"podman", "container"} {
		t.Run(rt, func(t *testing.T) {
			var stderr bytes.Buffer
			o := goldenOptions(ws, home)
			o.Stderr = &stderr
			in := &assembleInput{
				cfg:           jsonx.NewOrderedMap(),
				rt:            rt,
				cname:         "yolo-test-catalog",
				wsState:       filepath.Join(dir, "ws-state"),
				homeSkeleton:  filepath.Join(dir, "home-skel"),
				imageRef:      goldenImageRef,
				assetCatalogs: []assetcatalog.Delivery{fgDelivery, workerDelivery},
			}
			argv := o.assembleRunCmd(in)
			if in.assemblyErr != nil {
				t.Fatalf("assembleRunCmd failed: %v", in.assemblyErr)
			}

			wantFG := fgDelivery.HostDir + ":" + paths.AssetCatalogsContainerDir + "/models:ro"
			wantWorker := workerDelivery.HostDir + ":" + paths.AssetCatalogsContainerDir + "/models-worker:ro"
			if !slices.Contains(argv, wantFG) {
				t.Errorf("argv missing foreground :ro mount %q: %v", wantFG, argv)
			}
			if !slices.Contains(argv, wantWorker) {
				t.Errorf("argv missing worker :ro mount %q: %v", wantWorker, argv)
			}

			wantEnv := paths.AssetCatalogPinsEnv + "=models=gen-1@" + paths.AssetCatalogsContainerDir + "/models"
			foundEnv := false
			for _, a := range argv {
				if a == wantEnv || (len(a) > len(wantEnv) && a[:len(wantEnv)] == wantEnv) {
					foundEnv = true
					break
				}
			}
			if !foundEnv {
				t.Errorf("argv missing %q: %v", wantEnv, argv)
			}
		})
	}

	// Passing a mutable symlink (`current`) must fail closed during assembly.
	bad := fgDelivery
	bad.HostDir = filepath.Join(store.Root, "models", "current")
	o := goldenOptions(ws, home)
	o.Stderr = &bytes.Buffer{}
	in := &assembleInput{
		cfg:           jsonx.NewOrderedMap(),
		rt:            "podman",
		cname:         "yolo-test-catalog-bad",
		wsState:       filepath.Join(dir, "ws-state"),
		homeSkeleton:  filepath.Join(dir, "home-skel"),
		imageRef:      goldenImageRef,
		assetCatalogs: []assetcatalog.Delivery{bad},
	}
	_ = o.assembleRunCmd(in)
	if in.assemblyErr == nil {
		t.Fatal("expected assemblyErr when HostDir is a mutable symlink")
	}
}
