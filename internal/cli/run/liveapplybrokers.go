package run

// liveapplybrokers.go is `yolo config apply` for host brokers switched on or off while their jail
// runs (docs/design/zero-restart-live-operation.md): what the plan says about each changed
// `loopholes.<name>`, and the steps that ask the jail's background yolo process (its keeper,
// keeperlive.go) to start or stop one.
//
// RECORDED and UNRECORDED, coined here. A live broker is recorded when the effective-config record
// (.yolo/config-boot.json) says the jail has it: an apply once proved it and folded its key. Any
// other live broker is an ORPHAN, left by an apply that could not confirm its cleanup, and this
// apply may take it down. A recorded one is never taken down because a witness failed.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jailhistory"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	yoloruntime "github.com/mschulkind-oss/yolo-jail/internal/runtime"
	"github.com/mschulkind-oss/yolo-jail/internal/sharedartifacts"
)

// ProbeEndpointVerb is the hidden in-jail verb that proves a live endpoint (internal/cli's
// probeendpoint.go): `yolo internal probe-endpoint <name> --cert-sha256 <hex> --timeout <duration>`.
const ProbeEndpointVerb = "probe-endpoint"

const (
	// liveCleanupBudget is a failed activation's own time to be taken down, never what its step left.
	liveCleanupBudget = 7 * time.Second
	liveStatusBudget  = 2 * time.Second
	oldJailNoDoorway  = "this jail was launched before live host broker activation"
	noLoopbackRoute   = "this jail has no route to the host's loopback, which a broker started now would be reached over"
	keeperUnreachable = "this jail's background yolo process did not answer, so no broker can start or stop in it"
	brokerFromLaunch  = "it started with this jail, so it stops with it"
	liveRouteNext     = "run `yolo stop`, then `yolo`"
	liveRetryNext     = "run `yolo config apply` again"
	liveUncertainNext = "run `yolo config apply` again to clean it up, or `yolo stop`, then `yolo`"
)

// callKeeperSeam makes one control request of the jail's keeper; a variable so a test can lose,
// delay or refuse a reply.
var callKeeperSeam = func(ctx context.Context, cname string, req liveRequest) (liveReply, error) {
	return callKeeper(ctx, paths.KeeperControlSocket(cname), req)
}

// keeperOwnsJailSeam says the jail's keeper is the process its record names.
var keeperOwnsJailSeam = func(cname string) bool {
	rec, ok := readKeeperRecord(cname)
	return ok && keeperRecordOwnerMatches(cname, rec)
}

// liveDoorway is what a plan knows of the jail's doorway.
type liveDoorway struct {
	ready  bool
	reason string
	status liveReply
}

// liveDoorwayFor asks whether this jail's host brokers can change while it runs, and what runs
// through its doorway now. It changes nothing.
func (o *Options) liveDoorwayFor(rt, cname string, envLines []string) liveDoorway {
	if rt != "podman" { // parity: Warned — Apple Container and macos-user launches have no doorway; their loophole line reports the backend's own timing
		return liveDoorway{}
	}
	if !jailHasLiveHostBrokers(envLines) {
		return liveDoorway{reason: oldJailNoDoorway}
	}
	switch envLineValue(envLines, paths.HostLoopbackEnvVar) {
	case paths.HostLoopbackRequested, paths.HostLoopbackShared:
	default:
		return liveDoorway{reason: noLoopbackRoute}
	}
	if !keeperOwnsJailSeam(cname) {
		return liveDoorway{reason: keeperUnreachable}
	}
	ctx, cancel := context.WithTimeout(context.Background(), liveStatusBudget)
	defer cancel()
	st, err := callKeeperSeam(ctx, cname, liveRequest{Op: liveOpStatus})
	if err != nil || !st.OK {
		return liveDoorway{reason: keeperUnreachable}
	}
	if st.Stopping {
		return liveDoorway{reason: liveReasonStopping}
	}
	return liveDoorway{ready: true, status: st}
}

// active is the doorway's live broker of that name.
func (d liveDoorway) active(name string) (liveBrokerStatus, bool) {
	for _, a := range d.status.Active {
		if a.Name == name {
			return a, true
		}
	}
	return liveBrokerStatus{}, false
}

