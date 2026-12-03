package cli

// hostapplyjson.go is `yolo host apply --format json`: the dry run's report as data
// (docs/reference/report-tiers.md machine consumers, machine consumers).
//
// # Why an acting verb emits one at all
//
// self-documenting-cli.md's requirement 7 — *anything that reports state must emit
// machine-readable output on request* — comes with a non-licence: *an acting verb refuses the
// flag rather than growing a second output mode*. `yolo host apply` is both, and the standard
// did not anticipate that: its DEFAULT POSTURE writes nothing and its whole output is "what
// would change". [OQ-RO4] rules the split by POSTURE rather than by verb — the dry run emits
// the document, `--assert` refuses it (exit 2, stdout empty, the refusal this file's caller
// makes) — and the argument is the standard's own rationale, that agents are the primary
// operators and an in-jail agent cannot read the host by hand. The one report that tells such
// an agent what a host render would do to its own home must not be prose to scrape.
//
// # It is a RECORDING, not a second traversal
//
// The document is the SURVEY (hostapplysurvey.go): the same single observe pass the text
// report and the launch gate read, with its human output discarded through outfmt.Sink. A
// second traversal of the written kinds would be a second model of what an apply does, free
// to drift out of step with the apply it describes — the shape AGENTS.md records this repo as
// having shipped five times. Two consequences worth knowing: every field below is something
// the survey already had to know to print its verdict, and a fact the text report cannot
// state is not available here either.
//
// # What it deliberately does not carry
//
// THE KIND-REFUSAL PROSE. The document names the kinds that do not apply at this notch, and the
// ones `yolo host --` delivers at launch, and stops there, because rationale is not data (the report vocabulary): the reasons live in the
// manual, under a drift gate, and no terminal view prints them at any verbosity either.
//
// THE USER'S OWN VALUES — the remedy contract's first forbidden thing, in every view: a config
// value can be a credential, and a document gets pasted into a bug report exactly as a
// transcript does. The document names the KEYS that would be replaced and the ENTRIES that
// would be dropped, never what is in them.

import (
	"encoding/json"
	"fmt"
	"io"
	"os"

	"github.com/mschulkind-oss/yolo-jail/internal/dirmap"
	"github.com/mschulkind-oss/yolo-jail/internal/outfmt"
	"github.com/mschulkind-oss/yolo-jail/internal/version"
)

// hostApplyDoc is one `yolo host apply --format json` document.
type hostApplyDoc struct {
	Version string `json:"version"`
	// Posture is always "dry-run": it is the only posture that emits a document, and stating
	// it is what keeps a consumer from having to remember that.
	Posture string `json:"posture"`
	Home    string `json:"home"`
	// Outcome is the verdict block's verdict as a stable token (hostApplyOutcome); Verdict is the
	// same decision as the sentence the text form prints. Both, because the token is what a
	// consumer branches on and the sentence is what it shows a human when it stops.
	Outcome string `json:"outcome"`
	Verdict string `json:"verdict"`
	// FirstApply is whether yolo has never asserted a surface in this home — the flag that
	// turns every loss below into a confirmation prompt on --assert.
	FirstApply bool `json:"first_apply"`
	// Autonomy is the posture this notch renders ("guarded"), or absent when no pack
	// declares the kind.
	Autonomy string `json:"autonomy,omitempty"`
	// InapplicableKinds names the contribution kinds this notch does nothing with. Names
	// only — see the header.
	InapplicableKinds []string `json:"inapplicable_kinds"`
	// AtLaunchKinds names the contribution kinds `yolo host -- <program>` delivers and this
	// command writes no file for (report-tiers.md's AT LAUNCH ONLY). A kind may be in both lists,
	// each for its own contributions (a loophole with a doorway, and one whose only client is a
	// container). Names only.
	AtLaunchKinds []string `json:"at_launch_kinds"`
	// FailedPacks are the packs whose render errored. A blocker that decides the outcome, and
	// the reason every count below may be missing a pack's worth of surfaces.
	FailedPacks []string `json:"failed_packs"`
	// FailedStages are the stages that failed where no pack's render can be named
	// (stageSkills, …): a blocker that decides the outcome, `incomplete`, or `refused` for
	// "inputs" (stageInputs), over which an --assert writes nothing. Or `refused` for
	// "host_management" (stageHostManagement), alone: host_management is "none", written or
	// unset, or the retired "assert", so the apply refused before it surveyed anything — every
	// count is zero, every other list empty, and first_apply false because no surface was read.
	FailedStages []string `json:"failed_stages"`
	// UnresolvedPacks are the configured packs this run could not resolve, each with the
	// resolver's reason. Non-empty means outcome `refused`: an --assert writes nothing.
	UnresolvedPacks []unresolvedPack   `json:"unresolved_packs"`
	Counts          hostApplyDocCounts `json:"counts"`
	// Destinations are the ones an --assert WOULD CHANGE, with the tier each states. The
	// settled ones are counted rather than listed, for the same reason the text report counts
	// them: the survey holds a tally, not a list (70 of the measured home's 76 "changes" were
	// fourteen skills counted once per agent directory).
	Destinations []hostApplyDocDestination `json:"destinations"`
	// Groups are the remedy contract's tier-3 groups — every loss and blocker, grouped by remedy
	// key, each with its class and its pasteable fix.
	Groups []hostApplyDocGroup `json:"groups"`
	// HostFloor is the host agent floor stage (host-agent-environment.md, "When the floor installs"), the rows the text
	// report prints for it: every program the selected packs declare, with its disposition and
	// what an --assert would do about it, and every entry an --assert would remove.
	HostFloor []hostApplyDocFloorEntry `json:"host_floor"`
	// AgentDirectories carries visible directory-map findings from the post-verdict pass
	// (docs/reference/agent-directory-map.md, Each verb). Never alters the verdict or exit code.
	AgentDirectories []dirmap.Finding `json:"agent_directories,omitempty"`
}

