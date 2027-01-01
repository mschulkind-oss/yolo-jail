package entrypoint

// Surface derive driving and selection resolution: docs/reference/providers.md

// packsurfaces.go renders every pack-declared surface in one loop, which is what
// replaced the switch on six hardcoded names.
//
// What was here before: `configureAgent(e, agent)` switching on "claude"/"copilot"/
// "opencode"/"pi"/"codex"/"agy" and calling six Go functions. Reading them side by side,
// five were the same three steps in a different order — mkdir the config dir, build a
// computed map, call one of two render helpers — and the sixth (claude) added imperative
// side effects. So the switch was not expressing six behaviors; it was expressing one
// behavior plus per-agent DATA, with the data trapped in Go.
//
// Now the data is in the pack:
//
//	surfaces[].mode       which engine mechanism writes the file
//	surfaces[].computed   which live table feeds it, and how to reshape it
//	surfaces[].path       what to mkdir (its parent)
//
// and this file is the loop. Core no longer knows any agent's name. Adding a seventh
// tool is a pack.json, not a Go change — which is the claim the whole transition rests
// on, so it is worth saying plainly that it is now literally true of this path.
//
// WHAT DID NOT GENERALIZE, stated because a reader will look for it: claude's
// credentials symlink, per-jail history isolation, and plugin install/uninstall are
// imperative side effects, not surface content. They live in packhooks.go behind a named
// capability a pack requests, rather than being reachable by writing an agent's name.

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/agentcfg"
	"github.com/mschulkind-oss/yolo-jail/internal/agentcfg/luahook"
	"github.com/mschulkind-oss/yolo-jail/internal/agentcfg/manifest"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/packoverlay"
	"github.com/mschulkind-oss/yolo-jail/internal/repoinstr"
)

// LoadJailPacks reads the pack trees the launch delivered at YOLO_PACK_ROOT.
//
// DELIVERED, not "mounted": the variable exists because the three backends deliver the
// same tree three ways — a `:ro` bind at /ctx/packs on podman, a per-launch copy under
// the jail's own home on Apple Container (which ignored `:ro` below 1.1.0), and a root-owned copy
// under /var on macos-user. This side reads whichever it was handed and cannot tell them
// apart, which is the point.
//
// Every pack found here was already staged ON THE HOST, and the jail's job is to render
// what it was given. It could not do otherwise: which packs are selected is a fact about
// the user config, which the jail deliberately cannot read, so from in here an embedded
// pack and a `file://` one are two identical directories.
//
// THERE USED TO BE A THIRD ARGUMENT HERE, a `mayAccessHost` the jail had to answer `true`
// to because it had no way to compute the real value — a named constant with a long
// apology attached. OQ-TP9 (docs/reference/trust-paths.md, 2026-09-04) deleted the parameter
// along with the gate it fed, so the awkward half-answer has no question left to answer:
// the host honors every pack's declarations, and so does this side.
//
// A pack whose manifest fails to parse in-jail after parsing on the host means the
// mounted tree disagrees with what was staged — corruption, not a user error — so it is
// returned as an error and the boot fails (A12).
func LoadJailPacks(e *Env) ([]*packload.Pack, error) {
	// Read manifests TOLERANTLY in the jail. The host CLI and this entrypoint come from
	// different places — the CLI is freshly built or `go install`ed, the entrypoint is baked
	// into the image at the last `just load` — so a manifest using a field this build does
	// not know is ordinary version skew, not corruption. Refusing it means the jail does not
	// start at all, and when the manifest is one yolo SHIPS there is no way for the user to
	// route around it. See packdecl.DecodeTolerant for the incident that established this.
	packload.TolerateSkew()

	key := e.currentPackKey()
	if e.packKey != nil && *e.packKey == key {
		return e.packCache, nil
	}
	ws := e.WorkspaceDir()
	packs, notes, warns, err := loadJailPacksWithOverride(
		key.root,
		ws,
		repoinstr.FromWire(e.Getenv(repoinstr.EnvName), ws, e.Home),
	)
	replayPackSkew(e, notes, warns)
	if err == nil {
		e.storePackCache(key, packs)
	}
	return packs, err
}

// packCacheKey is what a loaded pack tree is a function of (CBT-D3): the delivered root, the
// workspace and the launch's repo_instructions wire value. A test that changes one on the same
// Env changes the key, so the next call reads again.
type packCacheKey struct{ root, workspace, repoInstr string }

func (e *Env) currentPackKey() packCacheKey {
	return packCacheKey{e.Getenv("YOLO_PACK_ROOT"), e.WorkspaceDir(), e.Getenv(repoinstr.EnvName)}
}

func (e *Env) storePackCache(key packCacheKey, packs []*packload.Pack) {
	e.packKey, e.packCache = &key, packs
}

// loadJailPacksOverride replaces loadJailPacksSnapshot in tests; production never sets it.
var loadJailPacksOverride func(root, workspace string, repoInstr *packdecl.InstructionsSelection) ([]*packload.Pack, []string, []string, error)

func loadJailPacksWithOverride(root, workspace string, repoInstr *packdecl.InstructionsSelection) ([]*packload.Pack, []string, []string, error) {
	if loadJailPacksOverride != nil {
		return loadJailPacksOverride(root, workspace, repoInstr)
	}
	return loadJailPacksSnapshot(root, workspace, repoInstr)
}

// loadJailPacksSnapshot reads the staged pack tree without touching Env, so a background
// goroutine can load packs without racing later boot steps that write Env.Vars or Env logs.
func loadJailPacksSnapshot(root, workspace string, repoInstr *packdecl.InstructionsSelection) ([]*packload.Pack, []string, []string, error) {
	if root == "" {
		// No packs mounted. Legitimate: an older host launcher, or a jail started with
		// no packs at all. Renders nothing rather than failing.
		//
		// ⚠ macos-user was in that list and is not a reason any more: it sets
		// YOLO_PACK_ROOT from its own staged tree (macosuser/runplan.go). An empty root
		// on that backend means the same thing it means everywhere else — no packs.
		return nil, nil, nil, nil
	}
	packs, notes, warns, err := loadPackRootSnapshot(root, workspace)
	if err != nil {
		return nil, notes, warns, err
	}
	// THE LAUNCH'S repo_instructions MODE (YOLO_REPO_INSTRUCTIONS, a session input), handed to every
	// pack so its `instructions` declaration renders this agent's own setting through the surface
	// fold and its launch flags through the one launch-flag fold, at the jail's boot and macos-user's
	// alike. Unset, which is the common case, leaves the declaration inert. Applied here and not in
	// loadPackRoot, which host-side readers of a staged tree share.
	packload.ApplyInstructions(packs, repoInstr)
	return packs, notes, warns, nil
}

func replayPackSkew(e *Env, notes, warns []string) {
	for _, note := range notes {
		e.noteOnce(note)
	}
	for _, warn := range warns {
		e.warnOnce(warn)
	}
}

// loadPackRoot reads the staged pack tree at root, in the launch's order. It is LoadJailPacks
// without the tolerant-decoding switch, which is process-wide: a HOST-side reader of a tree this
// binary staged (DeclaredNodeFloorsAt, macos-user's stage decision) reads it strictly, as the
// staging did, and must not turn tolerance on for the rest of the host process.
func loadPackRoot(e *Env, root string) ([]*packload.Pack, error) {
	packs, notes, warns, err := loadPackRootSnapshot(root, e.WorkspaceDir())
	replayPackSkew(e, notes, warns)
	return packs, err
}

