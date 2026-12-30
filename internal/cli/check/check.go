package check

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/image"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
	"github.com/mschulkind-oss/yolo-jail/internal/nixchildren"
	"github.com/mschulkind-oss/yolo-jail/internal/nixdiag"
	"github.com/mschulkind-oss/yolo-jail/internal/outfmt"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/runtime"
	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
	"github.com/mschulkind-oss/yolo-jail/internal/storage"
	"github.com/mschulkind-oss/yolo-jail/internal/termsafe"
	"github.com/mschulkind-oss/yolo-jail/internal/tty"
	"github.com/mschulkind-oss/yolo-jail/internal/version"
)

// Check validates environment, config, and build. Returns the
// process exit code (0 = no failures, 1 = any fail). The whole section sequence
// is driven off the injected seams so it is deterministic.
func Check(opts Options) int {
	selectedTree := &selectedPackTreeOwner{removeAll: opts.packTreeRemoveAll}
	// The signal arm exits the process rather than unwinding Check's defers. Stop nix first, then
	// release this command's selected staging tree and embedded/process-pack leases before exit.
	defer nixchildren.StopOnSignal(func() {
		selectedTree.cleanup()
		packload.ReleaseEmbeddedForExit()
		if opts.signalCleanupProbe != nil {
			opts.signalCleanupProbe()
		}
	})()
	fillDefaults(&opts)
	o := &opts
	// Selected packs are staged for this check. Later sections consume the selected declarations'
	// staged roots, so they stay alive through Check's return and are then removed even on an early
	// exit after sectionPacks. The same owner is closed on a signal before StopOnSignal calls os.Exit.
	o.packTreeOwner = selectedTree
	defer selectedTree.cleanup()
	// Gate color through the one gate (tty.Color): o.Color merely requests it,
	// ANSI must never leak to a pipe/redirect (docs/reference/cli-color.md),
	// and a non-empty NO_COLOR in o.Getenv's environment vetoes it. The
	// injectable IsTTYStdout seam defaults to the shared ioctl probe on
	// os.Stdout; a test buffer or a redirect reports false, so goldens stay
	// Color=false. Mirrors run's gate.
	color := tty.Color(o.Getenv, o.Color, o.IsTTYStdout())
	// In JSON mode the human report is DISCARDED, not reshaped (outfmt.Sink), and
	// color goes with it — there is no terminal to decorate. The sections are
	// unchanged and still run; only where their prose lands changes.
	r := newReporter(outfmt.Sink(o.Stdout, o.Format), color && !outfmt.IsJSON(o.Format))
	r.mode = "full"
	r.scope = "machine+workspace"

	// Ensure global storage — best-effort; check should still run the probes
	// even on a hard fs error, so the error is ignored (it never fails in normal
	// operation).
	if !o.SkipEnsureStorage {
		// Wire the v2 layout migration (audit §B#2: nil left it dead). canReclaim
		// returns false — the fail-safe defer (the full live-jail probe is the run
		// path's concern; declining never harms).
		o.storageErr = storage.EnsureGlobalStorage(func() {
			storage.MigrateStorageLayout(o.inJail(), func() bool { return false }, func(msg string) {
				fmt.Fprintln(o.Stderr, msg)
			})
		})
		// The base-home walk is a SIBLING of the layout migration, not part of it:
		// MigrateStorageLayout early-returns on its own marker and detection is
		// deliberately not marker-gated (design §5.7). It is inside the
		// SkipEnsureStorage gate because that flag's job is "do not touch the host home
		// in tests" and this reads the same tree — read-only, but a real one, and a
		// golden run must not walk the developer's ~/.claude.
		o.noteLegacyBaseHome()
		o.noteUnifiedHomeWaiting()
	}

	workspace := o.Workspace

	r.blank()
	r.sectionHeader("YOLO Jail Check")
	r.blank()

	// Version line (dim).
	// The line carries the build's identity beside the version (version.CheckLine): its stamp
	// and commit, and the binary's own version when YOLO_VERSION overrides it, since two builds
	// with different rules can print one version string. The JSON report keeps the version alone.
	ver, verLine := o.Version, o.Version
	if ver == "" {
		repoRootForVer := ""
		if rr, ok := o.RepoRoot(); ok {
			repoRootForVer = rr.Root
		}
		ver, verLine = version.Get(repoRootForVer), version.CheckLine(repoRootForVer)
	}
	r.version = ver
	r.line(r.style("Version: "+verLine, ansiDim))
	r.blank()

	// --- Workspace Scope ---
	if breach := paths.WorkspaceScopeBreach(workspace); breach != nil {
		r.sectionHeader("Workspace")
		r.fail(
			"there is no valid workspace here: "+breach.What(),
			"yolo check uses the current directory as the workspace (there is no --workspace flag): cd into a project directory and run `yolo check` again",
		)
		r.blank()
		r.setScopeNotReached([]string{"container runtime, nix, global storage, config, packs, and subsequent readiness checks"})
		o.sectionScope(r)
		r.summaryFailOnly()
		return finish(o.Stdout, os.Stderr, o.Format, r, 1)
	}

	// --- Container Runtime ---
	failedBeforeRuntime := r.failed
	detectedRuntime := o.sectionContainerRuntime(r)
	// The Container Runtime section FAILed because nothing answers. Merged Configuration's
	// own runtime resolution then reaches the same cause, and must not grade it again.
	runtimeFailReported := detectedRuntime == "" && r.failed > failedBeforeRuntime
	o.sectionPodmanService(r, detectedRuntime)

	// --- Nix ---
	o.sectionNix(r)

	// --- macOS Platform ---
	if o.IsMacOS {
		o.sectionMacOSPlatform(r, nil) // config not yet loaded; uses workspace
	}

	// --- Global Storage ---
	o.sectionGlobalStorage(r, detectedRuntime)

	// --- Config Files ---
	userConfig, workspaceConfig, src, parseFailed := o.sectionConfigFiles(r, workspace)
	if parseFailed {
		r.setScopeNotReached([]string{"merged configuration, packs, and subsequent readiness checks"})
		o.sectionScope(r)
		r.summaryFailOnly()
		return finish(o.Stdout, os.Stderr, o.Format, r, 1)
	}

	// Merge + flake.nix resolution. The provenance merges beside it, so a refusal below names
	// the file and line its key was written at (config's sources.go).
	merged := mergeScopes(userConfig, workspaceConfig, src, workspace)
	sectionResourceGroups(r, userConfig, workspace, o.resourceGroupIOPaths, o.readFile)
	var repoRoot string
	repoResolution, repoRootOK := o.RepoRoot()
	if repoRootOK {
		repoRoot = repoResolution.Root
		// Name what SELECTED the root, not just the path: `yolo check` is the
		// command a confused user runs, and "which flake would a launch build
		// from, and why that one" is the question the cwd-walk used to answer
		// silently and differently per directory (internal/reporoot).
		via := " (via " + repoResolution.Source.Describe() + ")"
		if o.PathExists(filepath.Join(repoRoot, "flake.nix")) {
			r.okPath("flake.nix found: ", filepath.Join(repoRoot, "flake.nix"), via)
		} else {
			r.warn("flake.nix not found at "+filepath.Join(repoRoot, "flake.nix")+via, flakeMissingNote(repoResolution))
		}
	} else {
		r.fail("yolo cannot find its build files", repoRootFailureFix(repoResolution))
	}

	// --- Merged Configuration ---
	if exit := o.sectionMergedConfig(r, merged, workspace, userConfig, workspaceConfig, src, runtimeFailReported); exit {
		r.setScopeNotReached([]string{"packs and subsequent readiness checks"})
		o.sectionScope(r)
		o.sectionPredictionDivergence(r)
		r.summaryFailWarn()
		return finish(o.Stdout, os.Stderr, o.Format, r, 1)
	}
	// The pack switch: an `allow.<pack>` table naming a pack `packs` does not list (packnudge.go).
	o.sectionPackNudge(r, userConfig, src)

	// Accumulated-fail gate: short-circuit here on ANY failure so far — not just
	// config-validation errors — so a failed repo-root resolution or flake check
	// (above) stops the run BEFORE the Entrypoint Dry-Run and the real `nix
	// build` / orphan-cleanup prompt in the Image section. Without this, check
	// would do destructive-ish work (a surprise nix build) on an unhealthy host
	// (re-audit §C).
	if r.failed > 0 {
		r.setScopeNotReached([]string{"packs and subsequent readiness checks"})
		o.sectionScope(r)
		o.sectionPredictionDivergence(r)
		r.summaryFailWarn()
		return finish(o.Stdout, os.Stderr, o.Format, r, 1)
	}

	// D1: validate pack contributions on the HOST, where erroring is normal and the
	// message can be actionable — before the jail's fatal-generator policy turns the
	// same problem into a refused boot. Offline: never fetches.
	o.sectionPacks(r, merged)
	// S3-D5: diagnose delegated credentials beside S3 mediation only in the full check.
	o.reportAWSCredentialBypass(r, merged)
	// Content addressed to an agent no selected pack provides: skipped, never refused (FS-D6).
	o.sectionPackAudiences(r)
	if r.failed > 0 {
		r.setScopeNotReached([]string{"entrypoint and subsequent readiness checks"})
		o.sectionScope(r)
		r.summaryFailWarn()
		return finish(o.Stdout, os.Stderr, o.Format, r, 1)
	}

	runtimeSel, _ := o.runtimeForCheck(merged)
	isNativeRuntime := inStrSlice(paths.NativeRuntimes, runtimeSel)

	// Cache relocations are provisioned here — after the runtime is known — so
	// that check leaves a fresh host ready for the next run (target dir + the
	// GLOBAL_CACHE mountpoint), because a relocation that cannot be provisioned
	// is a jail podman refuses to start ("statfs …: no such file or directory").
	// Gated on the runtime for the same reason run.go gates it: only podman
	// mounts them, and creating a mountpoint nothing will ever mount over just
	// leaves an empty dir in the cache that reads like lost data.
	// Silent on a load error (the Config Files section above reports a bad user
	// config with far better context) and silent when nothing is configured. The
	// loader's own warnings go to r.configWarn — the GRADED [WARN] path the summary
	// counts, not the ungraded "Warning:" line this used to emit (as-built §1 of
	// docs/reference/stringly-typed-references-principle.md).
	//
	// MEASURED 2026-09-02, and worth knowing before trusting this line: that sink is
	// currently UNREACHABLE from here. Every problem checkCacheRelocations can report
	// through warn — a relative target, a non-string, a ':' in the path, a bad subdir
	// key, a missing target parent — is ALSO a ValidateConfig error, in the same words
	// (both go through checkCacheRelocations; see its doc comment). So sectionMergedConfig
	// has already emitted it as a [FAIL] and the accumulated-fail gate above has already
	// returned. The sink is wired anyway, because the alternative is a call site that
	// discards findings and relies on that coincidence holding: the day a relocation
	// problem exists that validation does not decide — a target that vanished between
	// validation and here is the obvious shape — this is the one place that would see it,
	// and a warning nothing counts is the defect §3 measured.
	if !isNativeRuntime && runtimeSel != "container" {
		if rels, err := config.LoadCacheRelocations(r.configWarn); err == nil && len(rels) > 0 {
			if err := storage.EnsureCacheRelocations(rels); err != nil {
				r.fail(err.Error(), "Fix the path or drop the key from "+paths.UserConfigDisplayPath())
			}
		}
	}

	// --- Entrypoint Dry-Run ---
	o.sectionEntrypointDryRun(r, repoRoot, repoRootOK, workspace, merged)

	// --- macos-user backend readiness (native runtime only) ---
	if isNativeRuntime {
		o.checkMacosUserBackend(r)
		r.blank()
	}

	// --- Declared packages (any notch with no baked image) ---
	// NOT under the macos-user block, and that is the point: the tool closure is a
	// question about the PROVISIONING mechanism, so the gate is `PrimBakedImage` being
	// absent — the predicate `describe` already uses — rather than this host being a Mac
	// (docs/reference/provisioner-sets.md, OQ-NX9). It prints nothing when the notch has an image.
	o.sectionPackageProfile(r, merged, runtimeSel)
	o.sectionSetupPreview(r, merged)

	// --- GPU graphics-driver tree (Linux only) ---
	o.sectionGPUGraphics(r, merged)
	// --- GPU (NVIDIA) ---
	o.sectionGPUNvidia(r, merged)
	// --- GPU (AMD / ROCm) ---
	o.sectionGPUAmd(r, merged)
	// --- KVM ---
	o.sectionKVM(r, merged)

	// --- Image & Containers ---
	builtStorePath, imageBuildSkipped := o.sectionImageBuild(r, merged, repoRoot, repoRootOK, isNativeRuntime)
	o.sectionPackageLibraries(r, merged, repoRoot, isNativeRuntime)
	notLoadedHint := "Run 'yolo' once to build and load the image"
	if imageBuildSkipped {
		notLoadedHint = "This host can't build the image (needs a Linux builder — see the " +
			"steps printed above), or download a prebuilt image once the " +
			"cache is published."
	}

	if !isNativeRuntime && detectedRuntime != "" {
		o.sectionContainerImage(r, detectedRuntime, notLoadedHint, builtStorePath)
		o.sectionRunningJails(r, detectedRuntime)
	}

	// --- Host-side loopholes ---
	r.sectionHeader("Loopholes")
	o.loopholeRuntime = runtimeSel
	if o.loopholeRuntime == "" {
		o.loopholeRuntime = o.configuredRuntimeName(merged)
	}
	o.checkLoopholes(r)
	o.sectionPredictionDivergence(r)
	r.blank()

	// --- Per-jail host-service liveness ---
	if !isNativeRuntime {
		r.sectionHeader("Per-jail host-service liveness")
		o.checkHostServiceLiveness(r)
	}
	r.blank()

	// --- Scope ---
	o.sectionScope(r)

	// --- Durable dir: what accumulates there, which yolo reports and never deletes (OQ-DS2) ---
	o.sectionDurableDir(r, workspace)

	// --- Workspace state: a running jail's `.yolo` moved or deleted under it (SD-D5) ---
	o.sectionStateMoved(r, workspace)

	// --- Disk I/O priority: the disk under the workspace (only when one is declared) ---
	o.sectionIOPriority(r, merged, runtimeSel)
	o.sectionEphemeralTmpfsHint(r, merged, runtimeSel)

	// --- Background CPU priority: read-only status of yolo-jails.slice ---
	o.sectionCPUPriority(r, merged, runtimeSel)

	// --- Loopholes (config-inline daemons) ---
	o.sectionInlineLoopholes(r, merged)

	// --- FHS loader (nix-ld) baseline-drift tripwire (in-jail only) ---
	o.sectionNixLD(r)

	// --- Nix auto-GC (store growth net; storage §2) — detect-and-warn only ---
	o.sectionAutoGC(r)

	// --- Go build cache (GOCACHE): detect-and-warn when oversized ---
	o.sectionGoCache(r)
	o.sectionDuplicateBuilds(r)

	// --- Store maintenance: scheduler, protected overage, recovery failures (read-only) ---
	o.sectionStoreMaintenance(r)

	// --- Host launch wrappers: generated, but is the dir actually on PATH? ---
	o.sectionHostWrappers(r)

	// --- Host shared credentials: opt-in status and packs declaring host_view ---
	o.sectionHostSharedCredentials(r)

	// --- Host agent floor: yolo's own copies of the selected agents, which `yolo host` runs ---
	o.sectionHostFloor(r)

	// --- Host retired surface files: leftover retireIfMatchesRender siblings in the real home ---
	o.sectionHostRetiredFiles(r)

	// --- Agent directories: read-only pack-declared directory maps (host and in-jail) ---
	o.sectionAgentDirectories(r)

	// --- Host launch PATH: what `yolo host` searches, as read from this shell, plus host_path ---
	o.sectionHostLaunchPath(r)

	// --- Updates: the last cached update check (never the network) ---
	o.sectionUpdates(r)

	// --- Summary ---
	r.summaryFinal()

	rc := 0
	if r.failed > 0 {
		rc = 1
	}
	return finish(o.Stdout, os.Stderr, o.Format, r, rc)
}

