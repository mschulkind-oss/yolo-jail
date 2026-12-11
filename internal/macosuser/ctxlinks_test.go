package macosuser

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/progress"
)

// The macos-user delivery of context mounts (docs/reference/context-mounts.md#tests-and-mac-probes),
// through the PLAN: the siting, the profile's rules in their order, the links in the context
// dir, and the DAC preflight. Every assertion here is on what the plan builder emits for a
// HostContext carrying links, never on a direct call of the renderer, so deleting a call site
// in BuildRunPlan fails a test here. What only a Mac can say — whether the kernel enforces it —
// is integration/macosuserseatbelt_test.go's and integration/macosusercontextmounts_test.go's.

const ctxWorkspace = "/Users/Shared/yolo/proj"

// roLink and rwLink are one link of each mode, sited where v1 delivers them: a read-only source
// on neutral ground outside the shared root, a read-write one under it.
var (
	roLink = ContextLink{Dest: "/ctx/lib", Source: "/Users/Shared/ci/lib", Dir: true}
	rwLink = ContextLink{Dest: "/ctx/data", Source: "/Users/Shared/yolo/datasets", RW: true, Dir: true}
	optRO  = ContextLink{Dest: "/ctx/opt/tools", Source: "/opt/tools", Dir: true}
)

func planWithLinks(t *testing.T, links ...ContextLink) RunPlan {
	t.Helper()
	return BuildRunPlan(ctxWorkspace, jsonx.NewOrderedMap(), []string{"claude"},
		[]string{"/bin/zsh", "-l"}, "/usr/local/bin/yolo", hostStaged, HomeOverlay{},
		HostContext{Links: links}, jsonx.NewOrderedMap(), nil, nil)
}

// THE SITING ADMITS WHAT v1 DELIVERS, and nothing in the plan objects to it.
func TestPlanWithDeliverableContextLinksHoldsEveryInvariant(t *testing.T) {
	plan := planWithLinks(t, roLink, rwLink, optRO)
	if probs := PlanInvariants(plan); len(probs) > 0 {
		t.Fatalf("a plan delivering three sited links violates its invariants:\n%s",
			strings.Join(probs, "\n"))
	}
	if refused := SiteContextLinks(DarwinContextSiting(), ctxWorkspace, plan.ContextLinks, nil); len(refused) > 0 {
		t.Errorf("the siting refuses sources v1 delivers: %+v", refused)
	}
}

