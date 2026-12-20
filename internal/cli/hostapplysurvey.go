package cli

// hostapplysurvey.go accumulates THE CHANGE PREDICATE across one whole host apply
// (docs/reference/host-apply-staleness.md §3.4, §10 step 1) AND the counts the report's
// verdict block is evidenced by (docs/reference/report-tiers.md's verdict block).
//
// Each of the four written kinds computes the predicate for its own destinations — see
// entrypoint.HostRenderResult.WouldChange and hostskills.Result.WouldChange — and each already
// reports per-destination lines. What was missing is the ROLL-UP: "would an --assert change
// anything in this home, and what?" A dry run needs it to stop printing N identical
// `would render` lines over a home that is already correct, and §4.3's launch gate needs
// exactly the same answer to decide between exec'ing silently and stopping to ask.
//
// ONE collector, both consumers, and that is deliberate. The launch gate does not re-derive
// the answer from its own observe pass: it runs the SAME applyHost in observe posture with the
// output discarded and reads the survey it filled in. A second traversal of the four kinds
// would be a second thing to drift out of step with the apply it is supposed to describe.
//
// ONE WRITER for the counts, for the same reason (report-tiers.md: the survey is the one
// writer): the survey is the only thing that knows them and the printer reads it, so no emitter
// computes its own total. The counts are what they are because the DESTINATION count answers a
// question nobody asked — 76 of them in the measured home, 70 being fourteen skills counted
// once per agent directory (P6). Everything below counts files, keys, entries, skills and
// binaries instead.

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/dirmap"
	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/hostpath"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

// reportTier is docs/reference/report-tiers.md's REPORT TIER: the class of fact a line
// states, assigned WHERE THE FACT IS PRODUCED and read by the printer to decide whether a
// line prints, how many times, and under which flag.
//
// It is deliberately not a log level: a level is what an emitter picks in the moment ("this
// feels like a warning"), which is exactly how today's output came to be, while a tier is a
// property of the FACT — two emitters stating the same fact assign the same tier. It is not
// severity either; a kind refusal is a refusal and is a tier-1 notch fact, while an MCP entry
// loss is a warning and is tier 3.
//
// Tiers 1 (notch facts) and 4 (launch disclosures) have no per-destination representative and
// so have no constant here: a notch fact is true of the NOTCH rather than of a destination
// (the tiers collapses those lines), and a disclosure belongs to a launch (the launch stream).
type reportTier int

const (
	// tierRun is tier 2: varies with the home, needs no action — a destination that
	// would render, one already in sync, a declared dependency that is present.
	tierRun reportTier = 2
	// tierLoss is tier 3, which has TWO members and one treatment. A loss takes
	// something of the user's (a value replaced, a named entry dropped, a skill moved into
	// the local pack); a blocker stands between this home and a completed apply (a missing
	// declared dependency, a refusal, a pack that failed to render). They share a tier
	// because a tier is a RENDERING decision and both want the same rendering: always
	// itemized, the remedy stated once, and always represented in the verdict line.
	tierLoss reportTier = 3
)

// hostChange is one destination an --assert would alter.
type hostChange struct {
	// Kind is the written kind that owns the destination, as the user sees it in the report
	// (`config`, `skills`, `briefing`, `files`, `host_wrappers`).
	Kind string
	// Surface is the reported identity of the thing — "claude/settings", a skill name, a
	// pack's briefing.
	Surface string
	// Path is the absolute destination in the home.
	Path string
	// Tier is the class of fact this destination states (the tiers). tierLoss means THIS RUN
	// would take something of the user's here; everything else is tierRun.
	Tier reportTier
}

// skillFate is what an apply would do to one SKILL — by NAME, across every destination that
// skill reaches. The name is the unit because the destination is not: fourteen skills in five
// agent directories are seventy destinations and fourteen facts, and the seventy is most of
// why the measured count line was useless (P1, P6).
//
// Ordered by precedence, so a skill that is adopted in one directory and merely composed in
// another reports the adoption: the bigger claim on the user's content wins.
type skillFate int

const (
	// skillComposed — yolo's own content lands in a destination. A run fact.
	skillComposed skillFate = iota
	// skillRetired — composed output is archived out of the home. Nothing of the user's
	// moves (their own skills live in the local pack), so this is not an adoption; it is
	// still content leaving a directory they look at.
	skillRetired
	// skillAdopted — a skill of the USER's moves or unions into their local pack and is composed
	// back. the remedy contract's loss class with a remedy, and the one the verdict names.
	skillAdopted
)

