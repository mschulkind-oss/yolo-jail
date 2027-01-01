package run

// packs.go is the host-side pack pipeline (C3): resolve the user's `packs` entries,
// stage each pack's tree, and hand the results to skills staging and briefing
// composition.
//
// Everything here runs on the HOST, before the container exists, because that is
// where the inputs live: the pack store, the user config, and (later) git
// credentials. That is the "what needs the host" half of the composition-site
// ruling — the jail never reads config and never fetches.

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jailcontent"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/richtext"
	"github.com/mschulkind-oss/yolo-jail/internal/wirebridged"
)

// packCtxDir is where the staged pack trees are mounted in the jail. The entrypoint
// finds it via YOLO_PACK_ROOT rather than hardcoding it, because Apple Container gets a
// COPY at a different path (acPackRootRel) — and macos-user a third one
// (macosuser.StagedPackRoot). Three deliveries, one variable, which is why no reader
// spells a constant.
const packCtxDir = paths.ContextPacksDir

// acPackRootRel is where Apple Container's copy of the staged pack tree lands, relative
// to ws_state — the directory that backend mounts wholesale at /home/agent.
//
// IT USED TO BE THE HOST PATH, and the comment that justified that said "the AC host
// filesystem is visible". It is not: Apple Container exposes only the directories the
// launch explicitly shares, so $YOLO_PACK_ROOT named a path that does not exist in the
// jail (issue #44, reproduced four ways on a fresh AC jail — `ls $YOLO_PACK_ROOT`
// ENOENT, no `packs` under /ctx, nothing in /proc/mounts, and no pack.json anywhere
// outside the checkout). LoadJailPacks then read an absent root as "no packs", so no
// pack-declared program installed and no launch flag rendered, while everything that
// needs no tree — the guardrails shims, the briefings, the managed settings.json — went
// on rendering. The jail looked provisioned and had no agent in it.
//
// A DOT-DIR, beside acCtxDirRel and for its reason: ws_state is the jail's $HOME, and a
// launch-owned tree at the top of it should not show up in the agent's `ls ~`.
const acPackRootRel = ".yolo-packs"

// acPackRootInJail is what YOLO_PACK_ROOT names on Apple Container: acPackRootRel as the
// jail sees it, through the ws_state → /home/agent bind.
const acPackRootInJail = "/home/agent/" + acPackRootRel

// officialStagingDir is the subdir of a pack tree holding the EMBEDDED packs, the one name
// under it that is never a configured pack's slug (a slug cannot start with '_': Slug escapes
// every character outside [A-Za-z0-9.-] as "_xx", so "_official" is not reachable from any
// pack name). The jail's loader walks it before the tree's top level
// (entrypoint.LoadJailPacks), and so does loadUnrecordedPackTree.
const officialStagingDir = "_official"

// touchAgentStagingDir stamps AGENTS_DIR/<cname>'s own mtime, so that the agent-staging
// reaper's AGE FLOOR actually covers the window this launch is about to spend inside.
//
// THE FLOOR ALREADY CLAIMS TO DO THIS and could not. prune.PruneOrphanAgentStaging keeps a
// dir "modified within olderThan … covering a jail mid-startup whose container/tracking
// record hasn't landed yet" — but it reads AGENTS_DIR/<cname>'s mtime while staging writes
// below a CHILD (the shared `packs` tree then; a new tree under `pack-trees` now), and on a
// RELAUNCH that child already exists, so MkdirAll is a no-op and the parent keeps whatever
// mtime a previous session left. Measured on the host that failed: weeks-old parents with
// seconds-old contents inside.
//
// The window is real and wide: stagePacks runs early in Run (run.go), and the dir is only
// protected by NAME once runtimeWriteTracking records it — which happens after the argv is
// assembled, with the nix build, the briefing refresh and AUTO-CAPTURE in between. A
// capture sub-launch is a full in-process Run of its own (internal/cli.runCaptureJail), so
// its housekeeping slot sweeps with ITS cname as the launching one; adding the launching
// cname to `known` (housekeeping.go) therefore cannot spare the OUTER jail, and did not.
// The observed symptom was four "declares a `files` tree that is not in its staged content"
// warnings followed by `Error: statfs …/agents/<cname>/packs: no such file or directory`.
//
// A timestamp rather than a name is deliberate: it protects the dir from EVERY sweeper in
// EVERY process — a concurrent launch of another workspace, a capture sub-launch, a manual
// `yolo prune` — without any of them having to learn who else is mid-launch.
//
// REAL WALL CLOCK, not o.Now(): this writes a filesystem mtime that a different process
// will compare against its own clock, so an injectable logical clock has nothing to offer
// here (same reasoning as waitServiceReady's, loopholesruntime.go).
//
// Best-effort. A launch must not fail because a timestamp could not be set; the worst case
// is the behaviour that shipped before this existed.
func touchAgentStagingDir(cname string) {
	now := time.Now()
	_ = os.Chtimes(filepath.Join(paths.AgentsDir(), cname), now, now)
}

// stagePacks stages every pack for this run — the EMBEDDED official packs plus the
// user's configured ones — into a NEW pack tree of this launch's own (packtree.go), and returns
// the tree and the packs loaded from it, so the mount assembler can act on their declarations.
//
// ONE TREE PER LAUNCH, NEVER EDITED AFTERWARDS (docs/reference/pack-system.md#oq-pk2, ruled (c)).
// It used to sync one shared tree, AGENTS_DIR/<cname>/packs, on every invocation, an attach
// included, so a running jail's /ctx/packs showed whatever the config said at the last entry.
// Now the tree a jail boots from is the tree it keeps: an attach stages a tree of its own, which
// nothing binds, compares it with the jail's and discards it (runningJailPackView).
//
// The packs come back IN THE ONE PRECEDENCE ORDER (config.PackSelection.Packs, OQ-NC4): config
// order, then the closure's additions, then the conventional local pack. Later wins, at every
// notch, and the tree records that order for the boot and an attach.
//
// FAIL-CLOSED (A12): a pack that cannot be staged is an error. A jail that comes up
// silently missing a pack the user asked for is the failure mode this whole cluster of
// work exists to remove — and unlike a warning, an error is seen. A refused staging takes its
// partial tree with it: nothing holds it, and nothing else knows its name.
//
// Sets jailcontent.SetPackSkillDirs as a side effect, which PrepareSkills consumes on the
// next call. Ordering is therefore load-bearing: stagePacks runs first.
func (o *Options) stagePacks(cname string) (string, []*packload.Pack, []jailcontent.PackBriefing, error) {
	var read []packsrc.SkillPayloadResult
	tree, loaded, briefings, _, _, err := o.stagePacksWithMode(cname, true, &read)
	return tree, loaded, briefings, err
}

// stagePacksWithMode stages the selected packs. When read is non-nil it receives the results of the
// read-only skill pass, which the fresh launch's writer reuses (SkillResolveOptions.Prior).
func (o *Options) stagePacksWithMode(cname string, materialize bool, read *[]packsrc.SkillPayloadResult) (string, []*packload.Pack, []jailcontent.PackBriefing, []config.PackEntry, map[string]packStageMeta, error) {
	var entries []config.PackEntry
	var wsRes config.WorkspacePacksResult
	var err error
	if sp := o.shared; sp != nil && o.TrialLayer == nil && o.OnlyPacks == nil {
		// The config gate already resolved these entries and nothing since has changed config
		// (HLC-D3 step 1); its warnings are replayed so none is lost.
		entries, wsRes = append([]config.PackEntry(nil), sp.entries...), sp.wsRes
		for _, msg := range sp.warnings {
			o.pr(o.Stderr).print("[yellow]Warning: packs: " + msg + "[/yellow]")
		}
		o.sharedUsed = true
	} else {
		entries, wsRes, err = config.LoadEffectivePacksWithTrial(o.Workspace, o.TrialLayer, func(msg string) {
			o.pr(o.Stderr).print("[yellow]Warning: packs: " + msg + "[/yellow]")
		})
	}
	if err != nil {
		return "", nil, nil, nil, nil, fmt.Errorf("packs: %w", err)
	}
	o.noteWorkspacePacks(wsRes)
	// A fork BUILD's narrowed selection (Options.OnlyPacks, seal.go): the fork and its configured
	// base, and whatever those two join.
	if o.EnvPacks != nil {
		entries, err = config.PackEntriesFromNames(o.EnvPacks)
		if err != nil {
			return "", nil, nil, nil, nil, fmt.Errorf("env packs: %w", err)
		}
	} else {
		entries = o.narrowedPackEntries(entries)
	}
	var tree string
	if materialize {
		tree, err = newPackTree(cname)
		if err != nil {
			return "", nil, nil, nil, nil, err
		}
		touchAgentStagingDir(cname)
	}
	loaded, briefings, meta, err := o.stagePacksReusing(tree, entries, false, true, nil, read)
	if err == nil && materialize {
		err = writePackTreeRecord(tree, loaded, o.Workspace)
		if err == nil {
			writePackTreeDigests(tree, loaded, meta)
		}
	}
	if err != nil {
		if materialize {
			discardPackTree(cname, tree)
		}
		return "", nil, nil, nil, nil, err
	}
	return tree, loaded, briefings, entries, meta, nil
}