// EVERY SITING RULE, one source at a time, each refusal naming why (SiteContextLinks' list).
func TestSiteContextLinksRefusesEachUndeliverableSource(t *testing.T) {
	for _, tc := range []struct {
		name string
		link ContextLink
		why  string
	}{
		{"outside the context dir", ContextLink{Dest: "/opt/elsewhere", Source: "/opt/x"}, "is not under /ctx"},
		{"the context dir itself", ContextLink{Dest: "/ctx", Source: "/opt/x"}, "is not under /ctx"},
		{"an unresolved spelling", ContextLink{Dest: "/ctx/x", Source: "/opt/a/../x"}, "not a resolved absolute path"},
		{"a relative source", ContextLink{Dest: "/ctx/x", Source: "opt/x"}, "not a resolved absolute path"},
		{"the root", ContextLink{Dest: "/ctx/x", Source: "/"}, "contains /Users, and with it every home"},
		{"the users root", ContextLink{Dest: "/ctx/x", Source: "/Users"}, "contains /Users"},
		{"the data volume", ContextLink{Dest: "/ctx/x", Source: "/System/Volumes/Data"}, "contains /System/Volumes/Data/Users"},
		{"a firmlink spelling", ContextLink{Dest: "/ctx/x", Source: "/System/Volumes/Data/Users/Shared/x"}, "spelled through another name for /Users"},
		{"a case spelling", ContextLink{Dest: "/ctx/x", Source: "/users/Shared/x"}, "spelled through another name for /Users"},
		{"the sandbox home", ContextLink{Dest: "/ctx/x", Source: "/Users/_yolojail/notes"}, "the yolo account's own home"},
		{"a real home", ContextLink{Dest: "/ctx/x", Source: "/Users/matt/code/lib"}, "inside the home folder /Users/matt"},
		{"a privacy-guarded dir", ContextLink{Dest: "/ctx/x", Source: "/Users/matt/Documents/notes"}, "/Users/matt/Documents, which macOS's privacy controls guard"},
		{"the state dir", ContextLink{Dest: "/ctx/x", Source: "/private/var/yolo-jail/ctx"}, "yolo's state directory"},
		{"an ancestor of the state dir", ContextLink{Dest: "/ctx/x", Source: "/var"}, "contains yolo's state directory /var/yolo-jail"},
		{"another volume", ContextLink{Dest: "/ctx/x", Source: "/Volumes/Backup/photos"}, "on another volume"},
		{"a read-write source off the shared root", ContextLink{Dest: "/ctx/x", Source: "/opt/scratch", RW: true}, "must sit under /Users/Shared/yolo"},
		{"a read-write source that IS the shared root", ContextLink{Dest: "/ctx/x", Source: "/Users/Shared/yolo", RW: true}, "must sit under /Users/Shared/yolo"},
		{"a source inside the workspace", ContextLink{Dest: "/ctx/x", Source: ctxWorkspace + "/vendor"}, "is inside the workspace"},
		{"a source containing the workspace", ContextLink{Dest: "/ctx/x", Source: "/Users/Shared/yolo"}, "contains the workspace"},
		{"a read-write source inside the workspace", ContextLink{Dest: "/ctx/x", Source: ctxWorkspace + "/out", RW: true}, "is inside the workspace"},
		{"a read-only source in /tmp", ContextLink{Dest: "/ctx/x", Source: "/private/tmp/x"}, "inside /private/tmp, which the sandbox may write"},
		{"a read-only source containing /dev", ContextLink{Dest: "/ctx/x", Source: "/dev"}, "is /dev, which the sandbox may write"},
		{"a read-only source that is /tmp", ContextLink{Dest: "/ctx/x", Source: "/private/tmp"}, "is /private/tmp, which the sandbox may write"},
		// /private holds /private/tmp too; the state dir inside it is named first.
		{"/private", ContextLink{Dest: "/ctx/x", Source: "/private"}, "contains yolo's state directory /private/var/yolo-jail"},
		// ANOTHER SPELLING OF ONE DIRECTORY overlaps it, because the bytes are one directory
		// whatever the profile names: the volume folds case, and the Data volume's own mount
		// point spells every firmlinked directory a second time. filepath.EvalSymlinks keeps both
		// spellings as given, so each would otherwise walk past the one-mode rules.
		{"a case spelling of the workspace", ContextLink{Dest: "/ctx/x", Source: "/Users/Shared/yolo/PROJ/vendor"}, "is inside the workspace"},
		{"a case spelling of /tmp", ContextLink{Dest: "/ctx/x", Source: "/PRIVATE/TMP/x"}, "inside /private/tmp, which the sandbox may write"},
		{"a case spelling of the state dir", ContextLink{Dest: "/ctx/x", Source: "/PRIVATE/VAR/YOLO-JAIL/ctx"}, "yolo's state directory"},
		{"a case spelling of another volume", ContextLink{Dest: "/ctx/x", Source: "/volumes/Backup/photos"}, "on another volume"},
		{"a case spelling of the boot volume", ContextLink{Dest: "/ctx/x", Source: "/Volumes/macintosh hd/opt"}, "on another volume"},
		{"a Data-volume spelling of /tmp", ContextLink{Dest: "/ctx/x", Source: "/System/Volumes/Data/private/tmp/x"}, "spelled through /System/Volumes/Data"},
		{"a Data-volume spelling of /opt", ContextLink{Dest: "/ctx/x", Source: "/System/Volumes/Data/opt/tools"}, "spell it as /opt/tools"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := SiteContextLinks(DarwinContextSiting(), ctxWorkspace, []ContextLink{tc.link}, nil)
			if len(got) != 1 {
				t.Fatalf("SiteContextLinks(%+v) refused %d, want exactly 1: %+v", tc.link, len(got), got)
			}
			if !strings.Contains(got[0].Reason, tc.why) {
				t.Errorf("the refusal says %q, want it to say %q", got[0].Reason, tc.why)
			}
		})
	}
}

