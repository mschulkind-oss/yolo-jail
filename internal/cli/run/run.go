package run

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/agentcfg/luahook"
	"github.com/mschulkind-oss/yolo-jail/internal/claudeview"
	"github.com/mschulkind-oss/yolo-jail/internal/compat"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/durable"
	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/hostcas"
	"github.com/mschulkind-oss/yolo-jail/internal/hostskills"
	"github.com/mschulkind-oss/yolo-jail/internal/image"
	"github.com/mschulkind-oss/yolo-jail/internal/ioprio"
	"github.com/mschulkind-oss/yolo-jail/internal/jailcontent"
	"github.com/mschulkind-oss/yolo-jail/internal/jailtrace"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
	"github.com/mschulkind-oss/yolo-jail/internal/macosuser"
	"github.com/mschulkind-oss/yolo-jail/internal/mcpsignin"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	_ "github.com/mschulkind-oss/yolo-jail/internal/packreg" // registers the embedded packs with packload
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/perf"
	"github.com/mschulkind-oss/yolo-jail/internal/prune"
	"github.com/mschulkind-oss/yolo-jail/internal/reporoot"
	"github.com/mschulkind-oss/yolo-jail/internal/richtext"
	"github.com/mschulkind-oss/yolo-jail/internal/runtime"
	"github.com/mschulkind-oss/yolo-jail/internal/setup"
	"github.com/mschulkind-oss/yolo-jail/internal/storage"
	"github.com/mschulkind-oss/yolo-jail/internal/supervisor"
	"github.com/mschulkind-oss/yolo-jail/internal/tapprograms"
	"github.com/mschulkind-oss/yolo-jail/internal/ttyproxy"
	"github.com/mschulkind-oss/yolo-jail/internal/version"
	"github.com/mschulkind-oss/yolo-jail/internal/wirebridged"
)

// macosCtxDelivery's undeliveredDirs field LOST ITS LAST READER on 2026-10-05, when
// noteMacosUserHostByteGaps was deleted: the one shape it named, a directory `host_files` entry,
// crosses by copy now (buildMacosCtxTree). The field goes with macosctxtree.go's next edit, and
// this reference with it; until then this keeps the field from failing the lint gate's
// unused-code check.
var _ = macosCtxDelivery{}.undeliveredDirs

