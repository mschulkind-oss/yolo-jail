package prune

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/outfmt"
)

// The macos-user guest-pack-tree sweep is WIRED: the seam is called with --apply's value, its
// trees are in the report, the total and the JSON document, a declined sweep fails the command,
// and a machine with no packs directory prints nothing.
func TestGuestPackTreeSectionIsWired(t *testing.T) {
	o, _ := baseOpts(t)
	var asked []bool
	o.GuestPackTrees = func(apply bool) (EmbeddedReap, bool) {
		asked = append(asked, apply)
		return EmbeddedReap{
			Removed: []EmbeddedEntry{{Name: "/Users/Shared/yolo-staged/packs/yolo-a.1", Bytes: 4096}},
			Kept:    []EmbeddedEntry{{Name: "/Users/Shared/yolo-staged/packs/yolo-b.2", Why: "a running launch's"}},
			Bytes:   4096,
		}, true
	}
	var buf bytes.Buffer
	o.Out = &buf
	o.Apply = true
	if rc := Run(o); rc != 0 {
		t.Fatalf("rc=%d\n%s", rc, buf.String())
	}
	if len(asked) != 1 || !asked[0] {
		t.Errorf("the sweep was asked %v, want once with apply", asked)
	}
	for _, want := range []string{"macos-user guest pack trees", "removed: ", "yolo-a.1", "a running launch's"} {
		if !strings.Contains(buf.String(), want) {
			t.Errorf("the report does not say %q:\n%s", want, buf.String())
		}
	}

	buf.Reset()
	o.Apply = false
	o.Format = outfmt.JSON
	if rc := Run(o); rc != 0 {
		t.Fatalf("rc=%d", rc)
	}
	var rep Report
	if err := json.Unmarshal(buf.Bytes(), &rep); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, c := range rep.Categories {
		if c.Name == "macos_guest_pack_trees" {
			found = c.Count == 1 && c.Bytes == 4096
		}
	}
	if !found || rep.TotalBytes < 4096 {
		t.Errorf("the JSON report does not carry the sweep: %+v", rep)
	}

	o.Format = ""
	o.GuestPackTrees = func(bool) (EmbeddedReap, bool) {
		return EmbeddedReap{Declined: errors.New("no table").Error()}, true
	}
	buf.Reset()
	if rc := Run(o); rc != 1 {
		t.Errorf("a declined sweep returned %d, want 1", rc)
	}

	o.GuestPackTrees = func(bool) (EmbeddedReap, bool) { return EmbeddedReap{}, false }
	buf.Reset()
	if rc := Run(o); rc != 0 || strings.Contains(buf.String(), "guest pack trees") {
		t.Errorf("a machine with no packs directory printed the section (rc %d):\n%s", rc, buf.String())
	}
}

func TestGuestHomeOverlayAndCtxSectionsAreWired(t *testing.T) {
	o, _ := baseOpts(t)
	var overlayAsked, ctxAsked []bool
	o.GuestHomeOverlays = func(apply bool) (EmbeddedReap, bool) {
		overlayAsked = append(overlayAsked, apply)
		return EmbeddedReap{
			Removed: []EmbeddedEntry{{Name: "/Users/Shared/yolo-staged/home-overlay/yolo-dead", Bytes: 2048}},
			Kept:    []EmbeddedEntry{{Name: "/Users/Shared/yolo-staged/home-overlay/yolo-live", Why: "its workspace has a running session"}},
			Bytes:   2048,
		}, true
	}
	o.GuestCtxDirs = func(apply bool) (EmbeddedReap, bool) {
		ctxAsked = append(ctxAsked, apply)
		return EmbeddedReap{
			Removed: []EmbeddedEntry{{Name: "/Users/Shared/yolo-staged/ctx/yolo-dead", Bytes: 1024}},
			Kept:    []EmbeddedEntry{{Name: "/Users/Shared/yolo-staged/ctx/yolo-live", Why: "its workspace has a running session"}},
			Bytes:   1024,
		}, true
	}
	var buf bytes.Buffer
	o.Out = &buf
	o.Apply = true
	if rc := Run(o); rc != 0 {
		t.Fatalf("rc=%d\n%s", rc, buf.String())
	}
	if len(overlayAsked) != 1 || !overlayAsked[0] || len(ctxAsked) != 1 || !ctxAsked[0] {
		t.Errorf("sweeps asked overlay=%v ctx=%v, want once with apply=true", overlayAsked, ctxAsked)
	}
	for _, want := range []string{
		"macos-user staged home overlays", "yolo-dead", "its workspace has a running session",
		"macos-user staged ctx trees",
	} {
		if !strings.Contains(buf.String(), want) {
			t.Errorf("the report does not say %q:\n%s", want, buf.String())
		}
	}

	buf.Reset()
	o.Apply = false
	o.Format = outfmt.JSON
	if rc := Run(o); rc != 0 {
		t.Fatalf("rc=%d", rc)
	}
	var rep Report
	if err := json.Unmarshal(buf.Bytes(), &rep); err != nil {
		t.Fatal(err)
	}
	var gotOverlay, gotCtx bool
	for _, c := range rep.Categories {
		if c.Name == "macos_guest_home_overlays" {
			gotOverlay = c.Count == 1 && c.Bytes == 2048
		}
		if c.Name == "macos_guest_ctx_dirs" {
			gotCtx = c.Count == 1 && c.Bytes == 1024
		}
	}
	if !gotOverlay || !gotCtx || rep.TotalBytes < 3072 {
		t.Errorf("JSON report missing overlay/ctx categories: %+v", rep)
	}

	o.Format = ""
	o.GuestHomeOverlays = func(bool) (EmbeddedReap, bool) {
		return EmbeddedReap{Declined: "no session records"}, true
	}
	buf.Reset()
	if rc := Run(o); rc != 1 {
		t.Errorf("declined overlay sweep returned %d, want 1", rc)
	}

	o.GuestHomeOverlays = func(bool) (EmbeddedReap, bool) { return EmbeddedReap{}, false }
	o.GuestCtxDirs = func(bool) (EmbeddedReap, bool) {
		return EmbeddedReap{Declined: "no proc table"}, true
	}
	buf.Reset()
	if rc := Run(o); rc != 1 {
		t.Errorf("declined ctx sweep returned %d, want 1", rc)
	}

	o.GuestCtxDirs = func(bool) (EmbeddedReap, bool) { return EmbeddedReap{}, false }
	buf.Reset()
	if rc := Run(o); rc != 0 || strings.Contains(buf.String(), "staged home overlays") || strings.Contains(buf.String(), "staged ctx trees") {
		t.Errorf("absent dirs still printed sections (rc %d):\n%s", rc, buf.String())
	}
}