// materializePacks stages already-resolved pack entries into a new per-launch pack tree on disk
// for a fresh container launch that initially resolved packs in declaration mode. Disclosures
// already printed by resolveRunPacks are suppressed so they are not emitted twice.
//
// With a plan (packstageplan.go) it copies the files that resolution chose and resolves nothing
// again. A pack the plan no longer matches is staged from its entry, which is where a changed pack is
// read, checked and refused, and the rest keep the copies the plan made.
func (o *Options) materializePacks(cname string, entries []config.PackEntry, plan *packStagePlan) (string, []*packload.Pack, []jailcontent.PackBriefing, map[string]packStageMeta, error) {
	tree, err := newPackTree(cname)
	if err != nil {
		return "", nil, nil, nil, err
	}
	touchAgentStagingDir(cname)
	var loaded []*packload.Pack
	var briefings []jailcontent.PackBriefing
	var meta map[string]packStageMeta
	planned := false
	var ready readyPacks
	if plan != nil {
		loaded, briefings, meta, ready, err = o.stageFromPlan(tree, plan)
		if planned = err == nil; !planned {
			o.Perf.Note("launch.materialize_packs.reselect", err.Error())
		}
	}
	if !planned {
		loaded, briefings, meta, err = o.stagePacksReusing(tree, entries, true, false, ready, nil)
		if err == nil {
			err = ready.discardUnselected(loaded)
		}
	}
	if err == nil {
		hasSourcedSkills := false
		for _, p := range loaded {
			hasSourcedSkills = hasSourcedSkills || len(p.SourcedSkillRows()) > 0
		}
		// A fresh sourced-skill launch writes the final record immediately after its
		// writer-only payload resolution. Do not publish an incomplete first record.
		if !hasSourcedSkills {
			err = writePackTreeRecord(tree, loaded, o.Workspace)
		}
		if err == nil {
			writePackTreeDigests(tree, loaded, meta)
		}
	}
	if err != nil {
		discardPackTree(cname, tree)
		return "", nil, nil, nil, err
	}
	return tree, loaded, briefings, meta, nil
}

// noteWorkspacePacks prints one non-suppressible provenance line per workspace-selected pack
// on every launch (docs/reference/workspace-packs.md, "Collaborator visibility and approval", WP-D2, WP-D3).
func (o *Options) noteWorkspacePacks(wsRes config.WorkspacePacksResult) {
	if o.workspacePacksNoted {
		return
	}
	o.workspacePacksNoted = true
	out := o.pr(o.Stderr)
	for _, outcome := range wsRes.Outcomes {
		switch outcome.Status {
		case config.WorkspacePackAdmitted:
			out.print(fmt.Sprintf("[dim]pack %s: selected by %s (the workspace)[/dim]",
				richtext.Escape(outcome.Name), richtext.Escape(outcome.File)))
		case config.WorkspacePackAlsoUser:
			out.print(fmt.Sprintf("[dim]pack %s: selected by user config (also named by the workspace in %s)[/dim]",
				richtext.Escape(outcome.Name), richtext.Escape(outcome.File)))
		case config.WorkspacePackVetoed:
			out.print(fmt.Sprintf("[yellow]pack %s (from %s): skipped — vetoed by user-scope `workspace_packs`[/yellow]",
				richtext.Escape(outcome.Name), richtext.Escape(outcome.File)))
		}
	}
}

// configuredPacksForAttachDiff resolves the user's configured packs read-only (with no network
// refresh and no throwaway pack-tree staging) so a warm attach can compute diffPackSetsWithMeta
// against the running jail's live tree. Each pack carries the digest meta a staged copy would
// (packStageMetaFor). The reason is empty on success; otherwise it names the entry that cannot be
// compared in place (an unfetched git pack, a working tree that could not be snapshotted, a
// problem), so the caller falls back to full refresh/staging and says why.
func (o *Options) configuredPacksForAttachDiff() (stagedPacks, config.WorkspacePacksResult, string) {
	entries, wsRes, err := config.LoadEffectivePacksWithTrial(o.Workspace, o.TrialLayer, func(string) {})
	if err != nil {
		return stagedPacks{}, config.WorkspacePacksResult{}, "the pack config did not load: " + err.Error()
	}
	if o.EnvPacks != nil {
		var envErr error
		entries, envErr = config.PackEntriesFromNames(o.EnvPacks)
		if envErr != nil {
			return stagedPacks{}, config.WorkspacePacksResult{}, "the env pack list did not parse: " + envErr.Error()
		}
	} else {
		entries = o.narrowedPackEntries(entries)
	}
	if problems := packload.EmbeddedProblems(); len(problems) > 0 {
		return stagedPacks{}, config.WorkspacePacksResult{}, "embedded packs have problems: " + strings.Join(problems, "; ")
	}
	var metaMu sync.Mutex
	meta := map[string]packStageMeta{}
	resolveEntry := func(entry config.PackEntry) (*packload.Pack, error) {
		if entry.Embedded() && entry.Skills == nil && (len(entry.Only) > 0 || len(entry.Exclude) > 0) {
			return nil, fmt.Errorf("filtered embedded pack %s requires staging", entry.Name)
		}
		res, err := config.ResolvePack(entry, config.ResolvePackSpec{
			ReadOnlyStore: true,
			Getenv:        o.Getenv,
		})
		if err != nil {
			return nil, err
		}
		if res.WorkingTreeFallback != "" {
			return nil, errors.New(res.WorkingTreeFallback)
		}
		if len(res.Problems) > 0 || res.Pack == nil {
			return nil, fmt.Errorf("pack %s requires full staging", entry.Name)
		}
		if entry.WorkspaceFile != "" && !entry.Embedded() && res.Pack.Decl != nil {
			if probs := config.CheckWorkspacePackAdmission(res.Pack); len(probs) > 0 {
				return nil, fmt.Errorf("workspace pack %s (from %s) cannot be selected at workspace scope (%s); run `yolo pack add %s` on the host to select it in your user config",
					entry.Name, entry.WorkspaceFile, strings.Join(probs, "; "), entry.Name)
			}
		}
		res.Pack.WorkspaceFile = entry.WorkspaceFile
		metaMu.Lock()
		meta[packDiffKey(res.Pack)] = packStageMetaFor(entry, res)
		metaMu.Unlock()
		return res.Pack, nil
	}
	resolveSp := o.Perf.Span("attach.fast_pack_path.resolve_configured")
	sel, err := config.SelectPacks(entries, config.PackSelectSpec{
		Resolve:   resolveEntry,
		FailFast:  true,
		Selection: o.launchSelection(),
		Join: func(p *packload.Pack) (*packload.Pack, error) {
			return resolveEntry(config.EmbeddedPackEntry(p.Name))
		},
	})
	resolveSp.End()
	if err != nil {
		return stagedPacks{}, config.WorkspacePacksResult{}, "a configured pack cannot be compared in place: " + err.Error()
	}
	if sel.ClosureErr != nil {
		return stagedPacks{}, config.WorkspacePacksResult{}, "the configured packs do not close: " + sel.ClosureErr.Error()
	}
	return stagedPacks{packs: sel.Packs(), meta: meta}, wsRes, ""
}

// packStageMetaFor is the digest meta a pack resolved from entry carries, the fields a staged copy
// records, so the attach diff compares a configured pack the way it compares a staged one.
func packStageMetaFor(entry config.PackEntry, res config.ResolvedPack) packStageMeta {
	return packStageMeta{
		Commit:         res.Commit,
		WorkingTree:    res.WorkingTree != nil,
		Only:           entry.Only,
		Exclude:        entry.Exclude,
		FollowSymlinks: entry.IsLocal() && !entry.Embedded(),
		Source:         entry.Source,
		Local:          entry.IsLocal() || res.Pack.Local,
		Official:       res.Pack.Official,
	}
}

