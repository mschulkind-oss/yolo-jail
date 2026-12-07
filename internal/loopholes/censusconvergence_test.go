package loopholes

// censusconvergence_test.go is the STRUCTURAL half of
// docs/reference/loophole-system.md#selection-and-discovery's requirement: the pack-aware, lock-gated loophole set is ONE constructed value,
// "not seven independent DiscoverOptions assemblies. Assert the convergence in a test."
//
// The behavioural half is convergence_test.go — that a pack module is discovered, gated and
// visible from every surface. This half is the one that keeps it true: a new consumer added
// next month reaches for `loopholes.Discover(loopholes.DiscoverOptions{IncludeBundled:
// true, LoopholesConfig: …})`, because that literal is what all six call sites looked like,
// and it would silently see NO pack loopholes while every other surface sees them. Six
// hand-built struct literals is six chances to disagree about what this machine has, and two
// of the surfaces EXECUTE host code — so a disagreement there is not cosmetic drift, it is a
// read-only preflight running a daemon's self-check.
//
// It reads the SOURCE TREE rather than a symbol table because the property is about how
// callers are WRITTEN, which no runtime assertion can observe.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// convergenceExemptions are the files allowed to name Discover/DiscoverOptions directly,
// each with the reason. Adding a file here is a deliberate act, which is the point.
var convergenceExemptions = map[string]string{
	// The definitions themselves, and NewSet/NewHostSet — the converged constructors.
	"internal/loopholes/discover.go": "defines Discover, DiscoverOptions and the converged constructors",
	// Census site 6. It cannot use NewHostSet: config.LoopholeResolver is an interface the
	// config package owns, and the Resolver carries its own Root/IncludeBundled knobs
	// (config-dump and yolo check construct it with an explicit root). It reads the same
	// recorded PackModules(), which is where the convergence actually lands.
	"internal/loopholes/resolver.go": "config.LoopholeResolver's own knobs; reads the same PackModules()",
	// The `yolo host` launch's doorways (docs/reference/host-notch-services.md HS-D21). The host
	// notch stages no pack tree, so no SetPackModules record describes its launch, and the
	// lazy resolver answers for `packs` resolved another way than the launch's own selection
	// function. It hands NewSet the modules of the packs that selection chose, through
	// packLoopholeModules and packSupersessions — the projections stagePacks records — so the
	// set is the one a launch of those packs records, and it never writes the process-wide
	// record, which a host verb shares with every other verb and test in its process.
	"internal/cli/run/hostdoorways.go": "the host launch's own selection, projected as stagePacks records it",
	// `yolo host apply`'s notch line, for hostdoorways.go's reason: it asks PlanHostDoorways'
	// composition over the packs the apply's selection chose (HostDoorwayLoopholes), and which
	// of the user's config entries are inline loopholes over those packs (HostInlineLoopholes),
	// never through the process-wide record.
	"internal/cli/run/hostdoorwaysets.go": "the host apply's own selection, projected as hostdoorways.go projects the launch's",
	// Not loophole discovery at all: configmigrate.Discover reads the config-file include graph a
	// `yolo config migrate` converts, and the textual scan cannot tell the two names apart.
	"internal/configmigrate/apply.go": "configmigrate.Discover, the config-file include graph, not loopholes.Discover",
	// `yolo config migrate`'s proof of which loopholes run (PackSwitchActivation): it must decide
	// the pack switch per side (legacy before, TOML after) rather than from the user config on
	// disk, and it is handed the converted selection's modules, never the process-wide record.
	"internal/loopholes/packswitch.go": "the migration proof's per-side pack switch over the converted selection's modules",
	// The same configmigrate.Discover, called by a --user-layer conversion to read the user
	// config's include graph it must not overlap.
	"internal/configmigrate/graph.go": "configmigrate.Discover, the config-file include graph, not loopholes.Discover",
}

