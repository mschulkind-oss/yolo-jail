package run

import (
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/changetiming"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/ioprio"
	"github.com/mschulkind-oss/yolo-jail/internal/jailcontent"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
	"github.com/mschulkind-oss/yolo-jail/internal/macosuser"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/perf"
	"github.com/mschulkind-oss/yolo-jail/internal/render"
	"github.com/mschulkind-oss/yolo-jail/internal/setup"
)

// hasGoBinary reports whether a `go` binary is available on PATH (used on native runtimes
// where Go is not baked into a container image).
func hasGoBinary() bool {
	_, err := exec.LookPath("go")
	return err == nil
}

// refreshJailBriefings rebuilds the per-jail skills staging + one briefing per
// pack-declared briefing destination. Called on
// every invocation (incl. attach) so host-side skill/briefing edits propagate to
// a live jail via inode-preserving writes. Returns the staging dir
// (AGENTS_DIR/<cname>).
//
// It takes the ALREADY-STAGED pack set rather than staging it itself. Staging moved up
// to Run(), above the backend dispatch, because it is not a container-path step: the
// macos-user backend returns before this function is ever called, which is exactly how
// that backend came to render zero pack surfaces (B-0). What stays here is the part that
// genuinely is per-jail staging — skills layering and briefing composition — which reads
// the staged set through the `staged` argument.
//
// `io` is the disk I/O priority the jail's environment CARRIES, decided by the caller and
// never re-derived here from cfg: on a fresh launch it is the value the argv passes
// (appliedIOPriority), and on an attach the one the jail was launched with
// (launchedIOPriority), because an attach's cfg is the CURRENT config, and a config edit
// reaches a jail's processes only at its next fresh launch (docs/reference/io-priority.md
// §5.1). Deriving it here told an attached agent a class no process in its jail held.
func (o *Options) refreshJailBriefings(cname string, cfg *jsonx.OrderedMap, rt string, staged stagedPacks,
	io ioprio.Priority, factSheets ...*jailcontent.FactSheet) (string, error) {
	return o.refreshJailBriefingsMode(cname, cfg, rt, staged, io, false, nil, factSheets...)
}

// refreshJailBriefingsWithAccess is the live refresh: the same composition, but computed
// producers are evaluated with the running jail's applied access facts (briefingLive).
func (o *Options) refreshJailBriefingsWithAccess(cname string, cfg *jsonx.OrderedMap, rt string, staged stagedPacks,
	io ioprio.Priority, live *briefingLive, factSheets ...*jailcontent.FactSheet) (string, error) {
	return o.refreshJailBriefingsMode(cname, cfg, rt, staged, io, false, live, factSheets...)
}

// refreshLegacyJailBriefings refreshes the old attach briefing and compatible skills without
// rendering mechanics from unauthenticated defaults. The agents_md_extra text, the workspace skills
// and the skill imports are rendered only from a trusted effective-config record (ZRL-D12); without
// one they are left out, since the config on disk may hold edits nobody approved.
func (o *Options) refreshLegacyJailBriefings(cname string, cfg *jsonx.OrderedMap, rt string, staged stagedPacks,
	io ioprio.Priority) (string, error) {
	return o.refreshJailBriefingsMode(cname, cfg, rt, staged, io, true, nil)
}

