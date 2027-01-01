package run

// liveapply.go is `yolo config apply` and the attach-time gate
// (docs/reference/live-config-apply.md "The command", "Outcomes, and what each party sees", "Failure, concurrency and recovery"): the launch's own config-change gate taken to a
// running jail, then each approved change the jail can take applied in place, and every other
// one reported with the step that will apply it.
//
// THE ORDER IS THE SEMANTICS (LA-P2, LA-D12): the approval is recorded first, by the launch's
// gate (runConfigGate, the body of checkConfigChanges); then each live-apply step runs on its
// own, with its own deadline, and a step that fails leaves the trust captured and the change
// pending. Nothing is rolled back across steps.
//
// SEAMS. The live-apply steps reach the broker's scope files (brokerscope) and the mount
// injector (ctxinjectdrive.go, ctxmountrecord.go) through the package-level variables below, so
// a test can drive every outcome without a running jail or a broker.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerlock"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jailhistory"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/richtext"
	"github.com/mschulkind-oss/yolo-jail/internal/runtime"
	"github.com/mschulkind-oss/yolo-jail/internal/setup"
	"github.com/mschulkind-oss/yolo-jail/internal/termsafe"
)

// liveScopeFile is one live broker's scope file of this jail: lane B's brokerscope.LiveFile,
// with its LiveScope capability (LA-D11) lifted out.
type liveScopeFile struct {
	Path      string
	File      brokerscope.File
	LiveScope bool
}

// liveCtxMount is one config mount the host's record says the jail has.
type liveCtxMount = ctxMountEntry

// ctxMountsTokenEnvName is the jail-env variable carrying the token its mount record is
// written with.
const ctxMountsTokenEnvName = ctxMountsTokenEnv

var (
	liveScopeFilesSeam = func(ctx context.Context, source, container, workspace string) ([]liveScopeFile, error) {
		files, err := brokerscope.LiveApplyFilesContext(ctx, source, container, workspace)
		out := make([]liveScopeFile, 0, len(files))
		for _, f := range files {
			out = append(out, liveScopeFile{Path: f.Path, File: f.File, LiveScope: f.File.LiveScope})
		}
		return out, err
	}
	replaceScopeAccessSeam = brokerscope.ReplaceAccessScopeContext
	// replaceScopeAccessRootsSeam is the /2 write of repositories, defaults, grants and approved
	// remotes in one source transaction (c5), used only when defaults must change.
	replaceScopeAccessRootsSeam   = brokerscope.ReplaceAccessScopeRootsContext
	invalidateCtxMountRecordSeam  = invalidateCtxMountRecord
	ctxMountsLiveSeam             = (*Options).ctxMountsLive
	ctxMountRecordInvalidatedSeam = ctxMountRecordInvalidated
	readCtxMountRecordSeam        = readCtxMountRecord
	// The token is validated against the inspected jail env before mount planning. After the
	// record is tombstoned, restore only that token and only while the tombstone is still there.
	writeCtxMountRecordSeam = func(cname, token string, entries []liveCtxMount) error {
		return updateCtxMountRecord(cname, token, entries)
	}
	diffCtxMountsSeam  = diffCtxMounts
	injectCtxMountSeam = (*Options).injectCtxMount
	removeCtxMountSeam = (*Options).removeCtxMount
)

// applyStepDeadline and applyBudget are §8's defaults: each live step gets 10 s, and the
// whole apply 60 s after the y. A step past either is at next restart, with the reason.
var (
	applyStepDeadline = 10 * time.Second
	applyBudget       = 60 * time.Second
)

// configApplyUsage is `yolo config apply --help`.
const configApplyUsage = `Usage: yolo config apply [--record-only] [--accept-config-changes]

Approve this workspace's config changes on the host, and apply to its running jail
what the jail can take without a restart. It asks the question a fresh launch asks
(the same diff, the same repository scope block, the same y/N, the same approval
record), then says, per change, whether it was applied now, reaches your next yolo
session, or waits for the next restart (yolo stop, then yolo). It never restarts
the jail. With no jail running it records the approval, and the next yolo launches
with the changes. HOST ONLY: in a jail it refuses.

Flags:
  --record-only            Approve and record; touch no running jail.
  --accept-config-changes  Approve without a terminal, as on a launch.
  --help, -h               Show this help.

Exit: 0 nothing pending, 3 approved with a restart still owed, 1 declined,
refused or failed before the approval was recorded, 2 misuse.`

// ConfigApply is `yolo config apply`, registered in internal/cli's config verbs. args is
// everything after `apply`; color is the config command's one color decision.
func ConfigApply(args []string, stdout, stderr io.Writer, color bool) int {
	recordOnly, accept := false, false
	for _, a := range args {
		switch a {
		case "--help", "-h", "help":
			_, _ = io.WriteString(stdout, configApplyUsage+"\n")
			return 0
		case "--record-only":
			recordOnly = true
		case config.AcceptConfigChangesFlag:
			accept = true
		default:
			fmt.Fprintf(stderr, "yolo config apply: unknown argument %q\n\n%s\n", a, configApplyUsage)
			return 2
		}
	}
	opts := NewDefaultOptions()
	opts.Color = color
	opts.Stdout, opts.Stderr = stdout, stderr
	opts.AcceptConfigChanges = accept
	fillDefaults(&opts)
	return opts.configApply(recordOnly)
}

// applyMode is how much of the sequence an apply may run.
type applyMode struct {
	// running: this workspace's jail is known to be running (or, on macos-user, sessions
	// may be). false with recordOnly "" is "known not running".
	running bool
	// recordOnly, when set, is why nothing is applied: --record-only, or a runtime that
	// could not be asked. The approval is still recorded.
	recordOnly string
	// unknown: the runtime could not say whether the jail runs, so nothing is folded.
	unknown bool
	// attach: an attach's gate, whose N starts the session anyway (LA-D14).
	attach bool
}