// hostApplySurvey is the accumulated predicate and counts for one apply.
//
// Every method is nil-safe, so a caller that does not want the roll-up passes nil rather than
// threading an unused value through five signatures.
type hostApplySurvey struct {
	// advanceDeferred is why this apply runs no patched fork's or patched extension's advance,
	// naming the act that does; "" for an apply that runs them under --assert. Set only for the host
	// apply `yolo pack update` runs (PF-D12, PF-D56).
	advanceDeferred string
	// act is the apply's act interrupt (PF-D57), shared by the patched extensions' advances before
	// the render and the floor stage's patched forks' advances; nil for an apply that runs none.
	act *run.ActInterrupt

	// InSync counts the destinations an --assert would leave exactly as they are.
	//
	// "As they are" is the literal claim, and it deliberately includes a surface the render
	// REFUSES to touch: the report gives every refusal its own loud line, and folding them into
	// the changed set instead would make a launch gate stop on a condition applying cannot fix
	// — a prompt whose remedy does not exist (the remedy contract's cannot-determine class).
	InSync int

	// AgentDirectoryFindings holds visible findings from the post-verdict directory-map pass
	// (docs/reference/agent-directory-map.md, Each verb), carried for `--format json`. Never an input
	// to the verdict or exit code (AM-D24).
	AgentDirectoryFindings []dirmap.Finding
	// Changed lists the destinations the render would alter, in report order.
	Changed []hostChange

	// replacedKeys are the dotted managed keys that would overwrite a value of the user's, and
	// replacedFiles the destinations they sit in — the verdict block's "values of yours replaced,
	// keys, with the file count". Two sets rather than one count because the operator's first
	// question is how many of THEIR values move, and the file count is what makes that number
	// locatable.
	replacedKeys  map[string]bool
	replacedFiles map[string]bool
	// droppedEntries are the NAMES of named-table entries that would be dropped or replaced
	// (an MCP server), deduplicated across agents; droppedFrom are the surfaces they would
	// go from. Nine raw losses in the measured home, three servers, three surfaces.
	droppedEntries map[string]bool
	droppedFrom    map[string]bool
	// droppedTables are the (surface, table key) pairs those entries go from — what the
	// remedy's example and key list are built from, so an LSP loss is not handed an MCP key.
	droppedTables map[droppedTable]bool
	// gatedEntries are the names among droppedEntries that the user's config DOES declare, which
	// an agent's requires_env gate left out (entrypoint.IsGatedEntryLoss); gatedFrom are the
	// surfaces they go from. Declaring them again keeps nothing, so they leave the declare-it
	// group for one of their own (gatedEntryGroup) and add no table to its remedy.
	gatedEntries map[string]bool
	gatedFrom    map[string]bool
	// seenInputSkips deduplicates missing-env MCP server notices across surfaces in one apply,
	// so each (server, missing env) notice is emitted once rather than repeated per surface.
	seenInputSkips map[string]bool
	// skills is every skill this run touches, keyed by NAME (see skillFate).
	skills map[string]skillFate
	// commentSurfaces are the surfaces whose comments a canonical re-emit would drop — the one the
	// remedy contract loss class with no remedy possible, and the one the verdict used to be
	// silent about while configResultTier was already counting it as a loss.
	commentSurfaces map[string]bool
	// adoptedSurfaces are the surfaces THIS RUN ADOPTED — composed wholesale out of what the
	// file already held, with the pre-existing file copied into the one-time archive
	// (entrypoint.HostRenderResult.Archived, OQ-CO7). Keyed by surface for the reason every
	// set above is: a surface adopts once per home, so the surface is the fact and the count
	// is one per file rather than one per write the adoption performed.
	adoptedSurfaces map[string]bool
	// deps is every declared dependency's FINDING keyed by BINARY — the probed state and, for a
	// missing one, the remedy the tier-3 group states once (the remedy contract groups a blocker
	// by its remedy key, and for a dependency that key is the binary, across packs). depsNoBin
	// counts the contributions that named no binary at all: those cannot be deduplicated by one,
	// and they are not missing either — they were never probed (the dependency rule point 6).
	deps      map[string]hostDepFinding
	depsNoBin int
	// launchPath is the LAUNCH PATH the dependency pre-flight read (probeHostDeps): the PATH
	// this process was started with, then `host_path`'s folders. Recorded once per run, so the
	// install the gate runs, its re-probe and every miss line read the PATH the probe did.
	// declarers is which packs declare each probed binary, by kind: the miss line's "required by".
	launchPath *hostpath.Launch
	declarers  map[string]*depDeclarers
	// installedDeps are the binaries THIS RUN installed, at the user's y, before anything
	// was rendered (applyhostdepgate.go). The verdict leads with them — "Installed `rg`;
	// applied: …" — because an apply that changed the host's toolchain did something the
	// counts below cannot express (the verdict block).
	installedDeps []string
	firstApply    bool
	failedPacks   []string
	// failures is everything this apply could not write, attributed to its packs, and
	// failedStages the stages that failed where no pack's render can be named (stageSkills, …);
	// loaded is the resolved pack set. See hostapplyfailures.go for the three readers.
	// replaced is every value of the user's this run replaces, with WHO replaced it — the
	// remedy differs by winner (hostapplyremedy.go's replacedValueGroups).
	replaced     []replacedValue
	failures     []hostFailure
	failedStages []string
	// stageNames are the words the verdict names the failed stages by: the words their lines lead
	// with (noteStageFailureAs).
	stageNames []string
	loaded     []*packload.Pack
	// floorStage is whether this run takes the host agent floor stage (applyHostFloor): set by
	// the verb — `yolo host apply`, `yolo apply --setup host-self` — and never by the launch gate's
	// apply, because a launch installs the one agent it starts and removes nothing
	// (host-agent-environment.md, "When the floor installs").
	floorStage bool
	// floor is what the floor stage reported, one row per line it printed (applyHostFloor), for
	// the machine document: the text report's floor rows, which outfmt.Sink discards in the JSON
	// branch, would otherwise be the one stage the document silently leaves out — "would remove"
	// among them, a loss.
	floor []hostApplyDocFloorEntry
	// floorRefused are the programs the floor stage will not install, in either posture, because a
	// newer yolo wrote their record (hostfloor.ErrNewerRecord); floorFailed are those whose install
	// an --assert tried and failed. Each is a BLOCKER that leaves an --assert incomplete: it writes
	// the rest and exits 1, so the verdict names them (hostApplyOutcome). The verdict used to read
	// the floor stage not at all, and said "this home is up to date".
	floorRefused, floorFailed []string
	// unresolvedPacks are the configured packs this run could not resolve, with the resolver's
	// reason. A BLOCKER that outranks every other: an --assert over them is refused before the
	// first write (no half states), so the verdict of a dry run that found one is "would refuse".
	unresolvedPacks []unresolvedPack
	// decisions are the questions an --assert would put to the user that the survey has no other
	// record of — a skills or briefing adoption, a dropped pack's retire, a briefing composition
	// the dry run cannot preview. Noted by the OBSERVE posture at the point the writing posture
	// would prompt, so the launch hook can know BEFORE writing that an apply is not one it may
	// run unattended (PendingDecisions).
	decisions []string
	// retireDecision is the one entry of decisions that is the dropped-pack retire. Declining it
	// changes nothing in the home, so it is the one question the launch gate does not let stop the
	// rest of a render (BlockingDecisions).
	retireDecision string
	// gateLaunch is set on the survey the launch gate's WRITING apply fills. It makes two changes to
	// that apply and no others: gateHostDeps is not run (a missing declared dependency is disclosed
	// by reportGateMisses instead, JHL-D1), and the dropped-pack retire runs directly, archiving
	// each path and removing each key, and recording each one in retired so the gate can disclose it
	// (JHL-D2). Explicit `yolo host apply --assert` leaves it false and keeps every prompt.
	gateLaunch bool
	// retired is one disclosure line per path archived or key removed by a direct retire.
	retired []string
	// declineAdoptions is set on the launch gate's OFF-TERMINAL write: a briefing or skills adoption
	// is declined before its confirmation runs (it would read the gate's buffer, which nobody sees),
	// and each skipped path is recorded in skippedAdoptions for the non-suppressible disclosure.
	declineAdoptions bool
	skippedAdoptions []string
	// retirePaths and retireKeys are the dropped-pack retire still waiting in a dry run: the paths
	// and config keys a pack no longer in `packs` left in the home, each listed as `would archive`
	// or `would remove key`, that an --assert asks before retiring (pruneDroppedPackOutput). The
	// VERDICT counts them and the LAUNCH GATE does not, which is why they are not in Changed:
	// Changes() is the gate's question, whether to run an apply, and a retire waits on a question
	// the gate may not ask (PendingDecisions). Folded into Changed, they would turn a launch that
	// has nothing to render into one that stops to report a decision.
	retirePaths, retireKeys int
	// declinedPaths and declinedKeys are the same retire in an --assert answered `n`: the paths and
	// config keys it kept, which its verdict names in place of "this home is up to date"
	// (pruneDroppedPackOutput). Apart from retirePaths because the sentence differs (kept, not
	// "would be archived"), and from Changed for the reason retirePaths is.
	declinedPaths, declinedKeys int
	// filesRetires are the `files` results about paths a pack no longer ships
	// (entrypoint.HostRenderResult.Retire): removed, archived, left in place, refused. The launch
	// gate prints them (reportGateFilesRetires), because its apply's own report is buffered.
	filesRetires []entrypoint.HostRenderResult

	// home is the home THIS apply rendered into, and zeroPacks whether it took the
	// no-packs-configured branch. Both are RECORDED rather than re-derived, because both
	// are known exactly once — at the top of applyHostSurveyed, and in the branch itself —
	// and every consumer of the roll-up needs them: the verdict's footer names the home, and
	// "no packs are configured" is a different result from "every configured pack changed
	// nothing" with a different next action, which an empty Changed set cannot distinguish.
	home      string
	zeroPacks bool
	// notch is the tier-1 half of the report: the kinds this notch does nothing with, the ones
	// `yolo host --` delivers at launch, and whether any pack declares `autonomy`. Recorded for the machine document (machine consumers), which
	// names the kinds and carries none of their prose — rationale is not data.
	notch notchFacts
}