// stagePacksReusing stages the selected packs into stagingRoot. A pack in ready is already staged at
// its place in stagingRoot: it is selected and checked like any other, and not resolved or copied
// again. read, when non-nil, receives the read-only skill pass results (see stagePacksWithMode).
func (o *Options) stagePacksReusing(stagingRoot string, entries []config.PackEntry, quiet, resolveSkillPayloads bool, ready readyPacks, read *[]packsrc.SkillPayloadResult) ([]*packload.Pack, []jailcontent.PackBriefing, map[string]packStageMeta, error) {
	// The OFFICIAL packs, materialized out of the binary — but only the ones the config
	// NAMED. A bare `packs: ["claude"]` entry selects one; nothing is on by default.
	//
	// Opt-in rather than always-active, and the reason is honesty about what a jail
	// contains: activating six agent packs unconditionally while the launch warning said
	// "no packs are configured, so this jail has no coding agent" was a contradiction a
	// user would only discover by looking in ~/.yolo/bin/block. An empty config now really does
	// produce a jail with no agent.
	// Only the selected packs are copied into the mounted tree.
	//
	// The mount IS the filter, and it has to be: the entrypoint renders every pack it finds
	// under YOLO_PACK_ROOT, so an unselected pack left in that tree gets its surfaces
	// rendered and its hooks run in-jail. That failed loudly rather than silently (the
	// unselected packs' config dirs are not writable, so A12 halted the boot) — but "the
	// jail refuses to start because of a pack you did not ask for" is not a fix, it is the
	// same bug with a better error. A fresh tree per launch makes the filter exact by
	// construction: it holds the packs this launch selected and nothing else, so a pack
	// DROPPED from config is simply absent from the next launch's tree, with no prune to get
	// right (the shared tree needed two, and a leftover directory in it was a fully active
	// pack — a deleted test pack kept regenerating a broken `fzf` shim across launches).
	//
	// FROM THE ONE MATERIALIZATION, packload.Embedded(), which every notch reads
	// (docs/plans/notch-convergence.md row B7). This launch used to materialize a scratch copy
	// of its own out of packs.FS, so the jail and the host read the embedded packs through two
	// materializations with two answers to a problem. A broken OFFICIAL pack is a yolo bug, not
	// a user error, so it is fatal rather than a warning the user can do nothing about — and it
	// is asked FIRST, because on a problem Embedded() answers with an empty set, which would
	// otherwise read as "no pack by that name".
	if problems := packload.EmbeddedProblems(); len(problems) > 0 {
		return nil, nil, nil, fmt.Errorf("official packs: %s", problems[0])
	}
	var officialRoot string
	if stagingRoot != "" {
		officialRoot = filepath.Join(stagingRoot, officialStagingDir)
	}
	// THE ENTRIES IN CONFIG ORDER, as LoadPacks returned them. The precedence order is the one
	// selection function's (config.PackSelection.Packs, OQ-NC4 ruled A): config order, then the
	// closure's additions, then the conventional local pack last, at every notch. This launch
	// used to move the embedded entries first, so a shipped pack listed after a user's pack still
	// lost to it here and won at the host (docs/plans/notch-convergence.md row B2). The order is
	// recorded in the tree (writePackTreeRecord) for the boot and an attach to read back.

	// THE ONE SELECTION FUNCTION (config.SelectPacks, docs/plans/notch-convergence.md item 6),
	// which every host verb, `yolo check`, config validation and the lazy loophole resolvers call
	// too, so none of them can describe a narrower or wider pack set than this launch stages
	// (WG-I11, row B1). This launch's inputs to it:
	//
	//   - STAGING. An embedded entry stages through the one resolver into _official/<name>:
	//     packstage's rules, and the entry's own `only`/`exclude`, which an embedded entry's used
	//     to be accepted and ignored. A configured entry stages straight into this launch's own
	//     tree, which nothing binds yet: packstage's rules (no escaping symlink, the exec bit
	//     carried) run on the way in, and no later launch writes here again.
	//
	//     NO HOST-ACCESS GATE. A configured pack's declarations — its host files, mounts,
	//     installer URLs, host-prepended briefings, wrapped plugin hooks and shipped loopholes —
	//     are honored whoever shipped it, because naming the pack in `packs` means editing
	//     ~/.config/yolo-jail/config.jsonc as the host user, which already grants strictly more
	//     than any gate here could withhold (OQ-TP9, docs/reference/trust-paths.md, 2026-09-04).
	//     What the user gets instead is DISCLOSURE: notePackHostAccess prints what each pack reads
	//     at every launch, and startLoopholesDisclosed prints host EXECUTION before it happens.
	//
	//     THE LOCKFILE IS NOT READ HERE (OQ-TP9). Its one launch-time READ was the host-access
	//     approval gate, which is deleted: a launch resolves a fetched pack from the local mirror
	//     at the config's ref. The launch does WRITE it — RefreshConfiguredPacks, above config
	//     validation in Run, records what each git pack resolved to — and `pack status` reads it.
	//     Making resolution read the lock's COMMIT instead of the mirror's ref is worth doing, but
	//     it is correctness-of-meaning, not a gate, and it is tracked as OQ-LP8.
	//
	//   - FAIL-CLOSED (A12): the first pack that cannot be staged, or a closure the selection
	//     refuses, is the launch's error.
	//
	//   - THE CLOSURE'S TABLE is this launch's effective profile table (launchSelection: config
	//     plus `-p`, a bare `-p` folded over every bin the set installs). The closure extends the
	//     set with every pack a live `needs` entry pulls in, transitively, and with every service
	//     pack a selected profile's `via` names, so the agent a via re-points at the service's
	//     route finds a daemon there (docs/reference/wire-bridge.md §3.1, WB-D10; OQ-WG6/WG7 (c)).
	//     It runs after every entry is staged, because a configured pack's bins can be what a
	//     when_bins condition keys on (and a configured manifest can declare needs of its own),
	//     and before every pre-flight below, because "this is where the pack set becomes
	//     complete" has to mean complete: a closure-added pack is ordinary selection from here on
	//     (§3.1 step 5), so the exclusivity checks must see it exactly as the launch delivers it.
	//
	//   - EVERY ADDITION PRINTS, before its staging (WB-D12: a pack nobody typed joining a launch
	//     silently is the one forbidden behavior of the closure). Stderr, beside the other
	//     launch-time disclosure lines.
	//
	//   - AN ADDITION STAGES through the _official path, as the entry a bare name lowers to: the
	//     same resolver, with no filter to apply. An added pack is always EMBEDDED (needs and via
	//     may name only the embedded official set; the closure refuses anything wider, WB-D9 and
	//     WG-I7). Staging it rather than trusting the load is the mount-is-the-filter rule: the
	//     entrypoint renders every pack under YOLO_PACK_ROOT, so an added pack whose tree never
	//     lands is an added pack that does nothing.
	type stagedEntryWarnings struct {
		pack     *packload.Pack
		warnings []string
		err      error
	}
	var warnMu sync.Mutex
	entryWarns := make(map[string]stagedEntryWarnings, len(entries))
	joinWarns := map[string]stagedEntryWarnings{}
	meta := map[string]packStageMeta{}
	entryKey := func(e config.PackEntry) string {
		return e.Name + "\x00" + e.Source + "\x00" + e.Slug()
	}
	stageEntry := func(entry config.PackEntry, dest string) (*packload.Pack, packStageMeta, []string, error) {
		if r, ok := ready[dest]; ok {
			return r.pack, r.meta, nil, nil
		}
		return o.stagePackEntryCollectWithMeta(entry, dest)
	}
	sel, err := config.SelectPacks(entries, config.PackSelectSpec{
		Resolve: func(entry config.PackEntry) (*packload.Pack, error) {
			dest := ""
			if stagingRoot != "" {
				dest = stageEntryDest(stagingRoot, officialRoot, entry)
			}
			p, m, warns, rerr := stageEntry(entry, dest)
			warnMu.Lock()
			entryWarns[entryKey(entry)] = stagedEntryWarnings{pack: p, warnings: warns, err: rerr}
			if rerr == nil && p != nil {
				meta[packDiffKey(p)] = m
			}
			warnMu.Unlock()
			return p, rerr
		},
		FailFast:   true,
		Concurrent: true,
		Selection:  o.launchSelection(),
		Announce: func(cause string) {
			if !quiet {
				o.routineLine("%s", cause)
			}
		},
		Join: func(p *packload.Pack) (*packload.Pack, error) {
			dest := ""
			if stagingRoot != "" {
				dest = filepath.Join(officialRoot, p.Name)
			}
			p2, m, warns, jerr := stageEntry(config.EmbeddedPackEntry(p.Name), dest)
			warnMu.Lock()
			joinWarns[p.Name] = stagedEntryWarnings{pack: p2, warnings: warns, err: jerr}
			if jerr == nil && p2 != nil {
				meta[packDiffKey(p2)] = m
			}
			warnMu.Unlock()
			return p2, jerr
		},
	})
	if !quiet {
		for _, entry := range entries {
			rec, ok := entryWarns[entryKey(entry)]
			if !ok {
				continue
			}
			for _, w := range rec.warnings {
				o.pr(o.Stderr).print(w)
			}
			if rec.err != nil {
				break
			}
		}
		for _, p := range sel.Added {
			if p == nil {
				continue
			}
			if rec, ok := joinWarns[p.Name]; ok {
				for _, w := range rec.warnings {
					o.pr(o.Stderr).print(w)
				}
			}
		}
		if err != nil {
			for _, rec := range joinWarns {
				if rec.err != nil {
					for _, w := range rec.warnings {
						o.pr(o.Stderr).print(w)
					}
					break
				}
			}
		}
	}
	if sel.ClosureErr != nil {
		return nil, nil, nil, fmt.Errorf("packs: %w", sel.ClosureErr)
	}
	if err != nil {
		return nil, nil, nil, err
	}
	loaded := sel.Packs()
	if resolveSkillPayloads {
		results := o.resolveSelectedSkillPayloads(loaded, false, nil)
		if read != nil {
			*read = results
		}
	}
	skillDirs, briefings := o.collectPackContent(loaded, quiet)
	if err := o.validatePackDeclarations(loaded, skillDirs, quiet); err != nil {
		return nil, nil, nil, err
	}

	publishStagedPacks(loaded, skillDirs)
	return loaded, briefings, meta, nil
}

// collectPackContent reads the skills and briefings loaded delivers, in the packs' order. quiet
// suppresses the warnings about sources that cannot be honored.
func (o *Options) collectPackContent(loaded []*packload.Pack, quiet bool) ([]jailcontent.PackSkillSource, []jailcontent.PackBriefing) {
	var skillDirs []jailcontent.PackSkillSource
	var briefings []jailcontent.PackBriefing
	if len(loaded) > 1 {
		type packContent struct {
			skills    []jailcontent.PackSkillSource
			briefings []jailcontent.PackBriefing
			warnings  []string
		}
		perPack := make([]packContent, len(loaded))
		var wg sync.WaitGroup
		wg.Add(len(loaded))
		for i, p := range loaded {
			go func(idx int, pack *packload.Pack) {
				defer wg.Done()
				var warns []string
				skills, sWarns := o.packSkillSourceDirsBuffered(pack)
				warns = append(warns, sWarns...)
				briefs, bWarns := o.packBriefingProsesBuffered(pack.Name, pack)
				warns = append(warns, bWarns...)
				perPack[idx] = packContent{skills: skills, briefings: briefs, warnings: warns}
			}(i, p)
		}
		wg.Wait()
		for _, pc := range perPack {
			if !quiet {
				for _, w := range pc.warnings {
					o.pr(o.Stderr).print(w)
				}
			}
			skillDirs = append(skillDirs, pc.skills...)
			briefings = append(briefings, pc.briefings...)
		}
	} else {
		for _, p := range loaded {
			skillDirs = append(skillDirs, o.packSkillSourceDirs(p)...)
			if quiet {
				sources, _ := p.GovernedSources(packdecl.KindBriefing)
				for _, src := range sources {
					briefings = append(briefings, jailcontent.PackBriefing{Name: p.Name, Text: src.Text, Agents: effectiveContributionAgents(src.By), Shipped: p.Official})
				}
			} else {
				briefings = append(briefings, o.packBriefingProses(p.Name, p)...)
			}
		}
	}
	// Route every skills record through the resolved destinations BEFORE anything reads them: the
	// collision pre-flight below and the staging the jail reads (packload.SkillRoutes, OQ-S4).
	skillDirs = routeSkillSources(skillDirs, loaded)
	return skillDirs, briefings
}

// publishStagedPacks records this launch's pack set for the consumers that read it process-wide.
func publishStagedPacks(loaded []*packload.Pack, skillDirs []jailcontent.PackSkillSource) {
	jailcontent.SetPackSkillDirs(skillDirs)
	// Record the pack-contributed loophole modules for every host-side consumer, with
	// each one's origin gate already evaluated. THE convergence point
	// (docs/reference/loophole-system.md#selection-and-discovery): the seven discovery surfaces used to
	// assemble seven independent DiscoverOptions, and two of them execute host code.
	// Sequencing is already right — stagePacks runs above the backend dispatch, well
	// before assembleRunCmd and startLoopholes.
	loopholes.SetPackModules(packLoopholeModules(loaded))
	// And the supersession claims, from the same staged set and for the same reason: a
	// capability a selected pack says needs no doing is a fact about THIS launch, so it
	// has to come from what actually staged rather than from what config named.
	loopholes.SetPackSupersessions(packSupersessions(loaded))
}