// configApply is the command's sequence (design §3.2): refuse in a jail, load and validate the
// config, resolve the runtime, hold the launch lock for the whole run, probe the jail
// tri-state, then the gate and the apply.
func (o *Options) configApply(recordOnly bool) int {
	// THE JAIL'S OWN WORKSPACE IS REFUSED, not every in-jail run (LA-D17): approving this jail's
	// config from inside it is the side being approved approving itself (OQ-S2). A workspace a
	// launch inside the jail opens is a nested jail, whose launch already runs its gate in here,
	// so its apply is no wider than that launch.
	if o.inJail() && config.IsJailOwnWorkspace(o.Workspace) {
		out := o.pr(o.Stderr)
		out.print("[bold red]yolo config apply runs on the host, not in this jail: recording an approval " +
			"must not be reachable from the side being approved.[/bold red]")
		out.print("[dim]Ask the user to run `yolo config apply` on the host, in this workspace. " +
			"It shows them the change and applies what the running jail can take.[/dim]")
		return 1
	}
	cfg, ok := o.loadAndValidateConfig()
	if !ok {
		return 1
	}
	if o.Setup.Name == "" {
		if _, refused := o.resolveSetup(cfg); refused {
			return 1
		}
	}
	rt := o.Setup.Backend()
	if rt == "" && o.Setup.Confinement == setup.ConfinementHost && o.Setup.RunAs == setup.RunAsYoloAccount {
		rt = "macos-user"
	}
	cname := o.jailName()
	// THE PROMPT IS UNLOCKED (LA-D3): the probe, the preview and the y/N run without the launch
	// lock. liveApply takes it once the answer is a y, and re-probes under it.
	mode := applyMode{running: true}
	var envLines []string
	if recordOnly {
		mode.recordOnly = "recorded only (--record-only)"
	}
	switch rt {
	case "podman":
		if _, ok := o.LookPath(rt); !ok {
			if _, ok := o.validateExplicitRuntime(rt, "setup "+o.Setup.Name); !ok {
				return 1
			}
		}
		if running, inspectedEnv, answered := o.inspectPodmanForApply(cname); answered {
			if running {
				envLines = inspectedEnv
			} else {
				mode.running = false
				o.prOut(o.Stdout).print("[cyan]No jail is running for this workspace: recording the approval " +
					"only, and the next `yolo` here launches with these changes.[/cyan]")
			}
		} else {
			if _, ok := o.validateExplicitRuntime(rt, "setup "+o.Setup.Name); !ok {
				return 1
			}
			cid, known, failure := o.probeJailForApply(cname, rt)
			switch {
			case !known:
				mode.running, mode.unknown = false, true
				mode.recordOnly = "could not ask " + rt + " whether this jail is running"
				out := o.pr(o.Stderr)
				out.printf("[yellow]Could not ask %s whether this workspace's jail (%s) is running: %s[/yellow]",
					rt, cname, richtext.Escape(termsafe.Visible(failure)))
				out.printf("[dim]Recording the approval only. Run `%s` to see why, then run "+
					"`yolo config apply` again to apply what the jail can take.[/dim]", runningListCommand(rt))
			case cid == "":
				mode.running = false
				o.prOut(o.Stdout).print("[cyan]No jail is running for this workspace: recording the approval " +
					"only, and the next `yolo` here launches with these changes.[/cyan]")
			default:
				envLines, _ = o.inspectContainerEnv(rt, cname)
			}
		}
	case "macos-user": // parity: HonoredBy — macos-user has no container to probe; its live sessions are found by their broker files
	default:
		if _, ok := o.validateExplicitRuntime(rt, "setup "+o.Setup.Name); !ok {
			return 1
		}
		cid, known, failure := o.probeJailForApply(cname, rt)
		switch {
		case !known:
			mode.running, mode.unknown = false, true
			mode.recordOnly = "could not ask " + rt + " whether this jail is running"
			out := o.pr(o.Stderr)
			out.printf("[yellow]Could not ask %s whether this workspace's jail (%s) is running: %s[/yellow]",
				rt, cname, richtext.Escape(termsafe.Visible(failure)))
			out.printf("[dim]Recording the approval only. Run `%s` to see why, then run "+
				"`yolo config apply` again to apply what the jail can take.[/dim]", runningListCommand(rt))
		case cid == "":
			mode.running = false
			o.prOut(o.Stdout).print("[cyan]No jail is running for this workspace: recording the approval " +
				"only, and the next `yolo` here launches with these changes.[/cyan]")
		default:
			envLines, _ = o.inspectContainerEnv(rt, cname)
		}
	}
	return o.liveApply(cfg, rt, cname, envLines, mode)
}

func isPodmanNoSuchContainer(stderr string) bool {
	s := strings.ToLower(stderr)
	return strings.Contains(s, "no such object") || strings.Contains(s, "no such container")
}

// inspectPodmanForApply collapses `podman info` + `podman ps` + `podman inspect` into a single
// `podman inspect` call (or a single libpod socket inspect when podman.socket is available).
// answered=false falls back to the explicit runtime/probe path so error formatting and older
// test fixtures stay unchanged.
func (o *Options) inspectPodmanForApply(cname string) (running bool, envLines []string, answered bool) {
	if sock := o.podmanSocketClient(); sock != nil {
		ctx, cancel := context.WithTimeout(context.Background(), attachProbeTimeout)
		ins, err := sock.InspectContainer(ctx, cname)
		cancel()
		if err == nil {
			if !ins.Exists {
				return false, nil, true
			}
			return ins.Running, ins.EnvLines, true
		}
	}
	if o.Exec == nil {
		return false, nil, false
	}
	res := o.Exec([]string{"podman", "inspect", "--format", `{"running":{{json .State.Running}},"env":{{json .Config.Env}},"mounts":{{json .Mounts}}}`, cname}, "", nil, attachProbeTimeout)
	if res.Ran && res.RC == 0 {
		var inspected struct {
			Running *bool           `json:"running"`
			Env     json.RawMessage `json:"env"`
		}
		if err := json.Unmarshal([]byte(res.Stdout), &inspected); err == nil && inspected.Running != nil {
			envLines, _ = runtime.InspectEnvironmentFromJSON(inspected.Env)
			return *inspected.Running, envLines, true
		}
		return false, nil, false
	}
	if res.Ran && res.RC != 0 && isPodmanNoSuchContainer(res.Stderr) {
		return false, nil, true
	}
	return false, nil, false
}

// probeJailForApply is the launch's tri-state probe (probeRunningContainer), with the
// runtime's own words kept for the "could not ask" line.
func (o *Options) probeJailForApply(cname, rt string) (cid string, known bool, failure string) {
	var last ExecResult
	var lastArgv []string
	exec := o.Exec
	o.Exec = func(argv []string, dir string, env []string, timeout time.Duration) ExecResult {
		r := exec(argv, dir, env, timeout)
		last, lastArgv = r, argv
		return r
	}
	cid, known = o.probeRunningContainer(cname, rt, attachProbeTimeout)
	o.Exec = exec
	if !known {
		failure = runtimeProbeFailure(strings.Join(lastArgv, " "), last)
	}
	return cid, known, failure
}

// applyRun is one apply's inputs, kept from the plan to the steps.
type applyRun struct {
	// scopeWritten is set once any scope file replacement succeeded (even if a later one failed):
	// only then is the running jail's computed briefing stale.
	scopeWritten     bool
	cfg              *jsonx.OrderedMap
	rt               string
	cname            string
	envLines         []string
	mode             applyMode
	current          *jsonx.OrderedMap
	have             []liveCtxMount
	verifiedReadSnap string
}

// liveApply is §3.2's steps 3 to 8, which an interactive attach runs too: the plan, the
// launch's gate with the plan printed above its question, the record (the gate's), each live
// step, the fold into the effective-config record, the result, and the exit.
// liveApply is the apply's exit code; liveApplyExecution also reports a failed briefing refresh.
func (o *Options) liveApply(cfg *jsonx.OrderedMap, rt, cname string, envLines []string, mode applyMode) int {
	rc, _, _ := o.liveApplyExecution(cfg, rt, cname, envLines, mode)
	return rc
}

