package packload

// forkrewrite_test.go pins ApplyForks, the rewrite that gives a fork's base its delivery
// (docs/reference/forked-programs-as-packs.md FP-D5, FP-D6), and the closure's join of a shipped base.

import (
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
)

// richBase is a base pack whose program sets every field FP-D6 names, so the rewrite's keep and
// replace lists can each be checked against a value that was there.
func richBase(t *testing.T) *Pack {
	t.Helper()
	return claimPack(t, "pi", packdecl.Contribution{
		Kind: packdecl.KindProgram, Bin: "pi", Via: "npm", Package: "@earendil/pi-coding-agent@1.2.3",
		Flags: []string{"--omit=dev"}, Update: []string{"update", "--self"},
		InstallerEnv: map[string]string{"PREFIX": "~/.local"},
		InstallHints: map[string]string{"brew": "pi"}, Platforms: []string{"linux", "darwin"},
		ModelCatalog: []string{"dist/models.json"}, NodeFloor: "22.19",
		Refresh:                  &packdecl.Refresh{Argv: []string{"update", "--extensions"}, Lock: ".s/.yolo-update.lock"},
		Protocols:                []string{"openai"},
		ProviderSets:             true,
		PlatformSwitches:         []packdecl.PlatformSwitch{{Platform: "aws-bedrock", Surface: "pi/settings", Pointer: "/x"}},
		Capabilities:             []string{"web_search"},
		UnlistedBackgroundModels: true,
		ExactMenuRefuses:         &packdecl.ExactMenuRefusal{Providers: []string{"openai-codex"}},
		AgentFiles:               map[string]string{"PI_PROVIDERS": "providers.json"},
		NeedsModelList:           []string{"aws-bedrock"},
	}, packdecl.Contribution{Kind: packdecl.KindProgram, Bin: "other", Via: "npm", Package: "other"})
}

// TestTheForkRewriteKeepsAndReplacesExactlyFPD6sFields.
func TestTheForkRewriteKeepsAndReplacesExactlyFPD6sFields(t *testing.T) {
	base := richBase(t)
	fork := claimPack(t, "pi-matt", forkContribution("pi", "pi"))
	got, err := ApplyForks([]*Pack{base, fork})
	if err != nil {
		t.Fatal(err)
	}
	if got[1] != fork {
		t.Error("the fork pack itself must come back unchanged")
	}
	prog := got[0].Decl.Contributes[0]
	// REPLACED: the delivery fields are the fork's, so absent unless it sets them.
	if prog.Via != packdecl.ViaSource || prog.Package != "" || prog.URL != "" || prog.Flags != nil ||
		prog.Update != nil || prog.VersionsDir != "" || prog.InstallerEnv != nil || prog.InstallHints != nil ||
		prog.Platforms != nil || prog.ModelCatalog != nil {
		t.Errorf("a delivery field survived from the base: %+v", prog)
	}
	if prog.Source != fork.Decl.Contributes[0].Source || prog.Build != "make install" ||
		strings.Join(prog.Produces, ",") != ".local/bin/pi" || prog.ForkedBy != "pi-matt" || prog.ForkOf != "" {
		t.Errorf("the fork's delivery did not land on the base's program: %+v", prog)
	}
	// KEPT: what the program does once it is there.
	if prog.Refresh == nil || strings.Join(prog.Protocols, ",") != "openai" || !prog.ProviderSets ||
		len(prog.PlatformSwitches) != 1 || strings.Join(prog.Capabilities, ",") != "web_search" ||
		!prog.UnlistedBackgroundModels || prog.ExactMenuRefuses == nil ||
		strings.Join(prog.ExactMenuRefuses.Providers, ",") != "openai-codex" || prog.NodeFloor != "22.19" ||
		prog.AgentFiles["PI_PROVIDERS"] != "providers.json" ||
		strings.Join(prog.NeedsModelList, ",") != "aws-bedrock" {
		t.Errorf("a field the base keeps was dropped: %+v", prog)
	}
	// The base's OTHER program is not the fork's.
	if other := got[0].Decl.Contributes[1]; other.Via != "npm" || other.Package != "other" {
		t.Errorf("the rewrite touched a program the fork does not fork: %+v", other)
	}
	// One program per bin, as every reader of programs sees it.
	ins := got[0].Decl.InstallContributions()
	if len(ins) != 2 || ins[0].Kind != packdecl.InstallKindSource || ins[0].ForkedBy != "pi-matt" {
		t.Errorf("the base's installs after the rewrite: %+v", ins)
	}
	// A fork's own node_floor and platforms are its to set.
	withFloor := forkContribution("pi", "pi")
	withFloor.NodeFloor, withFloor.Platforms = "24", []string{"linux"}
	got, err = ApplyForks([]*Pack{richBase(t), claimPack(t, "pi-matt", withFloor)})
	if err != nil {
		t.Fatal(err)
	}
	if p := got[0].Decl.Contributes[0]; p.NodeFloor != "24" || strings.Join(p.Platforms, ",") != "linux" {
		t.Errorf("the fork's node_floor/platforms did not replace the base's: %+v", p)
	}
}