// skippedTopLevelDirs are the repo-root subtrees the walker does not read, each because it
// holds something that is not this tree's own source:
//
//	vendor, node_modules   third-party code
//	.git, dist-go, bin     metadata and build output
//	.claude                agent WORKTREES — other checkouts of THIS repo, at other commits.
//	                       Walking them reports their copies of these files as offenders,
//	                       which is both wrong (not this tree's source) and unfixable from
//	                       here; without the skip the test fails on any machine that has ever
//	                       run a worktree-isolated agent, and the failure text looks exactly
//	                       like a real convergence regression. 5+ live checkouts sit there.
//	.yolo                  the workspace's jail state, whose home overlay holds whatever the
//	                       agents working here left in their scratch space — including
//	                       whole exported copies of this repo, with the same false offenders
//	                       as .claude.
var skippedTopLevelDirs = map[string]bool{
	"vendor": true, ".git": true, "dist-go": true, "node_modules": true, "bin": true,
	".claude": true, ".yolo": true,
}

// isSkippedTopLevelDir reports whether dir is one of the skipped subtrees AT THE REPO ROOT.
//
// AT THE ROOT, compared through filepath.Rel — not by BASENAME at any depth, which is what
// this was. A basename match makes the exclusion list a set of forbidden NAMES rather than a
// set of paths, so `internal/loopholes/bin/newsurface.go` would be invisible to the gate:
// a new discovery surface in a package called `bin` (or `vendor`, or `dist-go`) silently
// escapes the convergence check that exists to catch exactly that. The names are properties
// of the repo root, so the comparison should be too.
func isSkippedTopLevelDir(root, dir string) bool {
	rel, err := filepath.Rel(root, dir)
	if err != nil {
		return false
	}
	return skippedTopLevelDirs[filepath.ToSlash(rel)]
}

// TestSkippedDirsAreTopLevelOnly is the walker's own control: the exclusion list must be a
// set of REPO-ROOT PATHS, not a set of forbidden basenames at any depth.
//
// The distinction is the whole coverage of the gate. Under a basename match a new discovery
// surface at `internal/loopholes/bin/newsurface.go` is INVISIBLE — the walker SkipDirs on the
// name `bin` wherever it appears — so the file this test exists to catch is exactly the file
// it never reads. `vendor`, `dist-go` and `node_modules` are all plausible Go package names
// too; `.claude` is the only one that is genuinely a name (and it is correctly at the root).
func TestSkippedDirsAreTopLevelOnly(t *testing.T) {
	root := repoRootDir(t)
	for name := range skippedTopLevelDirs {
		if !isSkippedTopLevelDir(root, filepath.Join(root, name)) {
			t.Errorf("%s at the repo root is not skipped, so the walker reads a subtree that is "+
				"not this tree's source", name)
		}
		nested := filepath.Join(root, "internal", "loopholes", name)
		if isSkippedTopLevelDir(root, nested) {
			t.Errorf("%s is skipped at ANY depth: a discovery surface at %s/newsurface.go would "+
				"be invisible to this gate, which is precisely the file it exists to catch",
				name, filepath.ToSlash(filepath.Join("internal", "loopholes", name)))
		}
	}
}

