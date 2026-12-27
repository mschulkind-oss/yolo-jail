package cli

// describe.go is `yolo describe` and `yolo apply` — the two new verbs of the
// environment-manager framing (env-manager plan Phase 3, design §3.1/§3.2).
//
//	describe   print the resolved environment description (human, --json, --hash)
//	apply      make the environment match its description (jail-first)
//
// describe is the reproducibility claim made checkable: the description is a thing you
// can hold. --json is the canonical computed config (the same bytes `config dump`
// prints and the startup diff validates); --hash is a cache key / CI pin over it. The
// --hash caveat (§3.2): a hash over an UNSEALED environment moves for reasons the user
// cannot enumerate, so it is printed MARKED until sealing (Phase 5) makes it authoritative.

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/capture"
	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/darwinpkg"
	"github.com/mschulkind-oss/yolo-jail/internal/jailcontent"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
	"github.com/mschulkind-oss/yolo-jail/internal/patchrecovery"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/render"
	"github.com/mschulkind-oss/yolo-jail/internal/richtext"
	"github.com/mschulkind-oss/yolo-jail/internal/setup"
)

func runDescribe(args []string) int {
	return describeMain(args[1:], os.Stdout, os.Stderr, colorForWriter(os.Stdout))
}

func describeMain(args []string, out, errw io.Writer, color bool) int {
	var asJSON, asHash, asExposure bool
	var setupName string
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case isHelpToken(a):
			io.WriteString(out, describeUsage+"\n")
			return 0
		case a == "--json":
			asJSON = true
		case a == "--hash":
			asHash = true
		case a == "--exposure":
			asExposure = true
		case a == "--setup" || hasPrefix(a, "--setup="):
			fl, _ := readValueFlag(args, i, "--setup")
			if fl.err != nil {
				fmt.Fprintf(errw, "yolo describe: %v (a setup's name; `yolo setup list` names them)\n", fl.err)
				return 2
			}
			setupName, i = fl.value, fl.last
		default:
			fmt.Fprintf(errw, "yolo describe: unexpected argument %q\n\n%s\n", a, describeUsage)
			return 2
		}
	}
	cfg, err := config.LoadConfig("", false, func(string) {})
	if err != nil {
		fmt.Fprintf(errw, "yolo describe: %v\n", err)
		return 1
	}
	canonical, err := config.SnapshotJSON(cfg)
	if err != nil {
		fmt.Fprintf(errw, "yolo describe: %v\n", err)
		return 1
	}
	// THE SETUP a launch from here would select (config.SelectSetup, the one selection every
	// verb shares): --setup, then YOLO_SETUP, then the user's `setup`, then the OS default. Its
	// warnings (an inherited YOLO_SETUP ignored, a removed YOLO_RUNTIME or key) go to stderr in
	// every output mode, as a launch prints them. A refused --setup is misuse, exit 2, as apply
	// treats it; a refusal the environment or config makes is reported below, and describe goes on.
	choice, serr := selectedSetupFlag(cfg, setupName)
	for _, w := range choice.Warnings {
		fmt.Fprintln(errw, w)
	}
	if serr != nil && setupName != "" {
		fmt.Fprintf(errw, "yolo describe: %v\n", serr)
		return 2
	}

	if asJSON {
		// The canonical computed config — supersedes `config dump` (same bytes).
		// Without a private inline value (docs/reference/providers.md#the-two-env-sets-public-and-private): the hash below still covers it.
		redacted := config.RedactPrivateEnvValues(cfg)
		if builds := collectCaptureBuildStatuses(); len(builds) > 0 {
			redacted = withCaptureBuildsJSON(redacted, builds)
		}
		shown, serr := config.SnapshotJSON(redacted)
		if serr != nil {
			fmt.Fprintf(errw, "yolo describe: %v\n", serr)
			return 1
		}
		fmt.Fprintln(out, shown)
		return 0
	}
	if asHash {
		sum := sha256.Sum256([]byte(canonical))
		// MARKED, not bare: until `apply --sealed` (Phase 5) proves the environment was
		// assembled only from declared inputs, this hash can move for reasons the user
		// cannot enumerate — so it is not yet an authoritative "same env" pin (§3.2).
		fmt.Fprintf(out, "sha256:%s  (UNSEALED — not authoritative until `apply --sealed`; see `yolo apply --help`)\n",
			hex.EncodeToString(sum[:]))
		return 0
	}

	// Human summary. Deliberately compact — the machine-readable answer is --json.
	pr := richtext.Printer{W: out, Color: color}
	// The notch and mechanism below are the selected setup's: --setup, YOLO_SETUP and the
	// user's `setup` move describe as they move the launch. A selection the launch would refuse
	// is printed with its refusal, which names the next step, and describe goes on at the jail
	// notch.
	notch := render.KindJail
	// A SETUP THIS OS CANNOT RUN (a Seatbelt or Apple Container setup on Linux, a Landlock one on
	// a Mac) is one the launch refuses at its setup gate (setup.Buildable, here with no binary
	// probe, so describe stays instant). describe still answers for that setup, says it cannot
	// run here and names this OS's setup as the refusal does; nothing here would materialize its
	// package profile, so the packages line never promises a run.
	var unrunnable string
	var setupLine string
	if serr != nil {
		setupLine = fmt.Sprintf("[red]none[/red] — a launch from here refuses: %s", richtext.Escape(serr.Error()))
	} else {
		notch = render.KindForSetup(choice.Setup.Kind())
		if berr := setup.Buildable(choice.Setup, platformGOOS(), nil); berr != nil {
			unrunnable = fmt.Sprintf("setup %s cannot run on %s", choice.Setup.Name, platformOSName())
			setupLine = fmt.Sprintf("[cyan]%s[/cyan] [dim](from %s)[/dim] — [red]cannot run on %s[/red]: %s",
				choice.Setup.Name, richtext.Escape(choice.From()), platformOSName(), richtext.Escape(berr.Error()))
		} else {
			setupLine = fmt.Sprintf("[cyan]%s[/cyan] [dim](from %s)[/dim]", choice.Setup.Name, richtext.Escape(choice.From()))
		}
	}
	packs, perr := config.LoadPacks(nil)
	if asExposure {
		ws, ok := resolveWorkspaceRoot()
		if !ok {
			if wd, err := os.Getwd(); err == nil {
				ws = wd
			}
		}
		printDescribeExposure(pr, ws, cfg, notch, setupLine, packs)
		return 0
	}
	pr.Printf("[bold]setup[/bold]        %s", setupLine)
	pr.Printf("[bold]environment[/bold]  confinement [cyan]%s[/cyan]", notch)
	// jailcontent.ConfinementProfile, which is ALSO what the agent's briefing header
	// reads (OQ-DP2, docs/reference/declaration-parity.md §2.3). This was `confinementProfile`,
	// a private twin of the briefing's own lookup, and the two disagreed: describe honored
	// render.ProfileFor's instruction to source a printed vector from the backend that knows
	// the platform and the briefing did not, so the human and the agent were told different
	// things about one boundary. One function is the fix; it lives in jailcontent because
	// internal/render cannot host it (a render Target carries neither platform nor mechanism).
	prof := jailcontent.ConfinementProfile(notch, resolvedMechanism(cfg), paths.IsMacOS)
	printConfinementVector(pr, prof)
	pr.Printf("[bold]network[/bold]      %s", richtext.Escape(describeNetworkSummary(cfg, notch)))
	// Reports what THIS machine would get, so it filters on the running platform —
	// a linux-only package listed on a Mac would be a description of someone else's
	// jail.
	packages := config.EffectivePackages(cfg, runtime.GOOS)
	if unrunnable != "" && len(packages) > 0 && !prof.Has(render.PrimBakedImage) {
		pr.Printf("[bold]packages[/bold]     %d declared [dim](inert here, because %s, so no launch here "+
			"builds a nix profile)[/dim]", len(packages), unrunnable)
	} else {
		printPackageProfile(pr, notch, prof, packages,
			darwinpkg.ProfileRootLink(paths.Home()),
			packagesMaterializeAt(notch, resolvedMechanism(cfg)))
	}
	if perr == nil && len(packs) > 0 {
		names := make([]string, 0, len(packs))
		for _, p := range packs {
			names = append(names, p.Name)
		}
		pr.Printf("[bold]packs[/bold]        %s", joinComma(names))
		if rh := declaredReadsHostSurfaces(packs); len(rh) > 0 {
			parts := make([]string, 0, len(rh))
			for _, d := range rh {
				parts = append(parts, fmt.Sprintf("%s (%s)", d.Surface, d.Path))
			}
			pr.Printf("[bold]host reads[/bold]   %s [dim](files that packs read from your machine)[/dim]", richtext.Escape(joinComma(parts)))
		}
	} else {
		pr.Printf("[bold]packs[/bold]        [dim](none configured)[/dim]")
	}
	if builds := collectCaptureBuildStatuses(); len(builds) > 0 {
		printDescribeCaptureBuilds(pr, builds)
	}
	sum := sha256.Sum256([]byte(canonical))
	pr.Printf("[bold]description[/bold]  sha256:%s [dim](unsealed — `describe --hash` for the pin, `describe --json` for the full config)[/dim]",
		hex.EncodeToString(sum[:])[:16])
	return 0
}