// TestTheForkRewriteLeavesTheInputUntouched: an embedded pack is one shared value per process, so
// the rewrite must copy — a verb that selects twice must not see the fork after the config
// dropped it.
func TestTheForkRewriteLeavesTheInputUntouched(t *testing.T) {
	base := richBase(t)
	before := base.Decl.Contributes[0]
	if _, err := ApplyForks([]*Pack{base, claimPack(t, "pi-matt", forkContribution("pi", "pi"))}); err != nil {
		t.Fatal(err)
	}
	if after := base.Decl.Contributes[0]; after.Via != before.Via || after.Package != before.Package ||
		after.ForkedBy != "" {
		t.Errorf("ApplyForks rewrote its input's program: %+v", after)
	}
	if got, err := ApplyForks([]*Pack{base}); err != nil || got[0] != base {
		t.Errorf("a selection with no fork must come back as it went in: %v %v", got, err)
	}
}

// TestTheEmbeddedBaseIsUntouchedAfterAForkSelection is the trap the plan names, measured on the
// real shared value: packload.Embedded()'s pi after a selection that forked it.
func TestTheEmbeddedBaseIsUntouchedAfterAForkSelection(t *testing.T) {
	// A materialization of this test's own, never the developer's home.
	t.Cleanup(OverrideEmbeddedCacheDir(t.TempDir()))
	var pi *Pack
	for _, p := range Embedded() {
		if p.Name == "pi" {
			pi = p
		}
	}
	if pi == nil {
		t.Fatal("no embedded pi pack in this build — the fixture this trap is about")
	}
	fork := claimPack(t, "pi-matt", forkContribution("pi", "pi"))
	got, err := ApplyForks([]*Pack{pi, fork})
	if err != nil {
		t.Fatal(err)
	}
	if got[0] == pi {
		t.Fatal("the rewrite returned the shared embedded pack itself")
	}
	for _, in := range pi.Decl.InstallContributions() {
		if in.Bin == "pi" && in.Kind == packdecl.InstallKindSource {
			t.Fatal("the embedded pi pack carries the fork's delivery after one selection")
		}
	}
	for _, in := range got[0].Decl.InstallContributions() {
		if in.Bin == "pi" && in.Kind != packdecl.InstallKindSource {
			t.Fatalf("the rewritten pi's program is %q, not the fork's", in.Kind)
		}
	}
}

// TestTheForkRewritesRefusals: FP-D5's four refusals, each naming what to fix.
func TestTheForkRewritesRefusals(t *testing.T) {
	base := func() *Pack {
		return claimPack(t, "pi", packdecl.Contribution{Kind: packdecl.KindProgram, Bin: "pi", Via: "npm", Package: "pi"})
	}
	cases := []struct {
		name  string
		packs func() []*Pack
		want  string
	}{
		{"no base", func() []*Pack { return []*Pack{claimPack(t, "pi-matt", forkContribution("pi", "pi"))} },
			"pi is not in this selection"},
		{"no such program", func() []*Pack {
			return []*Pack{base(), claimPack(t, "pi-matt", forkContribution("omp", "pi"))}
		}, `pi declares no program "omp"`},
		{"two forks of one program", func() []*Pack {
			return []*Pack{base(), claimPack(t, "fork-a", forkContribution("pi", "pi")),
				claimPack(t, "fork-b", forkContribution("pi", "pi"))}
		}, "both fork pack pi's"},
		{"a pack forking itself", func() []*Pack {
			return []*Pack{claimPack(t, "pi", forkContribution("pi", "pi"))}
		}, "forks itself"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ApplyForks(tc.packs())
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want one naming %q", err, tc.want)
			}
			if got != nil {
				t.Errorf("a refused rewrite returned packs: %v", got)
			}
		})
	}
}

