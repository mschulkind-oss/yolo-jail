package packload

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
)

// pk builds a *Pack with a manifest for testing the footprint shim.
//
// IT TOOK A mayHost BOOL until OQ-TP9 (docs/reference/trust-paths.md, 2026-09-04): a pack's
// origin decided whether its reads-host and mount claims were honored, and FootprintOf
// withheld the ones that would be refused. With the gate deleted every declared crossing
// happens, so there is nothing for a fixture to vary.
func pk(name string, m *packdecl.Manifest) *Pack {
	return &Pack{Name: name, Decl: m}
}

// claimSet flattens a footprint to a set of "kind target" strings for assertion.
func claimSet(fp Footprint) map[string]Claim {
	out := map[string]Claim{}
	for _, c := range fp.Claims {
		out[string(c.Kind)+" "+c.Target] = c
	}
	return out
}

// FootprintOf maps each contribution kind to the right claim.
func TestFootprintMapsCurrentFields(t *testing.T) {
	surface, _ := json.Marshal([]map[string]any{
		{"agent": "claude", "name": "settings", "path": "~/.claude/settings.json", "codec": "json"},
	})
	m := &packdecl.Manifest{Contributes: []packdecl.Contribution{
		{Kind: packdecl.KindProgram, Bin: "claude", Via: "installer", URL: "https://x/install.sh"},
		{Kind: packdecl.KindSkills, From: "skills", Into: ".claude/skills"},
		{Kind: packdecl.KindBriefing, From: "AGENTS.md", Into: ".claude/CLAUDE.md", After: "host:.claude/CLAUDE.md"},
		{Kind: packdecl.KindFiles, From: "prompts", Into: ".claude/prompts"},
		{Kind: packdecl.KindState, At: ".claude", Scope: "workspace"},
		{Kind: packdecl.KindState, At: ".claude-shared-credentials", Scope: "machine", Why: "shared creds"},
		{Kind: packdecl.KindReadsHost, Host: ".claude/settings.json"},
		{Kind: packdecl.KindHook, Hook: "shared_credentials"},
		{Kind: packdecl.KindConfig, Raw: surface},
	}}
	cs := claimSet(FootprintOf(pk("claude", m)))

	// program from install, review-worthy (installer URL).
	if c, ok := cs["program claude"]; !ok || !c.ReviewWorthy {
		t.Errorf("program claim missing or not review-worthy: %+v", c)
	}
	// mounts split by the magic string: skills → merge, AGENTS.md → briefing, else → files.
	if _, ok := cs["skills .claude/skills"]; !ok {
		t.Error("skills mount not mapped to KindSkills")
	}
	if c, ok := cs["briefing .claude/CLAUDE.md"]; !ok || !c.ReviewWorthy {
		t.Errorf("AGENTS.md mount not mapped to review-worthy KindBriefing (hostOverlay): %+v", c)
	}
	if _, ok := cs["files .claude/prompts"]; !ok {
		t.Error("opaque mount not mapped to KindFiles")
	}
	// surfaces → config keyed by agent/name.
	if _, ok := cs["config claude/settings"]; !ok {
		t.Error("surface not mapped to KindConfig 'claude/settings'")
	}
	// writableDirs → workspace state; sharedDirs → machine state (review-worthy).
	if c, ok := cs["state .claude"]; !ok || c.ReviewWorthy {
		t.Errorf("writableDirs should be non-review workspace state: %+v", c)
	}
	if c, ok := cs["state .claude-shared-credentials"]; !ok || !c.ReviewWorthy {
		t.Errorf("sharedDirs should be review-worthy machine state: %+v", c)
	}
	// hostFiles → reads-host (review-worthy) only because MayAccessHost.
	if c, ok := cs["reads-host .claude/settings.json"]; !ok || !c.ReviewWorthy {
		t.Errorf("hostFiles not mapped to review-worthy reads-host: %+v", c)
	}
	if _, ok := cs["hook shared_credentials"]; !ok {
		t.Error("hook not mapped to KindHook")
	}
}