func (o *Options) liveApplyExecution(cfg *jsonx.OrderedMap, rt, cname string, envLines []string, mode applyMode) (int, bool, error) {
	run := &applyRun{cfg: cfg, rt: rt, cname: cname, envLines: envLines, mode: mode}
	var plan []applyChange
	moved := false
	hooks := &gateHooks{attach: mode.attach, apply: !mode.attach, plan: func(read *config.WorkspaceRead, scope *config.ScopeCheck) []string {
		// THE PLAN IS OF THE CONFIG THE GATE APPROVES (B1). cfg was loaded before the gate read
		// the workspace again, and an agent can rewrite the file between the two: every step
		// below is derived from cfg, so it runs only when the gate's read composes to cfg.
		if !o.gateReadIsLoaded(cfg, read) {
			moved = true
			return nil
		}
		run.verifiedReadSnap, _ = jsonx.DumpsSnapshot(read.Config)
		run.current = read.Config
		plan = o.applyPlan(run, scope)
		if len(plan) == 0 {
			return nil
		}
		return append([]string{"[bold]If you answer y, each change:[/bold]"}, o.applyBlock(plan, rt)...)
	}}
	// THE PROMPT IS UNLOCKED (LA-D3, LA-D9). An attach arrives holding the launch lock from its
	// caller: it gives the lock up for the question and takes it back below, whatever the answer.
	// A configApply holds none until a y.
	var attachHeld promptHeld
	if mode.attach {
		attachHeld = o.releaseLocksForPrompt()
	}
	gateOK := o.runConfigGate(cfg, rt, hooks)
	if mode.attach {
		o.reholdLocksAfterPrompt(cname, attachHeld)
	}
	if !gateOK {
		if mode.attach {
			return 0, false, nil
		}
		return 1, false, nil
	}
	// The gate passed: its in-memory Git scope approval is what resolveApprovedSkillImports and the
	// import authority read (skillImportAuthority). An attach sets it only when its own gate approved
	// a skill_imports change, so an attach that approves no import never refreshes one (see the field).
	o.skillImportGatePassed = !mode.attach || planChangesKey(plan, "skill_imports")
	if (len(plan) > 0 || moved) && !mode.unknown && mode.recordOnly == "" {
		// THE LOCK, after the answer (LA-D3, LA-D9): the post-approval probe and the TOCTOU re-check
		// run under it, and so do the live steps and the fold. The approved plan is not built again.
		// An attach keeps the hold its caller releases; a configApply takes it here and releases it on
		// return. This holds whether the initial probe saw a running jail or none: a jail may have
		// started while the question was up, and only the probe under the lock can see it (a decline,
		// --record-only and an initial "could not ask" never get here).
		if !mode.attach {
			o.holdLaunchLock(cname)
			defer o.releaseLaunchLock()
		}
		o.launchLock.SetPhase("applying config changes")
		var stop applyStop
		plan, stop = o.liveReady(run, cfg, plan)
		switch stop {
		case applyStopMoved:
			moved = true
		case applyStopNotRunning, applyStopUnknown, applyStopStarted:
			if mode.attach {
				return 0, false, nil
			}
			return 3, false, nil
		}
	}
	if moved {
		out := o.pr(o.Stderr)
		out.print("[bold red]Nothing was applied: the workspace config changed while yolo was reading it.[/bold red]")
		if mode.attach {
			out.print("[dim]This session starts with the jail as it is. Run `yolo config apply` again " +
				"on the host to apply the config as it is now.[/dim]")
			return 0, false, nil
		}
		out.print("[dim]Run `yolo config apply` again to see and apply the config as it is now.[/dim]")
		return 1, false, nil
	}
	if len(plan) == 0 {
		if !mode.attach {
			o.prOut(o.Stdout).print("[green]Nothing to apply: the jail already has this workspace's config.[/green]")
			o.noteBrokersStartedByAnOlderYolo(o.prOut(o.Stdout), rt, cname, envLines)
			if o.Workspace != "" {
				jailhistory.AppendBestEffort(o.Workspace, jailhistory.Event{
					Launch: o.launchID(),
					By:     jailhistory.SideHost,
					Kind:   jailhistory.KindConfigNothingToApply,
				})
			}
		}
		return 0, false, nil
	}
	result := o.runApplySteps(run, plan)
	// A scope written by this apply changes what the running jail's computed briefings read, so
	// they recompose now, under the launch lock this function holds (the source locks were released
	// by the steps above). Producer or snapshot failure publishes nothing and fails the apply.
	var briefingRefreshed bool
	var briefingErr error
	if briefingRefreshDue(run) {
		briefingRefreshed, briefingErr = refreshBriefingsAfterScopeApplySeam(o, run)
	}
	if o.Workspace != "" {
		var live, pending []string
		for _, c := range result {
			if c.outcome.pending() {
				pending = append(pending, c.label)
			} else {
				live = append(live, c.label)
			}
		}
		next := ""
		if len(pending) > 0 {
			next = "run `yolo stop`, then `yolo` to apply pending changes"
		}
		jailhistory.AppendBestEffort(o.Workspace, jailhistory.Event{
			Launch:         o.launchID(),
			By:             jailhistory.SideHost,
			Kind:           jailhistory.KindConfigApplied,
			Live:           live,
			PendingRestart: pending,
			Next:           next,
		})
	}
	// THE RESULT IS `yolo config apply`'s PAYLOAD, so that verb prints it on stdout (prOut); an
	// attach runs this sequence inside a launch, whose stdout is the session's, so there it is a
	// launch line on stderr like every other (launchlog.go).
	out := o.prOut(o.Stdout)
	if mode.attach {
		out = o.pr(o.Stderr)
	}
	out.print("[bold]Config apply result:[/bold]")
	for _, line := range o.applyBlock(result, rt) {
		out.print(line)
	}
	// A change applied now is enforced by the same brokers, so it is as exposed to their yolo. An
	// attach says its own skew line already (warnIfJailIsOlderThanTheLauncher).
	if !mode.attach {
		o.noteBrokersStartedByAnOlderYolo(out, rt, cname, envLines)
	}
	rc := 0
	restartOwed := false
	for _, c := range result {
		restartOwed = restartOwed || c.outcome == outcomeNextRestart || c.outcome == outcomeOlderAskPending
		if c.outcome.pending() {
			rc = 3
		}
	}
	if briefingErr != nil {
		o.pr(o.Stderr).printf("[bold red]%s[/bold red]", richtext.Escape(briefingErr.Error()))
		rc = 1
	}
	if restartOwed && mode.running && !mode.unknown {
		out.print("[dim]A restart ends every session of this jail, so yolo never does it for you: when " +
			"they are done, run `yolo stop`, then `yolo`. Pending changes are not all live; the next " +
			"launch rechecks the config and approvals and may ask again.[/dim]")
	}
	return rc, briefingRefreshed, briefingErr
}