func loadPackRootSnapshot(root, workspace string) ([]*packload.Pack, []string, []string, error) {
	packs, notes, warns, err := loadPackRootAsStagedSnapshot(root, workspace)
	if err != nil {
		return nil, notes, warns, err
	}
	// THE FORK REWRITE, the host's own (packload.ApplyForks; forked-programs-as-packs.md FP-D5).
	// The staged tree holds the base pack's pack.json as its author wrote it, so every reader here
	// would otherwise see the base's UPSTREAM delivery for a program a fork builds — and install
	// it under the fork's name. The host refused any selection this can refuse before it staged,
	// so a refusal here means the tree is not the one the host checked: fatal, as a manifest the
	// host parsed and this side cannot is (A12).
	packs, err = packload.ApplyForks(packs)
	if err != nil {
		return nil, notes, warns, fmt.Errorf("pack root %s: %w", root, err)
	}
	return packs, notes, warns, nil
}

// loadPackRootAsStaged is loadPackRoot without the fork rewrite: every pack exactly as its
// manifest reads.
func loadPackRootAsStaged(e *Env, root string) ([]*packload.Pack, error) {
	packs, notes, warns, err := loadPackRootAsStagedSnapshot(root, e.WorkspaceDir())
	replayPackSkew(e, notes, warns)
	return packs, err
}

func loadPackRootAsStagedSnapshot(root, workspace string) ([]*packload.Pack, []string, []string, error) {
	// THE ORDER IS THE LAUNCH'S, read from the tree's record (packload.ReadPackTreeRecord): the
	// one precedence order every notch composes in (docs/plans/notch-convergence.md OQ-NC4, ruled
	// A), config order, then the closure's additions, then the local pack last. Later wins for a
	// key two packs set, so the order is what decides it. This loader used to walk the tree with
	// os.ReadDir, embedded packs first and each level alphabetical, which gave one key a winner
	// neither the launch nor the host picked (row B2).
	//
	// A RECORDED pack is NAMED as the launch loaded it, from the record, not by its directory.
	// The jail named a configured pack by its staged slug until every pack yolo does not ship was
	// named by a source handle holding a "/" (OQ-RC15), when every key the host built on the
	// name and the jail rebuilt on its own came apart: a fork's `<pack>/<bin>`, on which the
	// patched-tree wire is keyed, read `src_2ffork/tool` here against `src/fork/tool` at the
	// launch. What the host keys on the DIRECTORY (a /ctx host-file grant, a patch-branch
	// mapping) reads Pack.StagedSlug, which is the directory whatever the name. LaunchName keeps
	// the same name for the `files` landing (SlotLanding); an unrecorded tree, below, still
	// names a pack by its directory, having nothing else.
	rec, recorded, err := packload.ReadPackTreeRecord(root)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("pack root %s: %w", root, err)
	}
	var notes, warns []string
	if recorded {
		var packs []*packload.Pack
		for _, entry := range rec {
			dir := filepath.Join(root, filepath.FromSlash(entry.Dir))
			var p *packload.Pack
			if entry.Projection != nil {
				p, err = entry.LoadRecordedScopedPack(root)
				if err != nil {
					return nil, notes, warns, err
				}
			} else {
				if err := packload.RefuseUnrecordedScopedPack(dir); err != nil {
					return nil, notes, warns, err
				}
				var pNotes, pWarns []string
				p, pNotes, pWarns, err = loadJailPackSnapshot(dir, entry.Name, entry.Skipped)
				notes = append(notes, pNotes...)
				warns = append(warns, pWarns...)
				if err != nil {
					return nil, notes, warns, err
				}
				entry.ApplyNaming(p)
				if err := entry.HydrateSourcedSkills(root, p); err != nil {
					return nil, notes, warns, err
				}
			}
			p.LaunchName = entry.Name
			p.PatchBranchMappings = map[string]packload.PatchBranchMapping{}
			for owner, mapping := range entry.PatchBranches {
				if mapping.Mapped {
					mapping.Directory = filepath.Join(workspace, filepath.FromSlash(mapping.Directory))
				}
				p.PatchBranchMappings[owner] = mapping
			}
			packs = append(packs, p)
		}
		return packs, notes, warns, nil
	}
	// NO RECORD: a tree a launcher before the record staged, or one a test built by hand. Two
	// levels: <root>/_official/<name> for the embedded packs, <root>/<slug> for configured
	// ones, each in directory order. Walking both keeps the jail ignorant of which is which.
	var packs []*packload.Pack
	for _, dir := range []string{filepath.Join(root, "_official"), root} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			// ABSENT is normal and reads as empty: a launch with no embedded packs has no
			// _official dir, and there is nothing to render. Any OTHER error is not —
			// a root that is a file, unreadable, or on a mount that did not appear means
			// the host staged packs this process cannot see. That must NOT degrade to
			// "no packs": B-0 was exactly this shape of silence, and a backend that
			// renders zero surfaces while reporting success is the failure mode the A12
			// contract exists to make impossible.
			if os.IsNotExist(err) {
				continue
			}
			return nil, notes, warns, fmt.Errorf("pack root %s: %w", dir, err)
		}
		for _, ent := range entries {
			if !ent.IsDir() || ent.Name() == "_official" || ent.Name() == packload.SkillPayloadTreeDir || ent.Name() == packload.ScopedCarrierDir {
				continue
			}
			if err := packload.RefuseUnrecordedScopedPack(filepath.Join(dir, ent.Name())); err != nil {
				return nil, notes, warns, err
			}
			p, pNotes, pWarns, err := loadJailPackSnapshot(filepath.Join(dir, ent.Name()), ent.Name(), nil)
			notes = append(notes, pNotes...)
			warns = append(warns, pWarns...)
			if err != nil {
				return nil, notes, warns, err
			}
			packs = append(packs, p)
		}
	}
	return packs, notes, warns, nil
}

// loadJailPackSnapshot loads one staged pack directory under name, refusing a manifest problem (A12),
// returning any skew notes/warns for the caller to replay onto Env.
func loadJailPackSnapshot(dir, name string, disclosed []string) (*packload.Pack, []string, []string, error) {
	p, problems := packload.LoadDir(dir, name)
	if len(problems) > 0 {
		return nil, nil, nil, fmt.Errorf("pack %s: %s", name, problems[0])
	}
	said := make(map[string]bool, len(disclosed))
	for _, note := range disclosed {
		said[note] = true
	}
	var notes, warns []string
	// A contribution whose KIND this build does not know was skipped, not
	// fatal (docs/reference/loophole-system.md#strict-and-tolerant-and-why-both):
	// a jail must boot under version skew.
	// Warn each skip by name so the degradation is visible, never silent.
	//
	// warnOnce, not warn: LoadJailPacks is called five times in one boot (pack
	// surfaces, requires, the agent launchers, the bootstrap, the orphan catalog)
	// and re-derives the same notes on every pass, so a single skipped
	// contribution printed five identical lines. The note is a property of the
	// staged manifest, not of the reader that noticed it, and a reader added
	// tomorrow must not make it six.
	//
	// A note the LAUNCH already printed (the host's use read skips what this read skips,
	// docs/reference/patched-forks.md PF-D68, and the tree's record lists what it printed) goes to
	// boot.log only, so a skip is one line on the terminal, not one from each half. Matched
	// without the "pack <name>: " prefix, since the launch names a pack by its config name and
	// this side by its directory.
	for _, note := range p.SkewNotes {
		if said[strings.TrimPrefix(note, "pack "+name+": ")] {
			notes = append(notes, note)
			continue
		}
		warns = append(warns, note)
	}
	return p, notes, warns, nil
}

