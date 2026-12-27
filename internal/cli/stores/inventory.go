package stores

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/brokeraudit"
	"github.com/mschulkind-oss/yolo-jail/internal/durable"
	"github.com/mschulkind-oss/yolo-jail/internal/hostcas"
	"github.com/mschulkind-oss/yolo-jail/internal/macosuser"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/prune"
	"github.com/mschulkind-oss/yolo-jail/internal/richtext"
	"github.com/mschulkind-oss/yolo-jail/internal/sharedartifacts"
	"github.com/mschulkind-oss/yolo-jail/internal/storegc"
)

// Sizing says HOW a size figure was obtained. It is printed beside every number
// this command emits, which is the discipline the whole design is built on:
// "No figure is ever printed without saying how it was obtained."
type Sizing string

const (
	// SizingMeasured — walked or queried in this run, complete.
	SizingMeasured Sizing = "measured"
	// SizingPartial — the walk hit its budget or skipped an unreadable subtree.
	// Bytes is a LOWER BOUND and is rendered as one.
	SizingPartial Sizing = "partial"
	// SizingCached — carried over from a recorded sample rather than walked now.
	// Reserved for the cheap-probe path the housekeeping slot will feed; nothing
	// emits it yet, and the renderer labels it with the sample's date when
	// something does.
	SizingCached Sizing = "cached"
	// SizingAbsent — the store does not exist here. Size 0, and NOT an error: a
	// fresh machine has almost none of these.
	SizingAbsent Sizing = "absent"
	// SizingUnknown — it exists and could not be read. Never 0: reporting zero
	// for a store you could not read is the defect this value exists to prevent.
	SizingUnknown Sizing = "unknown"
)

// Verdict is the plain answer to "can yolo reclaim this at all?" — the column
// that makes a store nothing owns as legible as one that is swept.
type Verdict string

const (
	// VerdictYolo — yolo has a reclaimer for it and may run it.
	VerdictYolo Verdict = "yolo"
	// VerdictHuman — the bytes are reclaimable, but only by the user: yolo has
	// no evidence it owns them, or no reclaimer covers them.
	VerdictHuman Verdict = "human"
	// VerdictNotOurs — not yolo's bytes at all.
	VerdictNotOurs Verdict = "not yolo's"
)

// Reclaimer names what would reclaim a store and what runs it. Func is an
// EXPORTED SYMBOL of internal/prune or internal/capture — a name a reader can
// grep — and TestEveryNamedReclaimerExists parses those packages to prove each
// one still does, so this table cannot quietly outlive the function it names.
// An empty Func means the honest "none".
type Reclaimer struct {
	Func    string `json:"func,omitempty"`
	Detail  string `json:"detail,omitempty"`
	Trigger string `json:"trigger,omitempty"`
	// Command is the one command a user runs to reclaim this row, as a structured
	// field beside Trigger's prose so the two cannot drift (SB-D7). A row gets a
	// `yolo prune` command only when `yolo prune` actually runs its reclaimer, and
	// the row's reclaim_command is copied from it (finishOwnership). "" is the
	// honest none. Not in JSON: Store.ReclaimCommand is the JSON field.
	Command string `json:"-"`
}

// pruneApply is the command a default `yolo prune` pass runs: the one a
// prune-wired reclaimer's Command names unless it needs a flag of its own.
const pruneApply = "yolo prune --apply"

// setupsPruneCommand and unifiedHomePruneCommand are the opt-in age prunes the
// two workspace-state rows name. <days> is the user's own cutoff, so the
// command is a template, not something yolo runs by itself.
const (
	setupsPruneCommand      = "yolo prune --workspace-setups-age <days> --apply"
	unifiedHomePruneCommand = "yolo prune --workspace-unified-home-age <days> --apply"
)

// none is the reclaimer of every store nothing reclaims — the class §5.5 exists
// to surface.
func none() Reclaimer { return Reclaimer{} }

// Dead is the --age accounting for one store: how much of it is older than the
// cutoff. Coverage is a separate question (the Reclaimer column) — these bytes
// are old, not necessarily reclaimable.
type Dead struct {
	Bytes         int64   `json:"bytes"`
	Files         int     `json:"files"`
	OlderThanDays float64 `json:"older_than_days"`
}

// Growth is a rate derived from the sample ledger, with the window it was
// measured over. The window is part of the figure, never a footnote.
type Growth struct {
	BytesPerDay int64     `json:"bytes_per_day"`
	Days        float64   `json:"days"`
	Since       time.Time `json:"since"`
	Samples     int       `json:"samples"`
}

// Store is one row of the inventory.
type Store struct {
	// Key is the stable ledger key. It names the sample file, so renaming one
	// silently starts a store's history over — which is why keys are literals
	// here rather than derived from a display name.
	Key     string `json:"key"`
	Section string `json:"section"`
	Name    string `json:"name"`
	Path    string `json:"path"`
	// Confinement is the technology a technology-bound row belongs to ("podman",
	// "apple-container"); "" for a row of the whole machine, which appears once
	// (named-setups.md §12.5).
	Confinement string `json:"confinement,omitempty"`

	Sizing Sizing `json:"sizing"`
	Bytes  int64  `json:"bytes"`
	Files  int    `json:"files,omitempty"`
	// Count/CountLabel carry a count-shaped store's own unit (images, paths,
	// tars) beside its bytes, because "4 rows" is the actionable half of the
	// untagged-image row and a byte total alone would hide it.
	Count      int    `json:"count,omitempty"`
	CountLabel string `json:"count_label,omitempty"`
	Reason     string `json:"reason,omitempty"`
	Unreadable int    `json:"unreadable_subtrees,omitempty"`
	Elapsed    string `json:"elapsed,omitempty"`

	Dead      *Dead     `json:"dead,omitempty"`
	Growth    *Growth   `json:"growth,omitempty"`
	Reclaimer Reclaimer `json:"reclaimer"`
	Verdict   Verdict   `json:"verdict"`
	// Owner is who may reclaim these bytes: "yolo" (a yolo-managed row), "user"
	// (the user decides), or "host (<tool>)" / "host (<runtime>)" (another
	// program's bytes). Never empty on an inventoried row (SB-D7).
	Owner string `json:"owner"`
	// ReclaimCommand is the one command that reclaims the row, or "" when there is
	// no single safe one. It never names a command yolo does not run (SB-D7).
	ReclaimCommand string `json:"reclaim_command,omitempty"`
	// Aggregate marks a row whose bytes are the sum of other rows (state.cache
	// sums cache/*). Budget ranking skips it so no bytes count twice (SB-D8).
	Aggregate bool `json:"-"`
	// Note is the row's own sentence — why yolo declines, what the number counts,
	// what a user may run instead. Printed under the table, never truncated.
	Note string `json:"note,omitempty"`
	// Budget is this store's advisory budget status, present only when [stores] sets one for it
	// (SB-D6). It annotates the row and never drives a deletion (OQ-SB1).
	Budget *StoreBudget `json:"budget,omitempty"`
}

// Report is one run's whole inventory.
type Report struct {
	// Schema names the document and its version (named-setups.md §12.5).
	Schema      string    `json:"schema"`
	GeneratedAt time.Time `json:"generated_at"`
	// Frame is "host" or "in-jail". THE HEADER STATES WHICH MACHINE'S VIEW IT
	// MEASURED, and this is not cosmetic: paths.GlobalCache() resolves to the
	// host's tree for a host yolo and to a jail's own for an in-jail one, and
	// reading that expression in the wrong frame is what produced a wrong
	// retraction in the design corpus (§5.5).
	Frame     string `json:"frame"`
	FrameNote string `json:"frame_note"`
	// Complete is true when every source listed or is not installed; Sources is each one's
	// answer, `yolo ps`'s (named-setups.md §12.4).
	Complete bool         `json:"complete"`
	Sources  []SourceJSON `json:"sources"`
	Budget   string       `json:"walk_budget"`
	Stores   []Store      `json:"stores"`
	Notes    []string     `json:"notes,omitempty"`
	// Maintenance is the capture store's maintenance state; absent when no snapshot seam was given.
	Maintenance *storegc.Inspection `json:"maintenance,omitempty"`

	// Recorded is how many ledger lines this run wrote (0 with --no-record).
	Recorded   int      `json:"recorded"`
	SamplesDir string   `json:"samples_dir,omitempty"`
	RecordErrs []string `json:"record_errors,omitempty"`

	// OverBudgetCount is how many budgeted stores are "over" (SB-D9). A count, not an exit code:
	// yolo stores exits 0 whatever it finds.
	OverBudgetCount int `json:"over_budget_count"`
	// LowHeadroom is true when any probed filesystem is under its floor (SB-D8).
	LowHeadroom bool `json:"low_headroom"`
	// Headroom is one entry per deduplicated filesystem holding a probed root (SB-D9).
	Headroom []FilesystemHeadroom `json:"headroom,omitempty"`
}

// Section names, in print order.
const (
	SectionState     = "yolo's state dir"
	SectionMiseStore = "configured mise store"
	SectionCache     = "shared cache"
	SectionAlias     = "host caches this jail aliases"
	SectionImages    = "container image store"
	// SectionVolumes is the podman scratch volumes (internal/prune/scratchvolumes.go):
	// every jail's /tmp, /var/tmp and nested container store, which are disk-backed and
	// outlive the jail by as long as their deletion takes.
	SectionVolumes = "container scratch volumes"
	// SectionToolDisks is Apple Container's tool disks (internal/prune/misevolumes.go): each
	// workspace's /mise, a disk of its own there (OQ-MB1), and the one every jail shared before.
	SectionToolDisks = "Apple Container tool disks (/mise, one per workspace)"
	SectionNix       = "yolo's own /nix/store outputs"
)

// Inventory measures every store and returns the report. It never mutates
// anything: the ledger write is Run's, gated on --no-record, and deliberately
// not reachable from here.
func Inventory(o Options) Report {
	fillDefaults(&o)
	rt := o.SelectedRuntime()
	// Asked ONCE: every machine-wide row that names what `yolo prune` here does reads this
	// answer, so no two rows of one report can be about different setups.
	o.SelectedRuntime = func() string { return rt }
	rep := Report{
		Schema:      StoresSchema,
		GeneratedAt: o.Now().UTC(),
		Frame:       "host",
		FrameNote:   "these are this HOST's stores",
		Complete:    complete(o),
		Sources:     sourcesJSON(o),
		Budget:      o.Budget.String(),
	}
	if o.InJail() {
		rep.Frame = "in-jail"
		rep.FrameNote = "these are THIS JAIL's own stores — the host's are a different, usually much larger tree"
	}

	cacheRows := cacheStores(o)
	rep.Stores = append(rep.Stores, stateStores(o, cacheRows)...)
	rep.Stores = append(rep.Stores, externalMiseStores(o)...)
	rep.Stores = append(rep.Stores, runAsYouMiseStores(o)...)
	rep.Stores = append(rep.Stores, cacheRows...)
	rep.Stores = append(rep.Stores, aliasStores(o)...)
	// The technology-bound sections, once per container source that listed (§12.5).
	for _, src := range listedContainerSources(o) {
		rep.Stores = append(rep.Stores, tagTechnology(imageStores(o, src), src)...)
		rep.Stores = append(rep.Stores, tagTechnology(scratchStores(o, src), src)...)
		rep.Stores = append(rep.Stores, tagTechnology(toolDiskStores(o, src), src)...)
	}
	rep.Stores = append(rep.Stores, durableStores(o)...)
	rep.Stores = append(rep.Stores, packWorktreeStores(o)...)
	rep.Stores = append(rep.Stores, workspaceSetupStores(o)...)
	rep.Stores = append(rep.Stores, workspaceUnifiedHomeStores(o)...)
	rep.Stores = append(rep.Stores, rescueStores(o)...)
	rep.Stores = append(rep.Stores, freshHomeStores(o)...)
	rep.Stores = append(rep.Stores, macosUserStores(o)...)
	rep.Stores = append(rep.Stores, podmanWorkloadsStores(o)...)
	rep.Stores = append(rep.Stores, nixStores(o, rt)...)
	for i := range rep.Stores {
		finishOwnership(&rep.Stores[i])
	}
	attachBudgets(&rep, o.StoresConfig.Budgets)
	rep.Headroom, rep.LowHeadroom = probeHeadroom(o, rep)
	return rep
}