// platformOSName is the human name of the OS the read-only verbs answer for (platformGOOS).
func platformOSName() string {
	if paths.IsMacOS {
		return "macOS"
	}
	return "Linux"
}

// confinementLabelPad aligns the primitive/autonomy detail column under the value column
// of describe's own `label  value` lines, so a multi-primitive vector reads as one block
// rather than as three unrelated lines.
const confinementLabelPad = "               "

// The print order and the per-primitive prose both come from internal/render
// (render.PrimitiveOrder / render.PrimitiveDoes) rather than living here, because this is no
// longer the only surface that renders the vector for a human: the per-notch briefing header
// describes the same primitives to an AGENT (C2, internal/jailcontent/briefing.go). Two wordings
// for one primitive drift, and a reader who hits the disagreement cannot tell which is
// current — so the table sits in the package that defines Primitive, with both consumers
// reading it.

// printConfinementVector prints the resolved notch's COMPOSED PRIMITIVES plus the one
// policy bit, which is what internal/render/confinement.go's own comment says describe is
// for ("an implementation fact that `describe` can print"; plan §6c step 2). Two lines'
// worth of output answering two questions nothing else answers:
//
//   - "what does this notch actually give me?" — the primitive vector, in prose. A preset
//     that composes NOTHING (host) prints as such, so it reads as the weakest rather than
//     as just another name on the dial.
//   - "will my packs render their jail-bypass keys here?" — AgentAutonomy. The most
//     consequential thing a user can know about their notch, and invisible everywhere else:
//     it decides posture inside a pack's config surfaces, never as a line of its own.
//
// Printing the vector is NOT a step toward letting a user assemble one — only the three
// named presets are selectable (fill-the-matrix-principle.md), and this adds no config surface.
func printConfinementVector(pr richtext.Printer, prof render.Profile) {
	var composed []string
	for _, prim := range render.PrimitiveOrder() {
		if prof.Has(prim) {
			composed = append(composed, render.PrimitiveDoes(prim))
		}
	}
	if len(composed) == 0 {
		pr.Printf("  enforced by  [dim]nothing — no primitive at all; this is your real machine[/dim]")
	} else {
		pr.Printf("  enforced by  %s", composed[0])
		for _, line := range composed[1:] {
			pr.Printf("%s%s", confinementLabelPad, line)
		}
	}
	if prof.AgentAutonomy {
		pr.Printf("  autonomy     [cyan]ON[/cyan] — packs render their autonomous posture " +
			"(permission prompts off)")
	} else {
		pr.Printf("  autonomy     [yellow]OFF[/yellow] — packs render their guarded posture " +
			"(permission prompts stay on)")
	}
}

