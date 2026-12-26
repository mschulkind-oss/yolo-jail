package packload

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
)

// claim builds one overlay claim from a decoded body, the way Collect and FootprintOf do.
func claim(pack, surface string, body map[string]any) OverlayClaim {
	return OverlayClaim{Pack: pack, Surface: surface, Leaves: FlattenOverlayLeaves(body)}
}

func leafPaths(leaves []OverlayLeaf) []string {
	out := make([]string, 0, len(leaves))
	for _, l := range leaves {
		out = append(out, keypathString(l.Segments))
	}
	return out
}

func TestFlattenOverlayLeavesTreatsScalarsArraysTombstonesAndEmptyObjectsAsLeaves(t *testing.T) {
	body := map[string]any{
		"s":     "x",
		"arr":   []any{1, 2},
		"gone":  nil,
		"empty": map[string]any{},
		"nest":  map[string]any{"a": map[string]any{"b": true}, "c": false},
	}
	got := FlattenOverlayLeaves(body)
	want := []string{"arr", "empty", "gone", "nest.a.b", "nest.c", "s"}
	if !reflect.DeepEqual(leafPaths(got), want) {
		t.Fatalf("leaves = %v, want %v", leafPaths(got), want)
	}
	if !got[0].Array || got[1].Array {
		t.Fatalf("only the array leaf is an array: %+v", got)
	}
}

func TestFlattenOverlayLeavesTopLevelEmptyObjectContributesNothing(t *testing.T) {
	if got := FlattenOverlayLeaves(map[string]any{}); len(got) != 0 {
		t.Fatalf("top-level {} must contribute no leaves, got %v", leafPaths(got))
	}
	if got := FlattenOverlayLeaves(nil); len(got) != 0 {
		t.Fatalf("nil body must contribute no leaves, got %v", leafPaths(got))
	}
}

func TestOverlayCollisionsRefusesExactLeafClashNamingBothPacks(t *testing.T) {
	claims := []OverlayClaim{
		claim("alpha", "claude/settings", map[string]any{"k": "1"}),
		claim("beta", "claude/settings", map[string]any{"k": "2"}),
	}
	got := OverlayCollisions(claims, nil)
	if len(got) != 1 {
		t.Fatalf("want one collision, got %+v", got)
	}
	c := got[0]
	if c.Surface != "claude/settings" || !reflect.DeepEqual(c.Packs, []string{"alpha", "beta"}) ||
		!reflect.DeepEqual(c.Keypaths, []string{"k"}) {
		t.Fatalf("collision = %+v", c)
	}
	for _, want := range []string{"alpha", "beta", "claude/settings", "k", "yolo pack remove <name>"} {
		if !strings.Contains(c.Reason, want) {
			t.Fatalf("reason %q must name %q", c.Reason, want)
		}
	}
}

func TestOverlayCollisionsRefusesAncestorAndDescendantClashes(t *testing.T) {
	cases := map[string][2]map[string]any{
		"prefix vs descendant":  {{"a": map[string]any{"b": 1}}, {"a": map[string]any{"b": map[string]any{"c": 2}}}},
		"empty object vs child": {{"a": map[string]any{}}, {"a": map[string]any{"b": 1}}},
		"array vs child":        {{"a": []any{1}}, {"a": map[string]any{"b": 1}}},
		"null tombstone clash":  {{"a": nil}, {"a": nil}},
		"tombstone vs nested":   {{"a": nil}, {"a": map[string]any{"b": 1}}},
		"scalar vs array":       {{"k": "s"}, {"k": []any{1}}},
	}
	for name, bodies := range cases {
		t.Run(name, func(t *testing.T) {
			got := OverlayCollisions([]OverlayClaim{
				claim("alpha", "claude/settings", bodies[0]),
				claim("beta", "claude/settings", bodies[1]),
			}, nil)
			if len(got) != 1 {
				t.Fatalf("want one collision, got %+v", got)
			}
		})
	}
}