// hostApplyDocFloorEntry is one host agent floor row.
type hostApplyDocFloorEntry struct {
	Bin string `json:"bin"`
	// Pack is the selected pack that declares it; absent for an entry no selected pack does.
	Pack string `json:"pack,omitempty"`
	// Disposition is the floor entry disposition ("provisioned", "missing", "no floor entry"), or
	// "deselected" for an entry the floor no longer keeps (its pack deselected, or `host_floor` now
	// leaving it out), which an --assert removes.
	Disposition string `json:"disposition"`
	// Action is what an --assert would do: "none", "would install", "would remove", or "would
	// refuse" for an entry whose record a newer yolo wrote, which it does not install over
	// (Reason says so and names `yolo update`).
	Action string `json:"action"`
	// Reason is why, when the action or the disposition has one.
	Reason string `json:"reason,omitempty"`
	// Version is the installed version of a provisioned entry.
	Version string `json:"version,omitempty"`
	// Launcher is where the floor's bin/<bin> is or would be.
	Launcher string `json:"launcher,omitempty"`
}

// hostApplyDocCounts is the verdict block's count block. Every field counts what the reader
// cares about (P6) — files, skills, keys, entries, binaries — and never the destinations a loop
// visited.
type hostApplyDocCounts struct {
	ConfigFilesChanged int `json:"config_files_changed"`
	SkillsAdopted      int `json:"skills_adopted"`
	SkillsComposed     int `json:"skills_composed"`
	SkillsRetired      int `json:"skills_retired"`
	BriefingsChanged   int `json:"briefing_destinations_changed"`
	FilesChanged       int `json:"delivered_files_changed"`
	WrapperDirsChanged int `json:"wrapper_directories_changed"`
	// InSync is the survey's own count and carries the survey's own meaning: destinations an
	// --assert would leave exactly as they are, INCLUDING ones the render skipped or refused.
	// Named as the survey names it rather than "compared and unchanged", which would be a
	// claim the render did not make (P6).
	InSync                     int `json:"destinations_in_sync"`
	ValuesReplaced             int `json:"values_replaced"`
	FilesWithReplacedValues    int `json:"files_with_replaced_values"`
	EntriesDropped             int `json:"entries_dropped"`
	SurfacesWithDroppedEntries int `json:"surfaces_with_dropped_entries"`
	SurfacesLosingComments     int `json:"surfaces_losing_comments"`
	DependenciesPresent        int `json:"dependencies_present"`
	DependenciesMissing        int `json:"dependencies_missing"`
	// DependenciesNotProbed is its own number and never folds into missing: yolo may not call
	// an environment unready on evidence it does not have (the dependency rule, point 6).
	DependenciesNotProbed int `json:"dependencies_not_probed"`
	// DependenciesUnpublished counts the absent programs whose vendor publishes no build for this
	// host: not missing (nothing could install them), so never a blocker.
	DependenciesUnpublished int `json:"dependencies_unpublished"`
	// DependenciesFloorRefused counts the programs yolo's floor answers for and will not install
	// over a record a newer yolo wrote: not present, since nothing installs them until the user
	// acts on the step the verdict names, so never in dependencies_present.
	DependenciesFloorRefused int `json:"dependencies_floor_refused"`
	// DroppedPackPathsToRetire and DroppedPackKeysToRetire are the dropped-pack retire still
	// waiting: the paths an --assert would archive and the config keys it would remove, once
	// answered `y`, for packs no longer in `packs`. Not destinations: the launch gate does not
	// count them (hostApplySurvey.retirePaths), so they are not in `destinations` either.
	DroppedPackPathsToRetire int `json:"dropped_pack_paths_to_retire"`
	DroppedPackKeysToRetire  int `json:"dropped_pack_keys_to_retire"`
}