// applyPlan gathers the plan's inputs (applyPlanInput) and builds it. scope is the gate's own
// scope check; nothing here writes.
func (o *Options) applyPlan(run *applyRun, scope *config.ScopeCheck) []applyChange {
	current := run.current
	if current == nil {
		current = jsonx.NewOrderedMap()
		run.current = current
	}
	boot, bootOK, _ := config.ReadWorkspaceBootBaseline(o.Workspace, o.setupName())
	in := applyPlanInput{rt: run.rt, running: run.mode.running || run.mode.unknown, boot: boot,
		bootOK: bootOK, current: current, mountRefusal: liveMountRefusal,
		sessionInputs: jailTakesSessionInputs(run.envLines), brokerAsks: jailHasLiveBrokerAsks(run.envLines)}
	if run.rt == "podman" && run.mode.running && !run.mode.unknown { // parity: Warned — only podman has an update verb; elsewhere the resources line says why it waits
		in.resourcesLive, in.resourcesReason = o.resourcesLiveFor(run.rt)
		in.resourceLimits = appliedResourceLimits(run.rt, config.Resources(run.cfg), o.appleContainerDefaultMemory)
		o.forwardsInputs(&in, run)
		o.liveBrokerInputs(&in, run)
	}
	if run.rt == "podman" && run.mode.running { // parity: Warned — only Podman supports live mounts; other backends report why they wait
		in.mountRecordInvalidated = ctxMountRecordInvalidatedSeam(run.cname, run.envLines)
	}
	if run.rt == "podman" && run.mode.running { // parity: Warned — live mounts are podman only; elsewhere the mounts line says why it waits
		in.mountsLive, in.mountsReason = ctxMountsLiveSeam(o, run.rt, run.cname, run.envLines)
		if have, ok := readCtxMountRecordSeam(run.cname, run.envLines); ok {
			run.have = have
			in.mountRecordOK = true
			in.mountAdds, in.mountRemoves = diffCtxMountsSeam(have, o.configCtxMounts(run.rt, run.cfg, nil))
		}
	}
	// NO RECORD, READ-WRITE MOUNTS: those come from the user scope, which the workspace config
	// and its record never carry, so nothing else can say whether they moved (M3).
	if run.mode.running && !run.mode.unknown && !in.mountRecordOK {
		in.userMountsUnknown = userScopeMountsUnknown(run.rt, o.configCtxMounts(run.rt, run.cfg, nil))
	}
	if scope != nil {
		changedLabels := map[string]bool{}
		if r, err := config.ScopeChanges(o.Workspace, scope); err == nil {
			for _, l := range r.ScopeLabels {
				changedLabels[l] = true
			}
		}
		discoveryCtx, cancelDiscovery := context.WithTimeout(context.Background(), applyStepDeadline)
		defer cancelDiscovery()
		for _, s := range scope.ExecutableSources() {
			d := scopeDelta{label: s.Label, source: s.Source, desired: s.Repos(),
				desiredDefaults: composeDefaultReadOnlyRoots(callBrokerDeclaration(run.cfg, s.Label), s.Repos(), scope.ApprovedDefaultRootDetails()[s.Label]),
				desiredGrants:   s.Grants, recordChanged: changedLabels[s.Label], nonRepo: s.ScopeKind != ""}
			if run.mode.running && run.rt != "container" { // parity: Warned — Apple Container starts no broker; the scope line says so
				files, discoveryErr := liveScopeFilesSeam(discoveryCtx, s.Source, run.cname, o.Workspace)
				d.files = files
				if discoveryErr != nil {
					d.discoveryErr = discoveryErr.Error()
					d.files = nil
				}
			}
			in.scopes = append(in.scopes, d)
		}
		in.grants = o.grantDeltas(discoveryCtx, run, scope)
	}
	plan := o.blockOlderAskApply(run, o.blockIncompleteSnapshotApply(run, scope, buildApplyPlan(in)))
	for _, source := range scope.MetadataOnlySources() {
		plan = append(plan, applyChange{kind: changeKey, sign: "+", label: source.Label + " scoped write policy", scope: scopeDelta{source: source.Source},
			outcome: outcomeApprovalMetadata, reason: "native dispatch must be connected before these writes can execute; no latent write was applied"})
	}
	if run.mode.recordOnly != "" {
		for i := range plan {
			if plan[i].outcome == outcomeAppliedNow {
				plan[i].outcome, plan[i].reason = outcomeNextRestart, run.mode.recordOnly
			}
		}
	}
	return plan
}

// gateReadIsLoaded reports whether the gate's read of the workspace config, composed as a launch
// composes it, is cfg, the config this apply loaded and validated before the gate read again.
// Anything it cannot prove is false.
func (o *Options) gateReadIsLoaded(cfg *jsonx.OrderedMap, read *config.WorkspaceRead) bool {
	if cfg == nil || read == nil {
		return false
	}
	composed, err := config.ComposeWithWorkspaceReadAndTrial(o.Workspace, read.Config, o.TrialLayer)
	if err != nil {
		return false
	}
	a, err1 := jsonx.DumpsSnapshot(config.AfterBrokerSwitchCarry(o.Workspace, cfg))
	b, err2 := jsonx.DumpsSnapshot(composed)
	return err1 == nil && err2 == nil && a == b
}

// applyBlock renders the outcome block: one line per change, colored by outcome, each with
// the launch disclosure it carries.
func (o *Options) applyBlock(plan []applyChange, rt string) []string {
	var lines []string
	for _, c := range plan {
		color := "yellow"
		switch c.outcome {
		case outcomeAppliedNow:
			color = "green"
		case outcomeNextSession:
			color = "cyan"
		}
		lines = append(lines, "  ["+color+"]"+richtext.Escape(termsafe.Visible(c.line()))+"[/"+color+"]")
		if c.disclosure && c.kind == changeMountAdd {
			lines = append(lines, "    "+rwMountDisclosure(c.mountAdd, o.rootfulPodmanHost(rt)))
		}
	}
	return lines
}