// ONE PATH, ONE MODE, AND ONE NAME PER LINK: a read-only source overlapping a read-write one, two
// links at nested jail paths, and a link at a path yolo's own staging uses each refuse, once.
func TestSiteContextLinksRefusesLinksThatCollide(t *testing.T) {
	inRW := ContextLink{Dest: "/ctx/raw", Source: rwLink.Source + "/raw", Dir: true}
	nested := ContextLink{Dest: "/ctx/lib/extra", Source: "/opt/extra", Dir: true}
	for _, tc := range []struct {
		name     string
		links    []ContextLink
		occupied []string
		why      string
	}{
		{"read-only inside read-write", []ContextLink{rwLink, inRW}, nil, "the read-write source " + rwLink.Source},
		{"read-write inside read-only", []ContextLink{{Dest: "/ctx/a", Source: "/Users/Shared/yolo/a", Dir: true},
			{Dest: "/ctx/b", Source: "/Users/Shared/yolo/a/b", RW: true, Dir: true}}, nil, "contains the read-write source"},
		{"nested jail paths", []ContextLink{roLink, nested}, nil, "a link cannot hold another link"},
		{"one jail path twice", []ContextLink{roLink, {Dest: "/ctx/lib", Source: "/opt/other", Dir: true}}, nil, "is /ctx/lib"},
		{"a reserved name", []ContextLink{{Dest: "/ctx/host-user", Source: "/opt/x", Dir: true}}, ContextOccupied(nil), "yolo's own staging uses"},
		{"around a composed file", []ContextLink{{Dest: "/ctx/host-claude", Source: "/opt/x", Dir: true}},
			ContextOccupied([]string{"/ctx/host-claude/settings.json"}), "contains /ctx/host-claude/settings.json"},
		// The context dir is on the same case-folding volume, so two jail paths that differ only
		// in case are one directory entry: the second `ln -s` would fail, or, at a directory the
		// composed tree made, land INSIDE it.
		{"one jail path in two cases", []ContextLink{roLink, {Dest: "/ctx/LIB", Source: "/opt/other", Dir: true}}, nil, "is /ctx/lib"},
		{"a reserved name in another case", []ContextLink{{Dest: "/ctx/Host-User", Source: "/opt/x", Dir: true}}, ContextOccupied(nil), "yolo's own staging uses"},
		{"read-only inside read-write, spelled in another case", []ContextLink{rwLink,
			{Dest: "/ctx/raw", Source: "/Users/Shared/yolo/DATASETS/raw", Dir: true}}, nil, "the read-write source " + rwLink.Source},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := SiteContextLinks(DarwinContextSiting(), ctxWorkspace, tc.links, tc.occupied)
			if len(got) != 1 {
				t.Fatalf("refused %d, want exactly one refusal for the pair: %+v", len(got), got)
			}
			if !strings.Contains(got[0].Reason, tc.why) {
				t.Errorf("the refusal says %q, want %q", got[0].Reason, tc.why)
			}
		})
	}
}

// THE FOLD IS THE SITING'S FACT, not a constant: on a volume that compares names byte for byte,
// /PRIVATE/TMP is not /private/tmp, and a source there is no part of the writable set.
func TestSiteContextLinksFoldsCaseOnlyWhereTheVolumeDoes(t *testing.T) {
	s := DarwinContextSiting()
	s.FoldCase = false
	link := ContextLink{Dest: "/ctx/x", Source: "/PRIVATE/TMP/x", Dir: true}
	if got := SiteContextLinks(s, ctxWorkspace, []ContextLink{link}, nil); len(got) != 0 {
		t.Errorf("a case-sensitive siting refused %s as a spelling of /private/tmp: %+v", link.Source, got)
	}
	s.FoldCase = true
	if got := SiteContextLinks(s, ctxWorkspace, []ContextLink{link}, nil); len(got) != 1 {
		t.Errorf("a case-folding siting admitted %s, which is /private/tmp: %+v", link.Source, got)
	}
}

// THE PROFILE FROM THE PLAN BUILDER carries each context rule with its test id, every source
// named in the block its mode needs, in §3.4's order — judged per operation class, since
// last-match-wins is decided among the rules matching ONE operation. The profile is the
// deny-by-default one in every mode since MMP-D25, so the order is read against its
// `(deny default)` head rather than the retired allow-default profile's root denies.
func TestPlanSeatbeltCarriesTheContextRulesInOrder(t *testing.T) {
	sb := planWithLinks(t, roLink, rwLink).Seatbelt

	at := func(id string) int {
		i := strings.Index(sb, "#seatbelt-test-id:"+id+"#")
		if i < 0 {
			t.Fatalf("the plan's profile carries no #seatbelt-test-id:%s#:\n%s", id, sb)
		}
		return i
	}
	for _, c := range []struct{ id, src string }{
		{"context-read-allow", roLink.Source}, {"context-read-allow", rwLink.Source},
		{"context-write-allow", rwLink.Source}, {"context-readonly-deny", roLink.Source},
	} {
		if !strings.Contains(profileBlock(sb, c.id), `(subpath "`+c.src+`")`) {
			t.Errorf("block %s does not name %s:\n%s", c.id, c.src, profileBlock(sb, c.id))
		}
	}
	if strings.Contains(profileBlock(sb, "context-write-allow"), roLink.Source) {
		t.Errorf("a read-only source is in the write allow:\n%s", sb)
	}
	if strings.Contains(profileBlock(sb, "context-readonly-deny"), rwLink.Source) {
		t.Errorf("a read-write source is in the write deny:\n%s", sb)
	}
	// Writes: the rw allow after the default deny and the writable set, the ro deny after every
	// write allow, and nothing re-allows writes after it.
	if !(at("deny-default") < at("workspace-write-allow") && at("workspace-write-allow") < at("context-write-allow") &&
		at("context-write-allow") < at("context-readonly-deny")) {
		t.Errorf("the write rules are out of order:\n%s", sb)
	}
	if strings.Contains(sb[at("context-readonly-deny"):], "(allow file-write") {
		t.Errorf("a write allow follows the read-only context deny, so it may not win:\n%s", sb)
	}
	// Reads: the source allow after the default deny it re-opens, before every keychain deny.
	if !(at("deny-default") < at("context-read-allow") && at("context-read-allow") < at("library-keychains-deny") &&
		at("context-read-allow") < at("system-keychains-deny")) {
		t.Errorf("the read allow is not between the default deny and the keychain denies:\n%s", sb)
	}
	// The traversal the source needs, for a source under /Users/Shared/: its intermediate
	// directory as a literal, never a subpath that would re-open its siblings.
	if !strings.Contains(sb, `(literal "/Users/Shared/ci")`) {
		t.Errorf("no ancestor literal for %s:\n%s", roLink.Source, sb)
	}
	if strings.Contains(sb, `(subpath "/Users/Shared/ci")`) {
		t.Errorf("an ancestor of a source is granted as a subpath, re-opening its siblings:\n%s", sb)
	}
}