// ConfigurePackSurfaces renders every surface every loaded pack declares.
//
// Each surface is rendered by the mechanism its own `mode` names, so this function has
// no per-pack branching at all. Failures are collected through genStep, so one boot
// reports every broken surface rather than one per restart (A12).
func ConfigurePackSurfaces(e *Env, packs []*packload.Pack) {
	beginSurfaceCache(e)
	defer endSurfaceCache(e)
	about := surfaceStepsAbout(packs)
	e.remoteMCPWithheld = nil
	e.remoteMCPRendered = nil
	// THE ONE LOOP (surfaceloop.go), with the boot's failure disposition: every step through
	// genStep, so one boot reports every broken surface rather than one per restart (A12).
	_ = renderPackSet(e, packs, func(autonomy bool, activeProfiles map[string][]string) *packoverlay.OverlaySet {
		// config-overlay contributions are collected BEFORE the walk and across the whole
		// set, because an overlay in pack B targets a surface pack A owns — the only case the
		// kind exists for. Collecting per-pack would find, for that case, exactly none
		// (docs/reference/pack-system.md §6). Since OQ-PT8 the gated overlay IS the profile's
		// config channel, so membership in the active profile set is that gate's whole input.
		overlays := packoverlay.Collect(withTreeFallbacks(e, packs), autonomy, activeProfiles)
		reportOverlayResolution(e, overlays)
		return overlays
	}, func(name string, run func() error) error {
		genStepAbout(e, name, about[name], run)
		return nil
	})
	if e.Stderr != nil {
		for _, line := range remoteMCPNotices(e.remoteMCPWithheld, e.remoteMCPRendered) {
			fmt.Fprintln(e.Stderr, line)
		}
		for _, line := range supersededMCPNotices(e.mcpSuperseded) {
			fmt.Fprintln(e.Stderr, line)
		}
		if line := agentCoreGatewayDisclosure(e, e.mcpPlatformDelivered); line != "" {
			fmt.Fprintln(e.Stderr, line)
		}
	}
	// Reconcile declared vs. rendered surfaces (US-D4): fail loudly on any unexplained
	// shortfall when no render error has already been recorded for this boot.
	if len(e.GenFailures()) == 0 {
		if shortfalls := ReconcileRenderedSurfaces(e, packs); len(shortfalls) > 0 {
			genStep(e, "reconcile_pack_surfaces", func() error {
				return fmt.Errorf("%s", formatSurfaceShortfalls(shortfalls))
			})
		}
	}
	// What the rendered files name a model by, read back once they are written (MM-D45, MM-D46).
	reportModelReferences(e, packs)
}

// surfaceStepsAbout is what each step of the render loop is about, by the step's name
// (renderPackSet names a pack's surface problems "pack_<pack>_surfaces" and a surface's render
// "configure_<agent>_<surface>"): the pack, and the file in plain words, for a refused boot's
// record (bootrefusal.go). Read from the packs' declarations here, beside the loop, rather than
// from the name, which an underscore in an agent's or a surface's name would make ambiguous; the
// first pack to declare a key names it, as the loop renders them in that order. It names surfaces
// and plans none: the render's own plan is the loop's alone (planPackSurfaces).
func surfaceStepsAbout(packs []*packload.Pack) map[string]genAbout {
	about := map[string]genAbout{}
	writable := writableHomeDirs(packs)
	for _, p := range packs {
		if p == nil || p.Decl == nil {
			continue
		}
		about["pack_"+p.Name+"_surfaces"] = genAbout{doing: "reading the config files", pack: p.Name, writable: writable}
		surfaces, _ := manifest.DecodeSurfacesWithAgent(p.Decl.SurfaceContributions(), p.Decl.Agent)
		for _, s := range surfaces {
			name := "configure_" + s.Agent + "_" + s.Name
			if _, seen := about[name]; !seen {
				about[name] = genAbout{doing: "writing " + s.Agent + "'s " + s.Name + " file (" + s.Path + ")", pack: p.Name,
					writable: writable}
			}
		}
	}
	return about
}

// reportOverlayResolution surfaces what the overlay collection found, per rulings R2
// (an ownerless overlay is inert AND named) and R3 (an override must be legible).
//
// A MALFORMED overlay is fatal, an ORPHANED one is not, and the split is the ruling:
// "a pack the user simply did not select is not an error", whereas an overlay body that
// redeclares the surface it targets is the author asserting something the mechanism will
// never honor — the same class as a malformed surface, which is already A12-fatal.
//
// The applied overlays get a notice too, and deliberately: an override folding in below
// managed is invisible in the output file, so a boot that says nothing leaves "which pack
// set this key" answerable only from a sidecar. The line names the command that shows it.
func reportOverlayResolution(e *Env, overlays *packoverlay.OverlaySet) {
	for _, prob := range overlays.Problems {
		problem := prob
		genStep(e, "pack_config_overlays", func() error { return fmt.Errorf("%s", problem) })
	}
	// A sealed build jail, whose seal leaves every list of the contributing pack ownerless by
	// construction, never gets here: its boot renders no pack surface (sealedbuild.go, PPX-D41).
	for _, orphan := range overlays.Orphans {
		e.warn(fmt.Sprintf("%s  %s (pack %s)", orphan.KindName(), orphan.Reason(), orphan.Pack))
	}
	for _, applied := range overlays.Applied() {
		e.warn(fmt.Sprintf("%s: config-overlay keys from %s (yolo surface diff %s)",
			applied.Target, strings.Join(applied.Packs, ", "), applied.Agent))
	}
	// The list twin (pack-system.md#config-list-visibility): an assembled array reads, in the
	// file, exactly like one the owner declared, so which packs appended to it is said at the
	// moment it applies.
	for _, applied := range overlays.AppliedLists() {
		e.warn(fmt.Sprintf("%s: config-list entries from %s (yolo surface ls %s)",
			applied.Target, strings.Join(applied.Packs, ", "), applied.Agent))
	}
}