// finishOwnership gives every row its owner and reclaim command where a
// constructor left them unset: a yolo-verdict row is "yolo", a user-verdict row
// is "user", and the reclaim command is the row's own Reclaimer.Command. The
// constructors that name another owner's command (aliasStores, imageStores'
// images.other) set both first, so this never overwrites them (SB-D7).
func finishOwnership(s *Store) {
	if s.ReclaimCommand == "" {
		s.ReclaimCommand = s.Reclaimer.Command
	}
	if s.Owner != "" {
		return
	}
	switch s.Verdict {
	case VerdictYolo:
		s.Owner = "yolo"
	case VerdictHuman:
		s.Owner = "user"
	default:
		s.Owner = "host"
	}
}

// aliasStores inventories L9's host-CAS aliases — one row per recognised
// content-addressed host cache, aliased or not
// (docs/reference/disk-footprint.md OQ-BF10).
//
// IT IS ITS OWN SECTION, AND THAT IS THE ANTI-DOUBLE-COUNT. These bytes belong
// to the HOST USER, not to yolo, so they must never join the shared-cache
// section: stateStores sums that section into the state dir's `cache/` row, and
// a 27 G host store folded in there would inflate yolo's own footprint by a tree
// yolo does not own and cannot reclaim. A separate section is summed by nothing.
//
// The verdict is NOT YOLO'S for the same reason, which also keeps the row out of
// the "what nothing reclaims" list (renderText filters on VerdictHuman): the
// whole point of the list is bytes the USER could decide about on yolo's behalf,
// and offering to reclaim another owner's build cache is exactly what §5.5's
// forbidden list rules out.
//
// The STRANDED private copy is not a row of its own. It is inside the
// `cache/<tool>` row of the section above — the alias mounts over it in place —
// so a second row would report the same bytes twice within one report. Each row's
// note names the path and what reclaims it instead.
func aliasStores(o Options) []Store {
	var out []Store
	for _, d := range o.HostCAS() {
		s := Store{
			Key:        "alias." + d.Store.Name,
			Section:    SectionAlias,
			Name:       aliasLabel(d),
			Path:       d.Source,
			Reclaimer:  Reclaimer{Detail: "the host user's own store; yolo never reclaims it"},
			Verdict:    VerdictNotOurs,
			CountLabel: "",
			Owner:      "host (" + d.Store.Tool + ")",
		}
		if d.Source == "" {
			// No host cache root resolved, so there is no path this row could be
			// about. Naming the store and the reason is still the useful answer.
			s.Path = "(no host cache directory resolved)"
			s.Sizing = SizingAbsent
			s.Note = "not aliased: " + d.Reason
			out = append(out, s)
			continue
		}
		if d.Source != "" {
			s.ReclaimCommand = strings.ReplaceAll(d.Store.ReclaimCommand, "<path>", d.Source)
		}
		sizeStore(&s, d.Source, o)
		if d.Darwin && d.Aliased {
			s.Note = darwinAliasNote(o, d)
			out = append(out, s)
			continue
		}
		stranded := d.Stranded
		if stranded == "" {
			// A per-workspace root (~/.local, ~/go): this command is machine-wide, so
			// there is no one private copy to name.
			stranded = perWorkspaceStranded(d.Dest)
		}
		if d.Aliased {
			s.Note = "ALIASED (writable) at " + d.Dest + " — this jail shares these host bytes " +
				"instead of pooling a second copy. Its former private copy is at " + stranded +
				", now stranded: nothing in the jail reads it, and " + strandedReclaimer(d.Store) +
				". THIS row's bytes are the host's and are counted only here" +
				strandedCountedIn(d.Store) + ". " + d.Store.Evidence
		} else {
			s.Note = "not aliased: " + d.Reason + ". This jail keeps its own copy at " + stranded
			if seg := d.Store.CacheSegment(); seg != "" {
				s.Note += " (counted in the shared-cache section above)"
			}
		}
		out = append(out, s)
	}
	return out
}

// aliasLabel names a row: the darwin home-relative label under macos-user's
// run-as-you mode, the container-side label everywhere else.
func aliasLabel(d hostcas.Disposition) string {
	if d.Darwin {
		return d.Store.DarwinLabel()
	}
	return d.Store.Label()
}

// darwinAliasNote reports a run-as-you alias from what is ON DISK at its
// destination (lstat), not only from what a launch would decide. The alias is a
// link at d.Dest, and Disposition.Stranded equals Dest in this mode (the link
// replaces the directory in place), so there is never a distinct "former private
// copy" to name unless a real directory sits at Dest, and then it IS Dest.
func darwinAliasNote(o Options, d hostcas.Disposition) string {
	scope := ""
	if d.Store.DarwinMachineTier() {
		scope = " This alias is MACHINE-WIDE, not per workspace: the per-workspace directory is itself a " +
			"link to the shared " + paths.MacosUserMachineLeaf + "/ directory, so every workspace shares " +
			"this one link."
	}
	tail := " THIS row's bytes are the host's and are counted only here. " + d.Store.Evidence
	if strings.HasPrefix(d.Dest, "~/") {
		return "not launched here: no sandbox home is resolved for this directory, so the link would be at " +
			d.Dest + " once a launch runs here." + scope + tail
	}
	fi, err := os.Lstat(d.Dest)
	switch {
	case err == nil && fi.Mode()&os.ModeSymlink != 0:
		return "ALIASED (writable) at " + d.Dest + " — a link to this host store, so the sandbox shares these " +
			"host bytes. No private copy is stranded: the link replaced the directory in place." + scope + tail
	case err == nil && fi.IsDir():
		if ents, rerr := os.ReadDir(d.Dest); rerr == nil && len(ents) == 0 {
			return "will be aliased at the next launch: " + d.Dest + " is an empty directory, which the launch " +
				"replaces with a link to this host store." + scope + tail
		}
		if d.Store.Name == "npm-cacache" {
			return "will be aliased at the next launch: " + d.Dest + " holds the sandbox's own warm private npm " +
				"cache, which a launch retires aside (to a sibling named " + paths.RetiredNpmCachePrefix +
				"<unix seconds>, reclaimed by age with `yolo prune`) and replaces with a link to this host store." + scope + tail
		}
		return "will be aliased at the next launch ONLY IF " + d.Dest + " is empty: it is a real directory " +
			"holding the sandbox's own private copy, and a launch leaves a non-empty one in place (it is " +
			"neither moved aside nor deleted) and warns. Move it away yourself to share the host's." + scope + tail
	case err == nil:
		return "will not be aliased: " + d.Dest + " is neither a link nor a directory, and a launch leaves it alone." + tail
	case os.IsNotExist(err):
		if o.Workspace != "" {
			if _, serr := os.Stat(paths.SetupHomeState(o.Workspace, o.SelectedSetup())); serr != nil {
				return "not launched here: this workspace has no sandbox home yet (no launch has run in it), " +
					"so " + d.Dest + " does not exist." + scope + tail
			}
		}
		return "will be aliased at the next launch: " + d.Dest + " does not exist yet, and a launch lays the link there." + scope + tail
	}
	return "alias state unknown: could not read " + d.Dest + ": " + err.Error() + tail
}

// perWorkspaceStranded names a per-workspace store's private copy by its overlay
// path: the jail's ~/<HomeRel> is backed by <workspace>/.yolo/home/<Subtree>
// (paths.HomeSurfaces — ~/.local is `local`, ~/go is `go`), so the
// path is spelled through that mapping rather than by stripping /home/agent.
func perWorkspaceStranded(dest string) string {
	rel := strings.TrimPrefix(dest, "/home/agent/")
	for _, s := range paths.HomeSurfaces() {
		if rel == s.HomeRel || strings.HasPrefix(rel, s.HomeRel+"/") {
			return "each workspace's .yolo/setups/<setup>/home/" + s.Subtree + strings.TrimPrefix(rel, s.HomeRel)
		}
	}
	return "each workspace's own copy of " + dest
}

// strandedReclaimer names what reclaims an aliased store's stranded private copy.
// The claim is checked against prune's own lists (TestEveryRecognisedStoresStrandedCopyHasAReclaimer
// pins the two together), so a store whose segment no purge covers says so
// instead of promising a reclaimer that would not run.
func strandedReclaimer(s hostcas.Store) string {
	if seg := s.CacheSegment(); seg != "" && cachePurgeCovers(seg) {
		return "PurgeCacheByAge reclaims it once its files age past the cache rule"
	}
	return "no yolo reclaimer covers it; delete it by hand if you want the space back"
}

// strandedCountedIn says where the stranded copy's bytes are counted, when this
// report counts them at all.
func strandedCountedIn(s hostcas.Store) string {
	switch s.Root {
	case hostcas.RootCache:
		return "; the stranded copy's are in the cache/" + s.CacheSegment() +
			" row above, when this frame has one"
	case hostcas.RootMise:
		return "; the stranded copy's are in the mise/ row above"
	}
	return ""
}

// cachePurgeCovers reports whether a ~/.cache segment is on PurgeCacheByAge's
// default or heavy subdir list.
func cachePurgeCovers(seg string) bool {
	return slices.Contains(prune.CachePurgeDefaultSubdirs, seg) ||
		slices.Contains(prune.CachePurgeHeavySubdirs, seg)
}