// A mount and a reads-host are HONORED AND DISCLOSED for every pack, and this is the
// packload-level half of OQ-TP9 (docs/reference/trust-paths.md, 2026-09-04).
//
// It used to be TestMountOriginGateAndEnvUngated, asserting the opposite for a fetched
// pack: its mount came back refused with a printed notice, and FootprintOf dropped the
// claim so the report would not promise a read that was about to be withheld. The gate is
// deleted, and the footprint consequence is the one worth pinning — with nothing withheld,
// a dropped claim would now be a crossing NOBODY IS TOLD ABOUT, in the report the ruling
// left as the only place a user learns of it.
func TestHostCrossingsAreHonoredAndDisclosedForEveryPack(t *testing.T) {
	decl := &packdecl.Manifest{Contributes: []packdecl.Contribution{
		{Kind: packdecl.KindMount, Host: "datasets/acme", Into: "acme-data"},
		{Kind: packdecl.KindReadsHost, Host: ".claude/settings.json"},
		{Kind: packdecl.KindEnv, Vars: map[string]string{"ACME_MODE": "fast"}},
	}}
	p := pk("acme", decl)

	granted, refused := p.HonoredMounts()
	if len(granted) != 1 || len(refused) != 0 {
		t.Errorf("want the mount granted and nothing refused, got %d granted / %d refused — "+
			"OQ-TP9 deleted the origin gate, so a refusal here is a gate that came back",
			len(granted), len(refused))
	}
	if g, r := p.HonoredHostFiles(); len(g) != 1 || len(r) != 0 {
		t.Errorf("want the reads-host granted and nothing refused, got %d granted / %d refused",
			len(g), len(r))
	}
	if v := EnvVarsFor([]*Pack{p}, GateSelection{}, ""); v["ACME_MODE"] != "fast" {
		t.Errorf("env must be honored: %v", v)
	}

	cs := claimSet(FootprintOf(p))
	for _, want := range []string{"mount datasets/acme", "reads-host .claude/settings.json"} {
		c, ok := cs[want]
		if !ok {
			t.Fatalf("%q is missing from the footprint. Since OQ-TP9 this report is the ONLY "+
				"place a user sees that a pack reaches their host — a claim FootprintOf drops "+
				"is a crossing that happens with nobody told: %v", want, cs)
		}
		if !c.ReviewWorthy {
			t.Errorf("%q is not ReviewWorthy, so it never reaches the launch banner — the "+
				"disclosure is what the deleted gate was traded for", want)
		}
	}
}

// Two packs claiming the same sole-owned target collide; a merge/concat target
// does not (that is the feature).
func TestCollisionsExclusiveOnly(t *testing.T) {
	a := pk("a", &packdecl.Manifest{Contributes: []packdecl.Contribution{
		{Kind: packdecl.KindProgram, Bin: "tool", Via: "npm", Package: "a"},
		{Kind: packdecl.KindSkills, From: "skills", Into: ".x/skills"},
		{Kind: packdecl.KindFiles, From: "prompts", Into: ".x/data"},
	}})
	b := pk("b", &packdecl.Manifest{Contributes: []packdecl.Contribution{
		{Kind: packdecl.KindProgram, Bin: "tool", Via: "npm", Package: "b"}, // same bin → collision
		{Kind: packdecl.KindSkills, From: "skills", Into: ".x/skills"},      // same skills → fine
		{Kind: packdecl.KindFiles, From: "prompts", Into: ".x/data"},        // same files-target → collision
	}})
	cols := Collisions([]*Pack{a, b})

	got := map[string]Collision{}
	for _, c := range cols {
		got[string(c.Kind)+" "+c.Target] = c
	}
	if _, ok := got["program tool"]; !ok {
		t.Error("two packs claiming bin 'tool' should collide")
	}
	if _, ok := got["files .x/data"]; !ok {
		t.Error("two packs owning the same files path should collide")
	}
	if _, ok := got["skills .x/skills"]; ok {
		t.Error("two packs merging into one skills dir must NOT collide (that is the feature)")
	}
}

// State claimed at two different scopes (one workspace, one machine) collides;
// the same scope does not.
func TestCollisionsStateScope(t *testing.T) {
	ws := pk("ws", &packdecl.Manifest{Contributes: []packdecl.Contribution{
		{Kind: packdecl.KindState, At: ".shared", Scope: "workspace"},
	}})
	mc := pk("mc", &packdecl.Manifest{Contributes: []packdecl.Contribution{
		{Kind: packdecl.KindState, At: ".shared", Scope: "machine", Why: "x"},
	}})
	cols := Collisions([]*Pack{ws, mc})
	found := false
	for _, c := range cols {
		if c.Kind == packdecl.KindState && c.Target == ".shared" {
			found = true
		}
	}
	if !found {
		t.Error(".shared claimed as workspace in one pack and machine in another must collide")
	}

	// Same scope in both → no collision.
	a := pk("a", &packdecl.Manifest{Contributes: []packdecl.Contribution{{Kind: packdecl.KindState, At: ".dup", Scope: "workspace"}}})
	b := pk("b", &packdecl.Manifest{Contributes: []packdecl.Contribution{{Kind: packdecl.KindState, At: ".dup", Scope: "workspace"}}})
	for _, c := range Collisions([]*Pack{a, b}) {
		if c.Target == ".dup" {
			t.Error("same-scope state on one path must not collide (it unions)")
		}
	}
}

// A single pack repeating a target (e.g. reads-host and the same path elsewhere)
// is not a cross-pack collision.
func TestCollisionsIgnoreSinglePack(t *testing.T) {
	a := pk("solo", &packdecl.Manifest{
		Contributes: []packdecl.Contribution{{Kind: packdecl.KindProgram, Bin: "tool", Via: "npm", Package: "a"}},
	})
	if cols := Collisions([]*Pack{a}); len(cols) != 0 {
		t.Errorf("one pack cannot collide with itself, got %+v", cols)
	}
}

