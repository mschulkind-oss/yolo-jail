package run

// packskillsdelivery_test.go pins WHERE a pack's skills go, at BOTH notches, against one rule:
// packload.ResolveDestinations (OQ-S4). Each skills contribution is a unit. An explicit `into`
// reaches only the destination it names. An omitted `into` borrows every destination its `agents`
// audience admits, or every destination when it names none. The jail (run.routeSkillSources and
// jailcontent.SkillPlan) and the host (hostskills.ComposeHostSkills) must agree on every case here.
//
// Before OQ-S4 the jail broadcast every selected pack's skills to every destination, and the
// host narrowed a declared `into`. These tests replaced the assertions that recorded that split.

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/hostskills"
	"github.com/mschulkind-oss/yolo-jail/internal/jailcontent"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

// skillsPack writes a pack at <parent>/<name> declaring one `skills` contribution into
// `into`, carrying one skill named `skill`, and returns its path.
func skillsPack(t *testing.T, parent, name, into, skill string) string {
	t.Helper()
	dir := filepath.Join(parent, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writePack(t, dir, `{"name":"`+name+`","contributes":[`+
		`{"kind":"skills","from":"skills","into":"`+into+`"}]}`)
	writeSkillTree(t, filepath.Join(dir, "skills"), skill)
	return dir
}

// agentPack writes a pack that is only an agent's destination: it declares `.<agent>/skills`
// and the identity `agent`, which is what an `agents` audience selects. Returns its path.
func agentPack(t *testing.T, parent, agent string) string {
	t.Helper()
	dir := filepath.Join(parent, agent)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writePack(t, dir, `{"name":"`+agent+`","contributes":[`+
		`{"kind":"skills","into":".`+agent+`/skills","agent":"`+agent+`"}]}`)
	return dir
}

// stageSkillTargets runs the real jail staging path — stagePacks, then packSkillTargets, then
// PrepareSkills — and returns the loaded packs, the targets, and the staging root. This is the
// whole delivery chain, rather than any one link, because OQ-S4 spans all three.
func stageSkillTargets(t *testing.T, cname string) ([]*packload.Pack, []jailcontent.SkillTarget, string) {
	t.Helper()
	o := &Options{Workspace: t.TempDir(), Stdout: discardBuf()}
	jailcontent.SetPackSkillDirs(nil)
	jailcontent.SetPackSkillTargets(nil)
	t.Cleanup(func() { jailcontent.SetPackSkillDirs(nil); jailcontent.SetPackSkillTargets(nil) })
	_, loaded, _, err := o.stagePacks(cname)
	if err != nil {
		t.Fatalf("stagePacks: %v", err)
	}
	targets := packSkillTargets(loaded)
	jailcontent.SetPackSkillTargets(targets)
	staging, err := jailcontent.PrepareSkills(cname, os.Getenv("HOME"), nil)
	if err != nil {
		t.Fatalf("PrepareSkills: %v", err)
	}
	return loaded, targets, staging
}

// stagedFor returns the sorted skill names staged for `dest`, and whether `dest` is a target
// at all.
func stagedFor(t *testing.T, targets []jailcontent.SkillTarget, staging, dest string) ([]string, bool) {
	t.Helper()
	for _, tg := range targets {
		if tg.Dest != dest {
			continue
		}
		entries, err := os.ReadDir(filepath.Join(staging, tg.Staging))
		if err != nil {
			t.Fatalf("reading staged dir for %s: %v", dest, err)
		}
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		sort.Strings(names)
		return names, true
	}
	return nil, false
}

// hostSourcesAt is the host notch's answer for `dest`: the sorted names of the skills
// hostskills.ComposeHostSkills writes into home/dest. Each layer names a source DIRECTORY, and a
// skill is a subdirectory of it, so this lists those subdirectories across every layer.
func hostSourcesAt(loaded []*packload.Pack, home, dest string) []string {
	resolved, _ := packload.ResolveDestinations(loaded)
	want := filepath.Join(home, filepath.FromSlash(dest))
	var out []string
	for _, d := range hostskills.ComposeHostSkills(resolved, home) {
		if d.Dir != want {
			continue
		}
		for _, l := range d.Layers {
			for _, src := range l.Sources {
				entries, err := os.ReadDir(src)
				if err != nil {
					continue
				}
				for _, e := range entries {
					if e.IsDir() {
						out = append(out, e.Name())
					}
				}
			}
		}
	}
	sort.Strings(out)
	return out
}

// onlyNamed keeps the names of the skills a test planted, dropping the built-in suite that
// reaches every destination alike, so the assertions read as the delivery rule and nothing else.
func onlyNamed(names []string, planted ...string) []string {
	var out []string
	for _, n := range names {
		for _, p := range planted {
			if n == p {
				out = append(out, n)
			}
		}
	}
	return out
}

func hasName(names []string, want string) bool {
	for _, n := range names {
		if n == want {
			return true
		}
	}
	return false
}

// equalNames reports whether two sorted name lists are identical.
func equalNames(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// assertDelivery checks one destination at BOTH notches against the same expected skill names:
// the jail's staged directory and the host's composed layers. It is the parity assertion.
func assertDelivery(t *testing.T, loaded []*packload.Pack, targets []jailcontent.SkillTarget,
	staging, home, dest string, planted []string, want []string) {
	t.Helper()
	jail, ok := stagedFor(t, targets, staging, dest)
	if !ok && len(want) > 0 {
		t.Fatalf("no jail target for %s; targets = %v", dest, targets)
	}
	jail = onlyNamed(jail, planted...)
	if !equalNames(jail, want) {
		t.Errorf("jail delivers %v to %s, want %v", jail, dest, want)
	}
	host := hostSourcesAt(loaded, home, dest)
	host = onlyNamed(host, planted...)
	if !equalNames(host, want) {
		t.Errorf("host delivers %v to %s, want %v", host, dest, want)
	}
}

// S4 PROBE 1. A pack's `into` is honored against NO agent set: select the `claude` pack and
// one content pack naming `.codex/skills`, and the jail builds and mounts `.codex/skills`
// though no codex pack was selected.
//
// This is the intended model, not a leak. `into` is a home-relative PATH; core does not know that
// `.codex/skills` belongs to a tool called codex, and an agent registry to check it against is
// precisely what the pack model deleted. A destination exists only because a pack the user
// SELECTED declared it, and `packs` is user-scope only.
func TestJailSkillsIntoNeedsNoAgentPackToBeSelected(t *testing.T) {
	home := packHome(t)
	rogue := skillsPack(t, t.TempDir(), "rogue", ".codex/skills", "rogueskill")
	writeUserPacks(t, home, `["claude",{"source":"file://`+rogue+`","name":"rogue"}]`)

	_, targets, staging := stageSkillTargets(t, "s4-into")

	names, ok := stagedFor(t, targets, staging, ".codex/skills")
	if !ok {
		t.Fatalf("no target for .codex/skills — a selected pack's `into` must be honored "+
			"whatever it names. targets = %v", targets)
	}
	if !hasName(names, "rogueskill") {
		t.Errorf(".codex/skills staged %v, without the declaring pack's own skill", names)
	}
	// And the built-in suite reaches it too, which is what makes it a real destination rather
	// than a bare copy: PrepareSkills treats every declared target identically.
	if !hasName(names, "configuring-the-jail") {
		t.Errorf(".codex/skills staged %v, without the built-in suite", names)
	}
}

// An explicit `into` NARROWS at both notches. Two packs each name their own destination, and
// neither skill reaches the other's. This is the case the broadcast used to get wrong in the jail.
func TestExplicitIntoReachesOnlyItsDestinationAtBothNotches(t *testing.T) {
	home := packHome(t)
	parent := t.TempDir()
	a := skillsPack(t, parent, "packa", ".alpha/skills", "alpha-only")
	b := skillsPack(t, parent, "packb", ".beta/skills", "beta-only")
	writeUserPacks(t, home,
		`[{"source":"file://`+a+`","name":"packa"},{"source":"file://`+b+`","name":"packb"}]`)

	loaded, targets, staging := stageSkillTargets(t, "s4-narrow")
	planted := []string{"alpha-only", "beta-only"}
	assertDelivery(t, loaded, targets, staging, home, ".alpha/skills", planted, []string{"alpha-only"})
	assertDelivery(t, loaded, targets, staging, home, ".beta/skills", planted, []string{"beta-only"})
}

// THE OUTCOME THE JUDGE REQUIRED: routing is per CONTRIBUTION, not per pack. One pack with two
// skills contributions must keep each source with its own destination, and a second contribution
// that omits `into` must borrow only what its audience admits. Each shape is checked at both
// notches. The agent packs are `alpha` and `beta`.
func TestContributionsOfOnePackRouteIndependentlyAtBothNotches(t *testing.T) {
	for _, tc := range []struct {
		name      string
		contribs  string
		wantAlpha []string
		wantBeta  []string
	}{
		{
			name: "two explicit destinations",
			contribs: `{"kind":"skills","from":"a","into":".alpha/skills"},` +
				`{"kind":"skills","from":"b","into":".beta/skills"}`,
			wantAlpha: []string{"a"},
			wantBeta:  []string{"b"},
		},
		{
			name: "explicit into beside an audience-addressed contribution",
			contribs: `{"kind":"skills","from":"a","into":".alpha/skills"},` +
				`{"kind":"skills","from":"b","agents":["beta"]}`,
			wantAlpha: []string{"a"},
			wantBeta:  []string{"b"},
		},
		{
			name: "explicit into beside an omitted into",
			contribs: `{"kind":"skills","from":"a","into":".alpha/skills"},` +
				`{"kind":"skills","from":"b"}`,
			wantAlpha: []string{"a", "b"},
			wantBeta:  []string{"b"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := packHome(t)
			parent := t.TempDir()
			multi := filepath.Join(parent, "multi")
			if err := os.MkdirAll(multi, 0o755); err != nil {
				t.Fatal(err)
			}
			writePack(t, multi, `{"name":"multi","contributes":[`+tc.contribs+`]}`)
			writeSkillTree(t, filepath.Join(multi, "a"), "a")
			writeSkillTree(t, filepath.Join(multi, "b"), "b")
			alpha := agentPack(t, parent, "alpha")
			beta := agentPack(t, parent, "beta")
			writeUserPacks(t, home, `[{"source":"file://`+multi+`","name":"multi"},`+
				`{"source":"file://`+alpha+`","name":"alpha"},{"source":"file://`+beta+`","name":"beta"}]`)

			loaded, targets, staging := stageSkillTargets(t, "s4-"+strings.ReplaceAll(tc.name, " ", "-"))
			planted := []string{"a", "b"}
			assertDelivery(t, loaded, targets, staging, home, ".alpha/skills", planted, tc.wantAlpha)
			assertDelivery(t, loaded, targets, staging, home, ".beta/skills", planted, tc.wantBeta)
		})
	}
}

// An OMITTED `into` borrows exactly what its audience admits, at both notches. A contribution
// addressed to `beta` never reaches `alpha`, and one that names no audience reaches both.
func TestOmittedIntoBorrowsOnlyItsAudienceAtBothNotches(t *testing.T) {
	for _, tc := range []struct {
		name      string
		contrib   string
		wantAlpha []string
		wantBeta  []string
	}{
		{name: "addressed to beta", contrib: `{"kind":"skills","from":"s","agents":["beta"]}`,
			wantAlpha: nil, wantBeta: []string{"s"}},
		{name: "broadcast", contrib: `{"kind":"skills","from":"s"}`,
			wantAlpha: []string{"s"}, wantBeta: []string{"s"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := packHome(t)
			parent := t.TempDir()
			content := filepath.Join(parent, "content")
			if err := os.MkdirAll(content, 0o755); err != nil {
				t.Fatal(err)
			}
			writePack(t, content, `{"name":"content","contributes":[`+tc.contrib+`]}`)
			writeSkillTree(t, filepath.Join(content, "s"), "s")
			alpha := agentPack(t, parent, "alpha")
			beta := agentPack(t, parent, "beta")
			writeUserPacks(t, home, `[{"source":"file://`+content+`","name":"content"},`+
				`{"source":"file://`+alpha+`","name":"alpha"},{"source":"file://`+beta+`","name":"beta"}]`)

			loaded, targets, staging := stageSkillTargets(t, "s4-borrow-"+strings.ReplaceAll(tc.name, " ", "-"))
			planted := []string{"s"}
			assertDelivery(t, loaded, targets, staging, home, ".alpha/skills", planted, tc.wantAlpha)
			assertDelivery(t, loaded, targets, staging, home, ".beta/skills", planted, tc.wantBeta)
		})
	}
}

// A UNIQUE declared `into` creates its destination even when no agent pack is selected, at both
// notches. The jail stages it (TestJailSkillsIntoNeedsNoAgentPackToBeSelected) and the host
// composes it, so neither needs an agent pack to name the path.
func TestUniqueIntoWithoutAnAgentPackDeliversAtBothNotches(t *testing.T) {
	home := packHome(t)
	rogue := skillsPack(t, t.TempDir(), "rogue", ".codex/skills", "rogueskill")
	writeUserPacks(t, home, `[{"source":"file://`+rogue+`","name":"rogue"}]`)

	loaded, targets, staging := stageSkillTargets(t, "s4-unique")
	assertDelivery(t, loaded, targets, staging, home, ".codex/skills",
		[]string{"rogueskill"}, []string{"rogueskill"})
}

// TWO PACKS MAY NAME ONE `into`. They share ONE staging target, so both skills land in the
// directory the agent reads, and the existing skill-name collision check still runs.
func TestTwoPacksSharingAnIntoShareOneTarget(t *testing.T) {
	home := packHome(t)
	parent := t.TempDir()
	a := skillsPack(t, parent, "packa", ".shared/skills", "one")
	b := skillsPack(t, parent, "packb", ".shared/skills", "two")
	writeUserPacks(t, home,
		`[{"source":"file://`+a+`","name":"packa"},{"source":"file://`+b+`","name":"packb"}]`)

	loaded, targets, staging := stageSkillTargets(t, "s4-shared")
	n := 0
	for _, tg := range targets {
		if tg.Dest == ".shared/skills" {
			n++
		}
	}
	if n != 1 {
		t.Errorf("%d targets for .shared/skills, want one shared staging target: %v", n, targets)
	}
	assertDelivery(t, loaded, targets, staging, home, ".shared/skills",
		[]string{"one", "two"}, []string{"one", "two"})
}

// A skill name two packs ship to one shared `into` is still a fatal collision, as before.
func TestTwoPacksSharingAnIntoStillRefuseASkillNameCollision(t *testing.T) {
	home := packHome(t)
	parent := t.TempDir()
	a := skillsPack(t, parent, "packa", ".shared/skills", "dup")
	b := skillsPack(t, parent, "packb", ".shared/skills", "dup")
	writeUserPacks(t, home,
		`[{"source":"file://`+a+`","name":"packa"},{"source":"file://`+b+`","name":"packb"}]`)

	jailcontent.SetPackSkillDirs(nil)
	jailcontent.SetPackSkillTargets(nil)
	t.Cleanup(func() { jailcontent.SetPackSkillDirs(nil); jailcontent.SetPackSkillTargets(nil) })
	o := &Options{Workspace: t.TempDir(), Stdout: discardBuf()}
	if _, _, _, err := o.stagePacks("s4-collide"); err == nil {
		t.Fatal("two packs shipping skill `dup` to one shared destination launched; want the collision refused")
	}
}

// NO SELECTED DESTINATION LEAVES AN OMITTED `into` INERT. A content pack that addresses an agent
// nobody selected reaches nothing at either notch, and the jail stages nothing for it.
func TestOmittedIntoWithNoSelectedDestinationIsInert(t *testing.T) {
	home := packHome(t)
	parent := t.TempDir()
	content := filepath.Join(parent, "content")
	if err := os.MkdirAll(content, 0o755); err != nil {
		t.Fatal(err)
	}
	writePack(t, content, `{"name":"content","contributes":[`+
		`{"kind":"skills","from":"lonely","agents":["nobody"]}]}`)
	writeSkillTree(t, filepath.Join(content, "lonely"), "lonely")
	writeUserPacks(t, home, `[{"source":"file://`+content+`","name":"content"}]`)

	loaded, targets, staging := stageSkillTargets(t, "s4-inert")
	for _, tg := range targets {
		names, _ := stagedFor(t, targets, staging, tg.Dest)
		if hasName(names, "lonely") {
			t.Errorf("jail staged the inert skill at %s: %v", tg.Dest, names)
		}
	}
	if got := hostSourcesAt(loaded, home, ".nobody/skills"); len(got) != 0 {
		t.Errorf("host delivered an inert skill to a destination: %v", got)
	}
}

// A content pack that names an agent's destination and is listed BEFORE the agent pack must not
// hide that agent's identity or fence. The fold keeps one target for the path, and that target
// carries the agent (so the launch does not warn that the skill reaches no agent), the agent's
// Reserved children, and the owner's pack name for MCP sign-in. Pack order must not change it.
func TestSharedIntoMergesAgentIdentityWhateverTheOrder(t *testing.T) {
	content := jailcontent.SkillTarget{Staging: "content", Pack: "content", Dest: ".alpha/skills",
		ProjectDirs: []string{"proj"}}
	agent := jailcontent.SkillTarget{Staging: "alpha", Pack: "alpha", Dest: ".alpha/skills",
		Agent: "alpha", Reserved: []string{"synced"}, ReservedNotes: map[string]string{"synced": "sync root"}}
	for name, in := range map[string][]jailcontent.SkillTarget{
		"content first": {content, agent},
		"agent first":   {agent, content},
	} {
		got := oneSkillTargetPerDest(in)
		if len(got) != 1 {
			t.Fatalf("%s: %d targets, want one for the shared destination: %v", name, len(got), got)
		}
		m := got[0]
		if m.Agent != "alpha" || m.Pack != "alpha" {
			t.Errorf("%s: agent %q owner %q, want alpha/alpha", name, m.Agent, m.Pack)
		}
		if !equalNames(m.Reserved, []string{"synced"}) || m.ReservedNotes["synced"] != "sync root" {
			t.Errorf("%s: reserved %v notes %v, want the agent's fence", name, m.Reserved, m.ReservedNotes)
		}
		if !equalNames(m.ProjectDirs, []string{"proj"}) {
			t.Errorf("%s: project dirs %v, want [proj]", name, m.ProjectDirs)
		}
	}
	if agent.ReservedNotes["synced"] != "sync root" || len(agent.Reserved) != 1 {
		t.Errorf("fold mutated the agent declaration: %+v", agent)
	}
}

// The same fold through the real staging chain: a content pack naming `.alpha/skills` is listed
// first, the agent pack that owns it second, and a third pack addresses `alpha` by audience. The
// shared destination keeps the agent's identity, so the addressed skill is not reported as
// reaching no agent.
func TestContentPackListedBeforeAgentPackKeepsAgentIdentity(t *testing.T) {
	home := packHome(t)
	parent := t.TempDir()
	content := skillsPack(t, parent, "contentfirst", ".alpha/skills", "shared-one")
	agentDir := filepath.Join(parent, "alpha")
	if err := os.MkdirAll(agentDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writePack(t, agentDir, `{"name":"alpha","contributes":[`+
		`{"kind":"skills","into":".alpha/skills","agent":"alpha","reserved":["synced"]}]}`)
	addressed := filepath.Join(parent, "addressed")
	if err := os.MkdirAll(addressed, 0o755); err != nil {
		t.Fatal(err)
	}
	writePack(t, addressed, `{"name":"addressed","contributes":[`+
		`{"kind":"skills","from":"skills","agents":["alpha"]}]}`)
	writeSkillTree(t, filepath.Join(addressed, "skills"), "for-alpha")
	writeUserPacks(t, home,
		`[{"source":"file://`+content+`","name":"contentfirst"},`+
			`{"source":"file://`+agentDir+`","name":"alpha"},`+
			`{"source":"file://`+addressed+`","name":"addressed"}]`)

	loaded, targets, _ := stageSkillTargets(t, "s4-agent-second")
	var got []jailcontent.SkillTarget
	for _, tg := range targets {
		if tg.Dest == ".alpha/skills" {
			got = append(got, tg)
		}
	}
	if len(got) != 1 {
		t.Fatalf("%d targets for .alpha/skills, want one: %v", len(got), targets)
	}
	if got[0].Agent != "alpha" || !equalNames(got[0].Reserved, []string{"synced"}) {
		t.Errorf("target agent %q reserved %v, want alpha with [synced]", got[0].Agent, got[0].Reserved)
	}
	o := &Options{Workspace: t.TempDir(), Stdout: discardBuf(), Stderr: &strings.Builder{}}
	o.reportUnmatchedAudiences(loaded)
	if out := o.Stderr.(*strings.Builder).String(); strings.Contains(out, "delivers it to no agent") {
		t.Errorf("addressed skill reported as reaching no agent:\n%s", out)
	}
}