// runApplySteps runs each applied-now change's step in plan order, under its deadline and the
// apply's budget, and folds each key whose every change took effect. It returns the plan with
// each change's outcome as it ended.
func (o *Options) runApplySteps(run *applyRun, plan []applyChange) []applyChange {
	res := append([]applyChange(nil), plan...)
	budgetEnd := time.Now().Add(applyBudget)
	stopped := false
	mountRecordUnavailable := false
	token := envLineValue(run.envLines, ctxMountsTokenEnvName)
	have := append([]liveCtxMount(nil), run.have...)
	brokerFailed := map[string]string{}
	for i := range res {
		c := &res[i]
		if c.outcome == outcomeApprovalMetadata && !config.PolicyModelApproved(o.Workspace, c.scope.source) {
			c.approvalUnmarked = true
			c.reason = "approval metadata was not upgraded: the legacy source remains unmarked; an explicit config-change approval is required before publishing its latent writes"
		}
		if c.outcome != outcomeAppliedNow || c.kind == changeKey {
			continue
		}
		if why, failed := brokerFailed[c.broker]; failed && c.kind == changeBrokerRide {
			c.outcome, c.reason = outcomeNextRestart, why
			continue
		}
		if stopped {
			c.outcome, c.reason = outcomeNextLaunch, "jail stopped; applies at next launch"
			continue
		}
		if mountRecordUnavailable && (c.kind == changeMountAdd || c.kind == changeMountRemove) {
			c.outcome, c.reason = outcomeNextRestart, "the host's mount record is unavailable; further mount changes wait for restart"
			continue
		}
		left := time.Until(budgetEnd)
		if left <= 0 {
			c.outcome, c.reason = outcomeNextRestart, fmt.Sprintf("the apply's %s budget ran out", applyBudget)
			continue
		}
		if c.kind == changeMountAdd || c.kind == changeMountRemove {
			// Make the host's record non-authoritative before a mutation. If the injector or the
			// following record write fails, a later apply cannot trust the previous mount set.
			if err := invalidateCtxMountRecordSeam(run.cname); err != nil {
				c.outcome, c.reason = outcomeNextRestart,
					"could not invalidate the live-mount record before changing mounts: "+err.Error()
				mountRecordUnavailable = true
				continue
			}
			mountRecordUnavailable = true
		}
		// THE DEADLINE GOES DOWN TO EVERY CALL THE STEP MAKES, rather than a wait abandoning a
		// step that keeps running: one cut off that way could mount after the record below was
		// written without it.
		limit := min(applyStepDeadline, left)
		err := o.applyStep(run, c, time.Now().Add(limit))
		if err != nil {
			var refusal *olderAskRefusal
			if errors.As(err, &refusal) {
				c.outcome, c.reason = outcomeOlderAskPending, err.Error()
				continue
			}
			var broker *brokerStepError
			if errors.As(err, &broker) {
				brokerFailed[c.broker] = "its broker did not start"
				if c.kind == changeBrokerOff {
					brokerFailed[c.broker] = "its broker did not stop"
				}
				if broker.unconfirmed {
					c.reason = err.Error()
					o.recordUnconfirmedCleanup(c, broker)
					o.pr(o.Stderr).printf("[bold red]Host service %s may still be running in this jail: yolo could not confirm that it stopped. Run `yolo config apply` again to clean it up, or `yolo stop`, then `yolo`.[/bold red]",
						richtext.Escape(termsafe.Visible(c.broker)))
					continue
				}
			}
			if run.rt != "macos-user" { // parity: HonoredBy — macos-user's steps are scope files, not a container that can stop
				if cid, known := o.probeRunningContainer(run.cname, run.rt, attachProbeTimeout); known && cid == "" {
					stopped = true
					c.outcome, c.reason = outcomeNextLaunch, "jail stopped; applies at next launch"
					continue
				}
			}
			c.outcome, c.reason = outcomeNextRestart, err.Error()
			continue
		}
		switch c.kind {
		case changeMountAdd:
			have = append(have, liveCtxMount{Source: c.mountAdd.source, Dest: c.mountAdd.dest, RW: c.mountAdd.rw})
			if !o.noteMountRecord(run, token, have, c) {
				mountRecordUnavailable = true
			} else {
				mountRecordUnavailable = false
			}
		case changeMountRemove:
			kept := have[:0:0]
			for _, h := range have {
				if h != c.mountRemove {
					kept = append(kept, h)
				}
			}
			have = kept
			if !o.noteMountRecord(run, token, have, c) {
				mountRecordUnavailable = true
			} else {
				mountRecordUnavailable = false
			}
		}
	}
	o.resolveApprovedSkillImports(run, res, budgetEnd)
	folded := o.foldApplied(run, res)
	o.updateMechanicsAfterApply(run, res, folded)
	return res
}

// planChangesKey reports whether plan carries a change to the config key key.
func planChangesKey(plan []applyChange, key string) bool {
	for _, c := range plan {
		if c.kind == changeKey && c.key == key {
			return true
		}
	}
	return false
}

// resolveApprovedSkillImports resolves the imports an approved `skill_imports` change names, as a
// fresh launch does, before the key folds (ZRL-D12). It runs for a config apply, and for an attach
// whose own gate approved such a change (liveApply sets skillImportGatePassed only then). It is
// bounded by the step deadline or the apply's budget, whichever is sooner. A failed import is named
// and withheld by resolveFreshSkillImportsWithin and never stops the fold.
func (o *Options) resolveApprovedSkillImports(run *applyRun, res []applyChange, budgetEnd time.Time) {
	if run.cfg == nil || !o.skillImportGatePassed {
		return
	}
	approved := false
	for _, c := range res {
		if c.kind == changeKey && c.key == "skill_imports" && (c.outcome == outcomeAppliedNow || c.outcome == outcomeNextSession) {
			approved = true
			break
		}
	}
	if !approved {
		return
	}
	limit := min(applyStepDeadline, time.Until(budgetEnd))
	ctx, cancel := context.WithTimeout(context.Background(), max(limit, 0))
	defer cancel()
	o.resolveFreshSkillImportsWithin(ctx, run.cfg)
	// Live apply projects no imports after this point: its pass must not outlive the step.
	o.skillImportPass = nil
}

// noteMountRecord rewrites the host's record of the jail's mounts after one step. If that
// write fails, the injected mount still exists, but its state is unknown to the next apply: the
// stale record is invalidated, this change stays pending, and no later mount step runs.
func (o *Options) noteMountRecord(run *applyRun, token string, have []liveCtxMount, c *applyChange) bool {
	if err := writeCtxMountRecordSeam(run.cname, token, have); err == nil {
		return true
	} else {
		invalidateErr := invalidateCtxMountRecordSeam(run.cname)
		c.outcome = outcomeNextRestart
		c.reason = "the mount succeeded, but its host record could not be updated: " + err.Error()
		if invalidateErr != nil {
			c.reason += "; the stale record could not be invalidated: " + invalidateErr.Error()
		}
		return false
	}
}

func contextForDeadline(deadline time.Time) (context.Context, context.CancelFunc) {
	if deadline.IsZero() {
		return context.WithCancel(context.Background())
	}
	return context.WithDeadline(context.Background(), deadline)
}