func (o *Options) refreshJailBriefingsMode(cname string, cfg *jsonx.OrderedMap, rt string, staged stagedPacks,
	io ioprio.Priority, preserveLegacyMechanics bool, live *briefingLive, factSheets ...*jailcontent.FactSheet) (string, error) {
	inputsSp := o.Perf.Span("launch.refresh_jail_briefings.inputs")
	// Dry-run composition may use READY cached registrations only. Static name
	// collisions were checked over all declarations before this delivery pass.
	if o.DryRun {
		original := jailcontent.PackSkillDirs()
		var ready []jailcontent.PackSkillSource
		for _, source := range original {
			if source.Registration == nil || source.Registration.Withheld != "" || source.Registration.Outcome.State == packsrc.SkillReady {
				ready = append(ready, source)
			}
		}
		jailcontent.SetPackSkillDirs(ready)
		defer jailcontent.SetPackSkillDirs(original)
	}
	var facts *jailcontent.FactSheet
	if len(factSheets) > 0 {
		facts = factSheets[0]
	}
	netMode := o.resolveNetMode(cfg)

	// WHAT THE LAUNCH APPLIES, not what the config asked for — the same predicate
	// assembleRunCmd spells its `--net=` selector from, so the two cannot disagree
	// (docs/reference/backend-parity.md#applied-state-briefings).
	//
	// NO HOST PROBE BELONGS IN THIS FUNCTION, and this is where the temptation arrives:
	// the fuller truth about networking is hostLoopbackFactsFor's — which rootless stack
	// podman picked, whether it takes the loopback-forwarding option — and it is one
	// `podman info` plus one `<stack> --help` away. This function runs on EVERY
	// invocation including attach, where it is the only work done and runs no subprocess
	// at all, and those two answers can differ between the launch that started a jail and
	// the attach that re-renders its briefing. So the briefing carries the DETERMINISTIC
	// decision only: appliedNetMode reads the runtime, the config and o.inContainer()
	// (a PathExists seam, no process), which re-derive the same answer on attach as at
	// launch. What the probe decided is already in the jail as $YOLO_HOST_LOOPBACK, which
	// the bridge paragraph names.
	appliedNet := appliedNetMode(rt, netMode, o.inContainer())

	// The two port keys read that SAME applied mode, because the assembler's publish gate
	// does now: it used to read the configured one, which is how a nested launch — forced
	// to host networking whatever `network.mode` says — emitted -p flags plus the DNAT
	// sysctl the host namespace refuses, and could not start at all. Both ends moved
	// together on purpose. On Apple Container the applied mode is bridge however the key
	// is set, so an unhonored `network.mode: "host"` no longer takes the ports with it,
	// here or in the argv.
	publishPorts, forwardHostPorts := briefingReadablePortsFor(appliedNet, cfg, cfgMap(cfg, "providers"), o.Getenv)

	// Blocked-tools → jailcontent.BlockedTool records.
	blocked := blockedToolRecords(config.NormalizeBlockedToolsWith(cfgMap(cfg, "security"),
		packload.BlockedTools(staged.packs)))

	var persistence *jailcontent.PersistenceMap
	if facts != nil && facts.Persistence != nil {
		persistence = facts.Persistence
	} else {
		persistence = persistenceMapForSources(rt, cfg, staged.packs, o.Workspace, o.Sealed, persistenceSources{home: o.homeDir()}, cname)
	}

	// The context mounts this launch BINDS — config elements with their mode, and every pack
	// `mount` grant with its pack — through the SAME decider the argv uses (ctxmounts.go), so
	// an Apple Container skip, a missing source or a backend that binds nothing leaves the
	// agent no /ctx path that does not exist. ctxDir is what $YOLO_CONTEXT_DIR names here.
	ctxDir := paths.ContainerContextDir
	if rt == "macos-user" { // parity: NotApplicable — the context dir's value per backend, not a capability (CX-D4)
		ctxDir = macosuser.StagedCtxRoot(cname, "")
	}
	ctxMounts := o.briefedCtxMounts(rt, ctxDir, cfg, staged.packs)

	// ACTIVE loopholes (name, description) — census site 1, through the converged set.
	//
	// GATED ON THE BACKEND, because `Honored()` has no backend term. It answers "is this
	// loophole enabled, supported here, and allowed to run host code" — all true on a
	// backend that then starts none of them. Apple Container returns from startLoopholes
	// before any host service starts, so there the unfiltered list renders a section headed
	// "host capabilities wired into this jail" describing daemons that do not exist.
	//
	// macos-user was the second such backend until 2026-09-17 and is no longer one: it now
	// routes through startLoopholesDisclosed and starts every admitted loophole, so the
	// section is TRUE there and this gate correctly stops filtering it. The gate needed no
	// edit for that — it asks the backend, and the backend's answer changed — which is the
	// property to preserve if a third backend ever joins or leaves.
	//
	// That is the exact failure briefingLoopholes was already fixed once to prevent —
	// its own comment records switching from Enabled() to Active() so an enabled-but-
	// inactive loophole would stop being advertised. The backend is the third term that
	// census never got. An agent reading a false capability list does not merely lack a
	// feature; it plans around one it does not have.
	var loops []jailcontent.Loophole
	if backendInertReason(rt) == "" {
		loops = briefingLoopholes(loopholes.LaunchBlock(cfg), o.loopholeGrantStandings(rt, cfg))
		availableSwitches := mechanicsLoopholeSwitches(loopholes.LaunchBlock(cfg), staged.packs)
		for i := range loops {
			loops[i].SwitchAvailable = availableSwitches[loops[i].Name]
			if snap := o.launchInputAllowlists[loops[i].Name]; snap != nil && snap.Enforced {
				settings := loopholes.SettingsFromConfig(loopholes.LaunchBlock(cfg), loops[i].Name)
				var unnarrowed bool
				if settings != nil {
					if v, ok := settings.Get("unnarrowed"); ok {
						unnarrowed, _ = v.(bool)
					}
				}
				if !unnarrowed {
					loops[i].Desc += " An access-denied answer naming a session policy means the model is outside this jail's allowed set (run `yolo check` on the host to inspect the list; the user changes it on the host)."
				}
			}
		}
	}

	// Pack staging (C3) already ran, ABOVE the backend dispatch, and its ordering
	// relative to skills is still load-bearing in the same way: stagePacks sets
	// jailcontent.SetPackSkillDirs as a side effect and PrepareSkills consumes it below.
	loadedPacks, packBriefings := staged.packs, staged.briefings

	// PACK-DECLARED skills destinations. A pack mount whose source is "skills" says
	// "put my skills tree here"; core builds a staging dir per pack and mounts it there.
	jailcontent.SetPackSkillTargets(packSkillTargets(loadedPacks))

	// The user's `lsp_servers` table, for the one plugin yolo renders from it — option D of
	// docs/reference/mcp-configuration.md#oq-lsp1. Injected rather than read inside jailcontent for the
	// same reason the two setters above are: that package is called from here and does not read
	// config itself. None under the seal (seal.go): a build runs no agent.
	var lspServers *jsonx.OrderedMap
	if !o.Sealed {
		lspServers = cfgMap(cfg, "lsp_servers")
	}
	jailcontent.SetLSPServers(lspServers)

	// Resource limits the backend actually IMPOSES (sorted-key rendering handled inside
	// BriefingContent) — the same list assembleRunCmd turns into flags. Read straight
	// from the `resources` map, this told an Apple Container jail its pids_limit was
	// kernel-enforced when that flag is never passed there, and told it nothing at all
	// about the memory and cpu caps the backend applies by default.
	resources := briefedResourceLimits(rt, config.Resources(cfg))

	// The one-time handoff: a fresh .yolo/handover.md pointer the host agent filed for
	// this transition, surfaced via the briefing and then consumed so it never resurfaces
	// as a stale task. READ here, CONSUMED below — the two are deliberately split around
	// the write loop, because consuming a handoff that was never written anywhere burns
	// it for good. A jail with no briefing destination (no packs — run.go's
	// warnIfNoPacks) writes zero briefings, and an unconditional consume ate the pointer
	// on exactly the launch that could not deliver it.
	inputsSp.End()
	handoffRead := o.Perf.Span("launch.handoff_read")
	handoff := readHandoff(o.Workspace)
	handoffRead.End()

	in := jailcontent.BriefingInput{
		Workspace:          o.Workspace,
		BlockedTools:       blocked,
		ContextMounts:      ctxMounts,
		ContextDir:         ctxDir,
		NetMode:            netMode,
		AppliedNetMode:     appliedNet,
		PublishPorts:       publishPorts,
		ForwardHostPorts:   forwardHostPorts,
		Loopholes:          loops,
		Resources:          resources,
		IOPriority:         ioPriorityForBriefing(io),
		ProvisioningFailed: jailcontent.ReadProvisioningFailed(o.Workspace),
		ShippedSkillPrefix: config.ShippedSkillPrefix(),
		Setup:              o.Setup,
		SetupDescription:   setup.LaunchDescription(o.Setup, appliedNet),
		// THE MECHANISM, which is the second axis of the header and was a boolean until
		// OQ-DP2 (docs/reference/declaration-parity.md §2.3). `rt` rather than the config,
		// for the same reason the network, resource and mount fields above are: this
		// describes what the launch APPLIES. The header derives both answers from it —
		// whether there is a container at all, and which primitives are actually
		// enforcing the boundary — where `NoContainer: rt == "macos-user"` could only
		// carry the first, so a Seatbelt sandbox was handed the container's own vector.
		Mechanism: rt,
		// The agent's home, which the briefing cannot derive: internal/jailcontent cannot
		// import internal/macosuser without routing through internal/entrypoint, whose
		// tests import jailcontent back. Empty for every container backend, which renders
		// /home/agent exactly as before.
		Home: o.nativeHomeFor(rt),
		// The platform this launch runs ON, for the one answer the mechanism does not
		// carry: the Seatbelt-vs-Landlock spelling of a `guest` notch whose mechanism names
		// no backend (jailcontent.ConfinementProfile). A guest LAUNCH always names one —
		// macos-user on macOS, and a Linux guest is refused (env-manager plan EMP-D1,
		// EMP-D3) — so this is the fallback `yolo describe` also needs, which passes
		// paths.IsMacOS; this path takes the injectable seam so the briefing stays
		// deterministic in tests.
		IsMacOS: o.IsMacOS,
		// THE STANDING CONSTRAINTS OF THIS BACKEND, in the agent's voice. Unset for the
		// whole life of the field (DP-B21): backendLimits had no production call site, so
		// the "What this environment does NOT do for you" section never rendered once —
		// while the no-refusal carve-out of run.noteMacosUserHostByteGaps (since deleted) said
		// in as many words that it "is only defensible while the deficiency is SAID — here,
		// and in the agent's own briefing (backendLimits)". Half of a shipped ruling's stated
		// precondition did not execute. The port remaps come from the plan the macos-user arm
		// relays (macosUserPortPlan), which reads the same config and resolved mode.
		BackendLimits: append(backendLimits(rt, staged.packs, cfg, o.macosUserPortPlan(rt, cfg).relays),
			append(o.macosUserTmpLimit(rt), o.rootfulPodmanLimit(rt)...)...),
		Handoff: handoff,
		// An attach that went ahead under the attach-skew acknowledgment, and only that: what the
		// jail could not take, for the session this attach starts (SK-D15). Nil otherwise.
		AttachSkew: o.attachSkewNotice,
		// The predicate that emits the nix daemon + store mounts (assemble.go, a
		// container-only path), so the briefing's "your nix links are not GC roots" line
		// appears exactly where the jail's nix reaches the host daemon from another mount
		// namespace (docs/reference/in-jail-nix-roots.md). A native backend mounts nothing and
		// shares the host's paths, so its roots are real whatever the predicate says.
		HostNix:         !slices.Contains(paths.NativeRuntimes, rt) && o.hostNixMounted(rt), // parity: NotApplicable — a native backend shares the host's paths, so its nix roots are real
		SharedGoCache:   !slices.Contains(paths.NativeRuntimes, rt) || hasGoBinary(),        // parity: Honored — the same Go cache rule applies on native backends when Go is available
		LivePackUpgrade: (rt == "podman" || rt == "macos-user") && !o.Sealed,                // parity: HonoredBy — matches mechanicsfacts.go LivePackUpgrade
		// THE PERSISTENCE MAP, from the definitions the mount argv reads and the same
		// selected packs and config it is assembled from (persistencemap.go). It renders
		// the storage-classes section and the Home line that points at it
		// (docs/reference/jail-home.md#the-storage-class-briefing-section). Nil on macos-user.
		Persistence: persistence,
		// THE DURABLE DIR the section leads with (durabledir.go): the one this fresh launch
		// made, or the one the running jail was started with on an attach, or why there is
		// none. The same value the backend exports as $YOLO_DURABLE_DIR, so the briefing
		// never names a path the variable does not hold.
		Durable: o.durable,
	}
	// THE CONFIG FILE THE AGENT IS TOLD TO EDIT is the one the loader reads
	// (config.ResolveWorkspaceConfigPath): `yolo-jail.json` in a workspace that keeps that file,
	// where naming `yolo-jail.jsonc` sent the agent to create a file read in its place.
	_, in.ConfigName = config.ResolveWorkspaceConfigPath(o.Workspace, config.WorkspaceConfigName)
	// And whether it can edit that file at all: `workspace_readonly` locks it, and a briefing that
	// says "edit it" sends the agent into a read-only file system error.
	in.ConfigLocked = o.workspaceConfigLocked(cfg, rt)
	// Under the seal (seal.go, FP-D23) the briefing describes only what crosses, and carries none
	// of the user's own text: it is staged where the build reads it.
	extra := cfgStr(cfg, "agents_md_extra")
	// The replacement text of repo_instructions joins the user block as one titled section, the way
	// agents_md_extra does, so it lands in every destination a selected pack declares. Resolved once
	// above the dispatch (applyRepoInstructions); nothing under the seal, which carries no user text.
	if o.attachEffective != nil {
		extra = o.attachEffective.briefingExtra()
	} else if !o.Sealed {
		extra = o.repoInstr.WithExtra(extra)
	}
	withholdWorkspaceInputs := preserveLegacyMechanics && o.attachEffective == nil
	if withholdWorkspaceInputs {
		extra = ""
	}
	if o.Sealed {
		in, extra = sealedBriefingInput(in), ""
	}
	hadAppliedFacts := facts != nil && facts.Briefing.Mechanism != ""
	// THE TOOL-SKILLS LAYER (docs/reference/mise-tool-skills.md slice 4), the lowest skills layer. It
	// is read FRESH on every call, launch and attach alike, and never from an attach's applied
	// snapshot: the jail writes the snapshot after the launch's composition ran, and the next
	// attach is what delivers it. Its report (wsSkills.ToolSkills) is said below (noteToolSkills).
	toolSkills := o.toolSkillsLayerInput()
	workspaceSkills := (*jailcontent.WorkspaceSkills)(nil)
	if !withholdWorkspaceInputs {
		workspaceSkills = o.workspaceSkillsFor(cfg, rt, loadedPacks)
	}
	extra, workspaceSkills = appliedWorkspaceMechanics(facts, extra, workspaceSkills, o.attachEffective != nil)
	if facts != nil && !hadAppliedFacts {
		facts.AppliedAgentsMDExtra = extra
		facts.AppliedWorkspaceSkills = workspaceSkills
	}
	workspaceSkills = cloneWorkspaceSkills(workspaceSkills)
	importProjectionCleanup := o.projectSkillImports(cfg, &workspaceSkills)
	defer importProjectionCleanup()
	if hadAppliedFacts {
		// An authenticated attach snapshot is the running jail's effective briefing state;
		// current workspace edits are not applied merely by attaching.
		applied := facts.Briefing
		applied.Handoff = handoff
		applied.AttachSkew = in.AttachSkew
		applied.IOPriority = in.IOPriority
		applied.ProvisioningFailed = in.ProvisioningFailed
		if o.attachEffective != nil {
			// cfg is the effective config, so the fields a live apply can change come from it
			// (ZRL-D12); the context mounts are the live-mount record's already, and every other
			// field is the launch's.
			applied.BlockedTools = in.BlockedTools
			applied.Resources = in.Resources
			applied.Loopholes = in.Loopholes
			_, applied.ForwardHostPorts = briefingReadablePortsFor(applied.AppliedNetMode, cfg, cfgMap(cfg, "providers"), o.Getenv)
		}
		in = applied
	} else if !o.Sealed {
		in.CaptureBuilds = o.launchCaptureBuildStatuses()
	}
	if !o.Sealed {
		_ = jailcontent.WriteCaptureBuilds(o.Workspace, in.CaptureBuilds)
	}
	// Stage built-in guidance from the exact fact sheet decided by this launch/attach. Legacy
	// callers without a sheet retain the embedded compatibility output.
	var staging string
	var wsSkills *jailcontent.WorkspaceSkillsReport
	// THE CORE NEVER POINTS AT A TOPIC FILE THIS ENTRY DID NOT WRITE
	// (docs/reference/agent-briefings.md#the-inline-fallback). The topics are rendered from the fact sheet into the jail-mechanics
	// skill, so a caller with no sheet (a legacy attach), or a render that failed and left the
	// prior skill tree in place, gets them inline in the briefing instead.
	topicsStaged := false
	if facts != nil {
		facts.Switches = mechanicsSwitchFacts(in.Loopholes)
		if len(facts.Switches) > 0 {
			for i := range facts.Timing {
				if facts.Timing[i].Key == "loopholes" {
					row, err := changetiming.Classify("loopholes", changetiming.Context{
						Backend: facts.Timing[i].Backend, HostSwitch: true,
					})
					if err == nil {
						facts.Timing[i] = row
					}
				}
			}
		}
		facts.Briefing = in
		if !hadAppliedFacts {
			if in.Durable != nil && in.Durable.Path != "" {
				delivery := "workspace bind through /workspace"
				if rt == "macos-user" { // parity: NotApplicable — a native workspace filesystem has no workspace bind to map
					delivery = "native workspace filesystem"
				}
				lifetime := in.Durable.Caveat
				if lifetime == "" {
					lifetime = "per workspace"
				}
				facts.Paths = append(facts.Paths, jailcontent.PathFact{Path: in.Durable.Path,
					HostSource: filepath.Join(o.Workspace, ".yolo", "durable"), Mode: "read-write",
					Lifetime: lifetime, Delivery: delivery, Origin: "durable workspace directory"})
			}
			for _, mount := range in.ContextMounts {
				mode, delivery := "read-only", "read-only host bind"
				if mount.ReadWrite {
					mode = "read-write"
				}
				if mount.Copied {
					delivery = "copied at launch"
				} else if rt == "macos-user" { // parity: HonoredBy — native context links read the same host source without a copy
					delivery = "native context link"
				}
				facts.Paths = append(facts.Paths, jailcontent.PathFact{Path: mount.Path, HostSource: mount.Host,
					Mode: mode, Lifetime: "host filesystem", Delivery: delivery, Origin: mount.Pack})
			}
			pathHome := jailHome
			if rt == "macos-user" { // parity: HonoredBy — native home paths use the selected account's launch home
				pathHome = macosuser.LaunchHomes(o.MacosUserMode, o.homeDir(), o.macosUserHostHome()).Home
			}
			for _, target := range packSkillTargets(loadedPacks) {
				path := filepath.Join(paths.AgentsDir(), cname, target.Staging)
				dest := filepath.Join(pathHome, target.Dest)
				facts.WorkspaceProjectDirs = append(facts.WorkspaceProjectDirs, target.ProjectDirs...)
				already := false
				for _, fact := range facts.Paths {
					if fact.Path == dest {
						already = true
						break
					}
				}
				if !already {
					facts.Paths = append(facts.Paths, jailcontent.PathFact{Path: dest, HostSource: path,
						Mode: "read-only", Lifetime: "per workspace", Delivery: facts.SkillsDelivery, Origin: "pack skills staging"})
				}
			}
			for _, dest := range briefingDestinations(loadedPacks) {
				facts.Paths = append(facts.Paths, jailcontent.PathFact{
					Path:       filepath.Join(pathHome, dest.Into),
					HostSource: filepath.Join(paths.AgentsDir(), cname, briefingStagingName(dest.Into)),
					Mode:       "read-only", Lifetime: "per workspace", Delivery: facts.SkillsDelivery, Origin: "pack briefing staging",
				})
			}
			if facts.AppliedWorkspaceSkills != nil {
				facts.WorkspaceProjectDirs = append(facts.WorkspaceProjectDirs, facts.AppliedWorkspaceSkills.Dirs...)
			}
		}
		if facts.WorkspacePath == "" {
			facts.WorkspacePath = o.Workspace
		}
		if facts.ConfigPath == "" {
			facts.ConfigPath, _ = config.ResolveWorkspaceConfigPath(o.Workspace, config.WorkspaceConfigName)
		}
		if facts.HostWorkspace == "" {
			facts.HostWorkspace = o.Workspace
		}
		var err error
		renderSp := o.Perf.Span("launch.refresh_jail_briefings.render_builtins")
		_, err = jailcontent.RenderBuiltinSkills(*facts)
		renderSp.End()
		if err != nil {
			// A guidance-template failure must not refuse a usable jail or partially replace
			// its prior skill tree. The briefing still stages, and the warning names recovery.
			o.pr(o.Stderr).printf("[yellow]Warning: generated guidance could not be rendered: %s; the prior skills remain in place. Fix the guidance source, then run `yolo` again.[/yellow]", err.Error())
			staging = filepath.Join(paths.AgentsDir(), cname)
		} else {
			skillsSp := o.Perf.Span("launch.refresh_jail_briefings.prepare_skills")
			staging, wsSkills, err = jailcontent.PrepareSkillsWithToolSkills(cname, workspaceSkills, facts, toolSkills)
			skillsSp.End()
			if err != nil {
				return "", err
			}
			topicsStaged = true
		}
	} else {
		var err error
		skillsSp := o.Perf.Span("launch.refresh_jail_briefings.prepare_skills")
		if preserveLegacyMechanics {
			if withholdWorkspaceInputs {
				workspaceSkills = nil
			}
			staging, wsSkills, err = jailcontent.PrepareSkillsWithLegacyMechanicsAndToolSkills(cname, workspaceSkills, toolSkills)
		} else {
			staging, wsSkills, err = jailcontent.PrepareSkillsWithToolSkills(cname, workspaceSkills, nil, toolSkills)
		}
		skillsSp.End()
		if err != nil {
			return "", err
		}
	}
	o.noteWorkspaceSkills(wsSkills)
	if wsSkills != nil {
		o.noteToolSkills(wsSkills.ToolSkills)
	}
	// Attach refreshes content, but never recomposes the running owner's facts.
	if o.launchInputMCP.Proven && o.launchInputMCP.SignIn == nil {
		o.freezeDeliveredMCPSignIn(staging, loadedPacks, wsSkills)
	}
	in.InlineTopics = !topicsStaged
	// Each destination's core names its own agent's jail-mechanics SKILL.md (BD-D6): the skills
	// destination the same identity declared. A destination with none gets the sentence alone.
	mechanicsPaths := map[string]string{}
	for _, target := range packSkillTargets(loadedPacks) {
		if _, seen := mechanicsPaths[target.Agent]; target.Agent != "" && !seen {
			mechanicsPaths[target.Agent] = jailcontent.MechanicsSkillPath(target.Dest, in.ShippedSkillPrefix)
		}
	}
	briefingBodies := map[string]string{}
	briefingBodyFor := func(agent string) string {
		mechPath := mechanicsPaths[agent]
		if body, ok := briefingBodies[mechPath]; ok {
			return body
		}
		destIn := in
		destIn.MechanicsSkillPath = mechPath
		body := jailcontent.BriefingContent(destIn)
		briefingBodies[mechPath] = body
		return body
	}

	// Write one briefing per PACK-DECLARED briefing DESTINATION. The pack says where its
	// prose goes; core composes that destination's content and writes it to the matching
	// staging file, and (for a pack whose origin permits it) prepends the user's own host
	// briefing first, so a personal AGENTS.md still outranks anything a pack ships.
	//
	// This is the loop that used to iterate selected agents, which is why a zero-agent
	// jail wrote NO briefing at all. It now follows declarations, so a pack always gets
	// its briefing whether or not anything calls it an agent.
	//
	// AND IT IS NOW DESTINATION-FIRST, which is the jail half of docs/reference/agent-briefings.md#where-each-notch-narrows.
	// Composition used to happen ABOVE this loop — one body, folded once, written to every
	// destination — so the loop was per (pack, contribution) with a per-PACK staging name and
	// every file held identical bytes. That is what made scoping impossible: a pack whose
	// rules apply to one agent had to broadcast them to all of them or drop them. Composing
	// INSIDE the loop, with the destination's own declared identity as the input, is the whole
	// mechanism — and it lifts the one-prose-per-pack limit packload.BriefingProse recorded
	// for free, because the composition input is now a list of contributions rather than one
	// text per pack.
	briefingsSp := o.Perf.Span("launch.refresh_jail_briefings.write_briefings")
	home := homeDir()
	// The destinations `yolo host apply` composed itself, which must NOT be prepended: they
	// already hold every pack's prose, and this loop is about to compose the same packs again.
	// See entrypoint.GeneratedHostBriefings — the briefing half of S3.
	generated := entrypoint.GeneratedHostBriefings(home)
	// And, in a jail, every destination: there each one is a read-only bind of the OUTER
	// launch's staged briefing, which that record cannot know about (mayPrependHostBriefing).
	dests := briefingDestinations(loadedPacks)
	selSetup, _ := o.selectedSetup()
	expectedStamp := jailcontent.BriefingStamp{
		Setup:       selSetup.Name,
		Confinement: render.KindForSetup(selSetup.Kind()).String(),
		Workspace:   o.Workspace,
	}
	var stampPtr *jailcontent.BriefingStamp
	if expectedStamp.Setup != "" {
		stampPtr = &expectedStamp
	}
	provenance := config.BriefingProvenance(cfg)
	if live == nil {
		live = o.attachLive
	}
	var eval *briefingEval
	if live != nil {
		var warnings []string
		var err error
		eval, warnings, err = newBriefingEval(loadedPacks, live)
		if err != nil {
			briefingsSp.End()
			return "", err
		}
		defer eval.close()
		for _, w := range warnings {
			o.pr(o.Stderr).print(w)
		}
	}
	// Compose EVERY destination and verify its stamp before any file is written (computed
	// producers can fail, and a failure must publish nothing).
	var pending []pendingBriefing
	// The gate's record from the last complete publish (briefinggate.go). It is read once and only
	// validated per destination, so a damaged or absent record is a rebuild of that destination.
	priorGate := readBriefingGate(staging)
	gateEntries := map[string]briefingGateEntry{}
	for _, d := range dests {
		// `d.Agent` is the identity this destination declared for itself,
		// and prose that named an audience reaches it only if that audience names this
		// identity. Each pack's section is labelled with its name only when the user's
		// `briefing_provenance` asks for it — unlabelled by default, because the label made
		// agents treat the user's every-repository rules as foreign (config.BriefingProvenance).
		//
		// TWO BLOCKS, THE USER'S FIRST (docs/reference/agent-briefings.md#what-a-composed-briefing-contains, BD-D11): the host file,
		// agents_md_extra and every non-shipped pack's prose, a `---`, then yolo's body and the
		// shipped packs' pointers. ComposeBriefingFile is the one composer, the host notch's too.
		var hostFile string
		// Not under the seal (seal.go): a fork build reads no file of the host's home.
		if hostOverlay := briefingHostOverlay(d.After); hostOverlay != "" && !o.Sealed {
			if src := filepath.Join(home, hostOverlay); mayPrependHostBriefing(src, home, dests, generated) {
				hostFile = o.readHostBriefing(src, hostOverlay, d.Into)
			}
		}
		destPacks := packBriefings
		if eval != nil {
			var err error
			destPacks, err = eval.packBriefingsFor(loadedPacks, d.Agent)
			if err != nil {
				briefingsSp.End()
				return "", err
			}
		}
		stagingPath := filepath.Join(staging, briefingStagingName(d.Into))
		destIn := in
		destIn.MechanicsSkillPath = mechanicsPaths[d.Agent]
		parts := jailcontent.BriefingParts{
			HostFile:   hostFile,
			Extra:      extra,
			Sections:   jailcontent.PackBriefingSections(destPacks, d.Agent),
			Provenance: provenance,
			Stamp:      stampPtr,
		}
		// The gate: an unchanged destination reuses its staged bytes and skips the composer. The
		// producers, host file and config above were still read, so only the composition is skipped.
		name := briefingStagingName(d.Into)
		digest, gated := briefingGateDigest(destIn, parts, d, stagingPath)
		var content string
		if gated {
			if reused, ok := reusableBriefing(priorGate, name, digest, stagingPath); ok {
				content = reused
			} else {
				content = composeBriefingFileSeam(withBase(parts, briefingBodyFor(d.Agent)))
			}
			gateEntries[name] = briefingGateEntry{Digest: digest, Content: briefingContentHash(content)}
		} else {
			content = composeBriefingFileSeam(withBase(parts, briefingBodyFor(d.Agent)))
		}
		// Verify the composed briefing carries the expected stamp for this launch (US-D6), in memory.
		if stampPtr != nil {
			if verr := jailcontent.VerifyBriefingStamp(content, expectedStamp); verr != nil {
				briefingsSp.End()
				return "", fmt.Errorf("briefing %s: %w", stagingPath, verr)
			}
		}
		pending = append(pending, pendingBriefing{d: d, path: stagingPath, content: content, packs: destPacks})
	}
	briefingsWritten := len(pending)
	briefingsChanged, perr := o.publishJailBriefingBatch(pending)
	if perr != nil {
		briefingsSp.End()
		return "", perr
	}
	// Recorded after the batch published, by rename. A failed write costs one recomposition on the
	// next entry and fails nothing here.
	_ = writeBriefingGate(staging, priorGate, gateEntries)
	// changed=false is an attach whose briefings already held these bytes: no file was rewritten.
	briefingsSp.EndWith(
		perf.Attr{Key: "changed", Value: strconv.FormatBool(briefingsChanged > 0)},
		perf.Attr{Key: "noop", Value: strconv.FormatBool(briefingsChanged == 0)})

	// Delivered, so consume: the handoff reached at least one briefing this launch and
	// must not resurface as a stale task. With zero briefings written the pointer stays
	// fresh for the launch that can actually carry it.
	if handoff != "" && briefingsWritten > 0 {
		o.noteHandoffConsumed()
	}
	// `rt` reaches four fields now — loopholes, network, resources, mounts — where it was
	// `_ = rt` for as long as this function took the runtime and ignored it, composing
	// every field straight from cfg and so describing what was CONFIGURED rather than
	// what was APPLIED (docs/reference/backend-parity.md#applied-state-briefings).
	//
	// WHAT IS LEFT, stated so the next reader does not have to re-derive it:
	//
	//   - The bridge paragraph's own claims — the `host.containers.internal` hop and
	//     `$YOLO_HOST_LOOPBACK` — are podman's shape and are rendered for Apple Container
	//     too. Whether an AC container reaches a host loopback listener AT ALL was OQ-BP-4;
	//     a Mac settled it on 2026-09-16 and the answer is NO, in both directions and for
	//     published ports as well (docs/plans/setup-support-gaps.md §5.1 rows 6-7), so this
	//     paragraph is still rendered to a jail for which it is false. Nothing here can see
	//     that (AGENTS.md's nested-jail carve-out); the paragraph's own numeric address is
	//     gone, which is a smaller lie rather than none.
	//   - podman's own `--pids-limit 32768` is applied and not briefed, on purpose —
	//     briefedResourceLimits says why.
	//   - macos-user REACHES ALL OF THIS, and the sentence that stood here saying it
	//     reached none of it ("Run() returns before runContainer, so that backend gets no
	//     briefing at all — a delivery gap rather than a false sentence") was true until
	//     the B-0 content fix put this function on that backend's arm of Run, and exactly
	//     inverted afterwards: the briefing was delivered and four of its sections were
	//     false. The four are closed together (declaration-parity.md §11 step 1) — net
	//     mode and both port lists through appliedNetMode, the /ctx list through
	//     briefedCtxMounts, the resource line through briefedResourceLimits, and the
	//     enforcement vector plus the standing-constraints section through Mechanism and
	//     BackendLimits above. What remains open there is the ## Environment block, which
	//     is still written in the container's own vocabulary — `/workspace`,
	//     `/home/agent`, "NixOS-based minimal container" — and is none of those things on
	//     this backend. It has no catalog row yet.
	//   - The startup BANNER keeps its own spelling of the resource rule (resPartsFor in
	//     run.go), so on Apple Container it prints only what the config set while the
	//     backend caps anyway. Same shape, a different surface: that line is the human's,
	//     and it is read once beside a launch rather than planned around by an agent.
	return staging, nil
}