// sectionContainerRuntime runs the Container Runtime block. Returns the
// detected (live) container runtime, or "".
func (o *Options) sectionContainerRuntime(r *reporter) string {
	r.sectionHeader("Container Runtime")
	detectedRuntime := ""

	// Cheap early read of the runtime of the setup a launch would select (checkSetup), the
	// workspace config loaded loosely: one that does not load is read as none.
	var earlyCfg *jsonx.OrderedMap
	if cfg, err := config.LoadConfig(o.Workspace, false, func(string) {}); err == nil {
		earlyCfg = cfg
	}
	earlyRuntime := o.configuredRuntimeName(earlyCfg)
	if inStrSlice(paths.NativeRuntimes, earlyRuntime) && o.IsMacOS {
		r.ok("Native runtime '" + earlyRuntime + "' — no container runtime needed")
		r.blank()
		return ""
	}

	type probe struct {
		name         string
		versionCmd   []string
		livenessCmd  []string
		livenessHint string
	}
	// The hint for an installed-but-not-connected runtime is the user's to act
	// on. On macOS a not-connected podman almost always means the VM is down, so
	// lead with `podman machine start`; `podman info` is still the way to triage
	// anything else. On Linux podman is daemonless, so a failing liveness probe
	// is a socket/service issue — `podman info` is the whole story.
	podmanHint := "Run 'podman info' to diagnose"
	if o.IsMacOS {
		podmanHint = "Start the VM: podman machine start " +
			"(first time: podman machine init && podman machine start).  " +
			"Otherwise run 'podman info' to diagnose"
	}
	probes := []probe{
		{"podman", []string{"podman", "--version"}, []string{"podman", "info"}, podmanHint},
		{"container", []string{"container", "--version"}, []string{"container", "system", "status"}, "Start with: container system start"},
	}
	// The runtime a setup was NAMED for (explicitRuntimeName): its being offline is a finding of
	// its own, while the OS default's is folded into the [FAIL] below.
	selectedRuntime := o.explicitRuntimeName(earlyCfg)
	if !inStrSlice(paths.SupportedRuntimes, selectedRuntime) {
		selectedRuntime = ""
	}

	// unanswered: the runtime took the probe and did not answer within the budget (PR-D24), so
	// it is reported as not answering, never as one to start.
	type offlineEntry struct {
		rt, version, hint string
		unanswered        bool
	}
	var offline []offlineEntry
	// broken is every runtime found on PATH that would not run, each already a [FAIL] naming the
	// command that shows why. When nothing else works that row is the finding (one cause, one
	// row: HE-D2), so no "not installed" row tells the host to install what it has.
	var broken []string
	for _, p := range probes {
		if _, ok := o.LookPath(p.name); !ok {
			continue
		}
		verRes := o.Exec(p.versionCmd, "", nil, 5*time.Second)
		if !verRes.Ran {
			r.fail(p.name+" is installed, but yolo could not run it", probeNote(p.versionCmd...))
			broken = append(broken, p.name)
			continue
		}
		if verRes.Timeout {
			r.fail(p.name+" is installed, but it did not answer in time", probeNote(p.versionCmd...))
			broken = append(broken, p.name)
			continue
		}
		version := firstLine(strings.TrimSpace(verRes.Stdout))
		if o.asksPodmanGate(p.name) {
			// THE LAUNCH'S PROBE, not one of check's own (podmanready.go): up to a minute for
			// podman to answer — the readiness gate on Linux, the patient one-shot on macOS —
			// and the same refusal a launch prints.
			gate := o.podmanGate()
			switch {
			case gate.Outcome == runtime.PodmanReady:
				r.ok(p.name + ": " + version)
				if detectedRuntime == "" {
					detectedRuntime = p.name
				}
			case gate.EndedOnScratchError():
				// yolo's own scratch file, not podman: the gate's last attempt never ran podman, so
				// the row is the refusal and its fix, with no podman step and no "start it".
				r.fail(p.name+" not checked: "+gate.Refusal(p.name), recheck)
				broken = append(broken, p.name)
			case gate.Outcome == runtime.PodmanNotStarted:
				r.fail(p.name+" is installed, but it is not working. "+gate.Refusal(p.name), probeNote(p.livenessCmd...))
				broken = append(broken, p.name)
			case gate.StillRunning() || (gate.Machine && gate.Outcome == runtime.PodmanInterrupted):
				// Podman took the probe and has not answered within the budget. Not answering
				// is what was seen; "not started" would be a guess, and START it the wrong fix.
				// On macOS the machine is up or coming up, so the next step is to look at it and
				// wait (PR-D24). A budget spent on early exits is podman's answer: default below.
				hint := p.livenessHint
				if gate.Machine {
					hint = runtime.PodmanMachineBusyHint("run `yolo check` again")
				}
				offline = append(offline, offlineEntry{p.name, version, hint + "\n" + gate.Refusal(p.name), true})
			default:
				// The fix first, then podman's own evidence (HE-D2's one row).
				offline = append(offline, offlineEntry{p.name, version, p.livenessHint + "\n" + gate.Refusal(p.name), false})
			}
			continue
		}
		pingRes := o.Exec(p.livenessCmd, "", nil, 10*time.Second)
		if p.name == "container" && !(pingRes.Ran && !pingRes.Timeout && pingRes.RC == 0 && strings.Contains(strings.ToLower(pingRes.Stdout), "running")) && o.appleContainerImageLsAnswers() {
			// Apple Container 1.8.0+ in an Aqua session: status fails while the API answers.
			pingRes = ExecResult{Ran: true, RC: 0, Stdout: "running"}
		}
		if !pingRes.Ran || pingRes.Timeout {
			r.fail(p.name+" is installed, but it did not answer a test command", p.livenessHint+"\n"+recheckLine)
			broken = append(broken, p.name)
			continue
		}
		pingOK := pingRes.RC == 0
		if p.name == "container" && pingOK {
			pingOK = strings.Contains(strings.ToLower(pingRes.Stdout), "running")
		}
		if pingOK {
			r.ok(p.name + ": " + version)
			if detectedRuntime == "" {
				detectedRuntime = p.name
			}
		} else {
			offline = append(offline, offlineEntry{p.name, version, p.livenessHint, false})
		}
	}

	// A per-runtime [WARN] only when some OTHER runtime works: then the offline one is a
	// finding of its own (the one a named setup selected, or a dim aside). When NOTHING works,
	// the [FAIL] below is the finding and names every offline runtime, its version and its
	// start command — so a [WARN] per runtime there was the same cause and the same hint
	// printed twice, a [WARN] and a [FAIL] for one stopped podman (one cause, one row: HE-D2,
	// docs/reference/host-agent-environment.md).
	if detectedRuntime != "" {
		for _, e := range offline {
			state := "not connected"
			if e.unanswered {
				state = "not answering"
			}
			if e.rt == selectedRuntime {
				r.warn(e.rt+": "+e.version+" ("+state+")", e.hint)
			} else {
				r.dim(e.rt + ": " + e.version + " (" + state + ", not selected)")
			}
		}
	}

	if detectedRuntime == "" {
		// One [FAIL] per cause: a runtime that is not started, and one that took the probe and
		// did not answer, have different fixes, so they never share a row (HE-D2).
		var found, starts, silent, waits []string
		for _, e := range offline {
			if e.unanswered {
				silent = append(silent, e.rt+": "+e.version)
				waits = append(waits, e.rt+": "+e.hint)
			} else {
				found = append(found, e.rt+": "+e.version)
				starts = append(starts, e.rt+": "+e.hint)
			}
		}
		if len(found) > 0 {
			r.fail("Container runtime installed but not started ("+strings.Join(found, "; ")+")",
				strings.Join(starts, "\n")+"\nIt's installed — you just need to START it.")
		}
		if len(silent) > 0 {
			r.fail("Container runtime installed but not answering ("+strings.Join(silent, "; ")+")",
				strings.Join(waits, "\n"))
		}
		if len(offline) == 0 && len(broken) == 0 {
			r.fail("No container runtime installed", o.runtimeInstallNote())
		}
	}
	r.blank()
	return detectedRuntime
}