// hostApplyDocDestination is one destination an --assert would alter.
type hostApplyDocDestination struct {
	Kind    string `json:"kind"`
	Surface string `json:"surface"`
	Path    string `json:"path"`
	// Tier is the report tier as a number: 2 for a run fact, 3 for a loss.
	Tier int `json:"tier"`
	// Action is the report vocabulary's word. Always "would change" here — the document is the dry
	// run's, and these are the destinations that would.
	Action string `json:"action"`
}

// hostApplyDocGroup is one tier-3 group: what is lost or blocked, whose it is, and the fix.
type hostApplyDocGroup struct {
	// Class is which of the remedy contract's classes this is (remedyClass*).
	Class string `json:"class"`
	// Key is the remedy key the group is grouped ON — the config key, the local-pack path,
	// the missing binary — or absent for a group whose fix does not exist.
	Key      string   `json:"key,omitempty"`
	Headline string   `json:"headline"`
	Items    []string `json:"items"`
	// Remedy is the pasteable fix, once for the whole group; Alt a second route to it.
	Remedy string `json:"remedy,omitempty"`
	Alt    string `json:"alt,omitempty"`
	// NoRemedy is why there is none, for the classes that have none. Mutually exclusive with
	// Remedy — a group states one or the other, never both and never neither.
	NoRemedy string `json:"no_remedy,omitempty"`
	// Miss is a missing dependency's miss line: the PATH yolo searched and the `host_path` fix
	// (host-agent-environment.md, the miss line). Absent for every other class.
	Miss string `json:"miss,omitempty"`
}

// buildHostApplyDoc renders a finished observe pass's survey as the document.
//
// write is not a parameter: only the dry run emits one ([OQ-RO4]), so the posture is a
// constant here and hostApplyOutcome/hostApplyVerdict are asked the dry run's question.
func buildHostApplyDoc(s *hostApplySurvey) hostApplyDoc {
	home := s.Home()
	replacedKeys, replacedFiles := s.ReplacedValues()
	droppedEntries, droppedFrom := s.DroppedEntries()
	present, missing, notProbed, unpublished := s.Deps()
	floorRefused, _ := s.FloorBlockedDeps()
	retirePaths, retireKeys := s.DroppedRetires()

	doc := hostApplyDoc{
		Version:    version.Get(""),
		Posture:    "dry-run",
		Home:       home,
		Outcome:    hostApplyOutcome(s, false),
		Verdict:    hostApplyVerdict(s, false),
		FirstApply: s.FirstApply(),
		Autonomy:   s.AutonomyPosture(),
		Counts: hostApplyDocCounts{
			ConfigFilesChanged:         s.ChangedOfKind("config"),
			SkillsAdopted:              len(s.SkillNames(skillAdopted)),
			SkillsComposed:             len(s.SkillNames(skillComposed)),
			SkillsRetired:              len(s.SkillNames(skillRetired)),
			BriefingsChanged:           s.ChangedOfKind("briefing"),
			FilesChanged:               s.ChangedOfKind("files"),
			WrapperDirsChanged:         s.ChangedOfKind("host_wrappers"),
			InSync:                     s.InSync,
			ValuesReplaced:             replacedKeys,
			FilesWithReplacedValues:    replacedFiles,
			EntriesDropped:             droppedEntries,
			SurfacesWithDroppedEntries: droppedFrom,
			SurfacesLosingComments:     s.DroppedComments(),
			DependenciesPresent:        present,
			DependenciesMissing:        missing,
			DependenciesNotProbed:      notProbed,
			DependenciesUnpublished:    unpublished,
			DependenciesFloorRefused:   len(floorRefused),
			DroppedPackPathsToRetire:   retirePaths,
			DroppedPackKeysToRetire:    retireKeys,
		},
		// `[]`, never `null`, for every list: a consumer looping over one should not have to
		// special-case the run that found nothing — which is the same rule that makes a
		// zero-packs run emit a document at all rather than nothing (machine consumers).
		InapplicableKinds: emptyIfNil(s.InapplicableKinds()),
		AtLaunchKinds:     emptyIfNil(s.AtLaunchKinds()),
		FailedPacks:       emptyIfNil(s.FailedPacks()),
		FailedStages:      emptyIfNil(s.StageFailures()),
		UnresolvedPacks:   append([]unresolvedPack{}, s.UnresolvedPacks()...),
		Destinations:      []hostApplyDocDestination{},
		Groups:            []hostApplyDocGroup{},
		HostFloor:         append([]hostApplyDocFloorEntry{}, s.floor...),
	}
	for _, c := range s.Changed {
		doc.Destinations = append(doc.Destinations, hostApplyDocDestination{
			Kind: c.Kind, Surface: c.Surface, Path: c.Path,
			Tier: int(c.Tier), Action: "would change",
		})
	}
	// THE SAME GROUPS THE TEXT REPORT PRINTS, from the same builder: the remedy contract is that
	// no default view omits a loss or a blocker, and a document assembling its own groups
	// would be a second place for that contract to hold or fail.
	for _, g := range hostApplyRemedyGroups(s, home, false) {
		doc.Groups = append(doc.Groups, hostApplyDocGroup{
			Class: g.Class, Key: g.Key, Headline: g.Headline,
			Items: emptyIfNil(g.Items), Remedy: g.Remedy, Alt: g.Alt, NoRemedy: g.NoRemedy,
			Miss: g.Miss,
		})
	}
	if len(s.AgentDirectoryFindings) > 0 {
		doc.AgentDirectories = append([]dirmap.Finding(nil), s.AgentDirectoryFindings...)
	}
	return doc
}