// The shipped embedded packs must have NO collisions — a regression guard on the
// real set (the good-citizen guarantee holds for what yolo ships).
func TestEmbeddedPacksNoCollisions(t *testing.T) {
	packs := Embedded()
	if len(packs) == 0 {
		t.Skip("no embedded packs registered in this test binary")
	}
	if cols := Collisions(packs); len(cols) != 0 {
		t.Errorf("shipped packs collide (they must not):\n%+v", cols)
	}
}

// A `profile`-gated config-overlay still CLAIMS its target — the footprint reports what
// a pack WANTS and selection is a launch fact (the same scoping the loophole claims use)
// — and the Detail names the gate, so the claim says what has to be true for the keys to
// land. The claim must survive the gate exactly as an ungated one does, or `pack
// footprint` would understate a selected pack's most collaborative line.
func TestFootprintClaimsGatedConfigOverlay(t *testing.T) {
	ungated := &packdecl.Manifest{Contributes: []packdecl.Contribution{
		{Kind: packdecl.KindConfigOverlay, Surface: "claude/settings", Raw: []byte(`{"managed":{"k":1}}`)},
	}}
	gated := &packdecl.Manifest{Contributes: []packdecl.Contribution{
		{Kind: packdecl.KindConfigOverlay, Surface: "claude/settings", Profile: "zai",
			Raw: []byte(`{"managed":{"k":1}}`)},
	}}
	cs := claimSet(FootprintOf(pk("zai", gated)))
	c, ok := cs["config-overlay claude/settings"]
	if !ok {
		t.Fatalf("a selected pack's gated overlay must still claim its target: %+v", cs)
	}
	if !strings.Contains(c.Detail, `profile "zai"`) {
		t.Errorf("the claim's Detail must name the gate, got %q", c.Detail)
	}
	if !strings.Contains(c.Detail, "values win a conflict") {
		t.Errorf("the gated claim must keep the precedence statement, got %q", c.Detail)
	}
	// Same claim, same target, for the ungated shape — the field adds the gate sentence
	// and changes nothing else.
	plain := claimSet(FootprintOf(pk("zai", ungated)))["config-overlay claude/settings"]
	if plain.Target != c.Target || plain.Kind != c.Kind || plain.ReviewWorthy != c.ReviewWorthy {
		t.Errorf("the gate changed more than the Detail: %+v vs %+v", plain, c)
	}
}

// A DECLARED BROADCAST (`{kind: briefing}` / `{kind: skills}`, neither `into` nor `agents`) is
// valid in a manifest now (docs/reference/pack-system.md#briefing-p2), and its TARGET says where it goes —
// every agent — rather than the blank that read as "nowhere".
func TestFootprintNamesADeclaredBroadcastsTarget(t *testing.T) {
	m := &packdecl.Manifest{Contributes: []packdecl.Contribution{
		{Kind: packdecl.KindBriefing},
		{Kind: packdecl.KindSkills},
	}}
	cs := claimSet(FootprintOf(pk("house", m)))
	for _, kind := range []string{"briefing", "skills"} {
		if _, ok := cs[kind+" → every agent"]; !ok {
			t.Errorf("no %q claim targeting every agent; claims = %v", kind, cs)
		}
	}
}

// RSM-D4: a repo-relative `files` entry and a pack-tree `program` disclose their repository
// path; a pack-relative entry keeps its plain detail.
func TestFootprintDisclosesRepoRelativeSources(t *testing.T) {
	m, probs := packdecl.DecodeTOML([]byte(`name = "demo"
description = "demo"

[[files]]
from = "//shared/rules"
to = "pi/rules"

[[files]]
from = "files/local"
to = "pi/local"

[[program]]
bin = "tool"
via = "pack"
from = "//tools/tool"
`))
	if len(probs) != 0 {
		t.Fatalf("fixture manifest invalid: %v", probs)
	}
	var repoFiles, localFiles, repoProgram string
	for _, c := range FootprintOf(pk("demo", m)).Claims {
		switch {
		case c.Kind == packdecl.KindFiles && strings.Contains(c.Target, "pi/rules"):
			repoFiles = c.Detail
		case c.Kind == packdecl.KindFiles && strings.Contains(c.Target, "pi/local"):
			localFiles = c.Detail
		case c.Kind == packdecl.KindProgram && c.Target == "tool":
			repoProgram = c.Detail
		}
	}
	if !strings.HasPrefix(repoFiles, "read-only tree from //shared/rules") {
		t.Errorf("repo-relative files detail = %q; want it to name //shared/rules", repoFiles)
	}
	if !strings.HasPrefix(localFiles, "read-only tree for") || strings.Contains(localFiles, "//") {
		t.Errorf("pack-relative files detail = %q; want the plain read-only tree detail", localFiles)
	}
	if repoProgram != "repo tree: //tools/tool" {
		t.Errorf("repo-relative program detail = %q; want %q", repoProgram, "repo tree: //tools/tool")
	}
}
