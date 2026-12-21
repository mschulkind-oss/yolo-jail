package hostskills

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A configured pack that already delivers a name bare is the collision the adoption must not
// create. Adopting the user's untracked copy into the local pack puts a second bare `<name>` beside
// the pack's, which the render refuses on every apply and every jail launch. These tests pin both
// halves of the rule: identical content is not copied, and differing content takes a suffix.

// deliveredFixture is one configured pack `p` delivering `shared` bare into claude's skills dir,
// plus the untracked user copy of `shared` in that dir, body `userBody`.
func deliveredFixture(t *testing.T, packBody, userBody string) (dests []Destination, claude string, req ComposeRequest) {
	t.Helper()
	req = composeReq(t)
	home := t.TempDir()
	src := filepath.Join(t.TempDir(), "pack", "skills")
	writeSkill(t, src, "shared", packBody)
	claude = filepath.Join(home, ".claude", "skills")
	if err := os.MkdirAll(claude, 0o755); err != nil {
		t.Fatal(err)
	}
	writeSkill(t, claude, "shared", userBody)
	dests = []Destination{{
		Dir:    claude,
		Agent:  "claude",
		Layers: []Layer{{Pack: "p", Tier: TierFlat, Sources: []string{src}}},
	}}
	return dests, claude, req
}

// composedWithLocal is the destinations as the NEXT render sees them: the local pack the migration
// wrote is a layer of every destination, exactly as applyHostSkills re-resolves it.
func composedWithLocal(dests []Destination, req ComposeRequest) []Destination {
	out := make([]Destination, len(dests))
	for i, d := range dests {
		d.Layers = append(append([]Layer(nil), d.Layers...),
			Layer{Pack: "local", Local: true, Tier: TierFlat, Sources: []string{req.LocalPackSkills}})
		out[i] = d
	}
	return out
}

func TestAdoptionOfAnIdenticalPackSkillDoesNotCopyIntoTheLocalPack(t *testing.T) {
	dests, claude, req := deliveredFixture(t, "SAME BODY", "SAME BODY")

	adoptions, _ := Adoptions(dests, req)
	if len(adoptions) != 1 {
		t.Fatalf("the untracked copy must be seen: %+v", adoptions)
	}
	res, err := MigrateHostSkills(adoptions, req, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 1 || res[0].Action != ActionUnioned {
		t.Fatalf("an identical copy of a pack's skill is redundant, want one union: %+v", res)
	}
	if _, serr := os.Stat(filepath.Join(req.LocalPackSkills, "shared")); !os.IsNotExist(serr) {
		t.Errorf("the local pack must NOT take a copy the pack already delivers: %v", serr)
	}
	if _, serr := os.Stat(filepath.Join(claude, "shared")); !os.IsNotExist(serr) {
		t.Errorf("the redundant untracked copy must leave the agent dir: %v", serr)
	}
	if cols := Collisions(composedWithLocal(dests, req)); len(cols) != 0 {
		t.Errorf("the next render must not collide on `shared`: %+v", cols)
	}
}

func TestAdoptionOfADifferingPackSkillKeepsBothWithoutACollision(t *testing.T) {
	dests, _, req := deliveredFixture(t, "PACK BODY", "MINE BODY")

	adoptions, _ := Adoptions(dests, req)
	res, err := MigrateHostSkills(adoptions, req, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 1 || res[0].Action != ActionRenamed {
		t.Fatalf("a differing copy under a pack's name must take a suffix, not the bare name: %+v", res)
	}
	for _, want := range []string{"p", "shared"} {
		if !strings.Contains(res[0].Detail, want) {
			t.Errorf("the conflict report must name %q so the user can tell the two apart: %q",
				want, res[0].Detail)
		}
	}
	if _, serr := os.Stat(filepath.Join(req.LocalPackSkills, "shared")); !os.IsNotExist(serr) {
		t.Errorf("the local pack must not hold the bare name the pack delivers: %v", serr)
	}
	data, err := os.ReadFile(filepath.Join(req.LocalPackSkills, "shared-from-claude", "SKILL.md"))
	if err != nil || !strings.Contains(string(data), "MINE BODY") {
		t.Fatalf("the user's copy must survive under the suffixed name: %v %q", err, data)
	}
	if cols := Collisions(composedWithLocal(dests, req)); len(cols) != 0 {
		t.Errorf("the next render must not collide on `shared`: %+v", cols)
	}
}
