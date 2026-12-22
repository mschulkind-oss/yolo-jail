package storagetiers

import (
	"strings"
	"testing"
)

func TestParseRootsRefusesBadNamesPathsAndOverlap(t *testing.T) {
	roots, problems := ParseRoots(map[string]string{
		"Bad_Name":  "/mnt/a",
		"workspace": "/mnt/w",
		"ok":        "/mnt/ok",
		"colon":     "/mnt/with:colon",
		"rel":       "relative/path",
		"outer":     "/mnt/disk",
		"inner":     "/mnt/disk/sub",
	})
	if _, ok := roots["ok"]; !ok {
		t.Fatalf("valid tier dropped: %v", roots)
	}
	for _, name := range []string{"storage_tiers.Bad_Name", "storage_tiers.workspace", "storage_tiers.colon", "storage_tiers.rel", "overlap"} {
		if !anyContains(problems, name) {
			t.Errorf("no problem naming %q in %v", name, problems)
		}
	}
}

func TestParseDefaultsRefusesUnknownTierAndNesting(t *testing.T) {
	roots := map[string]string{"big": "/mnt/big"}
	defs, problems := ParseDefaults(map[string]string{
		"models":             "big",
		"models/x":           "big",
		"cache":              "nowhere",
		"../escape":          "big",
		".git/hooks":         "workspace",
		".yolo/home":         "workspace",
		".yolo/durable/keep": "big",
	}, roots)
	if defs["models"] != "big" || defs[".yolo/durable/keep"] != "big" {
		t.Fatalf("valid defaults dropped: %v", defs)
	}
	for _, want := range []string{"unknown tier", "overlap", "../escape", ".git", ".yolo"} {
		if !anyContains(problems, want) {
			t.Errorf("no problem mentioning %q in %v", want, problems)
		}
	}
}

func TestEffectivePlanOverrideWinsAndShadowIsJailOnly(t *testing.T) {
	defaults := map[string]string{"models": "big", "node_modules": "big"}
	plan := EffectivePlan(defaults,
		[]Rule{{Rel: "models", Tier: WorkspaceTier}},
		[]string{"node_modules"},
		nil)
	got := map[string]Part{}
	for _, p := range plan.Parts {
		got[p.Rel] = p
	}
	if got["models"].Tier != WorkspaceTier {
		t.Errorf("override did not win: %+v", got["models"])
	}
	if !got["node_modules"].JailOnly || got["models"].JailOnly {
		t.Errorf("jail-only classification wrong: %+v", got)
	}
}

func TestEffectivePlanSkipsTrackedAndOverlappingRules(t *testing.T) {
	plan := EffectivePlan(
		map[string]string{"models": "big", "data": "big"},
		[]Rule{{Rel: "data/raw", Tier: "big"}},
		nil,
		func(rel string) bool { return rel == "models" })
	for _, p := range plan.Parts {
		if p.Rel == "models" {
			t.Fatalf("tracked default applied: %+v", plan.Parts)
		}
		if p.Rel == "data" {
			t.Fatalf("overlapping ancestor kept: %+v", plan.Parts)
		}
	}
	if len(plan.Problems) == 0 {
		t.Fatalf("no problems reported")
	}
}

func TestMountPlanRefusesUnenrolledAndCollidingTiers(t *testing.T) {
	tiers := map[string]Enrolled{
		"big":    {Name: "big", Root: "/mnt/big", ID: "abc", Caps: Capabilities{Links: true, Exec: true}},
		"noexec": {Name: "noexec", Root: "/mnt/ne", ID: "def", Caps: Capabilities{Links: true, Exec: false}},
		"home":   {Name: "home", Root: "/home/agent/disk", ID: "h", Caps: Capabilities{Links: true, Exec: true}},
	}
	plan := Plan{Parts: []Part{
		{Rule: Rule{Rel: "models", Tier: "big"}},
		{Rule: Rule{Rel: "cache", Tier: "missing"}},
		{Rule: Rule{Rel: "venv", Tier: "noexec"}, JailOnly: true},
		{Rule: Rule{Rel: "data", Tier: "home"}},
	}}
	mounts, problems := MountPlan(plan, tiers, "ws-a")
	if len(mounts) != 1 {
		t.Fatalf("want one shared mount and no jail-only mount for noexec, got %+v", mounts)
	}
	if mounts[0].Source != "/mnt/big/yolo-tiers/ws-a/shared" || mounts[0].Dest != mounts[0].Source {
		t.Errorf("shared mount not a mirror path: %+v", mounts[0])
	}
	for _, want := range []string{"not enrolled", "needs links and exec", "collides"} {
		if !anyContains(problems, want) {
			t.Errorf("no problem mentioning %q in %v", want, problems)
		}
	}
}