// TestAForkBringsAShippedBase: the fork's base joins the closure the way an unconditional need
// does, with its own cause line — and a base yolo does not ship does not join (ApplyForks then
// names the fix).
func TestAForkBringsAShippedBase(t *testing.T) {
	pi := binPack("pi", "pi")
	fork := claimPack(t, "pi-matt", forkContribution("pi", "pi"))
	added, causes, err := ResolveNeeds([]*Pack{fork}, needsUniverse(pi))
	if err != nil {
		t.Fatal(err)
	}
	if addedNames(added) != "pi" || strings.Join(causes, "|") != "+ pi (forked by pi-matt)" {
		t.Errorf("added %q with causes %q, want pi forked by pi-matt", addedNames(added), causes)
	}
	// Already selected: a join, never a second copy.
	if added, _, _ := ResolveNeeds([]*Pack{pi, fork}, needsUniverse(pi)); len(added) != 0 {
		t.Errorf("a selected base was added again: %q", addedNames(added))
	}
	// Not shipped: nothing joins, and the rewrite is what refuses.
	if added, _, err := ResolveNeeds([]*Pack{fork}, needsUniverse()); err != nil || len(added) != 0 {
		t.Errorf("an unshipped base: added %q, err %v; want nothing and no refusal here", addedNames(added), err)
	}
}

// TestAConfiguredBaseSharingAShippedNameKeepsTheShippedOneOut: `fork_of = "pi"` names a selected
// configured `yolo-packs/pi` by its own word, the way ApplyForks matches a base (resolveForkBase).
// The closure must treat that base as present: adding yolo's shipped `pi` as well would give the
// launch two `pi` programs and rebase the fork onto the shipped one, whose exact Name wins the
// match, instead of the base the user selected. Red if ResolveNeeds looks the base up by Name only.
func TestAConfiguredBaseSharingAShippedNameKeepsTheShippedOneOut(t *testing.T) {
	shipped := binPack("pi", "pi")
	configured := claimPack(t, "yolo-packs/pi", packdecl.Contribution{Kind: packdecl.KindProgram, Bin: "pi", Via: "npm", Package: "pi"})
	fork := claimPack(t, "pi-matt", forkContribution("pi", "pi"))
	selected := []*Pack{configured, fork}
	added, causes, err := ResolveNeeds(selected, needsUniverse(shipped))
	if err != nil {
		t.Fatal(err)
	}
	if len(added) != 0 || len(causes) != 0 {
		t.Fatalf("the closure added %q (causes %q) though the selected yolo-packs/pi is the fork's base",
			addedNames(added), causes)
	}
	got, err := ApplyForks(append(selected, added...))
	if err != nil {
		t.Fatalf("the fork rewrite refused the selection: %v", err)
	}
	if got[0] == configured || got[0].Name != "yolo-packs/pi" {
		t.Fatalf("the fork did not rewrite the configured base: got[0] = %s (unchanged: %v)", got[0].Name, got[0] == configured)
	}
	for _, in := range got[0].Decl.InstallContributions() {
		if in.Bin == "pi" && in.Kind != packdecl.InstallKindSource {
			t.Errorf("the configured base's pi is %q, not the fork's", in.Kind)
		}
	}
}

// TestAForkOfABaseNeitherSelectedNorShippedStillNamesTheFix: the shared base match changes only
// what counts as present; a base no selected pack and no shipped pack answers adds nothing, and
// ApplyForks still refuses naming `yolo pack add <source>/<base>` and `yolo pack remove`.
func TestAForkOfABaseNeitherSelectedNorShippedStillNamesTheFix(t *testing.T) {
	fork := claimPack(t, "pi-matt", forkContribution("pi", "pi"))
	other := claimPack(t, "yolo-packs/pix", packdecl.Contribution{Kind: packdecl.KindProgram, Bin: "pix", Via: "npm", Package: "pix"})
	selected := []*Pack{other, fork}
	added, _, err := ResolveNeeds(selected, needsUniverse(binPack("claude", "claude")))
	if err != nil || len(added) != 0 {
		t.Fatalf("added %q, err %v; want nothing and no refusal from the closure", addedNames(added), err)
	}
	_, err = ApplyForks(selected)
	for _, want := range []string{"pi is not in this selection", "yolo pack add <source>/pi", "yolo pack remove pi-matt"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v, want one naming %q", err, want)
		}
	}
}

// The check fact belongs to the base manifest, not the contribution whose delivery is
// rewritten. Drive ApplyForks so the accessor is tested on the actual selected copy.
func TestTheForkRewriteKeepsTheBaseModelListCheck(t *testing.T) {
	base := richBase(t)
	check := &packdecl.ModelListCheck{Rules: []packdecl.ModelListCheckRule{{Platform: "test-platform", Makers: []string{"maker"}}}}
	base.Decl.ModelListChecks = map[string]*packdecl.ModelListCheck{"pi": check}
	fork := claimPack(t, "pi-matt", forkContribution("pi", "pi"))
	got, err := ApplyForks([]*Pack{base, fork})
	if err != nil {
		t.Fatal(err)
	}
	if selected, ok := got[0].Decl.ProgramModelListCheck("pi"); !ok || selected != check {
		t.Fatalf("fork rewrite lost the base's check fact: (%+v, %t)", selected, ok)
	}
	if original, ok := base.Decl.ProgramModelListCheck("pi"); !ok || original != check || base.Decl.Contributes[0].ForkedBy != "" {
		t.Fatal("fork rewrite mutated the original base")
	}
	if fact, ok := got[1].Decl.ProgramModelListCheck("pi"); ok || fact != nil {
		t.Fatal("the fork claimed the base's check metadata")
	}
}