// brokerFacts are one loophole's facts for its plan line.
type brokerFacts struct {
	lp         *loopholes.Loophole // the config's enabled record, nil when it is off or gone
	fromLaunch bool                // the jail was launched with this service
}

// liveBrokerInputs fills the plan input's doorway fields for a running podman jail.
func (o *Options) liveBrokerInputs(in *applyPlanInput, run *applyRun) {
	in.doorway = o.liveDoorwayFor(run.rt, run.cname, run.envLines)
	on := map[string]*loopholes.Loophole{}
	for _, lp := range loopholes.NewHostSet(loopholes.LaunchBlock(run.cfg)).Enabled() {
		on[lp.Name] = lp
	}
	in.brokerFacts = func(name string) brokerFacts {
		return brokerFacts{lp: on[name], fromLaunch: envLineValue(run.envLines, hostServiceEnvVar(name)) != ""}
	}
	in.artifactFolder = envLineValue(run.envLines, paths.SharedArtifactsDirEnv) != ""
	in.artifactsDeclared = hasConfiguredSharedArtifacts(run.cfg)
}

// brokerRecorded says the effective-config record has the jail running name. An absent entry is a
// pack's loophole that was never switched off, or a config-only one that never existed. The
// shared-artifact broker is no loophole: its record is either artifact key.
func brokerRecorded(boot *jsonx.OrderedMap, name string, lp *loopholes.Loophole) bool {
	if name == sharedartifacts.BrokerName {
		return namesArtifacts(boot)
	}
	entries, _ := applyMapGet(boot, "loopholes")
	m, _ := entries.(*jsonx.OrderedMap)
	v, ok := applyMapGet(m, name)
	if !ok {
		return lp != nil && !lp.FromConfig()
	}
	entry, ok := v.(*jsonx.OrderedMap)
	if !ok {
		return false
	}
	on, set := entry.Get("enabled")
	return !set || on != false
}

// loopholeChanges is one change per changed `loopholes.<name>`, each folded by its own path so one
// that waits never holds back one that applied. ok is false when the whole key has one answer.
func loopholeChanges(in applyPlanInput, bv, cv any) (out []applyChange, ok bool) {
	bm, bok := bv.(*jsonx.OrderedMap)
	cm, cok := cv.(*jsonx.OrderedMap)
	if (bv != nil && !bok) || (cv != nil && !cok) || in.brokerFacts == nil {
		return nil, false
	}
	for _, name := range changedKeys(bm, cm) {
		c := applyChange{kind: changeKey, sign: keySign(bm, cm, name), label: "loopholes." + name,
			key: "loopholes." + name, broker: name, outcome: outcomeNextRestart}
		if strings.Contains(name, ".") {
			c.key = "loopholes" // no path of its own to fold
		}
		facts := in.brokerFacts(name)
		a, live := in.doorway.active(name)
		switch {
		case !in.doorway.ready:
			c.reason = in.doorway.reason
		case name == sharedartifacts.BrokerName:
			// yolo's own broker has the name in the doorway, so this line speaks for no broker.
			c.broker, c.reason = "", "yolo's own artifact broker has this name while a jail runs"
		case facts.fromLaunch && facts.lp == nil:
			c.reason = brokerFromLaunch
		case facts.fromLaunch:
			c.reason = "it reads its settings when it starts, and it started with this jail"
		case facts.lp == nil && live:
			c.kind, c.outcome, c.sign = changeBrokerOff, outcomeAppliedNow, "-"
			c.activationID = endingActivationID(a)
		case facts.lp == nil:
			c.outcome, c.reason = outcomeAppliedNow, "it is not running in this jail"
		case liveBrokerIneligible(facts.lp) != "":
			c.reason = liveBrokerIneligible(facts.lp)
		case live && !a.Ending && brokerRecorded(in.boot, name, facts.lp):
			c.reason = "it reads its settings when it starts, and it is running"
		default:
			c.kind, c.outcome, c.sign = changeBrokerOn, outcomeAppliedNow, "+"
		}
		out = append(out, c)
	}
	return out, true
}