// Run validates config, resolves the runtime, then either execs into
// an existing container or launches a fresh one. Returns the process exit code.
// The whole flow is driven off the
// injected seams so the probe + argv-assembly paths are unit-testable.
// The result is NAMED so the deferred launch-log trailer records the code this
// function actually returns, from any of its many exits, rather than the one the
// happy path was about to produce.
func Run(opts Options) (rc int) {
	reusedPerf := opts.Perf != nil
	fillDefaults(&opts)
	o := &opts

	// THE INVOCATION'S TRACE SCOPE (invocationtrace.go): the front door's, borrowed, or a direct
	// Run's own, finalized when this returns. Allocation only: nothing is read or written here.
	// An in-process sub-launch reusing the parent's collector owns no separate trace scope.
	if o.InvocationScope == nil && !reusedPerf {
		o.InvocationScope = NewInvocationScope()
		defer o.InvocationScope.Finalize()
	}

	// THE MACHINE-WIDE LAUNCH LINE (launchrecord.go, OQ-PR3): one line per launch in
	// GLOBAL_STORAGE/logs/launches.log, written when the container starts or the attach
	// begins — or, for a launch that did neither, at the exit of a signal its launch guard or
	// its keeper's arm before ready takes, and otherwise at return. ARMED FIRST, above even
	// the three guards below, because the ruling is one line per launch refused or not, and
	// those guards refuse launches too. It is the one write above them, and none of their
	// reasons reaches it: it writes nothing under the workspace (the line lands in yolo's own
	// log directory, the one every launch writes, whatever its workspace) and names the
	// workspace only by the short code crossings.log already uses.
	armStart := time.Now()
	o.armLaunchRecord()
	defer func() { o.recordLaunchExit(rc) }()
	o.RecordPreCollector("launch.pre_collector.arm_launch_record", time.Since(armStart))

	guardsStart := time.Now()
	// THE LIVE-OVERLAY GUARD, before any other work — no storage touch beyond the launch
	// line above, no config load, no staging: this launch would jail the running session's
	// own live workspace over its own home (liveoverlayguard.go states the two measured
	// incidents). Refusing here is the cheapest refusal in the whole pipeline.
	if refuseLiveWorkspaceLaunch(o) {
		o.pr(o.Stderr).print("[bold red]Refusing to launch: you are already inside a jail, and " +
			"/workspace is this jail's own workspace. A new jail here would overwrite this " +
			"session's agent settings.[/bold red]")
		o.pr(o.Stderr).print("[dim]Launch from any other directory, for example: " +
			"mkdir -p /tmp/yolo-nested && cd /tmp/yolo-nested && yolo\n" +
			"To launch here anyway (overwriting this session’s settings):[/dim]\n  " +
			richtext.Escape("YOLO_ALLOW_LIVE_WORKSPACE=1 "+o.retryInvocation()))
		return 1
	}

	// THE WORKSPACE-SCOPE GUARD, in the same window and for the same reason: this launch
	// would bind the host side of the credential boundary into the jail — the home itself,
	// or one of yolo's own two host directories (workspacescopeguard.go states what each
	// one grants a jail that can write it). Also before the launch log, and here that is
	// not merely tidy: the workspace being refused is the HOME, so the tee would write
	// ~/.yolo/launch.log — the very stray directory this guard exists to stop.
	if refusal := refuseWorkspaceScope(o); refusal != nil {
		o.pr(o.Stderr).print("[bold red]Refusing to launch: " + refusal.what +
			". The workspace is bind-mounted into the jail, so " + refusal.why +
			".[/bold red]")
		o.pr(o.Stderr).print("[dim]yolo takes the CURRENT DIRECTORY as the workspace " +
			"(there is no --workspace flag): cd into the project you meant. To jail a " +
			"dotfiles tree, name the directory that holds it (~/.dotfiles), never the " +
			"home itself — there is no override for this one.[/dim]")
		return 1
	}

	// THE LINKED-STATE GUARD, still before the launch log, whose tee is the first write under
	// <workspace>/.yolo. `.yolo` and `.yolo/home` are both writable from inside the jail
	// (through the workspace bind), so either can be a link the last jail left: every host
	// write below it would follow it, and podman would bind whatever the bind sources under
	// it then resolve to (wsstatebeneath.go, linkedWorkspaceState).
	//
	// TWO NEXT STEPS, because the launch cannot tell who made the link (jail-home.md, OQ-JH1):
	// `rm` is right for a link the jail left, and wrong for a directory the user moved on
	// purpose, whose next launch would start from an empty one and strand the moved state. So
	// the refusal names where the link points and the move that brings it back.
	if linked := linkedWorkspaceState(o.Workspace, ""); linked != "" {
		o.refuseLinkedState(linked)
		return 1
	}
	o.RecordPreCollector("launch.pre_collector.early_guards", time.Since(guardsStart))

	// PERSIST THE LAUNCHER'S HALF (report-tiers.md, the launch stream). Everything this process
	// prints from here on is teed into <workspace>/.yolo/logs/launch.log, beside the
	// entrypoint's boot.log, so the half of a launch that used to vanish when the
	// terminal scrolled is readable afterwards — including after a launch that
	// refused, where there is no jail left to read anything from.
	//
	// AFTER the live-overlay guard and before everything else: that refusal is the
	// launch's first act precisely because it happens before any side effect, and
	// creating a file under the workspace it is refusing to touch would be one.
	// Everything below it is fair game, and a failure here is silent by design
	// (launchlog.go).
	logStart := time.Now()
	o.workspaceEventsAllowed = true
	launchLog := attachLaunchLog(o)
	defer func() { launchLog.finish(rc) }()
	o.RecordPreCollector("launch.pre_collector.attach_launch_log", time.Since(logStart))

	// THIS LAUNCH'S PACK RECORDS ARE ITS OWN. stagePacks records the pack-shipped
	// loophole modules, the `supersedes` claims and the pack skills sources
	// process-wide — the convergence point that stopped seven discovery surfaces
	// assembling seven views of this machine — and a process runs more than one
	// launch: auto-capture below runs this very pipeline for each throwaway capture
	// jail, whose staging root its own cleanup then deletes. Releasing the scope on
	// every return path is what keeps a sub-launch's record from becoming the parent's
	// (packrecords.go has the measurement, and why restoring is not `Set…(nil)`).
	//
	// Here rather than beside stageRunPacks: the snapshot has to be taken before
	// anything can write a record, and a defer at the top covers the refusals below
	// too. It is pure memory, which is why it can sit above the timing collector and
	// still leave the live-overlay guard as the launch's first act.
	releasePackRecords := packRecordScope()
	defer releasePackRecords()

	joinedTrace := false
	if !reusedPerf && o.TraceContext != "" {
		if ctx, ok := perf.ParseContext(o.TraceContext); ok {
			o.TraceContext = ctx.String()
			o.recordingPinned, o.recordingPin = true, true
			joinedTrace = true
		} else {
			o.TraceContext = ""
		}
	}

	// The timing collector starts here — after the live-overlay refusal has had
	// its say (a refused launch writes no file), before Phase 1, so the probes
	// are spanned too. cname derives from the workspace alone
	// (runtime.FromWorkspace), which is what makes it knowable this early.
	o.initPerf(runtime.FromWorkspace(o.Workspace))
	// The trace beside it, before the first ordinary event; nothing at all when recording is off.
	switch {
	case reusedPerf:
		if subSpan := o.ParentSpan.Child("capture.jail"); subSpan != nil {
			defer subSpan.End()
		}
	case joinedTrace:
		o.initJoinedTrace(o.TraceContext, "fork-build")
	default:
		o.initLauncherTrace()
		o.recordPreCollectorSpans()
	}

	// --- Phase 1: probes (repo root, storage, config, runtime) ---
	// Repo-root resolution is a HARD GATE for the container backends: without a
	// flake there is nothing to build the image from, and silently running a
	// stale loaded/cached image instead is worse than failing — it hides that the
	// environment is not what the config describes. (This reverts D2's graceful
	// degradation: launching on an old image with no rebuild was deemed a
	// footgun, not a convenience.) The gate is applied below, under an explicit
	// `rt != "macos-user"` guard rather than by sitting after the macos-user
	// branch, because the two arms refuse for different reasons and say so
	// differently — one is about an image build, the other about a native nix
	// build. Naming the split beats encoding it in statement order, which is how it
	// was expressed until pack staging had to move above the dispatch (B-0).
	//
	// ⚠ THE EXEMPTION IS GONE (2026-09-12), and its history is the reason this
	// comment is long. It began as "macos-user needs no repo at all", which was
	// true while that backend's only nix work was the user's own `packages:`. Then
	// it narrowed to "…unless `packages:` is non-empty", after a launch with an
	// empty repo root reached darwinpkg.Materialize, left exec.Cmd.Dir empty and
	// had nix resolve a flake from the user's own cwd (measured 2026-09-03). Now
	// there is no exemption: every macos-user launch builds the non-container FLOOR
	// (docs/reference/macos-user-provisioning.md, OQ-P1), so every macos-user launch
	// needs the flake. --dry-run stays exempt because it materializes nothing.
	repoRootSp := o.Perf.Span("launch.probe.repo_root")
	repoRes, repoRootOK := o.RepoRoot()
	repoRootSp.End()
	repoRoot := repoRes.Root
	// A sealed build jail's launch whose parent launch already prepared this store skips it
	// (parentlaunch.go).
	if !o.parentPreparedStorage() {
		storageSp := o.Perf.Span("launch.probe.ensure_storage")
		err := o.ensureStorage()
		storageSp.End()
		if err != nil {
			o.pr(o.Stderr).printf("[bold red]%s[/bold red]", err.Error())
			return 1
		}
	}
	// THE PACK REFRESH runs at its trunk call site, after beginEarlyConfigApproval and
	// tryFastWarmAttachPacks and before launch.stage_packs (OQ-ECA1, early-config-approval.md): a
	// never-fetched git pack is fetched there and a branch-following one re-fetched at most hourly
	// (packrefresh.go). It is not a pre-staging probe, so the probe region never runs it. A no-op in
	// a jail. Pinned by TestLaunchFetchesANeverInstalledGitPack and
	// TestRunEarlyConfigApprovalPrecedesSlowLaunchPhases.
	//
	// THE MIGRATION OFFER goes first (migrateoffer.go): an old-format config file is offered
	// for conversion before anything reads the config, so a `y` launches on the new files, and
	// before the config-change prompt, which the migration's respelled records keep quiet.
	// Never on an attach to a running jail (launchWillAttach): that jail booted on the old files.
	// A `y` whose conversion fails stops the launch, on unchanged files (RC-D35).
	// Pinned by TestLaunchOfferYesConvertsThenLaunches.
	migrateSp := o.Perf.Span("launch.probe.config_migration")
	migrated := o.offerConfigMigration()
	migrateSp.End()
	if !migrated {
		return 1
	}
	// A conversion's ceiling lines stand only for a launch whose config-change gate passes: any
	// stop before it takes them back (takeBackUnapprovedCeiling).
	defer func() {
		if rc != 0 {
			o.takeBackUnapprovedCeiling()
		}
	}()
	// THE CONFIG LOAD is serial: the file stage reads what every region node takes its config from.
	// Validating it is the CFG node.
	loaded, loadedSrc, loadWarnings, loadErr := o.loadConfigFileStage()
	if o.materializeLockedPackTree(loadErr) {
		loaded, loadedSrc, loadWarnings, loadErr = o.loadConfigFileStage()
	}
	// THE PRE-STAGING REGION (startupdag.go, startupregions.go): six nodes run on nodeView copies of
	// o, so no node writes o. Each node's result is merged onto o below, on this goroutine. SETUP
	// and NET run after CFG, RG and EXCL when the macOS default offer could act, because that offer
	// may prompt (DAG-D3), and so does RT, which then runs serially after them.
	coord := newProgressCoordinator(o.Stderr, o.progressConfig())
	defer coord.Close() // stops the row timer: elapsed time and heartbeats
	setupDeps := []string{}
	macOSOffer := o.macOSOfferCouldAct()
	if macOSOffer {
		setupDeps = []string{"EXCL"}
	}
	// SelectResourceGroup runs on the serial load, so RT waits for RG only when a group is
	// selected: an unmapped launch overlaps RT with CFG. A selection that errs takes the wait, so
	// RG refuses in its order.
	rtDeps := []string{"NET"}
	if loadErr == nil && loaded != nil {
		if sel, selErr := config.SelectResourceGroup(loaded, o.Workspace); selErr != nil || sel.Unit != "" {
			rtDeps = append(rtDeps, "RG")
		}
	}
	var (
		cfg                  *jsonx.OrderedMap
		cfgView, rgView      *Options
		setupView            *Options
		rtView               *Options
		hostImportExclusions map[string][]string
		cfgOK, rgOK, exclOK  bool
		setupOK              bool
		// rtResolved: RT resolved the runtime, rtRuntime is it. A deferred RT leaves rtResolved false.
		rtResolved bool
		rtRuntime  string
	)
	dag := startupDAG{Nodes: []startupNode{
		{ID: "CFG", Order: 1, Enabled: true, Run: func(_ context.Context, out *nodeBuffer) error {
			v := o.nodeView(out, coord, "CFG", 1, "Checking config")
			defer coord.Done("CFG", abandonLine)
			cfgView = v
			sp := v.nodeSpan("launch.probe.config")
			c, ok := v.validateLoadedConfig(loaded, loadedSrc, loadWarnings, loadErr)
			sp.EndWith(append([]perf.Attr{fastpathAttr(v.configFastPathOutcome())}, receiptSpanAttrs(v.configReceiptUse)...)...)
			if !ok {
				return nodeExit{Code: 1}
			}
			cfg, cfgOK = c, true
			return nil
		}},
		{ID: "RG", Order: 2, Enabled: true, Deps: []string{"CFG"}, Run: func(_ context.Context, out *nodeBuffer) error {
			v := o.nodeView(out, coord, "RG", 2, "Placing resource group")
			defer coord.Done("RG", abandonLine)
			rgView = v
			sp := v.nodeSpan("launch.probe.resource_group")
			refused := v.placeOrRefuseResourceGroup(cfg)
			sp.End()
			if refused {
				return nodeExit{Code: 1}
			}
			rgOK = true
			return nil
		}},
		{ID: "EXCL", Order: 3, Enabled: true, Deps: []string{"RG"}, Run: func(_ context.Context, out *nodeBuffer) error {
			v := o.nodeView(out, coord, "EXCL", 3, "Loading host import exclusions")
			defer coord.Done("EXCL", abandonLine)
			sp := v.nodeSpan("launch.probe.host_import_exclusions")
			excl, err := config.LoadHostImportExclusions()
			sp.End()
			if err != nil {
				v.pr(v.Stderr).printf("[bold red]Refusing host import exclusions: %s[/bold red]", err)
				userFile, _ := config.UserConfigFile()
				v.pr(v.Stderr).print("Fix the user-scope `host_import_exclusions` setting in " +
					richtext.Escape(userFile) + ", or remove it.")
				return nodeExit{Code: 1}
			}
			hostImportExclusions, exclOK = excl, true
			return nil
		}},
		{ID: "SETUP", Order: 4, Enabled: true, Deps: setupDeps, Run: func(_ context.Context, out *nodeBuffer) error {
			v := o.nodeView(out, coord, "SETUP", 4, "Resolving setup")
			defer coord.Done("SETUP", abandonLine)
			// resolveSetup writes the launch's SetupRef through its pointer, so the view keeps it.
			setupView = v
			sp := v.nodeSpan("launch.probe.setup")
			rc, refused := v.resolveSetup(nil)
			sp.End()
			if refused {
				return nodeExit{Code: rc}
			}
			if v.refuseImportedSeatbeltSetup() {
				return nodeExit{Code: 1}
			}
			setupOK = true
			return nil
		}},
		{ID: "NET", Order: 5, Enabled: true, Deps: []string{"SETUP", "CFG"}, Run: func(_ context.Context, out *nodeBuffer) error {
			v := o.nodeView(out, coord, "NET", 5, "Checking network mode")
			defer coord.Done("NET", abandonLine)
			v.Setup = setupView.Setup
			v.configSources = loadedSrc
			sp := v.nodeSpan("launch.probe.network_refusal")
			refused := v.refuseNetworkMode(cfg)
			sp.End()
			if refused {
				return nodeExit{Code: 1}
			}
			return nil
		}},
		{ID: "RT", Order: 6, Enabled: !macOSOffer, Deps: rtDeps, Run: func(ctx context.Context, out *nodeBuffer) error {
			v := o.nodeView(out, coord, "RT", 6, "Checking runtime")
			defer coord.Done("RT", abandonLine)
			v.Setup = setupView.Setup
			rtView = v
			// THE EARLY ATTACH (earlyattach.go, A1): a running podman jail of this workspace is
			// attached to under the workspace launch lock without the readiness loop, and its
			// runtime is the setup's. On a miss, the lock and reap snapshot carry forward on
			// rtView and RT proceeds directly to resolveRuntime in parallel with CFG/RG/EXCL.
			if rt, ok := v.tryEarlyAttach(); ok {
				rtRuntime, rtResolved = rt, true
				return nil
			}
			// A sealed build jail's launch takes the runtime its parent launch proved (parentlaunch.go).
			if rt, ok := v.adoptParentRuntime(); ok {
				rtRuntime, rtResolved = rt, true
				return nil
			}
			// The wait stops on a Ctrl-C or when the node's context ends (a sibling failed).
			interrupt, stopInterrupt := v.readyInterrupt()
			defer stopInterrupt()
			merged, stopMerge := interruptOrDone(ctx, interrupt)
			defer stopMerge()
			v.PodmanReadiness.Interrupt = merged
			sp := v.nodeSpan("launch.probe.runtime")
			rt, ok := v.resolveRuntime(cfg)
			sp.End()
			if err := ctx.Err(); err != nil {
				return err
			}
			if !ok {
				if v.readinessInterrupted() {
					return nodeExit{Code: 130} // a Ctrl-C during the podman readiness wait (podmanready.go)
				}
				return nodeExit{Code: 1}
			}
			rtRuntime, rtResolved = rt, true
			return nil
		}},
	}}
	// RT may take the project lock (holdHomeLock) and workspace launch lock (holdLaunchLock) via
	// tryEarlyAttach; register their idempotent releases before runDAG so a sibling failure always
	// releases them after rtView is merged onto o.
	defer o.releaseLaunchLock()
	defer o.releaseHomeLock()
	dagErr := runDAG(context.Background(), dag, o.Stderr)
	coord.Close()
	// The merge: every node's result onto o, on this goroutine. A view that never ran is nil.
	if cfgView != nil {
		o.configSources = cfgView.configSources
		o.configFastPath = cfgView.configFastPath
		o.configReceiptKey = cfgView.configReceiptKey
		o.configFullRan = cfgView.configFullRan
		o.configReceiptUse = cfgView.configReceiptUse
		o.packsRefreshed = cfgView.packsRefreshed
		o.attachCfgDump = cfgView.attachCfgDump
		o.cloneTreeMemo = cfgView.cloneTreeMemo
	}
	if rgView != nil {
		o.resourceGroupPlaced = rgView.resourceGroupPlaced
	}
	if setupView != nil {
		o.Setup = setupView.Setup
		o.setupChoice = setupView.setupChoice
		o.atNotch = setupView.atNotch
		o.MacosUserMode = setupView.MacosUserMode
		o.acVersion = setupView.acVersion
	}
	if rtView != nil {
		o.readiness = rtView.readiness
		o.podmanFacts = rtView.podmanFacts
		o.orbStackPodman = rtView.orbStackPodman
		o.acVersion = rtView.acVersion
		o.machineShares = rtView.machineShares
		o.earlyAttach = rtView.earlyAttach
		o.earlyReap = rtView.earlyReap
		o.launchLock = rtView.launchLock
		o.launchLockWaited = rtView.launchLockWaited
		o.homeLock = rtView.homeLock
	}
	// The launch line names the jail this launch keys its state by, once the config, the resource
	// group, the exclusions and the setup are known. A refusal of NET still keys it, as trunk did.
	if cfgOK && rgOK && exclOK && setupOK {
		o.keyLaunchRecord(o.jailName())
		o.InvocationScope.recordResolvedJail(o.jailName())
		o.InvocationScope.recordSetup(o.Setup.Name, o.Setup.Kind().String())
	}
	if dagErr != nil {
		return startupExitCode(dagErr)
	}
	var rt string
	var ok bool
	if rtResolved && !macOSOffer {
		rt, ok = rtRuntime, true
	} else {
		// When RT was deferred (macOS default offer could act), run early attach and runtime
		// resolution serially now.
		rt, ok = o.tryEarlyAttach()
		if !ok {
			rtSp := o.Perf.Span("launch.probe.runtime")
			rt, ok = o.resolveRuntime(cfg)
			rtSp.End()
		}
	}
	if !ok {
		if o.readinessInterrupted() {
			return 130 // a Ctrl-C during the podman readiness wait (podmanready.go)
		}
		return 1
	}
	if o.OnRuntimeResolved != nil {
		if err := o.OnRuntimeResolved(rt); err != nil {
			o.pr(o.Stderr).printf("[bold red]Cannot record the resolved capture runtime: %s[/bold red]", err)
			o.pr(o.Stderr).print("No capture jail was started. Fix the named host-state error, then retry.")
			return 1
		}
	}
	o.runtime = rt
	if o.validateRequiredSourceLocks(rt) {
		return 1
	}
	if o.Update && !o.DryRun && rt == "macos-user" { // parity: Refused — this backend has no fresh program-update route
		o.pr(o.Stderr).printf("Refusing --update: the macOS sandbox setup cannot update programs during a launch. Launch without --update, or run this update with a container setup (`--setup podman-self`).")
		return 1
	}
	o.Perf.Mark("probes.done")

	// The two container-only gates, hoisted ABOVE pack staging so a launch that is
	// going to refuse still refuses before it does any staging work — the order the
	// container path has always had, kept intact now that staging moved earlier.
	// Both are skipped for macos-user: --dry-run is that backend's own flag, and the
	// repo-root refusal it needs says something different (it is about a native nix
	// build, not an image), so it lives in the `else` arm below.
	if rt != "macos-user" { // parity: HonoredBy — container backends refuse --dry-run and resolve the flake repo root here; macos-user owns --dry-run and checks its native nix repo root in its arm
		if o.DryRun {
			o.pr(o.Stderr).print(
				"[bold red]--dry-run is only supported for the macos-user runtime.[/bold red]  " +
					"Choose a Seatbelt setup (`--setup seatbelt-yolo-account` or `--setup seatbelt-self`) to use it.")
			return 1
		}
		// Container backends need a flake to build the image from. A missing repo
		// root is FATAL rather than a degraded launch on a stale image: running the
		// wrong environment silently is the failure this refuses. reporoot.Resolve
		// already found nothing here (env → beside-the-binary bundle → staged
		// bundle all missed), so print the same actionable fix the resolver would
		// and exit.
		if !repoRootOK {
			reason := "yolo found no complete set of build files next to the yolo program. " + reporoot.ReinstallSteps
			if repoRes.Error != nil {
				reason = repoRes.Error.Error()
			}
			o.pr(o.Stderr).print("[bold red]yolo cannot find its build files (the Nix recipe it builds each jail from).[/bold red]\n" + reason)
			return 1
		}
		// Having found the flake, say WHICH one and what selected it, before
		// anything expensive and before the skew gate below — so a refusal reads
		// as an explanation of the line above it rather than a surprise.
		o.reportFlakeSource(repoRes)
		// Then refuse to build an image from source THIS binary was not built
		// from. The image half of yolo redeploys itself on every launch and the
		// host half never does, so a commit that moves a host↔jail contract leaves
		// the machine skewed by default — see refuseOnSourceSkew for what that
		// costs when it is discovered at boot instead of here.
		skewSp := o.Perf.Span("launch.source_skew")
		skewed := o.refuseOnSourceSkew(repoRoot)
		skewSp.End()
		if skewed {
			return 1
		}
	} else if !repoRootOK && !o.DryRun {
		// THE MACOS-USER ARM, which used to be conditional on `packages:` and is not
		// any more. Every launch on this backend is materialized by a host-side `nix
		// build` against this flake — the FLOOR alone is everything darwinpkg.FloorNames()
		// lists, before the user declares anything — so the repo is exactly as required
		// here as it is for an image build.
		//
		// Un-gated, the launch reached darwinpkg.Materialize with repoRoot "", which
		// left exec.Cmd.Dir empty — so nix inherited the CALLER's cwd and resolved a
		// flake from the user's own workspace. Measured 2026-09-03: the failure reads
		// `path "<workspace>" is not part of a flake`, naming a directory the user
		// never pointed yolo at and never mentioning the repo root that is actually
		// missing. Worse than the confusing message: if the workspace HAPPENS to be a
		// flake, nix evaluates THAT one — an unrelated project's flake, on the one
		// backend whose build step runs unconfined as the invoking user
		// (docs/reference/macos-user-nix-and-features.md, TM-D1 / Vector B).
		//
		// --dry-run stays exempt because it materializes nothing (RunMacosUser
		// returns before the nix build, with darwin=nil), and refusing a plan render
		// would hide the very plan a user asked to inspect.
		reason := "yolo found no complete set of build files next to the yolo program. " + reporoot.ReinstallSteps
		if repoRes.Error != nil {
			reason = repoRes.Error.Error()
		}
		o.pr(o.Stderr).print("[bold red]yolo cannot find its build files (the Nix recipe it builds each jail from).[/bold red]\n" +
			"The macos-user backend builds its tools from the yolo-jail flake with native\n" +
			"nix — the core set every jail gets (git, node, mise, ripgrep, …) as well as\n" +
			"anything in [bold]packages:[/bold] — so it needs the flake even when you declare nothing.\n\n" + reason + "\n\n" +
			"[dim]`yolo run --dry-run` still works with no repo: it prints the plan and builds\n" +
			"nothing.[/dim]")
		return 1
	}
	// THE PIN (pinnedexec.go, docs/reference/pinned-host-helpers.md "When it is resolved", PH-D3): every launch
	// that will start a host helper (a container launch always starts a keeper; macos-user starts its
	// own) resolves the host yolo it execs them from, once, here, before anything is spawned. An
	// attach starts nothing the keeper holds, but its own context injector self-execs, so it needs one
	// too (PH-D7). A launch with no host yolo in its bundle refuses naming the reinstall step. A dry
	// run starts no helper and resolves none; a missing repo root was refused above.
	if repoRootOK && !o.DryRun {
		pinSp := o.Perf.Span("launch.pin_helper")
		err := o.resolveHelperPin(repoRoot)
		pinSp.End()
		if err != nil {
			o.pr(o.Stderr).print("[bold red]" + HostPinRefusal + "[/bold red]\n" + richtext.Escape(err.Error()))
			return 1
		}
	} else if repoRootOK && o.MacosUserArm != nil {
		// A macos-user dry run starts nothing, but its plan names the yolo it would stage (the pin's
		// file), so it pins best effort; one it cannot pin shows in the plan as the missing source.
		pinSp := o.Perf.Span("launch.pin_helper")
		_ = o.resolveHelperPin(repoRoot)
		pinSp.End()
	}

	// --- Phase 2: pack staging, BEFORE the backend dispatch ---
	//
	// THE ORDERING IS THE FIX (B-0). Staging used to live inside runContainer, which
	// the macos-user branch below returns before ever reaching — so that backend was
	// handed no YOLO_PACK_ROOT and its RunDarwinBootstrap loops (LoadJailPacks →
	// ConfigurePackSurfaces → RunPackHooks) iterated an empty list on every launch. Not
	// an error, not a warning: a backend that looked provisioned and configured nothing.
	//
	// Staging is host-side work that no backend owns — it resolves the user's `packs`
	// entries, copies their trees, and prunes the ones that left the config — so it
	// belongs above the dispatch rather than inside one arm of it. Every backend that
	// renders pack surfaces now gets the same staged set from the same call, which is
	// what makes "a pack works on macos-user" a property of the pipeline instead of a
	// second implementation. Pinned by TestPacksAreStagedBeforeBackendDispatch.
	//
	// THE HOME FIRST (legacyhome.go, named-setups-plan.md SUP-D9/SUP-D21): every setup has its own
	// home under .yolo/setups/<name>, and a legacy .yolo/home moves there once no jail of the
	// project runs. Here the move is only PLANNED (selectHome mutates nothing, and binds the path
	// the move will produce); each arm performs it (commitHome) once the launch is committed,
	// after the config approval, the image build and the pack, patch and provider refusals, and
	// before the first write into the home, so a declined or failed launch moves nothing. A dry
	// run moves nothing either: it names the home a launch would bind now. Pinned by
	// TestLaunchMovesTheLegacyHomeAndBindsTheSetupsHome, TestADeclinedLaunchLeavesTheLegacyHomeInPlace
	// and TestEveryArmCommitsTheHomeBeforeItWritesIt.
	//
	// selectHome may take the project lock (holdHomeLock), and selectFreshHome this jail's launch
	// lock, so their releases are deferred first, for every return from here on. Idempotent.
	//
	// --fresh-home replaces the selection whole (freshhome.go, SD-D14): a new, empty home, and no
	// legacy move, since that launch never touches the usual home. Pinned by
	// TestFreshHomeLaunchBindsANewEmptyHome.
	defer o.releaseLaunchLock()
	defer o.releaseHomeLock()
	// A JAIL UNDER THE LEGACY NAME refuses the launch first (legacyjail.go, SUP-D10): it holds the
	// legacy home, and this launch's jail name is not its name, so nothing below would find it. A
	// fresh-home launch is refused too, since it would start a second jail of the project beside it.
	homeSp := o.Perf.Span("launch.select_home")
	if !o.DryRun && o.refuseLegacyJail() {
		homeSp.End()
		return 1
	}
	switch {
	case o.FreshHome:
		if !o.selectFreshHome() {
			homeSp.End()
			return 1
		}
	case o.DryRun:
		o.homeState = o.currentHome()
	default:
		o.selectHome()
	}
	// The no-link check the chosen home is bound by pathname after (SUP-D30): a link the jail left
	// at `.yolo/setups`, the setup's directory or its home is refused as one at `.yolo` is above.
	if linked := linkedWorkspaceState(o.Workspace, o.homeDir()); linked != "" {
		homeSp.End()
		o.refuseLinkedState(linked)
		return 1
	}
	homeSp.End()
	// THE JAIL NAME (jailname.go, SUP-D2): the setup-qualified name every per-run key below is
	// keyed by, so two setups of one project never share a container, keeper or pack tree.
	cname := o.jailName()
	o.stagingCfg = cfg
	// Each arm takes the workspace launch lock where it first touches what the workspace's
	// launches share (holdLaunchLock); this is the release for every return that does not reach
	// an arm's own, earlier one. Idempotent.
	defer o.releaseLaunchLock()
	// And the session lock a container arm takes (sessionlock.go), released at every return:
	// auto-capture runs this pipeline in-process, so a process exit is not the only release.
	defer o.releaseSessionLock()
	defer o.closeMCPOutcomeReader()
	// And every loopback port this launch reserved and did not hand on (servedaddresses.go), for
	// the same reason: a refused launch, a dry run, an attach.
	defer o.releaseReservedPorts()
	// And a macos-user launch's place at its key (keeperspawn.go): the arrival lock it still holds and
	// its session record, at every return before its quit removes them.
	defer o.endMacosUserKeying()
	// THE HERDR PANE's slot, made here, before any signal arm exists, so an arm's teardown can
	// release it from its own goroutine. Each arm registers into it only once its arm is
	// installed, just before its session starts, and releases it when the session returns
	// (herdragent.go's WHEN); this defer covers every other return.
	o.herdr = &herdrPane{}
	defer o.releaseHerdrAgent()
	if !o.DryRun {
		o.waitForConcurrentLaunch(cname)
	}
	earlyReady, earlyOK := o.beginEarlyConfigApproval(cfg, rt, cname)
	if !earlyOK {
		return 1
	}
	var staged stagedPacks
	fastSp := o.Perf.Span("attach.fast_pack_path")
	if fastStaged, diff, reason := o.tryFastWarmAttachPacks(cname, rt); reason == "" {
		fastSp.EndWith(append([]perf.Attr{{Key: "outcome", Value: "fast"}}, receiptSpanAttrs(diff.receipt)...)...)
		staged = fastStaged
		o.fastAttached = true
		o.fastAttachDiff = diff
	} else {
		fastSp.EndWith(append([]perf.Attr{{Key: "outcome", Value: "fallthrough"}, {Key: "reason", Value: reason}}, receiptSpanAttrs(diff.receipt)...)...)
		o.refreshPacks()
		if !earlyReady {
			if _, ok := o.beginEarlyConfigApproval(cfg, rt, cname); !ok {
				return 1
			}
		}
		stagedOK := o.withPhaseSpan("launch.stage_packs", "Staging packs", func(sp *perf.Span) bool {
			o.fastPath.reset()
			defer func() { sp.EndWith(fastpathAttr(o.stageFastPathOutcome())) }()
			var ok bool
			if rt == "macos-user" || o.NeverAttach || o.earlyApproval != nil {
				staged, ok = o.stageRunPacks(cname)
			} else {
				staged, ok = o.resolveRunPacks(cname)
			}
			return ok
		})
		if !stagedOK {
			return 1
		}
	}
	// THE LAUNCH GUARD (launchguard.go, JL-D75), from the moment there is a pack tree to lose: a
	// signal before the keeper's spawn ends the launch through it, which discards what no container
	// holds and gives the terminal back, where the default action ran no cleanup at all. The
	// keeper's arm or an attach's takes over from it; this is its retirement at every other return,
	// after the discard below.
	if rt != "macos-user" { // parity: HonoredBy — macos-user's own arm (macosuserarm.go) ends a signaled launch through Run's defers, the tree's discard among them, from its first host service on, and a launch that spawns the workspace's keeper hands it the tree (JL-D86); before that arm, at its config prompt, a signal still leaves the tree for the reaper (JL-D75)
		o.armLaunchGuard(cname, rt)
		defer o.endLaunchGuard()
	}
	// Register cleanup before a post-stage refusal or remote-delta question can return.
	defer o.discardUnheldPackTree(cname)
	if !o.recheckEarlyConfigApproval(cfg, rt, staged.packs) {
		return 1
	}
	staged.hostImportExclusions = selectedHostImportExclusions(hostImportExclusions, staged.packs)
	// THE repo_instructions MODE, resolved once and handed to every staged pack, above the dispatch so
	// the argv rewrite below and both arms read one selection (repoinstructions.go).
	pinsSp := o.Perf.Span("launch.prepare_pack_pins")
	if !o.applyRepoInstructions(cfg, rt, staged.packs) {
		pinsSp.End()
		return 1
	}
	o.launchMCPSelection = o.snapshotLaunchMCPSelection(cfg, rt)
	// And so does the --with-credentials grant file it staged (jailgrant.go, ES-D37).
	defer o.discardUnheldJailGrant(cname, rt)

	// THE FORK PINS, made for a fork the lock does not pin yet (never moved: FP-D18) and disclosed
	// above the dispatch, so every backend and an attach say which revision each source-built
	// program is at (OQ-FP6, forkbuild.go).
	o.forkPinned = o.noteForkPins(staged.packs, rt)
	// THE PACK-TREE PROGRAMS are pinned on the fresh-launch path alone, just before the slot
	// (addPackTreePins, packtreepins.go): their digest reads each source directory whole, which an
	// attach and a dry run never do (docs/design/pack-buildable-programs.md §10).
	// THE DEV OVERRIDES (programoverrides.go) build a pack-tree program from the user's checkout, with
	// those pins; one naming any other program is refused here, before anything is built (BG-D19).
	if o.refuseNonPackTreeOverrides(staged.packs) {
		pinsSp.End()
		return 1
	}
	// THE PATCHED EXTENSIONS' block, above the dispatch beside the forks', and for its reason: every
	// backend and an attach say what each one is at (docs/reference/pi-extensions.md §10).
	o.patchedTrees = o.notePatchedTrees(staged.packs)
	// Cached-good recovery covers forks and extensions alike, so it reads both sets.
	if !o.selectCachedGood(rt) {
		pinsSp.End()
		return 1
	}

	// THE ARRIVAL AT A macos-user KEY (keeperspawn.go's arriveMacosUser; docs/design/
	// docs/reference/jail-keeper.md JL-D44), before the channel composes, because a launch that
	// joins the workspace's keeper composes against its roster: the keeper's caller tokens, its
	// doorways' addresses and its launch-owned services, so every session of the workspace points
	// its agents at the one set. An unkept key refuses here, before anything is asked or started.
	if !o.arriveMacosUser(rt, cname) {
		pinsSp.End()
		return 1
	}
	pinsSp.End()
	// PACK LAUNCH FLAGS, ABOVE THE DISPATCH — the same B-0 move pack staging made, for
	// the same reason. The injection used to sit inside runContainer, which the
	// macos-user arm returns before reaching, so on that backend a pack's declared
	// launch flags did nothing at all. copilot's `--yolo` was a 100% drop — it had no
	// config half to fall back on (it was a plain `launch` contribution then and is an
	// autonomy posture's now, which changes where it is declared and not whether it is
	// injected); claude's `--dangerously-skip-permissions` fell back to
	// defaultMode: acceptEdits, which auto-accepts EDITS and not Bash or WebFetch.
	//
	// THE STAGED SET, and the EFFECTIVE PROFILE TABLE with it — both read off staging,
	// which is why this sits BELOW stageRunPacks rather than above it. When the
	// injection moved up out of runContainer, staging had not moved yet, so this line
	// took packload.Embedded(): it was the only pack set in scope, and "what yolo ships
	// is what a bare `yolo -- <bin>` gets" was the cheapest true sentence available. It
	// stopped being the right sentence the moment staging hoisted: the embedded set is
	// NOT what the jail runs, the staged set is, and the difference is every configured
	// pack — whose declared launch flags an embedded-set injection drops, silently. It
	// is also the set the jail's own alias fold reads (LoadJailPacks over the staged
	// tree), so using it here is what keeps the two spellings of one launch — the
	// interactive alias and `yolo -- <bin>` — from disagreeing; they agree by
	// construction rather than by both folding the same table. (The injection took a
	// profile table until OQ-PT8 shrank the kind: profile bodies no longer carry launch
	// flags, so there is no variant table left to fold, and the parameter is gone rather
	// than accepted-and-ignored.)
	//
	// Guarded on len>0 so the empty case still reaches each arm's own default (a bare
	// `yolo` is bash in a container and an interactive zsh natively); injecting into an
	// empty argv would invent a binary neither arm asked for.
	//
	// THE CHANNEL, composed once here — the third B-0 hoist, after the pack trees and the
	// launch flags. The effective profile table YOLO_USE_PROFILES carries is one part of
	// what a profile launch composes; the pack env fold, the composed provider table, the
	// provider env vars and the hydrated env_sources are the rest, and every one of them
	// used to be composed inside the container arm, which this branch returns before
	// reaching. internal/cli/run/profilechannel.go is the whole story; what matters here
	// is that both arms below consume THIS value, so `yolo -p zai -- claude` composes the
	// same environment on a container and on a native sandbox instead of composing it
	// twice (or, on one of them, not at all).
	chanSp := o.Perf.Span("launch.channel")
	channel, err := o.launchChannel(cfg, staged.packs)
	chanSp.End()
	if err != nil && o.fastAttached {
		// The running jail's packs cannot compose this entry's channel (e.g. a profile
		// added since boot): fall back to full refresh and staging so attachExisting's
		// skew disposition (settleAttachSkew) handles it with diff and restart prompt.
		var ok bool
		staged, channel, ok = o.fallbackFromFastAttach(cfg, rt, cname, hostImportExclusions)
		if !ok {
			return 1
		}
	} else if err != nil {
		// The composed provider table is the one thing a launch cannot disagree with
		// itself about, so a composition that refuses refuses HERE — above the backend
		// dispatch, before either arm starts a thing. printProviderRefusal is the same
		// renderer the credential pre-flight uses, so both refusals read alike.
		o.printProviderRefusal([]string{"Refusing to launch: " + err.Error()})
		return 1
	}
	// THE --with-credentials GRANT, resolved over that one composition (jailgrant.go; OQ-ES5's jail
	// half): above the dispatch, so an unknown provider refuses at every backend before either arm
	// starts a thing, in the words the host refuses it with, and an attach below compares the same
	// resolution against what the running jail holds.
	grantSp := o.Perf.Span("launch.jail_grant")
	err = o.resolveJailGrant(channel)
	grantSp.End()
	if err != nil && o.fastAttached {
		var ok bool
		staged, channel, ok = o.fallbackFromFastAttach(cfg, rt, cname, hostImportExclusions)
		if !ok {
			return 1
		}
		grantSp = o.Perf.Span("launch.jail_grant")
		err = o.resolveJailGrant(channel)
		grantSp.End()
	}
	if err != nil {
		o.printProviderRefusal([]string{"Refusing to launch: " + err.Error()})
		return 1
	}
	if o.WarnUnknownYOLOEnv != nil {
		o.WarnUnknownYOLOEnv(knownLaunchYOLOEnvNames(staged.packs, channel), o.Stderr)
	}
	// THE ARCHAEOLOGY RECORDS (launchcontext.go), to launch.log alone: the jail, each agent's
	// profile and where it came from, what changed since the previous launch, and the captured
	// edits the boot re-applies. Here, once the channel has composed from the same fold, and on
	// every backend and an attach alike.
	recordCtxSp := o.Perf.Span("launch.record_context")
	o.recordLaunchContext(cfg, staged.packs, staged.root, cname, rt)
	recordCtxSp.End()
	injectedArgs := o.Args
	if len(injectedArgs) > 0 {
		injectedArgs = o.injectLaunchFlagsDisclosed(staged.packs, injectedArgs)
	}
	// A SHARED NETWORK, SAID (OQ-NC3): above the dispatch for the launch flags' reason, so every
	// arm and an attach print it from here (sharednetwork.go).
	noteNetSp := o.Perf.Span("launch.note_network")
	o.noteSharedNetwork(cfg, rt)
	o.notePodmanMacHostNetwork(cfg, rt)
	// Non-native setups disclose the inert grant without touching a machine.
	if rt != "macos-user" { // parity: NotApplicable — podman-workloads is inert outside Seatbelt; the native gate runs under its signal arm
		_, _, refused := o.podmanWorkloadsForLaunch(rt, cfg)
		if refused {
			noteNetSp.End()
			return 1
		}
	}
	noteNetSp.End()

	// THE JAIL-DAEMON PAYLOAD, composed once here — the fourth B-0 hoist, after the pack
	// trees, the launch flags and the channel, and for the same reason as every one of
	// them: it was composed INSIDE the container argv assembler, which this dispatch's
	// native arm returns before reaching.
	//
	// What that cost is stated in docs/reference/macos-user-nix-and-features.md and it is
	// the DEFAULT configuration rather than an edge case: `packs/claude` `needs` both
	// `openai-auth` and `wire-bridge` unconditionally, so a bare `"packs": ["claude"]`
	// selects two jail daemons, and on macos-user the payload naming them was never
	// composed at all — the endpoint was published and ACL-granted with nothing listening,
	// and `CODEX_REFRESH_TOKEN_URL_OVERRIDE` pointed at a dead port. Neither arm said so.
	//
	// BOTH ARMS CONSUME THIS VALUE: the container arm threads it onto the argv as
	// `-e YOLO_JAIL_DAEMONS=` (assembleInput.jailDaemons), and the native arm splits it
	// (loopholes.JailDaemonsRunIn) into the daemons its Seatbelt guest runs — handed to the
	// guest's supervisor, OQ-DP8/OQ-DP9 — and the ones it declines BY NAME.
	daemonsSp := o.Perf.Span("launch.jail_daemons")
	jailDaemons := o.jailDaemonsFor(cfg, rt, staged.packs)
	// None under the seal (seal.go): a fork build runs no loophole and no pack service.
	if o.Sealed {
		jailDaemons = nil
	}
	daemonsSp.End()

	// macos-user native branch: route to the injected handler,
	// which wires internal/macosuser (SBPL sandbox, dscl provisioning, the
	// sandbox-exec launch) + the darwinpkg streaming-build materialize adapter.
	// Falls back to an actionable error if the front door didn't inject it.
	if rt == "macos-user" { // parity: HonoredBy — macos-user routes to its native Seatbelt/dscl launcher here; container backends continue to container assembly below
		o.noteRecoveryHatches(rt, false) // recoveryscope.go: what each set hatch reaches here, forks alone (PF-D97)
		if o.MacosUserRun == nil {
			o.pr(o.Stderr).print(
				"[bold red]macos-user runtime handler not wired.[/bold red]  " +
					"This build cannot launch the native macOS backend.")
			return 1
		}
		// A SEALED LAUNCH IS A FORK'S BUILD (FP-D24; seal.go's runSealedMacosUser), and it crosses
		// nothing this arm hands a session: it returns here, before the first crossing site below.
		if o.Sealed {
			if !o.commitHome() { // the build's sidecar home is written; legacyhome.go commitHome
				return 1
			}
			return o.runSealedMacosUser(cfg, rt, repoRoot, staged, injectedArgs, channel)
		}
		if msg := o.refuseUnsupportedMiseStore(o.Setup.Name); msg != "" {
			o.pr(o.Stderr).printf("[bold red]%s[/bold red]", msg)
			return 1
		}
		// THE CONTEXT MOUNTS, first on this arm (docs/reference/context-mounts.md#tests-and-mac-probes):
		// each declared one this backend can deliver becomes a root-owned link plus Seatbelt
		// rules — or, for a pack's single-file `mount`, a copy the context tree composed below
		// carries (CX-D25) — and one it cannot ends the launch HERE, naming each, before the
		// approval prompt, a host service or any staging — a refusal says what to do before the
		// launch asks anything else (DP-D15). A --dry-run refuses too: its plan would describe a
		// launch that cannot happen. No `mounts` key and no pack `mount` decides nothing.
		// THE WORKSPACE'S MOUNTS (oq-cx-symlink; RC-D24's writable requests among them) are planned
		// here, before the gate approves them, at the destinations the gate's own read would give,
		// so their siting refuses before anything is asked; the gate below must then approve
		// exactly this set, or the launch refuses (sameWorkspaceMounts).
		var plannedWritable []config.WorkspaceMount
		if !o.DryRun {
			o.workspaceMounts = o.pendingWorkspaceMounts()
			plannedWritable = o.workspaceMounts
		}
		ctxLinks, ctxCopies, ok := o.planMacosUserCtxMounts(cfg, staged.packs)
		if !ok {
			return 1
		}
		// THE CACHE RELOCATIONS, beside them and for the same reasons (macosuserrelocations.go;
		// docs/reference/cache-relocation.md): each user-scope `cache_relocations` entry becomes a link
		// the bootstrap lays at ~/.cache/<subdir> plus Seatbelt rules on its target, and one this
		// backend cannot deliver refuses here, before anything else is asked. Read from the USER
		// config alone (config.LoadCacheRelocations) — never cfg, the merged config, whose
		// workspace half the agent can write — and none under the seal.
		if !o.DryRun && !o.recordEarlyConfigApproval(cfg, rt, cname, staged.packs) {
			return 1
		}
		cacheRelocs, ok := o.planMacosUserCacheRelocations(ctxLinks)
		if !ok {
			return 1
		}
		// THE PACKAGE-CACHE ALIAS on this arm (hostcasalias.go's planMacosUserHostCAS; OQ-BF11,
		// MMP-D12), decided after the relocations it must not undo. The MODE is its input: only
		// the run-as-you mode shares a host cache, and the account mode every launch runs today
		// declines each store. Never a refusal — a decline leaves the sandbox its own copy.
		hostCAS := resolveMacosUserHostCAS(o.planMacosUserHostCAS(o.MacosUserMode, cacheRelocs),
			o.macosUserHostCASFacts(o.MacosUserMode, cacheRelocs))
		// (a bare `yolo` opens an interactive login zsh in the sandbox).
		agentArgv := injectedArgs
		if len(agentArgv) == 0 {
			agentArgv = []string{"/bin/zsh", "-l"}
		}
		var homeOverlay macosuser.HomeOverlay
		if !o.DryRun {
			// Every native sandbox invocation is a fresh launch: the branch is committed here,
			// after the config approval and before the payload it approved is prepared.
			o.InvocationScope.commitBranch("launch", cname)
			o.skillImportGatePassed = true
			if !o.prepareFreshSkillPayloads(cname, rt, staged) {
				return 1
			}
		}
		// What the gate granted, on the payload and channel composed above from the approval
		// record (recomposeForApprovedGrants), as the container arm does after its gate.
		if channel, jailDaemons, err = o.recomposeForApprovedGrants(cfg, rt, staged.packs, channel, jailDaemons); err != nil {
			o.printProviderRefusal([]string{"Refusing to launch: " + err.Error()})
			return 1
		}
		// A DOORWAY WHOSE HOST SERVICE THE PLACEMENT RULE REFUSES refuses the launch here, before the
		// keeper's spawn, a join or any host service (doorwayplacement.go, HS-D34): opened, it would
		// answer every request ServiceUnreachable. A dry run is refused too, as the launch would be.
		if err := o.refusePlacementOfJailDoorways(rt, cfg, staged.packs, jailDaemons); err != nil {
			o.pr(o.Stderr).printf("[bold red]Refusing the macos-user launch: %s[/bold red]", err.Error())
			return 1
		}
		if !o.DryRun && !sameWorkspaceMounts(plannedWritable, o.workspaceMounts) {
			o.pr(o.Stderr).print("[bold red]The workspace config's mounts changed while yolo " +
				"was reading it, so the mounts planned for this launch are not the ones just approved. " +
				"Nothing was launched.[/bold red]\n[dim]Launch again: the config-change prompt shows the " +
				"mounts as they are now.[/dim]")
			return 1
		}
		// THE OFFERED TIER (disk-footprint.md "Triggers and defaults"'s trigger), on this arm too: beside
		// the approval prompt, while the terminal is still ours and before any setup, reading
		// what the last launch's housekeeping pass measured. Its answer goes to this launch's
		// slot (startMacosUserHousekeeping, below). A dry run starts no slot, so it offers nothing.
		var consent reclaimConsent
		if !o.DryRun {
			consent = o.maybeOfferReclaim()
			o.maybeWarnLowHeadroom()
		}
		// Same notice as the container paths: a brand-new macos-user user has no packs
		// either, and the native backend is where a "where is my agent?" is hardest to
		// diagnose (no image, no provisioning output to read back).
		o.warnIfNoPacks()
		// And a store-maintenance problem, once and with its next step (never on a healthy run).
		o.noteStoreHealth()
		// And what repo_instructions did, or could not do, to each agent's repository files (IF-D5).
		o.discloseRepoInstructions(staged.packs)
		// And each off-switch loophole the config keeps off (LC-D3), beside it for the same reason.
		o.noteLoopholesOff(cfg)
		// Validate the exact host-service settings this fresh native launch will use before
		// capture/provisioning can execute pack code. The frozen plan is later consumed by
		// the session or its keeper, after the ordinary execution disclosure.
		if !o.DryRun && !o.Sealed && (o.macosUserKey == nil || o.macosUserKey.joined == nil) &&
			len(o.plannedLoopholeNames(rt, cfg)) > 0 {
			settingsSet := loopholes.NewHostSet(loopholes.LaunchBlock(cfg)).WithPackFreeHTTPProxies(cfg, o.Workspace)
			allowSettings := o.loopholeAllow(rt, cfg)
			o.discloseSettingsCheckHostExec(staged.packs, settingsSet, cfg, allowSettings)
			if !o.prepareLoopholeSettingsForStart(settingsSet, cfg, allowSettings) {
				o.pr(o.Stderr).printf("[bold red]Refusing to launch: %s[/bold red]",
					richtext.Escape(o.startupRefusal.Error()))
				return 1
			}
		}
		// AUTO-CAPTURE ON THIS ARM TOO (OQ-PD18; install-capture.md hand-off H4): every selected
		// `via: "installer"` program the machine's store has no darwin entry for is captured now,
		// by the macos-user capture act, so this launch stages it below (macosUserCaptures) and
		// every later one, in any workspace, materializes it instead of downloading. Every
		// invocation here is a fresh launch, so there is no attach to keep it off. HERE, after the
		// config-change approval and before this arm's signal arm, host services and launch lock:
		// a capture is a whole launch of its own (a nested pipeline), which arms, starts and locks
		// its own. Never on a dry run, which captures nothing; never in a capture's own launch,
		// whose CapturesDir is "" (autoCaptureBins); and never for a launch the backend's own first
		// steps, its preconditions and the account home's hold, are about to refuse
		// (autoCaptureMacosUser). It cannot fail this launch.
		if !o.DryRun {
			captureSpan := o.Perf.Span("launch.auto_capture")
			o.autoCaptureMacosUser(staged.packs, captureSpan)
			captureSpan.End()
		}
		// THE FORK BUILDS AND THE PATCHED EXTENSIONS, ON THIS ARM TOO (docs/reference/patched-forks.md
		// PF-D97, FP-D25; docs/reference/pi-extensions.md §11): every selected fork, plain or patched,
		// and every patched extension a jail is delivered, is readied for the sandbox's darwin platform
		// by the container path's own slot sequence (runForkBuildSlotAndRefusals), both halves, and a
		// patch failure or a missing patched build refuses here as it does there. HERE for the
		// auto-capture's reason, just above: a build is a sealed launch of its own, which arms,
		// starts and holds its own, so it runs after the config-change approval and before this
		// arm's signal arm and host services. Before the capture store is staged below, which stages
		// each key this slot hands (macosUserCaptures). A dry run builds nothing; its line says so
		// (dryRunForkDeliveries, dryRunTreeDeliveries). And, as the auto-capture, never for a launch the backend's own
		// first steps are about to refuse (macosUserPreflight): on a Mac where `yolo macos-setup`
		// never ran the build act would fail and the launch refuse for a missing program, where the
		// backend's refusal names the setup. Skipped silently, the backend's refusal follows.
		if o.DryRun {
			hostskills.PrintSourcedSkillLaunch(o.pr(o.Stderr).rt, staged.packs)
			o.dryRunForkDeliveries()
			o.dryRunTreeDeliveries()
		} else if o.macosUserPreflight() {
			o.addPackTreePins(staged.packs, rt)
			if code := o.runForkBuildSlotAndRefusals(cfg, rt); code != 0 {
				return code
			}
			o.refreshHostSharedPrograms(staged.packs)
		}
		// THE MACOS-USER ARM (macosuserarm.go; JL-D40), from here to the last teardown below. A
		// signal before the session ends the launch at its next step boundary, so every deferred
		// teardown runs — the host services, the doorways, the launch-owned services and, inside
		// the backend, the session's env files and guest supervisor — where Go's default action
		// used to end the process past all of them; during the session it is RunAgent's shape.
		// Installed below the config-change prompt, where a Ctrl-C still ends the launch at once,
		// and above the first host service. Its disarm is deferred FIRST of this arm's, so it
		// outlasts every teardown and the timing report.
		// THE LEGACY HOME MOVES HERE (legacyhome.go commitHome): every refusal above has passed, and
		// the first host service, the credential view and the session's env files write in the home.
		if !o.DryRun && !o.commitHome() {
			return 1
		}
		// THE UNIFIED WORKSPACE HOME (unifyhome.go, UHG-D5): straight after commitHome, so a refused
		// launch wrote nothing, and before the first host write into the slice (the credential view,
		// the env files). A sealed build returned above and composes nothing; unifyHome itself skips
		// a dry run. It never refuses the launch.
		unifySpan := o.Perf.Span("launch.unify_home")
		o.unifyHome(cfg, o.homeDir(), staged.packs, rt)
		unifySpan.End()
		arm, disarm := o.armMacosUser()
		arm.SetLiveAnchors(o.launchID(), false)
		defer disarm()
		// Acquire after arming signals; release after session/keeper teardown and before disarm.
		pmwReady, pmwActive, pmwRefused := o.podmanWorkloadsForLaunch(rt, cfg)
		if pmwRefused {
			return 1
		}
		if pmwReady.Release != nil {
			defer func() {
				if err := pmwReady.Release(); err != nil {
					o.pr(o.Stderr).print(err.Error())
				}
			}()
		}
		// THIS ARM'S TIMING REPORT (docs/reference/perf-logging.md): once the backend has
		// returned and every teardown deferred below has run, so their shutdown spans are in
		// it, as the container arm reports after its own chain. Only for a launch that reached
		// the dispatch or that a signal ended: a refusal before it prints the refusal alone.
		dispatched := false
		defer func() {
			if dispatched {
				o.emitTimingReport(rc, cname, rt)
			}
		}()
		// THE HOST SERVICES, on this arm too — the WHOLE set, through the same spawn
		// boundary the container path uses.
		//
		// WHAT THIS REPLACED, AND WHAT IT WAS RIGHT ABOUT. Until now this arm started ONE
		// service (the OpenAI credential broker, through startOpenAIAuthDisclosed) and
		// handed notePackLoopholesInert withoutOpenAIAuthPack, so the one pack whose
		// service DID start was not also reported inert. That scoping is correct for a
		// SUBSET and is an underclaim for the full set: the exec disclosure must name every
		// daemon about to run, and a pack reported inert while its daemon starts is the
		// same untruth with the sign flipped. Both halves therefore take the whole pack set
		// now, and the pairing stays complementary by construction rather than by two
		// filters agreeing.
		//
		// NOTHING HERE NEEDED A REACHABILITY MEASUREMENT, which is why the subset was all
		// that was left to generalise. sharesLauncherNetns is true for this backend by
		// CONSTRUCTION (loopholesruntime.go), so every loopback-TLS daemon publishes
		// 127.0.0.1 and the sandbox — an ordinary child of this process on this process's
		// own network stack — dials the listener's own loopback; the Seatbelt profile
		// contains no network operation at all. The credential boundary that a 0600
		// endpoint file raises across the uid split is answered in code:
		// macosuser.EndpointGrantCommands grants the sandbox account read on the file and
		// search on its directory, staged by BuildRunPlan for every endpoint variable this
		// launch carries.
		//
		// IT IS ROUTED THROUGH startLoopholesDisclosed, and that is the generalisation
		// rather than a tidier spelling of it. The paragraph this replaced said the wrapper
		// was not used because "disclosure inseparable from the SPAWN stopped being free
		// here" once this arm spawned pack code of its own — which argued for a second
		// boundary while the arm started a second, smaller set. With one set there is one
		// boundary, and inheriting it is strictly stronger than restating the ordering:
		// notePackHostExec cannot be separated from the spawn by any later edit to this
		// arm. The READ half is still printed by this arm itself, below the context-tree
		// composition (notePackHostAccess).
		//
		// Placing the inert REPORT beside warnIfNoPacks is still the honest choice for it:
		// both answer "what will this launch not do for you". What it has left to say here
		// is the PLATFORM axis alone — a backend that starts every host service has no
		// backend-shaped reason left, which is why loopholeinert.go no longer has a
		// macos-user case.
		//
		// ⚠ NEVER EXECUTED ON HARDWARE. Every line of this is pinned by unit tests and none
		// of it has run on a Mac; the self-hosted arm64 runner
		// (docs/reference/mac-actions-runner.md) is where that changes.
		// ONE AGENT'S LAUNCH ENV: this backend runs one command under one session env file,
		// so the credential gate's per-agent half can reach only the program this invocation
		// starts (launchEnv's doc; noteMacosUserCredentialScope says so on the terminal).
		launched := filepath.Base(agentArgv[0])
		launchEnv := channel.launchEnv(launched)
		// THE SESSION'S --with-credentials GRANT (jailgrant.go, ES-D32): on the launch env, which
		// this backend writes into the root-owned per-session env file, and never through the
		// channel, whose per-agent half the arm also writes in this launch's home below.
		o.jailGrant.applyTo(launchEnv)
		o.heldGrant = o.jailGrant
		// THE SETUP, told to the session (setup.EnvVar; named-setups-plan.md SUP-D4): YOLO_SETUP
		// is both the user's override and the session's fact, so a launch nested in this session
		// selects the same setup. Set after composition so no pack env or env_sources entry can
		// replace the resolved session fact.
		launchEnv.Set(setup.EnvVar, o.Setup.Name)
		// THE HOME THIS LAUNCH BOUND (paths.HomeStateEnv; SUP-D34, SUP-D35), as the container argv
		// tells it, so the session's render keys its capture store to that home.
		launchEnv.Set(paths.HomeStateEnv, o.homeRel())
		// AN INERT GRANT-DECLARING LOOPHOLE IS NAMED in the session's environment, as the
		// container argv names it (loopholeInertEnv, plan PD-8), so its client says so.
		for k, v := range o.loopholeInertEnv(rt, cfg) {
			launchEnv.Set(k, v)
		}
		// A ZERO-GRANT-SKIPPED MEDIATED LOOPHOLE IS NAMED the same way (LG-D2), so its
		// client prints the §5 refusal and exits 64 without a running host daemon.
		for k, v := range o.loopholeNoGrantEnv(rt, cfg) {
			launchEnv.Set(k, v)
		}
		// THE GUEST'S HALF OF THE PAYLOAD (OQ-DP8, OQ-DP9; macosuserguestdaemons.go): the
		// daemons this sandbox runs, confined, and the ones it declines by name. The split
		// is loopholes.JailDaemonsRunIn, the same one the served set composed the channel
		// with, so what the agent was pointed at and what the supervisor starts are one set.
		guestDaemons, declinedDaemons := loopholes.JailDaemonsRunIn(rt, jailDaemons)
		// THE DOORWAYS OUTSIDE (HS-D15; macosuserdoorways.go): every credential doorway the
		// payload declares a host argv for opens on the Mac's loopback as this launch's own
		// listener, at the served address and caller token the channel composed its clients with.
		doorways := o.planMacosUserDoorways(rt, jailDaemons, staged.packs, channel)
		// A client that binds its daemon's caller token itself reads it from its own
		// environment, as it does from a container's shared channel: the Codex launcher's
		// auth.json writer binds the refresh doorway's, wherever that doorway runs.
		for k, v := range channel.guestSharedCallerTokens(loopholes.ServedJailDaemons(rt, jailDaemons), o.launchServices) {
			launchEnv.Set(k, v)
		}
		if bridgeURL := o.copilotBridgeURL(); bridgeURL != "" {
			launchEnv.Set(wirebridged.CopilotBridgeURLEnv, bridgeURL)
		}
		o.noteCredentialScope(channel)
		o.noteHeldGrant(grantMacosUserSession, launched, channelProfiled(channel))
		o.noteMacosUserCredentialScope(channel, launched)
		// THE PORT REMAPS (macosuserportrelay.go): planned once, so the relays this launch opens,
		// the plan a --dry-run prints and the port-key notice below read one answer.
		portPlan := o.macosUserPortPlan(rt, cfg)
		if o.DryRun {
			if m := o.macosUserKey; m != nil && m.joined != nil {
				arm.SetLiveAnchors(m.joined.LaunchID, true)
			}
			// A plan render starts nothing, so the spawn boundary is not crossed: there is
			// no host EXECUTION to disclose (a line saying otherwise would name daemons this
			// invocation will not run), and the inert half — the one about what the launch
			// will NOT do — prints on its own.
			//
			// THE ONE ENDPOINT A DRY RUN STILL NAMES is the credential service's, at the
			// path the spawn would publish, and it must not grow into a prediction of the
			// rest: with no handles to read paths off, predicting the others means a second
			// copy of startLoopholesMatching's selection, which is exactly the drift that
			// lets a report and a lifecycle disagree. It is named because the plan is read
			// to check the ACL grant it gets (macosuser.EndpointGrantCommands) — the one
			// thing a dry run is the right instrument for here.
			//
			// THE DIR IN THAT PATH IS A PLACEHOLDER. A live session publishes into a dir of its
			// own that its spawn creates (servicessession.go), so a plan render, which creates
			// nothing, cannot know its name; servicesSessionPlanDir names its shape.
			o.notePackLoopholesInert(rt, staged.packs, cfg)
			// WHAT IT WOULD RUN OUTSIDE THE SANDBOX, as the workspace's keeper's (§9.9.7), which holds
			// all of it: the keeper it would join and what that one holds, or each service and doorway
			// it would start and the keeper that would hold them. A key the launch would be refused at
			// refuses the dry run too (peekMacosUserKey).
			if !o.noteMacosUserKeeperDryRun(rt, cname, cfg, doorways, channel) {
				return 1
			}
			for _, r := range portPlan.relays {
				o.pr(o.Stderr).print(relayDisclosure("Would relay", r))
			}
			if m := o.macosUserKey; m != nil && m.joined != nil {
				// A JOIN names the keeper's own endpoint files, which every session of it is told.
				setRosterEndpoints(launchEnv, *m.joined)
			} else if openAIAuthLoopholeActive(cfg) {
				launchEnv.Set(hostServiceEnvVar(openAIAuthBrokerName),
					filepath.Join(servicesSessionPlanDir(cname, o.IsMacOS),
						openAIAuthBrokerName+paths.ServiceEndpointExt))
			}
		} else if m := o.macosUserKey; m != nil && (m.joined != nil || o.macosUserKeeps(rt, cfg, doorways)) {
			// THE WORKSPACE'S KEEPER HOLDS THEM (docs/reference/jail-keeper.md;
			// keeperspawn.go): every host service, doorway and launch-owned service this launch would
			// start outside the sandbox, for every macos-user session of the workspace. A fresh launch
			// discloses them and spawns it; a joining one names the keeper it joined and starts
			// nothing. Either way the sandbox is told the endpoints the keeper's roster names, which
			// every session of the workspace is told.
			var rec keeperRecord
			if m.joined != nil {
				if !o.joinMacosUserKeeper(rt, cname, cfg, staged.packs, jailDaemons, doorways) {
					return 1
				}
				rec = *m.joined
			} else {
				var status int
				var started bool
				rec, status, started = o.startMacosUserKeeper(arm, cfg, rt, cname, staged, jailDaemons, doorways, channel)
				if !started {
					return status
				}
			}
			arm.SetLiveAnchors(rec.LaunchID, true)
			setRosterEndpoints(launchEnv, rec)
			o.rosterEndpoints = rec.Endpoints
			if o.claudeCredentialView(rt, cfg) {
				launchEnv.Set(claudeview.SwitchEnv, claudeview.ResolvedValue(true))
				setClaudeSecurityCompatEnv(launchEnv, o.claudeSecurityCompatMode(rt, cfg))
			}
			// The keeper's endpoint files a session of the workspace granted already, which this
			// session's stage does not grant again, and the record of those its own stage grants.
			arm.setGrants(o.macosUserGrants(rec))
		} else {
			// NOTHING A KEEPER HOLDS (JL-D42): this launch runs as it always did, with no keeper and
			// no count, and lets the arrival lock go. It still records itself, so `yolo stop` from the
			// workspace ends it with every other session of it (JL-D44); the record never counts.
			o.releaseArrivalLock()
			o.recordKeeperlessSession()
			arm.SetLiveAnchors(o.launchID(), false)
			if !o.DryRun && o.packTree != "" {
				if err := writeLivePackTree(cname, o.packTree); err != nil {
					o.pr(o.Stderr).printf("Cannot record booted pack tree: %v. Run yolo again.", err)
					return 1
				}
				writeLiveLaunchID(cname, o.launchID())
				defer forgetLivePackTree(cname, o.packTree)
			}
			// THE SESSION'S OWN DIR, created by the spawn and removed by this teardown alone
			// (servicessession.go). Two sessions of one workspace used to share the dir the
			// workspace's cname selects, and this deferred teardown, which takes no container
			// guard, removed it under the other session (OQ-HD10's second run, measured).
			//
			// NO SPAWN GUARD HERE (HD-D4): a keeperless launch plans no host service a keeper would
			// hold, so this start runs none; the workspace's keeper takes the guard where its
			// sessions' host services start (keeper.go).
			sp := o.Perf.Span("launch.start_loopholes")
			handles, refused := o.startLoopholesDisclosed(cname, rt, cfg, staged.packs, jailDaemons)
			o.registerClaudeCredentialView(rt, cname, cfg)
			if refused == nil && !o.Sealed {
				if launchID := o.launchID(); launchID != "" {
					liveDir := macosuser.StagedLiveProgramsDir(cname, launchID, "")
					liveFilesDir := macosuser.StagedLiveFilesDir(cname, launchID, "")
					if macosuser.EnsureLiveProgramsDir(liveDir) == nil && macosuser.EnsureLiveFilesDir(liveFilesDir) == nil {
						if h, ok := o.startPackUpgradeDoorway(cname, rt, cfg, o.packUpgradeSocketsDir(rt, ""), liveDir, liveFilesDir, o.packTree); ok {
							handles = append(handles, h)
						}
					}
				}
			}
			sp.End()
			defer func() {
				sp := o.Perf.Span("shutdown.stop_loopholes")
				o.endServicesSession(handles)
				sp.End()
			}()
			// THE CREDENTIAL VIEW, opt-in until a Mac measures it (CL-D11): the
			// workspace's view registered and written now that the session's own broker is up,
			// and the resolved switch handed to the bootstrap, which then does not link the
			// shared file.

			if o.claudeCredentialView(rt, cfg) {
				launchEnv.Set(claudeview.SwitchEnv, claudeview.ResolvedValue(true))
				setClaudeSecurityCompatEnv(launchEnv, o.claudeSecurityCompatMode(rt, cfg))
			}
			for _, h := range handles {
				// THE HOST PATH, never the jail path: there is no jail filesystem here, so
				// the file the daemon published IS the file the sandbox opens.
				// insertHostServiceEnv's container twin passes h.jailPath for the mirror
				// reason — its consumer reads the bind destination.
				launchEnv.Set(hostServiceLaunchEnvVar(h), h.hostPath)
			}
			// THE START'S OWN REFUSAL FIRST, as the keeper orders it (keeper.go, then holdKey): a host
			// service's typed startup refusal stops the start loop, so a service after it, the OpenAI
			// one included, never starts, and the credential refusal below would otherwise name a
			// consequence instead of the cause. A machine-wide copy an older yolo left running
			// refuses nothing: the launch check named it in one line and the launch goes on
			// (launchcheck.go). The deferred session teardown closes this launch's own services.
			if refused != nil {
				o.pr(o.Stderr).print(refused.markup("Refusing the macos-user launch"))
				return 1
			}
			// THE CREDENTIAL SERVICE IS STILL FAIL-CLOSED HERE, and it is deliberately the only
			// one refused at this point: a launch whose OpenAI loophole is active and whose
			// broker did not start hands the agent a subscription it cannot refresh, silently.
			// Every other service that did not start degrades to "the sandbox has no endpoint
			// for it", which startLoopholesMatching already warns about by name. A service that
			// DID start and that the sandbox then cannot use is refused later, by the backend's
			// own witness stage (macosuser.ProbeServicesArgv), which reads the `shared`
			// disposition the macos-user plan builder writes (loopholesruntime.go).
			if openAIAuthLoopholeActive(cfg) && !startedLoophole(handles, openAIAuthBrokerName) {
				o.pr(o.Stderr).print(openAIServiceRefusal())
				return 1
			}
			// THE SESSION'S OWN OpenAI DAEMON's private socket, for the doorways and the
			// launch-owned services below, which reach it host to host.
			openAISocket := openAIHostSocket(handles)
			// THE DOORWAYS (macosuserdoorways.go), once the host services they forward to are up
			// and their endpoint files are on launchEnv, and stopped when the command returns. One
			// that does not start refuses the launch before the command runs.
			sp = o.Perf.Span("launch.start_doorways")
			stopDoorways, _, err := o.startMacosUserDoorways(doorways, launchEnv, openAISocket, nil)
			sp.End()
			if err != nil {
				o.pr(o.Stderr).printf("[bold red]Refusing the macos-user launch: %s[/bold red]", err.Error())
				return 1
			}
			defer func() {
				sp := o.Perf.Span("shutdown.stop_doorways")
				stopDoorways()
				sp.End()
			}()
			// THE LAUNCH-OWNED SERVICES (macosuserservices.go): the host half of every pack
			// service a profiled agent's pairing needs, started after the credential service
			// it may ask for a view, and stopped when the sandboxed command exits. One that does
			// not start refuses the launch before the command runs.
			sp = o.Perf.Span("launch.start_services")
			stopServices, _, err := o.startMacosUserServicesWithCopilot(o.macosUserServiceStarts(channel, openAISocket), openAISocket, copilotHostSocket(handles), nil)
			sp.End()
			if err != nil {
				o.pr(o.Stderr).printf("[bold red]Refusing the macos-user launch: %s[/bold red]", err.Error())
				return 1
			}
			defer func() {
				sp := o.Perf.Span("shutdown.stop_services")
				stopServices()
				sp.End()
			}()
		}
		// AND THE OTHER HALF OF THAT LIFECYCLE, WHICH THIS BACKEND NOW HAS: the guest's
		// supervisor starts the daemons it runs (MacosUserRun's last argument), and the ones
		// it declines are said once per launch, one line per daemon with its reason, from the
		// payload Run composed above the dispatch (jaildaemondecline.go).
		//
		// BELOW the block above and outside both its branches: a decline is not a spawn, so
		// a --dry-run states it too — and stating it once here is what keeps the live path
		// and the plan render from needing two printers that could disagree.
		o.noteMacosUserJailDaemonDeclines(declinedDaemons)
		o.noteRefusedDoorways(declinedDaemons)
		o.noteUnstartedProfileDaemons()
		o.noteShadowedServices()
		// THE OTHER TIER COLLAPSE — #39's mirror image — USED TO BE WARNED ABOUT HERE, and
		// is fixed rather than reported: the bootstrap now symlinks every scope:workspace
		// state dir into <workspace>/.yolo/home, the sidecar the container backends bind
		// from (entrypoint.InstallDarwinHomeLayout, docs/reference/macos-user-home-tiers.md).
		// What the warning said was that the Seatbelt profile enforces a boundary the home
		// then leaked — a sibling workspace's transcripts unreadable under /Users and
		// readable at ~/.claude/projects/<other>/ — which the layout closes with no profile
		// change, because the sidecar is under the workspace the profile already isolates.
		//
		// ⚠ The claim that stood here until then, "the single home IS the shared-credentials
		// mechanism", is RETRACTED (§3). The mechanism is the `shared_credentials` HOOK,
		// which runs here unchanged; colocation only ever supplied the backing of the dir
		// the pack declared at scope:machine. That directory has not moved.
		//
		// AND THE CONTENT NOTE THAT STOOD HERE IS RETIRED TOO (G14): skills and briefings
		// are still copied rather than mounted, and the Seatbelt profile now write-protects
		// the copy, so "the agent can edit its own skills" is no longer true to say
		// (loopholeinert.go records why, where the function was).
		// THE PLATFORM KEYS AND THE PORT KEYS, on this arm for the same structural
		// reason as everything above: their only other printers live inside
		// assembleRunCmd (deviceArgs, kvmArgs, the GPU line) and hostForwardPorts,
		// every one of them below the return a few lines down. So `devices`, `gpu`,
		// `kvm`, `network.ports` and `network.forward_host_ports` were accepted,
		// validated, and then not mentioned by anything — the DP-B4 and DP-B3 rows of
		// docs/reference/declaration-parity.md, fixed by DP-L10 and DP-L2's stderr half.
		//
		// HERE RATHER THAN ABOVE THE DISPATCH, which is where the catalog's cells
		// describe the call site: hoisted, they would double-warn on a macOS podman or
		// Apple Container launch, whose own warnings still fire from the assembler.
		// The keys that are wrong on THIS backend are wrong for a reason no other
		// backend shares, so the printer is this backend's.
		o.noteMacosUserPlatformGaps(cfg)
		o.noteMacosUserPortKeys(cfg, portPlan)
		// THE FORK DECISIONS the slot above made, handed to the sandbox as a container's jail is handed
		// them (entrypoint.ForkBuildsEnv): each fork's store key, staged into the sandbox's capture
		// store below, or why there is none. A fork with none is said here, with the ways out on this
		// backend (noteMacosUserForks), and its launcher in the sandbox repeats that reason.
		o.noteMacosUserForks(rt)
		if wire := entrypoint.ForkBuildsWire(o.forkDelivered); wire != "" {
			launchEnv.Set(entrypoint.ForkBuildsEnv, wire)
		}
		// AND THE PATCHED EXTENSIONS the slot decided, as a container's jail is handed them
		// (entrypoint.PatchedTreesEnv, PPX-D8): each delivered tree's build and label — its copy reaches
		// the sandbox home through the overlay below (buildMacosHomeOverlayWith) — or why there is none,
		// a skipped one marked so the sandbox's boot leaves its list entries out. The slot said each
		// decision itself (noteTreeDeliveries, refuseMissingBuilds).
		if wire := entrypoint.PatchedTreesWire(o.patchedTreesWire(rt)); wire != "" {
			launchEnv.Set(entrypoint.PatchedTreesEnv, wire)
		}
		// YOLO_STORE_PACKAGES's only consumer (planStorePackages) is below this arm's
		// return, so on this backend the dial vanished without a line. A NOTICE, not a
		// refusal — planStorePackages' own ruling for an ineligible launch — and here the
		// dial's outcome is already this backend's only mode: no image, `packages:` from
		// the nix store.
		if envTruthy(o.Getenv(StorePackagesOptInEnv)) {
			o.pr(o.Stderr).printf("[bold yellow]%s=1 ignored:[/bold yellow] the macos-user "+
				"backend has no image, and its `packages:` already come from the nix store.",
				StorePackagesOptInEnv)
		}
		// WHERE THE PROFILE SELECTIONS LANDED, on this arm too. Until the channel hoist
		// this line had no honest form here — the launch line prints what a launch
		// DELIVERS (providers.md#pv-oq-10: never a verb that overclaims), and this backend delivered
		// nothing. It now layers the whole channel into its plan env, so the line
		// describes a delivery again. Printed beside the three notes above rather than
		// beside the container's banner: this is the block that answers "what will this
		// launch do for you", and it is the only stderr this arm writes before the
		// backend takes the terminal.
		var macosArgvEnv map[string]string
		if bridgeURL := o.copilotBridgeURL(); bridgeURL != "" {
			macosArgvEnv = map[string]string{wirebridged.CopilotBridgeURLEnv: bridgeURL}
		}
		o.noteUseProfiles(channel, staged.packs, macosArgvEnv)
		// THE SELECTED-PACK CREDENTIAL PRE-FLIGHT, on this arm too. It used to live only
		// in runContainer, below the return above, so a native launch with a provider
		// pack and no key started a sandbox that failed its first API call and said
		// nothing about why — the §6.1 symptom, unrefused on exactly the backend that
		// composes no env of its own.
		//
		// This arm rather than above the dispatch, deliberately, and for the reason the
		// config-change approval above gives: the container arm gates its own arm
		// (the fresh path directly; the attach path inside deliverChannelOnAttach,
		// which delivers the channel and checks it there). On THIS backend every
		// invocation is a fresh sandbox, so the arm's own call site is where the two
		// backends agree. The channel is the same value both arms check.
		if lines := o.checkEnvOverrides(cfg, rt, staged.packs, channel, nil); len(lines) > 0 {
			o.printProviderRefusal(lines)
			return 1
		}
		o.notePlatformSwitchConflicts(staged.packs, channel)
		if lines, refuse := o.checkProviderCredentials(cfg, staged.packs, channel, nil); len(lines) > 0 {
			o.printProviderRefusal(lines)
			if refuse {
				return 1
			}
		}
		// The channel crosses in launch-env form — the pack env fold, the launched agent's
		// shape vars, the wire tables and the gate-narrowed env_sources last (launchEnv).
		// The backend layers it into its plan env and relays the two wire tables to its
		// bootstrap, so the native derives read the same provider table a container
		// jail's do.
		//
		// The staged tree crosses as a PATH, not as the loaded declarations: the native
		// bootstrap re-reads the manifests itself (LoadJailPacks), exactly as the
		// container entrypoint does off its /ctx/packs mount, so the two backends render
		// from the same input in the same way.
		// CONTENT, on this arm too — the third and last of the B-0 omissions, after
		// pack staging and launch flags. refreshJailBriefings composes the skills tree
		// and every pack-declared briefing into a per-workspace staging dir; the
		// container path delivers that by MOUNTING it, which this backend cannot do, so
		// until today it composed nothing and the agent started with no AGENTS.md, no
		// CLAUDE.md and no skills — including the built-in suite — while the
		// blocked-tool shims WERE generated, so `grep -r` exited 127 with nothing
		// explaining it.
		//
		// Called on EVERY entry, which is what the container path does too: it runs
		// above the attach branch precisely so a re-entry re-renders whatever the config
		// now says. This backend has no attach at all, so every invocation is that case.
		//
		// The staged tree is then laid out BY DESTINATION (buildMacosHomeOverlay) and
		// delivered as one copy over the sandbox home. See that file for why a tree
		// rather than a manifest.
		//
		// THE DESTINATION HOME IS THE WORKSPACE'S OWN in both modes (macosuser.LaunchHomes;
		// MMP-D5, and MMP-D25 for the account mode), so a second workspace launching at once
		// writes its briefings into its own HOME and never over this one's.
		// NOT gated on --dry-run, and that is deliberate: the plan's job is to describe
		// the launch, and a plan that omitted the content staging would show a launch
		// nobody runs. Composing writes only into the host-side staging dir, which pack
		// staging above already does on a dry-run for the same reason; RunMacosUser
		// still returns before executing a single staged command.
		//
		// THE WORKSPACE LAUNCH LOCK OPENS HERE on this backend, and not before staging, where
		// the staging-race fix had put it. The skills and briefing staging written below, and
		// the home-overlay and context trees built from it, are per-WORKSPACE directories
		// under AGENTS_DIR/<cname>, rebuilt by each launch and copied for the sandbox by the
		// orchestrator's stage, so two launches of the workspace must not interleave between
		// this write and that copy. The orchestrator is handed this hold
		// (AcquireWorkspaceLockFor) and releases it before the agent. What no longer needs it
		// is everything above: the pack tree is this launch's own (packtree.go), so its
		// staging and the host daemons started from it above cannot race another launch's.
		o.holdLaunchLock(cname)
		// THE LAUNCH'S CONFIG ARTIFACTS, on this backend too, and under the lock as the container
		// arm writes them: the merged config an in-sandbox `yolo config dump` reads back, and the
		// workspace baseline an in-sandbox `yolo config drift` compares against. Every invocation
		// here is a fresh launch, and the lock is released before the agent starts, so a later
		// launch of the workspace can rewrite the baseline under this session: the session carries
		// its own baseline's digest, and drift refuses to answer about one it did not start from
		// (config.BootBaselineDigestEnv). ⚠ RESIDUAL, stated rather than fixed: the merged config
		// carries no such digest, so after a later launch of the workspace every in-sandbox read
		// of its merged config (`config dump`, `yolo check`, `pack ls`) reports THAT launch's,
		// not this session's. A dry run launches nothing.
		if !o.DryRun {
			if d := o.writeLaunchConfigArtifacts(cfg); d != "" {
				launchEnv.Set(config.BootBaselineDigestEnv, d)
			}
		}
		// THE DURABLE DIR, on this backend too: every invocation here is a fresh launch. It is
		// the workspace's own `.yolo/durable` at its real path, inside the Seatbelt write set
		// with the rest of the workspace, and it reaches the sandbox through the launch env
		// the plan layers for the agent (and relays to the bootstrap, whose launch line
		// reports it) only when it was made (durabledir.go).
		if d := o.ensureDurableDir(rt, cfg); d.Path != "" {
			launchEnv.Set(durable.EnvVar, d.Path)
		}
		// CLAUDE'S CREDENTIAL STORE, on this backend too (CL-D22, claudesecurestorage.go): the
		// machine-scope directory where the session's mode keeps it, Homes.Shared. In the account
		// mode that is the account home, where the bootstrap lays it as a real directory
		// (entrypoint.DeriveDarwinHomeLayout) inside the Seatbelt profile's home write grant. In the
		// run-as-you mode it is the shared store under your state dir, which the profile grants by
		// exact path (MMP-D6); /Users/_yolojail does not exist there, and naming it left Claude
		// with no readable login and nowhere to save one. Through the launch env, so the session
		// env file carries it to every process of the session, as the container argv carries it to
		// every exec. A --dry-run plan shows it.
		sharedHome := macosuser.LaunchHomes(o.MacosUserMode, o.homeDir(), o.macosUserHostHome()).Shared
		if dir := o.claudeSecureStorageDir(rt, cfg, staged.packs, sharedHome); dir != "" {
			launchEnv.Set(claudeview.SecureStorageEnv, dir)
		}
		// Host-file destination, source and backing facts must follow the native context
		// producer, which resolves and copies these entries from the host. Its tree can be
		// composed in the launch staging root before the skills suite exists; refreshing
		// the suite then consumes the real delivery result rather than configured intent.
		staging := filepath.Join(paths.AgentsDir(), cname)
		sp := o.Perf.Span("launch.build_ctx_tree")
		ctxDelivery, err := o.buildMacosCtxTree(staging, staged.packs, cfg, ctxCopies...)
		sp.End()
		if err != nil {
			o.pr(o.Stderr).printf("[bold red]%s[/bold red]", err.Error())
			return 1
		}
		ctxDelivery.ctx.HostImportExclusions = staged.hostImportExclusions
		// The resolved setup is the briefing's source of truth: its name and fields travel together,
		// with the selected backend deciding only the enforcement profile.
		sp = o.Perf.Span("launch.refresh_jail_briefings")
		mechSp := o.Perf.Span("launch.refresh_jail_briefings.mechanics_facts")
		facts := o.mechanicsFactSheet(cname, cfg, rt, staged, storePackagesPlan{}, ctxDelivery.ctx.HostFiles)
		mechanicsNativeHostFileBackings(facts, ctxDelivery.ctx, cname)
		mechSp.End()
		importsSp := o.Perf.Span("launch.refresh_jail_briefings.skill_imports")
		o.resolveFreshSkillImports(cfg)
		importsSp.End()
		staging, err = o.refreshJailBriefings(cname, cfg, rt, staged,
			appliedIOPriority(rt, o.IsMacOS, config.Resources(cfg)), facts)
		sp.End()
		if err != nil {
			if ctxDelivery.ctx.Tree != "" {
				_ = os.RemoveAll(ctxDelivery.ctx.Tree)
			}
			o.pr(o.Stderr).printf("[bold red]%s[/bold red]", err.Error())
			return 1
		}
		// THE INHERITED USER SCOPE rides in the overlay as a file of core's (OQ-LP9,
		// macosUserInheritedScope): the generated ~/.config/yolo-jail/config.jsonc every in-sandbox
		// `yolo check`, `pack` and `loopholes` reads as its user scope, write-protected like the
		// rest of the overlay. A dry run composes it too, for the overlay's reason.
		sp = o.Perf.Span("launch.build_home_overlay")
		// THE PATCHED EXTENSIONS' COPIES ride in it too (o.patchedTreeDirs): each at its `~/<into>`,
		// write-protected like the rest, the copy living in the workspace's stable tree-copies root
		// (macosUserTreeCopyRoot), held by this process's lease until it ends.
		// Content-keyed (buildMacosHomeOverlayTreeIDs): an overlay already built from the same
		// inputs is returned as it is, each patched copy standing in by its store entry.
		inheritedUserScope, scopeErr := o.macosUserInheritedScope(rt)
		if scopeErr != nil {
			if ctxDelivery.ctx.Tree != "" {
				_ = os.RemoveAll(ctxDelivery.ctx.Tree)
			}
			o.pr(o.Stderr).printf("[bold red]%s[/bold red]", richtext.Escape(scopeErr.Error()))
			return 1
		}
		liveFilesDir := ""
		if launchID, _ := arm.LiveAnchors(); launchID != "" && !o.DryRun {
			dir := macosuser.StagedLiveFilesDir(cname, launchID, "")
			if macosuser.EnsureLiveFilesDir(dir) == nil {
				liveFilesDir = dir
			}
		}
		homeOverlay, err = buildMacosHomeOverlayDelivering(staging, staged.packs, o.patchedTreeDirs(),
			o.patchedTreeIdentities(), inheritedUserScope, liveFilesDir, func(line string) {
				o.pr(o.Stderr).print("[yellow]" + line + "[/yellow]")
			}, func(detail string) {
				o.Perf.Note("launch.build_home_overlay.miss", detail)
			})
		sp.End()
		if err != nil {
			if ctxDelivery.ctx.Tree != "" {
				_ = os.RemoveAll(ctxDelivery.ctx.Tree)
			}
			o.pr(o.Stderr).printf("[bold red]%s[/bold red]", err.Error())
			return 1
		}
		// THE HOST BYTES were resolved before suite composition so their real source and
		// backing already informed the map above. This point keeps the backend's disclosure
		// and context-link handling beside the resulting plan.
		// AND THE DISCLOSURE THAT MUST TRAVEL WITH THEM. Until DP-L1 nothing crossed
		// here, so nothing had to be disclosed; now a pack reads the human's home on
		// this backend exactly as it does on every other one, and the banner is the
		// whole trust boundary (packhostgrants.go: "the boundary today is DISCLOSURE,
		// not consent"). The container path prints this inside runContainer, below the
		// return above — the same B-0 shape as pack staging, launch flags and the
		// channel, and the same fix: the arm prints its own.
		//
		// THE `mount` CLAIMS ARE BACK (DP-B2's banner half): this backend delivers a pack
		// `mount` now, by link, so the banner's host READ is true here as it is on a container —
		// and a grant it could not deliver refused the launch above (planMacosUserCtxMounts),
		// so no banner line on this arm describes a read that does not happen beyond what the
		// container arm's does for an absent source.
		//
		// AND NOTHING ELSE IS SAID ABOUT HOST BYTES HERE: a directory `host_files` entry crosses
		// by copy now (buildMacosCtxTree), so the one line that named it as not crossing has
		// nothing left to name.
		o.notePackHostAccess(staged.packs, channel, nil)
		// THE CONTEXT MOUNTS cross inside the host context, and each read-write one is
		// disclosed at the same point (§2.4), so the backend is never handed one unsaid.
		ctxDelivery.ctx.Links = ctxLinks
		// AND THE INSTALL-CAPTURE STORE'S ENTRIES (H4; macosctxtree.go's macosUserCaptures): each
		// selected installer program's darwin entry, after the auto-capture above may have made it,
		// for the backend to stage root-owned and name to its launchers.
		ctxDelivery.ctx.Captures, ctxDelivery.ctx.CapturesKept, ctxDelivery.ctx.CapturesKeepAll = o.macosUserCaptures(staged.packs)
		// HOMEBREW TAP PROGRAMS (docs/reference/private-tap-programs.md PT-D1, PT-D5): fetch darwin
		// builds host-side into the tap store and hand them to macos-user for read-only staging.
		if !o.DryRun {
			tapDeliveries, tapOK := o.prepareTapPrograms(context.Background(), staged.packs, macosUserJailPlatform(), rt, "")
			if !tapOK {
				return 1
			}
			ctxDelivery.ctx.TapPrograms = tapProgramHostMap(tapDeliveries)
		}
		o.noteMacosUserRWMounts(cname, ctxLinks)
		// And the cache relocations, which the backend discloses by link and target
		// (macosuser.printCacheRelocations) and stages, probes and opens in the profile.
		ctxDelivery.ctx.Relocations = cacheRelocs
		// And the package-cache aliases, disclosed here as the container arm discloses its own
		// (noteHostCASAlias): a writable link into your own cache is host access.
		ctxDelivery.ctx.CacheAliases = macosUserCacheAliases(hostCAS)
		o.noteHostCASAlias(hostCAS)
		// EVERY PROFILED AGENT'S OWN ENV FILE, on this backend too (providers.md
		// OQ-CN9, ruled 2026-09-28): the container vehicle's writer, into the sidecar directory
		// the bootstrap's home layout links the sandbox's ~/.config to, so an agent started from
		// a bare `yolo`'s login shell sources its profile's values the way its container twin
		// does. Not on a dry run, which starts no agent to read them.
		//
		// AND EACH SELECTED PROGRAM'S HOST LOGIN that its pack declares (host_keychain_env,
		// keychain-from-a-jail.md OQ-KC5): the sandbox has no keychain, so the host side reads the
		// item from yours here and writes it into that program's own file, saying so on one line.
		if !o.DryRun {
			if channel != nil {
				channel.hostKeychainEnv = o.readHostKeychainEnv(staged.packs)
			}
			writeMacosUserAgentEnvFiles(o.homeDir(), channel)
		}
		// The launch's fate is known: this backend runs it from here (launchrecord.go). A dry
		// run starts nothing, and Run's deferred record says so.
		if !o.DryRun {
			o.recordLaunchOutcome(launchStarted, -1)
		}
		// THE GUEST'S PORTS GO FREE HERE, and no earlier (servedaddresses.go, NC-D69): the
		// sandbox's supervisor binds the ports this launch reserved for the daemons it runs,
		// and every listener of this launch's own (the host services' fronts, the doorways and
		// launch-owned services, which were handed theirs) is bound by now. The port relays are
		// not among them: they open inside the backend, when the session starts, and never on a
		// port this launch picked for a served address (macosUserRelaysAt).
		o.releaseReservedPorts()
		// THE HERDR PANE, registered as late as this arm can (herdragent.go), under its signal arm:
		// a registration made before its config prompt, where no arm runs, outlived a Ctrl-C there.
		o.herdrSessionKey = o.launchID()
		o.registerHerdrAgent(staged.packs, injectedArgs)
		// A SIGNAL BEFORE THE DISPATCH ends the launch here, through every defer above, and the
		// backend never starts (the arm's Ending; RunMacosUser asks the same at each of its steps).
		dispatched = true
		if status, ending := arm.Ending(); ending {
			// A session that never began still quits as one at its key (endMacosUserSession), so its
			// keeper, when this was the key's only session, ends with its teardown streamed here.
			return o.endMacosUserSession(rt, status)
		}
		// THE HOUSEKEEPING SLOT (OQ-BF5), on this arm too (runMacosUserHousekeeping says which
		// classes): on its own goroutine, never waited on, and never after the backend returns,
		// where it would hold the prompt (startMacosUserHousekeeping says where it belongs).
		// Below the arm's Ending, so a launch a signal ended starts no pass it would then abandon.
		// When MacosUserArm is wired, defer start until OnAgentStart so the pass never competes
		// with pre-agent staging or provisioning on the launch critical path.
		if !o.DryRun {
			if o.MacosUserArm != nil {
				o.MacosUserArm.OnAgentStart(func() {
					o.startMacosUserHousekeeping(consent)
				})
			} else {
				o.startMacosUserHousekeeping(consent)
			}
		}
		// Composed LAST, after every endpoint variable has landed on launchEnv (the live
		// path's handles, or a dry run's placeholder), since the daemons dial those files.
		guest := channel.guestJailDaemons(guestDaemons, launchEnv)
		// THE PORT REMAPS' RELAYS (macosuserportrelay.go) open when the session starts, inside the
		// backend (JailDaemons.OnLaunch), and close when the command exits: so a launch refused
		// anywhere, here or in the backend, or still building its tools, publishes no port. A dry
		// run opens none, and its plan named each above.
		if !o.DryRun {
			guest.OnLaunch = o.macosUserRelaysAt(portPlan.relays)
		}
		// The selected setup's home (docs/reference/named-setups.md#state-per-setup) is HOME in both modes and
		// where the layout links land; it crosses with the overlay that lays them
		// (TestMacosUserLaunchCarriesTheSetupsHome).
		homeOverlay.Sidecar = o.homeDir()
		// THE ONE-SIGN-IN TIER FOR THIS SESSION (mcpauthboundary.go, ID-20): no broker runs on this
		// backend, so this process, which lives exactly as long as the session, keeps a sign_in =
		// "once" server's sign-in in the session's Claude store, the bridged one above, and takes a
		// last pass when the session ends.
		o.noteWorkspaceMCPSources(cfg, staged.packs, sharedHome)
		o.freezeLaunchMCP(rt, cfg, staged.packs, o.launchMCPSelection, sharedHome)
		o.freezeDeliveredMCPSignIn(staging, staged.packs, nil)
		if o.launchInputMCP.SignIn != nil {
			body, _ := json.Marshal(o.launchInputMCP.SignIn)
			launchEnv.Set(mcpsignin.WireEnv, string(body))
		}
		launchEnv.Set(entrypoint.MCPSignInStoreWireEnv, config.MCPSignInStore())
		stopOnce := o.startOnceSession(rt, cname, staged.packs)
		sp = o.Perf.Span("launch.macos_user")
		traceCtx := o.keeperTraceContext(sp)
		if id := o.launchID(); id != "" {
			if launchEnv == nil {
				launchEnv = jsonx.NewOrderedMap()
			}
			launchEnv.Set(paths.LaunchIDEnv, id)
		}
		if traceCtx != "" {
			if launchEnv == nil {
				launchEnv = jsonx.NewOrderedMap()
			}
			launchEnv.Set(jailtrace.Env, traceCtx)
			if len(guest.Names()) > 0 {
				if guest.Env == nil {
					guest.Env = jsonx.NewOrderedMap()
				}
				guest.Env.Set(jailtrace.Env, traceCtx)
			}
		} else {
			if launchEnv != nil {
				launchEnv.Delete(jailtrace.Env)
			}
			if guest.Env != nil {
				guest.Env.Delete(jailtrace.Env)
			}
		}
		// DB-D1, DB-D3 (docs/reference/diagnostics-past-the-boundary.md): a typed --verbose / -v
		// translates to YOLO_JAIL_DIAG=1 in macos-user's scrubbed sandbox env, never from an
		// inherited YOLO_VERBOSE=1.
		if o.Verbose {
			if launchEnv == nil {
				launchEnv = jsonx.NewOrderedMap()
			}
			launchEnv.Set(paths.JailDiagEnv, "1")
		}
		if !o.DryRun {
			var mountSources []string
			for _, l := range ctxDelivery.ctx.Links {
				if l.Source != "" {
					mountSources = append(mountSources, l.Source)
				}
			}
			o.InvocationScope.registerJailSource(o.Workspace, o.Setup.Name, rt, o.homeRel(), true, sp, mountSources)
			if o.MacosUserArm != nil {
				o.MacosUserArm.OnAgentStart(func() {
					o.InvocationScope.refreshJailSources(o.Now().UnixNano())
				})
			}
		}
		var pasteSession *imagePasteSession
		if !o.DryRun {
			pasteSession = o.prepareImagePaste(o.pr(o.Stderr), o.Workspace)
			arm.SetImagePaste(o.onImagePaste)
		}
		hostCtx := ctxDelivery.ctx
		hostCtx.PodmanWorkloads = pmwReady
		if pmwActive {
			// The host podman client reaches the verified machine through this socket (PMW-D2);
			// a user's own CONTAINER_HOST is left alone when the grant is inactive.
			launchEnv.Set("CONTAINER_HOST", "unix://"+pmwReady.Socket)
		}
		if o.Invocation != nil {
			launchEnv.Set(paths.LaunchInvocationEnv, o.retryInvocation())
		}
		rc = o.MacosUserRun(cfg, o.Workspace, config.SelectedAgents(cfg), agentArgv,
			repoRoot, staged.root, homeOverlay, hostCtx, o.DryRun,
			launchEnv, packload.BlockedTools(staged.packs), guest)
		o.onImagePaste = nil
		arm.SetImagePaste(nil)
		pasteSession.reportSummary(o.pr(o.Stderr))
		if !o.DryRun {
			o.InvocationScope.refreshJailSources(0)
		}
		sp.End()
		stopOnce()
		// E3 ON THIS ARM (macosusercapture.go): the session is over, so fold its edits to
		// capture-mode surfaces into their sidecars from the host side, as a container's teardown
		// does, before anyone asks `yolo config diff`. A dry run started no session.
		if !o.DryRun {
			o.captureMacosUserConfig(cname, rt)
		}
		// ITS QUIT, a session's of its key (keeperspawn.go's endMacosUserSession; JL-D40): one line
		// while other sessions of the workspace keep its keeper's services up, the keeper's teardown
		// streamed when this was the last, or the reap of a key whose keeper died.
		return o.endMacosUserSession(rt, rc)
	}
	// AUTO-CAPTURE is not in this slot any more: it runs on the fresh-launch path inside
	// runContainer, below every attach decision, beside the fork builds (OQ-PD25).
	// THE BACKEND DISPATCH: the span from the host's choice of backend to the container path's
	// return, so the interval before its first phase is attributed (process.dispatch).
	dispatchSp := o.Perf.Span("process.dispatch")
	defer dispatchSp.End()
	return o.runContainer(cfg, rt, repoRoot, cname, staged, injectedArgs, channel, jailDaemons)
}