// stateReclaimers maps a direct child of the state dir to what reclaims it.
//
// It is a TABLE OF SYMBOL NAMES, not of prose claims, for a reason: every entry
// is checkable (TestEveryNamedReclaimerExists), and a child absent from the
// table gets the honest default — reclaimer none — rather than a guess. That
// default is the safe direction: a store that grew a reclaimer yesterday reads
// as unreclaimed until someone adds it here, where a store whose reclaimer was
// deleted would otherwise keep claiming one forever.
var stateReclaimers = map[string]Reclaimer{
	"captures": {Func: "capture.PruneSupersededCaptures", Detail: "newest per program", Command: pruneApply, Trigger: "yolo prune --apply; post-launch slot, daily"},
	"agents":   {Func: "PruneOrphanAgentStaging", Detail: "liveness-gated; stale pack-trees/home/tree-copies/.discard entries inside an active <cname>/ go past a 1h floor (PruneStaleAgentSubdirsGuarded)", Command: pruneApply, Trigger: "yolo prune --apply"},
	"build":    {Func: "PruneOrphanImageRoots", Detail: "+ legacy build roots, dangling out-links", Command: pruneApply, Trigger: "yolo prune --apply"},
	"home":     {Func: "PruneShadowedHome", Detail: "overlay-masked seeds", Command: pruneApply, Trigger: "yolo prune --apply"},
	// ⚠ "keep 3 generations" is true of the STAMPED buckets — the skills/files/briefing/
	// retired copies a render replaced, which it can regenerate. The `config` bucket inside
	// this tree is keyed by SURFACE and holds the one copy of a user's pre-yolo file
	// (OQ-CO7, render.Target.ArchivePath), so the sweep below cannot parse it as a
	// generation and leaves it — which is the point, not an oversight. The reclaimer named
	// here is still the right one; what it reclaims is a subset.
	"archive":    {Func: "PruneHostArchiveBuckets", Detail: "keep 3 generations (adoption archive exempt)", Command: pruneApply, Trigger: "yolo prune --apply"},
	"state":      {Func: "PruneRetiredLoopholeState", Detail: "keep 3 generations", Command: pruneApply, Trigger: "yolo prune --apply"},
	"containers": {Func: "PruneStoppedContainers", Detail: "tracking files", Command: pruneApply, Trigger: "yolo prune --apply"},
	// One immutable copy of the built-in packs per build (paths.EmbeddedPacksDir). Every
	// process reading a tree holds its lease, so the sweep reaps only trees nothing holds —
	// and never this build's own, which the next command would only write again.
	// An archive delivery's per-attempt directories (paths.ImageDeliveryDir). The
	// Apple Container delivery records beside them are reaped with their image when
	// next read, not by this sweep.
	"image-delivery": {Func: "PruneImageDelivery", Detail: "interrupted deliveries past a 1h floor", Command: pruneApply, Trigger: "yolo prune --apply"},
	// One read-only bundle per source snapshot `just dev` ran (scripts/matched-bundle.py). Kept:
	// the newest few and anything a running jail mounts or a live process executes out of;
	// collected after each new bundle is published, by the housekeeping slot, and by prune.
	"dev-bundles":    {Func: "PruneDevBundles", Command: pruneApply, Detail: "newest 3 + in use by a running jail or process kept; liveness-gated", Trigger: "after each `just dev` build, the housekeeping slot, and yolo prune --apply"},
	"flake-bundles":  {Func: "PruneFlakeBundles", Detail: "keep current + newest 2 + live mounts + running processes + 1h grace", Command: pruneApply, Trigger: "yolo prune --apply; post-launch slot; hourly store-gc"},
	"embedded-packs": {Func: "PruneEmbeddedPackTrees", Detail: "other builds' trees, lease-gated; current build kept", Command: pruneApply, Trigger: "yolo prune --apply"},
	// The machine-wide verified patched-extension tree copies (paths.SharedTreeCopyRoot; STC-D1..D5),
	// which podman and macos-user launches reuse across workspaces. Fail-closed: the newest valid copy
	// per extension, and any copy a launch leases or a live container mounts, are kept; podman
	// liveness that cannot be read declines the sweep.
	"tree-copies": {Func: "PruneSharedTreeCopies",
		Detail:  "newest valid copy per extension + live mounts and leases kept; fail-closed on container liveness",
		Command: pruneApply, Trigger: "yolo prune --apply; post-launch slot; hourly store-gc"},
	// The host agent floor (paths.HostFloorDir): yolo's own copies of the selected packs' agents,
	// which `yolo host` runs. Self-bounded in the two ways that matter — an install keeps its
	// program's current and previous version, and `yolo host apply --assert` removes an entry no
	// selected pack delivers (hostfloor.Floor.Reconcile, run by automatic GC and yolo prune) — so
	// prune's reach is superseded and deselected versions, lease-gated.
	"host-floor": {Func: "PruneHostFloorLeased", Detail: "a running host session may still read these bytes; automatic lease-gated reclaim: superseded versions beyond the newest 2 (a version a host session holds a lease on is kept; pre-lease directories are kept); `yolo prune --apply` also removes pre-lease and retained versions and interrupted installs (PruneHostFloorRetained, PruneHostFloor) and deselected programs (PruneHostFloorDeselected)", Command: pruneApply, Trigger: "yolo prune --apply"},
	// The Homebrew tap programs store (paths.TapProgramsDir; docs/reference/private-tap-programs.md PT-D3, PT-D6):
	// content-addressed binaries fetched host-side via the user's brew. Keeps current + previous per
	// (formula, platform) plus every digest recorded beside a live jail's `.live` marker.
	"tap-programs": {Func: "tapprograms.Reap", Detail: "keeps current + previous per (formula, platform) and every digest mounted by a live jail; tri-state liveness-gated", Trigger: "tap-store retention"},
	// The model menus `yolo host --` hands the programs it runs (paths.HostModelMenusDir;
	// docs/design/model-lists-and-pickers.md MM-D27). Self-bounded, collected by liveness: a launch
	// that writes a new menu removes a program's others once no program holding one runs
	// (modelmenu.Request.WriteIn), so no sweep of prune's has anything to add.
	// The per-launch session homes `yolo host --` makes for a pack that declares `session_homes`
	// (docs/reference/per-session-profiles.md, Host launches). Lease-gated: a launch holds its directory's lease
	// across the exec, and the next host launch and prune reap the ones nothing holds.
	"host-session-homes": {Func: "ReapHostSessionHomes", Command: pruneApply, Detail: "ended launches' homes, lease-gated", Trigger: "the next `yolo host --`, and yolo prune --apply"},
	"model-menus":        {Detail: "self-bounded: a `yolo host --` that writes a new menu removes the program's others once no program holding one runs", Trigger: "the next `yolo host --` that writes a menu"},
	// The host's copies of each patched extension's good build (paths.HostTreesDir;
	// docs/reference/pi-extensions.md §8.3), which the links `yolo host apply` owns at `~/<into>`
	// name and the host agent loads. All historical versions are conservatively retained because no
	// tracked host-session liveness maps a running agent to the version it may still read. A dropped
	// extension's copies are reclaimed by the same lease-gated pass, and `--revert` removes all versions.
	// macos-user's run-as-you machine tier (paths.MacosUserMachineRoot): its .cache holds that
	// backend's own Copilot self-update store, judged by the live macos-user sessions. The rest of
	// the tier (its mise store, Library/Caches) has no reclaimer, which the detail says.
	paths.MacosUserMachineLeaf: {Func: "PruneCopilotPkgStore",
		Detail: fmt.Sprintf("Library/Caches/copilot/pkg (and .cache/copilot/pkg): keep the newest %d complete versions per platform; older "+
			"ones once superseded %dd and no live macos-user session predates that; nothing else here is reclaimed",
			prune.CopilotPkgKeep, int(prune.CopilotPkgGrace.Hours()/24)),
		Command: "YOLO_SETUP=seatbelt-self " + pruneApply,
		Trigger: "macos-user's `yolo prune --apply`; post-launch slot of a macos-user launch, daily"},
	"host-trees": {Func: "PruneHostTreesLeased", Detail: "a running host session may still read these bytes; automatic lease-gated reclaim: unlinked versions beyond the newest 2 (a version a host session holds a lease on is kept; pre-lease directories are kept); `yolo prune --apply` also removes pre-lease unlinked versions (PruneHostTrees); a dropped extension's copies are reclaimed the same way, and all versions at `yolo host apply --revert`", Command: pruneApply, Trigger: "yolo prune --apply"},
	paths.SealedBuildCacheLeaf: {
		Func:    "PurgeSealedBuildCache",
		Detail:  "go-build, go-mod, npm, pnpm-store, uv, and cargo caches older than --cache-age",
		Command: pruneApply, Trigger: "yolo prune --apply",
	},
	"build-cache-keyed": {
		Func:    "PurgeSealedKeyedCache",
		Detail:  "keyed build cache snapshots older than --cache-age",
		Command: pruneApply, Trigger: "yolo prune --apply",
	},
	"packs": {
		Func: "PrunePackTrees",
		Detail: fmt.Sprintf("trees/: keep newest %d per (repo, subdir) + pinned + 1h grace; evict unused > %dd or > %d per group (mirrors/ retained)",
			prune.PackTreeKeep, int(prune.PackTreeMaxAge.Hours()/24), prune.PackTreeGroupCeiling),
		Command: pruneApply, Trigger: "yolo prune --apply; post-launch slot; hourly store-gc",
	},
	"skill-imports": {
		Func: "PruneSkillImports",
		Detail: fmt.Sprintf("lossless objects.git compaction; orphan partitions removed after %dd when workspace confirmed deleted",
			int(prune.SkillImportOrphanGrace.Hours()/24)),
		Command: pruneApply, Trigger: "yolo prune --apply",
	},
	paths.SharedArtifactsLeaf: {
		Func:    "PruneSharedArtifacts",
		Detail:  "pin-aware 50 GiB LRU; running-jail pins kept",
		Command: pruneApply, Trigger: "yolo prune --apply",
	},
}

func sharedArtifactsStoreNote(s *Store, root string) string {
	st := sharedartifacts.NewStore(sharedartifacts.TierConfig{DefaultRoot: root})
	status, err := st.Status()
	if err != nil {
		return "shared data artifacts store (status unavailable)"
	}
	s.Count = len(status.Artifacts)
	s.CountLabel = "artifacts"
	var fullCopyBytes int64
	if consumers, err := (&sharedartifacts.ConsumerLedger{Root: root}).AllUsage(); err == nil {
		for _, u := range consumers {
			fullCopyBytes += u.BytesCopied
		}
	}
	note := fmt.Sprintf("%d cached, %d pinned by running jails, %s LRU cap",
		len(status.Artifacts), len(status.PinnedDigests), prune.FmtBytes(status.MaxBytes))
	if fullCopyBytes > 0 {
		note += fmt.Sprintf(", %s full-copy attributed to consumers", prune.FmtBytes(fullCopyBytes))
	}
	return note
}

// macosUserContainerOnlyState names the state dir's children whose reclaimer is a pass
// macos-user's own `yolo prune` prints as not applicable (internal/prune's
// macosUserNotApplicable sections): the stopped-container pass, the interrupted image
// deliveries (swept with the tarballs) and the image and prefix GC roots under build/. Each
// value names the pass when the row's reclaimer is not all of it ("" is "this pass") and what
// that runtime's prune still does in the dir ("" for nothing). On macos-user each row keeps its
// reclaimer and verdict and names the container runtime's prune as its trigger
// (onMacosUserContainerPass).
var macosUserContainerOnlyState = map[string]struct{ pass, also string }{
	"containers":     {},
	"image-delivery": {},
	"build": {"the passes that reap its image and prefix GC roots",
		"its dangling out-links are swept by macos-user's `yolo prune --apply` too"},
}