// orphanChanges is one change per live or starting broker that no record and no config line of this
// plan accounts for: what an interrupted apply left. Folds nothing.
func orphanChanges(in applyPlanInput, plan []applyChange) []applyChange {
	if !in.doorway.ready || !in.bootOK {
		return nil
	}
	spoken := func(name string) bool {
		return slices.ContainsFunc(plan, func(c applyChange) bool {
			return c.broker == name && (c.kind == changeBrokerOn || c.kind == changeBrokerOff)
		})
	}
	var out []applyChange
	add := func(name, activationID, requestID string) {
		if spoken(name) || brokerRecorded(in.boot, name, in.brokerFacts(name).lp) ||
			(name == sharedartifacts.BrokerName && artifactBrokerRecorded(in.boot, in.current, in.artifactsDeclared)) {
			return
		}
		out = append(out, applyChange{kind: changeBrokerOrphan, sign: "-", broker: name, outcome: outcomeAppliedNow,
			label: "host service " + name, reason: "an earlier apply left it running without confirming it",
			activationID: activationID, requestID: requestID})
	}
	for _, a := range in.doorway.status.Active {
		add(a.Name, a.ActivationID, a.RequestID)
	}
	for _, f := range in.doorway.status.InFlight {
		add(f.Name, "", f.RequestID)
	}
	return out
}

// endingActivationID is the activation a stop must end by ID: an ending broker's own, and none for a
// broker whose stop is not yet begun, which ends by name as it always has.
func endingActivationID(a liveBrokerStatus) string {
	if a.Ending {
		return a.ActivationID
	}
	return ""
}

// endingChanges is one change per live broker whose stop an earlier apply began and could not prove,
// that no change of this plan already speaks for: such a broker is neither running nor in sync, so
// the config's record saying it is on does not stop this apply from finishing that stop by ID and,
// when the config still asks for it, starting it again. A broker it cannot start says why instead.
// Folds nothing of its own; the start folds its key as any other start does.
func endingChanges(in applyPlanInput, plan []applyChange) []applyChange {
	if !in.doorway.ready || !in.bootOK {
		return nil
	}
	var out []applyChange
	for _, a := range in.doorway.status.Active {
		if !a.Ending || slices.ContainsFunc(plan, func(c applyChange) bool {
			return c.broker == a.Name && (c.kind == changeBrokerOn || c.kind == changeBrokerOff)
		}) {
			continue
		}
		if a.Name == sharedartifacts.BrokerName {
			out = append(out, endingArtifactChange(in, a))
			continue
		}
		key := "loopholes." + a.Name
		if strings.Contains(a.Name, ".") {
			key = "loopholes"
		}
		facts := in.brokerFacts(a.Name)
		why := ""
		switch {
		case facts.fromLaunch:
			why = "it reads its settings when it starts, and it started with this jail"
		case facts.lp != nil && liveBrokerIneligible(facts.lp) != "":
			why = liveBrokerIneligible(facts.lp)
		}
		switch {
		case why != "":
			out = append(out, applyChange{kind: changeKey, sign: "~", broker: a.Name, key: "loopholes",
				label: "loopholes." + a.Name, outcome: outcomeNextRestart, reason: why})
		case facts.lp == nil:
			out = append(out, applyChange{kind: changeBrokerOff, sign: "-", broker: a.Name, key: key,
				outcome: outcomeAppliedNow, label: "host service " + a.Name, activationID: a.ActivationID,
				requestID: a.RequestID, reason: "an earlier apply's stop of it is not confirmed"})
		default:
			out = append(out, applyChange{kind: changeBrokerOn, sign: "+", broker: a.Name, key: key,
				outcome: outcomeAppliedNow, label: key, reason: "an earlier apply's stop of it is not confirmed, so it starts again"})
		}
	}
	return out
}

// withBrokerOrder puts a plan that starts or stops a broker in the order its steps must run: orphans
// go first, a broker starts before its scope and grants are looked at, and stops after them. Every
// scope or grant line of a broker being started rides on that start, which takes the approval with it.
func withBrokerOrder(plan []applyChange) []applyChange {
	starting, stopping := map[string]bool{}, map[string]bool{}
	any := false
	for _, c := range plan {
		switch c.kind {
		case changeBrokerOn:
			starting[c.broker], any = true, true
		case changeBrokerOff:
			stopping[c.broker], any = true, true
		case changeBrokerOrphan:
			any = true
		}
	}
	if !any {
		return plan
	}
	for i := range plan {
		c := &plan[i]
		if c.kind == changeKey && c.broker != "" && starting[c.broker] && c.outcome == outcomeNextRestart {
			c.kind, c.outcome, c.reason = changeBrokerRide, outcomeAppliedNow, "it starts with this approval"
		}
	}
	rank := func(c applyChange) int {
		switch c.kind {
		case changeBrokerOrphan:
			return 0
		case changeBrokerOn:
			return 1
		case changeBrokerRide, changeScope, changeGrants:
			if c.kind == changeBrokerRide && stopping[c.broker] {
				return 3 // after the stop it rides on, which the plan lists first
			}
			return 2
		case changeBrokerOff:
			return 3
		case changeMountAdd, changeMountRemove:
			return 4
		case changeResources:
			return 5
		case changeForward:
			return 6
		}
		return 7
	}
	out := slices.Clone(plan)
	slices.SortStableFunc(out, func(a, b applyChange) int { return rank(a) - rank(b) })
	return out
}