// stagedPacks is one run's staged pack set — the single result of the single staging
// call a launch makes, threaded to whichever backend the dispatch picks.
//
// It exists because staging produces three things a backend needs together (the root to
// point a renderer at, the declarations the mount assembler acts on, and the collected
// briefing prose) and returning them as one value is what let staging move above the
// dispatch without every arm growing a four-value signature.
type stagedPacks struct {
	root                 string
	packs                []*packload.Pack
	briefings            []jailcontent.PackBriefing
	hostImportExclusions map[string][]string
	entries              []config.PackEntry
	meta                 map[string]packStageMeta
	// plan stages these packs without resolving them again; nil for a set already staged.
	plan *packStagePlan
	// skillRead is the read-only skill pass's result for these packs. The fresh launch's writer
	// reuses a group's validated plan from it when the commit and rows still match (Prior).
	skillRead []packsrc.SkillPayloadResult
}

func selectedHostImportExclusions(policy map[string][]string, packs []*packload.Pack) map[string][]string {
	if len(policy) == 0 {
		return nil
	}
	selected := make(map[string][]string)
	for _, pack := range packs {
		if pack == nil {
			continue
		}
		surfaces, _ := pack.Surfaces()
		for _, surface := range surfaces {
			address := surface.Agent + "/" + surface.Name
			if pointers, ok := policy[address]; ok {
				selected[address] = pointers
			}
		}
	}
	if len(selected) == 0 {
		return nil
	}
	return selected
}

// stageRunPacks stages this run's packs and reports the failure itself, so the caller's
// dispatch stays a straight line. FAIL-CLOSED (A12): a pack that cannot be staged ends
// the launch — the same contract stagePacks has always had, now applied before any
// backend runs rather than inside one of them.
//
// It also runs the loophole-state RETIREMENT pass, immediately after staging and its
// staged-tree prune. That placement is the requirement, not a convenience: the launch is the
// only thing that reads `packs`, compares it to what is staged, and prunes — so it is the only
// place a DESELECTION is observed at all
// (docs/reference/loophole-system.md#retirement-what-happens-when-a-pack-goes-away, and see
// loopholeretire.go for why `yolo host apply` and the host-render archive sweep cannot see it).
// Never fatal: a bookkeeping failure over the host state dir must not cost the user a jail.
//
// It runs on EVERY invocation, attach included: config says the pack is gone, and a state dir
// holding a CA private key should not wait for the next fresh launch to be retired.
//
// NO LOCK IS TAKEN HERE ANY MORE. Staging writes a NEW pack tree of this launch's own
// (packtree.go), which no other launch knows the name of, so two launches of one workspace
// stage at once without touching each other's trees. The workspace launch lock used to open
// here, when staging rewrote one shared tree that the other launch was still reading; it now
// opens where each backend first touches what the workspace's launches still share
// (holdLaunchLock lists where).
//
// The tree is recorded as this launch's own (Options.packTree), so Run's deferred
// discardUnheldPackTree removes it at any return that did not hand it to a started container.
func (o *Options) stageRunPacks(cname string) (stagedPacks, bool) {
	var read []packsrc.SkillPayloadResult
	root, packs, briefings, entries, meta, err := o.stagePacksWithMode(cname, true, &read)
	if err != nil {
		o.pr(o.Stderr).printf("[bold red]%s[/bold red]", err.Error())
		return stagedPacks{}, false
	}
	o.packTree = root
	// NOT FOR A NARROWED SELECTION (a fork build, seal.go): the retirement pass reads a pack this
	// launch does not carry as one that LEFT `packs`, so a build carrying two packs would archive
	// the loophole state of every other pack the user selected.
	if o.OnlyPacks == nil && o.EnvPacks == nil {
		o.recordAndRetirePackLoopholes(packs)
	}
	return stagedPacks{root: root, packs: packs, briefings: briefings, entries: entries, meta: meta, skillRead: read}, true
}

