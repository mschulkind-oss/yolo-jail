package entrypoint

import (
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/render"
)

func TestReconcileRenderedSurfacesDetectsMissingFile(t *testing.T) {
	home := t.TempDir()
	e := &Env{Home: home, Workspace: t.TempDir()}
	claude := mustEmbeddedPack(t, "claude")

	// Before rendering, claude's declared surfaces are absent -> shortfalls reported.
	shortfalls := ReconcileRenderedSurfaces(e, []*packload.Pack{claude})
	if len(shortfalls) == 0 {
		t.Fatal("expected shortfalls when declared surfaces have not been rendered")
	}

	// After ConfigurePackSurfaces renders them, shortfalls drop to zero and no gen error is added.
	ConfigurePackSurfaces(e, []*packload.Pack{claude})
	if len(e.GenFailures()) != 0 {
		t.Fatalf("unexpected GenFailures after ConfigurePackSurfaces: %v", e.GenFailures())
	}
	if after := ReconcileRenderedSurfaces(e, []*packload.Pack{claude}); len(after) != 0 {
		t.Fatalf("expected 0 shortfalls after render, got: %v", after)
	}
}

func TestReconcileHostPackResultsDetectsUnaccountedSurface(t *testing.T) {
	home := t.TempDir()
	claude := mustEmbeddedPack(t, "claude")
	target := render.Host(home, nil, render.OwnershipOwn)

	// Passing empty results for a pack with declared surfaces triggers a shortfall.
	shortfalls := ReconcileHostPackResults(claude, target, nil)
	if len(shortfalls) == 0 {
		t.Fatal("expected shortfalls when host render results omit declared surfaces")
	}

	// Passing the real RenderHostPack results reconciles cleanly to 0 shortfalls.
	results, err := RenderHostPack(claude, home, render.OwnershipOwn, true, nil, nil)
	if err != nil {
		t.Fatalf("RenderHostPack: %v", err)
	}
	if after := ReconcileHostPackResults(claude, target, results); len(after) != 0 {
		t.Fatalf("expected 0 shortfalls for real RenderHostPack results, got: %v", after)
	}
}