// TestEveryDiscoverCallSiteIsConverged walks every non-test .go file in the module and fails
// on any un-exempt file that builds its own DiscoverOptions or calls Discover directly.
func TestEveryDiscoverCallSiteIsConverged(t *testing.T) {
	root := repoRootDir(t)
	var offenders []string
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, werr error) error {
		if werr != nil {
			return nil // an unreadable subtree is not this test's business
		}
		if d.IsDir() {
			if d.Name() == ".tillr" || isSkippedTopLevelDir(root, path) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		rel, relErr := filepath.Rel(root, path)
		if relErr != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if _, exempt := convergenceExemptions[rel]; exempt {
			return nil
		}
		body, readErr := os.ReadFile(path)
		if readErr != nil {
			return nil
		}
		text := string(body)
		for _, bad := range []string{"DiscoverOptions{", "loopholes.Discover(", "= Discover("} {
			if strings.Contains(text, bad) {
				offenders = append(offenders, rel+": "+bad)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(offenders) > 0 {
		t.Errorf("these files assemble their own loophole discovery instead of going through the "+
			"ONE constructed value (loopholes.NewHostSet):\n  %s\n\n"+
			"That is the seven-surface divergence "+
			"docs/reference/loophole-system.md#selection-and-discovery exists to "+
			"close. A hand-built DiscoverOptions sees no PACK loopholes (the field defaults empty) "+
			"and no bundled ones (IncludeBundled's zero value is false), so the new surface "+
			"disagrees with every other one about what this machine has — and if it runs a "+
			"doctor_cmd, it does so with the origin gate nowhere in its call graph.\n\n"+
			"Use loopholes.NewHostSet(cfgMap(cfg, \"loopholes\")) and one of its views "+
			"(All/Enabled/Active/Lookup). If a new surface genuinely needs different inputs, add it "+
			"to convergenceExemptions WITH THE REASON.", strings.Join(offenders, "\n  "))
	}
}

// The census is SEVEN surfaces, and this counts them so the number in the docs and the
// number in the tree cannot drift apart silently. It counts the CONVERGED constructor's
// callers plus the two exempt sites plus the walker.
//
// Re-derived 2026-08-14 against HEAD (not taken from the doc):
//
//	1  internal/cli/run/prepare.go            the briefing
//	2  internal/cli/run/assemble_parts.go     brokerLoopholeActive
//	3  internal/cli/run/assemble_parts.go     loopholesRuntimeArgs (container argv)
//	4  internal/cli/run/loopholesruntime.go   startLoopholes (the host daemon spawn)
//	5  internal/loopholes/loopholescmd.go     `yolo loopholes list` / `status`
//	6  internal/loopholes/resolver.go         config.LoopholeResolver.Known()
//	7  internal/loopholes/discover.go         ValidateLoopholes, via internal/cli/check
func TestCensusIsSevenSurfaces(t *testing.T) {
	root := repoRootDir(t)
	// The five NewHostSet consumers (sites 1-5) plus the two that read PackModules()
	// directly (6, and 7's walker). Listed by FILE, since two sites live in one file.
	wantFiles := map[string][]string{
		"internal/cli/run/prepare.go":          {"NewHostSet("},
		"internal/cli/run/assemble_parts.go":   {"NewHostSet("},
		"internal/cli/run/loopholesruntime.go": {"NewHostSet("},
		"internal/loopholes/loopholescmd.go":   {"NewHostSet("},
		"internal/loopholes/resolver.go":       {"PackModules()"},
		"internal/loopholes/discover.go":       {"PackModules()"},
	}
	for rel, wants := range wantFiles {
		body, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			t.Errorf("%s: %v — a census surface moved or was deleted; re-derive the census and "+
				"update this test and §5.1 together", rel, err)
			continue
		}
		for _, want := range wants {
			if !strings.Contains(string(body), want) {
				t.Errorf("%s no longer contains %q — it was one of the seven loophole discovery "+
					"surfaces, and a surface that stops reading the converged set silently stops "+
					"seeing pack loopholes", rel, want)
			}
		}
	}
	// assemble_parts.go carries TWO of the seven (brokerLoopholeActive and
	// loopholesRuntimeArgs), which is why the file count is six and the census is seven.
	body, err := os.ReadFile(filepath.Join(root, "internal/cli/run/assemble_parts.go"))
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(body), "NewHostSet("); n != 2 {
		t.Errorf("assemble_parts.go calls NewHostSet %d times, want 2 (brokerLoopholeActive and "+
			"loopholesRuntimeArgs are two distinct census surfaces in one file — that is why the "+
			"census is SEVEN over six files plus the walker)", n)
	}
}

// The mechanics fact reader is a separate prepare consumer, not another one of the seven
// host-discovery surfaces. Its explicit staged pack set must still share the constructor with
// NewHostSet, while the historical briefing consumer remains on NewHostSet.
func TestMechanicsPrepareUsesTheConvergedSelectedPackConstructor(t *testing.T) {
	root := repoRootDir(t)
	prepare, err := os.ReadFile(filepath.Join(root, "internal/cli/run/prepare.go"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(prepare), `loopholes.NewSelectedSet(cfg, packLoopholeModules(packs), packSupersessions(packs))`) {
		t.Error("mechanics switch facts must discover over the staged packs and their supersessions")
	}
	if !strings.Contains(string(prepare), "loopholes.NewHostSet(loopholesCfg).Honored()") {
		t.Error("the briefing's historical NewHostSet consumer must remain converged")
	}
	discover, err := os.ReadFile(filepath.Join(root, "internal/loopholes/discover.go"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(discover), "return NewSelectedSet(loopholesConfig, PackModules(), PackSupersessions())") {
		t.Error("NewHostSet must delegate through the same selected-input constructor")
	}
}