// validatePackDeclarations is shared by the cached pre-approval view and actual staging.
// quiet suppresses disclosures, not refusals; validation creates no launch artifacts.
func (o *Options) validatePackDeclarations(loaded []*packload.Pack, skillDirs []jailcontent.PackSkillSource, quiet bool) error {
	// THERE USED TO BE A CONSENT PRE-FLIGHT HERE, ahead of the mechanical ones below: every
	// claim a pack made that yolo understood and declined, folded into one fatal
	// (refusedLaunchError, OQ-TP6). OQ-TP9 deleted the gate that produced those refusals, so
	// there is nothing left to fold — the pre-flights below are all about pack MECHANICS now
	// (two packs claiming one destination, a name that shadows a reserved one).
	//
	// PRE-FLIGHT: two claims on one home destination. The mount assembler emits one bind
	// per contribution with no dedup, so this would otherwise surface as podman's
	// "duplicate mount destination" — a boot failure naming neither pack. Checked here
	// because this is where the pack set becomes complete (embedded + configured), and it
	// covers the attach path too, since a collision is a config error either way.
	//
	// FAIL-CLOSED, matching the rest of stagePacks: a `files` claim is sole-owned, so a
	// second claimant is a footprint violation and one pack's content would shadow the
	// other's. Silently mounting whichever podman happened to accept is not an option
	// this file offers anywhere else.
	if conflicts := packDestConflicts(loaded, packdecl.KindFiles); len(conflicts) > 0 {
		return fmt.Errorf("packs: %s", strings.Join(conflicts, "\npacks: "))
	}
	// The OTHER files conflict, which podman cannot see: a `files` tree mounted :ro over a
	// directory an agent's config surface must be written into. Not a duplicate destination
	// (the paths differ), so the check above misses it; it surfaces as an A12 boot refusal
	// naming the surface rather than the claim that shadowed it.
	if shadowed := packFilesShadowedSurfaces(loaded); len(shadowed) > 0 {
		return fmt.Errorf("packs: %s", strings.Join(shadowed, "\npacks: "))
	}
	// The same pre-flight for a config surface IDENTITY claimed twice — the one collision in
	// this cluster that no runtime error would ever announce. `files` at least ends in a
	// podman refusal naming the wrong thing; two `config` declarations resolve in Go
	// (manifest.Merge, last-writer-wins) and the jail comes up looking fine, having flipped
	// one pack's surface `mode` and silently dropped its capture sidecars
	// (docs/reference/pack-system.md R1). Refused here for the same reason the
	// checks above are: this is where the pack set becomes complete, and it covers attach too.
	//
	// Only the CONFIG collision, not packload.Collisions wholesale: a `launch` clash between
	// two packs is documented later-wins at every other call site, so widening this to the
	// whole set would refuse launches that work today.
	if cols := packload.ConfigSurfaceCollisions(loaded); len(cols) > 0 {
		var msgs []string
		for _, c := range cols {
			msgs = append(msgs, fmt.Sprintf("two packs write the same settings file, %s (%s). %s",
				c.Target, strings.Join(c.Packs, ", "), c.Reason))
		}
		return fmt.Errorf("packs: %s", strings.Join(msgs, "\npacks: "))
	}
	// The FOURTH bespoke pre-flight: a loophole NAME claimed twice, or claimed against a
	// name yolo reserves (docs/reference/loophole-system.md#the-loophole-contribution-kind).
	// Here, beside the other
	// three, for the same reason all four are here — this is where the pack set becomes
	// complete — and fatal for the reason none of the other three quite share: a shadowed
	// loophole name means A DAEMON NOBODY AUDITED RUNNING UNDER A NAME THE USER TRUSTS.
	//
	// It is a fourth PASS rather than a row in packload.Collisions, and the design priced
	// that at zero and was wrong in three measured ways:
	//
	//  1. packload.Collisions is NEVER consulted at launch. Its two callers are the `pack
	//     footprint` report (internal/cli/pack.go) and internal/cli/check/packs.go, which
	//     passes packload.Embedded() — embedded packs only. The launch pre-flight refuses
	//     exactly the three things above, under the comment saying why widening it
	//     wholesale would refuse launches that work today.
	//  2. The generic Exclusive loop SKIPS single-pack groups (`if len(packSet) < 2`), so
	//     ONE pack declaring both `a/acme` and `vendor/acme` — both basename `acme`, both
	//     valid — collides with ITSELF and is not reported. That is the exact hole which
	//     forced ConfigSurfaceCollisions to be its own exported pass.
	//  3. Collisions takes []*packload.Pack, so bundled and reserved names are not
	//     expressible there at all — they are not packs.
	//
	// And it cannot live in loopholes.Discover: that returns []*Loophole with no error
	// channel, and internal/loopholes/resolver.go states the invariant every caller relies
	// on ("Discovery never errors … so ok is always true"). The pre-flight is the home.
	if conflicts := PackLoopholeNameConflicts(packLoopholeDecls(loaded)); len(conflicts) > 0 {
		return fmt.Errorf("packs: %s", strings.Join(conflicts, "\npacks: "))
	}

	// THE FIFTH bespoke pre-flight: a profile selector keyed to a CLI name no pack
	// installs (docs/reference/providers.md#what-the-launch-checks-and-prints). The spelling is `-p <cli>=<name>`
	// — the one that NAMES a CLI — and it keys the profile by a CLI name the way
	// `profile` does in config, which is validated there and is NOT validated
	// anywhere here, because a flag never reaches ValidateConfig. Without this the typo
	// passed silently: the key went into the table no derive read, and the launch looked
	// exactly like the profile working.
	//
	// It used to check the BARE `-p <name>` too, against the `--` command's basename;
	// that half is gone and checkProfileTargets' docstring has the why.
	//
	// Here rather than in the parse (runcmd.go), deliberately: parseRunArgs is a pure
	// fold over argv with no pack data and no error return, and this is where the pack
	// universe is knowable. FATAL, like the four above, for the same reason they are:
	// a silently inert selector is indistinguishable from a working one.
	if err := o.checkProfileTargets(); err != nil {
		return err
	}

	// THE SIXTH bespoke pre-flight: a provider NAME shipped by two declarations
	// (docs/reference/providers.md#how-the-table-composes, #pv-oq-12). Beside the others, because this is
	// where the pack set becomes complete, and FATAL because the collision has no
	// runtime symptom to fall back on: the composed providers table is keyed by name, so
	// the second shipper would silently replace the first while both packs' `footprint`
	// showed one healthy provider each. `yolo pack lint` and `yolo check` report the
	// same collision through packload.Collisions' exclusive loop (the claim target is the
	// bare name); the loop is not consulted at launch, which is why this is its own pass.
	if conflicts := packProviderNameConflicts(loaded); len(conflicts) > 0 {
		return fmt.Errorf("packs: %s", strings.Join(conflicts, "\npacks: "))
	}

	// THE SEVENTH bespoke pre-flight: an AGENT NAME claimed by two packs
	// (docs/reference/agent-briefings.md#oq-ba6, #oq-ba7). Beside the others, for the reason all seven are
	// here — this is where the pack set becomes complete, and it covers attach too — and
	// FATAL because every consumer of the name resolves it by literal against whichever
	// declaration it happens to read: `-p claude=<profile>`, `profile.claude`, and now
	// an `agents: ["claude"]` selector routing prose to "where claude reads". Two owners
	// make all three ambiguous with nothing reported.
	//
	// Its own pass rather than a row in packload.Collisions for that function's own two
	// reasons (AgentNameCollisions' docstring has them): Collisions is never consulted at
	// launch, and it could not see this claim anyway — it keys by `(kind, target)` and skips
	// non-exclusive kinds, while an agent name is claimed across FOUR kinds, two of which
	// merge by design.
	// Beside it, and FIRST: one program NAME with a recipe in two selected packs — PS-D18
	// (docs/reference/provisioner-sets.md). The user chose the provider by choosing the pack, so
	// yolo does not pick one; the refusal names every provider and says to drop all but one
	// from `packs`. AgentNameCollisions skips a clash made only of `program` claims, so this
	// is the one report of it.
	if cols := packload.ProgramProviderCollisions(loaded); len(cols) > 0 {
		var msgs []string
		for _, c := range cols {
			msgs = append(msgs, fmt.Sprintf("program %s provided by %s — %s",
				c.Target, strings.Join(c.Packs, ", "), c.Reason))
		}
		return fmt.Errorf("packs: %s", strings.Join(msgs, "\npacks: "))
	}
	// And the satisfied needs, by name (OQ-PS5): a recipe-less `program` one selected pack
	// declares and another provides. Said on every launch that has one, so where a program
	// came from is never a guess — the pack that needs it is not the pack that installs it.
	if !quiet {
		o.noteProvidedPrograms(loaded)
	}
	if cols := packload.AgentNameCollisions(loaded); len(cols) > 0 {
		var msgs []string
		for _, c := range cols {
			msgs = append(msgs, fmt.Sprintf("agent name %s claimed by %s — %s",
				c.Target, strings.Join(c.Packs, ", "), c.Reason))
		}
		return fmt.Errorf("packs: %s", strings.Join(msgs, "\npacks: "))
	}
	if mismatches := packload.CheckSlotTargets(loaded).AcceptsMismatches; len(mismatches) > 0 {
		var msgs []string
		for _, m := range mismatches {
			msgs = append(msgs, m.Message())
		}
		return fmt.Errorf("packs: %s", strings.Join(msgs, "\npacks: "))
	}
	// Two entries given one namespace or one landing (docs/reference/pack-system.md#pack-name-clashes).
	if cols := packload.NameCollisions(loaded); len(cols) > 0 {
		return fmt.Errorf("packs: %s", strings.Join(cols, "\npacks: "))
	}
	// A converted config whose entries now get a default namespace: say which skills it renames.
	// A disclosure, so it is printed on every launch it applies to (OQ-RO3).
	if !quiet {
		for _, w := range packload.DefaultNamespaceRenames(loaded,
			packload.ConvertedConfigIn(filepath.Dir(paths.UserConfigPath()))) {
			o.pr(o.Stderr).print("[yellow]packs: " + richtext.Escape(w) + "[/yellow]")
		}
	}
	// Beside it, a SKILL name two packs ship to one destination (OQ-NC11, jailskills.go).
	if err := checkSkillCollisions(skillDirs, loaded); err != nil {
		return err
	}

	// An `agents` selector naming an agent this jail does not HAVE is SKIPPED, never refused
	// (FS-D6, docs/reference/pack-system.md#FS-D6): the contribution delivers nothing
	// for that name, and the launch runs. yolo cannot tell a misspelling from an agent whose pack
	// the user did not select, so both read the same way. A DISCLOSURE, so it is printed on every
	// launch it applies to (OQ-RO3), a narrowed build jail's included: the content really is not
	// delivered there either. There it carries no `yolo pack add`, since the narrowing, not the
	// user's `packs`, dropped the agent. `yolo check` prints the same lines as [SKIP] rows, and
	// `yolo host apply` in its report (section_packaudiences.go in internal/cli/check, apply.go
	// in internal/cli).
	//
	// A name whose pack IS selected but which declares no destination of that kind is R1,
	// reported by reportUnmatchedAudiences below, because the remedy is a line in the OWNING pack.
	narrowed := o.selectionNarrowed()
	if !quiet {
		o.discloseAudienceSkips(loaded, narrowed)
	}
	// NONE OF THE THREE BELOW RUNS FOR A BUILD JAIL'S NARROWED SELECTION (selectionNarrowed,
	// PPX-D39): each asks whether another selected pack provides what one names, and the
	// narrowing is what dropped that pack.
	// A `supersedes` claim that matches no capability any loophole of this set serves
	// (refuseUnmatchedSupersessions; docs/reference/stringly-typed-references-principle.md RM-D3).
	// FATAL: a claim that retires nothing is
	// indistinguishable from one that worked. And BEFORE the ninth, deliberately: checkViaRoutes
	// composes the jail-daemon payload through NewHostSet, whose discovery warns this same
	// sentence to stderr, so a later refusal would print the finding twice.
	if !narrowed {
		if err := o.refuseUnmatchedSupersessions(loaded); err != nil {
			return err
		}
		// THE NINTH: a via profile its service will serve no route for (checkViaRoutes). After
		// the closure, because the via's service pack is what makes the agent's via URL real.
		if err := o.checkViaRoutes(loaded); err != nil {
			return err
		}
		// And R1 itself, the half that is REPORTED: every name here is now known to be owned by
		// a selected pack, so an addressed contribution that still reaches no destination of
		// its kind is the owning pack's missing `agent`, printed and never refused
		// (unmatchedaudience.go).
		if !quiet {
			o.reportUnmatchedAudiences(loaded)
		}
	}

	return nil
}