// NO CONTEXT MOUNT, NO CONTEXT RULE: the profile of a launch that delivers none carries no
// context block and no probe.
func TestAPlanWithNoContextLinksCarriesNoContextRule(t *testing.T) {
	plan := planWithLinks(t)
	if strings.Contains(plan.Seatbelt, "context-") || len(plan.ContextPreflight) != 0 {
		t.Errorf("a plan with no links carries context rules or probes")
	}
}

// THE LINKS ARE STAGED IN THE CONTEXT DIR, sealed, inside the `.new` swap — after the seal,
// so no recursive chmod ever meets a link — with the `.new` root opened to its owner alone for
// the links, each parent made, the parents sealed again and the root closed before the swap.
func TestPlanStagesEachContextLinkInsideTheSwap(t *testing.T) {
	plan := planWithLinks(t, roLink, optRO)
	tmp := plan.ContextDir + ".new"
	index := func(want ...string) int {
		for i, c := range plan.StageCommands {
			if strings.Join(c, "\x00") == strings.Join(want, "\x00") {
				return i
			}
		}
		t.Fatalf("no stage command %v in:\n%v", want, plan.StageCommands)
		return -1
	}
	sealTree := index(chmodBin, sealedBinaryMode, tmp)
	openTree := index(chmodBin, "u+w", tmp)
	mkParent := index(mkdirBin, "-p", tmp+"/opt")
	link1 := index(lnBin, "-s", roLink.Source, tmp+"/lib")
	link2 := index(lnBin, "-s", optRO.Source, tmp+"/opt/tools")
	sealParent := index(chmodBin, sealedBinaryMode, tmp+"/opt")
	closeTree := index(chmodBin, "u-w", tmp)
	swap := index(mvBin, "-f", tmp, plan.ContextDir)
	if !(sealTree < openTree && openTree < mkParent && mkParent < link1 && mkParent < link2 &&
		link1 < sealParent && link2 < sealParent && sealParent < closeTree && closeTree < swap) {
		t.Errorf("the context dir is staged out of order (seal %d, open %d, mkdir %d, links %d %d, seal parent %d, "+
			"close %d, swap %d):\n%v", sealTree, openTree, mkParent, link1, link2, sealParent, closeTree, swap,
			plan.StageCommands)
	}
}

