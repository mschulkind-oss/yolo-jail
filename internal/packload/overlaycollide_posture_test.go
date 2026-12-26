package packload

// overlaycollide_posture_test.go pins the static check's posture-overlay claims (OQ-CO): an
// autonomy posture's config patch on a surface another pack declares is a claim FootprintOf
// exposes and Collisions compares, and two opposite postures never collide.

import (
	"encoding/json"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
)

// posturePatchPack is a contributor with no surface of its own whose posture (guarded or
// autonomous) patches pi/settings on key `shared`.
func posturePatchPack(name string, posture packdecl.Posture, shared string) *Pack {
	raw := json.RawMessage(`[{"agent":"pi","name":"settings","codec":"json",` +
		`"path":"~/.pi/agent/settings.json","managed":{"shared":"` + shared + `"}}]`)
	c := packdecl.Contribution{Kind: packdecl.KindAutonomy}
	if posture == packdecl.PostureAutonomous {
		c.Autonomous = &packdecl.AutonomyPosture{Config: raw}
	} else {
		c.Guarded = &packdecl.AutonomyPosture{Config: raw}
	}
	return &Pack{Name: name, Decl: &packdecl.Manifest{Contributes: []packdecl.Contribution{c}}}
}

// TestFootprintPosturesCollideOnlyWhenTheyCanBothBeActive: two packs with one posture collide on
// the surface; opposite postures do not, since one notch selects only one of them.
func TestFootprintPosturesCollideOnlyWhenTheyCanBothBeActive(t *testing.T) {
	alpha := posturePatchPack("alpha", packdecl.PostureGuarded, "a")
	beta := posturePatchPack("beta", packdecl.PostureGuarded, "b")
	if got := FootprintOf(alpha).Overlays; len(got) != 1 || got[0].Posture != packdecl.PostureGuarded {
		t.Fatalf("FootprintOf(alpha).Overlays = %+v, want one guarded posture claim", got)
	}
	var hit bool
	for _, c := range Collisions([]*Pack{alpha, beta}) {
		if c.Kind == packdecl.KindConfigOverlay && c.Target == "pi/settings" &&
			len(c.Packs) == 2 && c.Packs[0] == "alpha" && c.Packs[1] == "beta" {
			hit = true
		}
	}
	if !hit {
		t.Fatalf("two guarded postures on one key must collide: %+v", Collisions([]*Pack{alpha, beta}))
	}

	auto := posturePatchPack("gamma", packdecl.PostureAutonomous, "c")
	for _, c := range Collisions([]*Pack{alpha, auto}) {
		if c.Kind == packdecl.KindConfigOverlay {
			t.Fatalf("opposite autonomy postures can never be active together: %+v", c)
		}
	}
}