// stateStores inventories the direct children of the state dir, one row each.
//
// The cache row is folded in from the already-measured cache section rather than
// walked a second time — the cache is the largest tree on the machine and
// walking it twice would double this command's cost for a number it already has.
func stateStores(o Options, cacheRows []Store) []Store {
	rt := o.SelectedRuntime()
	root := o.GlobalStorage()
	cacheLeaf := filepath.Base(o.GlobalCache())

	entries, err := os.ReadDir(root)
	if err != nil {
		s := Store{
			Key: "state", Section: SectionState, Name: "(whole state dir)", Path: root,
			Reclaimer: none(), Verdict: VerdictYolo,
		}
		if os.IsNotExist(err) {
			s.Sizing = SizingAbsent
			s.Note = "no state dir on this machine yet — nothing has launched here"
		} else {
			s.Sizing = SizingUnknown
			s.Reason = err.Error()
		}
		return []Store{s}
	}

	var out []Store
	var stray int64
	var strayFiles int
	for _, e := range entries {
		info, err := e.Info()
		if err != nil || info.Mode()&os.ModeSymlink != 0 {
			continue
		}
		if !info.IsDir() {
			stray += info.Size()
			strayFiles++
			continue
		}
		name := e.Name()
		s := Store{
			Key: "state." + name, Section: SectionState, Name: name + "/",
			Path: filepath.Join(root, name), Reclaimer: none(), Verdict: VerdictHuman,
		}
		if r, ok := stateReclaimers[name]; ok {
			s.Reclaimer, s.Verdict = r, VerdictYolo
		}
		switch {
		case name == cacheLeaf:
			// Summed from the cache section's own rows, so the two totals cannot
			// disagree and the tree is walked once.
			s.Sizing, s.Bytes, s.Files = SizingMeasured, 0, 0
			var dead Dead
			sized, unreadable := 0, 0
			for _, c := range cacheRows {
				s.Bytes += c.Bytes
				s.Files += c.Files
				if c.Dead != nil {
					dead.Bytes += c.Dead.Bytes
					dead.Files += c.Dead.Files
					dead.OlderThanDays = c.Dead.OlderThanDays
				}
				switch c.Sizing {
				case SizingMeasured:
					sized++
				case SizingPartial:
					sized++
					s.Sizing = SizingPartial
					s.Reason = "at least one cache subdir is a lower bound"
				case SizingUnknown:
					unreadable++
					s.Sizing = SizingPartial
					s.Reason = "at least one cache subdir could not be read"
				}
			}
			if sized == 0 && unreadable > 0 {
				// Not "≥ 0 B": nothing was read at all, so there is no lower bound to
				// state. A total summed from nothing but failures is unknown.
				s.Sizing = SizingUnknown
				s.Reason = "no cache subdir could be read"
			}
			if o.Age {
				s.Dead = &dead
			}
			s.Reclaimer = Reclaimer{Func: "PurgeCacheByAge", Detail: "per subdir — see the cache section", Command: pruneApply, Trigger: "yolo prune --apply"}
			s.Verdict = VerdictYolo
			s.Aggregate = true
			s.Note = "broken out per subdir below; the subdir rows are where coverage is decided"
		case name == filepath.Base(paths.BrokerDir()):
			// The brokers' directory (docs/design/boundary-broker.md §7, §8): the audit log
			// is BOUNDED, NOT PRUNED — its writer rotates it — and a launch's scope file and a
			// broker's run dir go with their owner, or, when a kill skipped that, with the next
			// start's liveness sweep; so no reclaimer runs here, by design.
			sizeStore(&s, s.Path, o)
			s.Reclaimer = Reclaimer{Detail: fmt.Sprintf("self-bounded: the audit log rotates at %d MiB "+
				"and keeps %d archives; a launch's scope file and a broker's run dir go with their owner, "+
				"or at the next start once that owner is gone",
				brokeraudit.RotateBytes>>20, brokeraudit.Archives)}
			s.Verdict = VerdictYolo
			s.Note = "the brokers' audit log and each launch's repository scope; `yolo prune` never touches the audit log"
		case name == paths.SharedArtifactsLeaf:
			sizeStore(&s, s.Path, o)
			s.Note = sharedArtifactsStoreNote(&s, s.Path)
		case name == filepath.Base(paths.GlobalMise()):
			sizeStore(&s, s.Path, o)
			if o.MiseStoreExternal {
				s.Reclaimer = none()
				s.Verdict = VerdictHuman
				active := o.MiseStore()
				if active != "" {
					s.Note = fmt.Sprintf("inactive legacy data — `mise_store` currently selects %s; yolo no longer mounts, version-prunes, or deduplicates this directory. Remove it manually after verifying your active store, or run `yolo config unset --user mise_store` to return to it.", active)
				} else {
					s.Note = "inactive legacy data — `mise_store` is configured in user config (see warning on stderr); yolo is not attributing version pruning to this default directory"
				}
			} else {
				miseRow(&s, o)
			}
		case filepath.Clean(s.Path) == filepath.Clean(o.SamplesDir()):
			sizeStore(&s, s.Path, o)
			s.Reclaimer = Reclaimer{Detail: fmt.Sprintf("self-bounded: %d samples per store", MaxSamples)}
			s.Verdict = VerdictYolo
			s.Note = "this command's own sample ledger — bounded by the writer, so nothing has to reclaim it"
		default:
			sizeStore(&s, s.Path, o)
		}
		if c, containerOnly := macosUserContainerOnlyState[name]; containerOnly && rt == macosUserRuntime {
			onMacosUserContainerPass(&s, c.pass, c.also)
		}
		out = append(out, s)
	}
	if strayFiles > 0 {
		out = append(out, Store{
			Key: "state._files", Section: SectionState, Name: "(stray files)", Path: root,
			Sizing: SizingMeasured, Bytes: stray, Files: strayFiles,
			Reclaimer: none(), Verdict: VerdictHuman,
			Note: "loose files at the top of the state dir (layout markers, manifests); no sweep covers them",
		})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Bytes > out[j].Bytes })
	return out
}

// externalMiseStores emits one dedicated row when an external user-scope
// mise_store is active. Keeping it in its own section accounts for its bytes on
// its own filesystem without summing them into GlobalStorage (matching
// separate-filesystem accounting for cache_relocations and host-CAS aliases).
func externalMiseStores(o Options) []Store {
	if !o.MiseStoreExternal || o.InJail() || o.IsMacOS() {
		return nil
	}
	p := o.MiseStore()
	if p == "" {
		return nil
	}
	s := Store{
		Key:       "mise_store",
		Section:   SectionMiseStore,
		Name:      "mise_store",
		Path:      p,
		Reclaimer: none(),
		Verdict:   VerdictHuman,
	}
	sizeStore(&s, s.Path, o)
	miseRow(&s, o)
	return []Store{s}
}

// runAsYouMiseStores is the user-owned mise tool store under `seatbelt-self`: unlike the sandbox
// account's, this process can read it and the unused-versions reclaimer can prune it.
func runAsYouMiseStores(o Options) []Store {
	if o.InJail() {
		return nil
	}
	p := o.RunAsYouMiseStore()
	if p == "" {
		return nil
	}
	if _, err := os.Lstat(p); err != nil {
		return nil
	}
	s := Store{
		Key:       "mise_store.run-as-you",
		Section:   SectionMiseStore,
		Name:      "mise (run-as-you)",
		Path:      p,
		Reclaimer: none(),
		Verdict:   VerdictHuman,
	}
	sizeStore(&s, s.Path, o)
	miseRowAt(&s, o, true)
	return []Store{s}
}

// miseRow fills the shared mise tool store's row: its reclaimer, and what that reclaimer would
// do now (docs/reference/disk-footprint.md OQ-DF4, ruled 2026-10-05). It asks the same
// judgement `yolo prune` acts on — every jail's use record against the running jails — and
// deletes nothing.
//
// IN A JAIL THERE IS NOTHING TO CLAIM. A jail's tools, and those of every jail it launches, come
// from /mise, the host's store (jailMiseStoreDir binds /mise for an in-jail launch), not from the
// state dir's own mise/ in here, and the reclaimer is host-only besides, so promising it in-jail
// would promise a sweep that never comes.
func miseRow(s *Store, o Options) { miseRowAt(s, o, false) }

// miseRowAt is miseRow; runAsYou is true for the user-owned store of a run-as-you launch, which
// is reachable on a Mac, so the Mac decline does not apply to it.
func miseRowAt(s *Store, o Options, runAsYou bool) {
	if o.InJail() {
		s.Reclaimer, s.Verdict = none(), VerdictHuman
		s.Note = "this jail's tools, and those of every jail it launches, come from /mise, the " +
			"host's store, which `yolo stores` on the host reports, not from this copy"
		return
	}
	if o.IsMacOS() && !runAsYou {
		s.Reclaimer, s.Verdict = none(), VerdictHuman
		s.Note = "a Mac's jails keep their tools in a volume inside the container VM (or in the " +
			"sandbox account, on macos-user), not here, and yolo does not reclaim that store yet"
		return
	}
	trigger := "yolo prune --apply; post-launch slot once consented"
	if runAsYou {
		// The launch-time offer and post-launch slot skip a Mac and never sweep this store.
		trigger = "yolo prune --apply"
	}
	s.Reclaimer = Reclaimer{
		Func:    "PruneUnusedMiseVersions",
		Detail:  fmt.Sprintf("versions no jail used for %d d", int(prune.MiseVersionsWindow.Hours()/24)),
		Command: pruneApply,
		Trigger: trigger,
	}
	s.Verdict = VerdictYolo
	// The running jails are every source's (§12.5); with a container source unanswered, the
	// set is not known, and the judgment declines naming that source, since a jail it runs may be
	// using a version.
	sw := prune.FindUnusedMiseVersions(s.Path, liveJails(o), o.Now(), o.Budget)
	switch {
	case sw.Declined != "" && sourcesDecline(o) != "":
		s.Note = "yolo cannot tell which versions are unused right now: " + sourcesDecline(o)
	case sw.Declined != "":
		s.Note = "yolo cannot tell which versions are unused right now: " + sw.Declined
		if sw.Remedy != "" {
			s.Note += "; to fix: " + sw.Remedy
		}
	case sw.Waiting != "":
		s.Note = "nothing judged yet: " + sw.Waiting
	case len(sw.Candidates) == 0:
		s.Note = fmt.Sprintf("every one of its %d installed tool version(s) was used by a jail within "+
			"%d days, or installed since", sw.Installed, int(prune.MiseVersionsWindow.Hours()/24))
	default:
		lower := ""
		if sw.Partial {
			lower = "at least "
		}
		how := "a launch offers to remove them once they reach 1 GiB, and `yolo prune --apply` removes them now"
		if runAsYou {
			how = "`yolo prune --apply` removes them now"
		}
		s.Note = fmt.Sprintf("%s%s is in %d tool version(s) no jail has used for %d days: %s",
			lower, prune.FmtBytes(sw.Bytes), len(sw.Candidates), int(prune.MiseVersionsWindow.Hours()/24), how)
	}
	if n := sw.Leftovers(); n > 0 {
		s.Note += fmt.Sprintf("; and %s is left by %d interrupted removal(s), which the next "+
			"removal finishes (`yolo prune --apply` now)", prune.FmtBytes(sw.LeftoverBytes), n)
	}
}