// surfaceSelection is the RESOLVED SELECTION a surface derive sees as
// ctx.profile_name and ctx.selected_provider — the same two fields the env path
// (packload.AgentEnv) hands its producer, set here so a surface derive reads one
// resolution rule instead of re-deriving the provider from ctx.use_profiles in Lua
// (docs/reference/providers.md, §9 OQ-CS3).
//
// "Resolved" is the operative word, and it is why the surface loop computes this rather
// than leaving the derive to read the profile table itself: the provider is NOT
// necessarily the profile's name. The provider comes off the resolved table the launcher
// composed (YOLO_PROFILES) — packload.ProviderFor over LoadProfiles, the ONE rule both
// derive paths answer through, user declarations included — so the fallback a derive can
// write for itself, "index ctx.use_profiles by my own agent name", answers a different
// question. The Provider field is "" when no profile is active at
// this agent's CLI name, which is the derive's signal to write nothing (OQ-CS2: the
// no-profile case is the agent's own).
type surfaceSelection struct {
	// Profile is the variant name active at this surface's agent's CLI name —
	// ctx.profile_name; "" when none is.
	Profile string
	// Provider is what that variant delivers — ctx.selected_provider; "" when no
	// variant is active.
	Provider string
	// ActiveSet is the agent's whole active set, Profile first — ctx.active_set
	// (docs/reference/providers.md §4.3); nil when no variant is active.
	ActiveSet []luahook.SetEntry
	// NativeCapabilities is what this surface's agent's BUILT-IN authentication source
	// performs for itself (§6.1 clause 1's pack.json half). It belongs beside the other
	// two because it completes the same answer: Provider names the source when a profile
	// selects one, and this names it when none does. The derive layer picks whichever
	// applies (luahook.sourceCapabilities) — resolving it here would put the rule in the
	// caller the same way the per-agent Lua branches used to.
	NativeCapabilities []string
	// RemoteMCPTransports is the remote MCP dialects the agent's own pack says it renders.
	RemoteMCPTransports []string
	MCPHeaderForm       string
	MCPSource           bool
	// BuiltInProviders is the providers this surface's agent implements itself, keyed by yolo
	// provider name (packload.BuiltInProvidersFor, from the agent's own pack, by bin ownership)
	// — ctx.built_in_providers. A derive writes no model entry under one of them
	// (docs/reference/providers.md#bi-oq-3).
	BuiltInProviders map[string]luahook.BuiltInProvider
	// ReadsSharedModels is whether this surface's agent reads a model file's shared form
	// (packload.ReadsSharedModels, from the agent's own pack, by bin ownership) —
	// ctx.reads_shared_models (docs/design/model-lists-and-pickers.md ML-D11).
	ReadsSharedModels bool
	// ViaURL is this agent's per-agent route on the service its active profile's `via`
	// names (OQ-WG7 (d)) — ctx.via_url; "" when the profile is not a via profile, or its
	// service is not in the launch (the host notch).
	ViaURL string
	// ViaAPIKeyEnvName is the variable holding the credential ViaURL demands, the via
	// service's caller token (packload.ViaAPIKeyEnvNameFor) — ctx.via_api_key_env_name; ""
	// exactly when ViaURL is.
	ViaAPIKeyEnvName string
	// ModelsNotEnforced is the active profile's model-list enforcement switch turned off
	// (packload.ModelsEnforced) — ctx.enforce_models, negated; false, the default, when no
	// profile is active.
	ModelsNotEnforced bool
	// Subagents is what the active profile declares its child agents run on
	// (ResolvedProfile.Subagents) — ctx.subagents; the zero value, no declaration, when no
	// profile is active or it declares none. The values are unresolved, as the profile
	// wrote them: the derive owns what a model name means (OQ-CS4).
	Subagents luahook.Subagents
}

// surfaceSelectionFor resolves one surface's selection: packload.ProviderFor — the ONE
// rule both derive paths answer through — over the resolved profile table the caller
// already read (LoadProfiles) and the active-profile table it lowered. Both entries that
// render surfaces call this (ConfigurePackSurfaces on the boot path, ConfigurePackByName
// for `yolo check`), so there is no second place to spell the resolution differently.
//
// The packs are an input for ONE of the three fields, and the split is worth stating
// because the old signature had none. The PROFILE resolution deliberately does not read
// them: resolving off the loaded packs' manifests answered only the names a PACK
// declared, so a user-declared profile launched cleanly (the OQ-CS6 declaration check
// reads user entries) and still selected nothing — the manifest walk fell back to the
// bare name. The launcher's table is the one source that holds every declared name, pack
// under user; the manifests are only what fed it. A BUILT-IN source is the opposite case:
// no user config declares one, there is no launcher table for it to be in, and the only
// statement of it is the manifest of the pack that installs the CLI (§6.1 clause 1).
//
// sets is the launch's active-set table (packload.ProfileSets over the same YOLO_USE_PROFILES
// profiles was lowered from; docs/reference/providers.md §4.3): the agent's whole set
// reaches the derive as ctx.active_set, its first entry being the Profile and Provider above.
// Nil, or a set whose first entry is not profiles' primary, reads as the one profile.
func surfaceSelectionFor(packs []*packload.Pack, resolved map[string]packload.ResolvedProfile,
	profiles map[string]string, sets map[string][]string, s manifest.Surface) surfaceSelection {
	profile := profiles[s.Agent]
	set := sets[s.Agent]
	if len(set) == 0 || set[0] != profile {
		set = nil
		if profile != "" {
			set = []string{profile}
		}
	}
	form, source := packload.MCPConsumerFor(packs, s.Agent)
	return surfaceSelection{
		MCPHeaderForm:       form,
		MCPSource:           source,
		Profile:             profile,
		Provider:            packload.ProviderFor(resolved, profile),
		RemoteMCPTransports: packload.RemoteMCPTransportsFor(packs, s.Agent),
		ActiveSet:           packload.ActiveSetFor(set, resolved),
		NativeCapabilities:  packload.NativeCapabilities(packs, s.Agent),
		BuiltInProviders:    packload.BuiltInProvidersFor(packs, s.Agent),
		ReadsSharedModels:   packload.ReadsSharedModels(packs, s.Agent),
		ViaURL:              packload.ViaURLFor(resolved[profile], s.Agent),
		ViaAPIKeyEnvName:    packload.ViaAPIKeyEnvNameFor(packs, resolved[profile], s.Agent),
		ModelsNotEnforced:   !packload.ModelsEnforced(resolved[profile]),
		Subagents:           resolved[profile].Subagents,
	}
}

// deriveComputedLayer runs a surface's derive producer to build its dynamic
// (computed) layer — the map that feeds Inputs.Computed and, for an RMW surface,
// the managed dynamic table. Returns nil when the pack ships no derive or none is
// registered for this surface (the identity: no dynamic layer). A Lua error is
// fatal, matching the old BuildComputed error contract.
//
// The second return is the layer's IN-FULL keys (luahook.DeriveOutput.InFull, CO13): the
// top-level tables the derive declared it regenerates in full. Both notches read it from
// here — the boot's stateful render hands it to adoption (agentcfg.Inputs.ComputedInFull),
// and the host's table probe keeps only those keys (hostTableKeys) — so the two cannot
// disagree about which tables are yolo's to regenerate.
//
// sel is the resolved selection the ctx exposes (surfaceSelection); the env path's
// producer reads the same fields, so neither derive path can grow a private answer to
// "which provider is active".
//
// The derive runs TOLERANT of an unknown `yolo.<name>` (DeriveCtx.UnknownAPI), and this
// is the call site that decides that — the same ruling LoadJailPacks applies to the
// manifest vocabulary one line up (packload.TolerateSkew), for the same reason and at the
// same boundary. A derive.lua is staged by the HOST and executed HERE, so the script can
// legitimately be newer than the build reading it; refusing an API this build lacks means
// the jail does not start, and when the script is one yolo SHIPS there is no way for the
// user to route around it. Measured: yolo.env arriving in packs/claude/derive.lua killed
// every jail on a pre-f55f2109 image with a Lua type error at line 51, and took both
// claude surfaces down over a producer the entrypoint never even invokes.
func deriveComputedLayer(e *Env, surface manifest.Surface, deriveScript string, sel surfaceSelection, tables map[string]map[string]any) (map[string]any, []string, error) {
	if deriveScript == "" {
		return nil, nil, nil
	}
	return deriveLayerOver(e, surface, deriveScript, deriveCtx(e, surface, sel, tables))
}

// deriveLayerOver runs surface's derive over ctx: deriveComputedLayer for a caller that holds
// the ctx itself, because it reads something else off it too (renderPlannedSurface, which
// records what the ctx boundary withheld).
func deriveLayerOver(e *Env, surface manifest.Surface, deriveScript string, ctx *luahook.DeriveCtx) (map[string]any, []string, error) {
	out, err := (luahook.GopherLuaVM{}).DeriveLayer(deriveScript, ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("surface %s/%s: derive: %w", surface.Agent, surface.Name, err)
	}
	return out.Layer, out.InFull, nil
}