// THE DAC PREFLIGHT asks the kernel as the yolo account, never computes from mode bits:
// read for every source, search for a directory, write for a read-write one.
func TestPlanAsksTheDACPreflightOfEverySource(t *testing.T) {
	file := ContextLink{Dest: "/ctx/notes.txt", Source: "/opt/notes.txt"}
	var got []string
	for _, p := range planWithLinks(t, roLink, rwLink, file).ContextPreflight {
		got = append(got, p.Access+" "+strings.Join(p.Argv, " "))
	}
	want := []string{
		"read /usr/bin/sudo -n --user=_yolojail /usr/bin/env /bin/test -r " + roLink.Source,
		"search /usr/bin/sudo -n --user=_yolojail /usr/bin/env /bin/test -x " + roLink.Source,
		"read /usr/bin/sudo -n --user=_yolojail /usr/bin/env /bin/test -r " + rwLink.Source,
		"search /usr/bin/sudo -n --user=_yolojail /usr/bin/env /bin/test -x " + rwLink.Source,
		"write /usr/bin/sudo -n --user=_yolojail /usr/bin/env /bin/test -w " + rwLink.Source,
		"read /usr/bin/sudo -n --user=_yolojail /usr/bin/env /bin/test -r " + file.Source,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("preflight =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// PlanInvariants REFUSES A PLAN WHOSE LINK IS NOT BACKED, each half on its own: no rule naming
// the source in the profile (the link alone must never be what grants), no link staged, no
// preflight, and a link the siting refuses.
func TestPlanInvariantsCatchAContextLinkThatIsNotBacked(t *testing.T) {
	good := planWithLinks(t, roLink, rwLink)
	for _, tc := range []struct {
		name   string
		mutate func(*RunPlan)
		says   string
	}{
		{"a profile without the context rules", func(p *RunPlan) {
			p.Seatbelt = SeatbeltProfile(p.Workspace, SandboxHome(), nil, HomeReadonly{})
		}, "has no read allow"},
		{"a read-write link with no write allow", func(p *RunPlan) {
			p.Seatbelt = SeatbeltProfileWithContext(p.Workspace, SandboxHome(), nil, HomeReadonly{},
				[]ContextLink{roLink, {Dest: rwLink.Dest, Source: rwLink.Source, Dir: true}}, nil)
		}, "allows no write"},
		{"no link staged", func(p *RunPlan) {
			var kept [][]string
			for _, c := range p.StageCommands {
				if c[0] != lnBin {
					kept = append(kept, c)
				}
			}
			p.StageCommands = kept
		}, "is not staged as a link"},
		{"no preflight", func(p *RunPlan) { p.ContextPreflight = nil }, "is not checked by the DAC preflight"},
		{"an undeliverable source", func(p *RunPlan) {
			p.ContextLinks = append(p.ContextLinks, ContextLink{Dest: "/ctx/home", Source: "/Users/matt/notes", Dir: true})
		}, "inside the home folder /Users/matt"},
		// The two cases §4 names for steps 4 and 5: a read-only source inside the writable set,
		// and a read-only source nested in a read-write one.
		{"a read-only source in the writable set", func(p *RunPlan) {
			p.ContextLinks = append(p.ContextLinks, ContextLink{Dest: "/ctx/scratch", Source: "/private/tmp/scratch", Dir: true})
		}, "inside /private/tmp, which the sandbox may write"},
		{"a read-only source inside a read-write one", func(p *RunPlan) {
			p.ContextLinks = append(p.ContextLinks, ContextLink{Dest: "/ctx/raw", Source: rwLink.Source + "/raw", Dir: true})
		}, "the read-write source " + rwLink.Source},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plan := good
			plan.StageCommands = append([][]string(nil), good.StageCommands...)
			plan.ContextLinks = append([]ContextLink(nil), good.ContextLinks...)
			tc.mutate(&plan)
			probs := strings.Join(PlanInvariants(plan), "\n")
			if !strings.Contains(probs, tc.says) {
				t.Errorf("PlanInvariants did not catch %s (want %q):\n%s", tc.name, tc.says, probs)
			}
		})
	}
}

// AND THE PLAN KNOWS WHAT ITS COMPOSED TREE HOLDS: a link at a directory the tree delivers a
// host file into would be staged INSIDE that directory (BSD `ln -s` into an existing directory),
// so PlanInvariants re-sites the links against the tree's own destinations, which the plan
// builder records from the HostContext.
func TestPlanInvariantsRefuseALinkOverTheComposedTree(t *testing.T) {
	link := ContextLink{Dest: "/ctx/host-claude", Source: "/opt/x", Dir: true}
	plan := BuildRunPlan(ctxWorkspace, jsonx.NewOrderedMap(), []string{"claude"},
		[]string{"/bin/zsh", "-l"}, "/usr/local/bin/yolo", hostStaged, HomeOverlay{},
		HostContext{Tree: "/tmp/yolo-ctx-tree", Delivered: []string{"/ctx/host-claude/settings.json"},
			Links: []ContextLink{link}}, jsonx.NewOrderedMap(), nil, nil)
	probs := strings.Join(PlanInvariants(plan), "\n")
	if want := "contains /ctx/host-claude/settings.json, which yolo's own staging uses"; !strings.Contains(probs, want) {
		t.Errorf("PlanInvariants admitted a link around a file the composed tree delivers (want %q):\n%s", want, probs)
	}
}

// THE PREFLIGHT RUNS BEFORE THE NIX BUILD and a refusal ends the launch there, naming the
// source and the account — a source the sandbox cannot reach would otherwise fail only when
// the agent opens it, after a build that can take half an hour.
func TestRunMacosUserRefusesBeforeTheBuildWhenTheSandboxCannotReachASource(t *testing.T) {
	var rec []string
	deps := mockDeps(&rec)
	var out strings.Builder
	deps.Out = &out
	built := false
	deps.MaterializeDarwin = func(string, []any, *progress.Line) (*Darwin, bool, error) {
		built = true
		return mockDarwin(), true, nil
	}
	base := deps.Run
	deps.Run = func(argv []string) int {
		if len(argv) == 7 && argv[4] == testBin && argv[6] == roLink.Source {
			base(argv)
			return 1
		}
		return base(argv)
	}
	opts := newOpts(ctxWorkspace)
	opts.HostCtx = HostContext{Links: []ContextLink{roLink, optRO}}

	if rc := RunMacosUser(deps, opts); rc != 1 {
		t.Fatalf("RunMacosUser = %d with an unreachable source, want 1\n%s", rc, out.String())
	}
	if built {
		t.Errorf("the nix build ran before the preflight refused")
	}
	for _, want := range []string{"cannot read " + roLink.Source, SandboxUser, SharedRootDefault()} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("the refusal does not say %q:\n%s", want, out.String())
		}
	}
	if strings.Contains(out.String(), "cannot search "+roLink.Source) {
		t.Errorf("a source already refused was asked again:\n%s", out.String())
	}
	// THE REMEDY MUST REACH THE PATH: a folder MOVED into the shared root keeps its own mode and
	// inherits none of the root's sharing (WorkspaceGrantedScript's measurement), so "move it
	// there" sends the reader back to this same refusal. A copy, or a clone made there, is shared.
	if !strings.Contains(out.String(), "a folder moved there is not") || strings.Contains(out.String(), "Move the folder") {
		t.Errorf("the refusal's remedy is one a moved folder does not satisfy:\n%s", out.String())
	}
	asked := strings.Join(rec, "\n")
	if !strings.Contains(asked, "run:/usr/bin/sudo -n --user=_yolojail /usr/bin/env /bin/test -r "+optRO.Source) {
		t.Errorf("the other source was not asked, so one message would not name every source to move:\n%s", asked)
	}
}