// brokerStepError is a failed broker step: why, the one next step, and whether anything it started
// may still be running.
type brokerStepError struct {
	reason, next string
	unconfirmed  bool
	activationID string
	requestID    string
}

func (e *brokerStepError) Error() string { return e.reason + "; " + e.next }

// newLiveRequestID is 128 random bits, minted before the request is sent.
func newLiveRequestID() string {
	var b [16]byte
	_, _ = rand.Read(b[:]) // never fails (crypto/rand, Go 1.24)
	return hex.EncodeToString(b[:])
}

// liveSpecFor is name's activation: the merged config, and this gate's approvals for name alone. The
// shared-artifact broker's is its name and nothing else: it reads the config itself, so a changed
// declaration keeps the same spec hash and the running broker is reused.
func (o *Options) liveSpecFor(run *applyRun, name string) (*liveBrokerSpec, error) {
	if name == sharedartifacts.BrokerName {
		return &liveBrokerSpec{Name: name}, nil
	}
	cfg, err := encodeConfig(run.cfg)
	if err != nil {
		return nil, err
	}
	return &liveBrokerSpec{Name: name, Config: cfg,
		Scopes: only(o.approvedScopes, name), DefaultRoots: only(o.approvedDefaultRoots, name),
		Cells: only(o.callBrokerCells, name), Delivered: only(o.callBrokerDelivered, name),
		HTTPBindings: only(o.approvedHTTPBindings, name), Grants: only(o.approvedGrants, name),
		LoopholeGrants: only(o.approvedLoopholeGrants, name), ReadNoScope: only(o.readWithoutScope, name)}, nil
}

// only is m's entry for name, as a map, nil when it has none.
func only[V any](m map[string]V, name string) map[string]V {
	v, ok := m[name]
	if !ok {
		return nil
	}
	return map[string]V{name: v}
}