// noteHome records the home this apply is rendering into. Called once, where it is resolved.
func (s *hostApplySurvey) noteHome(home string) {
	if s != nil {
		s.home = home
	}
}

// noteZeroPacks marks the no-packs-configured branch.
func (s *hostApplySurvey) noteZeroPacks() {
	if s != nil {
		s.zeroPacks = true
	}
}

// noteNotch records the tier-1 facts (hostapplynotch.go) so the machine document can state
// them without taking a second census.
func (s *hostApplySurvey) noteNotch(f notchFacts) {
	if s != nil {
		s.notch = f
	}
}

// actInterrupt is the apply's act interrupt (PF-D57), nil for none.
func (s *hostApplySurvey) actInterrupt() *run.ActInterrupt {
	if s == nil {
		return nil
	}
	return s.act
}

// noteFloorRefused records bin as a program the floor stage will not install over a newer yolo's
// record. Called by the floor stage in both postures, where it says so.
func (s *hostApplySurvey) noteFloorRefused(bin string) {
	if s != nil {
		s.floorRefused = append(s.floorRefused, bin)
	}
}

// FloorRefusals names the programs the floor stage will not install over a newer yolo's record, in
// the order it reported them.
func (s *hostApplySurvey) FloorRefusals() []string {
	if s == nil {
		return nil
	}
	return s.floorRefused
}

// noteFloorFailed records bin as a program whose floor install an --assert tried and failed.
func (s *hostApplySurvey) noteFloorFailed(bin string) {
	if s != nil {
		s.floorFailed = append(s.floorFailed, bin)
	}
}

// FloorFailures names the programs whose floor install failed, in the order the stage reported them.
func (s *hostApplySurvey) FloorFailures() []string {
	if s == nil {
		return nil
	}
	return s.floorFailed
}

// Home is the home this apply rendered into, "" for a survey nobody filled.
func (s *hostApplySurvey) Home() string {
	if s == nil {
		return ""
	}
	return s.home
}

// ZeroPacks reports whether this run took the no-packs-configured branch.
func (s *hostApplySurvey) ZeroPacks() bool { return s != nil && s.zeroPacks }

// InapplicableKinds names the contribution kinds this notch does nothing with, sorted as the
// census collected them. The NAMES only: their reasons live in the manual (the report
// vocabulary), and no terminal view or document prints them.
func (s *hostApplySurvey) InapplicableKinds() []string {
	if s == nil {
		return nil
	}
	out := make([]string, 0, len(s.notch.Inapplicable))
	for _, k := range s.notch.Inapplicable {
		out = append(out, string(k))
	}
	return out
}

// AtLaunchKinds names the contribution kinds `yolo host -- <program>` delivers and this command
// writes no file for (the report vocabulary's AT LAUNCH ONLY), sorted as the census collected
// them. Names only, as InapplicableKinds's are; a kind may be in both, each for its own
// contributions.
func (s *hostApplySurvey) AtLaunchKinds() []string {
	if s == nil {
		return nil
	}
	out := make([]string, 0, len(s.notch.AtLaunch))
	for _, k := range s.notch.AtLaunch {
		out = append(out, string(k))
	}
	return out
}

// AutonomyPosture is the posture this notch renders, or "" when no pack declares the kind.
// One value, because the posture is the NOTCH's — render.Host(...).Profile().AgentAutonomy
// resolves to guarded here and cannot differ between packs in one run, which is why
// printNotchFacts states it as a constant too.
func (s *hostApplySurvey) AutonomyPosture() string {
	if s == nil || !s.notch.Autonomy {
		return ""
	}
	return "guarded"
}

