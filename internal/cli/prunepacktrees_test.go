package cli

import (
	"errors"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/macosuser"
)

// `yolo prune` reaps the guest pack trees macos-user launches had to keep: the front door wires
// the sweep, and hands its trees over intact. MUTATION: delete `opts.GuestPackTrees = …` in
// pruneOptions and this fails.
func TestPruneOptionsWireTheGuestPackTreeSweep(t *testing.T) {
	opts := pruneOptions([]string{"prune"})
	if opts.GuestPackTrees == nil {
		t.Fatal("pruneOptions wires no guest-pack-tree sweep; `yolo prune` would never reap a kept tree")
	}
	if opts.GuestHomeOverlays == nil {
		t.Fatal("pruneOptions wires no guest-home-overlay sweep; `yolo prune` would never reap staged home overlays")
	}
	if opts.GuestCtxDirs == nil {
		t.Fatal("pruneOptions wires no guest-ctx sweep; `yolo prune` would never reap staged ctx dirs")
	}
	if opts.Workspace == "" {
		t.Fatal("pruneOptions wires no Workspace; `yolo prune` would miss per-workspace seatbelt-self stores when no session is running")
	}
	got := guestPackTreeReap(macosuser.PackTreeReap{
		Applicable: true,
		Removed: []macosuser.PackTreeReapEntry{{Path: "/s/packs/a.1", Bytes: 10},
			{Path: "/s/packs/b.2", Bytes: 5, Err: errors.New("rm failed")}},
		Kept: []macosuser.PackTreeReapEntry{{Path: "/s/packs/c.3", Reason: "a running launch's"}},
	})
	if got.Bytes != 10 || got.RemovedCount() != 1 || len(got.Removed) != 2 || got.Removed[1].Err == nil {
		t.Errorf("removed trees did not carry over: %+v", got)
	}
	if len(got.Kept) != 1 || got.Kept[0].Why != "a running launch's" || got.Kept[0].Path != "/s/packs/c.3" {
		t.Errorf("kept trees did not carry over: %+v", got.Kept)
	}
}

func TestGuestHomeOverlayAndCtxSweepsCallMacosUserPruners(t *testing.T) {
	origOverlay, origCtx := pruneStagedHomeOverlays, pruneStagedCtx
	t.Cleanup(func() {
		pruneStagedHomeOverlays = origOverlay
		pruneStagedCtx = origCtx
	})
	var overlayApply, ctxApply []bool
	pruneStagedHomeOverlays = func(_ macosuser.Mode, apply bool) macosuser.PackTreeReap {
		overlayApply = append(overlayApply, apply)
		return macosuser.PackTreeReap{
			Applicable: true,
			Removed:    []macosuser.PackTreeReapEntry{{Path: "/s/home-overlay/a", Bytes: 42}},
		}
	}
	pruneStagedCtx = func(_ macosuser.Mode, apply bool) macosuser.PackTreeReap {
		ctxApply = append(ctxApply, apply)
		return macosuser.PackTreeReap{
			Applicable: true,
			Removed:    []macosuser.PackTreeReapEntry{{Path: "/s/ctx/b", Bytes: 24}},
		}
	}
	opts := pruneOptions([]string{"prune"})
	r1, ok1 := opts.GuestHomeOverlays(true)
	if !ok1 || r1.Bytes != 42 || len(overlayApply) != 1 || !overlayApply[0] {
		t.Errorf("GuestHomeOverlays(true) = (%+v, %v), calls=%v", r1, ok1, overlayApply)
	}
	r2, ok2 := opts.GuestCtxDirs(false)
	if !ok2 || r2.Bytes != 24 || len(ctxApply) != 1 || ctxApply[0] {
		t.Errorf("GuestCtxDirs(false) = (%+v, %v), calls=%v", r2, ok2, ctxApply)
	}
}