// checkProfileTargets refuses an EXPLICIT profile selector — `-p <cli>=<name>` — keyed to
// a CLI name no resolvable pack installs. It is the FIFTH launch pre-flight, and the flag
// half of the check ValidateConfig does for `profile` keys.
//
// The namespace is the SAME one config validation uses (config.UseProfileCLINames), so
// a key `yolo check` accepts a launch accepts and neither can drift from what is
// actually installed. It steps aside on the same condition too: an unresolvable
// configured pack makes the namespace unknowable, and that pack already fails staging
// above with its own message.
//
// THE EXPLICIT SPELLING IS THE ONLY ONE THERE IS ANYTHING TO CHECK IN. `-p claud=kilo`
// asserts that a CLI called `claud` exists; the user believes they configured claude and
// did not, and no downstream reader would ever say so — the key just sits in the table
// nothing looks up. A BARE `-p <name>` names no CLI at all: it is the selection for every
// bin every selected pack installs (effectiveUseProfiles), so it has no key that could be
// a typo and nothing to compare against the namespace.
//
// IT USED TO PAIR THE BARE FORM WITH THE `--` COMMAND (dropped 2026-09-19), refusing when
// that command's basename was not an installed CLI — so `yolo -p kilo -- sleep 60` died as
// `no pack installs a CLI named "sleep"`. That check was reading the wrong token. A
// profile selects providers for THE AGENTS IN THE JAIL, delivered to them through the
// `~/.yolo/bin/launch/<name>` shims and the profile channel; it has never been a property
// of whatever command follows `--`, and effectiveUseProfiles has never keyed on that token
// (the 2026-09-03 ruling, stated at the merge). So the refusal described a keying that
// does not happen, and the only thing it could actually block was a legitimate launch — a
// shell, a script, a probe — in a jail that has a profile active. Both halves of this
// function's message ("no pack installs a CLI named %q") were written for the explicit
// form, which is the half that survives.
//
// What this deliberately does NOT refuse, now that both forms agree: a bare `-p <name>`
// whose selected packs install no CLI at all selects nothing and tells nobody. That was
// already true of `yolo -p <name>` with no command, so it is a gap in the SELECTION rather
// than in the command, and it belongs to a check that can see an empty effective table —
// not to one whose whole input is a CLI name the user typed.
func (o *Options) checkProfileTargets() error {
	if len(o.UseProfiles) == 0 {
		return nil
	}
	names, capable, known := config.ProfileCLINames()
	if !known {
		return nil
	}
	installed := map[string]bool{}
	for _, n := range names {
		installed[n] = true
	}
	have := strings.Join(names, ", ")
	var problems []string
	// -p <cli>=<name>: the KEY is the CLI name.
	clis := make([]string, 0, len(o.UseProfiles))
	for cli := range o.UseProfiles {
		clis = append(clis, cli)
	}
	sort.Strings(clis)
	for _, cli := range clis {
		if !installed[cli] {
			problems = append(problems, fmt.Sprintf("-p %s=%s: no pack installs a "+
				"CLI named %q (installed: %s)", cli, o.UseProfiles[cli], cli, have))
			continue
		}
		if list := packload.SplitProfileList(o.UseProfiles[cli]); len(list) > 1 && !capable[cli] {
			problems = append(problems, "-p "+cli+"="+o.UseProfiles[cli]+": "+
				packload.SingleProviderSetRefusal(cli, list))
		}
	}
	// NO BARE-FORM BRANCH. `-p <name> -- <bin>` was checked here against
	// filepath.Base(o.Args[0]) until 2026-09-19; the docstring records what it cost and
	// why the keying it claimed to guard never existed.
	if len(problems) == 0 {
		return nil
	}
	return fmt.Errorf("packs: %s", strings.Join(problems, "\npacks: "))
}

// packLoopholeKind is the `loophole` contribution kind.
//
// It was a wire-string literal while the kind itself was landing in a separate change —
// matching the spelling let the exclusivity pre-flight and the convergence be written and
// tested without either half blocking on the other. The kind now exists, so this is the
// constant, and packdecl owns the spelling again (a Kind IS its manifest spelling).
const packLoopholeKind = packdecl.KindLoophole

// PackLoopholeDecl is ONE `loophole` contribution, reduced to exactly what name
// exclusivity needs.
//
// Per DECLARATION, not per pack, and that is the whole difference between this and
// packload.Collisions' generic Exclusive loop: that loop groups by pack and skips a group
// of one (`if len(packSet) < 2 { continue }`), so a single pack declaring `from: "a/acme"`
// and `from: "vendor/acme"` — both basename `acme`, both individually valid — collides
// with ITSELF and is invisible there. ConfigSurfaceCollisions is per declaration for the
// identical reason.
//
// It carries the DECLARED `from` alongside the resolved dir because the refusal has to be
// actionable: a user reading "two claims on `acme`" needs to see which two lines of which
// manifests to edit, and two absolute paths inside a staging tree they have never looked
// at do not tell them that.
type PackLoopholeDecl struct {
	// Pack is the pack that declared it.
	Pack string
	// From is the pack-relative source path exactly as declared.
	From string
	// Dir is the resolved absolute module directory.
	Dir string
	// Name is the loophole's name. It EQUALS the module directory's basename —
	// loopholes' own loadManifest enforces name == basename, so the name is knowable
	// without decoding the manifest, which is what lets this pre-flight run before any
	// loophole is loaded.
	Name string
}