// note records one result's verdict at the given tier. A result with no PATH is not a
// destination — an ownerless config patch, a pack-level refusal — and is counted in neither
// bucket.
//
// The TIER is the caller's to decide and is passed rather than derived, which is the whole
// point of the tiers: the class of a fact is known where the fact is produced (the result
// struct carrying the losses, the typed skills Action) and is unrecoverable from the three
// strings that arrive here.
func (s *hostApplySurvey) note(tier reportTier, kind, surface, path string, wouldChange bool) {
	if s == nil || path == "" {
		return
	}
	if !wouldChange {
		s.InSync++
		return
	}
	s.Changed = append(s.Changed, hostChange{Kind: kind, Surface: surface, Path: path, Tier: tier})
}

// noteConfig records ONE config surface's result: its change predicate, its tier, and every
// loss the verdict counts. One call rather than five, because the losses and the predicate are
// facts about the same render and separating them at the call site is how one of them comes to
// be forgotten at a new one.
func (s *hostApplySurvey) noteInputSkip(skip string) bool {
	if s == nil {
		return true
	}
	if s.seenInputSkips == nil {
		s.seenInputSkips = map[string]bool{}
	}
	if s.seenInputSkips[skip] {
		return false
	}
	s.seenInputSkips[skip] = true
	return true
}

func (s *hostApplySurvey) noteConfig(r entrypoint.HostRenderResult) {
	if s == nil {
		return
	}
	s.note(configResultTier(r), "config", r.Surface, r.Path, r.WouldChange)
	if r.FirstApply {
		s.firstApply = true
	}
	for _, k := range r.Overwrites {
		s.mark(&s.replacedKeys, k)
		s.mark(&s.replacedFiles, r.Path)
		key, winner := splitOverwriteLabel(k)
		s.replaced = append(s.replaced, replacedValue{Key: key, Winner: winner,
			Surface: r.Surface, Path: r.Path})
	}
	for _, e := range r.EntryLosses {
		s.mark(&s.droppedEntries, entryLossName(e))
		s.mark(&s.droppedFrom, r.Surface)
		if entrypoint.IsGatedEntryLoss(e) {
			s.mark(&s.gatedEntries, entryLossName(e))
			s.mark(&s.gatedFrom, r.Surface)
		}
	}
	for _, t := range droppedTablesOf(r.Surface, r.EntryLosses) {
		if s.droppedTables == nil {
			s.droppedTables = map[droppedTable]bool{}
		}
		s.droppedTables[t] = true
	}
	if len(r.Formatting) > 0 {
		// The SURFACE is the unit the remedy contract groups comment loss by, and the strings are not
		// recorded: a comment is the user's prose, and the remedy contract's first forbidden thing is
		// printing the user's own content back at them (a terminal transcript gets pasted
		// into bug reports). The count and the file are the whole fact.
		s.mark(&s.commentSurfaces, r.Surface)
	}
	if r.Archived != "" {
		// THE ADOPTION ITSELF, which is none of the three losses above and is the one fact
		// in this method that can be the ONLY thing a run did. §11's criterion says the
		// `assert` -> `own` switch reproduces the file, and on an already-canonical one it
		// does so byte for byte (OQ-CO12 relaxed the criterion, not this case), so the
		// destination reports WouldChange=false and files as in-sync — and with nothing
		// recorded here the run closed on "Nothing to apply — this home is up to date",
		// directly under the unsuppressible line naming the copy it had just taken
		// (OQ-CO7 D3, measured on the built binary 2026-09-12).
		s.mark(&s.adoptedSurfaces, r.Surface)
	}
}

// configResultTier is the tiers applied to one config surface: tier 3 when this render would
// take something of the user's here, tier 2 otherwise.
//
// `Formatting` counts, and it is the one entry that is not obvious. Nothing the user
// CONFIGURED changes when a comment is dropped — which is why it is not an overwrite — but a
// comment they wrote does not come back, so the destination is one where something of theirs
// is lost, which is exactly what the tier decides.
//
// `Archived` counts for the same kind of reason one step further out, and it is the entry
// that is NOT derivable from the other three. A non-empty Archived means this render ADOPTED
// the file — composed the whole thing out of what it already held, for the first time
// (OQ-CO7) — and that is a one-way door whether or not the composition happened to reproduce
// the bytes. §11's criterion says the `assert` -> `own` switch usually DOES reproduce them, so
// without this the canonical adoption reports WouldChange=false, tier 2, and its line drops
// behind --verbose while the archive disclosure printed under it stays (OQ-RO3 forbids hiding
// that one). The result was an indented "archived your file as yolo found it: …" attaching
// itself to whatever unrelated line came before it, under a verdict reading "Nothing to apply
// — this home is up to date". The tier is what puts the surface's own line back above it.
//
// It changes no COUNT: hostApplySurvey.note reads the predicate first and files a
// !wouldChange destination as in-sync without consulting the tier at all. So the tier fixed
// the HEADING and left the VERDICT saying the opposite of the line under it — OQ-CO7's D3,
// which is `adoptedSurfaces` above and the `Adoptions()` half of hostApplyOutcome's
// nothing-to-do case. A tier decides how a destination's own line renders; only a count
// reaches the sentence the run ends on.
func configResultTier(r entrypoint.HostRenderResult) reportTier {
	if len(r.Overwrites) > 0 || len(r.EntryLosses) > 0 || len(r.Formatting) > 0 ||
		r.Archived != "" {
		return tierLoss
	}
	return tierRun
}

// replacedValue is one value of the user's a render replaces: the key, the surface and file it
// sits in, and the WINNER — the pack whose config-overlay wrote it, "" for a managed key of the
// surface's own pack, computedWinner plus the inputs for a computed leaf, or selectedWinner for a
// key the profile's selection wrote (splitOverwriteLabel).
type replacedValue struct {
	Key, Winner, Surface, Path string
}