// AND A PREFLIGHT THAT PASSES costs nothing but the probes: the launch goes on to its build.
func TestRunMacosUserGoesOnWhenEverySourceIsReachable(t *testing.T) {
	var rec []string
	deps := mockDeps(&rec)
	var out strings.Builder
	deps.Out = &out
	opts := newOpts(ctxWorkspace)
	opts.HostCtx = HostContext{Links: []ContextLink{roLink}}
	RunMacosUser(deps, opts)
	asked := strings.Join(rec, "\n")
	if !strings.Contains(asked, "run:/usr/bin/sudo -n --user=_yolojail /usr/bin/env /bin/test -r "+roLink.Source) ||
		!strings.Contains(asked, "proxy:") {
		t.Errorf("a reachable source either was not asked or stopped the launch:\n%s\n%s", asked, out.String())
	}
}

// THE DRY RUN NAMES EACH LINK AT ITS STAGED PATH and prints the preflight among the privileged
// commands — never the /ctx spelling, which names nothing on macOS.
func TestPlanRenderNamesEachContextLinkAndItsPreflight(t *testing.T) {
	plan := planWithLinks(t, roLink, rwLink)
	var b strings.Builder
	PrintPlan(&b, plan, nil)
	got := b.String()
	for _, want := range []string{
		"context:     " + plan.ContextDir + "/lib → " + roLink.Source + " (read-only",
		"context:     " + plan.ContextDir + "/data → " + rwLink.Source + " (read-write",
		"/usr/bin/sudo -n --user=_yolojail /usr/bin/env /bin/test -w " + rwLink.Source,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the plan does not say %q:\n%s", want, got)
		}
	}
	var bare strings.Builder
	PrintPlan(&bare, planWithLinks(t), nil)
	if !strings.Contains(bare.String(), "context:     no context mounts") {
		t.Errorf("a plan with no context mounts does not say so:\n%s", bare.String())
	}
}