// resolveRunPacks resolves this run's packs in declaration mode (no per-launch pack tree
// materialized on disk) so a container attach avoids staging a throwaway tree it will discard.
// If the launch ends up on the fresh-container path, runContainer materializes the tree via
// materializeRunPacks.
func (o *Options) resolveRunPacks(cname string) (stagedPacks, bool) {
	var read []packsrc.SkillPayloadResult
	_, packs, briefings, entries, meta, err := o.stagePacksWithMode(cname, false, &read)
	if err != nil {
		o.pr(o.Stderr).printf("[bold red]%s[/bold red]", err.Error())
		return stagedPacks{}, false
	}
	if o.OnlyPacks == nil {
		o.recordAndRetirePackLoopholes(packs)
	}
	return stagedPacks{packs: packs, briefings: briefings, entries: entries, meta: meta,
		plan: newPackStagePlan(packs, meta), skillRead: read}, true
}

// materializeRunPacks materializes a per-launch pack tree on disk for a fresh container launch
// whose packs were initially resolved in declaration mode by resolveRunPacks, from the staging plan
// that resolution made (packstageplan.go).
func (o *Options) materializeRunPacks(cname string, prev stagedPacks) (stagedPacks, bool) {
	sp := o.Perf.Span("launch.materialize_packs")
	o.fastPath.reset()
	defer func() { sp.EndWith(fastpathAttr(o.fastPath.outcome())) }()
	root, packs, briefings, meta, err := o.materializePacks(cname, prev.entries, prev.plan)
	if err != nil {
		o.pr(o.Stderr).printf("[bold red]%s[/bold red]", err.Error())
		return stagedPacks{}, false
	}
	o.packTree = root
	if !o.launchGuard.notePackTree(root) {
		discardPackTree(cname, root)
		select {}
	}
	if o.repoInstr != nil && !o.Sealed {
		packload.ApplyInstructions(packs, o.repoInstr.Selection(jailWorkspace, "/home/agent", false))
	}
	return stagedPacks{
		root:                 root,
		packs:                packs,
		briefings:            briefings,
		hostImportExclusions: prev.hostImportExclusions,
		entries:              prev.entries,
		meta:                 meta,
		skillRead:            prev.skillRead,
	}, true
}

// discardUnheldPackTree removes this launch's own pack tree unless a started container, or the
// workspace's macos-user keeper, holds it. Run defers it once staging has produced the tree: on a
// refusal, an attach (which reads the running jail's tree and needs its own staging only to
// compare), a macos-user launch that started no keeper (whose sandbox copied the tree at its
// bootstrap and which ran no host daemon from it, or stopped them before this runs) or joined one
// (whose keeper runs from the tree of the launch that started it), and a --dry-run, nothing holds
// it. A fresh container launch marks the tree held just before the container starts, and from then
// on it goes only once the runtime answers that the container is gone (forgetGoneContainer); a
// macos-user launch that spawns the workspace's keeper hands it the tree, which the keeper removes
// at its end (startMacosUserKeeper, JL-D86).
func (o *Options) discardUnheldPackTree(cname string) {
	if o.packTreeHeld {
		return
	}
	discardPackTree(cname, o.packTree)
}

// warnIfNoPacks prints the empty-packs notice when the user has no packs configured.
//
// The text is config.NoPacksMessage/NoPacksGuidance, shared with the `yolo check` Packs
// section so the two surfaces cannot drift; the sentence-ending period is added here
// because this is prose and a check badge line is not. It is deliberately free of
// blame: an empty pack list is exactly what a brand-new install looks like, not a
// mistake anybody made. It names `yolo pack --help` rather than `yolo config-ref`
// because that is the shorter answer to "what do I put here" — packUsage opens with
// what a pack is, where config-ref's `packs` entry is the key schema underneath it.
//
// Packs are the only way content — an agent included — gets installed into a jail, so
// an empty list is not a lean jail, it is a jail with nothing in it. That state is
// otherwise SILENT: with no packs there are no selected agents, so refreshJailBriefings
// writes zero briefings (its loop runs over the RESOLVED agents) and stages zero
// per-agent skills. There is no file left to put a note in, which is why this is
// printed rather than written — and why it keys off the PACK list rather than the agent
// list, which is both the thing the user edits and the thing that still exists.
//
// Silent whenever `packs` is present but UNUSABLE, which is not the same test as
// "LoadPacks returned an error". An error covers only a JSONC parse failure; a
// non-list value and a list whose every entry is invalid both come back as zero
// entries with a nil error, because checkPacks routes per-entry problems to the warn
// callback instead. All three mean the user DID configure packs, so "you have no
// packs" would misdiagnose "your packs are malformed" — and stagePacks (via
// validatePacks) already fails the launch naming the real problem. Hence the callback
// is non-nil and any problem suppresses the notice: only a genuinely absent or empty
// list reaches the print.
//
// Counting callback invocations is exact rather than approximate because LoadPacks
// loads strict: every loader-side warning (parse failure, bad include_if_found) is an
// ERROR under strict, so the only thing that can reach this callback is a checkPacks
// per-entry problem. An unrelated config warning cannot false-suppress the notice.
//
// It re-reads the user config rather than taking a count threaded down from stagePacks:
// one small file read per launch is cheaper than making every staging-side signature
// carry a value only this notice consumes.
func (o *Options) warnIfNoPacks() {
	problems := 0
	entries, _, err := config.LoadEffectivePacksWithTrial(o.Workspace, o.TrialLayer, func(string) { problems++ })
	// HasConfiguredPack, not len(entries): the conventional local pack is included with no
	// config line (config.localPackEntry), and it is CONTENT — a jail whose only pack is
	// ~/.config/yolo-jail/local has skills and prose and still nothing to run them. Counting
	// it here would silence a notice that is still true.
	if err != nil || problems > 0 || config.HasConfiguredPack(entries) {
		return
	}
	// Stderr, like every other launch notice: a launch is usually `yolo -- cmd`, and
	// the user redirects the COMMAND's stdout — a notice on stdout would be swallowed
	// by that redirect, or corrupt a piped payload.
	out := o.pr(o.Stderr)
	out.print("[bold yellow]" + config.NoPacksMessage + ".[/bold yellow]")
	out.print("[yellow]" + config.NoPacksGuidance + "[/yellow]")

	// Host-only read-only detection pointer for SandVault / Agent Safehouse (NB-D20, NB-D13).
	// Never emitted in-jail, and never blocks or fails when nothing or only a partial SandVault setup is present.
	if !o.inContainer() && o.TrialLayer == nil {
		var det *compat.Detection
		var detErr error
		if o.DetectCompat != nil {
			det, detErr = o.DetectCompat()
		} else {
			det, detErr = compat.Detect(&compat.DetectEnv{
				WorkDir: o.Workspace,
			})
		}
		if detErr == nil && det != nil {
			svUsable := det.SandVault.Presence == compat.PresencePresent
			shUsable := det.Safehouse.Presence == compat.PresencePresent || det.Safehouse.Presence == compat.PresencePartial
			switch {
			case svUsable && shUsable:
				out.print("[yellow]Detected SandVault and Agent Safehouse setups — try either without writing config: `yolo try sandvault` or `yolo try safehouse -- <args>`.[/yellow]")
			case svUsable:
				out.print("[yellow]Detected a SandVault setup — try it without writing config: `yolo try sandvault`.[/yellow]")
			case shUsable:
				out.print("[yellow]Detected an Agent Safehouse setup — try it without writing config: `yolo try safehouse -- <args>`.[/yellow]")
			}
		}
	}
}

const trialJailEnv = "YOLO_TRIAL_JAIL"