// briefingPortsFor is the two port lists the jail's briefing advertises, in
// (publish, forward) order — network.ports is HOST → JAIL, forward_host_ports is
// JAIL → HOST, and they are returned as separate values because they are separate
// directions with opposite entry orders. A jail used to be told only the second
// one, leaving an agent unable to see which of its own ports were published.
//
// Both are gated on bridge mode, matching the launch: under host networking the
// stacks are shared and assembleRunCmd honors neither key, so advertising them
// would describe forwarding that is not happening.
//
// A FUNCTION rather than six inline lines, for the reason briefingLoopholes gives
// below: the same expression retyped in a test asserts nothing about this file.
// briefingPortsFor is the port pair the briefing describes, and the forward half is the
// MERGED list rather than the config section (OQ-PC2,
// docs/reference/wire-bridge.md#oq-pc2).
//
// A forward a user provider caused is a hole into the host that the user's own config cannot
// be grepped for — so a briefing built from `network.forward_host_ports` alone tells the
// agent a port is closed when the launch has opened it. Merging here rather than at the call
// site is deliberate: this function is what refreshJailBriefings calls, so the merge cannot
// be lost by a caller that forgets it.
//
// netSec may be nil while providers is not — a config with providers and no `network`
// section still forwards, which is why the nil guard moved off the early return.
func briefingReadablePortsFor(netMode string, cfg, providers *jsonx.OrderedMap, getenv func(string) string) (publish, forward []any) {
	if netMode != "bridge" {
		return nil, nil
	}
	specs, _ := readablePublishPortsWithEnv(cfg, getenv)
	return specs, mergeHostForwards(readableForwardPorts(cfg), localProviderForwards(providers))
}