// sectionGlobalStorage runs the Global Storage block.
func (o *Options) sectionGlobalStorage(r *reporter, detectedRuntime string) {
	r.sectionHeader("Global Storage")
	// Check() has already tried to create every config-independent dir (EnsureGlobalStorage),
	// so a missing one is a failed creation and "the first run creates it" would be false: that
	// run fails the same way. Only a run told not to create them can say so.
	missingNote := "Will be created on first run"
	if !o.SkipEnsureStorage {
		missingNote = "yolo could not create it"
		if o.storageErr != nil {
			missingNote += ": " + o.storageErr.Error()
		}
		missingNote += ".\nMake " + paths.GlobalStorage() + " and its parents writable by you, " + recheck
	}
	checkDir := func(name, p string) {
		if o.PathExists(p) {
			r.okPath(name+": ", p, "")
		} else {
			r.warn(name+" directory missing: "+p, missingNote)
		}
	}
	checkDir("Home", paths.GlobalHome())
	o.checkMiseStore(r, detectedRuntime)
	checkDir("Containers", paths.ContainerDir())
	checkDir("Agents", paths.AgentsDir())
	checkDir("Build", paths.BuildDir())
	r.blank()
}

// checkMiseStore reports the selected jail mise store, its mount-identity pin
// status (STR-D2), and any live-container /mise cutover mismatch (STR-D5).
// Read-only: never creates GlobalMise() and never writes mise-store-identity.json.
func (o *Options) checkMiseStore(r *reporter, detectedRuntime string) {
	res, err := storage.ResolveMiseStore(storage.MiseStoreResolveOptions{
		InJail:        o.inJail(),
		Workspace:     o.Workspace,
		Enroll:        false,
		EnsureDefault: false,
		ProbeMount:    o.MiseStoreMountProbe,
	})
	if err != nil {
		r.fail("Mise (jail store): "+err.Error(), "Fix the mise_store setting or run `yolo config unset --user mise_store`")
		return
	}
	if res.External {
		if o.IsMacOS || (detectedRuntime != "" && detectedRuntime != "podman") {
			setupLabel := detectedRuntime
			if o.IsMacOS {
				setupLabel = "macOS"
			}
			r.fail(fmt.Sprintf("Mise (jail store): mise_store (%s) is supported only on Linux rootless Podman (active setup: %s)", res.Path, setupLabel),
				"Run `yolo config unset --user mise_store` to use this setup's default store, or switch to Linux rootless Podman")
			return
		}
		switch res.PinStatus {
		case storage.MiseStorePinPinned:
			r.okPath("Mise (jail store): ", res.Path, " (external, mount identity pinned)")
		case storage.MiseStorePinUnpinned:
			r.okPath("Mise (jail store): ", res.Path, " (external, unpinned — mount identity will be pinned on first host launch)")
		default:
			r.okPath("Mise (jail store): ", res.Path, " (external)")
		}
	} else {
		p := paths.GlobalMise()
		if o.PathExists(p) {
			r.okPath("Mise (jail store): ", p, "")
		} else {
			// Default GlobalMise() is created lazily on first host launch when mise_store is unset.
			r.warn("Mise (jail store) directory missing: "+p, "Will be created on first run")
		}
	}

	// STR-D5: report any running yolo-* container whose /mise mount source differs
	// from the resolved target store.
	if !o.inJail() && !o.IsMacOS && detectedRuntime == "podman" {
		externalOrPinned := res.External || storage.HasMiseStoreIdentityPin()
		if externalOrPinned {
			mismatches, cerr := run.CheckLiveMiseStoreCutover(detectedRuntime, res.Path, true, o.pruneRunFunc())
			if cerr != nil {
				r.warn("Mise (jail store) cutover check could not inspect running jails: "+cerr.Error(),
					"Ensure Podman is reachable before launching a new jail")
			} else if len(mismatches) > 0 {
				var parts []string
				for _, m := range mismatches {
					parts = append(parts, fmt.Sprintf("%s (%s)", m.Container, m.LivePath))
				}
				r.warn(fmt.Sprintf("Mise (jail store) cutover pending: running jail(s) still mount a different /mise store (%s) than configured (%s)",
					strings.Join(parts, ", "), res.Path),
					"Stop those jails (`yolo stop`), complete any manual store transfer, then relaunch")
			}
		}
	}
}