// printPackageProfile reports the RESOLVED `packages:` tool closure for a notch that has
// no baked image (N2's fourth sub-item). Two facts a user could not previously get from
// anywhere: that their declared packages resolve to a nix profile at all, and WHERE — the
// store path whose bin/ the agent's PATH is prefixed with.
//
// Sourced from the GC-ROOT SYMLINK (darwinpkg.ProfileRootLink), not from nix: describe is
// a read-only report and must stay instant, where realizing the profile is a build. The
// root is the right oracle precisely because it is what the last materialization pointed
// at — reading it answers "which closure would a launch use" without asking nix, and its
// absence is itself the honest answer ("declared, not yet resolved").
//
// Gated on PrimBakedImage being ABSENT, which is the whole point of the mechanism's rename:
// the question "where does my toolset come from" has a nix-profile answer only below the
// jail notch. A jail's packages come from the image, so printing a profile path there would
// name a closure the launch does not use.
//
// materializes says whether anything at this notch BUILDS the profile, and it is what makes
// the absent-root branch honest. Only the macos-user backend materializes one today
// (darwinpkg.Materialize has exactly one caller, that backend's run seam), which is the macOS
// guest notch as well as `runtime: "macos-user"` (env-manager plan EMP-D1). A Linux `guest`
// has no package layer yet (docs/design/provisioner-evidence.md §3.4, "not orthogonal to
// confinement: the provisioning primitive below jail"); `host` never gets one, by design
// (packagesMaterializeAt). Without it this branch
// offered "a launch or `yolo apply` materializes it" at every notch — a remedy that does not
// exist below jail, and one `yolo apply` does not perform at ANY notch. `check` corrected the
// same cell for itself (check/section_packageprofile.go's `materializes`), and both follow
// report-tiers.md P2: a loss with no remedy says so rather than borrowing one it cannot cash.

// packagesMaterializeAt is the materializes argument for notch under mechanism. At the HOST
// it is false whatever the runtime (OQ-NX8, ruled 2026-10-23, docs/reference/provisioner-sets.md):
// `yolo host` never applies the workspace's jail-only keys (HP-DIR3,
// docs/reference/host-agent-environment.md#HP-DIR3), so `runtime: "macos-user"` — whose own
// launches do build a profile — must not turn the host's inert line into "a run materializes
// it". Elsewhere it is whether the mechanism provisions one, which only macos-user does.
func packagesMaterializeAt(notch render.Kind, mechanism string) bool {
	if notch == render.KindHost {
		return false
	}
	return jailcontent.MechanismHasNoContainer(mechanism)
}