func trialToolFromInspectEnv(envLines []string) string {
	for _, line := range envLines {
		if v, ok := strings.CutPrefix(line, trialJailEnv+"="); ok {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// ProbeRunningJail reports whether a container jail for workspace and the selected setup
// is currently running. Used by `yolo try` to refuse before printing disclosure or building.
func ProbeRunningJail(workspace, setupFlag string) (cname string, running bool) {
	o := NewDefaultOptions()
	o.Workspace = workspace
	o.SetupName = setupFlag
	fillDefaults(&o)
	s, ok := o.selectedSetup()
	if !ok {
		return "", false
	}
	rt := s.Backend()
	if rt != "podman" && rt != "container" { // parity: NotApplicable — yolo try only probes running container jails; native setups are refused before launching
		return "", false
	}
	cname = JailNameFor(workspace, s)
	cid, known := o.probeRunningContainer(cname, rt, attachProbeTimeout)
	return cname, known && cid != ""
}

// mountClaimKey names one delivered pack mount exactly: its pack, its host source as written and
// its jail destination. Destination alone is not enough: a different source delivered to the same
// `into` does not prove this grant crossed.
func mountClaimKey(pack, from, into string) string {
	return pack + "\x00" + from + "\x00" + into
}

// deliveredMountKeys is the set of pack mounts this launch delivers, by mountClaimKey: what the
// disclosure reads for a conditional mount claim.
func (o *Options) deliveredMountKeys(packs []*packload.Pack) map[string]bool {
	out := map[string]bool{}
	for _, m := range o.deliveredPackMounts(packs) {
		out[mountClaimKey(m.pack, m.from, m.into)] = true
	}
	return out
}

// keepDeliveredClaim narrows a disclosure filter to what the launch actually does with a
// conditional claim (MOD-D2). A claim with no `into` is unconditional and kept as keep says. A
// mount claim (optional or same_platform) is kept only when that exact grant was delivered. An env
// claim (when_mount) is kept only when the composed credential scope folds that exact assignment
// (its pack, key, value and when_mount), so a withheld or shadowed assignment is never disclosed
// as exported.
func keepDeliveredClaim(keep func(packload.Claim) bool, mounted map[string]bool,
	scope *packload.CredentialScope) func(packload.Claim) bool {
	return func(c packload.Claim) bool {
		if keep != nil && !keep(c) {
			return false
		}
		if c.Into == "" {
			return true
		}
		if c.Kind != packdecl.KindEnv {
			return mounted[mountClaimKey(c.Pack, c.Target, c.Into)]
		}
		return scope != nil && scope.ExportsEnv(c.Pack, c.Target, c.Value, c.Into)
	}
}

// notePackHostAccess prints, to stderr, what each loaded pack READS from the host this
// launch — its mounts, host-file reads, installer URLs, host-prepended briefings, and env
// vars. This is the transparency half of the fetched-pack approval model: a pack (fetched or
// local) that touches the host says so at every launch, not just once in a lockfile, so the
// effective environment is always visible.
//
// It reads the FOOTPRINT, which already reflects the approval gate: an unapproved fetched
// pack has MayAccessHost=false, so its host-read claims are absent from the footprint and
// correctly do not appear here (they were refused). A pack that touches nothing prints
// nothing.
//
// WHICH KINDS ARE COVERED IS DATA, NOT A SWITCH HERE (packloopholes.go's
// disclosureClasses). This function used to switch on a hardcoded `KindMount, KindReadsHost,
// KindEnv` and DROP every other claim kind, with no test to catch it — so kinds that read
// the host through a different declaration (`program via installer`, `briefing after
// host:`) were never disclosed, and the next host-crossing kind would have been dropped the
// same way (docs/reference/loophole-system.md#the-crossing-enumeration and
// docs/reference/loophole-system.md#the-per-launch-disclosure). The classification is now exhaustive over
// packdecl.KnownKinds() by test.
//
// Host EXECUTION does NOT print here. It prints at the spawn boundary, BEFORE
// startLoopholes — see startLoopholesDisclosed. For a read, printing at the banner is
// cosmetic; for an exec it would be a notification that something already happened.
//
// channel is the launch's composed channel, whose served set (packChannel.served) is where the
// pack env pointers were composed: a pointer's `{listen}` prints as the served address the
// jail receives, as {state} prints resolved, rather than as the template (NC-D46). nil resolves
// nothing, which only a hand-built test passes.
//
// EVERY BACKEND PRINTS THE SAME CLAIMS. macos-user left its pack `mount` claims out while it
// delivered no pack `mount` (DP-B2: a disclosure of a read that does not happen is worse than
// silence); it delivers them by link since docs/reference/context-mounts.md#tests-and-mac-probes, and refuses
// the launch where it cannot, so the exception went with the gap.
//
// UNDER THE SEAL the same rule cuts the other way: a sealed build is handed no pack env, no
// host read and no loophole (seal.go), so only the claims about what the build itself fetches or
// runs are listed (sealKeepsClaim), and the rest are counted in one line naming their packs
// (sealedWithheldLine). A pack a base `needs` can declare a credential pointer (aws-auth does),
// and listing its `{caller_token}` for a jail that gets no token was that worse-than-silence.
// The same line counts miseWithheld, the user's `mise_tools` the build jail was not handed
// (assembleInput.jailMiseTools, FP-D19); nil on the macos-user arm, which a sealed launch has
// already left by then (runSealedMacosUser).
func (o *Options) notePackHostAccess(loadedPacks []*packload.Pack, channel *packChannel, miseWithheld []string) {
	served := packload.NothingServed()
	if channel != nil {
		served = channel.served
	}
	var keep func(packload.Claim) bool
	if o.Sealed {
		keep = sealKeepsClaim
	}
	var scope *packload.CredentialScope
	if channel != nil {
		scope = channel.scope
	}
	mounted := o.deliveredMountKeys(loadedPacks)
	keep = keepDeliveredClaim(keep, mounted, scope)
	out := o.pr(o.Stderr)
	if lines := disclosedClaimsWhere(loadedPacks, disclosureRead, served, keep); len(lines) > 0 {
		out.print("[dim]Your packs set up the following for this launch:[/dim]")
		for _, l := range lines {
			out.print("[dim]  " + l.pack + ": " + l.claim + "[/dim]")
		}
	}
	if !o.Sealed {
		// What each selected grant-declaring loophole holds here, and the step that grants it
		// (docs/reference/loophole-grants.md §5). A sealed build is handed no loophole.
		o.noteLoopholeGrants(o.runtime, nil)
		return
	}
	if line := sealedWithheldLine(disclosedClaimsWhere(loadedPacks, disclosureRead, served,
		keepDeliveredClaim(sealWithholdsClaim, mounted, scope)),
		miseWithheld); line != "" {
		out.print("[dim]" + richtext.Escape(line) + "[/dim]")
	}
}

// noteUseProfiles prints, to stderr, where this launch's profile selections landed
// (docs/reference/providers.md#what-the-launch-checks-and-prints): one line per DISTINCT name in
// the channel's table, naming the packs that declare it and, for each agent keyed to it, the
// provider it resolved to and how that agent reaches it in this jail, then a warning for each
// agent the selection reaches nothing for or delivers no credential to. It reads the channel the
// jail receives (its table is the merge the env block emits, effectiveUseProfiles), so the line
// cannot describe a composition the jail did not get.
//
// "Reaches the agent" is what crosses for it: the channel's delivery to that agent
// (CredentialScope.DeliveredTo), on a container the argv's `-e` pairs (argvPairs, nil
// elsewhere), and on an attach the running container's frozen boot environment
// (channel.bootEnv), never the environment yolo was launched from, which no backend forwards.
//
// The line is packload.ProfileDisclosures', which `yolo host` prints too (notch-convergence
// item 13): what each half means, and why the verb is never "honored", is stated there. A
// disclosure, so no quiet switch (OQ-RO3).
//
// AN ACTIVE SET (docs/reference/providers.md) adds to it: every entry's name gets its
// line, each set of more than one is named in order with the entry a session starts on
// (packload.ActiveSetLines), and a bare list — the config key's or a -p's — narrowed for agents
// whose packs declare no provider_sets says which agents ignore which entries (the channel's
// bareNote, OQ-AP3's one line).
func (o *Options) noteUseProfiles(channel *packChannel, loadedPacks []*packload.Pack,
	argvPairs map[string]string) {
	if channel == nil {
		return
	}
	out := o.pr(o.Stderr)
	sets := packload.ProfileSets(channel.profiles)
	for _, d := range packload.ProfileDisclosures(packload.ProfileDisclosureInput{
		Table:       packload.ProfileTable(channel.profiles),
		Sets:        sets,
		Packs:       loadedPacks,
		Resolved:    channel.resolvedProfiles,
		Providers:   channel.providers,
		Scope:       channel.scope,
		Deselect:    channel.deselect,
		DeselectAll: channel.deselectAll,
		Reaches: func(agent, name string) bool {
			if v, found := argvPairs[name]; found && v != "" {
				return true
			}
			if v, found := channel.bootEnv[name]; found && v != "" {
				return true
			}
			_, ok := channel.scope.DeliveredTo(agent, name)
			return ok
		},
	}) {
		out.print("[dim]" + d.Head() + "[/dim] " + d.Detail())
		for _, w := range d.Warnings() {
			out.print("[yellow]" + w + "[/yellow]")
		}
	}
	for _, line := range packload.ActiveSetLines(sets) {
		out.print("[dim]" + line + "[/dim]")
	}
	if channel.bareNote != "" {
		out.print("[yellow]" + channel.bareNote + "[/yellow]")
	}
}

// ensureStorage wraps storage.EnsureGlobalStorage, wiring the v2 layout
// migration (audit 2026-07-18 §B#2: passing nil left the dangling-mise-symlink
// heal + layout-version stamp as dead code that never ran under the gate).
// canReclaim returns false — the conservative fail-safe (DEFER the heal
// when it can't confirm no live jail holds the store, leaving the marker
// unstamped to retry); the full live-container probe is the run-slice's concern,
// and declining is always safe. insideJail short-circuits (never scans /mise).
//
// It is a METHOD, and was a package-level func until the launch needed a stream:
// warnf wrote the PROCESS os.Stderr, so the migration's own messages bypassed the
// launch-log tee that AGENTS.md says everything printed goes through (attachLaunchLog
// sets o.Stderr above the call), and no test could capture them. Both facts are the
// same missing receiver.
//
// It returns EnsureGlobalStorage's error and nothing else. The legacy base-home refusal
// that used to follow it (noteLegacyBaseHome, and its YOLO_ALLOW_LEGACY_BASE_HOME hatch)
// is gone with the shared mount it guarded: no jail mounts <state>/home at /home/agent any
// more and no seed copies from it, so its legacy bytes are unmounted, unread, and nothing
// a launch has cause to refuse over (the maintainer's OQ-BH13 ruling,
// docs/reference/jail-home.md#why-its-this-way). `yolo check` still reports
// them, as optional cleanup.
func (o *Options) ensureStorage() error {
	return storage.EnsureGlobalStorage(func() {
		insideJail := o.Getenv("YOLO_VERSION") != ""
		storage.MigrateStorageLayout(insideJail, func() bool { return false }, func(msg string) {
			fmt.Fprintln(o.Stderr, msg)
		})
	})
}

// runContainer is the post-config flow: the attach-to-existing decision
// (with orphan reaping), then the fresh-launch path (config-change approval,
// workspace flock + raced re-check, stale-container removal, image load, argv
// assembly, host-service start, tracking/owner-PID, port forwarding, the
// run_with_proxy launch with the FROZEN teardown guard stack).
//
// channel is the profile/provider environment Run composed above the dispatch. This arm
// consumes it rather than re-deriving any part of it: assembly emits it onto the argv,
// and the credential pre-flight answers against it. jailDaemons is the same shape of
// value for the same reason — one composed YOLO_JAIL_DAEMONS payload per launch, which
// assembly serializes and the native arm declines (packservices.go's jailDaemonsFor).
func (o *Options) runContainer(cfg *jsonx.OrderedMap, rt, repoRoot, cname string, staged stagedPacks,
	injectedArgs []string, channel *packChannel, jailDaemons []loopholes.JailDaemonSpec) int {
	out := o.pr(o.Stderr)
	// Staged above the dispatch (see Run): this path consumes the result rather than
	// producing it. packStaging is this launch's own pack tree, the one /ctx/packs binds on a
	// fresh launch; loadedPacks is what the mount assembler reads declarations from. An attach
	// binds nothing and reads the running jail's tree instead (attachExisting).
	packStaging, loadedPacks := staged.root, staged.packs

	// Command construction (needed for both exec and run paths).
	//
	// The flags are already in injectedArgs: Run resolves them above the backend dispatch,
	// from the staged set and the launch's effective profile table, and this arm consumes
	// that one result rather than repeating the fold (see the note at the injection site).
	// An ATTACH into a jail whose packs differ from the configured ones injects its own
	// (runningJailPackView), since a running jail keeps the packs it booted with.
	fullCommand := append([]string{}, injectedArgs...)
	targetCmd := "bash"
	if len(fullCommand) > 0 {
		targetCmd = shquoteJoin(fullCommand)
	}

	// THE WORKSPACE LAUNCH LOCK, from here on both paths (holdLaunchLock): the attach decision,
	// the skills and briefing refresh into the workspace's shared staging, the attach's contract
	// gate, and on a fresh launch everything up to its container running. Not before staging any
	// more: the pack tree is this launch's own (packtree.go), so there is nothing shared to
	// protect until here. Before the orphan sweep, so a reaped orphan of THIS workspace leaves
	// its host-services dir to this relaunch (stopLoopholes' guard).
	// THE ARRIVAL, which may have to wait for the previous jail's keeper and then decide again
	// (docs/reference/jail-keeper.md JL-D28, JL-D12): a keeper still ending this
	// workspace's jail is waited for with the launch lock RELEASED, since its teardown's guards take
	// that lock non-blocking and would otherwise back off and leak what they clean, and the
	// decision is then made again from the top, because another launch may have started a jail
	// meanwhile.
	var reapSnap yoloContainerSnapshot
	var lockHeldAtProbe bool
	var restartedFromAttach bool
	for {
		o.holdLaunchLock(cname)
		lockHeldAtProbe = o.launchLock != nil && !o.launchLock.isClosed()

		// Sweep jails orphaned by an uncatchable kill before the attach decision. The early attach
		// gate swept them already, under this lock, when it ran (tryEarlyAttach).
		if o.earlyReap != nil {
			reapSnap = *o.earlyReap
			o.earlyReap = nil
		} else {
			o.withPhase("launch.reap_orphaned_jails", "Checking for orphaned jails", func() bool {
				reapSnap = o.reapOrphanedJailsSnapshot(rt)
				return true
			})
		}

		existingCID := ""
		if !o.NeverAttach {
			// TRI-STATE (PR-D8 of docs/reference/podman-readiness.md): a runtime that could
			// not say whether this workspace's jail is running refuses the launch, rather than
			// starting a fresh one beside a jail that may be up.
			probeSp := o.Perf.Span("launch.probe_running_container")
			var cid string
			var known bool
			probeCached := false
			if o.earlyAttach != nil {
				// The early attach gate found this jail running (earlyattach.go): its answer stands.
				known = true
				cid = o.earlyAttach.cid
			} else if reapSnap.known && !reapSnap.reaped[cname] && strings.HasPrefix(cname, "yolo-") {
				known = true
				probeCached = true
				if _, ok := reapSnap.live[cname]; ok {
					cid = cname
				}
			} else {
				cid, known = o.probeRunningContainer(cname, rt, attachProbeTimeout)
			}
			if probeCached {
				probeSp.EndWith(perf.Attr{Key: "cached", Value: "true"})
			} else {
				probeSp.End()
			}
			if !known {
				out.printf("[bold red]Refusing to launch: could not ask %s whether this workspace's "+
					"jail (%s) is already running.[/bold red]", rt, cname)
				out.printf("[dim]Launching fresh could start a second jail beside a running one. Run "+
					"`%s` to diagnose, then launch again.[/dim]", runningListCommand(rt))
				return 1
			}
			existingCID = cid
		}

		if existingCID != "" && o.earlyApproval != nil {
			o.pr(o.Stderr).print("[bold red]A jail started after the early config approval. Nothing was recorded.[/bold red] Run `yolo` again to attach.")
			return 1
		}
		if existingCID != "" {
			if o.TrialLayer != nil {
				out.printf("[bold red]Refusing trial launch: a jail (%s) is already running for this workspace.[/bold red]", cname)
				out.print("[dim]An attach never re-stages, so a trial cannot join a running jail. Stop it with `yolo stop`, then run `yolo try` again.[/dim]")
				return 1
			}
			if o.Update {
				o.refuseFreshAttach()
				return 1
			}
			// A JAIL WHOSE KEEPER DIED is not entered (JL-D13, as OQ-JL7 ruled): its sessions run on
			// without host services, and `yolo stop` then a launch is the remedy.
			keeperProbeSp := o.Perf.Span("launch.probe_keeper")
			unkept := o.refuseUnkeptJail(cname, rt)
			keeperProbeSp.End()
			if unkept {
				return 1
			}
			// The attach's window over the workspace's shared staging ends inside attachExisting,
			// once its contract gate has passed (contracttags.go) and it has refreshed the skills
			// and briefing staging from the running jail's own pack tree; the exec reads none of
			// it back. Held across the attach session, the lock would make every other terminal in
			// the workspace wait for this one to exit. Held through the gate, because a gate that
			// restarts the jail continues below as a fresh launch, and the stopped jail's teardown
			// leaves its host-services dir alone only for a launch holding the lock.
			//
			// A launch that WAITED for the lock found this jail because the launch it waited for
			// started it, so it gets the raced banner, as it did when it waited further down.
			if rc, restarted := o.attachExisting(cname, rt, targetCmd, cfg, staged, channel, o.launchLockWaited, o.releaseLaunchLock); !restarted {
				return rc
			}
			// Restarted: the jail this entry could not use is stopped and gone, and this launch
			// is now a fresh one — the path below, lock still held. Or its count found the jail's
			// keeper ending it, which is waited for below.
			reapSnap = yoloContainerSnapshot{}
			restartedFromAttach = true
		}
		// EVERY FRESH LAUNCH WAITS FOR AN OLD KEEPER (JL-D28 (1)): one keeper per container name at
		// every instant. The attach-skew restart has waited already, holding the lock (JL-D26).
		keeperProbeSp := o.Perf.Span("launch.probe_keeper")
		kState := probeKeeper(cname)
		keeperProbeSp.End()
		if kState == keeperGone {
			break
		}
		if !o.awaitPreviousKeeper(cname) {
			return 1
		}
	}

	if o.fastAttached {
		var ok bool
		staged, channel, injectedArgs, jailDaemons, ok = o.materializeFreshPacksAfterFastAttach(cfg, rt, cname, staged.hostImportExclusions)
		if !ok {
			return 1
		}
		packStaging, loadedPacks = staged.root, staged.packs
		fullCommand = append([]string{}, injectedArgs...)
		targetCmd = "bash"
		if len(fullCommand) > 0 {
			targetCmd = shquoteJoin(fullCommand)
		}
	}

	// --- Fresh launch: config-change approval ---
	// Retry only this workspace's previously claimed outcomes while the launch
	// lock is held, before a new keeper can own this name. Uncertain runtime or
	// a still-counted ending session leaves the old generation intact.
	cfgCheckSp := o.Perf.Span("launch.check_config_changes")
	o.retireWorkspaceMCPOutcomes(cname)
	o.logRecord("decision: fresh launch of %s (no running jail to attach to)", cname)
	// THE PROMPT IS UNLOCKED (LA-D3): the launch lock is given up for the y/N and taken back after
	// it, and the jail and its keeper are probed again under it (freshLaunchAfterPrompt).
	o.promptGuard = o.freshLaunchPromptGuard(cname)
	if o.earlyApproval == nil {
		o.approvalAsked = false
	}
	if !o.recordEarlyConfigApproval(cfg, rt, cname, loadedPacks) {
		o.promptGuard = nil
		cfgCheckSp.End()
		return 1
	}
	o.promptGuard = nil
	// Only a launch that asked has given the lock up: a quiet one re-checks nothing. An early approval
	// asked before the orphan sweep, so that sweep is still this launch's listing.
	askedSinceReap := o.earlyApproval == nil && o.approvalAsked
	if askedSinceReap && !o.freshLaunchAfterPrompt(cfg, rt, cname) {
		cfgCheckSp.End()
		return 1
	}
	cfgCheckSp.End()
	o.skillImportGatePassed = true
	// THE GATE'S GRANTS, on what this launch serves: the payload and channel were composed above
	// the dispatch from the approval record, and the argv below binds what this gate approved.
	grantsSp := o.Perf.Span("launch.recompose_grants")
	var recomposeErr error
	channel, jailDaemons, recomposeErr = o.recomposeForApprovedGrants(cfg, rt, loadedPacks, channel, jailDaemons)
	grantsSp.End()
	if recomposeErr != nil {
		o.printProviderRefusal([]string{"Refusing to launch: " + recomposeErr.Error()})
		return 1
	}
	// A DOORWAY WHOSE HOST SERVICE THE PLACEMENT RULE REFUSES refuses the launch here, before the
	// keeper's spawn and the jail's start (doorwayplacement.go, HS-D34): the jail's adapter would run
	// with no endpoint and answer every request ServiceUnreachable.
	doorwaySp := o.Perf.Span("launch.check_doorway_placement")
	doorwayErr := o.refusePlacementOfJailDoorways(rt, cfg, loadedPacks, jailDaemons)
	doorwaySp.End()
	if doorwayErr != nil {
		o.pr(o.Stderr).printf("[bold red]Refusing to launch: %s[/bold red]", doorwayErr.Error())
		return 1
	}
	if o.Update && config.InJail() {
		if err := freshJailForkPinRefusal(packload.Forks(loadedPacks)); err != nil {
			out.printf("%s", err.Error())
			return 1
		}
	}

	artifactsSp := o.Perf.Span("launch.write_config_artifacts")
	o.freezeLaunchMCP(rt, cfg, loadedPacks, o.launchMCPSelection, "")
	// --- Freeze this launch's config artifacts under <workspace>/.yolo ---
	o.writeLaunchConfigArtifacts(cfg)
	// ZRL-D12: the effective-config record beside the baseline. Its token is frozen into the
	// container through assembleInput, as the live-mounts token is.
	effectiveConfigToken := o.writeEffectiveConfigRecord(rt, cname, cfg)
	artifactsSp.End()

	// --- Workspace flock (non-blocking first, then blocking with a notice) ---
	//
	// Both notices go to STDOUT, alongside the "Attaching to jail started by
	// another process" line the wait usually ends in: the two are one sequence to
	// the reader — why the terminal paused, and what it did when the pause ended —
	// and splitting them across streams would let a piped log show one without the
	// other.
	//
	// NORMALLY ALREADY HELD: this function took it above the attach decision (holdLaunchLock),
	// and this path uses that hold rather than taking the file a second time — which, in one
	// process, would wait on itself. The acquisition below is for a launch whose hold could not
	// open the lock file.
	lock := o.launchLock
	lockWasHeld := lock != nil && !lock.isClosed()
	if !lockWasHeld {
		lockDir := filepath.Join(paths.GlobalStorage(), "locks")
		_ = os.MkdirAll(lockDir, 0o755)
		lockSpan := o.Perf.Span("launch.acquire_workspace_lock")
		var lerr error
		lock, lerr = acquireWorkspaceLock(filepath.Join(lockDir, cname+".lock"), o.Workspace,
			lockNotices{
				warn:    func(msg string) { out.printf("[dim]Warning: %s[/dim]", msg) },
				waiting: func(msg string) { out.printf("[bold cyan]%s[/bold cyan]", msg) },
			})
		lockSpan.End()
		if lerr != nil {
			out.printf("[bold red]%s[/bold red]", lerr.Error())
			return 1
		}
	}

	// Re-check after acquiring the lock — another process may have won.
	if !o.NeverAttach {
		recheckSp := o.Perf.Span("launch.recheck_running_container")
		var raced string
		recheckCached := lockHeldAtProbe && lockWasHeld && !restartedFromAttach
		if !recheckCached {
			raced = o.findRunningContainer(cname, rt)
		}
		if recheckCached {
			recheckSp.EndWith(perf.Attr{Key: "cached", Value: "true"})
		} else {
			recheckSp.End()
		}
		if raced != "" {
			if o.Update {
				o.refuseFreshAttach()
				return 1
			}
			if o.refuseUnkeptJail(cname, rt) {
				return 1
			}
			if rc, restarted := o.attachExisting(cname, rt, targetCmd, cfg, staged, channel, true, lock.Close); !restarted {
				return rc
			}
			reapSnap = yoloContainerSnapshot{}
		}
	}

	// Remove any stopped container left from an unclean shutdown.
	//
	// ⚠ A REMOVAL THAT FAILS MEANS THE CONTAINER IS NOT STALE, and ignoring that cost the
	// macOS nightly TestConcurrentLaunchesInOneWorkspace repeatedly (shard 9 of runs
	// 34995936829 and 35033142943). The return value was discarded here, so the launch went
	// on to CREATE and the runtime answered:
	//
	//	Error: creating container storage: the container name "yolo-002-…" is already in
	//	use by e1e5de83…
	//
	// rc 125, and the second launch never attached.
	//
	// THE WINDOW IS BETWEEN `created` AND `running`. The post-lock re-check above asks
	// findRunningContainer, which is deliberately narrow; a container the other launch has
	// created but not yet started is invisible to it, visible to findExistingContainer, and
	// refused by `rm` precisely because it is alive. Locally the first container is running
	// long before the second launch looks, which is why this passes on an unloaded machine
	// and fails on a loaded runner — the window is real, just usually too small to hit.
	//
	// So a failed removal is treated as what it is — evidence of a live container — and the
	// launch waits for it to become attachable rather than racing it to a name collision.
	findStaleSp := o.Perf.Span("launch.find_stale_container")
	var stale string
	var staleKnown bool
	staleCached := false
	if lockHeldAtProbe && lockWasHeld && reapSnap.known && reapSnap.allKnown && !reapSnap.reaped[cname] && strings.HasPrefix(cname, "yolo-") {
		staleKnown = true
		staleCached = true
		if _, ok := reapSnap.all[cname]; ok {
			stale = cname
		}
	} else {
		stale, staleKnown = o.probeExistingContainer(cname, rt, 0)
	}
	if staleCached {
		findStaleSp.EndWith(perf.Attr{Key: "cached", Value: "true"})
	} else {
		findStaleSp.End()
	}
	knownGone := staleKnown && stale == ""
	if stale != "" {
		o.pr(o.Stderr).printf("Removing stale container %s...", cname)
		rmStaleSp := o.Perf.Span("launch.remove_stale_container")
		removed := o.removeStaleContainer(cname, rt)
		rmStaleSp.End()
		if removed {
			knownGone = true
		}
		if !removed && !o.NeverAttach {
			waitSp := o.Perf.Span("launch.wait_running_container")
			live := o.waitForRunningContainer(cname, rt)
			waitSp.End()
			if live != "" {
				if o.Update {
					out.printf("Refusing --update: this workspace already has a running jail, and preparation cannot change the environment it is using.")
					out.printf("Stop it with `yolo stop`, then retry `yolo --update -- <command>` as a fresh launch.")
					return 1
				}
				if o.refuseUnkeptJail(cname, rt) {
					return 1
				}
				if rc, restarted := o.attachExisting(cname, rt, targetCmd, cfg, staged, channel, true, lock.Close); !restarted {
					return rc
				}
				removed = true // attached to (or restarted into) a live container, not a wedged leftover
			}
		}
		// A WEDGED STOPPED CONTAINER IS NOT COVERED BY THE WAIT ABOVE. The plain `rm` refused it,
		// but it never becomes running, so waitForRunningContainer gives up and the launch would go
		// on to create into a name collision. Force-remove a container the runtime does NOT report
		// as running, exactly as the keeper's confirmGone does for one it stopped
		// (forceRemoveStoppedContainer is never for a container that may run); a container that IS
		// running, or that even a forced removal does not clear, is refused with the removal named.
		if !removed {
			clearSp := o.Perf.Span("launch.clear_stale_remainder")
			cleared := o.clearStaleRemainder(cname, rt)
			clearSp.End()
			if cleared {
				removed = true
				knownGone = true
			}
		}
		if !removed {
			o.pr(o.Stderr).printf("[bold red]Refusing to launch: a container named %s exists and could not "+
				"be removed, so the container this launch creates would collide with it.[/bold red] "+
				"[dim]Remove it with %s and launch again.[/dim]", cname, containerRemoveCommand(rt, cname))
			return 1
		}
	}

	// The fresh branch is committed once every attach and stale-removal alternative is spent, and
	// before this launch prepares anything of its own (a dry run or a seal is no launch of its own).
	if !o.DryRun && !o.Sealed {
		o.InvocationScope.commitBranch("launch", cname)
	}
	if staged.root == "" {
		var ok bool
		staged, ok = o.materializeRunPacks(cname, staged)
		if !ok {
			return 1
		}
		packStaging, loadedPacks = staged.root, staged.packs
	}
	skillsOK := o.prepareFreshSkillPayloads(cname, rt, staged)
	if !skillsOK {
		return 1
	}
	o.noteWorkspaceMCPSources(cfg, loadedPacks, jailHome)

	// No container of this name will be attached to from here: this is a fresh launch. So the
	// shared staging tree a jail launched before per-launch pack trees bound can go, once the
	// runtime answers that no container of the name exists (packtree.go).
	retireSp := o.Perf.Span("launch.retire_stale_state")
	o.beginRetireProbe(cname, rt, knownGone)
	o.retireLegacyPackStaging(cname, rt)
	// The same known-gone evidence retires the prepared-HTTP ownership record an earlier launch of
	// this container left when it ended uncleanly, which would otherwise refuse this launch's HTTP
	// front (privatehttpownership.go).
	o.retireStalePreparedHTTPOwnership(cname, rt)
	o.endRetireProbe()
	retireSp.End()

	// Settings checks are pure launch preflight. Run them after the attach decision, but before
	// auto-capture, fork builds, image work or any shared service publication. The exact frozen
	// bytes travel in the keeper plan and are published only after the terminal disclosure.
	if !o.Sealed {
		settingsSp := o.Perf.Span("launch.settings_preflight")
		settingsSet := loopholes.NewHostSet(loopholes.LaunchBlock(cfg)).WithPackFreeHTTPProxies(cfg, o.Workspace)
		allowSettings := o.loopholeAllow(rt, cfg)
		o.discloseSettingsCheckHostExec(staged.packs, settingsSet, cfg, allowSettings)
		settingsOK := o.prepareLoopholeSettingsForStart(settingsSet, cfg, allowSettings)
		settingsSp.End()
		if !settingsOK {
			out.printf("[bold red]Refusing to launch: %s[/bold red]", richtext.Escape(o.startupRefusal.Error()))
			return 1
		}
	}

	// AUTO-CAPTURE (OQ-PD18, install-capture.md slice 7): every selected pack's `via: "installer"`
	// program this machine has never recorded is captured now, in a throwaway jail of its own, so
	// that this workspace and every later one materialize the install instead of downloading it.
	//
	// HERE, on the fresh-launch path below every attach site (OQ-PD25), and the placement carries
	// four decisions:
	//
	//   - NOT ON AN ATTACH. OQ-PD18 rules it "on first launch", and an attach never is one: the
	//     jail it enters was started by a fresh launch that met the miss first. Above the dispatch
	//     it ran again for every terminal that joined, and on Apple Container its jail cannot
	//     start beside the running one (INFERRED from docs/research/macos-backend-performance.md
	//     §7, which MEASURED that a second unsealed jail cannot).
	//   - BELOW the macos-user return, so this is the CONTAINER arm's call, asking for the
	//     container jail's platform. The macos-user arm makes its own, before its dispatch, for
	//     a darwin one (autocapture.go).
	//   - ABOVE the image load, so the capture jail's own launch is the thing that builds and
	//     loads the image, and this launch reuses it. It is BLOCKING and it says so while it
	//     works: on a fresh machine the first launch grows by one installer download per
	//     uncaptured program (~205 MiB for claude).
	//   - UNDER THE LAUNCH LOCK, as the fork builds and the image load are: a second terminal in
	//     this workspace waits for this jail and then attaches to it, rather than capturing too.
	//
	// It cannot fail this launch. Every outcome inside is a warning (autoCapture in
	// internal/cli), because nobody asked for this work and a machine that cannot do it
	// must still get its jail.
	//
	// Spanned because it is the pipeline's biggest HIDDEN cost: a fresh machine's
	// first launch grows by one installer download per uncaptured program, and
	// the very first nested --timing run measured 109 of its 125 seconds in
	// this call — every bit of it between two spans, pointing at nothing.
	prepSp := o.Perf.Span("launch.prepare_programs")
	status := o.prepareOrdinaryPrograms(cfg, rt, repoRoot, staged.packs, channel)
	prepSp.End()
	if status != 0 {
		return status
	}
	// EACH CHECKED PRIVATE CLIENT'S HTTP FRONT joins this launch's jail daemons (slice 3.4): the
	// front serves the client and seals its generation, which the keeper hands the container
	// beside the client's binding (insertPrivateClientEnv). It requires readiness, so a front
	// that cannot seal stops the boot (serviceEndpointEnvArgs names it). None under the seal.
	if !o.Sealed {
		jailDaemons = append(slices.Clone(jailDaemons), privateHTTPFrontDaemons(o.privateClientEntrypoints)...)
	}
	// THE STORE PROBES START HERE, ahead of the captures, the tap programs and the fork plan, none of
	// which they read (startStoreProbes). Joined after the startup region; the deferred join covers
	// every return before that, so no probe outlives the launch.
	coord := newProgressCoordinator(o.Stderr, o.progressConfig())
	defer coord.Close() // stops the row timer: elapsed time and heartbeats
	// A launch that gave its lock up to ask the config question hands them no listing, so they list the
	// runtime themselves: the sweep's predates the answer, however long that took, and a jail started
	// meanwhile would read as not live (releaseLaunchLock drops the early gate's sweep for the same reason).
	probeSnap := reapSnap
	if askedSinceReap {
		probeSnap = yoloContainerSnapshot{}
	}
	probes := o.startStoreProbes(rt, coord, probeSnap)
	defer probes.join()
	o.withPhaseSpan("launch.auto_capture", "Capturing installer programs", func(sp *perf.Span) bool {
		o.autoCaptureInstallerPrograms(staged.packs, containerJailPlatform(), sp)
		return true
	})
	// HOMEBREW TAP PROGRAMS (docs/reference/private-tap-programs.md PT-D1..PT-D8, PT-D12):
	// runs host-side on the fresh-container branch ONLY (after every attach decision), checks
	// podman VM arch before invoking brew, admits verified bytes into the tap store, and binds
	// one read-only file per program into /run/yolo/tap-programs/<bin>.
	var tapDeliveries []tapProgramDelivery
	if !o.Sealed {
		var tapOK bool
		tapSp := o.Perf.Span("launch.prepare_tap_programs")
		tapDeliveries, tapOK = o.prepareTapPrograms(context.Background(), staged.packs, containerJailPlatform(), rt, o.podmanVMArch())
		tapSp.End()
		if !tapOK {
			probes.join()
			coord.Close()
			lock.Close()
			return 1
		}
	}

	// THE FORK BUILDS (forkbuild.go; OQ-FP4, eager at the notch's readiness act): every selected
	// fork this machine holds no build of at its pin is built now, in a sealed jail of its own, and
	// this jail is handed each fork's store key or the reason it has none. A hit builds nothing, and
	// no outcome of the slot itself fails this launch (§9); the refusal of a missing patched build
	// below does (missingbuilds.go). HERE, below every attach site (FP-D14): a running jail read
	// its decisions once at boot, so a build an attach waited for would reach no jail. Under the
	// launch lock, as the image load is: a second terminal in this workspace waits for this jail
	// and then attaches to it.
	//
	// THE TREE ARM, beside the fork builds in their slot and for their reasons (patchedtrees.go;
	// docs/reference/pi-extensions.md §6.1, §8.1): each patched extension's check and advance, and
	// the per-launch copy its jail mounts read-only. Below every attach site, under the launch lock.
	//
	// ONE ACT FOR BOTH (buildslot.go, XB-D10): every key of the slot runs at once in the build act's
	// pool, under one interrupt scope, with the image's own build started beside it.
	//
	// THE REFUSALS THE SLOT DECIDES follow it at once (runForkBuildSlotAndRefusals, the macos-user
	// arm's sequence too): a patch series that does not apply (patchfailures.go; PF-D81, PF-D83) and
	// a missing patched build (missingbuilds.go; PPX-D40, PF-D77) refuse the launch here, before the
	// image step and the boot, whatever the command.
	o.addPackTreePins(staged.packs, rt)

	var agentsPath string

	// yolo's OWN binaries, and the flake bundle beside them. They are BIND-MOUNTED
	// into the jail rather than baked into the image (jailprefix.go): that is what
	// keeps `goSrc` out of the image derivation, so a commit under cmd/ or
	// internal/ costs neither an image rebuild nor a `podman load`.
	//
	// Resolved BEFORE the image, not after, for two reasons. A live checkout has to
	// compile them, and finding that out after streaming a multi-gigabyte image
	// would put the cheap failure behind the expensive success. And this is the
	// mount whose absence means the container has no pid1 to exec — a launch that
	// cannot produce it must refuse before it starts making a container at all.
	//
	// THE STARTUP REGION B (startupdag.go, docs/design/concurrent-startup-dag.md Slice 2): the
	// fork builds, the prefix, the store plan and the image; its store prune and mise store nodes
	// started earlier (startStoreProbes). Each node runs on a nodeView copy of o; the results are
	// merged here, on this goroutine, below.
	var (
		forkView    *Options
		prefix      jailPrefix
		storePkgs   storePackagesPlan
		loadedImage image.LoadResult
	)
	// What IMG proves for the fork builds' child launches, which wait for it here rather than behind
	// the image-load lock (parentlaunch.go).
	parentImage := newParentImagePromise()
	regionDAG := startupDAG{Nodes: []startupNode{
		{ID: "FORK", Order: 0, Enabled: true, Run: func(ctx context.Context, out *nodeBuffer) error {
			v := o.nodeView(out, coord, "FORK", 0, "Building forks")
			defer coord.Done("FORK", abandonLine)
			v.wrapBuildActs(o, coord)
			// A failed sibling may leave IMG unstarted, so the region's end settles the promise too.
			v.parentImage = parentImage
			defer context.AfterFunc(ctx, func() { parentImage.settle(nil) })()
			// The slot's refusals are stored, not returned: the main goroutine merges the slot's
			// results first, then reports them, so a refused launch leaves the same state it does today.
			forkView = v
			if code := v.runForkBuildSlotAndRefusals(cfg, rt); code != 0 {
				return nodeExit{Code: code}
			}
			return nil
		}},
		{ID: "PREFIX", Order: 1, Enabled: true, Run: func(_ context.Context, out *nodeBuffer) error {
			v := o.nodeView(out, coord, "PREFIX", 1, "Resolving jail binaries")
			defer coord.Done("PREFIX", abandonLine)
			sp := v.nodeSpan("launch.resolve_jail_prefix")
			p, ok := v.resolveJailPrefix(repoRoot, rt)
			sp.End()
			if !ok {
				return nodeExit{Code: 1}
			}
			v.pr(v.Stderr).printf("[dim]Jail binaries: %s[/dim]", describeJailPrefix(p))
			prefix = p
			return nil
		}},
		{ID: "PLAN", Order: 2, Enabled: true, Run: func(_ context.Context, out *nodeBuffer) error {
			v := o.nodeView(out, coord, "PLAN", 2, "Planning store packages")
			defer coord.Done("PLAN", abandonLine)
			// C4/C5: settle where this launch's packages come from BEFORE the image build, since the
			// answer changes what is built. The store-mounted term is the assembler's own predicate.
			sp := v.nodeSpan("launch.plan_store_packages")
			plan, ok := v.planStorePackages(cfg, rt, repoRoot, v.hostNixMounted(rt))
			sp.End()
			if ok {
				// C5 rides the same plan: the extras profile is appended BEHIND the workspace's own
				// packages, so the farm's first-wins rule reproduces the baked precedence.
				plan, ok = v.addImageExtras(plan, repoRoot)
			}
			if !ok {
				return nodeExit{Code: 1}
			}
			storePkgs = plan
			return nil
		}},
		{ID: "IMG", Order: 3, Enabled: true, Deps: []string{"PLAN"}, Run: func(ctx context.Context, out *nodeBuffer) error {
			defer parentImage.settle(nil) // whatever this node did not prove, no build waits for
			v := o.nodeView(out, coord, "IMG", 3, "Loading image")
			defer coord.Done("IMG", abandonLine)
			// The launch's image context ends a nix build in flight when a sibling fails. The identity
			// memo the prewarm installed stays; a launch without one gets the region's memo, which
			// never reaches o.
			v.imageContext = ctx
			if v.imageIdentity == nil {
				v.imageIdentity = &identityMemo{ctx: ctx}
			}
			if storePkgs.Active {
				parentImage.settle(nil) // the lean image, which no sealed build asks for
			}
			sp := v.nodeSpan("launch.auto_load_image")
			img := v.autoLoadImage(cfg, rt, repoRoot, storePkgs)
			sp.End()
			if !img.OK {
				if err := ctx.Err(); err != nil {
					return err
				}
				return nodeExit{Code: 1}
			}
			loadedImage = img
			parentImage.settle(v.provenImage(cfg, rt, repoRoot, storePkgs, img))
			return nil
		}},
	}}
	regionErr := runDAG(context.Background(), regionDAG, o.Stderr)
	if forkView != nil {
		o.mergeForkSlot(forkView)
	}
	probes.join()
	coord.Close()
	if regionErr != nil {
		lock.Close()
		return startupExitCode(regionErr)
	}
	// The probes' lines and refusals come after the region's, as their canonical Order has them.
	_ = probes.out.flushTo(o.Stderr)
	if probes.err != nil {
		lock.Close()
		return startupExitCode(probes.err)
	}
	if probes.miseErr != nil {
		o.pr(o.Stderr).printf("[bold red]%s[/bold red]", probes.miseErr.Error())
		lock.Close()
		return 1
	}

	shSp := o.Perf.Span("launch.refresh_host_shared")
	o.refreshHostSharedPrograms(staged.packs)
	shSp.End()

	// THE DURABLE DIR, made here because this is a fresh launch and every attach site above
	// has declined: before the briefing that leads with it and the argv that exports it
	// (durabledir.go). A failure is one printed line, never a refusal.
	durSp := o.Perf.Span("launch.ensure_durable_dir")
	o.ensureDurableDir(rt, cfg)
	durSp.End()

	// Retire jail-made workspace venvs from the old shared-store model.
	venvSp := o.Perf.Span("launch.retire_jail_venv")
	o.retireJailMadeVenv(cfg)
	venvSp.End()

	var sp *perf.Span
	// THIS WORKSPACE'S CURRENT IMAGE, recorded before anything can reap
	// (OQ-LS3). It is the retention evidence that replaced `--keep-images`: the
	// reaper keeps the union of these pointers and whatever `podman ps` says is
	// running, so a launch that does not record one leaves its own image
	// unprotected the moment the jail stops. currentimage.go carries the window
	// that survives and what a failed write costs.
	recordImageSp := o.Perf.Span("launch.record_current_image")
	o.recordCurrentImage(loadedImage, cname)
	recordImageSp.End()

	// LEDGER C USED TO BE REAPED HERE, before the container started, and it
	// MOVED into the post-launch housekeeping slot (OQ-BF5, housekeeping.go).
	// The property that justified this placement — this launch's own image is
	// already in the load sentinel AddLoadedPath just wrote — holds in the slot
	// too, and holds MORE strongly there: by then the container exists, so the
	// reap's own `podman ps` guard sees it directly. What changes is that a
	// first pass over a backlog stops holding the launch: fourteen multi-GB
	// `rmi` in front of a jail start, on the one machine that had never run it.

	// THE LEGACY HOME MOVES HERE (legacyhome.go commitHome): the config approval, the image build
	// and every refusal before them have passed, so the launch is committed, and prepareWsState is
	// the first write into the home.
	commitSp := o.Perf.Span("launch.commit_home")
	commitOK := o.commitHome()
	commitSp.End()
	if !commitOK {
		return 1
	}

	liveSp := o.Perf.Span("launch.prepare_live_files")
	var liveBoot *liveFilesBoot
	if !o.Sealed && rt == "podman" && o.launchID() != "" { // parity: Honored — fresh unsealed Podman launches create the live-files anchor.
		liveFilesDir := paths.LiveFilesDir(cname, o.launchID())
		plan := planPackFilesMounts(loadedPacks, o.patchedTreeDirs(), filepath.Join(paths.AgentsDir(), cname))
		err := os.MkdirAll(liveFilesDir, 0o755)
		if err == nil {
			err = writePackTreeLiveFiles(o.packTree, o.launchID())
		}
		if err == nil {
			liveBoot, err = prepareLiveFilesBoot(liveFilesDir, cfg, loadedPacks, plan)
		}
		if err != nil {
			out.printf("[bold red]Could not prepare live pack files: %s. Run yolo again after checking the launch storage.[/bold red]", err.Error())
			lock.Close()
			return 1
		}
	}

	liveSp.End()
	// ws_state overlay prep.
	sp = o.Perf.Span("launch.prepare_ws_state")
	wsState := o.prepareWsState(cfg, loadedPacks, rt, liveBoot)
	sp.End()

	// THE UNIFIED WORKSPACE HOME (unifyhome.go, UHP-D6): after prepareWsState, which makes the
	// slice's state directories real and copies old overlays into them, so a link laid earlier
	// would be replaced, and before anything else reads the slice. It merges the workspace's other
	// homes when none runs and composes this slice; it never refuses the launch.
	sp = o.Perf.Span("launch.unify_home")
	o.unifyHome(cfg, wsState, loadedPacks, rt)
	sp.End()

	// yolo-user-env.sh (frozen writer) and the per-agent env files, both from the ONE
	// credential gate's answer (deliverChannel, OQ-CN6): the shared file carries what every
	// process may see, each profiled agent's file what only it receives. The map is the
	// channel's hydration, not a second ResolveEnvSources pass: one walk, one set of
	// warnings, and the files cannot describe a channel the pre-flight below checked a
	// different copy of. These files are the channel's ONLY crossing (per-entry delivery,
	// the writer's doc): the argv carries none of it, so the container's frozen environment
	// holds no provider state for a later exec to inherit, and this same write is what an
	// attach performs to deliver a different profile into a running jail.
	userEnv := channel.userEnv
	// THE FIRST SESSION'S ID, minted here rather than beside its exec below, because its entry
	// snapshot is written now (sessionsnapshot.go): one id for the session's snapshot and for its
	// hangup, never two.
	sessionID := newSessionID()
	sp = o.Perf.Span("launch.deliver_channel")
	deliverErr := deliverChannel(wsState, rt, sessionID, channel)
	sp.End()
	if deliverErr != nil {
		o.refuseSnapshotWrite(deliverErr)
		lock.Close()
		return 1
	}
	// THE JAIL'S --with-credentials GRANT FILE (jailgrant.go, ES-D37): written here, once, by the
	// fresh launch alone, outside the workspace (and on Apple Container copied into the home it
	// binds), never on the argv. An attach never reaches this line, so no later entry changes it.
	sp = o.Perf.Span("launch.stage_jail_grant")
	grantErr := o.stageJailGrant(cname, rt, wsState)
	sp.End()
	if grantErr != nil {
		out.printf("[bold red]Refusing to launch: %s[/bold red]", richtext.Escape(grantErr.Error()))
		out.print("[dim]Free the disk or fix the directory's permissions, then launch again; or launch " +
			"without --with-credentials.[/dim]")
		lock.Close()
		return 1
	}
	// THE JAIL THIS LAUNCH STARTS HOLDS ITS GRANT (jailgrant.go): named beside the gate's lines,
	// which say a granted name is every process's. An attach that restarted the jail reaches here
	// too, so the grant is this launch's own, never the stopped jail's.
	o.heldGrant = o.jailGrant
	o.noteCredentialScope(channel)
	o.noteHeldGrant(grantFreshJail, "", channelProfiled(channel))
	// What this launch's jail-daemon payload left out because no profile selects it (OQ-CN7
	// (b)). Here, on the fresh path, because only a fresh launch starts daemons: an attach's
	// selection starts none, and settles a daemon it needs and the jail lacks as skew instead.
	o.noteUnstartedProfileDaemons()
	// And what it set aside because a later pack declares the same service name (NC-D59).
	o.noteShadowedServices()
	// And each loophole whose pointer this nested launch takes from the launching jail, starting
	// none of its daemons (parentjailpointers.go, SSO-D2).
	o.noteParentJailPointers(cfg, channel)

	// THE HOST-SERVICES DIR IS NOT CREATED HERE, and it used to be, on both arms of this
	// gate. startLoopholesMatching's first statement creates it, broker or no broker, and
	// that call precedes the container start, so the bind source still exists when podman
	// needs it. What the second creation here added was a leak: the refusals between this
	// line and the spawn (a host_files collision, the skeleton, the provider pre-flights…)
	// never reach stopLoopholes, so each refused launch left an empty
	// /tmp/yolo-host-services-<8hex> behind (TestARefusedFreshLaunchLeavesNoHostServicesDir,
	// and TestOnlyTheSpawnCreatesTheHostServicesDir keeps the spawn the only creator).
	//
	// ON THIS PATH THE SPAWN IS THE KEEPER'S (keeper.go's run, through startPlannedLoopholes),
	// and this process never creates the dir. The keeper starts at startKeeper, below the
	// reclaim prompt (maybeOfferReclaim), so Ctrl-C at that prompt finds no dir to leave
	// behind. Once the keeper has made it, the keeper's teardown removes it (stopLoopholes,
	// through teardownAfterExit from endJail, or from unwindUnstarted, under stopLoopholes'
	// container checks), and this launch dying before the jail is ready reaches that teardown
	// too: the keeper hears the lifeline close and ends the jail (beforeReady). Only a keeper
	// that dies without its teardown (SIGKILL, OOM) leaves the dir in place
	// (docs/reference/jail-home.md).
	//
	// NO DAEMON IS ENSURED HERE ANY MORE: the Claude broker used to be ensured as the
	// machine-wide singleton before the argv was built (brokerEnsure, deleted with HD-R1). It is
	// this jail's own now, spawned by the keeper with the rest of its host services, AFTER the
	// argv. What that early ensure also did, without saying so, was mint the CA and leaf the
	// argv mounts into the jail; so the mint is done here, before the argv, on its own
	// (mintBrokerCertificates).
	sp = o.Perf.Span("launch.mint_broker_certs")
	o.mintBrokerCertificates(rt, cfg)
	sp.End()
	socketsDir := hostServiceSocketsDir(cname, o.IsMacOS)

	// Store-prune gate (host-only; never from inside a jail — an inner CLI can't
	// see its siblings).
	//
	// THE ORPHAN-RELAY REAP THAT SHARED THIS ENUMERATION IS GONE. It existed
	// because a per-jail relay outlived the yolo process that spawned it, so a jail
	// ended from an attach session leaked one. There are no per-jail relays any
	// more: the front that replaced them is a goroutine in this process and dies
	// with it, and the daemon behind it is host-wide on purpose. A relay left over
	// from a PRE-UPGRADE yolo is swept by `yolo prune --apply`, which keeps that
	// sweep for exactly one release.
	storePruneOK := false
	// A sealed build prunes nothing: its /mise is its own, and it has no reason to (seal.go). The
	// PRUNE node probed the running jails when it ran.
	if probes.pruneRan && probes.liveKnown && len(probes.live) == 0 {
		storePruneOK = true
	}

	// Cache relocations: read from the HOST user config only (never the merged
	// config — see config.LoadCacheRelocations for the threat model) and
	// provisioned BEFORE the argv is assembled. Both halves of the ordering
	// matter: podman kills the whole container with a bare
	// "statfs …: no such file or directory" when a bind source is missing, and
	// the mountpoint it would otherwise invent for us is root-owned. A failure
	// here is fatal rather than a warning — continuing would start a jail whose
	// cache silently sits back on the filesystem the user moved it off.
	//
	// UNDER THE SEAL there are none, and none of the rest of this block's host crossings either —
	// the host-CAS alias, host_files, the machine-scope pack dirs (seal.go): a fork build's
	// ~/.cache is its own workspace's, and it gets no host file of any kind.
	var relocations []config.CacheRelocation
	var relErr error
	if !o.Sealed {
		sp = o.Perf.Span("launch.cache_relocations")
		relocations, relErr = config.LoadCacheRelocations(func(msg string) {
			out.printf("[yellow]Warning: %s[/yellow]", msg)
		})
		if relErr == nil && rt != "container" {
			relErr = storage.EnsureCacheRelocations(relocations)
		}
		sp.End()
	}
	if relErr != nil {
		out.printf("[bold red]%s[/bold red]", relErr.Error())
		lock.Close()
		return 1
	}

	var scratchDir string
	if !o.Sealed {
		scratchSetting, scratchErr := config.LoadScratchDir(func(msg string) {
			out.printf("[yellow]Warning: %s[/yellow]", msg)
		})
		if scratchErr == nil && scratchSetting.Set {
			scratchErr = config.CheckScratchDirBoundaries(scratchSetting.Canonical, o.Workspace)
		}
		if scratchErr != nil {
			out.printf("[bold red]%s[/bold red]", scratchErr.Error())
			lock.Close()
			return 1
		}
		if scratchSetting.Set {
			scratchDir = scratchSetting.Canonical
			out.printf("scratch:     %s → %s [dim](read-write, scratch_dir)[/dim]", scratchDir, paths.ContainerScratchDir)
		}
	}

	// L9's host-CAS alias (disk-footprint.md OQ-BF10), decided and
	// provisioned in the same window and for the same two reasons as the
	// relocations above: a missing bind source kills the container, and a
	// destination whose mountpoint does not exist gets a root-owned one invented
	// for it.
	//
	// NO ERROR RETURN AND NO REFUSAL, which is the difference from the block
	// above. A relocation that silently does not take sends the user's 185 GiB
	// back onto the filesystem they moved it off, so it is fatal; an alias that
	// does not take leaves the jail pooling its own copy — the behaviour of every
	// yolo that shipped before this — so refusing a launch over it would trade a
	// working jail for a preference about where bytes live. Every decline is
	// disclosed instead (noteHostCASAlias, at the banner).
	// Resolve the single canonical host mise store BEFORE hostcas planning,
	// persistence mapping, and mount assembly (docs/reference/shared-tool-store-relocation.md).
	// Nested launches keep /mise and sealed builds keep their private per-workspace /mise.
	cacheDir, miseStore := paths.GlobalCache(), jailMiseStoreDir(o.inJail())
	if !o.Sealed {
		var res storage.MiseStoreResolution
		var merr error
		if probes.miseRan {
			res, merr = probes.miseRes, probes.miseErr
		} else {
			sp = o.Perf.Span("launch.resolve_mise_store")
			res, merr = o.resolveLaunchMiseStoreWithLive(rt, out, runtime.LiveSet{
				Names: probes.live,
				Known: probes.liveKnown,
			}, !o.inJail())
			sp.End()
		}
		if merr != nil {
			out.printf("[bold red]%s[/bold red]", merr.Error())
			lock.Close()
			return 1
		}
		miseStore = res.Path
		o.resolvedMiseStore = res.Path
	}

	var hostCAS []hostcas.Disposition
	if !o.Sealed {
		sp = o.Perf.Span("launch.host_cas_alias")
		hostCAS = prepareHostCASAlias(o.planHostCASAlias(rt, relocations, wsState))
		sp.End()
	}

	// User host_files (docs/reference/composed-file-permissions.md). Read with the same
	// scope rule as cache_relocations — a SOURCE-BEARING entry comes only from the
	// host user config, never the merged/workspace one, so a repo cannot decide
	// which host files cross into the jail (config.LoadHostFiles enforces that by
	// construction). probeSource is on host-side only: host paths are deliberately
	// not in a jail's mount namespace, so stat'ing them from a nested run would
	// turn a valid host config into a fatal error.
	//
	// Unlike cache_relocations a failure here is a WARNING, not fatal: every entry
	// renders fail-open in the entrypoint anyway (a missing source falls back to
	// the defaults layer), so a jail that starts without one composed file is the
	// feature degrading, not the jail running against the wrong storage.
	var hostFiles []config.HostFileEntry
	var hfErr error
	sp = o.Perf.Span("launch.stage_host_files")
	if !o.Sealed {
		hostFiles, hfErr = config.LoadHostFiles(cfg, func(msg string) {
			out.printf("[yellow]Warning: %s[/yellow]", msg)
		}, !o.inJail())
	}
	if hfErr != nil {
		out.printf("[yellow]Warning: host_files: %s — no host files staged[/yellow]", hfErr.Error())
		hostFiles = nil
	}
	// TWO WRITERS FOR ONE FILE IS FATAL, and this is the first point it is detectable: config
	// validation cannot resolve a CONFIGURED pack's surfaces (it would need the pack store), so
	// the reservation there covers embedded packs only. Here the packs are loaded.
	//
	// Fatal rather than a warning, unlike every other host_files failure above it, and the
	// asymmetry is the ruling (OQ-LM6, docs/reference/providers.md#oq-lm6): a missing SOURCE
	// degrades to the defaults layer, which is the feature working; two writers for one
	// destination is a config that cannot be satisfied, and picking a winner quietly is how a
	// working :ro-mounted file gets overwritten.
	if cols := config.SurfaceCollisions(hostFiles, packSurfacePaths(staged.packs), cfg, o.configSources); len(cols) > 0 {
		sp.End()
		for _, c := range cols {
			out.printf("[bold red]%s[/bold red]", c)
		}
		return 1
	}
	// Provision each destination's writable staging BEFORE the argv is assembled:
	// a missing bind source kills the whole container, and the symlink hatch must
	// exist in the home skeleton (below) before the :ro home root is applied.
	if rt != "container" {
		printReplacedLinks(out, wsState,
			prepareHostFiles(wsState, hostFiles, loadedPacks, config.WritableHomeDirs(cfg, loadedPacks)))
	}
	sp.End()
	// The machine-scope shared dirs' bind SOURCES, for THIS launch's selection and on both
	// container backends, since both bind them from the machine store (shareddirsources.go).
	// storage.EnsureGlobalStorage creates only the shipped packs' ones, before any config is
	// loaded, so a CONFIGURED pack's shared dir had no source and podman refused the whole
	// container with a bare statfs error. Fatal for that reason, and before the skeleton, so
	// the refusal leaves nothing behind.
	if !o.Sealed { // the seal binds none of them (seal.go)
		sp = o.Perf.Span("launch.ensure_shared_dirs")
		sharedErr := ensureSharedDirSources(loadedPacks)
		sp.End()
		if sharedErr != nil {
			out.printf("[bold red]%s[/bold red]", sharedErr.Error())
			lock.Close()
			return 1
		}
	}
	// THIS WORKSPACE'S TOOL DISK on Apple Container (OQ-MB1, actooldisk.go): its /mise is a disk
	// of its own, created here labelled with the workspace so `yolo prune` can remove it once the
	// workspace is gone. Never a refusal. Not under the seal, whose /mise is a folder of its own.
	if rt == "container" && !o.Sealed { // parity: NotApplicable — podman's /mise is the machine's store (a host dir, or one Podman Machine volume every jail mounts at once), so no workspace needs a disk of its own there
		sp := o.Perf.Span("launch.tool_disk")
		o.ensureAppleContainerToolDisk(cname, out)
		sp.End()
	}
	// A SEALED BUILD'S ~/.cache AND /mise ARE ITS OWN: private directories of its workspace, made
	// before the argv names them (seal.go). Every other launch binds the machine's shared two.
	// Its Go/npm build cache is the dedicated persistent store under GlobalStorage (SBC-D1, SBC-D4).
	var sealedBuildCache string
	if o.Sealed {
		var serr error
		if cacheDir, miseStore, serr = sealedStores(o.Workspace); serr != nil {
			out.printf("[bold red]could not make the sealed build's own cache and mise store: %s[/bold red]",
				serr.Error())
			lock.Close()
			return 1
		}
		if sealedBuildCache, serr = ensureSealedBuildCache(); serr != nil {
			out.printf("[bold red]could not prepare the sealed build cache (%s): %s. Check permissions on %s.[/bold red]",
				paths.SealedBuildCacheDir(), serr.Error(), paths.GlobalStorage())
			lock.Close()
			return 1
		}
	}
	// THE MISE USE RECORD'S CLOCK (miseuserecording.go): a host launch says, in the store it binds,
	// since when the host's launches have run jails that record the tool versions they use.
	sp = o.Perf.Span("launch.mark_mise_use_recording")
	o.markMiseUseRecording(miseStore)
	sp.End()

	// --- Assemble the ordered argv ---
	// THE SCRATCH VOLUMES' NAMES, minted once for this launch and read by both the argv and
	// the teardown (scratchremoval.go), so the remover deletes exactly what was mounted.
	// Podman only: Apple Container's scratch dirs are always tmpfs.
	scratchID := newScratchLaunchID()
	resolvedEphemeral := o.effectiveEphemeralStorage(cfg)
	if rt != "container" { // parity: NotApplicable — Apple Container's scratch dirs are always tmpfs (appleContainerBaseMounts), so it has no volumes to name or remove
		o.scratchVolumes = ScratchVolumeNames(resolvedEphemeral, cname, scratchID)
		o.scratchRemovalOnce = &sync.Once{}
	}
	miseMountSource := miseStore
	if !o.Sealed {
		if rt == "container" { // parity: HonoredBy — Apple Container's per-jail mise volume replaces the host store bind
			miseMountSource = prune.MiseVolumeName(cname)
		} else if o.IsMacOS {
			miseMountSource = miseStoreVolume
		}
	}
	sources := persistenceSources{cacheSource: cacheDir, miseSource: miseMountSource,
		sealedBuildCacheSource: sealedBuildCache,
		cacheRelocations:       relocations, hostCASAliases: hostCAS, scratchID: scratchID,
		ephemeralStorage: resolvedEphemeral}
	agentsPath = filepath.Join(paths.AgentsDir(), cname)
	in := &assembleInput{
		cfg:                  cfg,
		rt:                   rt,
		cname:                cname,
		scratchID:            scratchID,
		imageRef:             loadedImage.Ref,
		jailPrefix:           prefix,
		tapPrograms:          tapDeliveries,
		packs:                loadedPacks,
		jailDaemons:          jailDaemons,
		agentsPath:           agentsPath,
		packStaging:          packStaging,
		capturesDir:          o.CapturesDir(),
		forkDeliveries:       o.forkDelivered,
		patchedTrees:         o.patchedTreesWire(rt),
		treeDirs:             o.patchedTreeDirs(),
		wsState:              wsState,
		durableDir:           o.durableJailPath(),
		scratchDir:           scratchDir,
		miseStore:            miseStore,
		cacheDir:             cacheDir,
		sealed:               o.Sealed,
		effectiveConfigToken: effectiveConfigToken,
		sealedBuildCache:     sealedBuildCache,
		selectionNarrowed:    o.selectionNarrowed(),
		captureJail:          o.captureJail(),
		sealedTree:           o.SealedTree,
		hostTZ:               detectHostTZ(),
		yoloVersion:          o.yoloVersion(repoRoot),
		mountTargets:         BindMountTargets(),
		storePruneOK:         storePruneOK,
		storePackages:        storePkgs,
		cacheRelocations:     relocations,
		hostCASAlias:         hostCAS,
		writableHomeDirs:     config.WritableHomeDirs(cfg, loadedPacks),
		hostFiles:            hostFiles,
		hostImportExclusions: staged.hostImportExclusions,
		userEnv:              userEnv,
		channel:              channel,
	}
	if liveBoot != nil {
		in.packFilesPlan = liveBoot.plan
		in.liveFilesDir = liveBoot.dir
		in.liveFilesRouted = liveBoot.routed
	}
	// THE HOST'S CA TRUST (hostcatrust.go, PS-D16): read on the host and written as one file the
	// jail's boot joins with its image's public roots. Here, on the fresh path only, because it
	// writes that file; an attach keeps the trust its jail booted with. A sealed build gets it
	// too: a CA is public, and the seal's crossing table says why (seal.go, PS-D16). Its notes go
	// to STDERR, beside the launch's other disclosures: this launch's stdout is its command's, so a
	// keychain note there reads as the command's output
	// (TestHostTrustNotesNeverReachTheCommandsStdout).
	sp = o.Perf.Span("launch.host_ca_trust")
	in.hostCAFile = o.prepareHostCATrust(rt, wsState, o.pr(o.Stderr))
	sp.End()
	// THE HOME SKELETON (homeskeleton.go): a NEW per-jail directory, bound :ro at
	// /home/agent, holding only the mountpoints and links this launch's binds need. Here,
	// and only here, because this is the first point where all three of its inputs exist
	// (the selected packs, the config and the resolved host_files entries), the attach
	// decision has been made twice, and the workspace flock is held. An attach never
	// reaches this line: the running jail keeps the skeleton it booted with, and nothing
	// ever edits one (the design's OQ-BH10 ruling). It goes once its container is known gone
	// (forgetGoneContainer, OQ-BH16), or with the reaper for a launch that died untorn.
	//
	// Built from the assembly input and written straight back into it, so the skeleton and
	// the argv binding it come from one value; TestRunContainerBuildsTheSkeletonOnTheFreshPath
	// pins that flow. Apple Container builds none: it binds wsState whole at /home/agent.
	if rt != "container" { // parity: HonoredBy — Apple Container binds this workspace's own wsState read-write at /home/agent, which needs no mountpoints and holds no other workspace's
		sp = o.Perf.Span("launch.build_home_skeleton")
		sk, err := buildHomeSkeleton(paths.HomeSkeletonRoot(cname), in.packs, in.cfg, in.hostFiles, in.treeDirs, liveBoot)
		sp.End()
		if err != nil {
			out.printf("[bold red]%s[/bold red]", err.Error())
			lock.Close()
			return 1
		}
		// The best-effort entries that could not be made, each naming its path: the jail
		// still boots, and this line is the only place the missing mountpoint is said
		// (TestTheSkeletonsWarningsArePrinted).
		for _, w := range sk.warnings {
			out.printf("[yellow]Warning: %s[/yellow]", w)
		}
		in.homeSkeleton = sk.dir
		if launchID := o.launchID(); launchID != "" {
			liveDir := paths.LiveProgramsDir(cname, launchID)
			if mkErr := os.MkdirAll(liveDir, 0o755); mkErr == nil {
				_ = os.Chmod(liveDir, 0o755)
				writePackTreeLivePrograms(o.packTree, launchID)
				in.liveProgramsDir = liveDir
			}
		}
		if !o.launchGuard.noteSkeleton(sk.dir) {
			// The launch guard is ending this launch, and took only what it knew of: this skeleton
			// goes here. Never race it.
			discardUnheldSkeleton(cname, sk.dir)
			select {}
		}
	}
	// FROM HERE TO THE CONTAINER START, EVERY RETURN DISCARDS THE SKELETON: no container ever
	// held it, so leaving it would be one more directory for the reaper from a launch that
	// never ran (discardUnheldSkeleton; TestNoReturnAfterTheSkeletonLeaksIt pins each one).
	// THE LIVE-MOUNTS RECORD (ctxmountrecord.go): a fresh podman launch mints a token the argv
	// freezes into the container and writes the record of the config mounts the argv bound, so a
	// later `yolo config apply` knows what this jail has. An attach never reaches here. A failure
	// costs only live mount changes, which then wait for a restart, so it warns and launches.
	sp = o.Perf.Span("launch.prepare_ctx_mounts")
	_, ctxMountsErr := o.prepareCtxMountsToken(in)
	sp.End()
	if ctxMountsErr != nil {
		out.printf("[yellow]Warning: yolo could not save its list of the folders this jail mounts (%s). The jail starts, but a later change to `mounts` takes effect only after `yolo stop`, then `yolo`.[/yellow]", richtext.Escape(ctxMountsErr.Error()))
	}
	sp = o.Perf.Span("launch.prepare_cpu_priority")
	o.prepareCPUPriority(rt, cfg)
	sp.End()

	if liveBoot != nil {
		for _, w := range liveBoot.warnings {
			out.printf("[yellow]Warning: %s[/yellow]", w)
		}
		if err := liveBoot.recordRoutes(); err != nil {
			out.printf("[bold red]Could not record live pack file routes: %s. Run yolo again after checking launch storage.[/bold red]", err.Error())
			discardUnheldSkeleton(cname, in.homeSkeleton)
			lock.Close()
			return 1
		}
	}
	sp = o.Perf.Span("launch.assemble_argv")
	runCmd := o.assembleRunCmd(in)
	sp.End()
	if in.assemblyErr != nil {
		out.printf("[bold red]%s[/bold red]", richtext.Escape(in.assemblyErr.Error()))
		discardUnheldSkeleton(cname, in.homeSkeleton)
		lock.Close()
		return 1
	}
	var refreshErr error
	var facts *jailcontent.FactSheet
	if !(o.Sealed && o.selectionNarrowed()) {
		o.withPhase("launch.refresh_jail_briefings", "Composing the jail briefings", func() bool {
			mechSp := o.Perf.Span("launch.refresh_jail_briefings.mechanics_facts")
			facts = o.mechanicsFactSheet(cname, cfg, rt, staged, storePkgs, hostFiles, sources)
			facts.HostLoopback = hostLoopbackFromArgv(runCmd)
			mechanicsLiveArtifactsFromArgv(facts, runCmd, rt)
			if rt != "macos-user" { // parity: NotApplicable — native macos-user shares the host nix paths without a bind
				facts.NixDelivery = nixDelivery(rt, hostNixMountedFromArgv(runCmd))
			}
			mechanicsWorkspaceReadonlyFromArgv(o, facts, cfg, runCmd, rt)
			mechanicsHostFileBackings(facts, hostFiles, runCmd, rt, wsState)
			mechSp.End()
			importsSp := o.Perf.Span("launch.refresh_jail_briefings.skill_imports")
			o.resolveFreshSkillImports(cfg)
			importsSp.End()
			_, refreshErr = o.refreshJailBriefings(cname, cfg, rt, staged,
				appliedIOPriority(rt, o.IsMacOS, config.Resources(cfg)), facts)
			return refreshErr == nil
		})
	}
	if refreshErr != nil {
		out.printf("[bold red]%s[/bold red]", refreshErr.Error())
		discardUnheldSkeleton(cname, in.homeSkeleton)
		lock.Close()
		return 1
	}
	// Boundary adoption now sees the same placed facts as the keeper, still before
	// runtime creation. Linux podman's resident poll remains the sole owner there.
	sp = o.Perf.Span("launch.post_briefing.mcp_callbacks")
	o.runOnceBoundary(rt, cname, onceAtStart, loadedPacks)
	o.prepareMCPCallbacks(in)
	runCmd = assembleMCPCallbackPublications(runCmd, in.imageRef, in.callbacks)
	if o.launchInputMCP.SignIn != nil {
		body, _ := json.Marshal(o.launchInputMCP.SignIn)
		if at := slices.Index(runCmd, in.imageRef); at >= 0 {
			runCmd = slices.Insert(runCmd, at, "-e", mcpsignin.WireEnv+"="+string(body))
		}
	}
	sp.End()
	sp = o.Perf.Span("launch.post_briefing.record_metadata")
	if !(o.Sealed && o.selectionNarrowed()) {
		if rt == "container" { // parity: HonoredBy — Apple Container copies into its home bind; Podman binds the staged file
			if err := materializeAppleContainerBriefings(staged.packs, agentsPath, wsState); err != nil {
				sp.End()
				out.printf("[bold red]could not deliver the Apple Container briefing: %s — check that the workspace's .yolo/home is writable, then rerun `yolo`[/bold red]", richtext.Escape(err.Error()))
				discardUnheldSkeleton(cname, in.homeSkeleton)
				lock.Close()
				return 1
			}
		}
	}
	if err := o.recordLaunchCtxMounts(in); err != nil {
		out.printf("[yellow]Warning: yolo could not save its list of the folders this jail mounts (%s). The jail starts, but a later change to `mounts` takes effect only after `yolo stop`, then `yolo`.[/yellow]", richtext.Escape(err.Error()))
	}
	if facts != nil {
		if err := writeMechanicsApplied(cname, in.ctxMountsToken, facts); err != nil {
			out.printf("[yellow]Warning: yolo could not save its notes about this jail (%s). The agent's notes will not be updated by a later attach or `yolo config apply`; `yolo stop`, then `yolo`, fixes it.[/yellow]", richtext.Escape(err.Error()))
		}
	}
	sp.End()

	// Every bind source against the macOS Podman Machine's share list, now that the argv
	// names them all: a workspace on /Volumes, a `mounts` entry or a `host_files` folder
	// the VM cannot see would otherwise fail inside it as `statfs …` at rc 125. The
	// prefix sources were already checked in resolveJailPrefix, on the same memoized
	// read; silent off macOS Podman and when the list cannot be read (machineshares.go).
	sp = o.Perf.Span("launch.post_briefing.preflights")
	if msg := o.unsharedBindSources(rt, bindSources(runCmd, in.imageRef)); msg != "" {
		sp.End()
		o.pr(o.Stderr).print(msg)
		discardUnheldSkeleton(cname, in.homeSkeleton)
		lock.Close()
		return 1
	}
	// A declared forward_host_ports on Apple Container, which that backend cannot deliver and
	// whose argv `container run` rejects: refused here, naming the key, rather than there,
	// naming a socket the host-side socat below would already have made (hostports.go).
	if msg := o.appleContainerForwardRefusal(rt, cfg); msg != "" {
		sp.End()
		o.pr(o.Stderr).print(msg)
		discardUnheldSkeleton(cname, in.homeSkeleton)
		lock.Close()
		return 1
	}

	// THE SEVENTH bespoke pre-flight (docs/reference/providers.md#the-credential-preflight, #pv-oq-13), at the
	// one point in the pipeline where the assembled launch environment exists to check it
	// against: userEnv was hydrated above, and runCmd carries every -e pair the container
	// will start with. Refusing HERE, before the port forwarders and the loophole daemons
	// below, keeps the failure before any host-side process a refusal would have to clean
	// up — a jail that would fail its first API call is a failed launch, and the lock is
	// already held so the release travels with the return.
	//
	// The channel it checks is the one Run composed above the dispatch — the same value
	// the macos-user arm checks — and the argv pairs are folded into its lookup, because
	// a pack-shipped loophole's jail_env can put a credential on this argv that the
	// channel alone does not know about. The check itself is shared
	// (checkProviderCredentials); only the placement differs, for the attach reason
	// recorded on the macos-user arm.
	// THE NINTH, immediately before it and at every one of its three call sites
	// (envoverrides.go): the same composed channel answers both, and a jail carrying a
	// pack's variable beside something that pack declares overrides it is a wrong answer
	// rather than a missing one, so it is refused first. It has no escape hatch, which is
	// why there is no verdict to weigh here.
	argvEnv := envPairs(runCmd)
	if lines := o.checkEnvOverrides(cfg, rt, loadedPacks, channel, argvEnv); len(lines) > 0 {
		sp.End()
		o.printProviderRefusal(lines)
		discardUnheldSkeleton(cname, in.homeSkeleton)
		lock.Close()
		return 1
	}
	o.notePlatformSwitchConflicts(loadedPacks, channel)
	if lines, refuse := o.checkProviderCredentials(cfg, loadedPacks, channel, argvEnv); len(lines) > 0 {
		o.printProviderRefusal(lines)
		lock.Close()
		// A set escape hatch turns the refusal into a loud continuation, so the verdict —
		// not the presence of output — is what ends the launch.
		if refuse {
			sp.End()
			discardUnheldSkeleton(cname, in.homeSkeleton)
			return 1
		}
	}
	sp.End()

	// Determine the port-forward socket dir (Linux podman + AC only).
	//
	// Through hostForwardPorts, which reads the APPLIED network mode: this site used to
	// re-derive the CONFIGURED one inline and was the last of the four port gates not
	// reading the shared predicate (see the method's comment for both failures that
	// caused).
	sp = o.Perf.Span("launch.post_briefing.records")
	forwardHostPorts := o.hostForwardPorts(cfg, rt)
	if o.Sealed {
		// A sealed build reaches no host service through a forward (seal.go).
		forwardHostPorts = nil
	} else if appliedNetMode(rt, o.resolveNetMode(cfg), o.inContainer()) == "bridge" {
		// Disclose BEFORE merging, while the declared list is still separable from the
		// implicit one — after the merge there is no way to tell which ports the user wrote
		// (OQ-PC2). This is the only disclosure site: assembleRunCmd performs the same merge
		// for the container argv and must not print a second copy.
		discloseImplicitProviderForwards(func(msg string) { out.printf("[dim]%s[/dim]", msg) },
			forwardHostPorts, channel.localProviderForwardSources)
		forwardHostPorts = mergeHostForwards(forwardHostPorts, channel.localProviderForwards)
	}
	var portSocketDir string
	if len(forwardHostPorts) > 0 && (rt == "container" || !o.IsMacOS) {
		portSocketDir = o.fwdSocketDir(cname)
	}

	// Tracking + window title. The tracking file is removed again by forgetGoneContainer, at the
	// keeper's end, once the container is known gone. The OWNER-PID FILE is the keeper's to write,
	// not this launch's: it names the jail's owner, and that is the keeper, for the jail's whole
	// life (docs/reference/jail-keeper.md JL-D18). Both records are written under
	// the launch guard's hold, so a signal from here to the keeper's spawn takes both back too.
	//
	// THE PACK TREE CHANGES HANDS here: from now on the container holds it and the keeper owns it,
	// so Run's deferred discard leaves it, and it goes with the tracking file once the container is
	// known gone. The live-tree record names it for a later attach, which takes the launch lock this
	// launch hands its keeper, so no attach can find the container without the record.
	if !o.launchGuard.record(func() {
		_ = runtimeWriteTracking(o.containerLaunchRecord(cname, loadedPacks))
		if err := writeLivePackTree(cname, packStaging); err != nil {
			out.printf("[yellow]Warning: could not record the pack tree this jail boots from (%s); "+
				"an attach to it will compose from the configured packs instead[/yellow]", err.Error())
		}
		if digests := tapProgramDigests(tapDeliveries); len(digests) > 0 {
			_ = tapprograms.WriteLiveDigests(packStaging, digests)
		}
		writeLiveLaunchID(cname, o.launchID())
	}) {
		sp.End()
		select {} // the launch guard is ending this launch, with what it made; never race it
	}
	o.packTreeHeld = true
	sp.End()

	// THE HOST-EXECUTION DISCLOSURE, in this terminal and BEFORE THE SPAWN (§4.3 G4; JL-D6). The
	// keeper starts the host services, and runs exactly the plan this was printed from: it refuses
	// a daemon the plan does not name (keeper.go's checkPlan). A keeper that printed its own
	// disclosures would print them after its spawn, which is a notification rather than a
	// disclosure (the design's §9.6 warning).
	//
	// NEVER UNDER THE SEAL (seal.go): a fork build starts no loophole and no host service, and
	// registers no credential view, so nothing is disclosed, the plan names no service and the keeper
	// is told it is sealed. A sealed launch still spawns its keeper, which holds only the container,
	// its records and its teardown (FP-D15). The services come from the one function the keeper
	// checks the plan with, which plans none under the seal in either process.
	//
	// jailDaemons is the payload this launch's argv already carries (assembleInput.jailDaemons),
	// so the jail daemons the disclosure names are the ones the jail's supervisor will run.
	sp = o.Perf.Span("launch.post_briefing.disclosures")
	hostSet := loopholes.NewHostSet(loopholes.LaunchBlock(cfg)).WithPackFreeHTTPProxies(cfg, o.Workspace)
	o.pinnedLoopholeSet = &hostSet
	// The launch's host service plan, computed ONCE: the disclosure below names it and the plan
	// hands the same value to the spawn. Sealed, it is not computed at all (nothing starts).
	var starting []string
	if !o.Sealed {
		starting = o.hostServiceNames(rt, cfg)
	}
	if !o.Sealed {
		o.discloseLoopholes(rt, cfg, loadedPacks, starting, jailDaemons)
		// The machine's shared Claude login, when its file does not parse (sharedclaudelogin.go).
		o.noteBrokenSharedClaudeLogin(rt, cfg, loadedPacks)
	}
	services := o.plannedLoopholeNamesFrom(starting)
	var forwards []PortForward
	if portSocketDir != "" {
		forwards = o.planPortForwards(forwardHostPorts)
	}

	// THE MAIN PROCESS'S TAIL: the hold form of the entrypoint's argv, carrying the
	// provisioning stage for the first session to run on its terminal (entrypoint/jailmain.go).
	// No session's command is here any more: the first session's is its exec's
	// (firstSessionExecCmd, below). Its timing branch is on timingReporting(), not the
	// recording gate: the in-container timing block is PRINT-ONLY (the jail appends to
	// ~/.yolo-perf.log with or without it), so a silently-recording launch must not switch it
	// on — it is the second half of the noise D12 removes, and the larger half on a fast host.
	//
	// The host services' endpoint pairs are not in it yet: the keeper inserts them before the image
	// once it has started them (insertHostServiceEnv), exactly where this launch used to.
	runCmd = append(runCmd, entrypoint.HoldMainArg, o.provisionStage())
	// THE FIRST SESSION IS NAMED IN THE JAIL, as an attach's is (sessionhangup.go), so its arm hangs
	// up its own processes and nothing else (JL-D4, as OQ-JL8 ruled). Its id was minted with its
	// entry snapshot, above.
	firstExec := o.firstSessionExecCmd(rt, cname, o.sessionCmd(targetCmd), sessionID)

	if o.Getenv("YOLO_DEBUG") != "" {
		// Write RAW (not via the rich-stripping printer): the argv contains
		// literal bracket sequences (e.g. the grep block_flags "-*[rR]*", the
		// "[path]" suggestion) that the rich-tag regex would eat.
		fmt.Fprintln(o.Stderr, shquoteJoinDebug(runCmd))
		fmt.Fprintln(o.Stderr, shquoteJoinDebug(firstExec))
	}

	// THE OFFERED TIER (§5.3's trigger), before the container attaches and while
	// the terminal is still ours. It never walks anything — it reads what the
	// LAST launch's slot measured, which is what "measure late, offer early"
	// means. A non-TTY launch gets one printed line and no prompt.
	reclaimConsent := o.maybeOfferReclaim()
	o.maybeWarnLowHeadroom()

	// Fresh-launch line (with resource parts) to stderr for log capture (audit
	// §B#4. The version and platform came earlier, from the startup banner every
	// subcommand prints.
	o.emitLaunchBanner(rt, cname, cfg, resPartsFor(cfg, rt), "")

	// The empty-packs notice rides immediately behind the banner: this is the LAST
	// host-side output before the container takes the terminal, so it is the only spot
	// where the message is still on screen when the agent (or the fallback bash)
	// starts. Printed any earlier it scrolls away behind the nix build.
	o.warnIfNoPacks()
	// And a store-maintenance problem, once and with its next step (never on a healthy run).
	o.noteStoreHealth()
	// And what repo_instructions did, or could not do, to each agent's repository files (IF-D5).
	o.discloseRepoInstructions(staged.packs)
	// Beside it, for the same reason: each off-switch loophole the config keeps off (LC-D3), the
	// answer to an agent that finds no login, credentials or cgroup delegate in the jail.
	o.noteLoopholesOff(cfg)
	o.pinnedLoopholeSet = nil

	// Beside it, for the same reason: a declared disk I/O priority this backend cannot pass,
	// or that the disk under the workspace ignores, is a declaration doing nothing, and this
	// is where a user reads what the launch will not do (docs/reference/io-priority.md §5.2).
	o.noteIOPriority(rt, ioprio.FromResources(config.Resources(cfg)))
	o.noteCPUPriority()

	// And a machine-scope folder a selected pack stopped sharing, still in the machine store,
	// with the command that deletes it (retiredshareddirs.go). Not for a sealed build, whose
	// output is a build log rather than a launch the user reads.
	if !o.Sealed {
		o.noteRetiredSharedDirs(loadedPacks)
	}

	// Right behind that: what each loaded pack READS from the host this launch. A fetched
	// pack CAN read the host now (with approval), so the effective host access must be
	// visible every launch, not just recorded in a lockfile — the transparency half of the
	// approval model.
	//
	// The READ half only. Host EXECUTION was disclosed above, before the keeper's spawn, and
	// deliberately not repeated here.
	_, miseWithheld := in.jailMiseTools()
	o.notePackHostAccess(loadedPacks, channel, miseWithheld)

	// And beside it, for the same reason: a WRITABLE bind of the host user's own
	// cache is host access, so L9's decision is disclosed at every launch that
	// made one rather than recorded somewhere (hostcasalias.go). A launch on a
	// machine with no recognised host store prints nothing — there was no happy
	// path to degrade from.
	o.noteHostCASAlias(hostCAS)

	// Right behind that: where the launch's profile selections landed. Same stderr, same
	// dim register, same reason — a selected profile is part of the effective
	// environment, and the human reading the launch should see the name every pack's
	// derive is about to receive rather than infer it from an env var.
	o.noteUseProfiles(channel, loadedPacks, argvEnv)
	sp.End()

	// THE PLAN (keeperplan.go, JL-D20): everything above that the keeper runs, as one value.
	sp = o.Perf.Span("launch.build_keeper_plan")
	plan, err := o.keeperPlanFor(cfg, rt, cname, staged, services, jailDaemons, forwards,
		portSocketDir, socketsDir, runCmd, in)
	sp.End()
	// THE HANDOFF starts the moment the plan exists, so the interval to the keeper's spawn is
	// attributed to it, the refusal path included.
	handoffSp := o.Perf.Span("launch.prepare_keeper_handoff")
	if err != nil {
		handoffSp.End()
		out.printf("[bold red]Refusing to launch: %s[/bold red]", err.Error())
		o.unwindUnspawned(cname, rt, packStaging, in.homeSkeleton)
		return 1
	}
	// THE KEEPER IS DISCLOSED, last before its spawn (JL-D21): a process that outlives this
	// terminal is exactly what a launch's disclosures exist to name.
	o.pr(o.Stderr).print("[dim]" + richtext.Escape(o.keeperLine(cname, services, len(forwards), rt)) + "[/dim]")

	// THIS LAUNCH IS A SESSION OF THE JAIL IT STARTS, counted before the keeper exists and while
	// the launch lock is held (sessionlock.go, JL-D16), so the keeper can never see zero sessions
	// before the first one has begun, and no orphan sweep can find the jail running with nobody
	// counted in it.
	o.holdSessionLock(cname)
	// A FIRST SESSION THE COUNT DOES NOT HOLD (holdSessionLock warned, or found a drain it cannot
	// be in) makes the count's zero a lie: its keeper is told, and never drains on it (JL-P3).
	plan.Uncounted = o.sessionLock == nil
	if plan.Uncounted {
		out.printf("[yellow]yolo could not register this session, so the jail will keep running after "+
			"every session quits. Run %s to stop it.[/yellow]", stopRemedy(rt, cname))
	}

	// THE KEEPER, handed the plan, the progress pipe, the lifeline and the launch lock (JL-D31),
	// and from here the owner of the jail's host services and of the jail's life (§9). The whole
	// child window — the keeper's start, the boot it relays and the first session — under one span.
	// THE JAIL HALF'S BOOT TIMINGS (jailperf.go): its last block before the boot, so a block the
	// boot never wrote is never recorded as this launch's.
	jailPerf := o.snapshotJailPerf(rt)
	sp = o.Perf.Span("launch.run_with_proxy")
	plan.TraceContext = o.keeperTraceContext(sp)
	var mountSources []string
	for _, m := range argvMounts(plan.RunCmd) {
		if m.Source != "" {
			mountSources = append(mountSources, m.Source)
		}
	}
	o.InvocationScope.registerJailSource(o.Workspace, o.Setup.Name, rt, o.homeRel(), rt == "podman" && !o.IsMacOS, sp, mountSources) // parity: HonoredBy — Linux podman shares the host kernel clock directly; VM-backed macOS runtimes use separate guest clocks
	handoffSp.End()
	kp, err := o.startKeeper(plan)
	if errors.Is(err, errLaunchEnded) {
		select {} // the launch guard is ending this launch, with what it made; never race it
	}
	if err != nil {
		sp.End()
		out.printf("[bold red]%s[/bold red]", err.Error())
		o.unwindUnspawned(cname, rt, packStaging, in.homeSkeleton)
		return 1
	}
	// ONE SIGNAL ARM FOR THE WHOLE WINDOW (keeperspawn.go). Until ready a signal ends this launch
	// alone, which closes the lifeline and so has the keeper unwind; from ready on it is the
	// session's arm, retargeted rather than replaced, so no signal falls between two arms. It takes
	// over from the launch guard, which goes once it is installed (armstack.go: the innermost arm
	// alone acts). Its exit writes the launch's machine-wide line first, as the guard's does
	// (launchrecord.go): a signal before the keeper's spawned event, which writes it, ends the
	// process before Run's deferred record could.
	arm := armLaunchSignalsWith(o.keeperPreReadyTeardown(kp, cname, rt), o.interruptedArmExit())
	if !o.retireLaunchGuard() {
		// The launch guard is ending this launch, through its keeper: it keeps every later signal,
		// so the arm just installed never runs the same teardown beside it. Never race it.
		popLaunchArm(arm)
		select {}
	}
	// THE HERDR PANE, registered now that the arm covers it (herdragent.go): every teardown the
	// arm runs releases it, and so does this launch before each disarm below.
	o.herdrSessionKey = sessionID
	o.registerHerdrAgent(loadedPacks, injectedArgs)
	keeperStarted := false
	awaitKeeperStarted := o.Perf.Span("launch.await_keeper_started")
	endAwaitKeeperStarted := func() {
		if awaitKeeperStarted != nil {
			awaitKeeperStarted.End()
			awaitKeeperStarted = nil
		}
	}
	// launch.await_container_spawned covers the wait from the keeper's started to the container's
	// spawned event (or the relay's end), so the launcher's critical path has no unspanned gap.
	var awaitContainerSpawned interface{ End() }
	endAwaitContainerSpawned := func() {
		if awaitContainerSpawned != nil {
			awaitContainerSpawned.End()
			awaitContainerSpawned = nil
		}
	}
	// The jail's own lines go to its writers (JailStdout, JailStderr): this process's, unless the
	// caller's jail prints progress for another command — the host floor's capture and build jails —
	// or keeps them apart from its own, as a build jail's act does (cli's jailTail).
	ready := kp.relay(o.Stdout, o.Stderr, o.jailStdout(), o.jailStderr(), keeperEvents{
		started: func(pid int) {
			endAwaitKeeperStarted()
			if sp := o.Perf.Span("launch.await_container_spawned"); sp != nil {
				awaitContainerSpawned = sp
			}
			keeperStarted = true
			// The keeper took the jail's liveness lock before it said started (keeper.run), so a
			// launch that takes the project lock next sees it (UHP-D20). This launch's own relay
			// of ready is not a condition of that, and a stopped launch must not hold the lock.
			o.releaseHomeLock()
			o.pr(o.Stderr).printf("[dim]Started the background yolo process (pid %d).[/dim]", pid)
		},
		spawned: func() { o.freshLaunchSpawned(endAwaitContainerSpawned) },
		ready: func(int64, bool) {
			jailPerf.recordBoot(o.Perf)
			o.InvocationScope.refreshJailSources(o.Now().UnixNano())
			if o.OnJailReady != nil {
				o.OnJailReady()
			}
		},
	})
	endAwaitKeeperStarted()
	endAwaitContainerSpawned()
	_ = kp.progress.Close()
	if !ready {
		// The keeper ended before the jail was ready: a boot that refused, a runtime that would
		// not start it, a service or the container that failed to start, or this launch's own
		// signal. It unwound what it started, and its status is the launch's, as the container's
		// always was. Its exit, not the pipe's end, is the evidence (JL-D29).
		<-kp.exited
		sp.End()
		o.releaseHerdrAgent()
		if !arm.disarm() {
			select {} // the signal arm is ending this launch; never race it
		}
		kp.closeLifeline()
		// A keeper that died before it even said it started said nothing else either: its own
		// stderr is /dev/null, so this line is the only account of it.
		if !keeperStarted && kp.exitCode != 0 {
			out.printf("[bold red]The jail did not start: its background yolo process exited with status %d. Its log: %s[/bold red]",
				kp.exitCode, keeperLogPath(cname))
			// A container of the name that outlived the keeper is the collision a retry meets: name
			// it, where the log alone leaves the user to infer it.
			if o.findExistingContainer(cname, rt) != "" {
				out.printf("[yellow]A container named %s still exists and would collide with a retry; "+
					"remove it with %s, or run `yolo stop`.[/yellow]", cname, containerRemoveCommand(rt, cname))
			}
			o.unwindUnspawned(cname, rt, packStaging, in.homeSkeleton)
		}
		jailPerf.recordBoot(o.Perf) // a refused boot wrote its block too
		o.InvocationScope.refreshJailSources(0)
		o.emitTimingReport(kp.exitCode, cname, rt)
		return kp.exitCode
	}
	// READY: from here this launch is an ordinary session of its jail (§9.3). The lifeline is done:
	// the keeper stops reading it at ready, since a first session's end is one session ending.
	// The jail binds its home and its keeper answers for it, so the project lock a legacy home's
	// decision took goes (holdHomeLock).
	o.releaseHomeLock()
	if !arm.retarget(o.postReadyTeardown(rt, cname, sessionID)) {
		select {} // the signal arm is ending this launch; never race it
	}
	kp.closeLifeline()
	sessionStart := o.Now()
	// What the keeper logs from its ready frame on is this session's quit's to print (JL-D19): the
	// relay printed every line before that frame and none after it, so the quit replays the log
	// from the frame's own place in it, which the keeper took (JL-D78), never from a stat taken
	// here, which a line logged since the frame would already be behind.
	logFrom := kp.sessionLogFrom(cname)
	// A SELECTED PRIVATE HTTP CLIENT'S COMMAND starts its bound bootstrap, from the entrypoints
	// record the keeper just published (freshPrivateClientCommand).
	if bound := o.freshPrivateClientCommand(cname, rt, staged, targetCmd); bound != targetCmd {
		firstExec = o.firstSessionExecCmd(rt, cname, o.sessionCmd(bound), sessionID)
	}
	// THE FIRST SESSION'S TRACE CARRIER: the launch's actual waiting span, after the private-client
	// reconstruction above, or the explicit empty carrier (traceenv.go).
	firstExec = o.withTraceEnv(firstExec, cname, o.keeperTraceContext(sp))
	pasteSession := o.prepareImagePaste(out, jailWorkspace)
	// THE HOUSEKEEPING SLOT (OQ-BF5, CH-D4), which stays in this launch (JL-D10): started only
	// after jail readiness (ready == true) so it never competes with container.create or container
	// boot for Podman's storage lock, and on its own goroutine so nothing here delays the session.
	// It dies at this launch's exit, restartable by design.
	if !o.Sealed {
		housekeepingSlots.Go(func() { safeRun(func() { o.runHousekeeping(rt, reclaimConsent, cname) }) })
	}
	// THE SESSION'S LIFETIME, from the exec to its return: the interval the jail was serving the
	// session, which the endSession reader's attach.why_the_jail_ended follows (session.active).
	activeSp := o.Perf.Span("session.active")
	rc, execErr := runArmedSession(firstExec, arm, o)
	activeSp.End()
	o.onImagePaste = nil
	if !arm.detach() {
		select {} // the signal arm is ending this launch; never race it
	}
	// The agent has left this pane: herdr is told while the arm still covers the call, and
	// before the jail's teardown, which this session may wait out, is streamed.
	o.releaseHerdrAgent()
	if !arm.disarm() {
		select {} // the signal arm is ending this launch; never race it
	}
	pasteSession.reportSummary(out)
	sp.End()
	if execErr != nil {
		reportSessionRunError(out, rt, execErr)
		rc = 1
	}
	// ITS QUIT IS ANY SESSION'S (endSession): why the jail ended under it when it did, then its
	// lock, then one line while others remain, or the keeper's teardown streamed when it was the
	// last. The prompt comes back as soon as the agent is gone.
	rc = o.endSession(cname, rt, rc, sessionStart, logFrom, true)
	jailPerf.recordProvision(o.Perf)
	o.InvocationScope.refreshJailSources(0)
	o.emitTimingReport(rc, cname, rt)
	return rc
}

// teardownAfterExit is a jail's shutdown chain once its container is stopped: the KEEPER'S, run in
// the keeper after its stop (keeper.go's endJail), and the reap's, run by an unkept jail's last
// session or `yolo stop` (reapUnkeptJail). It was the fresh launch's normal-exit tail until the
// keeper took the jail's host services over, and moved unchanged. Its span call sites are
// unit-reachable on purpose: the timing surface this accompanies was call-site-unpinned for its
// whole life (the old single-Total block's comment recorded the debt), and a chain this repo cannot
// unit-test is a chain whose spans can silently stop being emitted. Deleting any span below fails
// TestTeardownChainEmitsShutdownSpans.
func reportSessionRunError(out printer, rt string, err error) {
	var outputErr *ttyproxy.OutputError
	if errors.As(err, &outputErr) {
		out.printf("[bold red]Could not forward terminal output: %v[/bold red]", outputErr.Err)
		out.print("[dim]Retry from a working terminal in this workspace.[/dim]")
		return
	}
	reportRuntimeStartError(out, rt, err)
}

// reportRuntimeStartError reports a runtime that could not be started. Only a missing binary is
// called "not found on PATH"; any other error is printed as it is, so an installed runtime is
// never reported as missing.
func reportRuntimeStartError(out printer, rt string, err error) {
	if err == nil || errors.Is(err, exec.ErrNotFound) {
		out.printf("[bold red]yolo could not start the jail's session: the container runtime '%s' was not found on PATH.[/bold red]", rt)
	} else {
		out.printf("[bold red]yolo could not start the jail's session with '%s': %s[/bold red]", rt, richtext.Escape(err.Error()))
	}
	out.printf("[dim]Run `yolo check` to see whether %s is installed and working, then launch again.[/dim]", rt)
}

func (o *Options) teardownAfterExit(socatProcs []*forwardProc, portSocketDir string,
	hostServices []loopholeDaemon, socketsDir, cname, rt, skeleton string, rc int) bool {
	return o.teardownChain(socatProcs, portSocketDir, hostServices, socketsDir, cname, rt, skeleton, rc, teardownKeeperExtras{})
}

// teardownKeeperExtras is what only the keeper's chain has (CBT-D6, CBT-D7, CBT-D8); the zero value
// is every other caller's chain, unchanged.
type teardownKeeperExtras struct {
	// early is the process stop the keeper started alongside its container stop: the chain waits for
	// it instead of stopping the port forwards and host services itself.
	early *earlyProcessStop
	// gone is confirmGone's proven-absent answer, handed on so the chain runs no second `ps`.
	gone containerProbeResult
	// windowABound caps the Window A events query (keeperWindowAEventsTimeout).
	windowABound time.Duration
}

// earlyProcessStop is the part of a keeper's teardown that touches no file the container holds:
// stopping the port-forward processes and the host services' processes. The keeper starts it right
// after its rescue and runs it beside its container stop and confirmGone (CBT-D7); every cleanup
// that needs the container gone waits for it AND for confirmGone.
type earlyProcessStop struct {
	done   chan struct{}
	failed bool // a host service did not confirm its final save; read only after done closes
}

// startEarlyProcessStop starts stopping socatProcs and hostServices in the background. It emits the
// same spans the chain does when it stops them itself.
func (o *Options) startEarlyProcessStop(socatProcs []*forwardProc, portSocketDir string, hostServices []loopholeDaemon) *earlyProcessStop {
	e := &earlyProcessStop{done: make(chan struct{})}
	if o.Stderr != nil {
		if _, ok := o.Stderr.(*syncWriter); !ok {
			// Wrapped once here, before any goroutine reads it, so the two halves and the keeper's
			// own concurrent reports share one lock. The keeper's Options lives for this teardown only.
			o.Stderr = &syncWriter{w: o.Stderr}
		}
	}
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		sp := o.Perf.Span("shutdown.cleanup_port_forwarding")
		cleanupPortForwarding(socatProcs, portSocketDir)
		sp.End()
	}()
	go func() {
		defer wg.Done()
		sp := o.Perf.Span("shutdown.stop_loopholes")
		e.failed = o.stopLoopholeProcesses(hostServices)
		sp.End()
	}()
	go func() {
		wg.Wait()
		close(e.done)
	}()
	return e
}

func (e *earlyProcessStop) wait() bool {
	<-e.done
	return e.failed
}

func (o *Options) teardownChain(socatProcs []*forwardProc, portSocketDir string,
	hostServices []loopholeDaemon, socketsDir, cname, rt, skeleton string, rc int, kx teardownKeeperExtras) bool {
	if kx.windowABound > 0 {
		o.windowAEventsBound = kx.windowABound
	}
	if o.Stderr != nil {
		if _, ok := o.Stderr.(*syncWriter); !ok {
			origStderr := o.Stderr
			o.Stderr = &syncWriter{w: origStderr}
			defer func() { o.Stderr = origStderr }()
		}
	}
	// FIRST: the scratch volumes' deletion, started detached and never awaited
	// (scratchremoval.go). The proxy has returned, so the child is reaped and the termios
	// restored; this spawn is what moved a 32 s delete out of the client that held the
	// terminal, and starting it first gives it the most head start on a relaunch.
	o.startScratchRemoval(rt)
	// The jail is gone, so the artifact pins it held are released for the store to evict (SDA-D9).
	if err := releaseSharedArtifactPins(cname); err != nil && o.Stderr != nil {
		fmt.Fprintf(o.Stderr, "yolo: releasing shared artifact pins for %s: %v\n", cname, err)
	}

	var (
		wg            sync.WaitGroup
		harvestFailed bool
	)

	if kx.early == nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sp := o.Perf.Span("shutdown.cleanup_port_forwarding")
			cleanupPortForwarding(socatProcs, portSocketDir)
			sp.End()
		}()
	}

	wg.Add(1)
	go func() {
		defer wg.Done()
		var probe containerProbeResult
		var lock *workspaceLock
		if kx.early != nil {
			// The processes are already down (or going down beside the keeper's stop): wait for
			// them, then the socketsDir half, which is gated on the container being gone (HSD-1).
			sp := o.Perf.Span("shutdown.stop_loopholes_wait")
			failed := kx.early.wait()
			sp.End()
			harvestFailed, probe, lock = o.retireSocketsDir(failed, socketsDir, cname, rt, true, kx.gone)
		} else {
			sp := o.Perf.Span("shutdown.stop_loopholes")
			harvestFailed, probe, lock = o.stopLoopholesWithProbe(hostServices, socketsDir, cname, rt, true)
			sp.End()
		}
		// The tracking file, once the runtime says the `--rm` container is gone. Before this a
		// normal exit left it, so prune.PruneOrphanAgentStaging kept the jail's AGENTS_DIR entry,
		// and every skeleton in it, for as long as the file lasted (trackingcleanup.go).
		// Reuses stopLoopholes' workspace lock and container existence probe when socketsDir was
		// non-empty so teardown does not run a duplicate `podman ps` / `container ls` probe.
		sp := o.Perf.Span("shutdown.clear_tracking")
		o.forgetGoneContainerWithProbe(cname, rt, skeleton, lock, probe)
		sp.End()
	}()

	wg.Add(1)
	go func() {
		defer wg.Done()
		// E3: the container is `--rm` and now gone, so fold this session's in-jail config
		// edits into their overlay sidecars from the host side, before anyone can ask
		// `yolo config diff` and get last session's answer.
		sp := o.Perf.Span("shutdown.capture_config")
		o.captureConfigOnTerminate(rt)
		sp.End()
	}()

	wg.Add(1)
	go func() {
		defer wg.Done()
		// Only while it still names this process (JL-D28 (4)): the keeper's, when the keeper runs this
		// chain. A teardown that ran late would otherwise take the next jail's keeper's file away.
		clearOwnerPIDIf(cname, o.Getpid())
		if rc != 137 {
			return
		}
		sp := o.Perf.Span("shutdown.oom_check")
		o.maybeWarnAboutOOMKiller(rc, rt)
		sp.End()
	}()

	wg.Add(1)
	go func() {
		defer wg.Done()
		// Records on the RECORDING gate, so a quiet `perf_logging: true` launch gets
		// Window A's cost in its file. The container is already stopped and conmon's events
		// are already written before teardownAfterExit is entered; --stream=false reads
		// them without waiting on any other teardown step.
		o.recordWindowA(cname, rt)
	}()

	wg.Wait()
	return harvestFailed
}