// computedWinner prefixes the winner of a value a COMPUTED leaf replaced: the user-scope inputs
// it is computed from follow it ("computed:profile", "computed:lsp_servers"), and nothing does
// for a leaf no input of the user's moves ("computed:"). The colon is what keeps it apart from
// an overlay's winner, a pack name: a pack reference may not contain one
// (packdecl.ValidPackName, through ValidBinName).
const computedWinner = "computed:"

// selectedWinner is the winner of a value the profile's SELECTION replaced: a computed key, but
// one written on the activation edge, so a pick of the user's after it stands (HC-D17) — which is
// what its remedy group says and the computed group's must not. Not under computedWinner's
// prefix, so no reader of that prefix takes it for a leaf the derive re-writes on every apply.
const selectedWinner = "selected:profile"

// splitOverwriteLabel splits one HostRenderResult.Overwrites entry into the key and its winner:
// "<key>" is the owning pack's managed layer (""), "<key> (config-overlay from <pack>)" the
// pack, "<key> (selected by your profile)" the profile's selection (selectedWinner), and
// "<key> (computed from your <inputs>)" or "<key> (computed by its pack)" a computed leaf
// (computedWinner plus the inputs, or alone). The computed spellings are the render's own
// constants, so the two packages cannot drift apart on them.
func splitOverwriteLabel(label string) (key, winner string) {
	const mark = " (config-overlay from "
	if i := strings.LastIndex(label, mark); i >= 0 && strings.HasSuffix(label, ")") {
		return label[:i], label[i+len(mark) : len(label)-1]
	}
	if k, ok := strings.CutSuffix(label, entrypoint.SelectedByProfileLabel); ok {
		return k, selectedWinner
	}
	if k, ok := strings.CutSuffix(label, entrypoint.ComputedByPackLabel); ok {
		return k, computedWinner
	}
	if i := strings.LastIndex(label, entrypoint.ComputedFromLabel); i >= 0 && strings.HasSuffix(label, ")") {
		return label[:i], computedWinner + label[i+len(entrypoint.ComputedFromLabel):len(label)-1]
	}
	return label, ""
}

// entryLossName reduces one HostRenderResult.EntryLosses string to the NAME of the entry it is
// about, which is the unit the count has to be keyed on.
//
// The strings are built by entrypoint's tableLosses as "<table>.<entry> (<what happened>)",
// and the TABLE is the half that differs between agents for one server: claude spells the
// table `mcpServers`, codex `mcp_servers`, opencode `mcp`. Counting the raw strings therefore
// reports three servers the user added by hand as nine losses — P1's worst repetition axis,
// and the only reason this reduction exists.
//
// The format is pinned by going through the real multi-agent render rather than by a literal
// (hostapplysurvey_test.go), so a change to tableLosses' wording breaks that test instead of
// silently inflating this count back to nine.
func entryLossName(loss string) string {
	name := loss
	if i := strings.Index(name, " ("); i >= 0 {
		name = name[:i]
	}
	if i := strings.LastIndex(name, "."); i >= 0 {
		name = name[i+1:]
	}
	return name
}

// entryLossTable is the TABLE half of one loss string — the key the surface's file keeps the
// table under — which is what a remedy has to name for that entry to be kept. The table is a
// top-level key and never holds a dot, so the first dot ends it; empty for a string not in
// tableLosses' form.
func entryLossTable(loss string) string {
	if i := strings.Index(loss, "."); i > 0 {
		return loss[:i]
	}
	return ""
}

// noteSkill records what would become of one skill BY NAME. The bigger fate wins, so a skill
// adopted at one destination and composed at four more is one adoption, not five facts.
func (s *hostApplySurvey) noteSkill(name string, fate skillFate) {
	if s == nil || name == "" {
		return
	}
	if s.skills == nil {
		s.skills = map[string]skillFate{}
	}
	if cur, seen := s.skills[name]; !seen || fate > cur {
		s.skills[name] = fate
	}
}

// noteDep records one declared dependency's finding, keyed by binary so two packs declaring
// `rg` are one dependency on one host with one remedy. A contribution naming no binary is
// counted separately: it has no key to deduplicate by, and it is NOT missing — nothing probed
// it.
//
// The WORSE state wins, and at equal states the finding that carries a remedy does: two packs
// can declare one binary with different install hints, and a group that states "no remedy"
// while a selected pack declares one would send the reader to fix a manifest that is fine.
func (s *hostApplySurvey) noteDep(bin string, f hostDepFinding) {
	if s == nil {
		return
	}
	if bin == "" {
		s.depsNoBin++
		return
	}
	if s.deps == nil {
		s.deps = map[string]hostDepFinding{}
	}
	cur, seen := s.deps[bin]
	s.deps[bin] = mergeDepFinding(cur, f, seen)
}

// noteLaunchPath records the launch PATH this run's dependency pre-flight read.
func (s *hostApplySurvey) noteLaunchPath(lp *hostpath.Launch) {
	if s == nil {
		return
	}
	s.launchPath = lp
}

// noteDepDeclarer records that pack declares bin as a dependency: a need (a `program` with no
// recipe) when need is true, a program it installs otherwise.
func (s *hostApplySurvey) noteDepDeclarer(bin, pack string, need bool) {
	if s == nil || bin == "" {
		return
	}
	if s.declarers == nil {
		s.declarers = map[string]*depDeclarers{}
	}
	d := s.declarers[bin]
	if d == nil {
		d = &depDeclarers{}
		s.declarers[bin] = d
	}
	d.note(pack, need)
}

// launchPATH is the launch PATH this run read: the one the pre-flight recorded, or — for a run
// that never reached it — a fresh resolution, which reads the same two inputs.
func (s *hostApplySurvey) launchPATH() *hostpath.Launch {
	if s != nil && s.launchPath != nil {
		return s.launchPath
	}
	return hostLaunchPath()
}

