package packoverlay

import (
	"reflect"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

// collisionOf returns the one collision Collect recorded, failing when there is not exactly one.
func collisionOf(t *testing.T, set *OverlaySet) (packs []string, keypaths []string) {
	t.Helper()
	if len(set.Collisions) != 1 {
		t.Fatalf("want one collision, got %+v (problems %v)", set.Collisions, set.Problems)
	}
	c := set.Collisions[0]
	if len(set.Problems) != 1 || set.Problems[0] != c.Reason {
		t.Fatalf("a collision must also be a Problem: problems=%v", set.Problems)
	}
	return c.Packs, c.Keypaths
}

// TestSameProfileCollisionIsRefusedNamingBothPacksAndTheKey pins the refusal's contents, and that
// the colliding overlays stay placed in today's order.
func TestSameProfileCollisionIsRefusedNamingBothPacksAndTheKey(t *testing.T) {
	set := Collect([]*packload.Pack{
		ownerPack("claude"),
		gatedOverlayPack("zai-a", "claude/settings", "zai", map[string]any{"shared": "a"}),
		gatedOverlayPack("zai-b", "claude/settings", "zai", map[string]any{"shared": "b"}),
	}, true, map[string][]string{"claude": {"zai"}})
	packs, keys := collisionOf(t, set)
	if !reflect.DeepEqual(packs, []string{"zai-a", "zai-b"}) || !reflect.DeepEqual(keys, []string{"shared"}) {
		t.Fatalf("collision packs=%v keys=%v", packs, keys)
	}
	reason := set.Problems[0]
	for _, want := range []string{"zai-a", "zai-b", "claude/settings", "shared", "yolo pack remove <name>"} {
		if !strings.Contains(reason, want) {
			t.Fatalf("reason %q must name %q", reason, want)
		}
	}
	if got := set.For("claude", "settings"); len(got) != 2 {
		t.Fatalf("colliding overlays stay placed, got %+v", got)
	}
}

func TestGatedVersusUngatedCollisionIsRefused(t *testing.T) {
	set := Collect([]*packload.Pack{
		ownerPack("claude"),
		overlayPack("plain", "claude/settings", map[string]any{"shared": "p"}),
		gatedOverlayPack("zai", "claude/settings", "zai", map[string]any{"shared": "z"}),
	}, true, map[string][]string{"claude": {"zai"}})
	if packs, _ := collisionOf(t, set); !reflect.DeepEqual(packs, []string{"plain", "zai"}) {
		t.Fatalf("packs = %v", packs)
	}
}

// TestInactiveProfileGateDoesNotCollide: a gated overlay whose profile is not active contributes
// nothing, so it cannot collide with the ungated one.
func TestInactiveProfileGateDoesNotCollide(t *testing.T) {
	set := Collect([]*packload.Pack{
		ownerPack("claude"),
		overlayPack("plain", "claude/settings", map[string]any{"shared": "p"}),
		gatedOverlayPack("zai", "claude/settings", "zai", map[string]any{"shared": "z"}),
	}, true, map[string][]string{"claude": {}})
	if len(set.Collisions) != 0 || len(set.Problems) != 0 {
		t.Fatalf("inactive gate must not collide: collisions=%+v problems=%v", set.Collisions, set.Problems)
	}
}

// TestDifferentProfilesAreNotACollision: AP-D20's primary-wins rule stands for two active profiles.
func TestDifferentProfilesAreNotACollision(t *testing.T) {
	set := Collect([]*packload.Pack{
		ownerPack("claude"),
		gatedOverlayPack("zai", "claude/settings", "zai", map[string]any{"shared": "z"}),
		gatedOverlayPack("openrouter", "claude/settings", "openrouter", map[string]any{"shared": "o"}),
	}, true, map[string][]string{"claude": {"zai", "openrouter"}})
	if len(set.Collisions) != 0 || len(set.Problems) != 0 {
		t.Fatalf("different profiles must not collide: %+v %v", set.Collisions, set.Problems)
	}
}

func TestLocalPackOverlayIsNeverRefused(t *testing.T) {
	set := Collect([]*packload.Pack{
		ownerPack("claude"),
		overlayPack("local", "claude/settings", map[string]any{"shared": "l"}),
		overlayPack("alpha", "claude/settings", map[string]any{"shared": "a"}),
	}, true, nil)
	if len(set.Collisions) != 0 || len(set.Problems) != 0 {
		t.Fatalf("the local pack's overlay must not collide: %+v %v", set.Collisions, set.Problems)
	}
}

// TestDisjointKeysKeepPackOrderWithoutProblems: the existing multi-pack fold for keys no two packs share.
func TestDisjointKeysKeepPackOrderWithoutProblems(t *testing.T) {
	set := Collect([]*packload.Pack{
		ownerPack("claude"),
		overlayPack("alpha", "claude/settings", map[string]any{"a": 1}),
		overlayPack("beta", "claude/settings", map[string]any{"b": 2}),
	}, true, nil)
	if len(set.Collisions) != 0 || len(set.Problems) != 0 {
		t.Fatalf("disjoint keys must compose cleanly: %+v %v", set.Collisions, set.Problems)
	}
	if got := set.Applied(); len(got) != 1 || !reflect.DeepEqual(got[0].Packs, []string{"alpha", "beta"}) {
		t.Fatalf("fold order = %+v", got)
	}
}

// TestHostOnlyCollisionFollowsTheNotch: a host_only overlay is withheld at a confined notch, so it
// collides only at the host.
func TestHostOnlyCollisionFollowsTheNotch(t *testing.T) {
	hostOnly := func() *packload.Pack {
		p := overlayPack("herdr", "claude/settings", map[string]any{"shared": "h"})
		p.Decl.Contributes[0].HostOnly = true
		return p
	}
	packs := func(autonomy bool) *OverlaySet {
		return Collect([]*packload.Pack{
			ownerPack("claude"), hostOnly(),
			overlayPack("plain", "claude/settings", map[string]any{"shared": "p"}),
		}, autonomy, nil)
	}
	if set := packs(false); len(set.Collisions) != 1 {
		t.Fatalf("host notch: host_only and ungated must collide, got %+v", set.Collisions)
	}
	if set := packs(true); len(set.Collisions) != 0 || len(set.Problems) != 0 {
		t.Fatalf("confined notch: host_only is withheld, so no collision: %+v %v", set.Collisions, set.Problems)
	}
}

// TestCollisionNamesEveryKeypathBetweenTheSamePair: several shared leaves from one pair make one
// collision listing each keypath.
func TestCollisionNamesEveryKeypathBetweenTheSamePair(t *testing.T) {
	set := Collect([]*packload.Pack{
		ownerPack("claude"),
		overlayPack("alpha", "claude/settings", map[string]any{"x": 1, "y": map[string]any{"z": 2}}),
		overlayPack("beta", "claude/settings", map[string]any{"x": 3, "y": map[string]any{"z": 4}}),
	}, true, nil)
	if _, keys := collisionOf(t, set); !reflect.DeepEqual(keys, []string{"x", "y.z"}) {
		t.Fatalf("keys = %v", keys)
	}
}