// PackLoopholeNameConflicts is the FOURTH launch pre-flight: loophole-name exclusivity
// across pack declarations.
//
// FATAL, and the message NAMES BOTH SOURCES — which is the point. A collision here is not
// a shadowed config key or a duplicated mount: the loser's manifest still contributes
// `--add-host`, `ca_cert`, `--device`, bind mounts and `jail_env` to the argv while the
// winner's daemon is the one that runs. The user sees one trusted name and gets a
// mixture, with nothing said (docs/reference/loophole-system.md#the-loophole-contribution-kind).
//
// IT HAD A SECOND HALF UNTIL 2026-08-19 — pack-vs-RESERVED, against the names yolo
// answered to itself (loopholes.ReservedLoopholeNames). That set is gone because every
// name in it became a pack's own: `journal` and `cgroup-delegate` on 2026-08-18,
// `host-processes` and `audio` the same day, and `claude-oauth-broker` on 2026-08-19 when
// its manifest moved into `packs/claude`. A reservation left standing over a pack-shipped
// name is not a warning — this pre-flight is FATAL, so it refuses every launch that
// selects the pack.
//
// WHAT NOW PROTECTS `claude-oauth-broker`, the one name yolo still keys on by hand
// (`yolo broker status`, `yolo check`'s broker section, mintBrokerCertificates, the in-jail
// terminator's endpoint variable), is this function's REMAINING half plus the origin gate,
// and both are worth stating because neither is a list:
//
//   - `packs/claude` OCCUPIES the name. Loophole names are sole-owned across packs, so a
//     second pack claiming it refuses the launch here, by name, for anyone who selected
//     claude — which is everyone the broker is for.
//   - Without claude selected, a pack MAY claim the name. brokerLoopholeActive asks for
//     Honored (Active AND the pack may touch the host), but since OQ-TP9 deleted the
//     host-access approval every pack module is HostExecApproved (packLoopholeModules), so
//     that is no bound on a pack the user selected: a selected pack can switch the
//     terminator, the CA mount and the endpoint variable on. That is the case OQ-A3 admits —
//     "a fetched pack can declare itself on" — now bounded by the SELECTION (the consent)
//     and by the launch's disclosure, not by an approval; and for a git pack, by its ref (a
//     tag or commit pin never moves at launch, OQ-PF1). It is the same bound
//     `cgroup-delegate` took when it retired its own reservation.
//
// This cannot be a row in packload.Collisions for the reason §3.2 measures: packload
// cannot import internal/loopholes (loopholes → config → packload is a cycle), and the
// decl type it would need is assembled here from the staged tree.
//
// Returns one message per conflict, in a deterministic order (by name, then by pack), so
// the launch refusal is stable and testable.
func PackLoopholeNameConflicts(decls []PackLoopholeDecl) []string {
	byName := map[string][]PackLoopholeDecl{}
	var order []string
	for _, d := range decls {
		if _, seen := byName[d.Name]; !seen {
			order = append(order, d.Name)
		}
		byName[d.Name] = append(byName[d.Name], d)
	}
	sort.Strings(order)

	var out []string
	for _, name := range order {
		group := byName[name]
		sort.SliceStable(group, func(i, j int) bool {
			if group[i].Pack != group[j].Pack {
				return group[i].Pack < group[j].Pack
			}
			return group[i].From < group[j].From
		})
		if len(group) < 2 {
			continue
		}
		out = append(out, fmt.Sprintf(
			"loophole %q is claimed by %s (%s) — a loophole name is sole-owned, and the "+
				"loser's manifest would still contribute its bind mounts, devices and "+
				"jail_env to this jail while the winner's daemon ran. Rename one of the "+
				"module directories.",
			name, declSources(group), declFroms(group)))
	}
	return out
}

// declSources renders a conflict group's PACKS as prose, deduplicated: "pack a and pack
// b", or "pack a twice" for the self-collision the generic loop cannot see.
func declSources(group []PackLoopholeDecl) string {
	var names []string
	seen := map[string]bool{}
	for _, d := range group {
		if seen[d.Pack] {
			continue
		}
		seen[d.Pack] = true
		names = append(names, "pack "+d.Pack)
	}
	if len(names) == 1 && len(group) > 1 {
		return names[0] + " twice"
	}
	return strings.Join(names, " and ")
}

// declFroms renders the declared `from` values, which is what the user edits.
func declFroms(group []PackLoopholeDecl) string {
	var froms []string
	for _, d := range group {
		label := d.From
		if label == "" {
			label = d.Dir
		}
		froms = append(froms, d.Pack+": from "+label)
	}
	return strings.Join(froms, "; ")
}

// packLoopholeDecls projects the loaded pack set's `loophole` contributions into the
// pre-flight's input.
//
// It resolves `from` against the STAGED tree (p.Root), so the dir checked is exactly the
// one discovery would load — the same rule packSkillSourceDirs and packBriefingProse
// follow, and the reason all three go through the staged root rather than the source: an
// only/exclude filter that removed the module dir must be visible here, not as a loophole
// that "does nothing".
//
// An EMPTY `from` contributes nothing: `loophole` has no conventional source directory
// (unlike `skills` and `briefing`), so there is nothing to fall back to, and refusing it
// is the pack LAYER's job — a pack.json error, decidable by `yolo pack lint` with no
// loophole loaded (docs/reference/loophole-system.md#the-loophole-contribution-kind).
func packLoopholeDecls(loaded []*packload.Pack) []PackLoopholeDecl {
	var out []PackLoopholeDecl
	for _, p := range loaded {
		for _, c := range p.Decl.Contributions() {
			if c.Kind != packLoopholeKind || c.From == "" {
				continue
			}
			dir := filepath.Join(p.Root, filepath.FromSlash(c.From))
			out = append(out, PackLoopholeDecl{
				Pack: p.Name,
				From: c.From,
				Dir:  dir,
				Name: filepath.Base(dir),
			})
		}
	}
	return out
}

// packLoopholeModules is the pre-flight's input carried forward into the converged
// discovery set.
//
// HostExecApproved IS UNCONDITIONALLY TRUE, and that is a ruling rather than a shortcut.
// It used to carry p.MayAccessHost — a fetched pack's loophole ran nothing on the host
// until the user approved its claims at `yolo pack install`. OQ-TP9 deleted that gate
// (docs/reference/trust-paths.md, 2026-09-04), so every pack whose module reaches this
// function is one the host user selected in their own config, which is the authority the
// approval was standing in for.
//
// THE FIELD IS KEPT because internal/loopholes reads it as "the caller evaluated an origin
// decision at all": a plain []*Loophole carries no gate, so gateAdmitsCrossing refuses a
// SourcePack record whose caller passed no Set rather than trusting an unvetted slice.
// That protection is against a programming error, not against a user's pack, and it is
// unaffected by the ruling.
func packLoopholeModules(loaded []*packload.Pack) []loopholes.PackModule {
	roots := make(map[string]string, len(loaded))
	for _, pack := range loaded {
		if pack != nil {
			roots[pack.Name] = pack.Root
		}
	}
	var out []loopholes.PackModule
	for _, d := range packLoopholeDecls(loaded) {
		out = append(out, loopholes.PackModule{Dir: d.Dir, Pack: d.Pack, PackRoot: roots[d.Pack], HostExecApproved: true})
	}
	return out
}

// init registers the LAZY FALLBACK resolver with internal/loopholes, for the discovery
// surfaces that never stage.
//
// Three of the seven census surfaces need it, and one of them needs it on the LAUNCH path:
//
//   - config.LoopholeResolver.Known() (site 6) is consulted by loadAndValidateConfig, which
//     runs BEFORE stageRunPacks — so at that moment the staged record is still empty, and
//     without this a `loopholes.<pack-loophole>.enabled` entry would take the unknown-name
//     fallback and warn "no loophole named 'x' is installed on this machine" at EVERY
//     launch. That is the prerequisite behind `yolo loopholes enable|disable`
//     (docs/reference/loophole-system.md#selection-and-discovery), and it is the
//     same sentence a user gets when a pack genuinely failed to stage.
//   - `yolo loopholes list`/`status` (site 5) and `yolo check` (site 7) never stage at all.
//
// AN init(), because the dependency runs the wrong way for a call: internal/loopholes cannot
// import packload (loopholes → config → packload is a cycle, measured), so the resolution
// has to be pushed IN from a package that can. internal/cli/run is linked into `yolo`
// (internal/cli imports it), which is what makes one registration cover every subcommand.
//
// It resolves from the STORE, never fetches and checks nothing out (resolveConfiguredPacks
// says why): a `yolo check` must not depend on a reachable git server or write into the pack
// store, and an unresolvable pack contributes nothing rather than failing the command. The staged record supersedes it the moment staging runs, because
// staging is the authoritative view — it is what the jail actually mounts, `only`/`exclude`
// filters included.
func init() {
	loopholes.SetPackModuleResolver(resolvePackLoopholeModules)
	loopholes.SetPackSupersessionResolver(resolvePackSupersessions)
}

// resolvePackLoopholeModules resolves the configured packs' loophole modules from the pack
// STORE.
//
// Every failure is SILENT-AND-EMPTY here, which is the opposite of stagePacks' fail-closed
// contract and deliberately so: this runs behind read-only commands and behind a config
// validator, where the honest answer to "I cannot resolve your packs" is "I know of no pack
// loopholes" — never an invented one. The real diagnostics belong to the launch path, which
// fails loudly through stagePacks.
func resolvePackLoopholeModules() []loopholes.PackModule {
	var out []loopholes.PackModule
	for _, p := range resolveConfiguredPacks() {
		for _, d := range packLoopholeDecls([]*packload.Pack{p}) {
			// HostExecApproved unconditionally — see packLoopholeModules for why the field
			// survives the deletion of the gate that used to fill it.
			out = append(out, loopholes.PackModule{Dir: d.Dir, Pack: d.Pack, PackRoot: p.Root, HostExecApproved: true})
		}
	}
	return out
}