// A FORK'S launch_computed (docs/reference/pack-system.md#LC-D1) is merged into its base's for the
// forked bin: the fork's entry replaces the base's for a key both declare, its other keys follow,
// each names the fork pack, and the base pack the caller passed in is never written. A fork entry
// the base's launch selection could not hand refuses the selection, naming the fork pack.
func TestTheForkRewriteMergesTheForksComputedFlags(t *testing.T) {
	ls := &packdecl.LaunchSelection{Surface: ".pi/s.json",
		Flags: []packdecl.LaunchSelectionFlag{{Key: "defaultModel", Argv: []string{"--model", "{value}"}}}}
	base := claimPack(t, "pi", packdecl.Contribution{Kind: packdecl.KindProgram, Bin: "pi", Via: "npm",
		Package: "pi", LaunchSelection: ls})
	base.Decl.LaunchComputedByBin = map[string][]packdecl.LaunchComputedFlag{"pi": {
		{Key: "a", Argv: []string{"--a", "{value}"}}, {Key: "b", Argv: []string{"--b", "{value}"}}}}
	fork := claimPack(t, "pi-fork", forkContribution("pi", "pi"))
	fork.Decl.LaunchComputedByBin = map[string][]packdecl.LaunchComputedFlag{"pi": {
		{Key: "b", Argv: []string{"--b-patched", "{value}"}}, {Key: "c", Argv: []string{"--c", "{value}"}}}}
	got, err := ApplyForks([]*Pack{base, fork})
	if err != nil {
		t.Fatal(err)
	}
	installs := got[0].Decl.InstallContributions()
	if len(installs) != 1 || installs[0].LaunchSelection == nil {
		t.Fatalf("the rewritten base installs %+v", installs)
	}
	var words, by []string
	for _, f := range installs[0].LaunchSelection.Computed {
		words, by = append(words, f.Word()), append(by, f.ForkedBy)
	}
	if strings.Join(words, ",") != "--a,--b-patched,--c" || strings.Join(by, ",") != ",pi-fork,pi-fork" {
		t.Errorf("the forked program hands %q from %q, want --a (base), --b-patched and --c (fork)", words, by)
	}
	if b := base.Decl.LaunchComputedByBin["pi"]; len(b) != 2 || b[1].Word() != "--b" || b[1].ForkedBy != "" {
		t.Errorf("the caller's base pack was written: %+v", b)
	}
	if own := base.Decl.InstallContributions()[0].LaunchSelection.Computed; len(own) != 2 {
		t.Errorf("the unforked base hands %+v, want its own two", own)
	}

	fork.Decl.LaunchComputedByBin["pi"] = []packdecl.LaunchComputedFlag{{Key: "defaultModel", Argv: []string{"--m", "{value}"}}}
	if _, err := ApplyForks([]*Pack{base, fork}); err == nil || !strings.Contains(err.Error(), "pack pi-fork: launch_computed") ||
		!strings.Contains(err.Error(), "hand already") {
		t.Errorf("a fork's selection key was not refused: %v", err)
	}
}

// TestForksResolvesNodeFloorFromForkOrBase pins FP-D10/FP-D26 on packload.Forks: a fork's own
// node_floor replaces its base's even when Forks runs before ApplyForks, and a fork with none
// inherits its base's.
func TestForksResolvesNodeFloorFromForkOrBase(t *testing.T) {
	base := richBase(t) // declares NodeFloor: "22.19" on bin "pi"

	inherited := Forks([]*Pack{base, claimPack(t, "pi-inherited", forkContribution("pi", "pi"))})
	if len(inherited) != 1 || inherited[0].NodeFloor != "22.19" {
		t.Fatalf("inherited Fork.NodeFloor = %+v, want 22.19 from base", inherited)
	}

	own := forkContribution("pi", "pi")
	own.NodeFloor = "25"
	overridden := Forks([]*Pack{base, claimPack(t, "pi-own", own)})
	if len(overridden) != 1 || overridden[0].NodeFloor != "25" {
		t.Fatalf("overridden Fork.NodeFloor = %+v, want 25 from fork", overridden)
	}
}