// emitTimingReport ends the launch's timing surface — in one of two ways, and
// which one is D12's whole question.
//
// A launch that RECORDED but was never asked to report (the persistent opt-ins:
// `perf_logging: true`, an exported YOLO_TIMING/YOLO_VERBOSE) prints ONE dim
// line naming the file it just wrote, and nothing else: the events are already
// on disk, and a ~25-line table at every jail quit scrolls away whatever the
// user was reading, which is the noise this split removes. A launch whose user
// typed --timing or --verbose gets the full report — they asked for it, now.
//
// The full report's other halves: the YOLO_JAIL_TIMING=1 env pair assemble.go puts
// on the container argv (pinned by timingenv_test.go) and the entrypoint's own
// perf log, which the in-container branch prints. Called from the normal-exit
// tail and from INSIDE onTerminate — never later, because the signal arm
// os.Exits past anything after it.
//
// The Window A attribution line renders only when a child.exited mark exists
// (the fresh-launch and attach arms both produce one) and podman's event log
// answers — every failure mode is silence, and the attribution's own run is
// spanned so it can never become a mystery itself. It is part of the REPORT, so
// the quiet path never runs that query at all.
func (o *Options) emitTimingReport(rc int, cname, rt string) {
	// The Once is created by initPerf exactly when a collector is, so a nil one
	// IS "this launch recorded nothing" — the recording gate, read off the state
	// it produced rather than re-evaluated here.
	if o.perfReportOnce == nil {
		return
	}
	o.perfReportOnce.Do(func() {
		if !o.timingReporting() {
			o.noteTimingLogLocation()
			return
		}
		o.emitTimingReportLocked(rc, cname, rt)
	})
}