// applyStep is one change's live-apply step, every call it makes ending by deadline. A scope step
// rewrites local files only, which no deadline interrupts.
func (o *Options) applyStep(run *applyRun, c *applyChange, deadline time.Time) error {
	switch c.kind {
	case changeMountAdd:
		return injectCtxMountSeam(o, run.rt, run.cname, c.mountAdd, deadline)
	case changeMountRemove:
		return removeCtxMountSeam(o, run.rt, run.cname, c.mountRemove, deadline)
	case changeScope:
		// THE SCOPE THE GATE APPROVED, its in-memory result (WW-P2), never a re-read.
		approved, ok := o.approvedScopes[c.scope.label]
		if !ok {
			return errors.New("no repository scope was approved for " + c.scope.label + " in this apply")
		}
		repos := make([]string, len(approved))
		for i, r := range approved {
			repos[i] = r.Repo
		}
		// The grants go with the repositories, from the same gate (docs/reference/git-broker.md
		// ID-10).
		grants := o.approvedGrants[c.scope.label]
		remotes := o.approvedRemotes[c.scope.label]
		// The composed defaults the gate approved travel with the repositories, in the same
		// source transaction, disjoint from them by construction (AR-D4, c5).
		defaults := composeDefaultReadOnlyRoots(callBrokerDeclaration(run.cfg, c.scope.label), repos, o.approvedDefaultRoots[c.scope.label])
		ctx, cancel := contextForDeadline(deadline)
		defer cancel()
		precheck := o.olderSourcePrecheck(run, c.scope.source)
		for _, f := range c.scope.files {
			var err error
			if f.File.PolicySnapshot != nil {
				// A snapshot scope is never rewritten by the legacy roots/grants writers: its
				// roots and asks are one atomic replacement, proven consumed by its daemon.
				err = o.applySnapshotScope(ctx, callBrokerDeclaration(run.cfg, c.scope.label), c.scope.label, f)
			} else if precheck != nil {
				err = brokerscope.ReplaceAccessScopeRootsCheckedContext(ctx, f.Path, f.File, repos, defaults, grants, remotes, precheck)
			} else if len(defaults) == 0 && len(f.File.DefaultReadOnlyRoots) == 0 {
				// No default on either side: write repositories, grants and approved remote names
				// from this invocation's gate as one replacement.
				err = replaceScopeAccessSeam(ctx, f.Path, f.File, repos, grants, remotes)
			} else {
				err = replaceScopeAccessRootsSeam(ctx, f.Path, f.File, repos, defaults, grants, remotes)
			}
			if err != nil {
				return err
			}
			run.scopeWritten = true
		}
		return nil
	case changeBrokerOn:
		return o.startLiveBroker(run, c, deadline)
	case changeBrokerOff, changeBrokerOrphan:
		return o.stopLiveBroker(run, c)
	case changeForward:
		return forwardStepSeam(o, run.rt, run.cname, c, deadline)
	case changeResources:
		return updateResourcesSeam(o, run.rt, run.cname, c.resourceFlag, c.resourceValue, deadline)
	case changeGrants:
		// THE GRANTS THE GATE APPROVED, its in-memory result (WW-P2), never a re-read.
		ctx, cancel := contextForDeadline(deadline)
		defer cancel()
		if c.grant.lp != nil && c.grant.lp.CallBroker != nil {
			source := c.grant.lp.CallBroker.Source
			files, err := liveScopeFilesSeam(ctx, source, run.cname, o.Workspace)
			if err != nil {
				return &olderAskRefusal{err}
			}
			if len(files) == 0 {
				if live, err := unclassifiedSourceLifetime(source); err != nil || live {
					return &olderAskRefusal{errors.New("started under an older yolo build; cannot update live")}
				}
			}
			if len(files) > 0 {
				return brokerlock.WithTransactionContext(ctx, paths.BrokerSourceDir(source), func() error {
					for _, file := range files {
						sf, err := brokerscope.ReadFile(file.Path)
						if err != nil {
							return &olderAskRefusal{err}
						}
						if err := brokerBlindToNever(sf); err != nil {
							return &olderAskRefusal{err}
						}
						if err := o.checkOlderAsksLocked(c.grant.lp, sf); err != nil {
							return &olderAskRefusal{errors.New("started under an older yolo build; cannot update live")}
						}
					}
					return o.replaceGrantFiles(ctx, c)
				})
			}
		}
		return o.replaceGrantFiles(ctx, c)
	}
	return nil
}

type foldedAppliedKey struct {
	key     string
	value   any
	present bool
}

// foldApplied folds into the effective-config record every key whose every change took effect
// (LA-D8): applied now, or reaching the next session. Container backends only, and only for a
// jail known running; macos-user writes none (each session carries its own baseline digest).
// The returned values are the exact per-key producer results whose baseline writes succeeded;
// consumers must not infer approval from the desired config or a timing outcome alone.
func (o *Options) foldApplied(run *applyRun, res []applyChange) []foldedAppliedKey {
	if run.rt == "macos-user" || !run.mode.running || run.mode.unknown || run.current == nil { // parity: HonoredBy — macos-user writes no record: each session carries its own baseline digest
		return nil
	}
	ok := map[string]bool{}
	var order []string
	for _, c := range res {
		if c.key == "" {
			continue
		}
		if _, seen := ok[c.key]; !seen {
			ok[c.key] = true
			order = append(order, c.key)
		}
		if c.outcome != outcomeAppliedNow && c.outcome != outcomeNextSession {
			ok[c.key] = false
		}
	}
	// A scope step that did not take effect holds back every scope key. Each such key may name the
	// source whose step failed, and the sources cannot be told apart here (ZRL-D13): call_roots,
	// scopes and repos fold only when every scope step succeeded, whatever the planned outcome said.
	for _, c := range res {
		if c.kind == changeScope && c.outcome != outcomeAppliedNow && c.outcome != outcomeNextSession {
			for k := range scopeKeys {
				ok[k] = false
			}
			break
		}
	}
	var folded []foldedAppliedKey
	for _, k := range order {
		if !ok[k] {
			continue
		}
		value, present, err := config.ConfigValueAtPath(run.current, k)
		if err != nil {
			o.pr(o.Stderr).printf("[dim]Warning: could not read applied config path %s before folding it into %s: %s; `yolo config apply` can retry it.[/dim]",
				k, config.WorkspaceConfigBootPath(o.Workspace, o.setupName()), richtext.Escape(err.Error()))
			continue
		}
		// ZRL-D12: the effective-config record is written before config-boot.json. A jail with no
		// trusted record folds nothing here and keeps today's baseline write.
		if _, err := config.FoldEffectiveConfigKey(run.cname, envLineValue(run.envLines, config.EffectiveConfigTokenEnv), k, run.current, run.cfg); err != nil {
			o.pr(o.Stderr).printf("[dim]Warning: could not record %s in the effective config of this jail: %s; the path is not folded "+
				"in either file, and `yolo config apply` retries it.[/dim]", k, richtext.Escape(err.Error()))
			continue
		}
		if err := config.FoldBootBaselineKey(o.Workspace, o.setupName(), k, run.current); err != nil {
			o.pr(o.Stderr).printf("[dim]Warning: could not record %s as applied in %s: %s; `yolo config "+
				"drift` will still list it.[/dim]", k, config.WorkspaceConfigBootPath(o.Workspace, o.setupName()),
				richtext.Escape(err.Error()))
			continue
		}
		if present {
			value = jsonx.DeepCopy(value)
		}
		folded = append(folded, foldedAppliedKey{key: k, value: value, present: present})
	}
	return folded
}

// attachPendingNotice is the one line a non-interactive attach prints when the workspace config
// moved past what the jail has or what was approved (LA-D9).
const attachPendingNotice = "This workspace's config has changes this jail does not have; nothing was " +
	"asked or applied for this session. Run `yolo config apply` on the host to approve and apply " +
	"them, or `yolo config drift` to see what differs."

// applyAtAttach is the attach-time gate (design §3.3), called by attachExisting with the launch
// lock held, after the session is counted and before the briefings are refreshed. A human is
// there when stdin is a terminal, the launch gate's own predicate (LA-D13), or the attach
// carried the launch's --accept-config-changes: then it is the command's sequence, and an N
// starts the session anyway. Otherwise it asks nothing and prints one notice when something is
// pending. Approval/pending paths remain non-fatal; only a post-replacement briefing failure is.
func (o *Options) applyAtAttach(cname, rt string, cfg *jsonx.OrderedMap, envLines []string) (bool, error) {
	if rt == "macos-user" { // parity: NotApplicable — macos-user has no attach: every invocation is a fresh launch, which runs the gate
		return false, nil
	}
	if o.IsTTYStdin() || o.AcceptConfigChanges {
		_, refreshed, err := o.liveApplyExecution(cfg, rt, cname, envLines, applyMode{running: true, attach: true})
		return refreshed, err
	}
	if o.configChangesPending(rt, cname, cfg, envLines) {
		o.pr(o.Stderr).print("[yellow]" + attachPendingNotice + "[/yellow]")
	}
	return false, nil
}