func mechanicsLoopholeSwitches(cfg *jsonx.OrderedMap, packs []*packload.Pack) map[string]bool {
	set := loopholes.NewSelectedSet(cfg, packLoopholeModules(packs), packSupersessions(packs))
	available := make(map[string]bool, len(set.All()))
	for _, lp := range set.All() {
		// Only a config-inline loophole has a switch: a pack's runs whenever its pack is
		// selected (docs/reference/loophole-grants.md §4.1).
		available[lp.Name] = lp.Source == loopholes.SourceConfig
	}
	return available
}

// briefingLoopholes is the loophole list the jail's briefing advertises — census site 1
// (docs/reference/loophole-system.md#selection-and-discovery), read through the converged set.
//
// ACTIVE(), NOT ENABLED(), and that is a bug fix. This filtered on `enabled` alone, so an
// enabled-but-INACTIVE loophole — one whose `requires` is unmet on this host (no `claude` on
// PATH, no PipeWire socket) — was advertised to the agent as a live capability. The briefing
// is instructions the agent ACTS ON: telling it audio is available when the sockets never
// crossed is how an agent comes to debug ALSA instead of reading one line saying the
// loophole is inactive here. Every other consumer of this set already keyed on Active() —
// the container argv (RuntimeArgsFor), the daemon spawn, the broker predicate. The briefing
// was the one surface that did not, which is exactly the kind of divergence the
// seven-surface convergence exists to remove.
//
// HONORED(), which is Active() plus the ORIGIN GATE, and the second half is the same bug fix
// on a second axis (§4.3 G3). An UNAPPROVED fetched pack's loophole is perfectly Active — it
// is enabled, the platform matches, its `requires` are met — and yet nothing of it crosses,
// because the gate withheld it. Advertising it here tells the agent a capability is available
// when the daemon never started and the binds never happened, which is the identical failure
// to the one above with a different cause: the agent goes and debugs host wiring that was
// deliberately refused.
//
// A FUNCTION rather than four inline lines, so the property is testable at the code the
// launch runs: the same expression retyped in a test asserts nothing about this file.
//
// standings (Options.loopholeGrantStandings) give each grant-declaring loophole its Standing line
// (docs/reference/loophole-grants.md §5): one holding nothing in this project says so, with
// the step that grants it.
func briefingLoopholes(loopholesCfg *jsonx.OrderedMap, standings map[string]map[string]config.LoopholeGrantStanding) []jailcontent.Loophole {
	var out []jailcontent.Loophole
	for _, lo := range loopholes.NewHostSet(loopholesCfg).Honored() {
		entry := jailcontent.Loophole{Name: lo.Name, Desc: lo.Description, ClientBin: lo.ClientBin}
		if len(lo.Grants) > 0 {
			entry.Standing = summarizeGrants(lo, standings[lo.Name]).briefingLine(lo)
		}
		out = append(out, entry)
	}
	return out
}