// configSources is where each value of the configs check validates was written (config's
// sources.go): the user scope's, the workspace's, and the merge of the two. A nil
// *configSources, or a nil member, locates nothing.
type configSources struct {
	user, workspace, merged *config.Sources
	userNotices             []string
}

// mergeScopes is the config a launch composes from the user and workspace scopes, with its
// provenance recorded in src.merged: MergeConfigWithSources, which keeps a legacy user
// `enabled: false` on an off-switch loophole off whatever the workspace writes there (null
// included), as the launch's loader does (config's keepUserOffSwitchesOff, LC-D3), and then the
// per-workspace file LAST, as a launch merges it (config/workspacefile.go): without it a
// brokered loophole switched on for this workspace would read as off here, and
// --accept-config-changes would record no repository scope for the launch that asks.
func mergeScopes(userConfig, workspaceConfig *jsonx.OrderedMap, src *configSources, workspace string) *jsonx.OrderedMap {
	if src == nil {
		src = &configSources{}
	}
	merged, mergedSrc := config.MergeConfigWithSources(userConfig, src.user, workspaceConfig, src.workspace)
	merged, mergedSrc = config.WithWorkspaceFile(merged, mergedSrc, workspace)
	merged, mergedSrc = config.ApplyRequiredSourceLocks(merged, mergedSrc, config.RequiredSourceLocksForFile(workspace))
	src.merged = mergedSrc
	return merged
}