// configChangesPending is the non-interactive attach's cheap check, with no side effect: the
// effective-config record drifted from the workspace config, or the approval record differs
// from it, config part or scope part, or the host's record of the jail's mounts differs from the
// mounts the config now binds (a read-write one is the user scope's, which neither record holds).
func (o *Options) configChangesPending(rt, cname string, cfg *jsonx.OrderedMap, envLines []string) bool {
	if _, drifted, _, err := config.WorkspaceConfigDrift(o.Workspace, o.setupName()); err == nil && drifted {
		return true
	}
	if rt == "podman" { // parity: NotApplicable — only a podman jail has the host's record of its mounts
		if ctxMountRecordInvalidatedSeam(cname, envLines) {
			return true
		}
		if have, ok := readCtxMountRecordSeam(cname, envLines); ok {
			// No gate runs here: the writable requests compared are the ones the approval record
			// already holds (RC-D24), so an unapproved one reads as a pending change.
			o.workspaceMounts = config.ApprovedWorkspaceMounts(o.Workspace)
			if add, rm := diffCtxMountsSeam(have, o.configCtxMounts(rt, cfg, nil)); len(add) > 0 || len(rm) > 0 {
				return true
			}
		}
	}
	read, err := config.ReadWorkspaceForGate(o.Workspace)
	if err != nil {
		return false
	}
	if changed, err := config.ConfigPartChanged(o.Workspace, read.Config); err == nil && changed {
		return true
	}
	lps := o.brokeredToStart(rt, cfg)
	if len(lps) == 0 {
		return false
	}
	brokers := make([]config.ScopeBroker, 0, len(lps))
	for _, lp := range lps {
		brokers = append(brokers, config.ScopeBroker{Source: lp.Brokered.Source, Label: lp.Name,
			RemoteHost: lp.Brokered.RemoteHost, GrantKinds: lp.Brokered.Grants, Pack: lp.Pack})
	}
	r, err := config.ScopeChanges(o.Workspace, config.NewScopeCheck(o.Workspace, brokers, read))
	return err == nil && r.ScopeChanged
}

// userScopeMountsUnknown reports whether a running jail with no readable mount record may lack a
// read-write mount the user scope lists. PODMAN ONLY: its record is what would vouch, and a
// launch writes one, so a restart clears the line. Apple Container never writes a record and
// binds its shares when its VM boots, so a line there would stand on every apply and attach,
// restarts included; macos-user has no mounts, only links each session re-stages.
func userScopeMountsUnknown(rt string, mounts []configCtxMount) bool {
	if rt != "podman" { // parity: Warned — only podman keeps the record a read-write mount change is read from
		return false
	}
	for _, m := range mounts {
		if m.rw {
			return true
		}
	}
	return false
}

// applyStop is why the post-approval half of a live apply (liveReady) runs no live step.
type applyStop int

const (
	applyStopNone       applyStop = iota
	applyStopMoved                // the workspace config changed between the approval's read and the lock
	applyStopNotRunning           // the jail stopped during the prompt: the approval is kept, applies at next launch
	applyStopUnknown              // the runtime could not say whether the jail runs: record only
	applyStopStarted              // the initial probe saw no jail, and one started during the prompt: the approval is kept, nothing runs live
)

// liveReady is the post-approval half of a live apply (LA-D3, LA-D9), run under the launch lock:
// the jail is probed again and the workspace config is read again (the TOCTOU guard,
// gateReadIsLoaded). The plan the person approved is kept, not built again. It returns that plan,
// or why nothing may run live; it has printed the line that says why.
func (o *Options) liveReady(run *applyRun, cfg *jsonx.OrderedMap, approved []applyChange) ([]applyChange, applyStop) {
	rt, cname := run.rt, run.cname
	if rt != "macos-user" { // parity: HonoredBy — macos-user has no container to probe
		if !(rt == "podman" && run.mode.running && probeKeeper(cname) == keeperAlive) { // parity: HonoredBy — keeper liveness shortcut is podman-only; other runtimes fall through to probeJailForApply
			cid, known, failure := o.probeJailForApply(cname, rt)
			switch {
			case !known:
				out := o.pr(o.Stderr)
				out.printf("[yellow]Could not ask %s whether this workspace's jail (%s) is running: %s[/yellow]",
					rt, cname, richtext.Escape(termsafe.Visible(failure)))
				out.printf("[dim]Recording the approval only. Run `%s` to see why, then run "+
					"`yolo config apply` again to apply what the jail can take.[/dim]", runningListCommand(rt))
				return nil, applyStopUnknown
			case !run.mode.running && (cid != "" || probeKeeper(cname) != keeperGone):
				// The initial probe saw no jail, so the prompt was unlocked and nothing was previewed as
				// live. A jail that started during the question is not applied to here (LA-P3): the
				// approval stands, and the next command previews the changes against the running jail.
				out := o.pr(o.Stderr)
				out.printf("[bold yellow]A jail for this workspace (%s) started while yolo was waiting for approval.[/bold yellow]", cname)
				out.print("[dim]Nothing was applied, and the approval is kept. Run `yolo config apply` again to " +
					"preview these changes against the running jail and apply what it can take.[/dim]")
				return nil, applyStopStarted
			case run.mode.running && cid == "":
				o.pr(o.Stderr).print("[cyan]jail stopped; applies at next launch. The approval is kept.[/cyan]")
				return nil, applyStopNotRunning
			}
		}
	}
	read, err := readWorkspaceForGateSeam(o.Workspace)
	if err != nil {
		return nil, applyStopMoved
	}
	same := false
	if run.verifiedReadSnap != "" {
		if snap, serr := jsonx.DumpsSnapshot(read.Config); serr == nil && snap == run.verifiedReadSnap {
			same = true
		}
	}
	if !same && !o.gateReadIsLoaded(cfg, read) {
		return nil, applyStopMoved
	}
	// The plan the person approved is the plan that applies (LA-P3): the gate's own preview, which
	// the TOCTOU check above proved is of the config still on disk. It is not built again here.
	return approved, applyStopNone
}

// promptHeld is which of a launch's workspace locks were held when a y/N question gave them up.
type promptHeld struct {
	home, launch, arrival bool
}

// releaseLocksForPrompt gives the workspace locks up for a y/N question (LA-D3, LA-D9): the macos-user
// arrival lock, the launch lock, and the project lock (which rides the launch lock). It reports which
// of them were held, so reholdLocksAfterPrompt takes back exactly those.
func (o *Options) releaseLocksForPrompt() promptHeld {
	var h promptHeld
	h.home = o.homeLock != nil && !o.homeLock.isClosed()
	h.launch = o.launchLock != nil && !o.launchLock.isClosed()
	if m := o.macosUserKey; m != nil && m.arrival != nil {
		h.arrival = !m.arrival.isClosed()
	}
	o.releaseArrivalLock()
	o.releaseLaunchLock()
	o.releaseHomeLock()
	return h
}