func TestOverlayCollisionsAllowsDisjointSiblingsAndSamePackAndEmptyTopLevel(t *testing.T) {
	cases := map[string][]OverlayClaim{
		"disjoint siblings under one parent": {
			claim("alpha", "claude/settings", map[string]any{"env": map[string]any{"A": 1}}),
			claim("beta", "claude/settings", map[string]any{"env": map[string]any{"B": 2}}),
		},
		"same pack twice": {
			claim("alpha", "claude/settings", map[string]any{"k": 1}),
			claim("alpha", "claude/settings", map[string]any{"k": 2}),
		},
		"top-level empty object": {
			claim("alpha", "claude/settings", map[string]any{}),
			claim("beta", "claude/settings", map[string]any{"k": 2}),
		},
		"different surfaces": {
			claim("alpha", "claude/settings", map[string]any{"k": 1}),
			claim("beta", "codex/config", map[string]any{"k": 2}),
		},
	}
	for name, claims := range cases {
		t.Run(name, func(t *testing.T) {
			if got := OverlayCollisions(claims, nil); len(got) != 0 {
				t.Fatalf("want no collision, got %+v", got)
			}
		})
	}
}

func TestOverlayCollisionsExemptsDifferentProfilesLocalPackAndAppendedArrays(t *testing.T) {
	withProfile := func(c OverlayClaim, profile string) OverlayClaim { c.Profile = profile; return c }
	asLocal := func(c OverlayClaim) OverlayClaim { c.Pack = LocalPackName; return c }
	appending := func(c OverlayClaim) OverlayClaim { c.Append = true; return c }
	arr := map[string]any{"list": []any{"x"}}
	cases := map[string][]OverlayClaim{
		"two different profiles": {
			withProfile(claim("zai", "claude/settings", map[string]any{"shared": 1}), "zai"),
			withProfile(claim("openrouter", "claude/settings", map[string]any{"shared": 2}), "openrouter"),
		},
		"either pack is local": {
			asLocal(claim("alpha", "claude/settings", map[string]any{"k": 1})),
			claim("beta", "claude/settings", map[string]any{"k": 2}),
		},
		"two appended arrays at an equal keypath": {
			appending(claim("alpha", "claude/settings", arr)),
			appending(claim("beta", "claude/settings", arr)),
		},
	}
	for name, claims := range cases {
		t.Run(name, func(t *testing.T) {
			if got := OverlayCollisions(claims, nil); len(got) != 0 {
				t.Fatalf("want exempt pair, got %+v", got)
			}
		})
	}
}

func TestOverlayCollisionsKeepsArrayClashesThatDoNotBothAppend(t *testing.T) {
	arr := map[string]any{"list": []any{"x"}}
	appending := func(c OverlayClaim) OverlayClaim { c.Append = true; return c }
	cases := map[string][]OverlayClaim{
		"one side replaces": {
			appending(claim("alpha", "claude/settings", arr)),
			claim("beta", "claude/settings", arr),
		},
		"array against a scalar": {
			appending(claim("alpha", "claude/settings", arr)),
			appending(claim("beta", "claude/settings", map[string]any{"list": "x"})),
		},
	}
	for name, claims := range cases {
		t.Run(name, func(t *testing.T) {
			if got := OverlayCollisions(claims, nil); len(got) != 1 {
				t.Fatalf("want a collision, got %+v", got)
			}
		})
	}
}

func TestOverlayCollisionsRefusesSameProfileAndGatedVersusUngated(t *testing.T) {
	gated := func(pack string, profile string) OverlayClaim {
		return claim(pack, "claude/settings", map[string]any{"fileSuggestion": 1}).withGate(profile)
	}
	cases := map[string][]OverlayClaim{
		"same profile":     {gated("alpha", "zai"), gated("beta", "zai")},
		"gated vs ungated": {gated("alpha", "zai"), claim("beta", "claude/settings", map[string]any{"fileSuggestion": 2})},
		"ungated vs gated": {claim("alpha", "claude/settings", map[string]any{"fileSuggestion": 2}), gated("beta", "zai")},
	}
	for name, claims := range cases {
		t.Run(name, func(t *testing.T) {
			got := OverlayCollisions(claims, nil)
			if len(got) != 1 || !reflect.DeepEqual(got[0].Packs, []string{"alpha", "beta"}) {
				t.Fatalf("want one alpha/beta collision, got %+v", got)
			}
		})
	}
}