// orNone is s, or the zero record for a nil s.
func (s *configSources) orNone() configSources {
	if s == nil {
		return configSources{}
	}
	return *s
}

// workspaceEmptyListResetWarnings warns when a workspace config's explicit `[]` resets a
// non-empty user-scope list, so accidental leftover scaffolding (such as `mounts = []`) is
// surfaced with the workspace file and key.
func workspaceEmptyListResetWarnings(userConfig, workspaceConfig *jsonx.OrderedMap, wsSrc *config.Sources) []string {
	resets := config.WorkspaceEmptyListResets(userConfig, workspaceConfig, wsSrc)
	if len(resets) == 0 {
		return nil
	}
	out := make([]string, 0, len(resets))
	for _, r := range resets {
		out = append(out, "config."+r.Key+": workspace [] resets a non-empty user-scope list (effective value is [])")
	}
	return out
}

// sectionConfigFiles runs the Config Files block. Returns (userConfig,
// workspaceConfig, their provenance, parseFailed). A parse failure sets parseFailed
// so the caller early-exits with the fail-only summary.
func (o *Options) sectionConfigFiles(r *reporter, workspace string) (*jsonx.OrderedMap, *jsonx.OrderedMap, *configSources, bool) {
	return o.sectionConfigFilesWithStrictness(r, workspace, true)
}

func (o *Options) sectionConfigFilesWithStrictness(r *reporter, workspace string, strict bool) (*jsonx.OrderedMap, *jsonx.OrderedMap, *configSources, bool) {
	r.sectionHeader("Config Files")
	// The file the format-aware reader reads (config.toml, else the legacy names), not
	// paths.UserConfigPath, which knows only the legacy names and so reported a TOML user's
	// config as "not found" at a config.jsonc that was never there.
	userPath, _ := config.UserConfigFile()
	failed := false

	// UserScopeConfig carries the includes AND any --user-layer, so `yolo check` validates
	// the same user scope a launch would compose — a flag that changed the launch but not
	// the preflight would leave the agent no way to verify what it just did.
	src := &configSources{}
	// The loader's notices (an include_if_found entry skipped as not found, RC-D67) are what a
	// launch would say; the check says them too, after the line naming the file.
	var userNotices, wsNotices []string
	userNotice := func(msg string) { userNotices = append(userNotices, msg) }
	wsNotice := func(msg string) { wsNotices = append(wsNotices, msg) }
	userConfig, userSrc, err := config.UserScopeConfigForWorkspaceWithSources(workspace, strict, userNotice)
	src.user = userSrc
	if err != nil {
		userConfig = jsonx.NewOrderedMap()
		msg, note := configReadFailure(err, configRecheck(r.mode))
		r.fail(msg, note)
		failed = true
	} else if o.PathExists(userPath) {
		r.okPath("Parsed user config: ", userPath, "")
		o.reportDetachedConfig(r, userPath)
	} else {
		r.okPath("No user config found: ", userPath, "")
	}

	// LoadWorkspaceConfig, NOT LoadJSONCWithIncludes on yolo-jail.jsonc alone —
	// the workspace half of the sentence above it. A launch composes
	// `yolo-jail.jsonc` + `yolo-jail.local.jsonc` (config/load.go's
	// LoadWorkspaceConfig, local wins); check read only the first, so the two
	// disagreed about what the config even IS.
	//
	// Measured 2026-09-08: an unknown key in `yolo-jail.local.jsonc` PASSED
	// `yolo check` and then REFUSED the launch with `config.<key>: unknown key`
	// — and that refusal ends with "Run `yolo check` for a full preflight",
	// pointing the user at the tool that had just cleared it. A preflight that
	// does not read what the launch reads is worse than no preflight, because it
	// is believed.
	//
	// And it names them as the loader resolves them (config.ResolveReadableWorkspaceConfigPath,
	// yolo-jail.toml first): it parsed a `yolo-jail.json`, and later a `yolo-jail.toml`, and then
	// reported no workspace config at all.
	wsPath, _ := config.ResolveReadableWorkspaceConfigPath(workspace, config.WorkspaceConfigName)
	localPath, _ := config.ResolveReadableWorkspaceConfigPath(workspace, config.WorkspaceLocalConfigName)
	workspaceConfig, wsSrc, err := config.LoadWorkspaceConfigWithSources(workspace, strict, wsNotice)
	src.workspace = wsSrc
	if err != nil {
		// It names the file it could not read, an include's name being the agent's to choose (WW-D30).
		workspaceConfig = jsonx.NewOrderedMap()
		msg, note := configReadFailure(err, configRecheck(r.mode))
		r.fail(termsafe.VisibleLines(msg), termsafe.VisibleLines(note))
		failed = true
	} else if o.PathExists(wsPath) || o.PathExists(localPath) {
		// Name every file that was actually read: a local override that silently
		// contributed keys is the thing a reader most needs to see named.
		parsed := []string{}
		if o.PathExists(wsPath) {
			parsed = append(parsed, wsPath)
		}
		if o.PathExists(localPath) {
			parsed = append(parsed, localPath)
		}
		r.ok("Parsed workspace config: " + strings.Join(parsed, " + "))
	} else {
		r.ok("No workspace config found (yolo-jail.toml; a project needs none, and `yolo init` writes one)")
	}
	var loadNotices []string
	if o.SummarizeUserWarnings {
		for _, msg := range userNotices {
			if strings.Contains(msg, "personal.toml") {
				src.userNotices = append(src.userNotices, msg)
			} else {
				loadNotices = append(loadNotices, msg)
			}
		}
		loadNotices = append(loadNotices, wsNotices...)
	} else {
		loadNotices = append(userNotices, wsNotices...)
	}
	for _, msg := range loadNotices {
		note := "Fix what it names, then run `yolo check` again."
		if fact, step, ok := strings.Cut(msg, " To include it: "); ok {
			msg, note = fact, "To include it: "+step
		}
		r.warn(termsafe.VisibleLines(msg), termsafe.VisibleLines(note))
	}
	o.reportWorkspaceFile(r, workspace)
	o.reportImportedFile(r, workspace)
	o.reportWorkspaceConfigLock(r, workspace)
	r.blank()
	return userConfig, workspaceConfig, src, failed
}

// configReadFailure is the FAIL line and note for a config scope that could not be read. A
// config name that is there but cannot be read (RC-D59, docs/reference/config/rulings.md#RC-D59)
// FAILs with the launch's own sentence of fact, and its next step is the note; anything else is
// named in the file it names.
func configReadFailure(err error, again string) (msg, note string) {
	var ce *config.ConfigError
	if errors.As(err, &ce) && ce.Fact != "" && ce.Step != "" {
		// A step of several lines (commands alone on their own lines) takes the re-check as a
		// line of its own, not glued to its last sentence.
		if strings.Contains(ce.Step, "\n") {
			return ce.Fact, ce.Step + "\n" + again
		}
		return ce.Fact, strings.TrimSuffix(ce.Step, ".") + "; " + again
	}
	return err.Error(), "Fix it in the file this names, " + again
}