// startLiveBroker is the changeBrokerOn step: activate, then prove the endpoint from inside the jail.
// Any failure takes down what this apply made, on a budget of its own, before it is reported.
func (o *Options) startLiveBroker(run *applyRun, c *applyChange, deadline time.Time) error {
	ctx, cancel := context.WithDeadline(context.Background(), deadline)
	defer cancel()
	spec, err := o.liveSpecFor(run, c.broker)
	if err != nil {
		return err
	}
	boot, _, _ := config.ReadWorkspaceBootBaseline(o.Workspace, o.setupName())
	recorded := brokerRecorded(boot, c.broker, o.enabledLoophole(run, c.broker))

	// An activation of this name still starting is an earlier apply's: this one holds the launch lock.
	st, err := callKeeperSeam(ctx, run.cname, liveRequest{Op: liveOpStatus})
	if err != nil {
		return &brokerStepError{reason: "could not ask this jail's background yolo process: " + err.Error(), next: liveRetryNext}
	}
	// A stop of this name an earlier apply began and could not prove is finished by its activation ID
	// before the name is activated again; if it still cannot be proven, the name stays down.
	for _, a := range st.Active {
		if a.Name != c.broker || !a.Ending {
			continue
		}
		if err := deactivateLiveBroker(run.cname, c.broker, a.ActivationID); err != nil {
			return unconfirmedCleanup("an earlier apply's stop of it is still running", err, a.ActivationID, a.RequestID)
		}
	}
	for _, f := range st.InFlight {
		if f.Name == c.broker {
			if err := o.cleanUpLiveBroker(run.cname, c.broker, f.RequestID, recorded); err != nil {
				return unconfirmedCleanup("an earlier activation is still starting", err, "", f.RequestID)
			}
		}
	}

	var reply liveReply
	var requestID string
	for range 2 {
		requestID = newLiveRequestID()
		reply, err = callKeeperSeam(ctx, run.cname, liveRequest{Op: liveOpActivate, RequestID: requestID, Spec: spec})
		if err != nil {
			// THE LOST REPLY. Nothing about it says whether the request ran or will, and no status can:
			// only a cancel of this request ID ends the question.
			if cerr := o.cleanUpLiveBroker(run.cname, c.broker, requestID, recorded); cerr != nil {
				return unconfirmedCleanup("no reply to the activation ("+err.Error()+")", cerr, "", requestID)
			}
			return &brokerStepError{reason: "no reply to the activation (" + err.Error() + "), and it was canceled", next: liveRetryNext}
		}
		if reply.Error != liveReasonConflict || recorded {
			break
		}
		// An orphan started from another approval. Its status names it; end exactly that one.
		a, ok := liveDoorway{status: st}.active(c.broker)
		if !ok {
			break
		}
		if cerr := deactivateLiveBroker(run.cname, c.broker, a.ActivationID); cerr != nil {
			return unconfirmedCleanup("an earlier apply's copy is still running", cerr, a.ActivationID, a.RequestID)
		}
	}
	if !reply.OK {
		next := liveRetryNext
		if reply.Error == liveReasonTableFull {
			next = liveRouteNext
		}
		return &brokerStepError{reason: reply.Error, next: next}
	}
	werr := o.witnessLiveBroker(run, c.broker, reply.CertSHA256, deadline)
	if werr == nil {
		return nil
	}
	if !reply.Created && recorded {
		return &brokerStepError{reason: werr.Error() + "; the broker already running was left alone", next: liveRouteNext}
	}
	if cerr := deactivateLiveBroker(run.cname, c.broker, reply.ActivationID); cerr != nil {
		return unconfirmedCleanup(werr.Error(), cerr, reply.ActivationID, requestID)
	}
	return &brokerStepError{reason: werr.Error() + "; the broker was stopped", next: liveRouteNext}
}

func unconfirmedCleanup(why string, cause error, activationID, requestID string) error {
	return &brokerStepError{reason: why + "; yolo could not confirm that the broker stopped (" + cause.Error() + ")",
		next: liveUncertainNext, unconfirmed: true, activationID: activationID, requestID: requestID}
}

// cleanUpLiveBroker cancels one request ID on a fresh connection and a fresh budget. An activation
// another request made is left alone when recorded; an unrecorded one is an orphan and goes too.
func (o *Options) cleanUpLiveBroker(cname, name, requestID string, recorded bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), liveCleanupBudget)
	defer cancel()
	r, err := callKeeperSeam(ctx, cname, liveRequest{Op: liveOpCancel, Name: name, RequestID: requestID})
	switch {
	case err != nil:
		return err
	case !r.OK:
		return errors.New(r.Error)
	case r.Status == liveStatusPreserved && !recorded:
		return deactivateLiveBrokerWithin(ctx, cname, name, r.ActivationID)
	case r.Status == liveStatusPreserved, r.Status == liveStatusDeactivated, r.Status == liveStatusNeverUp:
		return nil
	}
	return fmt.Errorf("unexpected cancel status %q", r.Status)
}

// deactivateLiveBroker ends one activation on a fresh budget.
func deactivateLiveBroker(cname, name, activationID string) error {
	ctx, cancel := context.WithTimeout(context.Background(), liveCleanupBudget)
	defer cancel()
	return deactivateLiveBrokerWithin(ctx, cname, name, activationID)
}

func deactivateLiveBrokerWithin(ctx context.Context, cname, name, activationID string) error {
	r, err := callKeeperSeam(ctx, cname, liveRequest{Op: liveOpDeactivate, Name: name, ActivationID: activationID})
	if err != nil {
		return err
	}
	if !r.OK {
		if r.Error == liveReasonIDMismatch {
			return fmt.Errorf("another activation (%s) serves it now", r.ActivationID)
		}
		return errors.New(r.Error)
	}
	return nil
}