// blockedToolRecords converts NormalizeBlockedTools output (a []any of ordered
// maps) into jailcontent.BlockedTool records.
func blockedToolRecords(blocked []any) []jailcontent.BlockedTool {
	var out []jailcontent.BlockedTool
	for _, b := range blocked {
		m, ok := b.(*jsonx.OrderedMap)
		if !ok {
			continue
		}
		out = append(out, jailcontent.BlockedTool{
			Name:       mapStr(m, "name"),
			Message:    mapStr(m, "message"),
			Suggestion: mapStr(m, "suggestion"),
			// The core's blocked line names the replacement and groups the guards by kind,
			// and says the `rg -r` trap only where the replacement is rg (BD-D7).
			Replacement: mapStr(m, "replacement"),
			Guard:       mapStr(m, "guard"),
			// A block_flags or allow_flags rule refuses some argument forms only.
			Narrowed: hasKey(m, "block_flags") || hasKey(m, "allow_flags"),
		})
	}
	return out
}

// orderedMapToStrAny is GONE: BriefingInput.Resources is fed by briefedResourceLimits
// (backendcaps.go) now, so the briefing states the limits the backend imposes rather than
// re-typing the `resources` block the user wrote.

// prepareWsState prepares the ws_state overlay: create the
// per-workspace overlay dirs + touch the overlay files, sync claude.json, and run the
// old-overlay migrations, each in the layout this launch's backend reads (podman's
// dot-stripped bind sources, or Apple Container's whole-home dotted paths). Returns the
// ws_state path (<workspace>/.yolo/home).
//
// It writes nothing into <state>/home but the two machine-store channels that belong there
// — the Claude login seed and the stranded-credential rescue below. The MOUNTPOINTS this
// used to create in that shared base (writable_home_dirs, pack `files`, skills and briefing
// destinations) are the podman home skeleton's now (buildHomeSkeleton, homeskeleton.go):
// created there, they showed up in every jail on the machine.
//
// EVERY OPERATION HERE IS BENEATH AN os.Root opened on wsState (wsstatebeneath.go), because
// the jail can write every path it touches, and wsState and `.yolo` themselves: a link the
// jail left at one would carry the host's write, or its read, wherever it points. So a linked
// wsState or `.yolo` gets nothing written below it (Run has already refused that launch; this
// is the same check where the writes are), a podman bind source that is a link is replaced by
// a real one and the launch says so, and the migrations and the seed sync never follow one.
// migrateStep runs one move of an older workspace state tree under a phase line: it copies and
// deletes trees whose size the code does not bound, so it can outlast progress.DefaultGrace.
func (o *Options) migrateStep(step func()) {
	o.withPhase("launch.ws_state.migrate", "Moving older workspace state", func() bool {
		step()
		return true
	})
}