// reholdLocksAfterPrompt takes back the locks releaseLocksForPrompt gave up, in the order a launch
// takes them: the project lock, the launch lock, then the arrival lock. A lock that was not held is
// not taken: a launch takes nothing it did not hold before the question.
func (o *Options) reholdLocksAfterPrompt(cname string, h promptHeld) {
	if h.home {
		o.holdHomeLock()
	}
	if h.launch {
		o.holdLaunchLock(cname)
	}
	if h.arrival && o.macosUserKey != nil {
		o.macosUserKey.arrival = o.takeArrivalLock(o.macosUserKey.key)
	}
}

// freshLaunchPromptGuard is the fresh launch's promptGuard (LA-D3): the workspace locks are released
// as the question is shown, and the returned function takes them back, in the launch's order, once
// the answer is in.
func (o *Options) freshLaunchPromptGuard(cname string) func() func() {
	return func() func() {
		held := o.releaseLocksForPrompt()
		return func() { o.reholdLocksAfterPrompt(cname, held) }
	}
}

// macosUserPromptGuard is a macos-user launch's promptGuard (LA-D3; keeperspawn.go's arrival): the
// arrival lock, the launch lock and the project lock are given up for the question, and taken back in
// order once the answer is in. A launch with none of them held (a sealed build) takes none back.
func (o *Options) macosUserPromptGuard(cname string) func() func() {
	return func() func() {
		held := o.releaseLocksForPrompt()
		return func() { o.reholdLocksAfterPrompt(cname, held) }
	}
}

// macosUserAfterPrompt is a macos-user launch's race-safe re-check once its approval question has
// returned and the locks it held are held again: the workspace config is read again (the TOCTOU
// guard), a fresh launch that held its arrival lock probes its keeper again, since a launch that
// arrived while the question was up may have started one, and a --fresh-home launch asks its project
// whether a jail runs. It returns false after printing why; the approval is already recorded.
func (o *Options) macosUserAfterPrompt(cfg *jsonx.OrderedMap, rt, cname string) bool {
	read, err := readWorkspaceForGateSeam(o.Workspace)
	if err != nil || !o.gateReadIsLoaded(cfg, read) {
		o.pr(o.Stderr).print("[bold red]Refusing to launch: the workspace config changed while yolo was waiting for approval.[/bold red]")
		o.pr(o.Stderr).print("[dim]Nothing was started. Run `yolo` again to see and approve the config as it is now.[/dim]")
		return false
	}
	if m := o.macosUserKey; m != nil && m.joined == nil && m.arrival != nil && !m.arrival.isClosed() {
		if !o.macosUserKeyStillFree(m, rt, cname) {
			return false
		}
	}
	if o.FreshHome {
		if j, _ := o.jailRuns(cname); j == projectJailsRunning {
			o.refuseFreshHomeWhileRunning()
			return false
		}
	}
	return true
}

// freshLaunchAfterPrompt is a fresh container launch's race-safe re-check once its approval prompt
// has returned and the launch lock is held again (c7): the workspace config is read again, and the
// jail and its keeper are probed again, because another launch may have started one meanwhile. It
// returns false after printing why, and naming the next step: the approval is already recorded.
func (o *Options) freshLaunchAfterPrompt(cfg *jsonx.OrderedMap, rt, cname string) bool {
	read, err := readWorkspaceForGateSeam(o.Workspace)
	if err != nil || !o.gateReadIsLoaded(cfg, read) {
		o.pr(o.Stderr).print("[bold red]Refusing to launch: the workspace config changed while yolo was waiting for approval.[/bold red]")
		o.pr(o.Stderr).print("[dim]Nothing was started. Run `yolo` again to see and approve the config as it is now.[/dim]")
		return false
	}
	cid, known := o.probeRunningContainer(cname, rt, attachProbeTimeout)
	if !known {
		o.pr(o.Stderr).printf("[bold red]Refusing to launch: could not ask %s whether this workspace's jail (%s) is already running.[/bold red]", rt, cname)
		o.pr(o.Stderr).printf("[dim]Run `%s` to diagnose, then launch again.[/dim]", runningListCommand(rt))
		return false
	}
	if cid != "" || probeKeeper(cname) != keeperGone {
		o.pr(o.Stderr).print("[bold red]Refusing to launch: a jail for this workspace started while yolo was waiting for approval.[/bold red]")
		if o.earlyApproval != nil {
			o.pr(o.Stderr).print("[dim]Nothing was recorded. Run `yolo` again to attach and review its pending config.[/dim]")
		} else {
			o.pr(o.Stderr).print("[dim]The approval is recorded. Run `yolo` again to attach to that jail with it.[/dim]")
		}
		return false
	}
	return true
}

// macosUserKeyStillFree is a fresh macos-user launch's keeper re-probe once the question has returned
// and its arrival lock is held again (JL-D91): arriveMacosUser's own fresh-launch decision, made
// again, because a keeper or session may have started while the question was up. A keeper running,
// or a session holding the key, refuses with the approval recorded; a roster a dead keeper left is
// reaped under the liveness lock, as arriveMacosUser reaps it. It returns false after printing why.
func (o *Options) macosUserKeyStillFree(m *macosUserKeying, rt, cname string) bool {
	switch probeKeeper(m.key) {
	case keeperUnknown:
		o.releaseArrivalLock()
		o.refuseUnaskableKey(m.key, rt, cname)
		return false
	case keeperGone:
	default:
		o.pr(o.Stderr).print("[bold red]Refusing to launch: this workspace's macOS sandbox host services started while yolo was waiting for approval.[/bold red]")
		o.pr(o.Stderr).print("[dim]The approval is recorded. Run `yolo` again to attach to them with it.[/dim]")
		o.releaseArrivalLock()
		return false
	}
	sessions, ok := tryExclusiveSessionLock(m.key)
	if !ok {
		o.releaseArrivalLock()
		o.refuseUnkeptKey(m.key, rt, cname)
		return false
	}
	if rec, ok := readKeeperRecord(m.key); ok {
		if live, err := holdLivenessLock(m.key); err == nil {
			o.reapKeyRecords(m.key, cname, rec)
			releaseLock(live)
		}
	}
	sessions.release()
	return true
}

// macosUserGatedApproval is a macos-user launch's config-change question (checkConfigChanges) asked
// with the workspace locks released (LA-D3, JL-D91), and, once it was asked here, re-checked under
// them by macosUserAfterPrompt. false refuses the launch, with the reason printed.
func (o *Options) macosUserGatedApproval(cfg *jsonx.OrderedMap, rt, cname string) bool {
	o.promptGuard = o.macosUserPromptGuard(cname)
	ok := o.checkConfigChanges(cfg, rt)
	o.promptGuard = nil
	return ok && (!o.approvalAsked || o.macosUserAfterPrompt(cfg, rt, cname))
}