// packageProfileInert is whether printPackageProfile would print the INERT line: packages are
// declared, this notch bakes none, no profile is resolved, and nothing here would materialize one.
// At the HOST it is true whenever packages are declared, a resolved root included (OQ-NX8).
func packageProfileInert(notch render.Kind, prof render.Profile, packages []any, rootLink string, materializes bool) bool {
	if prof.Has(render.PrimBakedImage) || len(packages) == 0 {
		return false
	}
	if notch == render.KindHost {
		return true
	}
	if materializes {
		return false
	}
	_, err := os.Readlink(rootLink)
	return err != nil
}

// hostPackagesInertNote is the host notch's reason, the same rule `yolo check` prints
// (check/section_packageprofile.go's hostPackagesInertLine).
const hostPackagesInertNote = "inert on the host by design, because `yolo host` never applies " +
	"the workspace's jail-only keys"

func printPackageProfile(pr richtext.Printer, notch render.Kind, prof render.Profile, packages []any, rootLink string, materializes bool) {
	if prof.Has(render.PrimBakedImage) || len(packages) == 0 {
		return
	}
	// THE HOST NEVER APPLIES `packages:` (OQ-NX8, HP-DIR3), so a GC root under this home is
	// not its answer even when one resolves: it is some other launch's closure, and naming it
	// with "add it to PATH" would offer the host a package layer the rule says it has none of.
	if notch == render.KindHost {
		pr.Printf("[bold]packages[/bold]     %d declared [dim]("+hostPackagesInertNote+")[/dim]",
			len(packages))
		return
	}
	target, err := os.Readlink(rootLink)
	if err != nil {
		if !materializes {
			// The absent root is the STEADY state here, not a pending one: no provisioner
			// at this notch would ever fill it, so there is no command to name. The entries
			// are inert, which is not the same as wrong — they are what a notch that grew a
			// package layer would use.
			pr.Printf("[bold]packages[/bold]     %d declared [dim](inert here, because "+
				"nothing in this setup builds a nix profile)[/dim]", len(packages))
			return
		}
		// Declared but never materialized (or the root was collected/removed). Not a
		// warning: a run resolves it, and describe does not provision.
		pr.Printf("[bold]packages[/bold]     %d declared [dim](no nix profile has been built yet, "+
			"and a launch builds it)[/dim]", len(packages))
		return
	}
	pr.Printf("[bold]packages[/bold]     %d declared, resolved to [cyan]%s[/cyan]", len(packages), target)
	pr.Printf("%s[dim]add %s/bin to PATH to use them outside a launch; "+
		"GC-rooted at %s[/dim]", confinementLabelPad, target, rootLink)
}

// resolvedMechanism resolves the backend a launch would use: that of the setup the launch
// selects (selectedSetupBackend, the selection every verb shares), which is what makes a macOS
// seatbelt setup print the macos-user vector, separate user and Seatbelt, rather than a
// container's. Loose by design: describe is a read-only report, so an unreachable runtime is
// not its problem, and neither is a setup a launch refuses — `yolo check` is where both are
// errors, and the tolerant resolver never exits.
func resolvedMechanism(cfg *jsonx.OrderedMap) string {
	return selectedSetupBackend(cfg)
}

func joinComma(ss []string) string {
	out := ""
	for i, s := range ss {
		if i > 0 {
			out += ", "
		}
		out += s
	}
	return out
}

// captureBuildStatus is the read-only host-store status of one configured fork or
// patched/captured extension, shared by `yolo describe` and `yolo pack ls` (human and --json).
// It preserves fatal-by-default refusals (PF-D81, PF-D82, OQ-PPX3, PD-NF1): a failed build or
// patch series never reports a prior cached build as active unless an explicit recovery hatch
// covers it (or an `agent_updates`/walk-back hold or unreachable-upstream serving applies).
type captureBuildStatus = jailcontent.CaptureBuildStatus

func inJailWorkspaceRoot() string {
	if ws := os.Getenv("YOLO_DARWIN_WORKSPACE"); ws != "" {
		return ws
	}
	if ws := os.Getenv("YOLO_WORKSPACE"); ws != "" {
		return ws
	}
	if ws, ok := resolveWorkspaceRoot(); ok {
		return ws
	}
	return ""
}