func (o *Options) prepareWsState(cfg *jsonx.OrderedMap, loadedPacks []*packload.Pack, rt string, live ...*liveFilesBoot) string {
	wsState := o.homeDir()
	out := o.pr(o.Stderr)
	if linked := linkedWorkspaceState(o.Workspace, wsState); linked != "" {
		out.print("[yellow]Warning: " + (&linkedStateRootError{Path: linked}).Error() +
			"; nothing was prepared in this workspace's jail state[/yellow]")
		return wsState
	}
	// Through the chokepoint rather than a bare MkdirAll of wsState's parent: this is the
	// WIDEST creator of <workspace>/.yolo in the pipeline (the whole home overlay hangs off
	// it), so it is the one that most wants the state dir's own .gitignore and its refusal
	// of a directory that may not be a workspace. Defence in depth — Run's workspace-scope
	// guard has already refused such a workspace long before here — and best-effort in the
	// same way the mkdirs below are: the launch fails on the missing bind source with a
	// message naming the path, which is the failure a human can act on.
	_, _ = paths.EnsureWorkspaceStateDir(o.Workspace)
	ws, err := openStateRoot(wsState)
	if err != nil {
		out.print("[yellow]Warning: " + err.Error() +
			"; nothing was prepared in this workspace's jail state[/yellow]")
		return wsState
	}
	defer ws.Close()

	// THE TWO CONTAINER BACKENDS LAY wsState OUT DIFFERENTLY, and each path here follows the
	// layout this launch's backend reads (the design's OQ-BH12,
	// docs/reference/jail-home.md#the-claudejson-seed). Podman binds
	// wsState's entries one at a time, each named with its leading dot stripped, and a
	// missing bind source kills the container, so all of them are created first. Apple
	// Container binds wsState WHOLE at /home/agent, so there a home path IS its wsState path:
	// the selected packs' dirs are created at their dotted names, and so is `go`, the one core
	// overlay dir whose name has no dot to strip. The rest of podman's bind sources are not
	// created there at all: they are sources of binds that backend never makes, and each one
	// showed up in its jails as a stray undotted entry (~/claude, ~/npm-global, ~/ssh) that
	// nothing in the jail reads.
	//
	// A link in wsState is the jail user's own on Apple Container, where wsState IS the home
	// and the guest resolves every link in it, so there a dir is only created beneath the root
	// and a link is left alone. On podman a link at a bind source is replaced (bindSourceDirBeneath
	// says why), and each replacement is named.
	if rt == "container" { // parity: Honored — the same pack dirs, at the dotted paths Apple Container's whole-home wsState bind reads
		for _, dir := range append([]string{"go"}, packload.WritableDirs(loadedPacks)...) {
			_ = ws.MkdirAll(filepath.FromSlash(dir), 0o755)
		}
	} else {
		printReplacedLinks(out, wsState, preparePodmanBindSources(ws, cfg, loadedPacks))
	}

	// Mountpoints for the PACK-DECLARED `files` trees below writable pack state: they belong
	// in wsState and carry an ownership record so a dropped contribution can retire it. The
	// ones outside every writable dir, and every skills and briefing destination, are the
	// podman skeleton's (packFilesSkeletonEntries, buildHomeSkeleton). preparePackFiles
	// follows the same per-backend layout itself (packFilesWorkspaceRel).
	archivedFiles, retiredFiles := preparePackFilesReporting(loadedPacks, o.patchedTreeDirs(), wsState, rt, live...)
	for _, archived := range archivedFiles {
		o.pr(o.Stderr).printf("[yellow]Archived an unclaimed zero-byte legacy pack-file mountpoint: %s[/yellow]", archived)
	}
	// A path yolo itself delivered and no pack ships any more (the ownership record is the
	// evidence; a path the user changed was left alone), said as every removal is.
	for _, rel := range retiredFiles {
		o.pr(o.Stderr).printf("Removed %s: the pack that delivered it no longer ships it",
			filepath.Join(wsState, rel))
	}

	// No pack dir is seeded from the machine store any more: the Claude login below is the
	// one deliberate channel from <state>/home into a workspace (see storagehelpers.go for
	// what seedAgentDir used to copy, and why it went).

	// One-time LAYOUT MIGRATIONS from a pre-overlay-subdir yolo (flat
	// <wsState>/claude-projects → <wsState>/claude/projects, and the same for copilot's
	// sessions).
	//
	// Gated on whether the pack that owns the dir is LOADED, not on an agent name. The
	// gate matters either way: creating <wsState>/claude/ for a user with no claude pack
	// would leave an empty dir that looks like state, and podman would then bind it into
	// a jail nothing writes.
	//
	// Transitional. Each entry cleans up a layout no yolo has written for some time, and
	// they can all go once no live workspace still carries one.
	//
	// The legacy SOURCES are the same on both backends (the yolo that wrote them had no runtime
	// branch); each TARGET is where this backend's jail reads the path (wsStateHomePath). On
	// Apple Container podman's target, wsState/claude/…, is a stray ~/claude nothing reads.
	if hasWritableDir(loadedPacks, ".claude") {
		syncClaudeJSONSeed(
			filepath.Join(paths.GlobalHome(), ".claude", "claude.json"),
			ws, claudeJSONRelInWsState(rt))
		o.migrateStep(func() { migrateOldOverlay(ws, "claude-projects", ws, wsStateHomeRel(rt, ".claude/projects")) })
		// claude-settings.json → ~/.claude/settings.json (only if new absent).
		_ = copyFileIfMissing(ws, "claude-settings.json", ws, wsStateHomeRel(rt, ".claude/settings.json"))
	}
	if hasWritableDir(loadedPacks, ".copilot") {
		o.migrateStep(func() { migrateOldOverlay(ws, "copilot-sessions", ws, wsStateHomeRel(rt, ".copilot/session-state")) })
	}

	// THE MACHINE-WIDE TIER, RESCUED OUT OF THE PER-WORKSPACE ONE (#39).
	//
	// Apple Container mounted no shared dirs until 2026-08-24, so its /home/agent →
	// wsState bind is where a shared dir's contents actually landed: an AC user's
	// ~/.claude-shared-credentials/.credentials.json is sitting in THIS workspace's
	// state dir. Now that the dir is mounted from GlobalHome, that mount shadows the
	// stranded copy — so without this the fix would read to the user as "the upgrade
	// logged me out", with a perfectly good credential left behind a mount they cannot
	// see.
	//
	// COPY, NEVER MOVE, and only into a file that is missing — migrateOldOverlay's
	// existing contract. That is not caution for its own sake: the Python-era version
	// of this same credential path unlinked the real file before re-linking and
	// destroyed the token on every boot (the symptom that opened #39). Writing new
	// credential-MOVING code here would be re-running the exact experiment that failed.
	// A stranded duplicate costs disk; a deleted credential costs a login yolo cannot
	// perform for you.
	//
	// Ungated by runtime on purpose. The source only exists where the bug put it, so
	// this is a no-op everywhere else (migrateOldOverlay returns on a missing or empty
	// source), and gating on rt would make a repair that is about a DIRECTORY depend on
	// which backend happens to be launching now — the same coupling that caused the bug.
	//
	// Both sides are jail-writable, so neither is followed through a link (rescueSharedDir):
	// the source is this workspace's overlay, and the machine-wide dir is bound read-write
	// into every jail with the pack — following a link at the source would publish a host
	// tree to all of them.
	//
	// The stranded copy lives in the PROJECT's legacy home, which is not always the home this
	// launch binds: while a jail of the project runs the move is deferred (selectHome), and the
	// launch binds the setup's own, empty home meanwhile. The legacy home is still where the copy
	// sits, so it is a source too, read after the bound home and only when it is a different
	// directory. Nothing is moved out of it.
	legacy := paths.LegacyHomeState(o.Workspace)
	var legacyRoot *os.Root
	if filepath.Clean(legacy) != filepath.Clean(wsState) {
		// OpenStateDirRoot never creates the directory and refuses a link, so an absent or
		// linked legacy home is simply not a source.
		if r, err := paths.OpenStateDirRoot(legacy); err == nil {
			legacyRoot = r
			defer legacyRoot.Close()
		}
	}
	for _, dir := range packload.SharedDirs(loadedPacks) {
		dest := filepath.Join(paths.GlobalHome(), dir)
		o.migrateStep(func() {
			rescueSharedDir(ws, filepath.FromSlash(dir), dest)
			if legacyRoot != nil {
				rescueSharedDir(legacyRoot, filepath.FromSlash(dir), dest)
			}
		})
	}
	tagRegeneratableSetupCacheDirs(ws, rt)
	return wsState
}