// reportWorkspaceFile names this workspace's per-workspace file (config/workspacefile.go) and
// the switches it makes, the line a reader looks for when a loophole is on here and in no config
// file. Its refusals and a file naming another workspace are graded under Merged Configuration,
// where the launch's validation reports them, so this says only what applies. Silent when there
// is none.
//
// In a jail the file is never there to read, so it says where the switches live instead: a
// jail's own `yolo check` would otherwise describe a jail whose broker is running as one with
// nothing switched.
func (o *Options) reportWorkspaceFile(r *reporter, workspace string) {
	if o.inJail() && config.IsJailOwnWorkspace(workspace) {
		r.dim("Per-workspace switches an older yolo wrote are host-only; `yolo check` on the host reads them")
		return
	}
	wf := config.ReadWorkspaceFile(workspace)
	if wf == nil || !wf.Applies {
		return
	}
	if s := wf.Switches(); s != "" {
		r.okPath("Parsed per-workspace file: ", wf.Path, " ("+s+")")
		return
	}
	r.okPath("Parsed per-workspace file: ", wf.Path, " (no switches)")
}

func (o *Options) reportImportedFile(r *reporter, workspace string) {
	if o.inJail() && config.IsJailOwnWorkspace(workspace) {
		return
	}
	imp := config.ReadImportedFile(workspace)
	if imp == nil || !imp.Exists || !imp.Applies {
		return
	}
	tool := imp.Tool
	if tool == "" {
		tool = "import"
	}
	r.okPath("Parsed imported config: ", imp.Path, " (from "+tool+")")
}

// sectionMergedConfig runs the Merged Configuration block. Returns true when
// there were validation errors (the caller early-exits with fail+warn summary).
//
// runtimeFailReported says the Container Runtime section has already FAILed because no
// container runtime answers. A container-runtime-unavailable error from the resolution here
// is then that same cause, so it is a dim line pointing back rather than a second [FAIL]
// (one cause, one row: HE-D2, docs/reference/host-agent-environment.md). It still stops the
// section as the [FAIL] did, so what runs after is unchanged.
//
// src locates each refusal in the files that wrote its key; nil locates nothing.
func (o *Options) sectionMergedConfig(r *reporter, merged *jsonx.OrderedMap, workspace string, userConfig, workspaceConfig *jsonx.OrderedMap, src *configSources, runtimeFailReported bool) bool {
	r.sectionHeader("Merged Configuration")
	resolver := loopholes.NewResolver()
	errors, warnings := config.ValidateConfig(merged, workspace, resolver)
	located := src.orNone()
	runtimeSel, runtimeErr, runtimeUnavailable := o.resolveRuntimeForCheck(merged)
	runtimeBlocked := false
	runtimeFinding := ""
	if runtimeErr != "" && runtimeUnavailable && runtimeFailReported {
		r.dim("No runtime available — see Container Runtime above")
		runtimeBlocked = true
	} else if runtimeErr != "" {
		runtimeFinding = runtimeErr
	} else if runtimeSel != "" {
		r.ok("Runtime available: " + runtimeSel)
	}

	// The launch's capability gate, predicted here through the launch's own census, over the
	// launch this config describes: the user scope's pack selection under the `profile` key
	// (capabilities.go states why that, and not a launch's `-p`).
	capErrs, capWarns := capabilityGap(merged, o.Getenv(allowUnmetCapabilitiesEnv),
		config.ConfigCapabilityLaunch(merged))
	errors = append(errors, capErrs...)
	warnings = append(warnings, capWarns...)
	// The launch's undeclared-profile refusal, predicted over the same selection
	// (profiledeclarations.go).
	errors = append(errors, func() []string {
		packs, complete := config.UserScopeSelectedPacks()
		return profileDeclarationGap(merged, packs, complete,
			func(selected []*packload.Pack) (map[string]packload.UserProfile, error) {
				return config.LoadSelectableProfiles(nil, merged, selected)
			}, func() []*packload.Pack { return packload.Embedded() })
	}()...)
	// A `brokered` source no selected pack brokers: this check's warning alone, never a
	// launch's, since a committed entry would print it at every launch of every contributor
	// who selects no such pack (docs/reference/workspace-widening.md WW-D22).
	warnings = append(warnings, config.UnbrokeredSourceWarnings(merged, resolver)...)
	warnings = append(warnings, workspaceEmptyListResetWarnings(userConfig, workspaceConfig, located.workspace)...)
	warnings = append(warnings, config.RedundantCallRootWarnings(workspaceConfig, located.workspace, resolver)...)
	if choice, setupErr := o.checkSetup(merged); setupErr == nil {
		warnings = append(warnings, seatbeltContainerCtxEnvWarnings(workspace, merged, choice, r.configWarn)...)
	}
	// A selected pack's broker that the user config grants nothing: a legitimate choice, so a
	// plain note naming the grant to add, never a warning (docs/design/boundary-broker.md BB-D109,
	// BB-D110).
	for _, msg := range config.UngrantedBrokerNotes(resolver, workspace) {
		r.dim(termsafe.VisibleLines(msg))
	}
	// Every message above that names a config key, located (the preset/null ones already are).
	errors = located.merged.Annotate(errors)
	warnings = located.merged.Annotate(warnings)
	// The launch's network refusal (section_network.go), located by its own call.
	errors = append(errors, o.networkFindings(merged, located.merged)...)

	// Each names the file its key was written in and can echo a key or a value, and the agent
	// writes a workspace's includes and names them, so every rune a terminal acts on is escaped
	// (docs/reference/workspace-widening.md WW-D30).
	for _, msg := range warnings {
		r.warn(termsafe.VisibleLines(msg), configNote(msg, workspace, configRecheck(r.mode)))
	}
	if len(errors) > 0 || runtimeBlocked || runtimeFinding != "" {
		if runtimeFinding != "" {
			r.fail(runtimeFinding, o.runtimeFindingNote(merged))
		}
		for _, msg := range errors {
			r.fail(termsafe.VisibleLines(msg), configNote(msg, workspace, configRecheck(r.mode)))
		}
		o.printRetiredBrokeredMoves(r)
		r.blank()
		return true
	}
	r.ok("Merged config is semantically valid")
	// Optional `mounts` elements this backend will skip, in the launch's own words: information,
	// never a finding, because the user marked each one may-be-absent
	// (docs/reference/context-mounts.md#optional-mounts). Not in the jail's own workspace, whose
	// sources are host paths that are not here (validateMounts' reason).
	if !(o.inJail() && config.IsJailOwnWorkspace(workspace)) {
		for _, line := range run.OptionalMountSkips(workspace, merged, runtimeSel) {
			r.dim(termsafe.Visible(line))
		}
		// A grant this setup's inert loophole would hold: out of the gate, so said here (LG-D10).
		reportInertGrantRequests(r, workspace, merged, runtimeSel)
		reportScopedPolicy(r, workspace)
	}
	if o.reportInheritedScope(r, workspace, runtimeSel) {
		r.blank()
		return true
	}
	if o.AcceptConfigChanges {
		if o.inJail() {
			r.warn("--accept-config-changes works only on the host, not inside a jail",
				"Run `yolo check --accept-config-changes` on the host, in this workspace.")
		} else {
			// The gate's own read, strict, as a launch's (config.ReadWorkspaceForGate): the
			// non-strict read this replaced returned `{}` for a file it could not parse, and the
			// check then skipped recording without a word.
			read, err := config.ReadWorkspaceForGate(workspace)
			if err != nil {
				r.fail("Could not read the workspace config to record its approval: "+termsafe.Visible(err.Error()),
					"Fix it in the file this names, then run `yolo check --accept-config-changes` again.")
			} else if mounts, ok := o.acceptWorkspaceMounts(r, workspace, workspaceConfig, read, resolver); ok {
				// The approval record's scope part too, where a launch would start a
				// brokered loophole: the check reads the remotes and the entry as the launch
				// would, shows what changed, and every part lands together
				// (docs/design/boundary-broker.md BB-D30; docs/reference/workspace-widening.md WW-D20).
				scope := brokeredScopeForCheck(workspace, merged, runtimeSel, read)
				if rep, err := config.ScopeChanges(workspace, scope); err == nil {
					printRecordedGateChanges(r, rep)
				}
				if writeErr := config.RecordApprovalOfRead(workspace, read, mounts, scope); writeErr == nil {
					r.ok("Approved workspace config recorded to host approval snapshot")
					for _, s := range scopeSourcesOf(scope) {
						if s.Dormant {
							// BB-D110: a source with no read grant is out of the gate, so
							// nothing about it was recorded.
							r.ok(s.Label + " grants nothing in this workspace (no read grant applies), so no " +
								config.ScopeNoun(s.ScopeKind != "") + " was recorded for it")
							continue
						}
						r.ok("Approved " + s.Label + " " + config.ScopeNoun(s.ScopeKind != "") + " recorded: " + describeScope(s))
					}
				} else {
					r.fail("Could not record the approval", writeErr.Error()+
						"\nMake "+paths.ApprovalsDir()+" writable by you, then run `yolo check --accept-config-changes` again.")
				}
			}
		}
	}
	r.blank()
	return false
}