// stopLiveBroker is the changeBrokerOff and changeBrokerOrphan step.
func (o *Options) stopLiveBroker(run *applyRun, c *applyChange) error {
	var err error
	if c.activationID == "" && c.requestID != "" {
		err = o.cleanUpLiveBroker(run.cname, c.broker, c.requestID, false)
	} else {
		err = deactivateLiveBroker(run.cname, c.broker, c.activationID)
	}
	if err != nil {
		return unconfirmedCleanup("the broker was asked to stop", err, c.activationID, c.requestID)
	}
	return nil
}

// witnessLiveBroker proves the broker from inside the jail: the live endpoint file is there, pins the
// certificate the keeper reported, and completes TLS and the token exchange.
func (o *Options) witnessLiveBroker(run *applyRun, name, certSHA string, deadline time.Time) error {
	left := time.Until(deadline)
	if left <= 0 {
		return errors.New("the step's deadline passed before the jail could check the broker")
	}
	// The probe gives up first, so its own reason is what is reported.
	probe := max(left-time.Second, left/2)
	r := o.Exec(applyExecArgv(run.rt, false, run.cname, JailPrefixBinDir+"/yolo", "internal", ProbeEndpointVerb, name,
		"--cert-sha256", certSHA, "--timeout", probe.Round(time.Millisecond).String()), "", nil, left)
	switch {
	case !r.Ran:
		return errors.New("could not run " + run.rt + " exec to check the broker from inside the jail")
	case r.Timeout:
		return errors.New("the check from inside the jail did not finish in time")
	case r.RC != 0:
		msg := strings.TrimSpace(r.Stderr)
		if msg == "" {
			msg = fmt.Sprintf("exit %d", r.RC)
		}
		return errors.New("the jail cannot reach the broker: " + msg)
	}
	return nil
}

// enabledLoophole is the config's enabled record of name, nil when it is off.
func (o *Options) enabledLoophole(run *applyRun, name string) *loopholes.Loophole {
	for _, lp := range loopholes.NewHostSet(loopholes.LaunchBlock(run.cfg)).Enabled() {
		if lp.Name == name {
			return lp
		}
	}
	return nil
}

// recordUnconfirmedCleanup leaves the durable trace of a broker that may still be running, which
// `yolo history` shows.
func (o *Options) recordUnconfirmedCleanup(c *applyChange, e *brokerStepError) {
	c.outcome = outcomeCleanupUnconfirmed
	if o.Workspace == "" {
		return
	}
	jailhistory.AppendBestEffort(o.Workspace, jailhistory.Event{Launch: o.launchID(), By: jailhistory.SideHost,
		Kind: jailhistory.KindBrokerCleanupUnconfirmed, Name: c.broker, ID: e.activationID,
		Key: e.requestID, Reason: e.reason, Next: e.next})
}

// LiveBrokerNote is what `yolo check` says of one running jail's doorway.
type LiveBrokerNote struct {
	Ready      bool
	Reason     string   // why it is not ready
	Active     []string // every live broker
	Unrecorded []string // those no confirmed apply accounts for, and every one still starting
}

// LiveBrokerReport asks the doorway of workspace's running podman jail cname what it runs. run
// executes a command as Options.Exec does, and enabled is the config's enabled loopholes by name. It
// changes nothing.
func LiveBrokerReport(workspace, cname string, run func([]string, string, []string, time.Duration) ExecResult,
	enabled map[string]*loopholes.Loophole) LiveBrokerNote {
	o := &Options{}
	fillDefaults(o)
	o.Workspace, o.Exec = workspace, run
	envLines, _ := o.inspectContainerEnv("podman", cname)
	setup := strings.TrimPrefix(cname, yoloruntime.FromWorkspace(workspace)+"-")
	d := o.liveDoorwayFor("podman", cname, envLines)
	n := LiveBrokerNote{Ready: d.ready, Reason: d.reason}
	boot, _, _ := config.ReadWorkspaceBootBaseline(workspace, setup)
	for _, a := range d.status.Active {
		n.Active = append(n.Active, a.Name)
		recorded := brokerRecorded(boot, a.Name, enabled[a.Name]) ||
			(a.Name == sharedartifacts.BrokerName && reportedArtifactBrokerRecorded(workspace, boot))
		if a.Ending || !recorded {
			n.Unrecorded = append(n.Unrecorded, a.Name)
		}
	}
	for _, f := range d.status.InFlight {
		n.Unrecorded = append(n.Unrecorded, f.Name)
	}
	return n
}