// THE DRY RUN NAMES EACH COPIED PACK FILE TOO, at its staged path with its host source and
// marked copied, so a launch whose only context mount is a copy (CX-D25) no longer prints "no
// context mounts" while its briefing lists one. Off the plan the builder makes from the host
// context, so dropping the copies on the way into RunPlan fails here as surely as dropping the
// printer's loop.
func TestPlanRenderNamesEachCopiedPackFile(t *testing.T) {
	copied := ContextLink{Dest: "/ctx/acme/notes.txt", Source: "/Users/me/notes.txt",
		Named: "~/notes.txt", Pack: "acme"}
	plan := BuildRunPlan(ctxWorkspace, jsonx.NewOrderedMap(), []string{"claude"},
		[]string{"/bin/zsh", "-l"}, "/usr/local/bin/yolo", hostStaged, HomeOverlay{},
		HostContext{Tree: "/tmp/yolo-ctx-tree", Copied: []ContextLink{copied}},
		jsonx.NewOrderedMap(), nil, nil)
	var b strings.Builder
	PrintPlan(&b, plan, nil)
	got := b.String()
	want := "context:     " + plan.ContextDir + "/acme/notes.txt ← /Users/me/notes.txt " +
		"(read-only, pack acme's `mount`; copied at launch, so a host edit arrives at the next launch)"
	if !strings.Contains(got, want) {
		t.Errorf("the plan does not name the copied pack file (want %q):\n%s", want, got)
	}
	if strings.Contains(got, "no context mounts") {
		t.Errorf("a plan that copies a pack file says it has no context mounts:\n%s", got)
	}
}

// THE STAGING COMMANDS WORK, run for real as the invoking user with the state dir redirected —
// the part an argv assertion cannot see: that the links land at their paths pointing at their
// sources, that the seal leaves the sources alone, and that a re-stage replaces the links rather
// than nesting or keeping a dropped one, the sealed tree being unsealed before it goes. The tools are the ones the plan
// pins (/bin/ln and the rest), so this runs wherever they exist.
func TestStageContextDirCommandsMakeTheLinks(t *testing.T) {
	for _, bin := range []string{lnBin, mkdirBin, chmodBin, cpBin, mvBin, rmBin} {
		if _, err := os.Stat(bin); err != nil {
			t.Skipf("%s is not here, so the staging commands cannot run: %v", bin, err)
		}
	}
	run := func(cmds [][]string) {
		t.Helper()
		for _, c := range cmds {
			// `chmod +a` is skipped on every OS: GNU chmod has no ACL spelling, and on a Mac
			// without the yolo account (any CI runner but the macos-user job's) the ACE names
			// a user that does not exist. Everything else runs as it does on a launch, and the
			// ACE is asserted by argv in TestTheStagedContextTreeIsOpenedToTheSandboxAlone.
			if len(c) > 1 && c[0] == chmodBin && c[1] == "+a" {
				continue
			}
			if out, err := exec.Command(c[0], c[1:]...).CombinedOutput(); err != nil {
				t.Fatalf("%v: %v\n%s", c, err, out)
			}
		}
	}
	sd := t.TempDir()
	unsealOnCleanup(t, sd)
	src := t.TempDir()
	if err := os.Chmod(src, 0o700); err != nil {
		t.Fatal(err)
	}
	links := []ContextLink{
		{Dest: "/ctx/lib", Source: src, Dir: true},
		{Dest: "/ctx/deep/er/tools", Source: src, Dir: true},
	}
	// With a composed tree beside the links, so the recursive seal runs too.
	tree := t.TempDir()
	if err := os.MkdirAll(filepath.Join(tree, "host-user"), 0o700); err != nil {
		t.Fatal(err)
	}
	run(StageContextDirCommands(tree, links, "proj", sd))
	dst := StagedCtxRoot("proj", sd)
	if fi, err := os.Stat(filepath.Join(dst, "host-user")); err != nil || fi.Mode().Perm()&0o005 != 0o005 {
		t.Errorf("the composed tree was not staged beside the links, opened to others: %v %v", fi, err)
	}
	// ...and its ROOT is closed to every account but its owner's and the sandbox's, and sealed:
	// a composed tree holds the user's own files (a directory host_files entry is routinely
	// ~/.aws), so the contents' a+rX must not be reachable past it.
	if fi, err := os.Stat(dst); err != nil || fi.Mode().Perm() != 0o500 {
		t.Errorf("the staged context tree's root is %v (%v), want 0500 — any local account "+
			"could read the user's host files under it, or the owner left it writable", fi.Mode().Perm(), err)
	}
	for _, rel := range []string{"lib", "deep/er/tools"} {
		target, err := os.Readlink(filepath.Join(dst, rel))
		if err != nil || target != src {
			t.Errorf("%s is not a link to %s (%q, %v)", rel, src, target, err)
		}
	}
	for _, dir := range []string{"deep", "deep/er"} {
		if fi, err := os.Stat(filepath.Join(dst, dir)); err != nil || fi.Mode().Perm() != 0o555 {
			t.Errorf("parent %s is not sealed 0555: %v %v", dir, fi, err)
		}
	}
	if fi, _ := os.Stat(src); fi.Mode().Perm() != 0o700 {
		t.Errorf("staging changed the SOURCE's mode to %v — a chmod followed a link into the user's files", fi.Mode().Perm())
	}
	// Re-stage with one link dropped: it must be gone, the other in place, nothing nested.
	run(StageContextDirCommands("", links[:1], "proj", sd))
	if _, err := os.Lstat(filepath.Join(dst, "deep")); !os.IsNotExist(err) {
		t.Errorf("a dropped link survived the re-stage: %v", err)
	}
	if target, _ := os.Readlink(filepath.Join(dst, "lib")); target != src {
		t.Errorf("the kept link is %q after a re-stage", target)
	}
	if _, err := os.Lstat(filepath.Join(dst, "proj.new")); !os.IsNotExist(err) {
		t.Errorf("the re-stage nested the new tree inside the old one")
	}
}