// sectionEntrypointDryRun runs the Go entrypoint generators in a temp home and
// reports success/failure.
func (o *Options) sectionEntrypointDryRun(r *reporter, repoRoot string, repoRootOK bool, workspace string, merged *jsonx.OrderedMap) {
	r.sectionHeader("Entrypoint Dry-Run")
	if !repoRootOK {
		r.fail("Entrypoint preflight failed", "repo root resolution failed\n"+repoRootFix)
		r.blank()
		return
	}
	if err := o.entrypointPreflight(r, repoRoot, workspace, merged); err != "" {
		r.fail("Entrypoint preflight failed", err+"\n"+entrypointPreflightNote)
	} else {
		r.ok("Generated per-agent jail config in a temp home")
	}
	r.blank()
}

// sectionImageBuild runs the Image Build block. Returns the nix store path the
// build resolved to ("" whenever no build ran or it failed) and
// imageBuildSkipped.
//
// The store path used to be printed and dropped. It is returned now because it
// is the only thing that lets the Container Image section below name the image
// THIS config would actually run: since C2 the loaded image is addressed by
// hash of that path, so without it the checker can only ask "is any jail image
// loaded", which is a strictly weaker question.
func (o *Options) sectionImageBuild(r *reporter, merged *jsonx.OrderedMap, repoRoot string, repoRootOK, isNativeRuntime bool) (string, bool) {
	r.sectionHeader("Image Build")
	imageBuildSkipped := false
	builtStorePath := ""
	if isNativeRuntime {
		r.ok("Not applicable — native macOS backend builds no Linux image")
	} else if o.Build {
		if !repoRootOK {
			r.fail("Skipped nix build", "repo root resolution failed\n"+repoRootFix)
		} else {
			// This builds the IMAGE, so the filter asks about the image's platform (Linux),
			// not the host running check.
			extra := config.EffectivePackages(merged, config.PlatformLinux)
			var extraArg []any
			if len(extra) > 0 {
				extraArg = extra
			}
			buildable := o.preflightBuilderNeeds(r, repoRoot, extraArg)
			if !buildable {
				imageBuildSkipped = true
			} else {
				storePath, tail := o.BuildImage(repoRoot, extraArg)
				if storePath == "" {
					title, note := nixdiag.DiagnoseNixBuildFailure(tail, o.IsMacOS, nixdiag.LinuxBuilderRemedy())
					r.fail(title, note)
				} else {
					builtStorePath = storePath
					r.ok("nix build succeeded: " + storePath)
				}
			}
		}
	} else {
		r.warn("Skipped nix build (--no-build)",
			"`yolo check` without --no-build builds the image this config needs.")
	}
	r.blank()
	return builtStorePath, imageBuildSkipped
}

// sectionContainerImage runs the Container Image block.
//
// builtStorePath is the store path sectionImageBuild resolved, or "" when no
// build ran (--no-build, an unresolvable repo root, or a host that cannot build
// at all). It decides WHICH QUESTION this section can ask, and both questions
// are honest:
//
//   - With a store path: is `<repo>:<sha16>` — the image this config would
//     actually run — loaded? That is a claim the checker could not make at all
//     while one :latest tag named every image.
//   - Without one: is ANY yolo-jail image loaded? Asked by REPOSITORY, never by
//     tag. Probing `:latest` here would report a missing image on every host
//     whose images are all content-addressed — a false alarm manufactured purely
//     by the tag changing shape.
func (o *Options) sectionContainerImage(r *reporter, detectedRuntime, notLoadedHint, builtStorePath string) {
	r.sectionHeader("Container Image")
	if o.inJail() {
		r.skip("yolo check does not check the container image from inside a jail", "The image is the host's to build and load; run `yolo check` there.")
		r.blank()
		return
	}
	// HOW the image would be delivered, before asking whether it is here: the two
	// questions are independent (an image can be loaded on a host that could not
	// deliver the next one) and the delivery answer is the one a red CI run of
	// 2026-09-09 had to be read out of a failed launch.
	o.reportImageDelivery(r, detectedRuntime)
	if builtStorePath != "" {
		checkImage := image.JailImageRef(detectedRuntime, builtStorePath)
		inspect := image.ImageInspectCmd(detectedRuntime, checkImage)
		res := o.Exec(inspect, "", nil, 10*time.Second)
		switch {
		case !res.Ran || res.Timeout:
			r.warn("Could not check image: probe failed", probeNote(inspect...))
		case res.RC == 0:
			r.ok("Image loaded for this config: " + checkImage)
		default:
			r.warn("Image '"+checkImage+"' (this config's image) not loaded", notLoadedHint)
		}
		r.blank()
		return
	}
	repo := image.JailImageRepository(detectedRuntime)
	if detectedRuntime == "container" {
		// Apple Container has no `images <repo>` filter this repo can vouch for, so
		// the tagless question falls back to the legacy ref. It is still produced on
		// this backend by any pre-C2 load, and a warn (not a fail) is the right
		// severity for "could not tell".
		checkImage := image.JailImage(detectedRuntime)
		inspect := image.ImageInspectCmd(detectedRuntime, checkImage)
		res := o.Exec(inspect, "", nil, 10*time.Second)
		if !res.Ran || res.Timeout {
			r.warn("Could not check image: probe failed", probeNote(inspect...))
		} else if res.RC == 0 {
			r.ok("Image loaded: " + checkImage)
		} else {
			r.warn("No '"+checkImage+"' image loaded", notLoadedHint)
		}
	} else {
		res := o.Exec([]string{detectedRuntime, "images", repo, "--format", "{{.Repository}}:{{.Tag}} ({{.Size}})"}, "", nil, 10*time.Second)
		if !res.Ran || res.Timeout {
			r.warn("Could not check image: probe failed", probeNote(detectedRuntime, "images", repo))
		} else {
			images := strings.TrimSpace(res.Stdout)
			if images != "" {
				r.ok("Image loaded: " + firstLine(images))
			} else {
				r.warn("No '"+repo+"' image loaded", notLoadedHint)
			}
		}
	}
	r.blank()
}