// noteTimingLogLocation is the quiet path's entire output: one dim line, so a
// launch that recorded silently is still DISCOVERABLE — the maintainer who
// turned `perf_logging` on months ago has to be able to find the file without
// re-reading the config reference.
func (o *Options) noteTimingLogLocation() {
	o.pr(o.Stderr).printf("[dim]yolo: timings recorded in %s (--timing prints them)[/dim]",
		paths.WorkspaceLogPath(o.Workspace, HostPerfLogName))
}

func (o *Options) emitTimingReportLocked(rc int, cname, rt string) {
	// ATTRIBUTION ALREADY RAN, in whichever teardown arm reached this — and that
	// is what keeps its own `podman events` span, and the shutdown.window_a it
	// records, INSIDE the table about to be rendered. Querying from HERE left
	// both in the FILE and missing from the print on every launch: the one
	// number the reader is looking at was the one that could not appear in it
	// (measured on a real host 2026-09-08, first fixed by ordering the two calls,
	// then fixed properly by moving the query onto the recording gate, where it
	// runs for launches that never print at all).
	//
	// The line still prints BELOW the table, where it belongs: it says more than
	// the row does — the cleanup event's own offset, or why there is no row.
	attribution, why := o.windowA.line, o.windowA.reason
	o.pr(o.Stderr).printf("[bold cyan]--- Host-side timing (rc %d) ---[/bold cyan]", rc)
	o.Perf.Report(o.Stderr, time.Now())
	switch {
	case attribution != "":
		o.pr(o.Stderr).printf("[dim]  %s[/dim]", attribution)
	case why != "":
		o.pr(o.Stderr).printf("[dim]  %s[/dim]", why)
	}
	o.pr(o.Stderr).printf("[dim]  host file: %s[/dim]",
		paths.WorkspaceLogPath(o.Workspace, HostPerfLogName))
	if rt != "macos-user" { // parity: NotApplicable — the macos-user bootstrap keeps no jail perf log, so there is no jail half to name
		o.pr(o.Stderr).printf("[dim]  jail half: %s[/dim]",
			filepath.Join(paths.WorkspaceStateDir(o.Workspace), jailPerfRel(rt, o.homeRel())))
	}
}

// hostForwardPorts is the `network.forward_host_ports` entries this launch will
// actually forward — the list the socat spawner and the socket dir answer to.
//
// THE FOURTH AND LAST SPELLING OF THE PORT GATE. a38fe0ab moved `-p`,
// `forward_host_ports` and the `route_localnet` sysctl onto appliedNetMode — the mode
// the launch RUNS under rather than the one the config asked for — and its own commit
// message recorded what it left behind: this site, which re-derived the CONFIGURED mode
// inline. So the host half and the container half of one feature read two different
// answers, and they disagree in both directions:
//
//   - a NESTED launch declaring the key started one socat per forward and a socket dir
//     on the host, while the assembler (reading the applied mode, which is "host" there
//     because podman-in-podman is forced onto the launcher's netns) emitted neither the
//     `-v /tmp/yolo-fwd-…` mount nor `YOLO_FORWARD_HOST_PORTS`. Harmless — the processes
//     die at exit and a shared netns needs no forwarding hop — but nothing in the jail
//     was ever told about them;
//   - on Apple Container an unhonored `network.mode: "host"` was the harmful direction:
//     appliedNetMode answers "bridge" there whatever the key says, so the assembler
//     emitted `--publish-socket <hostSock>:…` for sockets THIS function then declined to
//     create, leaving the jail's forwards dead rather than merely unmentioned.
//
// One predicate for both halves is what makes each of those unrepresentable instead of
// separately fixed — the reason backendcaps.go gives for appliedNetMode existing at all.
// resolveNetMode and o.inContainer() rather than fresh copies of either, for the same
// reason the assembler uses them.
func (o *Options) hostForwardPorts(cfg *jsonx.OrderedMap, rt string) []any {
	if appliedNetMode(rt, o.resolveNetMode(cfg), o.inContainer()) != "bridge" {
		return nil
	}
	return readableForwardPorts(cfg)
}

// insertHostServiceEnv splices each host service's `-e VAR=<jailPath>` pair into
// the container argv immediately BEFORE the image ref — the boundary between
// `podman run`'s flags and its positional arguments, so the pairs land as flags
// and not as arguments to the entrypoint.
//
// imageRef MUST be the same value assembly appended, which is why runNormal
// passes assembleInput.imageRef rather than re-deriving anything. Under C2 the
// ref is content-addressed and therefore no longer a constant two call sites can
// independently arrive at: hand this a stale ref and indexOfSlice returns -1,
// every pair is dropped, and the jail starts with no broker endpoint, no cgroup
// delegate and no host-process socket — silently, because a `continue` is not an
// error. The in-jail reachability witness would refuse the launch several
// hundred lines and one process boundary away from the cause.
func insertHostServiceEnv(runCmd []string, imageRef string, services []loopholeDaemon) []string {
	for _, svc := range services {
		// An EMPTY envVarName means "this handle has no variable to insert", which
		// today is a credential daemon's front (endpointPromisedAtAssembly). Its
		// variable is emitted much earlier, by hostServicesMountArgs at argv-assembly
		// time, and deliberately OPTIMISTICALLY: a jail told about a service whose
		// front never published is refused by the in-jail reachability witness, where
		// a jail never told at all just runs without Claude auth and says nothing
		// (loopback-tls-reachability.md §7.3). Inserting it here as well would put
		// the same `-e` in the argv twice.
		if svc.envVarName == "" {
			continue
		}
		idx := indexOfSlice(runCmd, imageRef)
		if idx < 0 {
			continue
		}
		// The value is always a PATH — never a port, never an address. That is the
		// bootstrap-ordering invariant: the container's environment is frozen at
		// `podman run` time, so anything that can change (a restarted daemon's port,
		// a rotated token) has to live behind a stable path the client re-reads.
		runCmd = insertStrsAt(runCmd, idx, []string{"-e", svc.envVarName + "=" + svc.jailPath})
	}
	return runCmd
}

// hostServiceLaunchEnvVar names the variable a NATIVE launch carries for one started host
// service — the macos-user counterpart of the `-e` pair insertHostServiceEnv splices into a
// container argv.
//
// THE HANDLE'S OWN NAME WHEN IT HAS ONE, because the spelling describes the VALUE: a
// loopback-TLS service publishes an endpoint file and a socket-transport one publishes a
// socket, and hostServiceEnvVar/hostServiceSocketEnvVar exist so a client cannot read the
// wrong kind of path out of the right-looking variable.
//
// AN EMPTY NAME IS A CREDENTIAL DAEMON'S FRONT (endpointPromisedAtAssembly), which carries none because the
// container path emits its variable much earlier, at argv-assembly time
// (hostServicesMountArgs), optimistically and before the front has published. This backend
// assembles no argv, and its witness stage (macosuser.ProbeServicesArgv) probes only what the
// session env names, so the handle is both the only source it has and the honest one: the
// variable is emitted for a service that really did publish, and the witness then checks the
// sandbox can use it. Falling back to hostServiceEnvVar rather than skipping is what keeps the
// credential daemons — the broker and the OpenAI service, both promised at assembly on the
// container path (endpointPromisedAtAssembly) — from being the two this arm silently omits.
func hostServiceLaunchEnvVar(h loopholeDaemon) string {
	if h.envVarName != "" {
		return h.envVarName
	}
	return hostServiceEnvVar(h.name)
}

// startedLoophole reports whether the lifecycle returned a handle for one service, which is
// the only evidence a caller has that it published: every start path warns and returns no
// handle rather than failing, so "did this one come up" is a question about the returned
// slice and never about the config.
func startedLoophole(handles []loopholeDaemon, name string) bool {
	for _, h := range handles {
		if h.name == name {
			return true
		}
	}
	return false
}

// attachExisting runs the exec-into-existing-container branch (and the
// raced-attach twin). raced selects the second banner text.
//
// staged and channel are the pieces Run composed above the backend dispatch — the same
// values the fresh path consumes — because an attach is an ENTRY: it delivers the
// per-entry channel (deliverChannelOnAttach below), not nothing.
//
// BUT THE JAIL KEEPS THE PACKS IT BOOTED WITH (OQ-PK2 (c), packtree.go). staged is this launch's
// own staging of the config, which nothing binds, so it is what a RESTART continues with and
// nothing else: every host-side reader of the attach reads the running jail's own tree
// (runningJailPackView) — the channel it delivers, the command it execs, the skills and briefing
// it refreshes, the loophole record behind the briefing — and this attach writes nothing into
// that tree. When the configured packs differ from the jail's, it says so and names the restart.
// When the jail's tree will not load, or its packs cannot serve what this entry selects, the
// attach takes the contract gate's disposition (settleAttachSkew) before anything is written.
// Only a tree it cannot FIND leaves it composing from the configured packs, with a warning.
//
// release ends the caller's hold on the workspace launch lock. It runs once the attach has
// settled on going ahead, before the exec, and on a refusal; it does NOT run when the contract
// gate restarts the jail. restarted is true exactly then: the jail is stopped and gone, nothing
// was exec'd, and the caller continues into the fresh launch still holding the lock.
func (o *Options) attachExisting(cname, rt, targetCmd string, cfg *jsonx.OrderedMap,
	staged stagedPacks, channel *packChannel, raced bool, release func()) (rc int, restarted bool) {
	if o.Update {
		if release != nil {
			release()
		}
		o.pr(o.Stderr).print("--update cannot refresh a running jail on attach — exit/stop this jail, then run a fresh `yolo --update -- <command>` launch")
		return 2, false
	}
	// --fresh-home never joins a running jail, which has the home it booted on (freshhome.go). Run
	// refused it before choosing the home when a jail ran; this is the jail a concurrent launch
	// started since, on every attach path.
	if o.FreshHome {
		if release != nil {
			release()
		}
		o.refuseFreshHomeWhileRunning()
		return 1, false
	}
	// Every attach path comes through here (the first probe, the post-lock re-check and the
	// stale-removal wait), so the launch log's decision record is written once, here.
	if raced {
		o.logRecord("decision: attach to the running jail %s (started by another launch meanwhile)", cname)
	} else {
		o.logRecord("decision: attach to the running jail %s", cname)
	}
	out := o.pr(o.Stderr)
	if o.cachedGoodOwner != "" {
		if release != nil {
			release()
		}
		out.printf("Refusing cached-good recovery on an attach.")
		out.printf("Stop this workspace's running jail with `yolo stop`, then repeat the fresh launch with %s=%s.",
			CachedGoodEnv, o.cachedGoodOwner)
		return 1, false
	}
	// The moment this entry began: a stop record older than it explains some earlier end, never
	// this session's (stopreason.go).
	attachStart := o.Now()
	released := false
	releaseLock := func() {
		if !released && release != nil {
			released = true
			release()
		}
	}
	// ONE inspect serves the banner's baked version, the contract gate's tags, and the
	// live /mise mount source — the container's whole frozen env and mounts, read once.
	sp := o.Perf.Span("attach.inspect_container_env")
	envLines, mountsJSON, mountsKnown, envKnown := o.attachInspect(rt, cname)
	sp.End()

	sp = o.Perf.Span("attach.check_grant_and_setup")
	o.warnAttachMiseStoreMismatchWithMounts(rt, cname, mountsJSON, mountsKnown, out)
	// An attach enters the jail that is already running, not the setup this invocation
	// would have started. Disclose only its immutable inspected setup/network facts; when
	// that truth is unavailable or differs from this launch's resolved choice, stop rather
	// than describe the requested state as if it were applied.
	actualSetup, actualNetwork, truthErr := attachSetupAndNetwork(o, envLines, envKnown, rt, cfg)
	if truthErr != nil {
		sp.End()
		o.refuseAttachSetupTruth(rt, cname, truthErr)
		releaseLock()
		return 1, false
	}
	if o.refuseUnsafeContextAttach(rt, cname, envLines, mountsJSON, mountsKnown, envKnown) {
		sp.End()
		releaseLock()
		return 1, false
	}
	if o.refuseMissingHostServices(cname, rt, envLines, envKnown) {
		releaseLock()
		return 1, false
	}
	if envKnown {
		if trialTool := trialToolFromInspectEnv(envLines); trialTool != "" {
			out.printf("Attaching to a running %s trial jail (no configuration written; run `yolo import %s` to keep it or `yolo stop` for a fresh plain launch).", trialTool, trialTool)
		}
	}
	// A jail on a fresh home is entered on that home, and the entry says so (freshhome.go). A
	// restart continues as a fresh launch of this invocation, on the home it chose.
	chosenHome := o.homeState
	defer func() {
		if restarted {
			o.homeState = chosenHome
		}
	}()
	o.adoptRunningFreshHome(envLines, envKnown)
	// Launch line to stderr — surfaces the jail's BAKED version so a host CLI
	// upgrade attaching to a pre-upgrade container (stale shims/mounts/entrypoint)
	// is visible at a glance (audit §B#4.
	baked, _ := runtime.BakedYoloVersionFromInspectEnv(envLines)
	o.emitLaunchBannerFacts(rt, cname, actualSetup, actualNetwork, setup.FromRunningJail, nil, baked)
	// A `.yolo` MOVED UNDER THE RUNNING JAIL is said on this terminal, before the session starts,
	// while the jail still holds the homes (keeperrescue.go, SD-D5). It refuses nothing.
	if rec, ok := readKeeperRecord(cname); ok {
		o.warnStateMoved(rec)
	}
	// THE JAIL'S GRANT IS THE ONE IT WAS LAUNCHED WITH (jailgrant.go, ES-D33): this session holds
	// it, and asks for no other. A request the running jail does not hold is refused before anything
	// is written, naming the fresh launch; a subset of it, or the same set, or none, goes ahead.
	runningGrant, grantKnown := runningJailGrant(cname)
	grantRefused := o.refuseGrantTheJailLacks(cname, runningGrant, grantKnown)
	sp.End()
	if grantRefused {
		releaseLock()
		return 1, false
	}
	o.heldGrant = runningGrant
	// THE RUNNING JAIL'S PACKS, before the gate: what this entry delivers is composed over
	// them, and the gate asks whether the jail can receive what this entry delivers. A jail
	// whose tree will not load, or whose packs cannot serve what this entry selects, is a known
	// difference, and takes the gate's own disposition before anything is written: the
	// acknowledgment, a restart, or a refusal (settleAttachSkew). Never the configured packs in
	// its place: those are what OQ-PK2 (c) keeps from a running jail.
	sp = o.Perf.Span("attach.running_pack_view")
	view, packSkew := o.runningJailPackView(cname, rt, cfg, staged, channel, targetCmd)
	sp.End()
	deliver := true
	// THE SKEW THIS ENTRY ACKNOWLEDGED, when it went ahead under AllowAttachSkewEnv: the briefing
	// this attach refreshes names it for the session it starts (SK-D15). At most one: the first
	// acknowledgment withholds the whole channel, and nothing after it asks again.
	var acked *attachSkew
	if packSkew != nil {
		skewSp := o.Perf.Span("attach.settle_pack_skew")
		skew := o.packSkew(baked, packSkew)
		disp := o.settleAttachSkew(cname, rt, skew)
		skewSp.End()
		switch disp {
		case skewRestarted:
			return 0, true
		case skewAcknowledged:
			// The same degradation as a missing contract: nothing of this entry's channel is
			// written. The command still carries the jail's own launch flags, where its packs
			// could be read.
			acked = &skew
			deliver = false
			if !view.unreadable {
				view.targetCmd = o.injectLaunchFlagsForAttach(view.staged.packs, o.Args, targetCmd)
			}
		default:
			releaseLock()
			return 1, false
		}
	}
	channel, targetCmd = view.channel, view.targetCmd
	attachPacks, attachTree := view.staged.packs, view.staged.root
	httpSp := o.Perf.Span("attach.validate_private_http")
	if view.unreadable || view.unfound != "" {
		// THE RUNNING TREE IS GONE, so nothing it selected can be checked here. That refuses only
		// when the host holds evidence of an HTTP front this entry cannot verify: an ownership
		// record (written by every HTTP-front launch before its input) that does not match the
		// frozen container, or that retains a prepared identity, or a running call-root scope
		// whose HTTP identity does not verify. A jail with no such evidence never ran an HTTP
		// front of this build, and attaches exactly as before (the warning or the acknowledged
		// skew above), with its current configuration still never standing in for the lost tree.
		owner, _, ownerPresent, ownerErr := readPreparedHTTPOwnership(cname)
		preparedExpected := false
		var identityErr error
		if ownerErr != nil {
			identityErr = fmt.Errorf("the prepared-HTTP ownership record %s is unreadable: %w", preparedHTTPOwnershipPath(cname), ownerErr)
		} else if ownerPresent {
			if !verifiedPreparedHTTPOwnership(owner, cname, rt, actualSetup.Name) {
				identityErr = fmt.Errorf("the prepared-HTTP ownership record %s does not match the frozen container, setup, runtime, or pack tree", preparedHTTPOwnershipPath(cname))
			} else {
				preparedExpected = len(owner.Generations) != 0
			}
		} else {
			preparedExpected, identityErr = o.runningHTTPPreparedExpected(cname)
		}
		if identityErr != nil || preparedExpected {
			httpSp.End()
			reason := "the running launch retains a prepared HTTP identity that its lost pack tree can no longer verify"
			if identityErr != nil {
				reason = identityErr.Error()
			}
			releaseLock()
			o.pr(o.Stderr).print("[bold red]Refusing to attach: yolo cannot confirm that the running jail's private HTTP services are the ones this launch set up.[/bold red]")
			o.pr(o.Stderr).printf("Stop the jail with %s, then launch again.", stopRemedy(rt, cname))
			o.pr(o.Stderr).printf("[dim](Detail: %s.)[/dim]", richtext.Escape(reason))
			return 1, false
		}
		// The current configured selection is not evidence about the jail's frozen tree.
		attachPacks, attachTree = nil, ""
	}
	privateBindings, privateErr := o.validateAttachedPrivateHTTP(cname, rt, actualSetup.Name, attachTree, attachPacks)
	if privateErr == nil {
		// Every private client the jail's keeper recorded as checked must still be bound, or this
		// attach would run its ordinary launcher.
		if rec, ok := readKeeperRecord(cname); ok {
			bound := map[string]bool{}
			for _, b := range privateBindings {
				bound[b.Bin] = true
			}
			privateErr = missingPrivateClientBindings(rec.PrivateClients, bound)
		}
	}
	if privateErr != nil {
		httpSp.End()
		releaseLock()
		o.pr(o.Stderr).print("[bold red]Refusing to attach: yolo cannot confirm that the running jail's private HTTP services are the ones this launch set up.[/bold red]")
		o.pr(o.Stderr).printf("Stop the jail with %s, then launch again.", stopRemedy(rt, cname))
		o.pr(o.Stderr).printf("[dim](Detail: %s.)[/dim]", richtext.Escape(privateErr.Error()))
		return 1, false
	}
	// A SELECTED PRIVATE HTTP CLIENT'S COMMAND starts its bound bootstrap, from the running jail's
	// own entrypoints record (validateAttachedPrivateHTTP, above): an attach mints, installs and
	// refreshes nothing.
	bound, bindErr := bindPrivateClientCommand(targetCmd, privateBindings, nil)
	httpSp.End()
	if bindErr != nil {
		releaseLock()
		o.pr(o.Stderr).print("[bold red]Refusing to attach: yolo could not prepare the private HTTP services for this session.[/bold red]")
		o.pr(o.Stderr).printf("Stop the jail with %s, then launch again.", stopRemedy(rt, cname))
		o.pr(o.Stderr).printf("[dim](Detail: %s.)[/dim]", richtext.Escape(bindErr.Error()))
		return 1, false
	}
	targetCmd = bound
	// A PROFILE-SERVED DAEMON this entry's selection needs and the running jail never started
	// (OQ-CN7 (b)): its launch selected no profile it serves. One that launch froze as addable is
	// added below, once this session is counted (attachadditions.go). For any other, the pointer
	// this entry would deliver points at nothing, and it takes the attach-skew disposition, as
	// for any jail that cannot take what an entry delivers: a restart, a refusal, or the hatch.
	// entryDaemons is what this entry's selection runs in the jail, kept for the launch check
	// below: it decides which host services this entry's agents reach.
	contractSp := o.Perf.Span("attach.check_contract")
	var entryDaemons []loopholes.JailDaemonSpec
	var additions []supervisor.Addition
	if deliver && !view.unreadable {
		entryDaemons = o.jailDaemonsFor(cfg, rt, view.staged.packs)
		var missing []string
		additions, missing = o.splitMissing(envLines,
			missingProfileServedDaemons(envLines, entryDaemons, view.staged.packs), entryDaemons)
		if len(missing) > 0 {
			skew := profileDaemonSkew(missing)
			disp := o.settleAttachSkew(cname, rt, skew)
			switch disp {
			case skewRestarted:
				contractSp.End()
				return 0, true
			case skewAcknowledged:
				acked = &skew
				deliver = false
			default:
				contractSp.End()
				releaseLock()
				return 1, false
			}
		}
	}
	// THE RUNNING JAIL'S CALLER TOKENS (callertokens.go, WB-D18). This process minted fresh ones
	// when it composed, and the jail's service daemon demands the ones its own launch minted: it
	// read them once at boot. So the attach delivers those, recomposing when they differ, and a
	// jail launched before caller tokens keeps delivering none it could check.
	if deliver && channel != nil {
		// A daemon an earlier attach added keeps the identity recorded then. A record that cannot be
		// read is refused where it matters, when this entry has to add to it.
		if len(frozenAdditions(envLines)) > 0 {
			o.runningAdditions, _ = readDaemonRecord(o.homeDir(), rt, envLineValue(envLines, paths.LaunchIDEnv))
		}
		rekeyed, err := o.rekeyChannelForAttach(o.homeDir(),
			view.staged.packs, channel, func(packs []*packload.Pack) (*packChannel, error) {
				return o.composePackChannel(cfg, packs, channel.userEnv)
			})
		if err != nil {
			contractSp.End()
			o.printProviderRefusal([]string{"Refusing to attach: " + err.Error()})
			releaseLock()
			return 1, false
		}
		channel = rekeyed
	}
	// THE CONTRACT GATE (contracttags.go). What this entry would deliver decides the tags it
	// needs; a tag the jail lacks means the jail's binaries cannot receive it, and the attach
	// never proceeds on its own then: the acknowledgment, a restart, or a refusal. An entry
	// that already delivers nothing asks nothing of the jail's binaries.
	if deliver {
		contract := attachContractFor(channel, envLines)
		deliver = !contract.standIn
		if missing := contract.missingFrom(envLines); len(missing) > 0 {
			skew := o.contractSkew(baked, missing)
			switch o.settleAttachSkew(cname, rt, skew) {
			case skewRestarted:
				contractSp.End()
				return 0, true
			case skewAcknowledged:
				// The host-side degradation: nothing of this entry's channel is written, so the
				// jail keeps what its last entry gave it. A partial write would be worse than
				// none — the shared half alone strips every scoped value the jail now holds.
				acked = &skew
				deliver = false
			default:
				contractSp.End()
				releaseLock()
				return 1, false
			}
		} else {
			// THE SKEW LINE, for a jail that is older but can take everything this entry
			// delivers. The banner prints the baked version; this prints the DIFFERENCE, which
			// is the actionable half: since flake-bundle generations an old jail keeps WORKING
			// across a host install, so nothing else would tell the user their session is
			// running last week's yolo-entrypoint (attachskew.go). A jail missing a contract
			// got the gate's fuller account above instead.
			o.warnIfJailIsOlderThanTheLauncher(rt, cname, baked)
		}
	}
	contractSp.End()
	// THIS ENTRY IS A SESSION OF THE JAIL, counted while the launch lock is held and before the
	// exec (sessionlock.go), so an orphan sweep never stops a jail with this session in it, and its
	// keeper never drains under it. A count that had to wait was waiting on a sweep that held the
	// lock to stop this very jail: when the jail is gone after it, this launch is a fresh one, lock
	// still held, before anything below discards the pack tree the fresh path boots from. A count
	// that found the jail's KEEPER holding the lock is arriving during a drain (JL-D28): it never
	// counts itself into a jail being stopped, and the caller waits for that keeper instead.
	sp = o.Perf.Span("attach.hold_session_lock")
	sessHeld := o.holdSessionLock(cname)
	sp.End()
	if sessHeld && (o.keeperDrainSeen || o.findRunningContainer(cname, rt) == "") {
		o.releaseSessionLock()
		return 0, true
	}
	if o.sessionLock == nil {
		// Uncounted, which only its own terminal can be told: the keeper decides the jail's end on
		// the count, and cannot see this session in it.
		o.pr(o.Stderr).print("[yellow]yolo could not register this session. The jail may stop while you are still in it, " +
			"as soon as the other sessions quit.[/yellow]")
	}
	// THE ATTACH-TIME GATE (liveapply.go, docs/reference/live-config-apply.md "The attach-time gate"), lock still
	// held: with a human at stdin, the config apply's own sequence; without one, one notice.
	// A post-write briefing failure is fatal; ordinary decline/pending paths remain non-fatal.
	sp = o.Perf.Span("attach.live_apply")
	refreshedInApply, applyErr := o.applyAtAttach(cname, rt, cfg, envLines)
	if applyErr != nil {
		// The apply already printed its attributed diagnostic. A failed computed briefing
		// publishes nothing and stops the attach, with no ordinary fallback refresh, no session
		// exec and no stop of the running jail.
		sp.End()
		discardPackTree(cname, o.packTree)
		releaseLock()
		return 1, false
	}
	sp.End()
	// Going ahead. The host-side readers switch to the jail's own packs, and the skills and
	// briefing staging the jail binds is refreshed from them, still under the lock: another
	// launch of the workspace writes the same staging. This launch's own pack tree has done its
	// job (the comparison and the pre-flights) and goes; nothing ever bound it.
	//
	// A tree that would not load refreshes nothing: its packs are unknown here, and the
	// configured ones are what the jail must not be handed. Its skills and briefing stay as its
	// last entry left them, which the acknowledgment said.
	if view.unfound == "" && !view.unreadable {
		adoptPackRecords(view.staged.packs)
	}
	var agentsPath string
	var refreshErr error
	// The running jail's live access facts, read only when a producer declares a read (an attach
	// with none reads no source snapshot). A failed read refreshes nothing and fails the attach.
	var access map[string]luahook.BriefingAccess
	var accErr error
	if !refreshedInApply {
		access, accErr = attachAccessFactsSeam(o, cname, view.staged)
		if accErr == nil {
			o.attachLive = &briefingLive{access: access}
		}
	}
	if !refreshedInApply && !view.unreadable && accErr == nil {
		sp := o.Perf.Span("launch.refresh_jail_briefings")
		// The briefing's I/O priority is the one this jail's processes hold, from its frozen
		// environment, never the current config's (refreshJailBriefings says why). So is its
		// durable dir: the one its launch exported, which this attach inherits.
		//
		// THE CONFIG IT RENDERS is the one the running jail has, read after the apply step above
		// folded what it applied (attacheffective.go, ZRL-D12), never the config on disk.
		briefingCfg := o.briefingConfigForAttach(cname, cfg, envLines, deliver && channel != nil)
		o.durable = o.attachDurableDir(envLines, briefingCfg)
		// An acknowledged skew is named in the briefing too (SK-D15): the session this attach
		// starts reads it, where the stderr account above has scrolled away.
		o.attachSkewNotice = o.attachSkewBriefing(acked, baked, rt, cname)
		mechSp := o.Perf.Span("launch.refresh_jail_briefings.mechanics_facts")
		facts, factsOK := readMechanicsApplied(cname, envLines)
		if factsOK && applyLiveMountsToMechanics(facts, cname, envLines) {
			facts.Packs = mechanicsPackNames(view.staged.packs)
			mechSp.End()
			// An attach runs no gate, so the briefing lists the writable requests the approval
			// record holds (RC-D24), the ones this jail's launch bound.
			o.workspaceMounts = config.ApprovedWorkspaceMounts(o.Workspace)
			agentsPath, refreshErr = o.refreshJailBriefings(cname, briefingCfg, rt, view.staged, o.launchedIOPriority(rt, envLines), facts)
		} else {
			mechSp.End()
			if factsOK {
				o.mechanicsRefreshWarning("the authenticated live-mount record is unavailable; the prior guidance was kept", mechanicsRestartRemedy(rt, cname))
			} else {
				o.mechanicsRefreshWarning("the applied mechanics snapshot is missing or does not match this jail; the prior guidance was kept", mechanicsRestartRemedy(rt, cname))
			}
			// The legacy briefing still describes the inspected running jail. Mechanics guidance
			// stays byte-for-byte at its prior staging and no compatibility-default sheet is made.
			agentsPath, refreshErr = o.refreshLegacyJailBriefings(cname, briefingCfg, rt, view.staged, o.launchedIOPriority(rt, envLines))
		}
		o.attachSkewNotice, o.attachEffective = nil, nil
		sp.End()
	}
	o.attachLive = nil
	if accErr != nil {
		refreshErr = accErr
	}
	discardPackTree(cname, o.packTree)
	if refreshErr != nil {
		o.pr(o.Stderr).printf("[bold red]%s[/bold red]", refreshErr.Error())
		releaseLock()
		return 1, false
	}
	if rt == "container" && !refreshedInApply && !view.unreadable && refreshErr == nil { // parity: HonoredBy — Apple Container has no bind for the refreshed briefing files, so each attach copies them into the workspace home (materializeAppleContainerBriefings); other backends take the refreshed files by their own mounts
		if err := materializeAppleContainerBriefings(view.staged.packs, agentsPath, o.homeDir()); err != nil {
			o.pr(o.Stderr).printf("[bold red]could not deliver the Apple Container briefing: %s — check that the workspace's .yolo/home is writable, then rerun `yolo`[/bold red]", richtext.Escape(err.Error()))
			releaseLock()
			return 1, false
		}
	}
	// And the acknowledgment's last line: where else this difference is recorded, or that
	// nowhere else is.
	if acked != nil {
		o.noteAttachSkewBriefing(rt, view)
	}
	// Capture the log offset before reading the keeper's record: a death whose line
	// preceded this length is in the record; one after it reaches this session's quit.
	logFrom := keeperLogSize(cname)
	if !o.captureAttachedMCPTeardown(cname, rt) {
		releaseLock()
		return 1, false
	}
	// THIS SESSION'S NAME in the jail, minted before the delivery because the delivery writes the
	// session's entry snapshot under it (sessionsnapshot.go), and handed to the exec below; ""
	// for a jail that cannot name a session, which then gets no snapshot.
	sessionID := attachSessionID(envLines)
	// What the container's frozen environment already carries is yolo's, not the user's
	// (inheritedValues, OQ-CN8): the agent files override it rather than defer to it.
	withBootEnv := func(ch *packChannel) {
		if ch == nil {
			return
		}
		ch.bootEnv = envLinesMap(envLines)
		// And the jail's --with-credentials grant, which every session's boot reads into its
		// environment from the grant file rather than from the frozen environment (ES-D37): its
		// values are yolo's too, so an agent's file overrides them with its profile's as it
		// overrode them when they were frozen (ES-D36).
		for k, v := range grantFileValues(jailGrantHostFile(cname)) {
			if ch.bootEnv == nil {
				ch.bootEnv = map[string]string{}
			}
			ch.bootEnv[k] = v
		}
	}
	// A DAEMON THIS ENTRY ADDS is started here (attachadditions.go), after the session is counted
	// and with the launch lock held until it is ready, so no other attach can write the shared files
	// or the record, or ask the supervisor, in between. The transaction delivers the channel itself,
	// since the daemon starts from this entry's snapshot.
	delivered := false
	if deliver && len(additions) > 0 {
		sp := o.Perf.Span("attach.add_daemons")
		outcome := (&attachAddition{o: o, ctl: o.daemonControl, rt: rt, cname: cname, sessionID: sessionID,
			instance: envLineValue(envLines, paths.LaunchIDEnv), want: additions,
			recompose: func(ch *packChannel) (*packChannel, error) {
				running := maps.Clone(ch.carriedTokens)
				if running == nil {
					running = map[string]string{}
				}
				maps.Copy(running, ch.callerTokens)
				return o.keyedChannel(view.staged.packs, ch, running, func(packs []*packload.Pack) (*packChannel, error) {
					return o.composePackChannel(cfg, packs, ch.userEnv)
				})
			},
			deliver: func(ch *packChannel) int {
				withBootEnv(ch)
				return o.deliverChannelOnAttach(cname, rt, sessionID, cfg, view.staged, ch)
			}}).run(channel)
		sp.End()
		if outcome.refused {
			o.releaseSessionLock()
			releaseLock()
			return 1, false
		}
		channel, delivered = outcome.channel, outcome.delivered
		o.noteAddedDaemons(outcome.added)
	}
	// Every other delivery PINS ITS SNAPSHOT before the lock goes, so the session reads what was
	// composed over the jail this attach inspected. The shared files keep their place below.
	if deliver && !delivered {
		withBootEnv(channel)
		if err := writeSessionSnapshot(o.homeDir(), rt, sessionID, channel); err != nil {
			o.refuseSnapshotWrite(err)
			releaseLock()
			return 1, false
		}
	}
	releaseLock()
	if raced {
		out.printf("[bold cyan]Attaching to jail started by another process [dim](%s)[/dim]...[/bold cyan]", cname)
	} else {
		out.printf("[bold cyan]Attaching to existing jail [dim](%s)[/dim]...[/bold cyan]", cname)
	}
	o.noteRecoveryHatches(rt, true) // recoveryscope.go: a set recovery hatch does nothing on an attach
	// The launch's fate is known: it attaches (launchrecord.go).
	o.recordLaunchOutcome(launchAttached, -1)
	// And the trace's branch, with the running jail's actual identity (invocationtrace.go).
	o.InvocationScope.commitBranch("attach", cname)
	// WHAT THIS SESSION HOLDS OF THE JAIL'S GRANT, on every attach to a jail launched with one,
	// whether or not this entry typed the flag or delivers its channel (jailgrant.go).
	// And, by the "OQ-ES5 (attach -p)" ruling, what this entry's profiles deliver beyond it.
	o.noteHeldGrant(grantAttach, "", channelProfiled(channel), profileKeysBeyondGrant(channel, o.heldGrant, deliver)...)
	// What this attach did NOT deliver: the configured packs, when they differ from the ones
	// the jail booted with (OQ-PK2 (c)'s notice).
	o.noteBootedPackSetDiffers(rt, cname, view)
	// And, for a jail whose sessions cannot read an entry snapshot, that this entry's delivery
	// may reach a session already running there (SP-D8).
	if deliver {
		o.noteSessionSnapshotsUnsupported(rt, cname, envLines)
	}
	// And what it runs of each patched fork and mounts of each patched extension, from what the jail
	// was handed (patchedforkline.go): the good build may have moved since it booted, and only a
	// fresh launch delivers a move.
	o.noteAttachHandedBuilds(view)
	// A HOST-WIDE DAEMON'S SETTINGS DRIFT IS NOT NOTED ANY MORE (HD-D2's attach half, retired with
	// HD-R1): no host daemon outlives the launch that started it, so the running jail's are that
	// launch's, with its settings, and a changed setting takes effect at the next fresh launch, as
	// every other jail setting does.
	//
	// What the keeper records from here on is this session's to be shown at its quit (JL-D19).
	// And what its keeper recorded DOWN since the jail started (keeperwatch.go, JL-D19): a service
	// down for good (a host daemon its supervisor gave up on, HD-D25, or one it does not restart),
	// and this session was not in when it went, so its keeper's line never reached this terminal.
	o.noteServicesDown(cname, rt)
	// Attach gets the notice too, and that is not symmetry for its own sake: once a
	// jail is up, attaching is how a user re-enters it, so a fresh-launch-only notice
	// is one a user with a long-lived jail may never see.
	o.warnIfNoPacks()
	o.noteStoreHealth()
	// And the repository-instructions lines, for the same reason, over the packs the jail booted with.
	o.discloseRepoInstructions(view.staged.packs)
	// The disk I/O priority line, for the same reason, graded against the value this attach's
	// shell receives: the one the jail was launched with (attachIOPriority).
	o.noteIOPriority(rt, o.attachIOPriority(rt, cfg, envLines))
	// THE PER-ENTRY CHANNEL, delivered before the exec: the same write the fresh
	// path performs, checked and disclosed the same way. This is the §4.3 half the
	// attach branch never had — until it did, 'yolo -p <name> -- claude' against a
	// running jail parsed and validated the selection, composed the channel, and
	// dropped it, silently.
	//
	// Its snapshot is written already, so this names no session; a refusal here takes it back.
	if deliver {
		if !delivered {
			if rc := o.deliverChannelOnAttach(cname, rt, "", cfg, view.staged, channel); rc != 0 {
				removeSessionSnapshot(o.homeDir(), rt, sessionID)
				return rc, false
			}
		}
		// The channel is now written into the running jail. Disclose inheritance from this
		// effective composition, which may have been recomposed over the jail's own pack tree.
		o.noteParentJailPointers(cfg, channel)
		// THE LAUNCH CHECK, asked of the services the running jail's launch started, through the
		// fronts it still owns (runAttachLaunchChecks): a session that lapsed since that launch
		// is warned about here, before this entry's agent's first request finds out. Only for an
		// entry that delivers its channel, the one whose agents are handed the pointers. It never
		// refuses: a host-wide daemon older than this yolo gets the yellow line naming the restart
		// that a fresh launch refuses with (HD-D5 (1)).
		o.runAttachLaunchChecks(cname, rt, cfg, entryDaemons)
	}
	// NOTHING TO HEAL HERE ANY MORE, and the absence is worth a note because the
	// call this replaces was deliberate. An attach used to re-ensure the per-jail
	// broker relay (behind the same gate the launch path uses, OQ-A11), because the
	// relay was a separate process that could have died since launch. The jail's
	// half of the credential path is now a front owned by the jail's KEEPER, the process
	// the launch that started it spawned; a different process attaching cannot heal it,
	// and starting a second front over the same endpoint file would hand the jail a
	// credential its terminator never asked for. A jail whose launcher is gone is relaunched,
	// not attached-and-repaired, and the launcher that counts is the keeper: an entry into a
	// jail whose keeper died is refused (refuseUnkeptJail), and `yolo stop` then a launch is
	// the remedy.

	execFlags := []string{"-i"}
	if o.IsTTYStdout() {
		execFlags = append(execFlags, "-t")
	}
	// No key sequence detaches this client from its session (runtime.DetachKeysArgs, JL-D27):
	// a detached client returns as if the session had ended, and leaves its agent running
	// headless in the jail.
	execFlags = append(execFlags, runtime.DetachKeysArgs(rt)...)
	// The container's environment is the one it was LAUNCHED with, so this invocation's
	// NO_COLOR rides the exec itself — and a NO_COLOR the launch froze is cleared when
	// this invocation has none (attachNoColorEnvArgs says why).
	execFlags = append(execFlags, o.attachNoColorEnvArgs(envLines)...)
	// And the ATTACHING terminal's TERM_PROGRAM, for the same reason: the agents in this
	// session render to this terminal, not the launch's (attachTermProgramEnvArgs).
	execFlags = append(execFlags, o.attachTermProgramEnvArgs(envLines)...)
	// And this invocation's YOLO_USE_INSTALLED, the hatch a launcher's update refusal names, which
	// the same reasoning makes this invocation's rather than the launch's (attachUseInstalledArgs).
	execFlags = append(execFlags, o.attachUseInstalledArgs(envLines)...)
	if o.Invocation != nil {
		execFlags = append(execFlags, "-e", paths.LaunchInvocationEnv+"="+o.retryInvocation())
	}
	// THIS SESSION'S NAME in the jail, which its signal arm hands back to end its processes
	// there (sessionhangup.go); none for a jail that cannot hang a session up. Minted above, with
	// the delivery.
	execFlags = append(execFlags, sessionEnvArgs(sessionID)...)
	runCmd := append([]string{rt, "exec"}, execFlags...)
	// The absolute path into the mounted install prefix, matching the fresh-launch
	// argv. `podman exec <cname> yolo-entrypoint` would resolve on the CONTAINER's
	// PATH through /bin/yolo-entrypoint, which is now a symlink into the mount —
	// it works in a running jail (the mount is there, or it would not be running),
	// but the two spellings would then differ for no reason, and the one that is
	// harder to get wrong is the one that names the file.
	runCmd = append(runCmd, cname, JailEntrypointPath, targetCmd)

	// The attach arm's child window. An attach session has almost no teardown
	// of its own (the jail keeps running), so if the 30-second symptom
	// reproduces HERE the delay is inside the runtime's exec — a different
	// suspect list than the fresh-launch arm's, and the spans say which arm
	// you are in.
	//
	// ITS SIGNAL ARM ENDS THIS SESSION AND NOTHING ELSE (OQ-JL8, JL-D4): a closed terminal or
	// pane, or a kill, hangs up this session's processes in the jail before the exec client is
	// killed, since killing the client alone left them running there with no terminal. Armed
	// just before the exec and disarmed once it returns, with or without a terminal.
	arm := o.attachSignalArm(rt, cname, sessionID)
	// It takes over from the launch guard, whose pack tree this attach discarded above.
	if !o.retireLaunchGuard() {
		// The guard is ending this launch: it keeps every later signal. Never race it.
		popLaunchArm(arm)
		select {}
	}
	// THE HERDR PANE, registered under the arm (herdragent.go), against the packs the running jail
	// booted from, as every host-side reader on an attach reads them; released once the exec
	// returns, before the arm lets go.
	o.herdrSessionKey = sessionID
	o.registerHerdrAgent(view.staged.packs, o.Args)
	sp = o.Perf.Span("attach.exec")
	o.InvocationScope.registerJailSource(o.Workspace, o.Setup.Name, rt, o.homeRel(), rt == "podman" && !o.IsMacOS, sp, nil) // parity: HonoredBy — Linux podman shares the host kernel clock directly; VM-backed macOS runtimes use separate guest clocks
	// THE ATTACH'S TRACE CARRIER: that actual span, or the explicit empty carrier (traceenv.go).
	runCmd = o.withTraceEnv(runCmd, cname, o.keeperTraceContext(sp))
	pasteSession := o.prepareImagePaste(out, jailWorkspace)
	activeSp := o.Perf.Span("session.active")
	rc, err := runArmedSession(runCmd, arm, o)
	activeSp.End()
	o.onImagePaste = nil
	o.InvocationScope.refreshJailSources(0)
	sp.End()
	o.releaseHerdrAgent()
	if !arm.disarm() {
		select {} // the signal arm is ending this launch; never race it
	}
	pasteSession.reportSummary(out)
	if err != nil {
		reportSessionRunError(out, rt, err)
		return 1, false
	}
	// THE POST-MORTEM, on stderr and only when the exec itself failed. The
	// runtime has already printed which path it could not stat; this says what
	// that means and what to do, for the one cause that produces it — the jail's
	// mounted binaries deleted out from under a running container. Silent for
	// every other rc, and silent when it cannot prove the shape (brokenprefix.go).
	if msg := o.diagnoseBrokenPrefix(rt, cname, rc); msg != "" {
		o.pr(o.Stderr).print(msg)
	}
	// ITS QUIT, which is every session's (endSession, keeperspawn.go): WHY THE JAIL ENDED UNDER IT,
	// when it did (the status a jail's end gives an exec, a runtime that says the jail is gone, and
	// the record whatever ended it wrote, stopreason.go; a recorded stop explains a 137, so the OOM
	// hint is left out then); then its session lock; then one line while other sessions remain, the
	// keeper's teardown streamed when it was the last, or the reap of a jail whose keeper died.
	rc = o.endSession(cname, rt, rc, attachStart, logFrom, false)
	o.emitTimingReport(rc, cname, rt)
	return rc, false
}