// deriveCtx is the ctx one surface's derive runs over: the resolved selection and the live
// tables, with the skew and helper notes routed to the boot's warnings. The one constructor, so a
// reader of the ctx beside the derive (luahook.WithheldMCPServers) reads what the derive was
// handed rather than a second spelling of it.
func deriveCtx(e *Env, surface manifest.Surface, sel surfaceSelection, tables map[string]map[string]any) *luahook.DeriveCtx {
	return &luahook.DeriveCtx{
		Agent:               surface.Agent,
		Surface:             surface.Name,
		MCPSignInStore:      mcpSignInStore(e),
		ProfileName:         sel.Profile,
		SelectedProvider:    sel.Provider,
		Profile:             activeProfileOptions(e, sel.Profile),
		Saved:               savedSurfaceStrings(e, surface),
		SavedTrigger:        savedSelectionTrigger(e, surface),
		ActiveSet:           sel.ActiveSet,
		NativeCapabilities:  sel.NativeCapabilities,
		BuiltInProviders:    sel.BuiltInProviders,
		ReadsSharedModels:   sel.ReadsSharedModels,
		ViaURL:              sel.ViaURL,
		ViaAPIKeyEnvName:    sel.ViaAPIKeyEnvName,
		ModelsNotEnforced:   sel.ModelsNotEnforced,
		Subagents:           sel.Subagents,
		RemoteMCPTransports: sel.RemoteMCPTransports,
		MCPHeaderRoute:      mcpHeaderRoute(e),
		MCPHeaderForm:       sel.MCPHeaderForm,
		MCPSource:           sel.MCPSource,
		MCPSignIn:           e.loadMCPSignIn(),
		Tables:              tables,
		UnknownAPI:          func(name string) { e.warnOnce(unknownDeriveAPINote(surface.Agent, name)) },
		// A helper's warn-don't-refuse note (yolo.model_for's missing tier alias), keyed by
		// agent like the skew note above, so one finding prints once per boot.
		Warn: func(msg string) { e.warnOnce("pack derive for " + surface.Agent + ": " + msg) },
	}
}

// MCPSignInStoreWireEnv carries the user's `mcp_sign_in_store` value ("agent" or "file")
// to host and macos-user derive callers.
const MCPSignInStoreWireEnv = "YOLO_MCP_SIGN_IN_STORE"

// mcpSignInStore returns "file" in container jails (which have no host keychain, MA-D20)
// and the configured store ("agent" default or "file") on host and macos-user callers.
func mcpSignInStore(e *Env) string {
	if e == nil {
		return ""
	}
	if !e.hostTarget && !nativeSandbox(e) {
		return "file"
	}
	if e.Getenv(MCPSignInStoreWireEnv) == "file" {
		return "file"
	}
	return "agent"
}

// mcpAuthBrokerEndpointEnv is the mcp-auth broker's jail-facing endpoint variable: set only for a
// launch whose broker runs (a podman jail on Linux that selects the mcp-auth pack).
const mcpAuthBrokerEndpointEnv = "YOLO_SERVICE_MCP_AUTH_BROKER_ENDPOINT"

// mcpHeaderRoute reports whether `yolo mcp-auth header` can answer at this notch
// (luahook.DeriveCtx.MCPHeaderRoute; the plan's ID-23, superseded for the host by HMA-D1): in a
// jail, where its broker runs; at the host on every OS, where the verb reads the canonical store
// itself (on a Mac, the header's Sources are the Keychain, which HostHeaderShare names).
func mcpHeaderRoute(e *Env) bool {
	if e.hostTarget {
		return true
	}
	return e.Getenv(mcpAuthBrokerEndpointEnv) != ""
}

// savedSurfaceStrings is the surface file's own top-level string values at this notch, as the
// file holds them before the render (luahook.DeriveCtx.Saved), or nil when there is no home to
// resolve it in or no file that decodes. Fail-silent like DecodeSurfaceObject: a value the
// derive cannot read is a previous choice it does not know, which it treats as none.
func savedSurfaceStrings(e *Env, surface manifest.Surface) map[string]string {
	if e == nil || e.Home == "" {
		return nil
	}
	data, err := os.ReadFile(e.renderTarget().SurfacePath(surface))
	if err != nil {
		return nil
	}
	var out map[string]string
	for k, v := range agentcfg.DecodeSurfaceObject(surface.Codec, data) {
		if s, ok := v.(string); ok {
			if out == nil {
				out = map[string]string{}
			}
			out[k] = s
		}
	}
	return out
}

// savedSelectionTrigger is the trigger the surface's selection record holds
// (luahook.DeriveCtx.SavedTrigger), "" when there is no home, no record, or no string trigger.
func savedSelectionTrigger(e *Env, surface manifest.Surface) string {
	if e == nil || e.Home == "" {
		return ""
	}
	s, _ := readSelectionRecord(e, surface.Agent, surface.Name)[agentcfg.SelectionTriggerKey].(string)
	return s
}

// unknownDeriveAPINote is the skew line for one `yolo.<name>` this build does not know,
// worded in the vocabulary the manifest skips already use (packdecl.DecodeTolerant) so a
// boot that skips a kind and an API reads as one story rather than two.
//
// It is keyed by AGENT and not by surface because a derive.lua is per-PACK: the unknown
// call is a property of the script, and one script serves every surface its pack declares.
// Prefixing with the surface would print the same finding once per surface — the
// repetition warnOnce exists to prevent.
//
// It names the REMEDY, which the other skew notes do not have to: a skipped kind leaves a
// jail that works minus one contribution, where an unknown API is the shape that used to
// refuse the boot outright, and a user reading it cannot be expected to know that "version
// skew" means "your image predates your yolo".
func unknownDeriveAPINote(agent, api string) string {
	return fmt.Sprintf("pack derive for %s: skipping unknown API yolo.%s — this build does "+
		"not know it, so the call does nothing (version skew; a build that knows the API "+
		"will run it). The jail's image is older than the yolo that staged this pack: "+
		"restart the jail to rebuild it.", agent, api)
}

// activeProfileOptions returns the resolved option map of the named profile, read off
// the YOLO_PROFILES table the launcher composed — never re-derived here, for the same
// reason liveTables reads YOLO_PROVIDERS rather than recomposing it: one resolution per
// launch, on the host, and this side reads the result. It is the SAME table
// surfaceSelectionFor reads the provider out of, so one profile's two ctx halves come
// from one entry and cannot disagree. Always non-nil and empty for no
// profile (or a name the table does not hold), so a derive reads ctx.profile.model with
// no nil guard and "no profile" is the same world as "a profile with no options".
//
// The name arrives from the surface's resolved selection (surfaceSelectionFor), which is
// where the SURFACE path learns which profile is active — the env path resolves it per
// profiled agent instead (packload.AgentEnv), and both read the same table, so the two
// derive paths cannot answer differently about what the active profile carries.
func activeProfileOptions(e *Env, name string) map[string]string {
	if name == "" {
		return map[string]string{}
	}
	if p, ok := e.LoadProfiles()[name]; ok && p.Options != nil {
		return p.Options
	}
	return map[string]string{}
}