// A COPIED PACK FILE IS SITED BY WHERE IT LANDS, never by its source — the sandbox never opens
// the source, the bytes land in the root-owned tree — so a source in a real home is fine, and
// each destination rule refuses once.
func TestSiteContextCopiesRefusesEachDestinationThatCollides(t *testing.T) {
	copyAt := func(dest, pack string) ContextLink {
		return ContextLink{Dest: dest, Source: "/Users/matt/notes.txt", Named: "~/notes.txt", Pack: pack}
	}
	declared := ContextOccupied([]string{"/ctx/host-claude/settings.json"})
	for _, tc := range []struct {
		name   string
		copies []ContextLink
		links  []ContextLink
		why    string // "" admits every copy
	}{
		{"a home source lands fine", []ContextLink{copyAt("/ctx/acme/notes.txt", "acme")}, nil, ""},
		{"outside the context dir", []ContextLink{copyAt("/etc/notes.txt", "acme")}, nil, "is not under /ctx"},
		{"at a reserved name", []ContextLink{copyAt("/ctx/host-user/notes.txt", "acme")}, nil, "is inside /ctx/host-user, which yolo's own staging uses"},
		{"at a declared reads-host destination", []ContextLink{copyAt("/ctx/host-claude/settings.json", "acme")}, nil, "is /ctx/host-claude/settings.json"},
		{"two copies at one path", []ContextLink{copyAt("/ctx/x/n.txt", "a"), copyAt("/ctx/x/n.txt", "b")}, nil, "two copied files cannot share or nest a path"},
		{"a copy around another", []ContextLink{copyAt("/ctx/x/n.txt", "a"), copyAt("/ctx/x", "b")}, nil, "contains /ctx/x/n.txt"},
		{"inside a link", []ContextLink{copyAt("/ctx/lib/n.txt", "a")}, []ContextLink{roLink}, "is inside /ctx/lib (`mounts` of " + roLink.Source + "), where a link is staged"},
		{"in another case", []ContextLink{copyAt("/ctx/x/n.txt", "a"), copyAt("/ctx/X/N.txt", "b")}, nil, "two copied files"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := SiteContextCopies(DarwinContextSiting(), tc.copies, tc.links, declared)
			if tc.why == "" {
				if len(got) != 0 {
					t.Fatalf("refused %+v", got)
				}
				return
			}
			if len(got) != 1 {
				t.Fatalf("refused %d, want exactly one refusal: %+v", len(got), got)
			}
			if !strings.Contains(got[0].Reason, tc.why) {
				t.Errorf("the refusal says %q, want %q", got[0].Reason, tc.why)
			}
		})
	}
}

// AND THE PLAN KNOWS WHERE THE COPIES LANDED: PlanInvariants re-sites the links against
// HostContext.Copied too, so a caller handing the plan builder a link at, inside or around a
// copied pack file is caught there, as a link around a delivered host file is.
func TestPlanInvariantsRefuseALinkAroundACopiedPackFile(t *testing.T) {
	for _, dest := range []string{"/ctx/acme", "/ctx/acme/notes.txt"} {
		link := ContextLink{Dest: dest, Source: "/opt/x", Dir: true}
		plan := BuildRunPlan(ctxWorkspace, jsonx.NewOrderedMap(), []string{"claude"},
			[]string{"/bin/zsh", "-l"}, "/usr/local/bin/yolo", hostStaged, HomeOverlay{},
			HostContext{Tree: "/tmp/yolo-ctx-tree", Copied: []ContextLink{{Dest: "/ctx/acme/notes.txt",
				Source: "/Users/me/notes.txt", Pack: "acme"}},
				Links: []ContextLink{link}}, jsonx.NewOrderedMap(), nil, nil)
		probs := strings.Join(PlanInvariants(plan), "\n")
		if want := "/ctx/acme/notes.txt, which yolo's own staging uses"; !strings.Contains(probs, want) {
			t.Errorf("PlanInvariants admitted a link at %s over a copied pack file (want %q):\n%s", dest, want, probs)
		}
	}
}