// emptyIfNil is the `[]`-not-`null` rule, in one place.
func emptyIfNil(in []string) []string {
	if in == nil {
		return []string{}
	}
	return in
}

// emitHostApplyDoc writes the document to out and returns rc unchanged.
//
// It takes and returns the exit code for the reason `yolo check`'s finish does: a caller that
// remembers to emit on the happy path and forgets on an early return produces exactly the
// silence a machine consumer cannot diagnose. The dry run exits 0 whatever it finds
// ([OQ-RO5]) — its output IS the finding — so a non-zero here is the apply reporting a
// problem of its OWN, and the document still goes out beside it.
func emitHostApplyDoc(out, errw io.Writer, format string, s *hostApplySurvey, rc int) int {
	if !outfmt.IsJSON(format) {
		return rc
	}
	return writeHostApplyDoc(out, errw, buildHostApplyDoc(s), rc)
}

// refusedHostApplyDoc is the dry run's document for an apply the host_management gate refused
// before any stage ran (refuseHostManagement, stageHostManagement): the posture, the home, outcome
// `refused` with verdict as its sentence, and nothing else, because nothing was surveyed — every
// list `[]`, never `null`, by the rule buildHostApplyDoc states, and every count zero.
//
// It is the one document not built from a survey, and that is not a second model of the apply:
// there is no traversal to describe, and a consumer asking for the dry run's data on a home where
// the apply refuses is owed the document that says so — the fresh home being one, since the
// unset key is "none" (OQ-CO14) — rather than an empty stdout beside prose.
func refusedHostApplyDoc(home, verdict string) hostApplyDoc {
	return hostApplyDoc{
		Version:           version.Get(""),
		Posture:           "dry-run",
		Home:              home,
		Outcome:           outcomeRefused,
		Verdict:           verdict,
		InapplicableKinds: []string{},
		AtLaunchKinds:     []string{},
		FailedPacks:       []string{},
		FailedStages:      []string{stageHostManagement},
		UnresolvedPacks:   []unresolvedPack{},
		Destinations:      []hostApplyDocDestination{},
		Groups:            []hostApplyDocGroup{},
		HostFloor:         []hostApplyDocFloorEntry{},
	}
}

// emitRefusedHostApplyDoc writes refusedHostApplyDoc for the invoking user's home to out and
// returns rc unchanged, as emitHostApplyDoc does: the refusal's exit code stands, and the
// document goes out beside it.
func emitRefusedHostApplyDoc(out, errw io.Writer, verdict string, rc int) int {
	home, _ := os.UserHomeDir() // the home the survey would have carried (applyHostSurveyed)
	return writeHostApplyDoc(out, errw, refusedHostApplyDoc(home, verdict), rc)
}

// writeHostApplyDoc encodes doc to out and returns rc, or 1 when the encoding fails.
func writeHostApplyDoc(out, errw io.Writer, doc hostApplyDoc, rc int) int {
	enc, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		fmt.Fprintf(errw, "yolo host apply: encoding the report failed: %v\n", err)
		return 1
	}
	fmt.Fprintln(out, string(enc))
	return rc
}