// liveTables gathers the live config tables a surface's `computed` declarations may draw
// from, lowered into the engine's plain value model.
//
// CORE owns this list, and that is the division of labor that makes the rest work: an
// MCP server is a yolo config concept, not an agent concept, so core knows how to
// produce the table and a pack only says which one it wants and what shape it needs.
//
// The MCP server table arrives already loaded (loadMCPTables' jail-wide one): its
// requires_env gate is asked per agent, and tablesForAgent swaps in an agent's own table.
func liveTables(e *Env, mcpServers *jsonx.OrderedMap) map[string]map[string]any {
	return map[string]map[string]any{
		manifest.SourceMCPServers: prismMap(mcpServers),
		manifest.SourceLSPServers: prismMap(LoadLSPServers(e)),
		// The derive's VIEW of the table (packload.ProvidersForDerive): a provider that
		// lists several credential variables (OQ-CN1) points a derive at none of them,
		// so every derive keeps splicing one name into `${…}`.
		manifest.SourceProviders:   prismMap(packload.ProvidersForDerive(e.LoadProviders())),
		manifest.SourceUseProfiles: prismMap(e.LoadUseProfiles()),
	}
}

// tablesForAgent is tables with agent's own MCP server table in place of the jail-wide one,
// when the credential gate wrote agent a file (loadMCPTables); tables itself otherwise.
func tablesForAgent(tables map[string]map[string]any, mcp mcpTables, agent string) map[string]map[string]any {
	own, ok := mcp.perAgent[agent]
	if !ok {
		return tables
	}
	out := make(map[string]map[string]any, len(tables))
	for k, v := range tables {
		out[k] = v
	}
	out[manifest.SourceMCPServers] = prismMap(own)
	return out
}

// dropReservedSelection removes the reserved selection namespace
// (agentcfg.SelectionKey) from a computed layer headed for a surface that cannot
// apply it, naming the drop. Only the stateful render runs the edge-triggered apply
// — `computed` mode overwrites the file wholesale every boot and `rmw` keeps no
// capture baseline, so neither has the state the apply decides from — and the
// alternative to removing the key here is worse than the mistake it reports: an rmw
// surface treats every object-valued computed key as a wholesale-managed table
// (regenerateManagedTables), so a flat `selection` map would be regenerated INTO the
// agent's config as a literal `selection` table.
func dropReservedSelection(e *Env, surface manifest.Surface, computed map[string]any) map[string]any {
	rest, problems := agentcfg.DropSelection(computed)
	for _, problem := range problems {
		e.warn(surface.Agent + "/" + surface.Name + ": " + problem)
	}
	return rest
}

// jailLayerSource is where the jail's layers come from: the surface's derive over the live
// tables, with the resolved selection the derive reads, and the host bytes the launch staged.
type jailLayerSource struct {
	tables       map[string]map[string]any
	deriveScript string
	// sel is the resolved selection this surface's derive reads (surfaceSelection), computed
	// by the caller from the same profile table it folded the variants with.
	sel surfaceSelection
}