// cacheStores inventories the shared cache, ONE ROW PER SUBDIR, because that is
// where the interesting distinction lives: PurgeCacheByAge covers a fixed list
// of subdirs and nothing else, so a subdir's coverage — and therefore whether
// anything at all reclaims those gigabytes — is a per-subdir fact. Coverage is
// read LIVE off prune's own exported lists, never re-typed here.
func cacheStores(o Options) []Store {
	rt := o.SelectedRuntime()
	root := o.GlobalCache()
	covered := map[string]Reclaimer{}
	// The post-launch slot purges this class too, but only on a HOST launch and
	// only once the offered tier has consent (OQ-BF1/BF2) — so the trigger a jail
	// sees and the trigger a host sees are different sentences, and printing the
	// host's inside a jail would promise a sweep that never comes.
	slot := "; post-launch slot once consented"
	if o.InJail() {
		slot = ""
	}
	for _, sub := range prune.CachePurgeDefaultSubdirs {
		covered[sub] = Reclaimer{
			Func:    "PurgeCacheByAge",
			Detail:  fmt.Sprintf("older than %dd; credentials and locks held", prune.NewDefaultOptions().CacheAge),
			Command: pruneApply, Trigger: "yolo prune --apply" + slot,
		}
	}
	for _, sub := range prune.CachePurgeHeavySubdirs {
		covered[sub] = Reclaimer{
			Func:    "PurgeCacheByAge",
			Detail:  fmt.Sprintf("older than %dd, OPT-IN; credentials and locks held", prune.NewDefaultOptions().CacheAge),
			Command: "yolo prune --apply --purge-heavy-caches", Trigger: "yolo prune --apply --purge-heavy-caches",
		}
	}

	// copilot/ is forbidden to the age purge (its files carry 1985 timestamps), and its pkg/
	// self-update store has its own keep-newest reclaimer, automatic on the slot. Its veto reads
	// podman's running jails, so macos-user's own prune and slot judge macos-user's store instead
	// (the state dir's macos-user/ row) and this one is podman's.
	copilotSlot := "; post-launch slot of a podman launch, daily"
	if o.InJail() {
		copilotSlot = ""
	}
	copilotTrigger := "yolo prune --apply" + copilotSlot
	copilotCommand := pruneApply
	if rt == macosUserRuntime {
		copilotTrigger = "`YOLO_SETUP=podman-self yolo prune --apply`" + copilotSlot
		copilotCommand = "YOLO_SETUP=podman-self " + pruneApply
	}
	// `yolo prune` runs this reaper on demand (prune.PruneCopilotPkgStore over cache/copilot/pkg),
	// so the row names that prune command: the same pass the post-launch slot runs (SB-D7).
	covered["copilot"] = Reclaimer{
		Func: "PruneCopilotPkgStore",
		Detail: fmt.Sprintf("pkg/ only: keep the newest %d complete versions per platform; older ones once "+
			"superseded %dd and no running jail predates that (podman; not judged on Apple Container)",
			prune.CopilotPkgKeep, int(prune.CopilotPkgGrace.Hours()/24)),
		Command: copilotCommand,
		Trigger: copilotTrigger,
	}

	entries, err := os.ReadDir(root)
	if err != nil {
		s := Store{
			Key: "cache", Section: SectionCache, Name: "(whole cache)", Path: root,
			Reclaimer: none(), Verdict: VerdictYolo,
		}
		if os.IsNotExist(err) {
			s.Sizing = SizingAbsent
		} else {
			s.Sizing = SizingUnknown
			s.Reason = err.Error()
		}
		return []Store{s}
	}

	var out []Store
	for _, e := range entries {
		info, err := e.Info()
		if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			continue
		}
		name := e.Name()
		s := Store{
			Key: "cache." + name, Section: SectionCache, Name: "cache/" + name,
			Path: filepath.Join(root, name), Reclaimer: none(), Verdict: VerdictHuman,
		}
		if r, ok := covered[name]; ok {
			s.Reclaimer, s.Verdict = r, VerdictYolo
		}
		if name == "images" {
			// The tar cache is its own reclaimer, and its keep is RUNTIME-RESOLVED
			// since OQ-BF6 — asked here rather than hardcoded, so this row cannot
			// disagree with the sweep that acts on it.
			keep := prune.ResolveImageCacheKeep(prune.ImageCacheKeepUnset, rt)
			s.Reclaimer = Reclaimer{
				Func:    "PruneImageCache",
				Detail:  fmt.Sprintf("keep %d", keep),
				Command: pruneApply, Trigger: "yolo prune --apply",
			}
			s.Verdict = VerdictYolo
			s.Note = "one-shot image load artifacts; a running jail depends on the store closure, never on these"
			if rt == macosUserRuntime {
				// macos-user's prune runs no tar sweep, so there is no keep of its own to
				// resolve: the keeps that apply are the container runtimes' that do run it.
				s.Reclaimer.Detail = fmt.Sprintf("keep %d under the container runtime, %d under podman",
					prune.ResolveImageCacheKeep(prune.ImageCacheKeepUnset, "container"),
					prune.ResolveImageCacheKeep(prune.ImageCacheKeepUnset, "podman"))
				onMacosUserContainerPass(&s, "", "")
			}
		}
		sizeStore(&s, s.Path, o)
		// NO PER-ROW NOTE for an uncovered subdir: the reclaimer column already
		// says "none" and the "what nothing reclaims" summary names it with its
		// size. A repeated sentence under every uncovered row buried the two rows
		// that have something specific to say.
		out = append(out, s)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Bytes > out[j].Bytes })
	return out
}

// podmanImage is the subset of `podman images --format json` this command reads.
// The listing is READ-ONLY and starts no container, which §5.5 forbids.
type podmanImage struct {
	ID     string   `json:"Id"`
	Names  []string `json:"Names"`
	Size   int64    `json:"Size"`
	Labels map[string]string
}

// imageStores inventories the container runtime's image store in three rows:
// yolo's own tagged images, the untagged rows nothing reclaims, and everything
// else, which is not yolo's at all.
//
// THE UNTAGGED ROW IS THE POINT (disk-footprint.md OQ-DF3 REACH, ruled
// 2026-09-08): rows that predate the provenance label are left alone
// PERMANENTLY, and surfaced HERE as a class nothing reclaims — the count, the
// bytes, why yolo declines, and that `podman image prune` is the user's to run.
// Explicitly NOT on the launch path: an unactionable line in front of every jail
// start is what OQ-BF1 ruled against.
func imageStores(o Options, src Source) []Store {
	rt := runtimeOf(src.Confinement)
	mk := func(key, name string) Store {
		return Store{Key: techKey(key, src), Section: SectionImages, Name: name, Path: rt + " image store",
			Reclaimer: none(), Verdict: VerdictHuman}
	}
	ours := mk("images.yolo", "yolo-jail images")
	ours.Reclaimer = Reclaimer{
		Func:    "PruneOldImages",
		Command: pruneApply,
		// NOT A COUNT SINCE OQ-LS3: retention is one CURRENT-IMAGE POINTER per
		// workspace (prune.CurrentImageTags), union'd with the `podman ps` veto.
		// The pointer count is machine state rather than a constant, so this row
		// names the RULE — `yolo prune` prints the number it found.
		Detail: "each workspace's current image, liveness-vetoed",
		// OQ-BF5 moved this out of the pre-attach launch path and into the
		// post-launch housekeeping slot; the debounce is unchanged.
		Trigger: "post-launch slot (24h) + yolo prune --apply",
	}
	ours.Verdict = VerdictYolo
	untagged := mk("images.untagged", "untagged rows")
	untagged.Note = "yolo declines these permanently: an untagged row has lost the repository name that was the " +
		"only evidence it was yolo's, and it predates the provenance label. `podman image prune` is yours to run"
	other := mk("images.other", "other images")
	other.Verdict = VerdictNotOurs
	other.Owner = "host (" + rt + ")"
	other.Note = "images this runtime holds that are not yolo-jail's — yolo never counts them as reclaimable"
	if rt == "podman" {
		other.Note += "; remove one you choose with `podman image rm <image>`"
	}
	if rt == "podman" {
		untagged.Reclaimer.Command = "podman image prune"
	}

	rows := []Store{ours, untagged, other}
	setAll := func(sizing Sizing, reason string) []Store {
		for i := range rows {
			rows[i].Sizing = sizing
			rows[i].Reason = reason
		}
		return rows
	}

	if rt != "podman" {
		// Apple Container's listing is not podman's, and DF3's label probe was
		// explicitly NOT MEASURED there. Reporting unknown is the honest answer;
		// inventing a parse would be a figure with no provenance.
		return setAll(SizingUnknown, "Apple Container's image listing is not read by this command")
	}
	res := o.Exec([]string{rt, "images", "-a", "--format", "json"}, probeTimeout)
	if !res.Ran || res.RC != 0 {
		return setAll(SizingUnknown, "could not list images ("+rt+" unreachable or refused)")
	}
	var imgs []podmanImage
	if err := json.Unmarshal([]byte(strings.TrimSpace(res.Stdout)), &imgs); err != nil {
		return setAll(SizingUnknown, "could not parse the image listing: "+err.Error())
	}

	seen := map[string]bool{}
	for _, im := range imgs {
		if im.ID == "" || seen[im.ID] {
			continue // one row per tag in podman's output; the image is the store entry
		}
		seen[im.ID] = true
		switch {
		case len(im.Names) == 0:
			// WHEN THE PROVENANCE LABEL OF OQ-DF3 SHIPS, a labelled untagged row
			// becomes attributable and belongs in `ours`, not here. The filter
			// belongs at this line; it is not written yet because nothing sets the
			// label, and a filter keyed on a spelling no image carries would be a
			// claim this command cannot check.
			rows[1].Count++
			rows[1].Bytes += im.Size
		case slices.ContainsFunc(im.Names, func(n string) bool {
			return strings.Contains(n, paths.JailImageRepoShort)
		}):
			rows[0].Count++
			rows[0].Bytes += im.Size
		default:
			rows[2].Count++
			rows[2].Bytes += im.Size
		}
	}
	for i := range rows {
		rows[i].Sizing = SizingMeasured
		rows[i].CountLabel = "images"
	}
	// One sentence for all three, because it qualifies all three: podman's per-image
	// Size counts every layer the image holds, and a layer shared with another image
	// is counted in both. Summing them therefore OVERSTATES the store, and the
	// overstatement is largest exactly where these rows matter — a re-stream twin
	// measures 3.5 GB here and 91 kB of unique bytes on disk.
	rows[0].Reason = "sum of per-image sizes; layers shared between images are counted in each"
	rows[1].Reason = rows[0].Reason
	rows[2].Reason = rows[0].Reason
	return rows
}

// scratchStores inventories the podman scratch volumes in two rows: those a jail still
// holds, and those of jails that are gone — the leftovers a remover never reached.
//
// Sized by walking each volume's mountpoint under ONE budget per row, so a row of four
// nested container stores costs what one store's walk may. A rootless store's volumes
// hold files owned by subordinate ids the host user cannot read, which the walk counts
// as unreadable subtrees and reports as a lower bound; a mountpoint that is not on this
// machine at all (podman's VM, on macOS) makes the row unknown rather than zero.
func scratchStores(o Options, src Source) []Store {
	rt := runtimeOf(src.Confinement)
	mk := func(key, name string) Store {
		return Store{Key: techKey(key, src), Section: SectionVolumes, Name: name, Path: rt + " volumes",
			Verdict: VerdictYolo, CountLabel: "volumes"}
	}
	live := mk("volumes.scratch.live", "live jails' scratch")
	live.Reclaimer = Reclaimer{Func: "RemoveScratchVolume", Detail: "once the jail exits",
		Trigger: "the launcher's detached remover"}
	live.Note = "each running jail's /tmp, /var/tmp and nested container store; deleted in the background once its jail exits"
	gone := mk("volumes.scratch.gone", "gone jails' scratch")
	gone.Reclaimer = Reclaimer{Func: "PruneScratchVolumes", Detail: "dangling, past a 1m floor", Command: pruneApply,
		Trigger: "every launch's housekeeping slot + yolo prune --apply"}
	gone.Note = "left by a launcher that died before its remover started, or by a removal cut short"
	rows := []Store{live, gone}
	setAll := func(sizing Sizing, reason string) []Store {
		for i := range rows {
			rows[i].Sizing, rows[i].Reason, rows[i].CountLabel = sizing, reason, ""
		}
		return rows
	}
	if rt != "podman" {
		return setAll(SizingAbsent, "this runtime's scratch dirs are tmpfs")
	}
	vols, known := prune.ListScratchVolumes(rt, o.Exec)
	if !known {
		return setAll(SizingUnknown, "could not list volumes ("+rt+" unreachable or refused)")
	}
	var cutoff time.Time
	if o.Age {
		cutoff = o.Now().Add(-time.Duration(o.AgeDays * 24 * float64(time.Hour)))
	}
	for i := range rows {
		rows[i].Sizing = SizingMeasured
		if o.Age {
			rows[i].Dead = &Dead{OlderThanDays: o.AgeDays}
		}
	}
	deadline := [2]time.Time{o.Now().Add(o.Budget), o.Now().Add(o.Budget)}
	for _, v := range vols {
		i := 0
		if v.Dangling {
			i = 1
		}
		r := &rows[i]
		r.Count++
		if r.Sizing == SizingUnknown {
			continue
		}
		left := deadline[i].Sub(o.Now())
		if left <= 0 {
			r.Sizing, r.Reason = SizingPartial, fmt.Sprintf("walk budget %s exhausted", o.Budget)
			continue
		}
		res, err := o.Walk(v.Mountpoint, cutoff, left, o.Now)
		if err != nil {
			r.Sizing, r.Reason = SizingUnknown, "a volume's mountpoint is not readable here ("+err.Error()+")"
			continue
		}
		r.Bytes += res.Bytes
		r.Files += res.Files
		r.Unreadable += res.Unreadable
		if r.Dead != nil {
			r.Dead.Bytes += res.DeadBytes
			r.Dead.Files += res.DeadFiles
		}
		if res.Partial {
			r.Sizing, r.Reason = SizingPartial, fmt.Sprintf("walk budget %s exhausted", o.Budget)
		} else if res.Unreadable > 0 && r.Sizing == SizingMeasured {
			r.Sizing, r.Reason = SizingPartial, fmt.Sprintf("%d unreadable subtree(s)", r.Unreadable)
		}
	}
	return rows
}