func collectInJailCaptureBuildStatuses() []captureBuildStatus {
	ws := inJailWorkspaceRoot()
	if ws == "" {
		return nil
	}
	builds, err := jailcontent.ReadCaptureBuilds(ws)
	if err != nil {
		return nil
	}
	return builds
}

// collectCaptureBuildStatuses inspects every configured fork and patched/captured extension
// from the user-scope host pack selection without mutating check records, locks, or running git.
// Inside a jail it reads the launch-recorded <workspace>/.yolo/capture-builds.json instead.
func collectCaptureBuildStatuses() []captureBuildStatus {
	if config.InJail() {
		return collectInJailCaptureBuildStatuses()
	}
	sel := selectConfiguredHostPacks()
	if len(sel.packs) == 0 {
		return nil
	}
	forks := append(packload.Forks(sel.packs), packload.PatchedTrees(sel.packs)...)
	if len(forks) == 0 {
		return nil
	}
	forkLock, _ := packsrc.LoadForkLock(packsrc.ForkLockPath(paths.UserConfigPath()))
	ws, ok := resolveWorkspaceRoot()
	if !ok {
		if wd, err := os.Getwd(); err == nil {
			ws = wd
		}
	}
	out := make([]captureBuildStatus, 0, len(forks))
	for _, f := range forks {
		out = append(out, inspectCaptureBuild(f, forkLock, ws))
	}
	return out
}