// renderPlannedSurface is the JAIL tail of the one loop: one planned surface, written through
// the mechanism the jail's census named (identical to its declared mode — render.JailModes runs
// all four), with the jail's layers and the jail's disposition of what the writer says.
func renderPlannedSurface(e *Env, pl surfacePlan, src jailLayerSource) error {
	surface, contribs := pl.surface, pl.contribs
	if pl.unrendered {
		// Declared so `yolo config ls` can describe the file and so host_files cannot
		// claim its path, but yolo does not write it. Skipping silently is correct here
		// — "unrendered" is the declaration's whole meaning. A config-list aimed at it is
		// inert (nothing is written, so there is nothing to refuse), and said so: its
		// author reads a silent no-op exactly like an entry that landed.
		if packs := contribs.listPacks(); len(packs) > 0 {
			e.warnOnce(fmt.Sprintf("Warning: pack %s adds entries to %s/%s, but yolo does not "+
				"write that file, so the entries do nothing.", strings.Join(packs, ", "),
				surface.Agent, surface.Name))
		}
		return nil
	}
	// THE `whenListed` GATE (manifest.Surface.WhenListed): a surface for one extension of an
	// agent renders only while the agent's own list names it, and writes nothing otherwise,
	// beyond removing its own unedited previous render so a deselect leaves no stale copy.
	// A note and not a warning: an unselected extension is the ordinary state of most jails.
	if reason := pl.listUnmet(e); reason != "" {
		e.note(reason)
		if e.listSkipped == nil {
			e.listSkipped = map[manifest.SurfaceKey]bool{}
		}
		e.listSkipped[surface.Key()] = true
		retireUnselectedRender(e, surface)
		return nil
	}
	if !pl.decided {
		// Unreachable in a jail, whose census runs every mode; the fail-closed answer for a
		// target that states no policy, which writes nothing.
		return fmt.Errorf("surface %s/%s: %s", surface.Agent, surface.Name,
			e.renderTarget().Modes().Excludes(surface.ResolvedMode()))
	}

	// OQ-AL1's LAUNCH REFUSAL (surfacePlan.listRefusal). Returned as an ordinary error, so it
	// is A12-fatal to the in-jail boot. (Not `yolo check`: it renders each embedded pack alone,
	// so a user pack's cross-pack contribution never reaches this line there.) Deliberately NOT
	// an rmwRefusedError, which the rmw arm below downgrades to a warning — that downgrade is
	// for a file the AGENT wrote badly, and this is a declaration the pack author can fix.
	if refusal := pl.listRefusal(surface); refusal != "" {
		return fmt.Errorf("%s", refusal)
	}

	// A symlink cycle is repaired only when it is proven, stays inside this jail's home, and
	// the exact inspected link can be quarantined without replacing a concurrent entry. An
	// exhausted walk is not proof, and a loop through a writable workspace or other host-visible
	// path is refused untouched. The target-side directory is recreated for ELOOP parent paths.
	surfacePath := expandHomePath(e, surface.Path)
	loop := inspectLoopingLink(e.Home, surfacePath)
	if loop.uncertain {
		return fmt.Errorf("%s's %s file (%s): yolo cannot tell whether the chain of links to it is a loop, so it left them alone. Check them with ls -l, remove or shorten the chain, then start the jail again", surface.Agent, surface.Name, surfacePath)
	}
	if loop.cycle {
		if !loop.inHome {
			return fmt.Errorf("%s's %s file (%s): the link %s is part of a loop that leaves the jail's home, so yolo left it alone. Remove it with rm %s, then start the jail again", surface.Agent, surface.Name, surfacePath, loop.link, loop.link)
		}
		if err := removeLoopingLink(e.Home, loop); err != nil {
			return fmt.Errorf("%s's %s file (%s): %w", surface.Agent, surface.Name, surfacePath, err)
		}
		root, err := os.OpenRoot(e.Home)
		if err != nil {
			return fmt.Errorf("%s's %s file (%s): yolo removed the looping link %s, but could not open the folder it pointed to (%w). Start the jail again", surface.Agent, surface.Name, surfacePath, loop.link, err)
		}
		for _, dir := range loop.recreateDirs {
			rel, err := relativeHomePath(e.Home, dir)
			if err != nil {
				_ = root.Close()
				return fmt.Errorf("%s's %s file (%s): yolo removed the looping link %s, but the folder it pointed to is outside the jail's home (%w). Start the jail again", surface.Agent, surface.Name, surfacePath, loop.link, err)
			}
			if err := root.MkdirAll(rel, 0o755); err != nil {
				_ = root.Close()
				return fmt.Errorf("%s's %s file (%s): yolo removed the looping link %s, but could not create the folder %s it pointed to (%w). Create it with mkdir -p %s, then start the jail again", surface.Agent, surface.Name, surfacePath, loop.link, dir, err, dir)
			}
		}
		_ = root.Close()
		e.warn(fmt.Sprintf("%s's %s file (%s): yolo removed the looping link %s (it pointed to %s) and is writing the file now", surface.Agent, surface.Name, surfacePath, loop.link, loop.target))
	}

	// The config dir. Was an os.MkdirAll per agent in the six Go functions; the surface
	// path already says where the file goes, so the directory is derivable rather than declared.
	if err := os.MkdirAll(filepath.Dir(surfacePath), 0o755); err != nil {
		return err
	}

	// The dynamic (computed) layer: produced by the surface's derive function over the
	// live tables (docs/reference/pack-system.md §7). One map serves both the compose
	// path (as Inputs.Computed) and the RMW path (as the managed dynamic table). inFull
	// is what the derive declared about it (ctx.in_full, CO13), and only the stateful arm
	// reads it: it is the one mechanism that ADOPTS a file, so the one that has to know
	// which tables it may claim wholesale as yolo's own previous output.
	var (
		computed map[string]any
		inFull   []string
		err      error
	)
	if src.deriveScript != "" {
		ctx := deriveCtx(e, surface, src.sel, src.tables)
		if computed, inFull, err = deriveLayerOver(e, surface, src.deriveScript, ctx); err != nil {
			return err
		}
		// What the ctx boundary withheld from that derive, read off the ctx it was handed, for
		// the rmw arm's drop notice: a server declared under mcp_servers and withheld there is
		// not an entry "not in config", and needs another remedy (noteDroppedManagedEntries).
		e.recordMCPWithheld(surface, ctx)
		e.recordRemoteMCP(surface.Agent, ctx, computed)
		e.recordPlatformAndSupersededMCP(surface, ctx)
	}
	layers := surfaceLayers{computed: computed, inFull: inFull}
	// THE RESERVED SELECTION NAMESPACE is applied by the stateful writer alone; the two
	// mechanisms that cannot apply it drop it, by name (dropReservedSelection).
	if pl.mechanism != manifest.ModeStateful {
		layers.computed = dropReservedSelection(e, surface, computed)
	}
	// THE HOST LAYER IS READ BY THE TWO MODES THAT COMPOSE ONE, and not before the dispatch.
	// `rmw` never folds a host layer — it read-modify-writes the agent's own file — so
	// reading it there could only produce a refusal (hostSurfaceBytes fails closed) over
	// bytes the render would discard. A surface that declares `readsHost` AND `rmw` is
	// making an inert declaration; refusing the boot for it would be the over-refusal this
	// whole mechanism is careful not to be.
	if pl.mechanism != manifest.ModeRMW {
		if layers.hostBytes, err = hostSurfaceBytes(e, surface); err != nil {
			return err
		}
		// Exclusions are a future-import filter only. Apply them after delivery and render
		// provenance have selected user bytes, and before provider ownership or capture layers.
		if layers.hostBytes != nil {
			if pointers := HostImportExclusionsIn(e.Getenv(packload.HostLayerEnvVar), surface); len(pointers) > 0 {
				layers.hostBytes, err = agentcfg.FilterHostImportExclusions(surface.Codec,
					layers.hostBytes, pointers)
				if err != nil {
					return fmt.Errorf("surface %s/%s: apply host import exclusions: %w",
						surface.Agent, surface.Name, err)
				}
			}
		}
	}

	// THE PROVIDER KEYS (providerkeys.go): the settings this surface's agent's provider
	// selection decides, resolved against that selection, so the stateful render drops a
	// captured value at each and only the computed layer decides them. Jail-only by
	// construction: this is the jail's tail of the loop.
	platform := selectedPlatformOf(src.tables, src.sel.Provider)
	providerLeaves := providerKeyLeaves(pl.pack, surface, platform)
	contribs = contribs.withProviderKeys(providerLeaves)
	// AND THE HOST LAYER'S (PP-D13, ruled 2026-10-11: "Inside of JAIL, if we're not already
	// managing the host config, … a profile choice does override the host settings file being
	// imported"). The user's own host copy reaches this render only while host management is
	// off — under it the copy is yolo's render, a baseline, and hostBytes is nil — and a
	// provider key it sets is taken out of the bytes this jail composes, so the selection alone
	// decides it here. The user's file is not touched (PP-D1 still holds for it).
	var hostDrops []agentcfg.OwnedDrop
	layers.hostBytes, hostDrops = agentcfg.DropHostProviderKeys(surface.Codec, layers.hostBytes,
		providerLeaves)
	noteHostProviderKeyDrops(e, surface, hostDrops, layers.computed)

	// CAPTURE FROM SESSION HOMES first (sessioncapture.go, OQ-SP2): an edit a program saved in
	// another session's own copy of this surface reaches the shared overlay this render folds.
	captureFromSessionHomes(e, surface, layers, contribs)
	// The record is agent-writable: forging it can preserve an edited managed key
	// across a restart, or alter replayed lines, until another input changes (CBT-D13).
	gate := beginSurfaceWrite(e, pl.mechanism, surface, layers, contribs)
	var w surfaceWrite
	if !gate.hit {
		w, err = writeSurfaceThrough(e, pl.mechanism, surface, layers, contribs)
		gate.finish(e, w, err)
	}
	if pl.mechanism == manifest.ModeRMW {
		// A REFUSAL IS A WARNING HERE, NOT AN A12 BOOT FAILURE, and the distinction is the
		// difference between the two things that can go wrong with an rmw surface.
		//
		// A12 makes a generator failure fatal because boot must not hand the agent a
		// half-configured home. A refusal is the opposite situation: yolo looked at an
		// AGENT-OWNED file it could not parse and deliberately left it exactly as it was.
		// Nothing is half-configured — one file is untouched, and the file is one the agent
		// wrote. Escalating that to fatal would mean a corrupt ~/.claude.json (which the
		// agent itself can produce by crashing mid-write) stops the jail from STARTING, so
		// the user could not launch the jail to fix the file inside it. That is a worse
		// failure than the one being prevented.
		//
		// It is still never silent: the warning names the surface and the reason. The old
		// behavior — parse-fail, read as {}, rewrite from yolo's layers alone — was the
		// silent one, and it destroyed the file.
		if refusal, isRefusal := asRMWRefusal(err); isRefusal {
			e.warn("warning: " + refusal.Error() + " (this file was NOT modified)")
			return nil
		}
	}
	if err != nil {
		return err
	}
	// The sidecars an older layout left are retired once the surface is on its current one:
	// after every stateless or rmw write, and after the stateful write that migrated it.
	if pl.mechanism != manifest.ModeStateful || w.firstMigration {
		retireOrphanSidecars(e, surface)
	}
	// The old copies of a render that moved, which may carry a name someone else also writes,
	// so each goes only while it holds exactly yolo's render: what this write just produced,
	// or, on a stateful surface, what the same layers produce without the captured edits.
	retireMatchingCopies(e, surface, layers, contribs)
	// PP-D1's conflict line over the file this boot wrote, whatever layer the switch came from
	// (notePlatformSwitchesOn): the launcher's check reads the user's host copy alone.
	if data, rerr := os.ReadFile(expandHomePath(e, surface.Path)); rerr == nil {
		notePlatformSwitchesOn(e, pl.pack, surface, platform,
			agentcfg.DecodeSurfaceObject(surface.Codec, data), layers.hostBytes, contribs)
	}
	return nil
}

