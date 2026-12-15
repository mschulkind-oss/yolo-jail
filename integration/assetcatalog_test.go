package integration

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/assetcatalog"
)

func TestAssetCatalogPublishPinRollbackAndReadOnlyMounts(t *testing.T) {
	requireJail(t)

	root := resolvedTempDir(t)
	storeDir := filepath.Join(root, "catalog-store")
	pinsDir := filepath.Join(root, "catalog-pins")

	// Stage synthetic v1 assets.
	srcV1 := filepath.Join(root, "src-v1")
	if err := os.MkdirAll(srcV1, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcV1, "asset.txt"), []byte("synthetic-v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	ws := writeProject(t, `{"network": {"mode": "bridge"}}`)

	// 1. Publish v1 via `yolo catalog publish`.
	pub1 := runYoloCLI(t, ws, "catalog", "publish", "synth-assets", "v1", "--from", srcV1, "--store", storeDir, "--json")
	if pub1.rc != 0 {
		t.Fatalf("publish v1 rc=%d\n%s", pub1.rc, pub1.combined())
	}
	var gen1 assetcatalog.Generation
	if err := json.Unmarshal([]byte(pub1.stdout), &gen1); err != nil {
		t.Fatalf("unmarshal publish v1: %v\n%s", err, pub1.stdout)
	}

	// 2. Pin foreground session to v1.
	pin1 := runYoloCLI(t, ws, "catalog", "pin", "synth-assets", "--session", "fg-accept-1", "--store", storeDir, "--pins-dir", pinsDir, "--json")
	if pin1.rc != 0 {
		t.Fatalf("pin fg-accept-1 rc=%d\n%s", pin1.rc, pin1.combined())
	}
	var fgDelivery assetcatalog.Delivery
	if err := json.Unmarshal([]byte(pin1.stdout), &fgDelivery); err != nil {
		t.Fatalf("unmarshal pin: %v\n%s", err, pin1.stdout)
	}
	if fgDelivery.GenerationID != "v1" || !fgDelivery.Pinned {
		t.Fatalf("unexpected fgDelivery: %+v", fgDelivery)
	}

	// 3. Publish immutable second generation v2.
	srcV2 := filepath.Join(root, "src-v2")
	if err := os.MkdirAll(srcV2, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcV2, "asset.txt"), []byte("synthetic-v2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	pub2 := runYoloCLI(t, ws, "catalog", "publish", "synth-assets", "v2", "--from", srcV2, "--store", storeDir, "--json")
	if pub2.rc != 0 {
		t.Fatalf("publish v2 rc=%d\n%s", pub2.rc, pub2.combined())
	}

	// 4. Foreground session pin stays on v1; fresh worker lookup resolves v2.
	pinAgain := runYoloCLI(t, ws, "catalog", "pin", "synth-assets", "--session", "fg-accept-1", "--store", storeDir, "--pins-dir", pinsDir, "--json")
	if pinAgain.rc != 0 {
		t.Fatalf("re-pin fg-accept-1 rc=%d\n%s", pinAgain.rc, pinAgain.combined())
	}
	var fgAfterV2 assetcatalog.Delivery
	if err := json.Unmarshal([]byte(pinAgain.stdout), &fgAfterV2); err != nil {
		t.Fatalf("unmarshal re-pin: %v\n%s", err, pinAgain.stdout)
	}
	if fgAfterV2.GenerationID != "v1" || fgAfterV2.HostDir != fgDelivery.HostDir {
		t.Fatalf("foreground pin drifted after v2 publish: got %+v, want %+v", fgAfterV2, fgDelivery)
	}

	store := assetcatalog.NewStore(storeDir)
	workerDelivery, err := assetcatalog.LookupWorker(store, "synth-assets", "/ctx/worker-catalog")
	if err != nil {
		t.Fatalf("LookupWorker: %v", err)
	}
	if workerDelivery.GenerationID != "v2" || workerDelivery.Pinned {
		t.Fatalf("unexpected workerDelivery: %+v", workerDelivery)
	}

	// 5. Deliver both immutable generation paths as read-only mounts into a real jail.
	packHome(t, `{"mounts": [
	  "`+fgAfterV2.HostDir+`:/ctx/fg-catalog",
	  "`+workerDelivery.HostDir+`:/ctx/worker-catalog"
	]}`)
	r := runYolo(t, ws, strings.Join([]string{
		`echo "FG=$(cat /ctx/fg-catalog/asset.txt)"`,
		`echo "WK=$(cat /ctx/worker-catalog/asset.txt)"`,
		`echo "FGRO-$(touch /ctx/fg-catalog/nope 2>/dev/null && echo WRITABLE || echo REFUSED)"`,
		`echo "WKRO-$(touch /ctx/worker-catalog/nope 2>/dev/null && echo WRITABLE || echo REFUSED)"`,
	}, "; "))
	if r.rc != 0 {
		t.Fatalf("runYolo rc=%d\nstdout:\n%s\nstderr:\n%s", r.rc, r.stdout, r.stderr)
	}
	out := r.combined()
	for _, want := range []string{"FG=synthetic-v1", "WK=synthetic-v2", "FGRO-REFUSED", "WKRO-REFUSED"} {
		if !strings.Contains(out, want) {
			t.Errorf("jail output missing %q:\n%s", want, out)
		}
	}

	// 6. Roll back current -> v1; v2 survives on disk and fresh worker lookup now sees v1.
	rb := runYoloCLI(t, ws, "catalog", "rollback", "synth-assets", "--store", storeDir, "--json")
	if rb.rc != 0 {
		t.Fatalf("rollback rc=%d\n%s", rb.rc, rb.combined())
	}
	var rolled assetcatalog.Generation
	if err := json.Unmarshal([]byte(rb.stdout), &rolled); err != nil {
		t.Fatalf("unmarshal rollback: %v\n%s", err, rb.stdout)
	}
	if rolled.ID != "v1" {
		t.Fatalf("rolled back to %q, want v1", rolled.ID)
	}
	if err := store.VerifyGeneration("synth-assets", "v2"); err != nil {
		t.Fatalf("v2 should survive rollback: %v", err)
	}
	workerAfterRollback, err := assetcatalog.LookupWorker(store, "synth-assets", "/ctx/worker-catalog")
	if err != nil {
		t.Fatalf("LookupWorker after rollback: %v", err)
	}
	if workerAfterRollback.GenerationID != "v1" {
		t.Fatalf("worker after rollback = %q, want v1", workerAfterRollback.GenerationID)
	}

	// 7. Unpin foreground session.
	unpin := runYoloCLI(t, ws, "catalog", "unpin", "--session", "fg-accept-1", "--pins-dir", pinsDir)
	if unpin.rc != 0 {
		t.Fatalf("unpin rc=%d\n%s", unpin.rc, unpin.combined())
	}
}