func inspectCaptureBuild(f packload.Fork, forkLock *packsrc.ForkLock, workspace string) captureBuildStatus {
	st := captureBuildStatus{
		Key:    f.Key(),
		Pack:   f.Pack,
		Name:   f.Bin,
		Source: f.Source,
	}
	switch {
	case f.IsTree() && f.Unmodified():
		st.Kind = "captured-extension"
	case f.IsTree():
		st.Kind = "patched-extension"
	case f.Patched():
		st.Kind = "patched-fork"
	default:
		st.Kind = "fork"
	}

	// Plain (unpatched) fork: pinned in forks.lock.json.
	if !f.IsTree() && !f.Patched() {
		if forkLock != nil {
			if e, ok := forkLock.Forks[f.Key()]; ok && e.Source == f.Source && e.Commit != "" {
				st.RequestedSHA = e.Commit
				if e.Ref != "" && e.Ref != e.Commit {
					st.RequestedLabel = e.Ref + " (" + shortSHA(e.Commit) + ")"
				} else {
					st.RequestedLabel = shortSHA(e.Commit)
				}
				platform := captureJailPlatform()
				store := &capture.Store{Dir: paths.CapturesDir()}
				recipe := packdecl.ForkSourceRecipe(f.Source, f.Build, f.Produces, f.Inputs)
				if _, _, err := resolvePatchedBuild(store, f.Key(), f.Bin, platform, patchedBuildSource(f.Source), e.Commit, recipe); err == nil {
					st.ActiveSHA = e.Commit
					st.ActiveLabel = shortSHA(e.Commit)
					st.Status = "current"
				} else {
					st.Status = "not-built"
					st.BuildLogSummary = "pinned, not yet built in capture store"
				}
			}
		}
		if st.RequestedSHA == "" {
			if a, err := packsrc.Parse(f.Source); err == nil && isFullCommitID(a.Ref) {
				st.RequestedSHA = a.Ref
				st.RequestedLabel = shortSHA(a.Ref)
			}
		}
		if st.Status == "" {
			st.Status = "not-built"
			st.BuildLogSummary = "not pinned yet"
		}
		st.BuildLog = findHostBuildLog(f, nil, workspace)
		if st.BuildLog != "" && st.BuildLogSummary == "" {
			st.BuildLogSummary = lastNonEmptyLogLine(st.BuildLog)
		}
		return st
	}

	series, serr := f.ReadSeries()
	rawRec, rerr := patchedForkStore().LoadCheckRecord(f.Key())
	var rec *packsrc.CheckRecord
	if rerr == nil {
		rec = run.NormalizeLegacyPatchedRecord(f, series, rawRec)
	}
	var in packsrc.CheckInputs
	var recipe string
	if serr == nil {
		in, _, _, _ = f.CheckWant(series).Inputs()
		recipe = forkBuild{Fork: f, Series: series}.recipe()
	}

	// Determine requested / newest upstream commit SHA.
	if rec != nil && serr == nil && rec.Answers(in) && rec.Check != nil {
		switch {
		case len(rec.Check.List) > 0:
			st.RequestedSHA = rec.Check.List[0].Commit
			st.RequestedLabel = rec.Check.List[0].Label()
		case rec.Check.Tip != "":
			st.RequestedSHA = rec.Check.Tip
			st.RequestedLabel = shortSHA(rec.Check.Tip)
		case rec.Good == nil && rec.Check.BaseOnBranch && series.Base != "":
			st.RequestedSHA = series.Base
			st.RequestedLabel = shortSHA(series.Base)
		}
	}
	if st.RequestedSHA == "" {
		if a, err := packsrc.Parse(f.Source); err == nil && isFullCommitID(a.Ref) {
			st.RequestedSHA = a.Ref
			st.RequestedLabel = shortSHA(a.Ref)
		}
	}

	// Detect current failure (patch conflict, build failure, or replay/apply failure).
	var pf *packsrc.PatchFailure
	if rec != nil && serr == nil {
		pf = rec.CurrentPatchFailure(in, series.Digest)
		if pf == nil {
			pf = buildFailureOf(f, rec, in, series, recipe, workspace)
		}
		if pf == nil {
			pf = replayFailureOf(f, rec, in, series, recipe)
		}
		if pf == nil && run.PatchedForkHold(f) == "" && rec.WalkBackHolds(in, series.Digest) == nil {
			if h := rec.HeldAt(in, series.Digest, recipe); h != nil {
				switch h.Kind {
				case packsrc.OutcomeConflict:
					pf = &packsrc.PatchFailure{Owner: f.Key(), Target: h.Entry, Kind: "conflict", Member: h.Member, Paths: h.Paths}
				case packsrc.OutcomeBuildFailed:
					pf = &packsrc.PatchFailure{Owner: f.Key(), Target: h.Entry, Kind: packsrc.PatchFailureBuild, Detail: h.Error}
				case packsrc.HeldByApplyError:
					pf = &packsrc.PatchFailure{Owner: f.Key(), Target: h.Entry, Kind: packsrc.PatchFailureBuild, Cause: packsrc.BuildCauseReplay, Detail: h.Error}
				}
			}
		}
	}
	if pf != nil && st.RequestedSHA == "" && pf.Target.Commit != "" {
		st.RequestedSHA = pf.Target.Commit
		st.RequestedLabel = pf.Target.Label()
	}

	st.BuildLog = findHostBuildLog(f, pf, workspace)

	subj := recoverySubject(f)
	skipExt := f.IsTree() && patchrecovery.Read(os.Getenv, patchrecovery.SkipExtensionsEnv).Covers(subj)
	skipPatches := !f.Unmodified() && patchrecovery.Read(os.Getenv, patchrecovery.SkipPatchesEnv).Covers(subj)
	useCachedGood := patchrecovery.Read(os.Getenv, patchrecovery.UseCachedGoodEnv).Covers(subj)
	allowPatchFail := allowPatchFailures(f)
	allowOlder := !f.Unmodified() && patchrecovery.Read(os.Getenv, patchrecovery.AllowOlderUpstreamEnv).Covers(subj)

	switch {
	case skipExt:
		st.Status = "skipped"
		st.Hatch = patchrecovery.SkipExtensionsEnv
		st.BuildLogSummary = "extension skipped via " + patchrecovery.SkipExtensionsEnv
	case skipPatches:
		st.Status = "skipped"
		st.Hatch = patchrecovery.SkipPatchesEnv
		st.BuildLogSummary = "patches skipped via " + patchrecovery.SkipPatchesEnv
		if urec, err := patchedForkStore().LoadCheckRecord(f.UpstreamBuild().Key()); err == nil && urec != nil && urec.Good != nil {
			st.ActiveSHA = urec.Good.Commit
			st.ActiveLabel = run.GoodBuildLabel(urec.Good)
		}
	case serr != nil:
		st.Status = "failed"
		st.BuildLogSummary = serr.Error()
	case useCachedGood && rec != nil && rec.Good != nil:
		st.Status = "cached-good"
		st.Hatch = patchrecovery.UseCachedGoodEnv
		st.ActiveSHA = rec.Good.Commit
		st.ActiveLabel = run.GoodBuildLabel(rec.Good)
		if pf != nil {
			st.BuildLogSummary = pf.Error()
		} else {
			st.BuildLogSummary = "using prior cached good build via " + patchrecovery.UseCachedGoodEnv
		}
	case allowPatchFail && pf != nil && rec != nil && rec.Good != nil && rec.Good.Series == series.Digest && rec.Good.Recipe == recipe:
		st.Status = "cached-good"
		st.Hatch = patchrecovery.AllowPatchFailuresEnv
		st.ActiveSHA = rec.Good.Commit
		st.ActiveLabel = run.GoodBuildLabel(rec.Good)
		st.BuildLogSummary = pf.Error()
	case allowOlder && pf != nil && rec != nil && rec.Good != nil:
		st.Status = "cached-good"
		st.Hatch = patchrecovery.AllowOlderUpstreamEnv
		st.ActiveSHA = rec.Good.Commit
		st.ActiveLabel = run.GoodBuildLabel(rec.Good)
		st.BuildLogSummary = pf.Error()
	case pf != nil:
		if f.Unmodified() && f.Fallback != "" && (rec == nil || rec.Good == nil) {
			st.Status = "fallback"
			st.Fallback = f.Fallback
			st.BuildLogSummary = pf.Error()
		} else {
			// Fatal-by-default (PF-D81, PF-D82, OQ-PPX3, PD-NF1): no automatic fallback to prior cached build.
			st.Status = "failed"
			st.BuildLogSummary = pf.Error()
		}
	case rec != nil && rec.Good != nil && run.PatchedForkHold(f) != "":
		st.Status = "held"
		st.ActiveSHA = rec.Good.Commit
		st.ActiveLabel = run.GoodBuildLabel(rec.Good)
		st.BuildLogSummary = run.PatchedForkHold(f)
	case rec != nil && rec.Good != nil && rec.WalkBackHolds(in, series.Digest) != nil:
		wb := rec.WalkBackHolds(in, series.Digest)
		st.Status = "held"
		st.ActiveSHA = rec.Good.Commit
		st.ActiveLabel = run.GoodBuildLabel(rec.Good)
		st.BuildLogSummary = wb.Line()
	case rec != nil && rec.Good != nil && rec.Check != nil && rec.Check.FetchErr != "":
		st.Status = "held"
		st.ActiveSHA = rec.Good.Commit
		st.ActiveLabel = run.GoodBuildLabel(rec.Good)
		st.BuildLogSummary = "upstream unreachable: " + rec.Check.FetchErr
	case rerr != nil || rec == nil || rec.Good == nil:
		if f.Unmodified() && f.Fallback != "" {
			st.Status = "fallback"
			st.Fallback = f.Fallback
			st.BuildLogSummary = "no built tree; fallback to " + f.Fallback
		} else if rerr != nil && !errors.Is(rerr, packsrc.ErrNoCheckRecord) {
			st.Status = "failed"
			st.BuildLogSummary = rerr.Error()
		} else {
			st.Status = "not-built"
			if errors.Is(rerr, packsrc.ErrNoCheckRecord) {
				st.BuildLogSummary = "not checked on this machine yet"
			} else {
				st.BuildLogSummary = "no build on this machine yet"
			}
		}
	default:
		st.ActiveSHA = rec.Good.Commit
		st.ActiveLabel = run.GoodBuildLabel(rec.Good)
		if rec.Good.Series != series.Digest || rec.Good.Recipe != recipe {
			st.Status = "not-built"
			st.BuildLogSummary = "good build predates current series or recipe; next fresh launch rebuilds"
		} else if st.RequestedSHA != "" && st.RequestedSHA != st.ActiveSHA {
			st.Status = "pending"
			st.BuildLogSummary = "newer upstream commit pending build"
		} else {
			st.Status = "current"
		}
	}

	if st.BuildLog != "" && st.BuildLogSummary == "" {
		st.BuildLogSummary = lastNonEmptyLogLine(st.BuildLog)
	}
	return st
}