// nixOutputClass is one family of yolo's own /nix/store outputs.
type nixOutputClass struct {
	key    string
	suffix string
	name   string
	note   string
	// reaped says whether OQ-BF3's named store delete covers this suffix. It is
	// a claim about internal/prune, so TestNixClassCoverageMatchesTheReclaimer
	// runs that reclaimer against a temp store and compares — the day a suffix
	// joins or leaves prune's own list, this table fails instead of lying.
	reaped bool
}

// nixOutputClasses are the three name families the design measured (§2.3). They
// are matched by SUFFIX, which is how a nix output path is named: <hash>-<name>.
var nixOutputClasses = []nixOutputClass{
	{"nix.install-prefix", "-yolo-jail-install-prefix", "install prefixes",
		"the binaries and flake bundle every launch mounts at /opt/yolo-jail; a superseded one is garbage the moment its checkout's out-link moves", true},
	{"nix.go-build", "-yolo-jail-go-0-dev", "Go builds",
		"build-time only — the prefix copies the binaries out, so a Go build's output is garbage the moment the prefix exists", true},
	{"nix.stream", "-stream-yolo-jail", "stream scripts",
		"the scripts that stream an image into the runtime; the closures they hold alive are NOT counted here", false},
}

// storeOutputReclaimer is what OQ-BF3 shipped, and it is FRAME-DEPENDENT: the
// pass refuses in-jail, because there /nix/store is a read-only bind of the
// host's with the gcroots dir unmounted, so a jail cannot tell rooted from
// unrooted. A row that claimed a reclaimer an in-jail yolo will never run would
// be exactly the kind of unchecked claim this command exists to replace.
//
// IT IS RUNTIME-DEPENDENT TOO. The pass asks a container runtime which prefix each
// running jail executes, so on macos-user, which runs no container, `yolo prune`
// prints it as not applicable and a launch runs no post-launch slot at all. The
// reclaimer is still yolo's, run by a container runtime on the same Mac, so the
// row names that runtime as its trigger instead of the macos-user prune that
// declines it.
func storeOutputReclaimer(inJail bool, rt string) (Reclaimer, Verdict, string) {
	if inJail {
		return Reclaimer{Detail: "host-only — an in-jail yolo cannot tell rooted from unrooted"},
			VerdictHuman,
			"a HOST yolo reclaims these; from in here nothing does"
	}
	if rt == macosUserRuntime {
		return Reclaimer{
				Func:    "SupersededStoreOutputs",
				Command: "YOLO_SETUP=apple-container-self " + pruneApply,
				Detail:  "unrooted only, by name; under a container runtime only",
				Trigger: "a container launch's post-launch slot (24h) + " +
					"`YOLO_SETUP=apple-container-self yolo prune --apply` (or YOLO_SETUP=podman-self)",
			}, VerdictYolo,
			"macos-user's launches and its `yolo prune` never run this pass; a container runtime on " +
				"this Mac does, and with none, nothing does"
	}
	return Reclaimer{
		Func:    "SupersededStoreOutputs",
		Command: pruneApply,
		Detail:  "unrooted only, by name",
		Trigger: "post-launch slot (24h) + yolo prune --apply",
	}, VerdictYolo, ""
}

// nixStores inventories yolo's own outputs in the nix store — the class with no
// reclaimer and no trigger, and the largest such class the design measured.
//
// IT NEVER ASKS THE STORE DATABASE ANYTHING. No `nix-store --query --roots`, no
// `nix store gc --dry-run`, no GC lock: a read that stalls every concurrent
// build on the machine is exactly what §5.5 forbids, and it is why the rooted /
// unrooted split the design reports is absent here and said to be absent rather
// than guessed.
func nixStores(o Options, rt string) []Store {
	entries, err := os.ReadDir(o.NixStore)
	if err != nil {
		var out []Store
		for _, c := range nixOutputClasses {
			s := Store{Key: c.key, Section: SectionNix, Name: c.name, Path: o.NixStore,
				Reclaimer: none(), Verdict: VerdictHuman, Note: c.note}
			if os.IsNotExist(err) {
				s.Sizing = SizingAbsent
			} else {
				s.Sizing = SizingUnknown
				s.Reason = err.Error()
			}
			out = append(out, s)
		}
		return out
	}

	byClass := map[string][]string{}
	for _, e := range entries {
		name := e.Name()
		for _, c := range nixOutputClasses {
			if strings.HasSuffix(name, c.suffix) {
				byClass[c.key] = append(byClass[c.key], filepath.Join(o.NixStore, name))
			}
		}
	}

	var out []Store
	for _, c := range nixOutputClasses {
		// A class NOT in OQ-BF3's list still has the §2.3 finding hanging over it:
		// nothing on a normal machine ever runs `nix store gc` — not the daemon
		// (min-free = 0), and yolo's own is opt-in, host-only and human-typed.
		reclaimer := Reclaimer{Detail: "nix store gc only, which nothing runs on its own"}
		if c.key == "nix.stream" {
			reclaimer.Command = "nix store gc"
		}
		verdict, extra := VerdictHuman, ""
		if c.reaped {
			reclaimer, verdict, extra = storeOutputReclaimer(o.InJail(), rt)
		}
		note := c.note
		if extra != "" {
			note += " — " + extra
		}
		s := Store{
			Key: c.key, Section: SectionNix, Name: c.name,
			Path:       filepath.Join(o.NixStore, "*"+c.suffix),
			Reclaimer:  reclaimer,
			Verdict:    verdict,
			Note:       note,
			Count:      len(byClass[c.key]),
			CountLabel: "paths",
		}
		if s.Count == 0 {
			s.Sizing = SizingAbsent
			out = append(out, s)
			continue
		}
		sizeClass(&s, byClass[c.key], o)
		out = append(out, s)
	}
	return out
}

// sizeClass sums a set of store paths under ONE shared budget — the class is the
// unit a budget is spent on, so a class of 250 paths cannot cost 250 budgets.
func sizeClass(s *Store, roots []string, o Options) {
	start := o.Now()
	deadline := start.Add(o.Budget)
	s.Sizing = SizingMeasured
	done := 0
	for _, root := range roots {
		remaining := deadline.Sub(o.Now())
		if o.Budget > 0 && remaining <= 0 {
			s.Sizing = SizingPartial
			s.Reason = fmt.Sprintf("walk budget %s exhausted after %d of %d paths", o.Budget, done, len(roots))
			break
		}
		done++
		res, err := o.Walk(root, time.Time{}, remaining, o.Now)
		if err != nil {
			s.Unreadable++
			continue
		}
		s.Bytes += res.Bytes
		s.Files += res.Files
		if res.Partial {
			s.Sizing = SizingPartial
			s.Reason = fmt.Sprintf("walk budget %s exhausted", o.Budget)
			break
		}
	}
	if s.Unreadable > 0 && s.Sizing == SizingMeasured {
		s.Sizing = SizingPartial
		s.Reason = fmt.Sprintf("%d path(s) unreadable", s.Unreadable)
	}
	s.Elapsed = o.Now().Sub(start).Round(time.Millisecond).String()
	if s.Sizing == SizingMeasured {
		s.Reason = "apparent size; nix hardlinks are counted in every path that holds them"
	}
}

// SectionDurable is every known workspace's durable dir (docs/reference/jail-home.md#storage-classes-and-the-durable-dir
// §5.4): the agents' scratch worktrees and clones under `<workspace>/.yolo/durable`.
const SectionDurable = "workspace durable dirs"

// durableStores is one row per workspace this command already knows — the workspaces of the
// runtime's yolo containers (prune.FindYoloWorkspaces) — whose durable dir exists. A
// workspace with none gets no row: there are no bytes to account for, and "absent" rows for
// every jail launched before the durable dir existed would only be noise.
//
// ⚠ THAT IS ONLY THE WORKSPACES WITH A CONTAINER THE RUNTIME STILL LISTS. Jails run with
// `--rm`, so a workspace whose jail has exited has no row, and those are exactly the durable
// dirs most likely to be forgotten. yolo keeps no durable list of workspaces to read instead
// (DS-D22 records the limit); the launch line and `yolo check` in the workspace are the views
// that never miss one, and each row's note says so.
//
// THE VERDICT IS HUMAN AND THE RECLAIMER NONE, by OQ-DS2's ruling: only the agent that made a
// worktree knows whether it holds unlanded work, so yolo keeps the growth visible and deletes
// nothing. The figures follow DS-D3 in every frame: an lstat walk beneath an os.Root and git's
// own admin files, never git itself, never a file beneath the durable dir.
func durableStores(o Options) []Store {
	var out []Store
	for _, ws := range knownWorkspaces(o) {
		dir := durable.HostPath(ws)
		// Every read goes through durable.Open, which refuses a link at `.yolo` as well as
		// at `durable`: the jail can point `.yolo` at any host directory, whose names and
		// sizes a by-path read would print here.
		root, err := durable.Open(ws)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			out = append(out, Store{
				Key: "durable." + shortHash(ws), Section: SectionDurable,
				Name: filepath.Base(ws) + "/.yolo/durable", Path: dir,
				Verdict: VerdictHuman, Sizing: SizingUnknown,
				Reason:    durable.Printable(durable.Reason(err, ws)),
				Reclaimer: Reclaimer{Detail: "the user's work; yolo never reclaims it — `git worktree remove`"},
			})
			continue
		}
		root.Close()
		sc := durable.ScanDir(durable.ScanOptions{Workspace: ws,
			Aliases: map[string]string{"/workspace": ws}})
		s := Store{
			Key:        "durable." + shortHash(ws),
			Section:    SectionDurable,
			Name:       filepath.Base(ws) + "/.yolo/durable",
			Path:       dir,
			Count:      len(sc.Worktrees),
			CountLabel: "worktrees",
			Verdict:    VerdictHuman,
			Reclaimer:  Reclaimer{Detail: "the user's work; yolo never reclaims it — `git worktree remove`"},
		}
		sz, err := durable.Measure(ws, o.Budget, o.Now)
		switch {
		case err != nil:
			s.Sizing, s.Reason = SizingUnknown, err.Error()
		case sz.Partial:
			s.Sizing, s.Bytes, s.Reason = SizingPartial, sz.Bytes, fmt.Sprintf("walk budget %s exhausted", o.Budget)
		default:
			s.Sizing, s.Bytes = SizingMeasured, sz.Bytes
		}
		note := "workspace " + ws
		if len(sc.Worktrees) > 0 && !sc.Worktrees[0].LastActive.IsZero() {
			// The name is the jail's choice, and the note is rendered as rich markup, so it is
			// escaped as well as Printable: a directory named `[/dim][bold red]` stays text.
			note += fmt.Sprintf("; oldest idle %s (%s)",
				durable.HumanIdle(o.Now().Sub(sc.Worktrees[0].LastActive)), richtext.Escape(sc.Worktrees[0].Name()))
		}
		if len(sc.Others) > 0 {
			note += fmt.Sprintf("; %d other entries", len(sc.Others))
		}
		s.Note = note + ". `yolo check` in that workspace lists each worktree. Only workspaces with a " +
			"jail running, as `yolo ps` lists them, get a row here."
		out = append(out, s)
	}
	return out
}

// SectionSetups is every known workspace's `.yolo/setups` tree: per-setup homes and state.
const SectionSetups = "workspace setup dirs"

// SectionUnifiedHome is every known workspace's `.yolo/unified-home` tree: the shared agent
// home across container setups.
const SectionUnifiedHome = "workspace unified-home dirs"