func TestEffectivePlanChecksTrackedOverridesToo(t *testing.T) {
	plan := EffectivePlan(nil,
		[]Rule{{Rel: "build", Tier: "big"}, {Rel: "dist", Tier: "big"}},
		nil,
		func(rel string) bool { return rel == "build" })
	for _, p := range plan.Parts {
		if p.Rel == "build" {
			t.Fatalf("tracked override applied: %+v", plan.Parts)
		}
	}
	if !anyContains(plan.Problems, "storage_tier_rules.build") {
		t.Fatalf("tracked override not reported: %v", plan.Problems)
	}
	if len(plan.Parts) != 1 || plan.Parts[0].Rel != "dist" {
		t.Fatalf("untracked override dropped: %+v", plan.Parts)
	}
}

func TestWorkspaceOverrideIsNotAnExternalOverlap(t *testing.T) {
	plan := EffectivePlan(
		map[string]string{"data": "big"},
		[]Rule{{Rel: "data/models", Tier: WorkspaceTier}},
		nil, nil)
	if len(plan.Problems) != 0 {
		t.Fatalf("workspace override reported as overlap: %v", plan.Problems)
	}
	got := map[string]string{}
	for _, p := range plan.Parts {
		got[p.Rel] = p.Tier
	}
	if got["data"] != "big" || got["data/models"] != WorkspaceTier || len(got) != 2 {
		t.Fatalf("want data on big and data/models on workspace, got %+v", plan.Parts)
	}
}

func TestEffectivePlanRefusesDisallowedOverridePaths(t *testing.T) {
	plan := EffectivePlan(nil,
		[]Rule{{Rel: ".git/hooks", Tier: "big"}, {Rel: ".yolo/home", Tier: "big"}, {Rel: ".yolo/durable/keep", Tier: "big"}},
		nil, nil)
	if len(plan.Parts) != 1 || plan.Parts[0].Rel != ".yolo/durable/keep" {
		t.Fatalf("want only .yolo/durable/keep, got %+v", plan.Parts)
	}
	if !anyContains(plan.Problems, ".git") || !anyContains(plan.Problems, ".yolo") {
		t.Fatalf("refusals not reported: %v", plan.Problems)
	}
}

func TestMountPlanGivesEachWorkspaceDistinctSourcesOnOneTier(t *testing.T) {
	big := Enrolled{Name: "big", Root: "/mnt/big", ID: "marker-1", Caps: Capabilities{Links: true, Exec: true}}
	tiers := map[string]Enrolled{"big": big}
	plan := Plan{Parts: []Part{
		{Rule: Rule{Rel: "models", Tier: "big"}},
		{Rule: Rule{Rel: "node_modules", Tier: "big"}, JailOnly: true},
	}}
	a, pa := MountPlan(plan, tiers, "ws-a")
	b, pb := MountPlan(plan, tiers, "ws-b")
	if len(pa) != 0 || len(pb) != 0 {
		t.Fatalf("unexpected problems: %v %v", pa, pb)
	}
	if len(a) != 2 || len(b) != 2 {
		t.Fatalf("want shared and jail-only mounts per workspace, got %+v %+v", a, b)
	}
	sources := map[string]bool{}
	for _, m := range append(append([]Mount{}, a...), b...) {
		if sources[m.Source] {
			t.Fatalf("duplicate mount source %s", m.Source)
		}
		sources[m.Source] = true
		if strings.Contains(m.Source, "marker-1") {
			t.Fatalf("mount source uses the marker ID: %+v", m)
		}
	}
	want := []string{"/mnt/big/yolo-tiers/ws-a/shared", "/mnt/big/yolo-tiers/ws-a/jail/node_modules",
		"/mnt/big/yolo-tiers/ws-b/shared", "/mnt/big/yolo-tiers/ws-b/jail/node_modules"}
	for _, w := range want {
		if !sources[w] {
			t.Errorf("no mount with source %s in %+v", w, sources)
		}
	}
}

func TestMountPlanRefusesBadWorkspaceIdentity(t *testing.T) {
	tiers := map[string]Enrolled{"big": {Name: "big", Root: "/mnt/big", ID: "m", Caps: Capabilities{Links: true, Exec: true}}}
	plan := Plan{Parts: []Part{{Rule: Rule{Rel: "models", Tier: "big"}}}}
	for _, id := range []string{"", ".", "..", "a/b"} {
		mounts, problems := MountPlan(plan, tiers, id)
		if len(mounts) != 0 || len(problems) == 0 {
			t.Errorf("identity %q accepted: %+v %v", id, mounts, problems)
		}
	}
}

func anyContains(xs []string, sub string) bool {
	for _, x := range xs {
		if strings.Contains(x, sub) {
			return true
		}
	}
	return false
}