func findHostBuildLog(f packload.Fork, pf *packsrc.PatchFailure, workspace string) string {
	if pf != nil && pf.Log != "" {
		return pf.Log
	}
	if workspace != "" {
		if p := paths.FindWorkspaceLog(workspace, buildLogName(f.Key())); p != "" {
			return p
		}
	}
	return ""
}

func lastNonEmptyLogLine(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || fi.IsDir() || fi.Size() == 0 {
		return ""
	}
	const maxTail = 4096
	size := fi.Size()
	if size > maxTail {
		if _, err := f.Seek(size-maxTail, io.SeekStart); err != nil {
			return ""
		}
	}
	data, err := io.ReadAll(io.LimitReader(f, maxTail))
	if err != nil {
		return ""
	}
	lines := strings.Split(string(data), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if line != "" {
			line = packsrc.PrintableFailureText(line)
			if len(line) > 200 {
				line = line[:200] + "..."
			}
			return line
		}
	}
	return ""
}

func formatCaptureBuildHuman(b captureBuildStatus) string {
	statusTag := "[dim]" + richtext.Escape(b.Status) + "[/dim]"
	switch b.Status {
	case "current":
		statusTag = "[green]current[/green]"
	case "cached-good":
		if b.Hatch != "" {
			statusTag = "[yellow]cached-good (" + richtext.Escape(b.Hatch) + ")[/yellow]"
		} else {
			statusTag = "[yellow]cached-good[/yellow]"
		}
	case "held":
		statusTag = "[yellow]held[/yellow]"
	case "skipped":
		if b.Hatch != "" {
			statusTag = "[yellow]skipped (" + richtext.Escape(b.Hatch) + ")[/yellow]"
		} else {
			statusTag = "[yellow]skipped[/yellow]"
		}
	case "fallback":
		if b.Fallback != "" {
			statusTag = "[yellow]fallback (" + richtext.Escape(b.Fallback) + ")[/yellow]"
		} else {
			statusTag = "[yellow]fallback[/yellow]"
		}
	case "failed":
		statusTag = "[red]failed[/red]"
	}
	active := "none"
	if b.ActiveSHA != "" {
		if b.ActiveLabel != "" {
			active = b.ActiveLabel
		} else {
			active = shortSHA(b.ActiveSHA)
		}
	}
	requested := "(unresolved)"
	if b.RequestedSHA != "" {
		if b.RequestedLabel != "" {
			requested = b.RequestedLabel
		} else {
			requested = shortSHA(b.RequestedSHA)
		}
	}
	return fmt.Sprintf("%s [dim](%s)[/dim] %s — active %s, requested %s",
		richtext.Escape(b.Key), richtext.Escape(b.Kind), statusTag,
		richtext.Escape(active), richtext.Escape(requested))
}