func workspaceSetupStores(o Options) []Store {
	var cutoff time.Time
	if o.Age {
		cutoff = o.Now().Add(-time.Duration(o.AgeDays * 24 * float64(time.Hour)))
	}
	var out []Store
	for _, ws := range knownWorkspaces(o) {
		dir := paths.SetupsDir(ws)
		root, err := paths.OpenWorkspaceStateRel(ws, "setups")
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			out = append(out, Store{
				Key:       "setups." + shortHash(ws),
				Section:   SectionSetups,
				Name:      filepath.Base(ws) + "/.yolo/setups",
				Path:      dir,
				Verdict:   VerdictHuman,
				Sizing:    SizingUnknown,
				Reason:    durable.Printable(durable.Reason(err, ws)),
				Reclaimer: Reclaimer{Func: "PruneWorkspaceSetups", Command: setupsPruneCommand, Detail: "per-setup homes and state; opt-in `yolo prune --workspace-setups-age <days> --apply`"},
			})
			continue
		}
		res := walkStateRoot(root, cutoff, o.Budget, o.Now)
		root.Close()
		setups := paths.SetupStateNames(ws)
		s := Store{
			Key:        "setups." + shortHash(ws),
			Section:    SectionSetups,
			Name:       filepath.Base(ws) + "/.yolo/setups",
			Path:       dir,
			Count:      len(setups),
			CountLabel: "setups",
			Verdict:    VerdictHuman,
			Reclaimer:  Reclaimer{Func: "PruneWorkspaceSetups", Command: setupsPruneCommand, Detail: "per-setup homes and state; opt-in `yolo prune --workspace-setups-age <days> --apply`"},
			Note: "workspace " + richtext.Escape(ws) + "; per-setup homes and state. Default `yolo prune` only dedups " +
				"and sweeps allowlisted agent logs; pass `--workspace-setups-age <days> --apply` to prune old setup files.",
		}
		foldWalkResult(&s, res, o)
		out = append(out, s)
	}
	return out
}

func workspaceUnifiedHomeStores(o Options) []Store {
	var cutoff time.Time
	if o.Age {
		cutoff = o.Now().Add(-time.Duration(o.AgeDays * 24 * float64(time.Hour)))
	}
	var out []Store
	for _, ws := range knownWorkspaces(o) {
		dir := paths.UnifiedHome(ws)
		root, err := paths.OpenUnifiedHomeRoot(ws)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			out = append(out, Store{
				Key:       "unifiedhome." + shortHash(ws),
				Section:   SectionUnifiedHome,
				Name:      filepath.Base(ws) + "/.yolo/unified-home",
				Path:      dir,
				Verdict:   VerdictHuman,
				Sizing:    SizingUnknown,
				Reason:    durable.Printable(durable.Reason(err, ws)),
				Reclaimer: Reclaimer{Func: "PruneWorkspaceUnifiedHome", Command: unifiedHomePruneCommand, Detail: "shared workspace agent home; opt-in `yolo prune --workspace-unified-home-age <days> --apply`"},
			})
			continue
		}
		res := walkStateRoot(root, cutoff, o.Budget, o.Now)
		root.Close()
		s := Store{
			Key:       "unifiedhome." + shortHash(ws),
			Section:   SectionUnifiedHome,
			Name:      filepath.Base(ws) + "/.yolo/unified-home",
			Path:      dir,
			Verdict:   VerdictHuman,
			Reclaimer: Reclaimer{Func: "PruneWorkspaceUnifiedHome", Command: unifiedHomePruneCommand, Detail: "shared workspace agent home; opt-in `yolo prune --workspace-unified-home-age <days> --apply`"},
			Note: "workspace " + richtext.Escape(ws) + "; shared across container setups. Default `yolo prune` only sweeps " +
				"allowlisted agent logs; pass `--workspace-unified-home-age <days> --apply` to prune old files (Claude transcripts preserved).",
		}
		foldWalkResult(&s, res, o)
		out = append(out, s)
	}
	return out
}

// shortHash names a per-workspace row's ledger key stably.
func shortHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])[:16]
}

// macosUserRuntime is the native macOS backend's runtime name, which names no container runtime.
const macosUserRuntime = "macos-user"

// macosUserContainerTrigger is the trigger a row names on macos-user when its reclaimer is a pass
// that runtime's own `yolo prune` prints as not applicable: the prune of a container runtime on the
// same Mac, which does run it.
const macosUserContainerTrigger = "`YOLO_SETUP=apple-container-self yolo prune --apply` (or YOLO_SETUP=podman-self)"

// onMacosUserContainerPass rewrites, for macos-user, a row whose reclaimer is a container
// runtime's pass. The reclaimer and the yolo verdict stay, because a container runtime on this Mac
// runs the pass; the trigger becomes that runtime's prune, and the note says macos-user's own does
// not run pass ("" is "this pass"), plus also, what that prune still does in the dir ("" for
// nothing).
//
// WITHOUT THIS THE ROW CLAIMS A SWEEP THAT NEVER COMES: on macos-user `yolo prune` prints these
// sections as not applicable and runs nothing in them, so a row naming the plain
// `yolo prune --apply` would send the user to a command that leaves the bytes where they are.
func onMacosUserContainerPass(s *Store, pass, also string) {
	if pass == "" {
		pass = "this pass"
	}
	s.Reclaimer.Trigger = macosUserContainerTrigger
	if s.Reclaimer.Command != "" {
		s.Reclaimer.Command = "YOLO_SETUP=apple-container-self " + pruneApply
	}
	note := "macos-user's `yolo prune` does not run " + pass + "; the prune of a container runtime " +
		"on this Mac does, and with none, nothing does"
	if also != "" {
		note += "; " + also
	}
	if s.Note != "" {
		note = s.Note + " — " + note
	}
	s.Note = note
}

// SectionMacosUser is the macos-user backend's own storage outside the state dir: the host-owned
// staging root every launch stages its copies into, and the sandbox account's machine-tier stores.
const SectionMacosUser = "macos-user sandbox account"

// SectionPodmanWorkloads is the dedicated yolo-workloads Podman machine (docs/design/
// seatbelt-podman-workloads.md). It is listed only when present, and is never yolo's to reclaim.
const SectionPodmanWorkloads = "yolo-workloads podman machine (darwin)"

// SectionMacosUserLegacy is the root-owned dir an older yolo staged into, listed only when present.
const SectionMacosUserLegacy = "macos-user legacy state (older yolo)"

// podmanWorkloadsStores lists the yolo-workloads VM's disk when the machine is PRESENT on darwin.
//
// PRESENCE IS NOT LIFECYCLE STATE: a VM whose inspect names it gets a row whatever its state, and
// one yolo does not recognize (its State is neither running nor stopped) still does, with its disk
// measured when the image can be read. Only a positive absence or an inspect that proves nothing
// gets no row. The row is NOT yolo's to reclaim: yolo removes nothing here, and the note names the
// one command the user runs by hand (PMW-D5). A VM yolo created is still the user's disk to remove.
func podmanWorkloadsStores(o Options) []Store {
	platform := o.hostPlatform
	if platform == "" {
		platform = hostcas.HostPlatform()
	}
	if !strings.HasPrefix(platform, "darwin/") {
		return nil
	}
	st := o.PodmanWorkloads()
	if !st.Present {
		return nil
	}
	machine := macosuser.PodmanWorkloadsMachine
	s := Store{
		Key: "podman.yolo-workloads", Section: SectionPodmanWorkloads, Name: machine,
		Path: st.ImagePath, Reclaimer: Reclaimer{Command: "podman machine rm " + macosuser.PodmanWorkloadsMachine}, Verdict: VerdictHuman,
		Note: "the yolo-workloads podman machine (state " + stateLabel(st.State) + "); yolo does not " +
			"reclaim it, and `yolo prune` never removes it. To remove it by hand, run: " +
			"podman machine rm " + machine,
	}
	if s.Path == "" {
		s.Path = "podman machine " + machine
	}
	if st.Err != nil {
		s.Note += ". Its inspect reported: " + st.Err.Error()
	}
	if st.ImageBytes <= 0 {
		s.Sizing = SizingUnknown
		s.Reason = "its disk image could not be measured here"
		return []Store{s}
	}
	s.Sizing, s.Bytes, s.Files = SizingMeasured, st.ImageBytes, 1
	return []Store{s}
}

// stateLabel names a machine's lifecycle state for a note, and says so when yolo could not read one.
func stateLabel(state string) string {
	if state == "" {
		return "unreadable"
	}
	return state
}

// macosUserStores inventories that storage: one row per child of the staging root, one per
// machine-tier store of the sandbox home and, when an older yolo left it, one per child of the
// legacy state dir in a section of its own. NOTHING IN YOLO RECLAIMS ANY OF IT, so every row is
// the user's to decide about and its note says how.
//
// IT RUNS NO sudo. The staging root is the host user's, so every row there is measurable and every
// command it names runs as that user. The legacy dir is root-owned and world-readable except
// env/, which is 0700 and is never read: it is unknown, naming the `sudo du -sh` that measures it,
// and the sudo commands a legacy row names are for the user to run by hand. The sandbox home is
// read as the host user, who is in the sandbox account's group, and ONLY the named stores are
// walked: the whole home is not this command's to walk (its other directories are links into each
// workspace, and macOS guards a home's contents with TCC prompts).
//
// Neither the staging root nor the home on a Mac is one absent row naming `yolo yolo-account create`; not
// a Mac is no rows.
func macosUserStores(o Options) []Store {
	roots := o.MacosUser()
	if !roots.OK {
		return nil
	}
	stateDir, home := roots.StateDir, roots.Home
	state, stateExists := macosUserStateRows(o, stateDir, stagingFlavor)
	homeRows, homeExists := macosUserHomeRows(o, home)
	var rows []Store
	if !stateExists && !homeExists {
		rows = []Store{{
			Key: "macos.absent", Section: SectionMacosUser, Name: "(no sandbox account)", Path: stateDir,
			Sizing: SizingAbsent, Reclaimer: none(), Verdict: VerdictHuman,
			Note: "neither " + stateDir + " nor " + home + " exists, so this Mac has no macos-user " +
				"backend set up; `yolo yolo-account create` creates the account it runs as",
		}}
	} else {
		rows = append(state, homeRows...)
	}
	if roots.LegacyDir != "" {
		legacy, _ := macosUserStateRows(o, roots.LegacyDir, legacyFlavor(roots.LegacyDir))
		rows = append(rows, legacy...)
	}
	return rows
}

// macosUserFlavor is what differs between the two roots macosUserStateRows lists: the host-owned
// staging root a launch writes today and the root-owned dir an older yolo wrote.
type macosUserFlavor struct {
	section, keyPrefix string
	// owned is how a note names the root's owner, "host-owned" or "root-owned".
	owned string
	// removeTree, removeFiles and inspect spell the manual commands a note names. Each path is
	// literal, NEVER A GLOB: the user's own shell expands a glob before the command runs, and the
	// legacy env/ is a dir only root can list, where a pattern matches nothing (zsh, macOS's
	// default shell, refuses with "no matches found"; bash hands rm the literal pattern, which
	// -f then ignores with exit 0).
	removeTree  func(path string) string
	removeFiles func(paths ...string) string
	inspect     func(path string) string
	// unknown is the sentence an unreadable row ends with.
	unknown func(path string) string
	// skipWalk names children this command must not read at all.
	skipWalk map[string]bool
	// suffix ends every row's note.
	suffix string
	// legacy is the dir no launch writes any more, so no row there says a launch replaces it.
	legacy bool
}

// stagingFlavor is the host-owned staging root (PL-1, PL-2). A per-launch tree there is sealed
// 0555, which blocks its owner's rm as well, so a tree's removal unseals it first.
var stagingFlavor = macosUserFlavor{
	section: SectionMacosUser, keyPrefix: "macos.state.", owned: "host-owned",
	removeTree: func(p string) string { return "chmod -R -- u+w " + p + " && rm -rf -- " + p },
	removeFiles: func(ps ...string) string {
		return "rm -f -- " + strings.Join(ps, " ")
	},
	inspect: func(p string) string { return "ls -la -- " + p },
	unknown: func(p string) string {
		return "not readable as this user, though yolo makes the staging root this user's; `ls -ld " + p +
			"` shows its owner and mode"
	},
}

