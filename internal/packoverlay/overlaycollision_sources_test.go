package packoverlay

// overlaycollision_sources_test.go pins the two overlay sources the other overlay tests do not
// reach: a conventional overlays/ file and a posture overlay (an autonomy posture's config patch on
// a surface another pack declares). Each is a claim Collect must record, so each one's removal from
// Collect is a failure here (OQ-CO).

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

// conventionalPack is a contributor whose overlays/claude-settings.jsonc holds body.
func conventionalPack(t *testing.T, name, body string) *packload.Pack {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "overlays"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "overlays", "claude-settings.jsonc"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	contributor, problems := packload.LoadDir(root, name)
	if len(problems) != 0 {
		t.Fatalf("LoadDir(%s): %v", name, problems)
	}
	return contributor
}

// TestConventionalOverlayFilesCollideAcrossPacks: two packs' overlays/ files writing one leaf are
// refused like two manifest overlays; disjoint leaves compose cleanly.
func TestConventionalOverlayFilesCollideAcrossPacks(t *testing.T) {
	owner := ownerPack("claude")
	set := Collect([]*packload.Pack{
		owner,
		conventionalPack(t, "alpha", `{"shared":"a"}`),
		conventionalPack(t, "beta", `{"shared":"b"}`),
	}, true, nil)
	packs, keys := collisionOf(t, set)
	if !reflect.DeepEqual(packs, []string{"alpha", "beta"}) || !reflect.DeepEqual(keys, []string{"shared"}) {
		t.Fatalf("conventional collision packs=%v keys=%v", packs, keys)
	}
	if got := set.For("claude", "settings"); len(got) != 2 {
		t.Fatalf("colliding conventional overlays stay placed, got %+v", got)
	}

	disjoint := Collect([]*packload.Pack{
		owner,
		conventionalPack(t, "alpha", `{"a":1}`),
		conventionalPack(t, "beta", `{"b":2}`),
	}, true, nil)
	if len(disjoint.Collisions) != 0 || len(disjoint.Problems) != 0 {
		t.Fatalf("disjoint conventional keys must compose: %+v %v", disjoint.Collisions, disjoint.Problems)
	}
}

// posturePack is a contributor with one autonomy posture whose config patches pi/settings, a
// surface it does not declare, so the patch is a posture overlay.
func posturePack(name string, guarded bool, managed map[string]any) *packload.Pack {
	if guarded {
		return postureConfigPack(name, nil, posturePatch(managed, nil))
	}
	return postureConfigPack(name, posturePatch(managed, nil), nil)
}

// TestPostureOverlaysOnOneSurfaceCollideWhenActive: two packs' posture overlays on one leaf, both
// for the selected posture, are refused; with the posture unselected, neither is placed and nothing
// collides.
func TestPostureOverlaysOnOneSurfaceCollideWhenActive(t *testing.T) {
	owner := piOwnerPack()
	active := Collect([]*packload.Pack{
		owner,
		posturePack("alpha", true, map[string]any{"shared": "a"}),
		posturePack("beta", true, map[string]any{"shared": "b"}),
	}, false, nil) // autonomy false selects the guarded posture
	packs, keys := collisionOf(t, active)
	if !reflect.DeepEqual(packs, []string{"alpha", "beta"}) || !reflect.DeepEqual(keys, []string{"shared"}) {
		t.Fatalf("posture collision packs=%v keys=%v", packs, keys)
	}

	// The autonomous posture is not selected at the host, so its patch is never placed.
	inactive := Collect([]*packload.Pack{
		owner,
		posturePack("alpha", false, map[string]any{"shared": "a"}),
		posturePack("beta", false, map[string]any{"shared": "b"}),
	}, false, nil)
	if len(inactive.Collisions) != 0 || len(inactive.Problems) != 0 {
		t.Fatalf("unselected postures must not collide: %+v %v", inactive.Collisions, inactive.Problems)
	}
}

// TestOppositePosturesNeverCollideWhenActive: at one notch only one posture is selected, so an
// autonomous patch and a guarded patch on one leaf are never both placed.
func TestOppositePosturesNeverCollideWhenActive(t *testing.T) {
	set := Collect([]*packload.Pack{
		piOwnerPack(),
		posturePack("alpha", false, map[string]any{"shared": "a"}),
		posturePack("beta", true, map[string]any{"shared": "b"}),
	}, true, nil)
	if len(set.Collisions) != 0 || len(set.Problems) != 0 {
		t.Fatalf("opposite postures at one notch must not collide: %+v %v", set.Collisions, set.Problems)
	}
}