func (c OverlayClaim) withGate(profile string) OverlayClaim { c.Profile = profile; return c }

func TestOverlayCollisionsGateCombinations(t *testing.T) {
	base := func(pack string, body map[string]any) OverlayClaim { return claim(pack, "claude/settings", body) }
	k := map[string]any{"k": 1}
	cases := []struct {
		name     string
		a, b     OverlayClaim
		selected map[string]bool
		want     bool // true = collide
	}{
		{"opposite postures never active together", withPosture(base("alpha", k), packdecl.PostureGuarded),
			withPosture(base("beta", k), packdecl.PostureAutonomous), nil, false},
		{"same posture compared", withPosture(base("alpha", k), packdecl.PostureGuarded),
			withPosture(base("beta", k), packdecl.PostureGuarded), nil, true},
		{"host_only vs autonomous posture never active together", withHostOnly(base("alpha", k)),
			withPosture(base("beta", k), packdecl.PostureAutonomous), nil, false},
		{"host_only vs guarded posture compared", withHostOnly(base("alpha", k)),
			withPosture(base("beta", k), packdecl.PostureGuarded), nil, true},
		{"host_only vs ungated compared", withHostOnly(base("alpha", k)), base("beta", k), nil, true},
		{"when_pack outside the set skips", withWhenPack(base("alpha", k), "absent"), base("beta", k),
			map[string]bool{"alpha": true, "beta": true}, false},
		{"when_pack inside the set compares", withWhenPack(base("alpha", k), "beta"), base("beta", k),
			map[string]bool{"alpha": true, "beta": true}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := OverlayCollisions([]OverlayClaim{tc.a, tc.b}, tc.selected)
			if (len(got) == 1) != tc.want {
				t.Fatalf("collide = %v, want %v (%+v)", len(got) == 1, tc.want, got)
			}
		})
	}
}

func withPosture(c OverlayClaim, p packdecl.Posture) OverlayClaim { c.Posture = p; return c }
func withHostOnly(c OverlayClaim) OverlayClaim                    { c.HostOnly = true; return c }
func withWhenPack(c OverlayClaim, pack string) OverlayClaim       { c.WhenPack = pack; return c }

// TestFootprintOverlaysCarryLeafClaimsAndCollisionsRefuseThem pins the static side: a manifest
// config-overlay's leaves reach FootprintOf, and Collisions refuses two packs on one leaf.
func TestFootprintOverlaysCarryLeafClaimsAndCollisionsRefuseThem(t *testing.T) {
	pack := func(name string, body map[string]any) *Pack {
		raw, _ := json.Marshal(map[string]any{"managed": body})
		return &Pack{Name: name, Decl: &packdecl.Manifest{Contributes: []packdecl.Contribution{
			{Kind: packdecl.KindConfigOverlay, Surface: "claude/settings", Raw: raw},
		}}}
	}
	alpha := pack("alpha", map[string]any{"fileSuggestion": "a"})
	beta := pack("beta", map[string]any{"fileSuggestion": "b"})
	if got := FootprintOf(alpha).Overlays; len(got) != 1 || !reflect.DeepEqual(leafPaths(got[0].Leaves), []string{"fileSuggestion"}) {
		t.Fatalf("FootprintOf(alpha).Overlays = %+v", got)
	}
	cols := Collisions([]*Pack{alpha, beta})
	var hit *Collision
	for i := range cols {
		if cols[i].Kind == packdecl.KindConfigOverlay {
			hit = &cols[i]
		}
	}
	if hit == nil || !reflect.DeepEqual(hit.Packs, []string{"alpha", "beta"}) || hit.Target != "claude/settings" {
		t.Fatalf("Collisions = %+v, want a config-overlay collision alpha/beta on claude/settings", cols)
	}
	disjoint := pack("gamma", map[string]any{"theme": "x"})
	for _, c := range Collisions([]*Pack{alpha, disjoint}) {
		if c.Kind == packdecl.KindConfigOverlay {
			t.Fatalf("disjoint keys must not collide: %+v", c)
		}
	}
}