// legacyFlavor is the root-owned dir an older yolo staged into (PL-8). Nothing in yolo removes it
// or reads its env/, and a launch no longer writes there.
func legacyFlavor(dir string) macosUserFlavor {
	return macosUserFlavor{
		section: SectionMacosUserLegacy, keyPrefix: "macos.legacy.", owned: "root-owned", legacy: true,
		removeTree: func(p string) string { return "sudo rm -rf " + p },
		removeFiles: func(ps ...string) string {
			return "sudo rm -f " + strings.Join(ps, " ")
		},
		inspect:  func(p string) string { return "sudo ls -la -- " + p },
		unknown:  sudoDu,
		skipWalk: map[string]bool{"env": true},
		suffix: ". A launch no longer writes " + dir + "; an older yolo's still-running sessions may, " +
			"so end them first, and nothing in yolo removes it",
	}
}

// macosUserPerWorkspaceLeaves names the staged dirs' children whose entries are keyed by a
// workspace or launch: what each copy is, its useful count label, and a safe exact-path removal
// command when one exists. A nil remove means paths are retained by identity and no
// workspace-wide removal is safe to recommend.
var macosUserPerWorkspaceLeaves = map[string]struct {
	what       string
	countLabel string
	remove     func(f macosUserFlavor, stateDir string) string
}{
	"packs": {"per-launch immutable guest trees and legacy workspace trees", "entries", nil},
	"home-overlay": {"each jail's staged skills and briefings", "jails", func(f macosUserFlavor, sd string) string {
		return f.removeTree(macosuser.StagedHomeOverlay(cnamePlaceholder, sd))
	}},
	"ctx": {"each jail's staged context tree (its /ctx)", "jails", func(f macosUserFlavor, sd string) string {
		return f.removeTree(macosuser.StagedCtxRoot(cnamePlaceholder, sd))
	}},
	"env": {"each jail's session environment files", "", func(f macosUserFlavor, sd string) string {
		return f.removeFiles(macosuser.SandboxEnvFile(cnamePlaceholder, sd),
			macosuser.SandboxDaemonEnvFile(cnamePlaceholder, sd))
	}},
}

// cnamePlaceholder stands for a jail's name in a command a note prints.
const cnamePlaceholder = "<cname>"

// cnamePlaceholderMeaning says what cnamePlaceholder stands for in a staging root a launch still
// writes: a jail's name, which is per workspace and setup (named-setups-plan.md SUP-D2, slice 6b).
const cnamePlaceholderMeaning = "; <cname> is the jail's name, one per workspace and setup, as `yolo ps` lists it"

// macosUserStateRows is one row per child of a staged dir, plus one for its loose files (the
// per-workspace Seatbelt profiles), in f's section. exists is false only when the dir is absent.
func macosUserStateRows(o Options, stateDir string, f macosUserFlavor) (rows []Store, exists bool) {
	entries, err := os.ReadDir(stateDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false
	}
	teardown := "`yolo yolo-account remove` does not remove it"
	if err != nil {
		s := Store{Key: strings.TrimSuffix(f.keyPrefix, "."), Section: f.section, Name: stateDir, Path: stateDir,
			Sizing: SizingUnknown, Reason: err.Error(), Reclaimer: none(), Verdict: VerdictHuman,
			Note: "the " + f.owned + " dir macos-user launches stage into; " + f.unknown(stateDir) + f.suffix}
		return []Store{s}, true
	}
	var loose int64
	var looseFiles, profiles int
	for _, e := range entries {
		info, err := e.Info()
		if err != nil || info.Mode()&os.ModeSymlink != 0 {
			continue
		}
		name := e.Name()
		if !info.IsDir() {
			loose += info.Size()
			looseFiles++
			if strings.HasPrefix(name, "profile-") && strings.HasSuffix(name, ".sb") {
				profiles++
			}
			continue
		}
		path := filepath.Join(stateDir, name)
		s := Store{Key: f.keyPrefix + name, Section: f.section, Name: path + "/", Path: path,
			Verdict: VerdictHuman}
		if f.skipWalk[name] {
			s.Sizing, s.Reason = SizingUnknown, "readable by root alone; not read"
		} else {
			sizeRootOwned(&s, path, o)
		}
		leaf, perWorkspace := macosUserPerWorkspaceLeaves[name]
		switch {
		case perWorkspace:
			if leaf.remove == nil && !f.legacy {
				s.Reclaimer = Reclaimer{Func: "macosuser.PrunePackTrees",
					Detail: "per-launch trees no running launch claims and no sandbox process may read", Command: pruneApply, Trigger: "yolo prune --apply"}
				s.Verdict = VerdictYolo
				s.Note = leaf.what + ", " + f.owned + ". A launch removes its own tree once its guest has exited; " +
					"`yolo prune --apply` removes one a launch had to keep once no sandbox process may still read it. " +
					"A legacy workspace tree (no `.<tree id>` in its name) is not reclaimed: inspect it with `" +
					f.inspect("<exact-path>") + "` and remove it with `" + f.removeTree("<exact-path>") + "`; " + teardown
			} else if leaf.remove == nil {
				s.Reclaimer = Reclaimer{Detail: "no automatic reclaimer; a guest consumer may still hold a launch tree"}
				s.Note = leaf.what + ", " + f.owned + ", left by an older yolo; yolo does not reclaim it. Inspect a tree with `" +
					f.inspect("<exact-path>") + "` before you remove it (`" + f.removeTree("<exact-path>") + "`); " + teardown
			} else if f.legacy {
				s.Reclaimer = Reclaimer{Detail: "no reclaimer; no launch writes here any more"}
				s.Note = leaf.what + ", " + f.owned + ", left by an older yolo. Each workspace's copy stays until " +
					"you remove it: `" + leaf.remove(f, stateDir) + "`; " + teardown
			} else if name == "home-overlay" {
				s.Reclaimer = Reclaimer{
					Func:    "macosuser.PruneStagedHomeOverlays",
					Detail:  "staged overlays for jails with no running session and no sandbox process that may read them",
					Command: pruneApply, Trigger: "yolo prune --apply",
				}
				s.Verdict = VerdictYolo
				s.Note = leaf.what + ", " + f.owned + " and replaced in place by that jail's next launch. " +
					"`yolo prune --apply` removes a copy whose jail has no running session and no sandbox process may still read it; " +
					"or remove one by hand: `" + leaf.remove(f, stateDir) + "`" + cnamePlaceholderMeaning + "; " + teardown
			} else if name == "ctx" {
				s.Reclaimer = Reclaimer{
					Func:    "macosuser.PruneStagedCtx",
					Detail:  "staged context trees for jails with no running session and no sandbox process that may read them",
					Command: pruneApply, Trigger: "yolo prune --apply",
				}
				s.Verdict = VerdictYolo
				s.Note = leaf.what + ", " + f.owned + " and replaced in place by that jail's next launch. " +
					"`yolo prune --apply` removes a copy whose jail has no running session and no sandbox process may still read it; " +
					"or remove one by hand: `" + leaf.remove(f, stateDir) + "`" + cnamePlaceholderMeaning + "; " + teardown
			} else {
				s.Reclaimer = Reclaimer{Detail: "a launch replaces its own jail's copy; nothing removes another's"}
				s.Note = leaf.what + ", " + f.owned + " and replaced in place by that jail's next launch. A " +
					"workspace and setup you no longer launch keeps its copy until you remove it: `" +
					leaf.remove(f, stateDir) + "`" + cnamePlaceholderMeaning + "; " + teardown
			}
			if f.skipWalk[name] {
				// Counting is reading: the dir's entries are root's to list.
			} else if n, ok := countEntries(path); ok && leaf.countLabel != "" {
				s.Count, s.CountLabel = n, leaf.countLabel
			}
		case name == "bin" && f.legacy:
			s.Reclaimer = Reclaimer{Detail: "no reclaimer; no launch writes here any more"}
			s.Note = "the yolo binaries an older yolo staged, " + f.owned + "; remove them with `" +
				f.removeTree(path) + "`; " + teardown
		case name == "bin":
			s.Reclaimer = Reclaimer{Detail: "every launch replaces it"}
			s.Note = "the staged yolo binary and the sandbox's own yolo binaries, " + f.owned + ", one copy for the " +
				"machine that every launch replaces; " + teardown
		case f.legacy:
			s.Reclaimer = none()
			s.Note = f.owned + ", left by an older yolo; remove it with `" + f.removeTree(path) + "`; " + teardown
		default:
			s.Reclaimer = none()
			s.Note = f.owned + ", under the dir macos-user launches stage into; " + teardown
		}
		if s.Sizing == SizingUnknown {
			s.Note += ". " + f.unknown(path)
		}
		s.Note += f.suffix
		rows = append(rows, s)
	}
	if looseFiles > 0 {
		detail := "a launch rewrites its own jail's profile"
		meaning := cnamePlaceholderMeaning
		if f.legacy {
			detail, meaning = "no reclaimer; no launch writes here any more", ""
		}
		rows = append(rows, Store{
			Key: f.keyPrefix + "_files", Section: f.section, Name: stateDir + "/ (loose files)", Path: stateDir,
			Sizing: SizingMeasured, Bytes: loose, Files: looseFiles, Count: profiles, CountLabel: "profiles",
			Reclaimer: Reclaimer{Detail: detail}, Verdict: VerdictHuman,
			Note: "the per-jail Seatbelt profiles (profile-<cname>.sb), " + f.owned + ", one per workspace and setup " +
				"launched; a workspace and setup you no longer launch keeps its own until you remove it: `" +
				f.removeFiles(filepath.Join(stateDir, "profile-<cname>.sb")) + "`" + meaning + "; " + teardown + f.suffix,
		})
	}
	return rows, true
}

// macosUserHomeRows is the sandbox home's two machine-tier stores, the only parts of that home
// this command walks. exists is false only when the home itself is absent.
func macosUserHomeRows(o Options, home string) (rows []Store, exists bool) {
	if _, err := os.Lstat(home); errors.Is(err, fs.ErrNotExist) {
		return nil, false
	}
	teardown := "`yolo yolo-account remove` deletes it with the account's home"
	for _, h := range []struct{ key, path, note string }{
		{"macos.home.mise", macosuser.SandboxMiseData(home),
			"the sandbox account's mise tool store, shared by every macos-user workspace; nothing in yolo prunes it, and " + teardown},
		{"macos.home.cache", filepath.Join(home, ".cache"),
			"the sandbox account's ~/.cache, shared by every macos-user workspace; the cache purge covers yolo's own " +
				"cache/, not this, and " + teardown},
	} {
		s := Store{Key: h.key, Section: SectionMacosUser, Name: h.path, Path: h.path,
			Reclaimer: none(), Verdict: VerdictHuman, Note: h.note}
		sizeRootOwned(&s, h.path, o)
		if s.Sizing == SizingUnknown {
			s.Note += ". " + sudoDu(h.path)
		}
		rows = append(rows, s)
	}
	return rows, true
}

// sizeRootOwned is sizeStore for a tree this user may not be able to read: a walk that could
// read NOTHING (its root refused, so no file and no byte was counted) is UNKNOWN, not "≥ 0 B",
// which is a lower bound with no information in it wearing a figure's clothes.
func sizeRootOwned(s *Store, root string, o Options) {
	sizeStore(s, root, o)
	if s.Sizing == SizingPartial && s.Files == 0 && s.Bytes == 0 && s.Unreadable > 0 {
		s.Sizing = SizingUnknown
		s.Reason = "not readable as this user"
	}
}

// sudoDu is the sentence an unreadable root-owned row ends with: the one command that measures
// it, which this command does not run.
func sudoDu(path string) string {
	return "`sudo du -sh " + path + "` measures it; this command runs no sudo"
}

// countEntries counts a directory's children, false when it cannot be read.
func countEntries(dir string) (int, bool) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0, false
	}
	return len(entries), true
}