// preparePodmanBindSources creates, in wsState, the SOURCE of every bind podman nests inside
// a jail's :ro home skeleton from this workspace's overlay: core's overlay dirs, the selected
// packs' writable dirs, `ssh`, the writable_home_dirs backing dirs and the single-file binds.
// Each is spelled the way podmanBaseMounts and assembleRunCmd spell it, the home-relative
// path with its leading dot stripped (`~/.claude` is bound from wsState/claude). They must
// exist before the argv runs: podman refuses to start with a bare
// "statfs …: no such file or directory" when a bind source is missing, which reads as a yolo
// bug rather than a missing directory.
//
// Each is created beneath ws, and a symbolic link at one, or above one, is REPLACED by a real
// directory or file (bindSourceDirBeneath, bindSourceFileBeneath): podman resolves a bind
// source on the host, so a link the jail left at wsState/claude pointing at the host's
// ~/.claude would bind the host's own directory read-write into the next jail. It returns the
// replaced paths, relative to wsState, for the launch to name.
//
// Podman only. Apple Container binds none of them (prepareWsState says what it gets instead).
func preparePodmanBindSources(ws *os.Root, cfg *jsonx.OrderedMap, loadedPacks []*packload.Pack) (replaced []string) {
	dir := func(rel string, perm os.FileMode) {
		r, _ := bindSourceDirBeneath(ws, rel, perm)
		replaced = append(replaced, r...)
	}
	dir("ssh", 0o700)

	// Backing dirs for the PACK-DECLARED writable dirs.
	var overlaySubdirs []string
	for _, dir := range packload.WritableDirs(loadedPacks) {
		overlaySubdirs = append(overlaySubdirs, filepath.FromSlash(strings.TrimPrefix(dir, ".")))
	}
	for _, subdir := range append([]string{
		"npm-global", "local", "go", "yolo-bin", "config",
		filepath.Join("pi", "agent"),
	}, overlaySubdirs...) {
		dir(subdir, 0o755)
	}

	// Writable home dirs (config writable_home_dirs): the BACKING dir under
	// <wsState>/writable-home/<path>, which podman binds over /home/agent/<path>. A missing
	// bind source kills the container. The mountpoint that bind needs inside the :ro home
	// root is the skeleton's (buildHomeSkeleton). The paths are already validated
	// (relative, no '..', no reserved segment), and the root refuses one that escapes anyway.
	for _, rel := range config.WritableHomeDirs(cfg, loadedPacks) {
		dir(filepath.Join(config.WritableHomeBackingSubdir, filepath.FromSlash(rel)), 0o755)
	}

	// The single-file bind sources.
	for _, fname := range []string{
		"bash_history", "yolo-bootstrap.sh", "yolo-venv-precreate.sh",
		"yolo-perf.log", "yolo-socat.log", "yolo-entrypoint.lock",
		"yolo-ca-bundle.crt",
	} {
		if r, _ := bindSourceFileBeneath(ws, fname); r {
			replaced = append(replaced, fname)
		}
	}
	return replaced
}

// claudeJSONRelInWsState is claudeJSONInWsState relative to wsState, for the sync beneath
// wsState's os.Root.
func claudeJSONRelInWsState(rt string) string {
	if rt == "container" { // parity: Honored — the same file, at the path Apple Container's whole-home wsState bind puts it
		return ".claude.json"
	}
	return filepath.Join("claude", "claude.json")
}

// wsStateHomeRel is wsStateHomePath relative to wsState.
func wsStateHomeRel(rt, homeRel string) string {
	if rt == "container" { // parity: Honored — the same home path, at the spelling Apple Container's whole-home wsState bind reads
		return filepath.FromSlash(homeRel)
	}
	return filepath.FromSlash(strings.TrimPrefix(homeRel, "."))
}

// hasWritableDir reports whether any loaded pack declared dir writable.
func hasWritableDir(packs []*packload.Pack, dir string) bool {
	for _, d := range packload.WritableDirs(packs) {
		if d == dir {
			return true
		}
	}
	return false
}

// briefingHostOverlay returns the host-home path a briefing `after` prepends (its
// `after: "host:<path>"`), or "" for none. Replaces the old filename-based
// magic-string dispatch (isBriefingMount) — a briefing is now a kind, not a mount
// whose source happened to be named AGENTS.md/CLAUDE.md.
//
// It takes the `after` STRING rather than the contribution because its caller is now
// destination-first (briefingDest carries the declaring contribution's `after`, since the
// prepend is a property of the destination and not of every pack that briefs there).
func briefingHostOverlay(after string) string {
	if strings.HasPrefix(after, "host:") {
		return strings.TrimPrefix(after, "host:")
	}
	return ""
}