// resolveConfiguredPacks is the pack set the lazy resolvers read: every configured pack
// that resolves OFFLINE, extended by the same selection closure stagePacks computes (the
// `needs` and `via` halves, through config.SelectPacks — WG-I11), so a read-only surface
// describes the pack set the launch would deliver.
//
// THE CLOSURE IS NOT OPTIONAL, and its absence was measured: with `"packs": ["claude"]`,
// packs/claude needs openai-auth, the launch stages it, and its openai-oauth-refresh
// capability is served — but `yolo check` listed only claude-oauth-broker, and a local
// pack's correct `supersedes` of openai-oauth-refresh was graded "matched no served
// capability", sending the user to fix a pack that was right.
//
// Silent-and-empty like its callers: a pack that cannot be resolved contributes nothing,
// and a closure that errors (a cycle, a need or via naming a non-embedded pack) contributes no
// additions — the launch refuses that config loudly through stagePacks, and a read-only
// surface has nothing more honest to say than the configured set.
func resolveConfiguredPacks() []*packload.Pack {
	entries, err := config.LoadPacks(func(string) {})
	if err != nil {
		return nil
	}
	// The one selection function (config.SelectPacks, notch-convergence item 6), with the
	// user-scope table: the closure the launch runs, over what resolves offline.
	//
	// THROUGH THE ONE RESOLVER (config.ResolvePackForProcess), because this set is READ FOR
	// FILES and not only for declarations: a loophole module is a directory the loophole
	// loader goes on to read. So an entry's `exclude` drops a loophole here exactly as it
	// drops it from the launch's tree (a filtered entry is staged into this process's pack
	// tree), and an unfiltered pack is read in place, where a host-scope daemon spawned from
	// one of its modules can keep reading it after this process exits. A fetched pack's
	// escaping symlink makes it contribute nothing, as it refuses the launch; a local pack's
	// is followed, as the launch and the host verbs follow it (OQ-NC9).
	//
	// AN EMBEDDED PACK CAN SHIP A LOOPHOLE (the official `audio` pack, OQ-LP11, was the
	// first). This branch used to skip embedded entries, and the omission was measured: with
	// `packs: ["audio"]` selected, a `loopholes.audio-alsa.enabled` entry warned "no loophole
	// named 'audio-alsa' is installed on this machine" at EVERY launch, and `yolo loopholes
	// list` omitted it. Selection-gated here unlike the reservation lists, because this
	// answers "what is active on this machine" rather than "what could any pack ever claim".
	//
	// nil getenv: these resolvers run behind read-only commands with no Options to thread
	// one from, so the store reads the real environment — which is exactly right, since the
	// staged tree it looks for is the one this process is running against. An unresolvable
	// pack (never fetched, moved remote, offline) is not a deactivation signal: it
	// contributes nothing.
	//
	// ReadOnlyStore, because a read-only surface WRITES NOTHING into the pack store
	// (docs/reference/pack-system.md, "What never fetches"): Store.Resolve checks a commit
	// out of the partial mirror, which can fetch blobs, and measured that is exactly what
	// `yolo check` did through this resolver — a commit the mirror held but had not checked
	// out came back checked out, and an earlier yolo's whole-commit tree gained a
	// subdirectory checkout beside it. A commit not checked out yet contributes nothing
	// here, like a pack never fetched. The launch loses nothing: its refresh (refreshPacks)
	// checks every resolved commit out before config validation first asks this resolver,
	// and staging, not this lazy view, is what the jail mounts.
	sel, _ := config.SelectPacks(entries, config.PackSelectSpec{
		Resolve: func(entry config.PackEntry) (*packload.Pack, error) {
			res, err := config.ResolvePackForProcess(entry, config.ResolvePackSpec{ReadOnlyStore: true})
			if err != nil || res.Pack == nil || len(res.Problems) > 0 {
				return nil, nil // contributes nothing: see above
			}
			return res.Pack, nil
		},
		Selection:  config.UserScopeSelection(),
		Concurrent: true,
	})
	return sel.Packs()
}

// packSupersessions flattens the loaded packs' supersession claims into the record
// internal/loopholes consults.
//
// Loaded packs, not configured ones: a claim from a pack that failed to stage is not a fact
// about this launch, and letting it through would let an unstageable pack silently retire a
// working loophole — the failure mode the whole design exists to avoid, arrived at from the
// other side.
func packSupersessions(packs []*packload.Pack) []loopholes.PackSupersession {
	out := []loopholes.PackSupersession{}
	for _, p := range packs {
		for _, sup := range p.Supersessions() {
			out = append(out, loopholes.PackSupersession{
				Pack: p.Name, Capability: sup.Capability, Because: sup.Because,
			})
		}
	}
	return out
}

// resolvePackSupersessions is the LAZY FALLBACK, mirroring resolvePackLoopholeModules: the
// read-only surfaces (`yolo loopholes list`, `yolo check`, config validation) run before
// staging or without it, and a superseded loophole that reports itself active there would
// contradict the launch it is describing.
//
// NO ORIGIN GATE, and that asymmetry is deliberate. A module dir is gated because honoring it
// RUNS the pack's code; a supersession only ever withholds yolo's own loophole. An unapproved
// pack that turns something OFF grants itself nothing, and refusing to read the claim would
// mean `list` disagreeing with the launch about what is active. Offline and silent-and-empty
// like its sibling — the honest answer to "I cannot read the packs" is "I know of no
// supersessions", which leaves every loophole running.
func resolvePackSupersessions() []loopholes.PackSupersession {
	return packSupersessions(resolveConfiguredPacks())
}

// packSkillSourceDirs is the pack's skills source dirs for THIS launch, honoring each
// `skills` contribution's `from` and falling back to the conventional dir.
//
// The `from` resolution and the zero-ceremony fallback both live in packload
// (Pack.SkillsSourceDirs); this wrapper exists only to print the problems, because a pack
// whose declared source is missing gets no skills and must not learn that from an empty
// destination. NO SILENT CAPS, the same rule the 0-files-staged warning above follows.
//
// Reads p.Root, which for both branches of the caller is the STAGED tree — so an
// only/exclude filter that removed the skills dir is reported here rather than surfacing as
// a pack that "does nothing".
func (o *Options) packSkillSourceDirs(p *packload.Pack) []jailcontent.PackSkillSource {
	dirs, warns := o.packSkillSourceDirsBuffered(p)
	for _, w := range warns {
		o.pr(o.Stderr).print(w)
	}
	return dirs
}

func (o *Options) packSkillSourceDirsBuffered(p *packload.Pack) ([]jailcontent.PackSkillSource, []string) {
	sources, problems := p.SkillsSources()
	var warns []string
	for _, prob := range problems {
		warns = append(warns, "[yellow]Warning: "+prob+"[/yellow]")
	}
	return jailSkillSources(p, sources), warns
}

func stageEntryDest(stagingRoot, officialRoot string, entry config.PackEntry) string {
	if entry.Embedded() {
		return filepath.Join(officialRoot, entry.Name)
	}
	return filepath.Join(stagingRoot, entry.Slug())
}

// stagePackEntry stages one entry into dest through the one pack resolver (config.ResolvePack,
// STAGE mode) and returns the pack loaded from the copy. FAIL-CLOSED (A12): a resolution or
// staging refusal, and any manifest problem, is the launch's error. A refused staging's partial
// copy goes with the launch's tree (stagePacks discards it).
//
// NO SILENT CAPS: a pack that staged nothing is almost always an `only`/`exclude` typo, and the
// user would otherwise just see a pack that "does nothing". Say so, with the count that proves
// the tree was not empty.
func (o *Options) stagePackEntry(entry config.PackEntry, dest string) (*packload.Pack, error) {
	p, _, warnings, err := o.stagePackEntryCollectWithMeta(entry, dest)
	for _, line := range warnings {
		o.pr(o.Stderr).print(line)
	}
	return p, err
}

func (o *Options) stagePackEntryWithMeta(entry config.PackEntry, dest string, quiet bool) (*packload.Pack, packStageMeta, error) {
	p, m, warnings, err := o.stagePackEntryCollectWithMeta(entry, dest)
	if !quiet {
		for _, line := range warnings {
			o.pr(o.Stderr).print(line)
		}
	}
	return p, m, err
}

func (o *Options) stagePackEntryCollectWithMeta(entry config.PackEntry, dest string) (*packload.Pack, packStageMeta, []string, error) {
	var warnings []string
	res, err := config.ResolvePack(entry, config.ResolvePackSpec{Dest: dest, Getenv: o.Getenv, Tail: o.tailOpener(), Stage: o.snapshotStage})
	if err != nil {
		return nil, packStageMeta{}, warnings, err
	}
	if res.WorkingTreeFallback != "" {
		// A DISCLOSURE (§6.5): the clone was to run and could not be staged, so another copy runs.
		warnings = append(warnings, "[yellow]Warning: "+res.WorkingTreeFallback+"[/yellow]")
	}
	if res.Staged != nil {
		if note := res.Staged.SkippedNote(); note != "" {
			warnings = append(warnings, "[dim]pack "+richtext.Escape(entry.Name)+": "+richtext.Escape(note)+"[/dim]")
		}
		if len(res.Staged.Staged) == 0 {
			warnings = append(warnings, fmt.Sprintf(
				"[yellow]Warning: pack %s staged 0 files (%d excluded by only/exclude) — "+
					"check its filters[/yellow]", entry.Name, len(res.Staged.Excluded)))
		}
	}
	if len(res.Problems) > 0 {
		// A REFUSED PACK'S SKIPS ARE SAID FIRST (PF-D75): the refusal names one problem, and that
		// problem may be one only a skip left, so the lines naming the field and `update yolo` go
		// before it.
		if res.Pack != nil {
			for _, note := range res.Pack.SkewNotes {
				warnings = append(warnings, "[yellow]Warning: "+note+"[/yellow]")
			}
		}
		return nil, packStageMeta{}, warnings, fmt.Errorf("packs: %s", res.Problems[0])
	}
	if res.Pack == nil {
		return nil, packStageMeta{}, warnings, fmt.Errorf("packs: %s: could not be loaded", entry.Name)
	}
	if entry.WorkspaceFile != "" && !entry.Embedded() && res.Pack.Decl != nil {
		if probs := config.CheckWorkspacePackAdmission(res.Pack); len(probs) > 0 {
			return nil, packStageMeta{}, warnings, fmt.Errorf("workspace pack %s (from %s) cannot be selected at workspace scope (%s); run `yolo pack add %s` on the host to select it in your user config",
				entry.Name, entry.WorkspaceFile, strings.Join(probs, "; "), entry.Name)
		}
	}
	res.Pack.WorkspaceFile = entry.WorkspaceFile
	// A DISCLOSURE, so no quiet switch (OQ-RO3): the launch goes on without what the line names,
	// and the line is the only place that says so. The jail's boot reads the same skips and logs
	// them without repeating them (packload.PackTreeEntry.Skipped; docs/reference/patched-forks.md PF-D68).
	for _, note := range res.Pack.SkewNotes {
		warnings = append(warnings, "[yellow]Warning: "+note+"[/yellow]")
	}
	m := packStageMetaFor(entry, res)
	if dest == "" {
		m.resolved = o.newPackResolution(entry, res)
	}
	return res.Pack, m, warnings, nil
}

// noteProvidedPrograms prints, to stderr, one line per `program` need another selected pack
// satisfies (packload.ResolveProgramNeeds): which program, which pack needs it, which provides
// it. Teed to launch.log with every other launch line.
func (o *Options) noteProvidedPrograms(loaded []*packload.Pack) {
	for _, n := range packload.ResolveProgramNeeds(loaded) {
		if line := n.ProvidedLine(); line != "" {
			o.pr(o.Stderr).print("[dim]" + line + "[/dim]")
		}
	}
}