// MissLine is the miss line (host-agent-environment.md, HE-D17) for a binary this run looked
// up on the launch PATH and did not find — the program, the packs that declare it, the whole PATH
// searched and the `host_path` fix — and "" for any other binary, or in a jail. launch says whether
// it is a launch's line (the gate's), whose PATH is "this launch's".
//
// ABSENT, NOT ONLY MISSING: a program whose vendor publishes no build for this host
// (depUnpublished) is no blocker, since nothing could install it, but it was looked up on the same
// PATH and not found there — and `yolo host -- <it>` runs whatever that PATH holds (OQ-HE11 (a)).
// A copy the user built or installed themselves, in a folder that PATH lacks, is exactly what the
// line's `host_path` fix is for, so it prints here too (§4.2: it prints on every miss).
func (s *hostApplySurvey) MissLine(bin string, launch bool) string {
	if s == nil {
		return ""
	}
	if st := s.deps[bin].State; st != depMissing && st != depUnpublished {
		return ""
	}
	return s.launchPATH().MissLine(s.declarers[bin].miss(bin, launch))
}

// mergeDepFinding is THE rule for two declarations of one binary, and it is a function rather
// than four lines inside noteDep because the gate's offer now turns on the answer: whichever
// finding survives here is the one the prompt, the group and the verdict all read.
//
// The WORSE state wins — two packs disagreeing about `rg` is one missing dependency on one
// host. At equal states two tie-breaks, in order:
//
//   - an INSTALLABLE finding wins (the dependency rule / OQ-RO7). One pack declaring `rg`
//     as a `program` and
//     another as a `requires` means yolo does have an install to offer, and dropping to the
//     `requires` would refuse the run over a remedy it was holding.
//   - otherwise a finding carrying a REMEDY wins: a group stating "no remedy" while a selected
//     pack declares one sends the reader to fix a manifest that is fine.
func mergeDepFinding(cur, f hostDepFinding, seen bool) hostDepFinding {
	switch {
	case !seen, f.State > cur.State:
		return f
	case f.State != cur.State:
		return cur
	case f.installable() && !cur.installable():
		return f
	case cur.Remedy == "" && f.Remedy != "":
		return f
	}
	return cur
}

// noteInstalled records a binary the dependency gate installed this run, and updates the
// probe's answer to match: a dep the run just installed is PRESENT, so every count, group and
// line downstream states what is true after the install rather than what was true before it.
func (s *hostApplySurvey) noteInstalled(bin string) {
	if s == nil || bin == "" {
		return
	}
	s.installedDeps = append(s.installedDeps, bin)
	if f, ok := s.deps[bin]; ok {
		f.State, f.Remedy, f.Alt, f.NoRemedy = depPresent, "", "", ""
		s.deps[bin] = f
	}
}

// InstalledDeps names the binaries this run installed, in install order.
func (s *hostApplySurvey) InstalledDeps() []string {
	if s == nil {
		return nil
	}
	return s.installedDeps
}

// noteUnresolved records a configured pack that could not be resolved, and why.
func (s *hostApplySurvey) noteUnresolved(u unresolvedPack) {
	if s == nil {
		return
	}
	s.unresolvedPacks = append(s.unresolvedPacks, u)
}

// noteDecision records a question an --assert would ask here (see the decisions field).
func (s *hostApplySurvey) noteDecision(what string) {
	if s == nil {
		return
	}
	s.decisions = append(s.decisions, what)
}

// noteRetireDecision records the dropped-pack retire question (see retireDecision).
func (s *hostApplySurvey) noteRetireDecision(what string) {
	if s == nil {
		return
	}
	s.retireDecision = what
	s.decisions = append(s.decisions, what)
}

// BlockingDecisions is PendingDecisions without the dropped-pack retire and without the missing
// dependency: the questions whose blind answer could move or lose something, so an unattended apply
// must not run past them. The retire is left out because its decline keeps every path and key
// where it is; the missing dependency is left out because the launch gate does not run gateHostDeps
// (JHL-D1), so it is disclosed rather than asked.
func (s *hostApplySurvey) BlockingDecisions() []string {
	var out []string
	for _, d := range s.PendingDecisions() {
		if s != nil && s.retireDecision != "" && d == s.retireDecision {
			continue
		}
		if s != nil && s.gateLaunch && strings.Contains(d, "declared") && strings.Contains(d, "missing") {
			continue
		}
		out = append(out, d)
	}
	return out
}

// noteRetired records one disclosure line for a direct retire (see the retired field).
func (s *hostApplySurvey) noteRetired(line string) {
	if s == nil {
		return
	}
	s.retired = append(s.retired, line)
}

// Retired is what this apply's direct retire archived or removed, one line each.
func (s *hostApplySurvey) Retired() []string {
	if s == nil {
		return nil
	}
	return s.retired
}

// LaunchGate reports whether this survey belongs to the launch gate's write (nil-safe).
func (s *hostApplySurvey) LaunchGate() bool { return s != nil && s.gateLaunch }

// LaunchDeclinesAdoptions reports whether an adoption confirmation must be declined without asking
// (nil-safe): the gate's off-terminal write, where no question can reach anybody.
func (s *hostApplySurvey) LaunchDeclinesAdoptions() bool { return s != nil && s.declineAdoptions }

// noteSkippedAdoption records one path whose adoption the launch declined to take over.
func (s *hostApplySurvey) noteSkippedAdoption(path string) {
	if s == nil {
		return
	}
	s.skippedAdoptions = append(s.skippedAdoptions, path)
}

// SkippedAdoptions is every path whose adoption the launch declined (nil-safe).
func (s *hostApplySurvey) SkippedAdoptions() []string {
	if s == nil {
		return nil
	}
	return s.skippedAdoptions
}

// PendingDecisions is every question an --assert of this apply would put to a human, as one
// phrase each: the ones noted where the writing posture prompts, plus the two the survey already
// carries as facts — a missing declared dependency (the install offer, or its refusal) and a
// first apply that would drop entries of the user's (confirmHostLosses).
//
// It exists for the LAUNCH HOOK, which must never run an apply that would prompt: its output is
// not the user's to see, so a question there is a hang on a TTY, a silent "no" off one, and —
// for a missing dependency of another pack — a refusal of a launch that pack has nothing to do
// with. The hook asks this BEFORE writing, which is the only moment "render nothing" is
// available.
func (s *hostApplySurvey) PendingDecisions() []string {
	if s == nil {
		return nil
	}
	var out []string
	if bins := s.MissingDeps(); len(bins) > 0 {
		out = append(out, fmt.Sprintf("%d declared %s missing (%s) — an --assert offers to "+
			"install or refuses", len(bins), plural(len(bins), "dependency is", "dependencies are"),
			strings.Join(bins, ", ")))
	}
	if entries, surfaces := s.DroppedEntries(); s.FirstApply() && entries > 0 {
		out = append(out, fmt.Sprintf("a first apply would drop %d of your entries from %d %s",
			entries, surfaces, plural(surfaces, "config file", "config files")))
	}
	return append(out, s.decisions...)
}