// sectionRunningJails runs the Running Jails block (with stuck detection and
// the orphan-cleanup prompt).
func (o *Options) sectionRunningJails(r *reporter, detectedRuntime string) {
	r.sectionHeader("Running Jails")
	type row struct{ name, runningFor string }
	var containers []row

	if detectedRuntime == "container" {
		res := o.Exec([]string{"container", "ls", "--filter", "name=yolo-"}, "", nil, 5*time.Second)
		if !res.Ran || res.Timeout {
			r.warn("Could not check running containers", probeNote("container", "ls"))
			r.blank()
			return
		}
		lines := strings.Split(strings.TrimSpace(res.Stdout), "\n")
		if len(lines) > 1 {
			for _, line := range lines[1:] {
				parts := strings.Fields(line)
				if len(parts) > 0 && strings.HasPrefix(parts[0], "yolo-") {
					containers = append(containers, row{parts[0], ""})
				}
			}
		}
	} else {
		res := o.Exec([]string{detectedRuntime, "ps", "--filter", "name=^yolo-", "--format", "{{.Names}}\t{{.RunningFor}}"}, "", nil, 5*time.Second)
		if !res.Ran || res.Timeout {
			r.warn("Could not check running containers", probeNote(detectedRuntime, "ps"))
			r.blank()
			return
		}
		for _, line := range strings.Split(strings.TrimSpace(res.Stdout), "\n") {
			if line == "" {
				continue
			}
			parts := strings.SplitN(line, "\t", 2)
			rf := ""
			if len(parts) > 1 {
				rf = parts[1]
			}
			containers = append(containers, row{parts[0], rf})
		}
	}

	if len(containers) == 0 {
		r.ok("No jails currently running")
		r.blank()
		return
	}

	type orphan struct{ name, runningFor, workspace, reason string }
	var orphans []orphan
	r.ok(pluralJails(len(containers)))
	for _, c := range containers {
		cws := o.getContainerWorkspace(c.name, detectedRuntime)
		wsExists := true
		if cws != "unknown" {
			wsExists = isDir(cws)
		}
		reason := ""
		if !wsExists {
			reason = "workspace gone"
		} else {
			reason = o.checkContainerStuck(c.name, detectedRuntime)
		}
		marker := ""
		if reason != "" {
			marker = " " + r.style("("+reason+")", ansiRed)
			orphans = append(orphans, orphan{c.name, c.runningFor, cws, reason})
		}
		// The workspace tail is dim so the jail name is what the eye lands on (docs/reference/cli-color.md).
		r.line("    " + c.name + r.style(" -> "+cws, ansiDim) + marker)
	}
	if len(orphans) > 0 {
		// A terminal is asked, and its yes does the removal below. Anything else (a pipe, or a
		// JSON run, whose report and so the question are discarded) gets the command in the
		// finding's own note, so the JSON document carries it too.
		ask := o.canAskAboutOrphans()
		note := "These containers are stuck or have lost their workspace"
		if !ask {
			names := make([]string, len(orphans))
			for i, orph := range orphans {
				names[i] = orph.name
			}
			note = nonTTYOrphansNote(detectedRuntime, names)
		}
		r.warn(pluralOrphans(len(orphans)), note)
		r.blank()
		if ask && o.orphanCleanupPrompt(r, len(orphans)) {
			for _, orph := range orphans {
				// A running jail, whose attached sessions this removal cuts short: each prints why
				// from the stop record, written before the removal as every stop yolo makes writes
				// it (run.RecordJailStop, docs/reference/jail-keeper.md JL-D53).
				run.RecordJailStop(orph.name, run.YoloCheckOrphanReason(os.Getpid(), orph.reason))
				rm := orphanRemoval(detectedRuntime, orph.name)
				// Stopped only when the runtime says so (rule 5: never OK over broken). A refused
				// removal keeps its tracking, since the jail is still there, and names the retry.
				if res := o.Exec(rm, "", nil, 30*time.Second); !res.Ran || res.Timeout || res.RC != 0 {
					why := firstLine(strings.TrimSpace(res.Stderr))
					if why == "" {
						why = "the runtime did not remove it"
					}
					r.warn("Could not stop "+orph.name, why+"\nfix:  "+shquote.Join(rm)+"\n"+recheckLine)
					continue
				}
				cleanupTracking(orph.name)
				r.line("    " + r.style("Stopped "+orph.name, ansiGreen))
			}
		}
	}
	r.blank()
}

// sectionInlineLoopholes runs the "Loopholes — inline daemons" block.
func (o *Options) sectionInlineLoopholes(r *reporter, merged *jsonx.OrderedMap) {
	loopholesV, _ := merged.Get("loopholes")
	loopholesCfg, ok := loopholesV.(*jsonx.OrderedMap)
	if !ok || loopholesCfg.Len() == 0 {
		return
	}
	r.sectionHeader("Loopholes — inline daemons")
	if o.inJail() {
		r.skip("yolo check does not check inline host services from inside a jail", "The host paths these probe are not reachable from in here; run `yolo check` on the host.")
		r.blank()
		return
	}
	// THE `cgroup-delegate` SKIP IS GONE (2026-08-18). It existed because the name was
	// reserved — a config entry could never carry a `command` under it, so the loop's
	// own "no command, nothing to resolve" branch never saw one. The name belongs to a
	// pack-shipped loophole now, and an entry under it is an OVERRIDE (`enabled`,
	// `settings`), which that same branch already skips. Keeping a name check here
	// would only teach the next reader that this section knows what a loophole is.
	for _, name := range loopholesCfg.Keys() {
		specV, _ := loopholesCfg.Get(name)
		spec, ok := specV.(*jsonx.OrderedMap)
		if !ok {
			continue
		}
		cmdV, _ := spec.Get("command")
		cmd, ok := cmdV.([]any)
		if !ok || len(cmd) == 0 {
			continue
		}
		exeArg := asString(cmd[0])
		if exeArg == "" {
			// A non-string cmd[0]; rare/never for real config. Render it and
			// skip resolution (would be a nonsense path).
			exeArg = pyStrOf(cmd[0])
		}
		exePath := expandUserPath(exeArg)
		if filepath.IsAbs(exePath) {
			if isExecutableFile(exePath) {
				r.ok("loopholes." + name + ": " + exePath)
			} else {
				r.fail("loopholes."+name+": command not found or not executable: "+exePath,
					"Install it there, or point `loopholes."+name+".command` at the program in the config "+
						"that declares it, "+recheck)
			}
		} else {
			if resolved, ok := o.LookPath(exeArg); ok {
				r.ok("loopholes." + name + ": " + resolved)
			} else {
				r.fail("loopholes."+name+": command not found on PATH: "+exeArg,
					"Install "+exeArg+", or point `loopholes."+name+".command` at it by absolute path in "+
						"the config that declares it, "+recheck)
			}
		}
	}
	r.blank()
}

// entrypointPreflight runs the Go entrypoint generators in a temp home and
// returns "" on success or the failure detail.
func (o *Options) entrypointPreflight(r *reporter, repoRoot, workspace string, merged *jsonx.OrderedMap) string {
	return o.runEntrypointPreflight(r, repoRoot, workspace, merged)
}

// pluralJails / pluralOrphans render the count phrases
// ("N jail(s) running", "N orphaned jail(s)").
func pluralJails(n int) string   { return itoa(n) + " jail(s) running" }
func pluralOrphans(n int) string { return itoa(n) + " orphaned jail(s)" }

// cleanupTracking removes a container's tracking file.
func cleanupTracking(name string) {
	cleanupTrackingFn(name)
}