// packBriefingProses is every briefing prose this pack delivers into a JAIL — one entry per
// GOVERNED SOURCE, in the governance predicate's order (byte-wise by pack-relative path), each
// carrying the AUDIENCE its governing contribution named.
//
// THERE IS NO `declared` BRANCH (docs/reference/pack-system.md#briefing-governance, #briefing-r5). It used to read the pack's
// AGENTS.md only when the pack declared no briefing contribution at all, so declaring one narrow
// delivery — `{from: "files/pi-rules.md", agents: ["pi"]}` — silently stopped the pack's house
// rules reaching anyone. packload.GovernedSources is now the one answer, shared with the jail
// skills reader and the host notch: every briefing/*.md no declaration names broadcasts, a named
// file goes where its governor says, and a destination (`agent` set) ships nothing.
//
// ONE ENTRY PER FILE, so jailcontent.ComposePackBriefings filters each file by its own audience
// at each destination and joins a pack's surviving files as one section (one provenance label per
// contiguous run of the pack's entries) — the section the host notch composes whole
// (entrypoint.ComposeHostBriefings), byte for byte (TestJailAndHostComposeTheSameBriefing).
//
// A declared source that cannot be honored delivers nothing and is WARNED about (pack-system.md#briefing-p4's severity,
// unchanged); nothing else is read in its place (P4).
//
// A content contribution's `into` is not carried: in a jail every destination receives every
// broadcast, which is the documented jail/host asymmetry (packload.ResolveDestinations), out of
// scope here.
func (o *Options) packBriefingProses(name string, p *packload.Pack) []jailcontent.PackBriefing {
	out, warns := o.packBriefingProsesBuffered(name, p)
	for _, w := range warns {
		o.pr(o.Stderr).print(w)
	}
	return out
}

func (o *Options) packBriefingProsesBuffered(name string, p *packload.Pack) ([]jailcontent.PackBriefing, []string) {
	sources, problems := p.GovernedSources(packdecl.KindBriefing)
	var warns []string
	for _, prob := range problems {
		warns = append(warns, "[yellow]Warning: "+prob+"[/yellow]")
	}
	out := make([]jailcontent.PackBriefing, 0, len(sources))
	for _, src := range sources {
		out = append(out, jailcontent.PackBriefing{Name: name, Text: src.Text, Agents: effectiveContributionAgents(src.By), Shipped: p.Official})
	}
	return out, warns
}

func effectiveContributionAgents(c packdecl.Contribution) []string {
	if len(c.Agents) > 0 {
		return c.Agents
	}
	if len(c.To) == 0 {
		return nil
	}
	var agents []string
	seen := map[string]bool{}
	for _, addr := range c.To {
		if agent, _, err := packdecl.ParseSlotAddress(addr); err == nil && !seen[agent] {
			seen[agent] = true
			agents = append(agents, agent)
		}
	}
	return agents
}

// packProviderNameConflicts is the launch half of provider-name exclusivity: one message
// per provider name shipped by more than one DECLARATION, in a deterministic order.
//
// Per declaration, not per pack, for the reason the loophole pre-flight states: the
// generic exclusive loop in packload.Collisions skips a group of one, so a single manifest
// declaring `zai` twice would be invisible there — and it is exactly as silent at the
// compose, where the second entry would replace the first. The one-pack case is refused
// at authoring time too (packdecl's validateContributions); this pass is the launch-time
// backstop for a pack that arrives already broken.
func packProviderNameConflicts(loaded []*packload.Pack) []string {
	type decl struct{ pack string }
	byName := map[string][]decl{}
	var order []string
	for _, p := range loaded {
		for _, prov := range p.Decl.Providers() {
			if _, seen := byName[prov.Name]; !seen {
				order = append(order, prov.Name)
			}
			byName[prov.Name] = append(byName[prov.Name], decl{pack: p.Name})
		}
	}
	sort.Strings(order)

	var out []string
	for _, name := range order {
		group := byName[name]
		if len(group) < 2 {
			continue
		}
		var names []string
		seen := map[string]bool{}
		for _, d := range group {
			if !seen[d.pack] {
				seen[d.pack] = true
				names = append(names, "pack "+d.pack)
			}
		}
		who := strings.Join(names, " and ")
		if len(names) == 1 {
			who = names[0] + " twice"
		}
		out = append(out, fmt.Sprintf(
			"provider %q is shipped by %s — a provider name is sole-owned: it is the key in "+
				"the composed providers table and what a profile's `provider` names, so "+
				"two shippers would each be supplying \"the\" %s and one would silently replace "+
				"the other. Drop one of the declarations; overrides of the survivor are lines "+
				"of providers.%s in user config.",
			name, who, name, name))
	}
	return out
}

// launchSelection is the selection closure's input as the launch reads it: the effective
// profile table over the set the closure hands it (effectiveUseProfiles — config plus
// `-p`, a bare `-p` folded over every bin that set installs), and the user's profile
// declarations. The config arrives through o.stagingCfg (WG-I9); an empty one computes the
// same table a launch with no config would.
//
// Embedded is left unset: config.SelectPacks fills it from the process's one materialization.
func (o *Options) launchSelection() packload.Selection {
	return o.launchSelectionFor(o.stagingCfg)
}

// launchSelectionFor is launchSelection over a config handed in directly, for the one reader
// that runs before o.stagingCfg is set: the capability gate, inside the config gate itself.
func (o *Options) launchSelectionFor(cfg *jsonx.OrderedMap) packload.Selection {
	if cfg == nil {
		cfg = jsonx.NewOrderedMap()
	}
	// The declarations are the launch's ONE SELECTION NAMESPACE (config.SelectableProfiles), so a
	// provider selected by its own name, alias or `<provider>/<variant>` whose variant names a via
	// pulls that service in, as the channel composition will resolve it.
	return config.SelectionWithSelectableProfiles(func() *jsonx.OrderedMap { return cfg },
		func(set []*packload.Pack) map[string]string {
			return packload.ProfileTable(o.effectiveUseProfiles(cfg, set))
		})
}

// checkViaRoutes is the NINTH bespoke pre-flight: a via profile whose service will not serve
// its agent (docs/design/wire-bridge-gateway.md WG-I13, WG-I14, WG-I15). The agent's derive
// is handed ctx.via_url whether or not the daemon serves what it sends there, so an
// unservable via used to start a jail whose agent failed at its first request, and the only
// record was a line in the daemon's log.
//
// The gate first runs the agent's own derives to see whether its config points it at the
// via URL at all (packload.DerivedViaPointers): a derive decides which provider rows ride
// the URL, and a via that re-points nothing cannot fail a request, so it is DISCLOSED as
// having no effect and never refused. For a re-pointed agent, two severities, by what the
// launcher can know. NO ROUTE AT ALL is FATAL, like the eight above and for
// checkProfileDeclarations' reason: a selection the launch knows it cannot honor refuses
// with the remedy named, rather than starting a jail that fails at the first request (the
// protocol-pairing gate's outcome 4, one layer down). A ROUTE WITHOUT THE WIRE THE AGENT
// PREFERS is a WARNING on stderr: the preference is the agent's first declared protocol,
// and the wire its derive writes is spelled in the agent's own config vocabulary, which core
// does not read, so the launch discloses the mismatch instead of refusing on it. No hatch:
// either remedy is a config line, drop `via` or pick a provider that has the endpoint.
//
// The decision is the daemon's own (wirebridged.ViaRouteGate asks viaRoutesFor, the
// function the daemon boots from), over the tables composePackChannel relays: the provider
// table and the profile resolution are composed here with the same functions and inputs.
// Composing them only when an installed agent's active profile names a via keeps a launch
// with no via from paying for it. A composition or resolution that fails is left to
// composePackChannel, which refuses the launch with that failure's own message.
func (o *Options) checkViaRoutes(packs []*packload.Pack) error {
	cfg := o.stagingCfg
	if cfg == nil {
		cfg = jsonx.NewOrderedMap()
	}
	active := packload.ProfileTable(o.effectiveUseProfiles(cfg, packs))
	if len(active) == 0 {
		return nil
	}
	// The launch's ONE SELECTION NAMESPACE (config.SelectableProfiles), as composePackChannel reads
	// it: a variant selected as `<provider>/<variant>` carries its via like a profile does.
	userProfiles, err := config.LoadSelectableProfiles(func(string) {}, cfg, packs)
	// A PROFILE NAMING NO VIA STILL ROUTES AN AGENT THROUGH A SERVICE when the service fronts its
	// provider's platform and the agent has no client of it (the carrier,
	// packload.ResolvedProfile.ViaFor; wire-bridge-gateway.md WG-I44): copilot and oh-omp on
	// `-p bedrock`. Which agents it carries is known only once the table composes, so a launch
	// selecting such a service pays for the composition too, as `yolo check`, which runs this gate
	// on every launch it predicts, always does.
	if err != nil || (len(packload.ActiveVias(packs, active, userProfiles)) == 0 && !packload.FrontsAPlatform(packs)) {
		return nil
	}
	// Composed as composePackChannel composes it, served set included, so a via this notch
	// does not serve is cleared here too and the gate asks nothing of it (ViaURLFor is "").
	served := o.servedDaemons(o.jailDaemonsFor(cfg, o.runtime, packs))
	providers, _, err := composedProviders(cfg, packs, served)
	if err != nil {
		return nil
	}
	resolved, err := packload.ResolveProfiles(packs, userProfiles, providers)
	if err != nil {
		return nil
	}
	resolved, _ = packload.ViaServedAt(resolved, packs, served)
	refusals, notices := wirebridged.ViaRouteGate(packs, providers, active, resolved)
	for _, n := range notices {
		o.pr(o.Stderr).print("[yellow]Warning: " + n + "[/yellow]")
	}
	if len(refusals) == 0 {
		return nil
	}
	msgs := make([]string, len(refusals))
	for i, r := range refusals {
		msgs[i] = r.Error()
	}
	return fmt.Errorf("packs: %s", strings.Join(msgs, "\npacks: "))
}