func formatCaptureBuildLogLine(b captureBuildStatus) string {
	switch {
	case b.BuildLog != "" && b.BuildLogSummary != "":
		return fmt.Sprintf("[dim]log: %s — %s[/dim]", richtext.Escape(b.BuildLog), richtext.Escape(b.BuildLogSummary))
	case b.BuildLog != "":
		return fmt.Sprintf("[dim]log: %s[/dim]", richtext.Escape(b.BuildLog))
	case b.BuildLogSummary != "":
		return fmt.Sprintf("[dim]%s[/dim]", richtext.Escape(b.BuildLogSummary))
	default:
		return ""
	}
}

func printDescribeCaptureBuilds(pr richtext.Printer, builds []captureBuildStatus) {
	for i, b := range builds {
		if i == 0 {
			pr.Printf("[bold]builds[/bold]       %s", formatCaptureBuildHuman(b))
		} else {
			pr.Printf("             %s", formatCaptureBuildHuman(b))
		}
		if line := formatCaptureBuildLogLine(b); line != "" {
			pr.Printf("%s%s", confinementLabelPad, line)
		}
	}
}

func withCaptureBuildsJSON(cfg *jsonx.OrderedMap, builds []captureBuildStatus) *jsonx.OrderedMap {
	cloned := jsonx.NewOrderedMap()
	for _, k := range cfg.Keys() {
		v, _ := cfg.Get(k)
		cloned.Set(k, v)
	}
	items := make([]any, 0, len(builds))
	for _, b := range builds {
		m := jsonx.NewOrderedMap()
		m.Set("key", b.Key)
		m.Set("pack", b.Pack)
		m.Set("name", b.Name)
		m.Set("kind", b.Kind)
		m.Set("source", b.Source)
		m.Set("active_sha", b.ActiveSHA)
		if b.ActiveLabel != "" {
			m.Set("active_label", b.ActiveLabel)
		}
		m.Set("requested_sha", b.RequestedSHA)
		if b.RequestedLabel != "" {
			m.Set("requested_label", b.RequestedLabel)
		}
		m.Set("status", b.Status)
		if b.Hatch != "" {
			m.Set("hatch", b.Hatch)
		}
		if b.Fallback != "" {
			m.Set("fallback", b.Fallback)
		}
		if b.BuildLog != "" {
			m.Set("build_log", b.BuildLog)
		}
		if b.BuildLogSummary != "" {
			m.Set("build_log_summary", b.BuildLogSummary)
		}
		items = append(items, m)
	}
	cloned.Set("capture_builds", items)
	return cloned
}

const describeUsage = `yolo describe — print the resolved environment description

The description is the product: what tools, agents, config, and confinement level this
environment resolves to. It is meant to be a thing you can hold and compare.

  yolo describe          a readable summary: what confines the agent and whether
                         it runs without asking, the network direction, its
                         packages, its packs, the files packs read from your
                         machine, and a hash
  yolo describe --exposure
                         what the agent can reach: the workspace and mounts,
                         network in and out, which credentials are left out or
                         handed over by a broker, the files packs read from your
                         machine, and what 'yolo host' adds
  yolo describe --json   the full canonical computed config (supersedes 'config dump')
  yolo describe --hash   a sha256 pin over the canonical config, for CI / cache keys
  --setup <name>         describe for that setup instead of the one a launch from here
                         selects (` + "`yolo setup list`" + ` names them)

The hash is printed MARKED as unsealed: until 'yolo apply --sealed' (which refuses any
undeclared input), the environment can differ from its description in ways the hash
cannot see, so it is a cache key, not yet a reproducibility guarantee.

Examples:
  yolo describe                       # what does this environment resolve to?
  yolo describe --json                # the same, for a script or an agent
  yolo describe --hash                # the pin, for a CI cache key`