// hostSurfaceBytes reads the surface's host source from its /ctx mount, if it has one.
//
// The path is DERIVED from the surface's own path under the pack's /ctx dir
// (packload.SurfaceHostFile → packload.CtxPath), which is how a surface's host layer
// stopped needing a Go constant per agent (hostClaudeDir, hostPiDir). The surface declares
// `"readsHost": true`, the host mounts its real-home twin at
// /ctx/host-<staged dir>/<basename>, and this opens exactly that string.
//
// # It FAILS CLOSED, and what that means here
//
// It was fail-open until 2026-09-12: `data, _ := os.ReadFile(...)`, composing the surface
// without its host layer whenever the read failed for any reason at all. The user's whole
// ~/.claude/settings.json would drop out of the composition and the jail would come up
// looking healthy, with a config file the agent has no way to tell from the human's. That
// shipped as a real bug (a pack whose staged directory name was escaped had its file
// mounted at one /ctx path and read at another) and OQ-CO10
// (docs/reference/config-ownership.md) rules the read closed.
//
// FAILING CLOSED IS NOT "AN ABSENT FILE IS AN ERROR". An absent file is the common,
// correct case — most users have no ~/.pi/agent/settings.json — and refusing a launch for
// it would be a worse bug than the one being fixed. What the jail cannot tell apart, from
// inside, is "there was nothing to deliver" and "it did not arrive", so the LAUNCHER says
// which (packload.HostLayerReport, the YOLO_HOST_LOOPBACK pattern) and this is the
// witness. Exactly one of the five dispositions refuses: the launcher delivered this path
// and the jail cannot read it there.
//
// The other four compose without the host layer, each for its own reason: the user has no
// such file (normal); this LAUNCH carried no host layers at all, so there was never
// anything to arrive; there is no report, which means only that the host half is older than
// this variable and never that nothing was delivered; or the bytes ARRIVED and are yolo's
// own render, which is the one that says so in the boot log rather than nothing
// (HostLayerRender, hostlayerlabel.go — a baseline is not a layer).
//
// ⚠ THE SECOND OF THOSE USED TO NAME A BACKEND — "macos-user, whose deficiency the launch
// and the briefing both name" — and both halves of that sentence expired on 2026-09-13.
// DP-L1 gave macos-user a delivery mechanism (a host-side copy into a root-owned tree), so
// it reports `supported` whenever a tree was staged and a delivered file it cannot read
// refuses the launch here like anywhere else; the launch warning was narrowed to the one
// shape that still does not cross (a directory `host_files` source) and the briefing
// paragraph was deleted outright. `unsupported` is now a fact about a launch that staged
// nothing — the install capture is the shipped one — and OQ-R3 still says such a launch
// is not refused for a delivery nobody attempted.
func hostSurfaceBytes(e *Env, surface manifest.Surface) ([]byte, error) {
	// Through Surface.HasHostLayer rather than an inline HostSource test: the host-side
	// `config` verbs decide the same thing about the same surfaces, and this is the call
	// site that makes the predicate the boot path's own rather than a claim the CLI makes
	// about it (docs/reference/host-render-target.md#one-renderer-four-targets).
	if !surface.HasHostLayer() {
		return nil, nil
	}
	if surface.HostSource == "" {
		// The surface declares a host layer and no loader derived where it lands. Not a
		// user-reachable state — packload fills HostSource for every surface it decodes,
		// and a `readsHost` on a path that has no host twin is refused at decode — so this
		// is a pack read by something that is not packload. Refused rather than skipped,
		// because skipping is the silent composition this function stopped doing.
		return nil, fmt.Errorf("surface %s/%s declares a host layer (readsHost) but no "+
			"/ctx source was derived for it — the pack was loaded by something other than "+
			"packload.Pack.Surfaces, so the host bytes cannot be found",
			surface.Agent, surface.Name)
	}
	// THE FIFTH DISPOSITION IS READ BEFORE THE FILE, and the order is the whole of it: a
	// labelled path is delivered and readable, so consulting the report only on a read
	// failure would compose exactly the bytes the label exists to keep out of the fold
	// ([OQ-CR6], hostlayerlabel.go). What arrives under a managed home is yolo's own render;
	// it is the BASELINE this jail can report divergence against, and never a layer, because
	// a key yolo wrote must not come back as the user's ([P6]).
	disposition := HostLayerDispositionIn(e.Getenv(packload.HostLayerEnvVar), surface.HostSource)
	if disposition == HostLayerRender {
		e.note("host layer: " + surface.Agent + "/" + surface.Name + ": the host's copy of " +
			surface.Path + " is yolo's own render, so it is a baseline and not a layer; " +
			"this surface composes from its packs and its capture alone")
		return nil, nil
	}
	src := remapCtx(surface.HostSource)
	data, err := os.ReadFile(src)
	if err == nil {
		return data, nil
	}
	if disposition != packload.HostLayerDelivered {
		return nil, nil
	}
	return nil, fmt.Errorf("surface %s/%s: the launch delivered the user's own copy of "+
		"this file to %s and it cannot be read there: %w.\nRefusing rather than composing "+
		"%s without the host layer — the result would be a config file that looks correct "+
		"and is missing the user's own settings",
		surface.Agent, surface.Name, src, err, surface.Path)
}

// ctxRoot is where host-file mounts appear in this process's filesystem. It is
// packload.CtxRoot in a real jail; a var so a test can point it at a temp dir, which is
// what hostClaudeDir/hostPiDir used to be for.
//
// YOLO_CTX_ROOT PROMOTES THAT SEAM TO A PRODUCTION ONE, for Apple Container. That
// backend was believed not to bind a single file (apple/container#1089 — false on 1.1.0,
// measured; the copy is retained by choice, see run.acMaterialize) and every host-file grant is
// exactly one file, so the CLI copies them into the home and names the directory here
// instead. Absent — every other backend — this is the /ctx mount and remapCtx is a no-op,
// so the common path is unchanged.
//
// IT IS READ PER CALL, and it was an init-time var until the host CLI needed the same
// answer. `yolo config render` previews the file a jail's boot would write and therefore
// resolves the same staged copy (StagedHostLayer), from a process whose environment is set
// long after any package init — a snapshot taken at init would have made the CLI's reading
// unsettable and the two halves free to resolve different roots, which is the one thing
// this root exists to prevent. The cost the old comment weighed is a getenv per surface on
// a path that already reads a file.
func ctxRootDir() string {
	if r := os.Getenv("YOLO_CTX_ROOT"); r != "" {
		return r
	}
	return packload.CtxRoot
}

// remapCtx rewrites a /ctx path onto the ctx root. A no-op in a real jail.
func remapCtx(p string) string {
	root := ctxRootDir()
	if root == packload.CtxRoot {
		return p
	}
	return filepath.Join(root, strings.TrimPrefix(p, packload.CtxRoot+"/"))
}

// retireOrphanSidecars deletes the pre-prism sidecars a surface declares, on the boot
// that migrates it. Failures are IGNORED: the file is already unread, so a stale copy is
// untidy rather than wrong, and failing the boot over it would be a worse outcome than
// leaving it.
func retireOrphanSidecars(e *Env, surface manifest.Surface) {
	dir := filepath.Dir(expandHomePath(e, surface.Path))
	for _, name := range surface.RetireOnFirstRender {
		// Dropped per the docstring above, restated as a reason rather than a policy:
		// the file is ALREADY UNREAD — the surface that replaced it is what the tool
		// loads — so a failure leaves an inert copy on disk with no effect on the jail's
		// behavior. There is no degradation to disclose, only a byte count.
		_ = os.Remove(filepath.Join(dir, name))
	}
}