// noteDroppedRetire records the dropped-pack retire a dry run found waiting: paths to archive and
// config keys to remove (see the retirePaths field).
func (s *hostApplySurvey) noteDroppedRetire(paths, keys int) {
	if s == nil {
		return
	}
	s.retirePaths += paths
	s.retireKeys += keys
}

// noteFilesRetire records one `files` retire result (see the filesRetires field).
func (s *hostApplySurvey) noteFilesRetire(r entrypoint.HostRenderResult) {
	if s == nil {
		return
	}
	s.filesRetires = append(s.filesRetires, r)
}

// FilesRetires are the `files` retire results this run produced, in report order.
func (s *hostApplySurvey) FilesRetires() []entrypoint.HostRenderResult {
	if s == nil {
		return nil
	}
	return s.filesRetires
}

// DroppedRetires is the dropped-pack retire a dry run found waiting: how many paths an --assert
// would archive and how many config keys it would remove, once answered `y`. Never part of
// Changes(): the launch gate does not count them.
func (s *hostApplySurvey) DroppedRetires() (paths, keys int) {
	if s == nil {
		return 0, 0
	}
	return s.retirePaths, s.retireKeys
}

// noteDeclinedRetire records a dropped-pack retire an --assert asked about and was answered `n`:
// the paths and config keys it kept (see the declinedPaths field).
func (s *hostApplySurvey) noteDeclinedRetire(paths, keys int) {
	if s == nil {
		return
	}
	s.declinedPaths += paths
	s.declinedKeys += keys
}

// DeclinedRetires is what an --assert's declined retire kept in the home: paths and config keys a
// pack no longer in `packs` left there. Never part of Changes().
func (s *hostApplySurvey) DeclinedRetires() (paths, keys int) {
	if s == nil {
		return 0, 0
	}
	return s.declinedPaths, s.declinedKeys
}

// retireWaiting is whether a dropped pack's output is still waiting to be retired.
func (s *hostApplySurvey) retireWaiting() bool {
	paths, keys := s.DroppedRetires()
	return paths+keys > 0
}

// UnresolvedPacks names the configured packs this run could not resolve, in config order.
func (s *hostApplySurvey) UnresolvedPacks() []unresolvedPack {
	if s == nil {
		return nil
	}
	return s.unresolvedPacks
}

func (s *hostApplySurvey) mark(set *map[string]bool, key string) {
	if *set == nil {
		*set = map[string]bool{}
	}
	(*set)[key] = true
}

// Changes reports whether an --assert would alter anything at all. This is the whole question
// the verdict block's table branches on.
func (s *hostApplySurvey) Changes() bool { return s != nil && len(s.Changed) > 0 }

// Summary is the DESTINATION roll-up, which is the launch gate's question and not the
// operator's: it counts the destinations a traversal visited
// (docs/reference/host-apply-staleness.md P6). The reader's counts are the ones below it — see
// hostapplyverdict.go.
func (s *hostApplySurvey) Summary() string {
	if s == nil {
		return "0 in sync, 0 would change"
	}
	return fmt.Sprintf("%d in sync, %d would change", s.InSync, len(s.Changed))
}

// ChangedOfKind counts the changed destinations one written kind owns.
func (s *hostApplySurvey) ChangedOfKind(kind string) int {
	if s == nil {
		return 0
	}
	n := 0
	for _, c := range s.Changed {
		if c.Kind == kind {
			n++
		}
	}
	return n
}

// ReplacedValues is the verdict block's "values of yours replaced": how many keys, in how many
// files.
func (s *hostApplySurvey) ReplacedValues() (keys, files int) {
	if s == nil {
		return 0, 0
	}
	return len(s.replacedKeys), len(s.replacedFiles)
}

// DroppedEntries is the verdict block's "MCP entries dropped", said as N entries from M
// surfaces.
func (s *hostApplySurvey) DroppedEntries() (entries, surfaces int) {
	if s == nil {
		return 0, 0
	}
	return len(s.droppedEntries), len(s.droppedFrom)
}