// deliverChannelOnAttach delivers this entry's provider/profile channel into the
// RUNNING jail. The mechanism is the fresh path's own: deliverChannel over the channel,
// into the live-mounted yolo-user-env.sh and agent env files — the binds show the rewrite
// inside the jail instantly, and the exec'd yolo-entrypoint re-runs the boot, whose FIRST
// step (hydrate) applies the plain-form channel lines over whatever the entry's environment
// holds. Per-session by construction: an already-running session's processes keep the env
// they started with, and each new entry reads the file as written for it.
//
// WHETHER THE JAIL CAN TAKE IT is not decided here any more. attachExisting's contract gate
// (contracttags.go) runs first and calls this only for a jail that has every contract tag the
// delivery needs. It replaced two splits that lived here, both keyed on whether a selection
// was TYPED: the pre-change jail's (a frozen YOLO_PROVIDERS, OQ-CS6) and the pre-gate jail's
// (no per-agent env marker, CN-D18). Each refused a typed '-p', and for a config-only
// selection warned and proceeded without delivery. That second half was the silent
// ride-along the attach-skew ruling forbids (OQ-SK1), so both arms now take the gate's
// disposition, typed or not: the acknowledgment, a restart prompt, or a refusal. The plain
// re-entry into a pre-change jail with its own selection, or none, is the gate's standIn: no
// delivery, no refusal, as before.
//
// On a jail that can take it the delivery runs unless a pre-flight refuses it: the
// env-override check, then the CREDENTIAL PRE-FLIGHT — the same checks the fresh
// path runs (§6.2, OQ-13), the second of whose attach exemption existed because
// "attaching to a running jail delivers no environment". Both run BEFORE the write,
// so a refused attach leaves the live file as the previous entry wrote it.
// A session that would start with a base URL and no token is the
// mysterious-first-API-call failure the gate refuses elsewhere;
// YOLO_ALLOW_MISSING_PROVIDERS=1 remains the loud hatch.
func (o *Options) deliverChannelOnAttach(cname, rt, sessionID string, cfg *jsonx.OrderedMap,
	staged stagedPacks, channel *packChannel) int {
	// The two pre-flights run BEFORE the write, not after it. The file is the RUNNING
	// jail's, live-mounted: every new shell and agent process in it sources what was last
	// written. A refusal after the write would have told this entry "no" while already
	// handing the live jail the refused channel — for the override check, the pack's
	// variable beside what overrides it; for the credential check, a provider with no
	// token. Refusing first leaves the file as the previous entry wrote it.
	if lines := o.checkEnvOverrides(cfg, rt, staged.packs, channel, nil); len(lines) > 0 {
		o.printProviderRefusal(lines)
		return 1
	}
	o.notePlatformSwitchConflicts(staged.packs, channel)
	if lines, refuse := o.checkProviderCredentials(cfg, staged.packs, channel, nil); len(lines) > 0 {
		o.printProviderRefusal(lines)
		if refuse {
			return 1
		}
	}
	// The SAME write the fresh path performs (run.go's lifecycle phase): one
	// composition, one writer (deliverChannel), the shared file the boot hydrates and
	// every shell sources plus each agent's own env file its launcher sources. What
	// this entry did not compose is revoked by the rewrite — including a previous
	// entry's shape vars and a deselected agent's whole file, which an override-only
	// channel would have left behind. Both binds are live; no argv changes.
	// With this session's entry snapshot, under sessionID; a snapshot that cannot be written
	// refuses the entry (refuseSnapshotWrite). "" when attachExisting pinned it already.
	// THE OUTCOME is on the span: changed when the files were written, noop when the marker
	// (deliverChannel) showed this entry's channel already on disk, so an attach that changed
	// nothing says so in the perf trace.
	deliverSp := o.Perf.Span("attach.deliver_channel")
	changed, err := deliverChannelOutcome(o.homeDir(), rt, sessionID, channel)
	deliverSp.EndWith(
		perf.Attr{Key: "changed", Value: strconv.FormatBool(changed)},
		perf.Attr{Key: "noop", Value: strconv.FormatBool(!changed)})
	if err != nil {
		o.refuseSnapshotWrite(err)
		return 1
	}
	o.noteCredentialScope(channel)
	// WHERE THE SELECTIONS LANDED, on this arm too — the disclosure line the fresh
	// path prints beside its banner. An attach that delivers a profile owes the same
	// sentence; providers.md#pv-oq-10's rule (never "honored") travels with it.
	o.noteUseProfiles(channel, staged.packs, channel.bootEnv)
	return 0
}

// envLineValue returns the value of KEY= in a container-inspect env listing, or "".
func envLineValue(envLines []string, key string) string {
	for _, l := range envLines {
		if v, ok := strings.CutPrefix(l, key+"="); ok {
			return v
		}
	}
	return ""
}

// frozenUseProfiles decodes the YOLO_USE_PROFILES a PRE-CHANGE jail froze into its
// container environment at launch — this entry's launch-time selection, the baseline
// the attach's own table is compared against. nil when absent or unparseable (an
// empty table and no table both compare as "selects nothing").
func frozenUseProfiles(envLines []string) *jsonx.OrderedMap {
	raw := envLineValue(envLines, "YOLO_USE_PROFILES")
	if raw == "" {
		return nil
	}
	v, err := jsonx.Decode([]byte(raw))
	if err != nil {
		return nil
	}
	m, _ := v.(*jsonx.OrderedMap)
	return m
}

// profileTablesEqual compares two selection tables as KEY→string sets: the tables
// cross as JSON objects whose ORDER is writer-dependent and meaning-free, so byte
// equality would refuse equal tables over a reordered key. A nil side selects
// nothing, same as an empty one.
func profileTablesEqual(a, b *jsonx.OrderedMap) bool {
	sizes := func(m *jsonx.OrderedMap) int {
		if m == nil {
			return 0
		}
		return m.Len()
	}
	if sizes(a) != sizes(b) {
		return false
	}
	if a == nil || b == nil {
		return sizes(a) == sizes(b)
	}
	for _, k := range a.Keys() {
		av, _ := a.Get(k)
		bv, ok := b.Get(k)
		if !ok {
			return false
		}
		// Compared as ACTIVE SETS (docs/reference/providers.md), so two lists are equal
		// only entry for entry, in order, and a list of one equals the string it canonicalizes to.
		as, aok := packload.ProfileSetValue(av)
		bs, bok := packload.ProfileSetValue(bv)
		if aok != bok || strings.Join(as, ",") != strings.Join(bs, ",") {
			return false
		}
	}
	return true
}

// detectHostTZ resolves the host timezone for the TZ env (or "").
func detectHostTZ() string {
	if tz, ok := storage.DetectHostTimezone(); ok {
		return tz
	}
	return ""
}

// runtimeWriteTracking writes a container jail's launch record (runtime.WriteLaunchRecord) with
// its workspace resolved.
func runtimeWriteTracking(rec runtime.LaunchRecord) error {
	rec.Workspace = resolvePath(rec.Workspace)
	return writeTracking(rec)
}

// containerLaunchRecord is the launch record of this launch's container jail, cname, which booted
// from packs (named-setups.md SU-D11 and §12.4; named-setups-plan.md slice 11b): the setup, its
// confinement and account, the workspace, the start, the packs the launch staged and the yolo
// that launched it. A launch that staged no pack records an empty list, not an unknown one; a yolo
// that cannot name its own version records it unknown.
func (o *Options) containerLaunchRecord(cname string, packs []*packload.Pack) runtime.LaunchRecord {
	now := time.Now
	if o.Now != nil {
		now = o.Now
	}
	names := make([]string, 0, len(packs))
	for _, p := range packs {
		if p != nil {
			names = append(names, p.Name)
		}
	}
	return runtime.LaunchRecord{
		Name: cname, Setup: o.Setup.Name, Confinement: o.Setup.Confinement, RunAs: o.Setup.RunAs,
		Workspace: resolvePath(o.Workspace), Started: now(), Packs: names, YoloVersion: launchYoloVersion(),
	}
}

// launchYoloVersion is the version a launch record names: the launcher's own build
// (version.Binary), never a YOLO_VERSION override, and "" when it is not known.
func launchYoloVersion() string {
	if v := version.Binary(""); v != "unknown" {
		return v
	}
	return ""
}

// now is o.Now, or the wall clock when it is unset.
func (o *Options) now() time.Time {
	if o.Now != nil {
		return o.Now()
	}
	return time.Now()
}

// emitLaunchBanner writes the launch line to stderr (audit §B#4), continuing the
// startup banner internal/cli's dispatch already wrote. jailVersion is the
// container's baked YOLO_VERSION (attach path only, else "").
//
// YOLO_NO_BANNER does NOT silence this line. The hatch turns off the startup
// banner — the thing this change added to every command — and a user who set it
// to keep a wrapper's stderr clean did not ask to lose the container name a
// launch has always printed.
//
// The line is METADATA, so it is dimmed whole, rendered through the launch's own
// color printer (o.pr, the run pipeline's tty.Color gate). The markup wraps
// LaunchBanner's byte-identical return rather than living inside it, and a launch
// tee strips the escapes from the log copy (launchlog.go's teeLog).
func (o *Options) emitLaunchBanner(rt, cname string, cfg *jsonx.OrderedMap, resParts []string, jailVersion string) {
	o.emitLaunchBannerFacts(rt, cname, o.Setup, appliedNetMode(rt, o.resolveNetMode(cfg), o.inContainer()),
		o.setupChoice.Source, resParts, jailVersion)
}

// emitLaunchBannerFacts is also the attach path's disclosure seam: those facts are read from the
// running jail, rather than reconstructed from this invocation's requested setup/config.
func (o *Options) emitLaunchBannerFacts(rt, cname string, selected setup.Setup, network string,
	source setup.Source, resParts []string, jailVersion string) {
	// Resolve the repo root via the shared method (o.RepoRoot → reporoot.Resolve),
	// so the version this compares jailVersion against matches run/check and
	// describes the yolo-jail repo, not whatever repo the cwd happens to sit in.
	// "" → version.Get falls back to the baked stamp / "unknown".
	repoRoot := ""
	if o.RepoRoot != nil {
		if rr, ok := o.RepoRoot(); ok {
			repoRoot = rr.Root
		}
	}
	line := LaunchBanner(selected, network, source, rt, cname, version.Get(repoRoot), jailVersion, resParts)
	// print, not Fprint as it once was: LaunchBanner returns no trailing newline, and
	// the old Fprint left the cursor mid-line so whatever printed next was glued onto
	// the banner ("…pids=32768No packs are configured…", observed in a nested
	// launch). It was invisible before only because the next writer happened to be
	// the container's own output, which opens with its own newline.
	// The resource limits are routine progress (AS-D1): the launch log keeps them.
	line, limits, hasLimits := strings.Cut(line, resourceLimitsPrefix)
	o.pr(o.Stderr).print("[dim]" + line + "[/dim]")
	if hasLimits {
		o.routineLine("Resource limits: %s", limits)
	}
}

type customSetupReentryError struct {
	name string
}

func (e customSetupReentryError) Error() string {
	return fmt.Sprintf("custom setup re-entry is unsupported: the running jail names custom setup %q, whose frozen fields are unavailable", e.name)
}

// attachBuiltinAlternative is the built-in setup a custom container setup can use as a
// per-launch alternative. It is deliberately keyed only by the inspected container backend;
// it does not make a custom setup's unavailable fields trusted or attachable.
func attachBuiltinAlternative(rt string) (setup.Setup, string, bool) {
	switch rt {
	case "podman":
		return setup.MustBuiltIn("podman-self"), "Podman", true
	case "container":
		return setup.MustBuiltIn("apple-container-self"), "Apple Container", true
	default:
		return setup.Setup{}, "", false
	}
}

// attachSetupAndNetwork returns only setup facts that can be established from the running
// container's runtime-inspected immutable environment. Custom setup field values are not frozen
// there yet, so they cannot safely be reconstructed from workspace briefing/config snapshots.
func attachSetupAndNetwork(o *Options, envLines []string, envKnown bool, rt string,
	cfg *jsonx.OrderedMap) (setup.Setup, string, error) {
	if !envKnown {
		return setup.Setup{}, "", fmt.Errorf("could not inspect the running jail's frozen launch environment")
	}
	name, found := envLineLookup(envLines, setup.EnvVar)
	if !found || name == "" {
		return setup.Setup{}, "", fmt.Errorf("the running jail has no frozen %s setup marker", setup.EnvVar)
	}
	if !setup.IsBuiltIn(name) {
		return setup.Setup{}, "", customSetupReentryError{name: name}
	}
	actual := setup.MustBuiltIn(name)
	if actual.Name != o.Setup.Name {
		return setup.Setup{}, "", fmt.Errorf("the running jail uses setup %q, but this launch selected %q", actual.Name, o.Setup.Name)
	}
	var network string
	switch actual.Confinement {
	case setup.ConfinementAppleContainer:
		// Apple Container has one network topology; launch validation refuses host mode.
		network = "bridge"
	case setup.ConfinementPodman:
		mode, ok := envLineLookup(envLines, paths.HostLoopbackEnvVar)
		if !ok {
			return setup.Setup{}, "", fmt.Errorf("the running podman jail has no frozen %s network marker", paths.HostLoopbackEnvVar)
		}
		switch mode {
		case paths.HostLoopbackShared:
			network = "host"
		case paths.HostLoopbackRequested, paths.HostLoopbackUnsupported, paths.HostLoopbackUnknown:
			network = "bridge"
		default:
			return setup.Setup{}, "", fmt.Errorf("the running podman jail has an unrecognized frozen network marker %q", mode)
		}
	default:
		return setup.Setup{}, "", fmt.Errorf("the running jail's setup %q is not a container setup", actual.Name)
	}
	requestedNetwork := appliedNetMode(rt, o.resolveNetMode(cfg), o.inContainer())
	if network != requestedNetwork {
		return setup.Setup{}, "", fmt.Errorf("the running jail uses %s networking, but this launch selected %s", network, requestedNetwork)
	}
	return actual, network, nil
}

func (o *Options) refuseAttachSetupTruth(rt, cname string, cause error) {
	out := o.pr(o.Stderr)
	out.printf("[bold red]Refusing to attach: %s.[/bold red]", richtext.Escape(cause.Error()))
	if _, custom := cause.(customSetupReentryError); custom {
		if alternative, backend, ok := attachBuiltinAlternative(rt); ok {
			out.printf("[dim]Stop the running jail with %s, then start a fresh launch with `--setup %s`. "+
				"This built-in alternative uses the actual %s backend; the per-launch selector leaves your saved setup unchanged.[/dim]",
				richtext.Escape(stopRemedy(rt, cname)), richtext.Escape(alternative.Name), richtext.Escape(backend))
			return
		}
	}
	out.printf("[dim]Stop the running jail with %s, then repeat this launch so it starts with the selected setup and network.[/dim]",
		richtext.Escape(stopRemedy(rt, cname)))
}

// inspectContainerEnv reads a running container's whole frozen environment via
// `<rt> inspect`, as JSON-framed entries. ok is false when the read could not be made or decoded
// (the runtime failed, or returned missing/null/malformed data), an explicit UNKNOWN: a caller that decides
// anything on the environment must never read that as an empty one (JL-P3). The attach path's
// single source for both the banner's baked version and the contract gate's tags (contracttags.go).
//
// APPLE CONTAINER'S INSPECT TAKES NO --format: it answers a JSON document, which
// internal/cli's ps and check already read that way. The podman template used to go to
// every runtime, so on Apple Container this read nothing, and the gate, which reads an
// empty listing as "cannot prove, treat as current", let an older jail there receive a
// scoped delivery its launchers never source. runtime.EnvFromContainerInspectJSON reads the
// measured payload (docs/plans/setup-support-gaps.md §5.1 row 5) into the same entries, and
// reports its own inability to read them.
func (o *Options) inspectContainerEnv(rt, cname string) ([]string, bool) {
	envLines, _, _, ok := o.inspectContainerEnvAndMounts(rt, cname)
	return envLines, ok
}

func (o *Options) inspectContainerEnvAndMounts(rt, cname string) (envLines []string, mountsJSON string, mountsKnown, envKnown bool) {
	if rt == "podman" && !o.inJail() && !o.IsMacOS { // parity: HonoredBy — podman.socket fast path for read-only inspect; other runtimes fall through to CLI inspect
		if sock := o.podmanSocketClient(); sock != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			ins, err := sock.InspectContainer(ctx, cname)
			cancel()
			if err == nil && ins.Exists {
				return ins.EnvLines, ins.MountsJSON, ins.MountsKnown, ins.EnvKnown
			}
		}
	}
	if o.Exec == nil {
		return nil, "", false, false
	}
	if rt == "container" { // parity: Honored — AC's inspect answers JSON and takes no --format; the same env entries come back
		res := o.Exec([]string{"container", "inspect", cname}, "", nil, 3*time.Second)
		if !res.Ran || res.RC != 0 {
			return nil, "", false, false
		}
		lines, ok := runtime.EnvFromContainerInspectJSON(res.Stdout)
		return lines, "", false, ok
	}
	// Frame BOTH fields as JSON. A value may contain newlines and arbitrary
	// marker-looking text; neither may become a new entry or a mounts response.
	format := `{"env":{{json .Config.Env}}}`
	if !o.inJail() && !o.IsMacOS && rt == "podman" {
		format = `{"env":{{json .Config.Env}},"mounts":{{json .Mounts}}}`
	}
	res := o.Exec([]string{rt, "inspect", "--format", format, cname}, "", nil, 3*time.Second)
	if !res.Ran || res.RC != 0 {
		return nil, "", false, false
	}
	var inspected struct {
		Env    json.RawMessage `json:"env"`
		Mounts json.RawMessage `json:"mounts"`
	}
	if err := json.Unmarshal([]byte(res.Stdout), &inspected); err != nil {
		return nil, "", false, false
	}
	envLines, envKnown = runtime.InspectEnvironmentFromJSON(inspected.Env)
	var mounts []json.RawMessage
	if err := json.Unmarshal(inspected.Mounts, &mounts); err == nil && mounts != nil {
		mountsJSON, mountsKnown = string(inspected.Mounts), true
	}
	return envLines, mountsJSON, mountsKnown, envKnown
}

// resPartsFor reconstructs the banner's resource-limit parts (memory/cpus/pids)
// from the resources config, matching the res_parts built
// during argv assembly. Podman path: pids defaults to 32768. Apple Container's
// half-host defaults are the run-slice's concern; here only explicit config is
// surfaced (the native run path is podman/Linux).
func resPartsFor(cfg *jsonx.OrderedMap, rt string) []string {
	var parts []string
	rm := config.Resources(cfg)
	get := func(k string) (any, bool) {
		if rm == nil {
			return nil, false
		}
		return rm.Get(k)
	}
	if mem, ok := get("memory"); ok {
		if s, ok := mem.(string); ok && s != "" {
			parts = append(parts, "memory="+s)
		}
	}
	if cpus, ok := get("cpus"); ok && cpus != nil {
		parts = append(parts, "cpus="+pyStrCoerce(cpus))
	}
	if rt != "container" {
		pids := "32768"
		if p, ok := get("pids_limit"); ok && p != nil {
			pids = pyStrCoerce(p)
		}
		parts = append(parts, "pids="+pids)
	}
	return parts
}

// packSurfacePaths is every destination the loaded packs compose, for the two-writers refusal.
//
// A pack whose surfaces do not resolve contributes NOTHING rather than failing the launch: its own
// problems are reported on their own path, and a pack that cannot say what it composes cannot be
// shown to collide with anything. Erring the other way would turn an unrelated pack defect into a
// host_files error.
func packSurfacePaths(packs []*packload.Pack) []string {
	var out []string
	for _, p := range packs {
		if p == nil {
			continue
		}
		surfaces, probs := p.Surfaces()
		if len(probs) > 0 {
			continue
		}
		for _, sf := range surfaces {
			out = append(out, sf.Path)
		}
	}
	return out
}

// freshLaunchSpawned handles the keeper's frameSpawned event on the launcher side: it ends the
// await-spawn span, holds slow-span terminal notices while boot is relayed (without emitting a
// duplicate jail_main.spawned mark alongside the keeper's), and records the launch outcome.
func (o *Options) freshLaunchSpawned(endAwait func()) {
	if endAwait != nil {
		endAwait()
	}
	if o.holdSlowSpanNotice != nil {
		o.holdSlowSpanNotice()
	}
	// The launch's fate is known: its runtime is spawned (launchrecord.go).
	o.recordLaunchOutcome(launchStarted, -1)
}

func (o *Options) refreshHostSharedPrograms(packs []*packload.Pack) {
	if o.RefreshHostSharedPrograms == nil || o.DryRun || o.Sealed || o.CapturesDir() == "" {
		return
	}
	o.RefreshHostSharedPrograms(packs, o.forkDelivered, o.launchStderr())
}