// packSkillTargets turns pack mount declarations into skills staging targets.
//
// It used to also set each target's HostSource to `c.Into` — the DESTINATION — so the jail's
// last skills layer read the host's own ~/.<agent>/skills. That is S3: since `yolo host apply`
// composes those directories, the jail was reading yolo's generated output back in as "the
// user's tree", and the local pack's content therefore arrived twice. The user's own skills
// reach a jail through the local pack, which is an ordinary pack entry appended last.
func packSkillTargets(loadedPacks []*packload.Pack) []jailcontent.SkillTarget {
	var out []jailcontent.SkillTarget
	for _, p := range loadedPacks {
		if p == nil || p.Decl == nil {
			continue
		}
		staging := skillStagingFor(p.Name)
		for _, s := range p.Decl.Slots() {
			if s.EffectiveAccepts() != packdecl.AcceptsSkills || s.Into == "" {
				continue
			}
			out = append(out, jailcontent.SkillTarget{
				Staging: staging(s.Into), Pack: p.Name, Dest: s.Into, Agent: s.Agent,
				ProjectDirs: append([]string(nil), s.ProjectDirs...),
				Reserved:    append([]string(nil), s.Reserved...), ReservedNotes: s.ReservedNotes,
			})
		}
		for _, c := range p.Decl.Contributions() {
			if c.Kind != packdecl.KindSkills || c.Agent != "" {
				continue
			}
			// A CONTRIBUTION THAT NAMES NO DESTINATION IS NOT A DESTINATION. An ADDRESSED
			// skills tree (`{"kind":"skills","agents":["claude"]}`) declares who its content
			// is FOR and never where it goes, because where an agent reads is that agent
			// pack's business (docs/reference/agent-briefings.md#ba-p4) — so `Into` is empty by design, and
			// its content reaches real destinations by AUDIENCE MATCHING, not by a mount of
			// its own.
			//
			// Without this guard `Dest` was "", the bind resolved to the home ROOT, and podman
			// refused every such launch with `"/home/agent": duplicate mount destination`.
			// Measured 2026-09-03 and reproduced at 49bb2088, so it shipped with
			// the audience selector's first two build steps on 2026-09-02; an addressed BRIEFING was never
			// affected because only skills mount.
			if c.Into == "" {
				continue
			}
			// ProjectDirs is the destination's SKIP RULE for the workspace layer: where its own
			// agent already reads skills in a workspace (docs/reference/agent-briefings.md, the workspace layer).
			// Reserved is the destination's fence (packs/claude reserves `synced`): the
			// composition withholds that child whichever layer ships it (OQ-NC11).
			out = append(out, jailcontent.SkillTarget{
				Staging: staging(c.Into), Pack: p.Name, Dest: c.Into,
				ProjectDirs: append([]string(nil), c.ProjectDirs...),
				Reserved:    append([]string(nil), c.Reserved...), ReservedNotes: c.ReservedNotes,
			})
		}
	}
	return oneSkillTargetPerDest(out)
}

// skillStagingFor names the staged directory of each destination one pack declares: the pack's
// first destination keeps the per-pack name (jailcontent.SkillStagingName), so a pack with one
// destination stages exactly where it always has, and each further destination gets its own
// directory (jailcontent.SkillTargetStagingName) rather than sharing one.
func skillStagingFor(pack string) func(dest string) string {
	n := 0
	return func(dest string) string {
		n++
		if n == 1 {
			return jailcontent.SkillStagingName(pack)
		}
		return jailcontent.SkillTargetStagingName(pack, dest)
	}
}

// oneSkillTargetPerDest folds the targets that share one destination path into one. Two packs may
// name one `into`, and each would otherwise stage its own directory at that path. The mount keeps
// the first staging directory (assemble.go, seenSkillDest), so every routed skill lands in the
// directory the agent actually reads, and the collision pre-flight sees one destination.
//
// The fold is a merge, not a drop: the declarations are the destination's facts, and a content pack
// listed before the agent pack that owns the path must not hide the agent's identity, its Reserved
// fence, or its ProjectDirs skip rule. The first non-empty Agent wins, and Pack moves to its owner
// because MCP sign-in reads the owner's declarations; Reserved, ProjectDirs and ReservedNotes union.
// The result therefore does not depend on pack order.
func oneSkillTargetPerDest(targets []jailcontent.SkillTarget) []jailcontent.SkillTarget {
	at := map[string]int{}
	out := targets[:0:0]
	for _, t := range targets {
		i, seen := at[t.Dest]
		if !seen {
			at[t.Dest] = len(out)
			t.ProjectDirs = append([]string(nil), t.ProjectDirs...)
			t.Reserved = append([]string(nil), t.Reserved...)
			t.ReservedNotes = maps.Clone(t.ReservedNotes)
			out = append(out, t)
			continue
		}
		m := &out[i]
		if m.Agent == "" && t.Agent != "" {
			m.Agent, m.Pack = t.Agent, t.Pack
		}
		m.ProjectDirs = appendMissing(m.ProjectDirs, t.ProjectDirs)
		m.Reserved = appendMissing(m.Reserved, t.Reserved)
		for child, note := range t.ReservedNotes {
			if _, ok := m.ReservedNotes[child]; ok {
				continue
			}
			if m.ReservedNotes == nil {
				m.ReservedNotes = map[string]string{}
			}
			m.ReservedNotes[child] = note
		}
	}
	return out
}

// appendMissing appends each of add that dst does not already hold, keeping dst's order.
func appendMissing(dst, add []string) []string {
	for _, v := range add {
		if !slices.Contains(dst, v) {
			dst = append(dst, v)
		}
	}
	return dst
}

// handoffPointer is the per-workspace file the host agent files to carry a one-time task
// across the boundary, and handoffConsumed is where it moves once a briefing has carried
// it (docs/reference/host-to-jail-handoff.md).
const (
	handoffPointer  = "handover.md"
	handoffConsumed = handoffPointer + ".consumed"
)

// readHandoff returns the content of <workspace>/.yolo/handover.md, or "" when the host
// filed no handoff for this launch. Reading does not consume — see consumeHandoff.
//
// A pointer that is not a regular file, or one in a linked `.yolo`, is not read
// (readRegularFileIn): `.yolo` is writable from the jail, and this content becomes a section
// of the jail's own briefing, so reading through a link the jail planted there would copy any
// host file it names into the jail.
func readHandoff(workspace string) string {
	data, err := readRegularFileIn(paths.WorkspaceStateDir(workspace), handoffPointer)
	if err != nil {
		return ""
	}
	return string(data)
}

// consumeHandoff renames <workspace>/.yolo/handover.md to handover.md.consumed and
// reports whether it did. This is what makes the carry-in one-time: a present pointer is
// fresh, a consumed one is done, so a later launch surfaces no handoff and the task comes
// from the user. Renaming rather than deleting leaves a visible "already handed off"
// state that a human can undo.
//
// Called from refreshJailBriefings — host-side, deterministic, not agent self-erasure —
// and only AFTER a briefing carrying the handoff was actually written. Consuming ahead of
// the write is the failure that loses a handoff outright: a jail with no briefing
// destination renders the section nowhere and would still have burned the pointer.
//
// The rename is best-effort in the other direction too: if it fails (a read-only .yolo,
// say), the handoff still surfaced this launch and resurfaces on the next one — the
// pre-consumption behavior, which is noisy but never loses the task.
//
// The rename is beneath a root on `.yolo` (paths.OpenStateDirRoot), which refuses a linked
// `.yolo`: the directory is jail-writable, and through a link there the rename moved a host
// directory's own handover.md. A link AT either name is renamed or replaced, never followed.
func consumeHandoff(workspace string) bool {
	r, err := paths.OpenStateDirRoot(paths.WorkspaceStateDir(workspace))
	if err != nil {
		return false
	}
	defer r.Close()
	return r.Rename(handoffPointer, handoffConsumed) == nil
}

// noteHandoffConsumed consumes the pointer and says so on stderr.
//
// The notice is the cheap half of a residual this design cannot close: core has no agent
// concept (AGENTS.md), so it cannot tell `yolo -- claude` from `yolo -- bash`, and a
// briefing written for a shell burns the handoff just as thoroughly as one written for an
// agent. Rather than invent an agent test to guess at intent, the launch that consumes a
// handoff says which file it took and how to put it back — a burn stays recoverable, and
// is visible at the moment it happens instead of being discovered by an agent that never
// got its task.
func (o *Options) noteHandoffConsumed() {
	span := o.Perf.Span("launch.handoff_consume")
	defer span.End()
	if !consumeHandoff(o.Workspace) {
		o.Perf.Note("launch.handoff_consume", "pointer retained (rename did not succeed)")
		return
	}
	o.Perf.Note("launch.handoff_consume", "pointer consumed")
	o.pr(o.Stderr).printf("[dim]Handoff: .yolo/%s surfaced in this jail's briefing and consumed "+
		"(restore with `mv .yolo/%s .yolo/%s`).[/dim]", handoffPointer, handoffConsumed, handoffPointer)
}

// nativeHomeFor is the agent's home directory for a backend that runs no container,
// and "" for one that does — which the briefing reads as the container's /home/agent.
//
// It exists so internal/jailcontent never has to import internal/macosuser: that path
// runs through internal/entrypoint, whose tests import jailcontent, and the cycle it
// would create is only avoided today by accident of which files are test files.
//
// The launch's own HOME (macosuser.LaunchHomes): the workspace's home state in both macos-user
// modes (MMP-D5, MMP-D25), so the briefing never names the account's machine root as the home.
func (o *Options) nativeHomeFor(rt string) string {
	if slices.Contains(paths.NativeRuntimes, rt) {
		return macosuser.LaunchHomes(o.MacosUserMode, o.homeDir(), o.macosUserHostHome()).Home
	}
	return ""
}