// SkillNames lists the skills with this fate, sorted — NAMES, because the remedy contract
// forbids a default view that drops a name from a loss group, and a sorted list is the only
// form a report can print twice and get the same answer.
func (s *hostApplySurvey) SkillNames(fate skillFate) []string {
	if s == nil {
		return nil
	}
	var out []string
	for name, f := range s.skills {
		if f == fate {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

// Deps is the verdict block's dependency count, three ways. "Not probed" is its own number and
// never folds into missing: the dependency rule point 6 rules that yolo may not call an
// environment unready on evidence it does not have.
//
// UNPUBLISHED is a fourth number rather than folded into any of those: a program whose vendor
// publishes no build for this host is probed (so not "not probed"), absent (so not "present") and
// uninstallable (so not "missing", which is a blocker).
//
// PRESENT LEAVES OUT A PROGRAM yolo's floor will not install or could not (FloorBlockedDeps). The
// pre-flight reads every program the floor answers for as present, the floor supplying it at the
// next --assert or launch, and the floor stage, which runs after it, is what finds that it will
// not, or did not. Counted present, it read "1 declared dependency present" under the verdict
// saying the floor would not install it.
func (s *hostApplySurvey) Deps() (present, missing, notProbed, unpublished int) {
	if s == nil {
		return 0, 0, 0, 0
	}
	for bin, f := range s.deps {
		switch f.State {
		case depPresent:
			if s.floorBlocked(bin) {
				continue
			}
			present++
		case depMissing:
			missing++
		case depUnpublished:
			unpublished++
		default:
			notProbed++
		}
	}
	return present, missing, notProbed + s.depsNoBin, unpublished
}

// floorBlocked is whether yolo's floor will not install bin, or could not.
func (s *hostApplySurvey) floorBlocked(bin string) bool {
	return slices.Contains(s.floorRefused, bin) || slices.Contains(s.floorFailed, bin)
}

// FloorBlockedDeps names, sorted, the declared dependencies yolo's floor answers for and will not
// install over a record a newer yolo wrote (refused), and those whose install an --assert tried and
// failed (failed): the counts' terms for the programs Deps leaves out of present.
func (s *hostApplySurvey) FloorBlockedDeps() (refused, failed []string) {
	if s == nil {
		return nil, nil
	}
	for bin, f := range s.deps {
		switch {
		case f.State != depPresent:
		case slices.Contains(s.floorRefused, bin):
			refused = append(refused, bin)
		case slices.Contains(s.floorFailed, bin):
			failed = append(failed, bin)
		}
	}
	sort.Strings(refused)
	sort.Strings(failed)
	return refused, failed
}

// UnpublishedDeps names the absent binaries whose vendor publishes no build for this host,
// sorted, for the verdict line that counts them.
func (s *hostApplySurvey) UnpublishedDeps() []string {
	if s == nil {
		return nil
	}
	var out []string
	for bin, f := range s.deps {
		if f.State == depUnpublished {
			out = append(out, bin)
		}
	}
	sort.Strings(out)
	return out
}

// MissingDeps names the binaries that are declared and absent, sorted. The verdict line names
// them rather than counting them (the verdict block): a blocker contributes its NAME, because
// the reader's next action is about that binary.
func (s *hostApplySurvey) MissingDeps() []string {
	if s == nil {
		return nil
	}
	var out []string
	for bin, f := range s.deps {
		if f.State == depMissing {
			out = append(out, bin)
		}
	}
	sort.Strings(out)
	return out
}

// MissingDepFinding returns the finding for one missing binary — the remedy the tier-3 group
// states once. Looked up by name rather than returned with MissingDeps so the sorted name list
// stays the one authority on WHICH binaries are missing.
func (s *hostApplySurvey) MissingDepFinding(bin string) hostDepFinding {
	if s == nil {
		return hostDepFinding{}
	}
	return s.deps[bin]
}

// ReplacedKeyNames lists the managed keys that would overwrite a value of the user's, sorted.
// The NAMES, because the remedy contract forbids a default view that drops a name from a loss
// group — and the user's own VALUES are never printed, at any verbosity, which is that
// section's other forbidden thing.
func (s *hostApplySurvey) ReplacedKeyNames() []string { return sortedSet(s, s.replacedKeys) }

// DroppedEntryNames lists the named-table entries that would be dropped, sorted and
// deduplicated across agents (see entryLossName for why the raw strings cannot be the unit) —
// those the declare-it remedy keeps, so not the gated ones (GatedEntryNames).
func (s *hostApplySurvey) DroppedEntryNames() []string {
	var out []string
	for _, name := range sortedSet(s, s.droppedEntries) {
		if !s.gatedEntries[name] {
			out = append(out, name)
		}
	}
	return out
}

// GatedEntryNames lists the declared servers that would be dropped because an agent's
// requires_env gate left them out, and how many surfaces they go from.
func (s *hostApplySurvey) GatedEntryNames() (names []string, surfaces int) {
	if s == nil {
		return nil, 0
	}
	return sortedSet(s, s.gatedEntries), len(s.gatedFrom)
}

// DroppedTables lists the (surface, table key) pairs that would lose an entry, sorted by
// surface and then key.
func (s *hostApplySurvey) DroppedTables() []droppedTable {
	if s == nil {
		return nil
	}
	out := make([]droppedTable, 0, len(s.droppedTables))
	for t := range s.droppedTables {
		out = append(out, t)
	}
	sortDroppedTables(out)
	return out
}

// DroppedComments is the remedy contract's comment class: how many surfaces would lose a
// comment. A loss with no remedy possible, and the one the verdict had no term for.
func (s *hostApplySurvey) DroppedComments() int {
	if s == nil {
		return 0
	}
	return len(s.commentSurfaces)
}

// CommentSurfaces names those surfaces, sorted.
func (s *hostApplySurvey) CommentSurfaces() []string { return sortedSet(s, s.commentSurfaces) }

// Adoptions is how many surfaces this run ADOPTED: the remedy contract's one-way door, and the
// one tier-3 class the verdict block had no term for at all (OQ-CO7 D3). It is the count the
// verdict needs to stop reporting an adopting run as a run that did nothing.
//
// IT IS NOT A SECOND SPELLING OF Changes(), and the two are kept apart deliberately
// (report-tiers.md's non-licence: the survey grows fields, it does not change what Changes()
// means). The launch gate reads Changes() to decide whether a home needs an apply; an adoption
// is something a completed apply DID, so folding it in would make a settled home look pending
// to the gate forever.
//
// ASSERT-ONLY, which is why the dry run's machine document carries no field for it: a render
// that writes nothing archives nothing (see HostRenderResult.Archived's own docstring), so a
// number here in a dry run could only ever be zero, and a field that is a constant is not data.
func (s *hostApplySurvey) Adoptions() int {
	if s == nil {
		return 0
	}
	return len(s.adoptedSurfaces)
}

// sortedSet is the one nil-safe reader for the survey's name sets: a sorted list is the only
// form a report can print twice and get the same answer.
func sortedSet(s *hostApplySurvey, set map[string]bool) []string {
	if s == nil {
		return nil
	}
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// FirstApply reports whether any surface this run rendered has no provenance record — yolo has
// never asserted it in this home. It is what turns the losses above into a prompt on --assert.
func (s *hostApplySurvey) FirstApply() bool { return s != nil && s.firstApply }

// FailedPacks names the packs whose render errored this run.
func (s *hostApplySurvey) FailedPacks() []string {
	if s == nil {
		return nil
	}
	return s.failedPacks
}
