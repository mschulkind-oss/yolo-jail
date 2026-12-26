package run

// liveapplybrokers_test.go drives `yolo config apply` over a real doorway state machine
// (keeperlive.go) with a fake spawner and a fake `podman exec`: which loopholes change live, how a
// failed witness and a lost reply are cleaned up, and what a cleanup nobody confirmed leaves behind.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jailhistory"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
	"github.com/mschulkind-oss/yolo-jail/internal/svcendpoint"
)

// doorwayFixture is a running podman jail with a doorway, and one pack loophole, aws-auth.
type doorwayFixture struct {
	o     *Options
	out   *strings.Builder
	live  *keeperLive
	spawn *fakeSpawner
	calls []liveRequest
	// intercept may answer a request itself (handled=true) instead of the keeper.
	intercept func(req liveRequest) (r liveReply, err error, handled bool)
	witness   func() ExecResult
}

// offSwitchName is a loophole whose `enabled` a config decides (loopholedecl.HasOffSwitch); the
// fixture's stands in for the shipped one of that name.
const offSwitchName = "aws-auth"

const (
	svcOff = `{"loopholes":{"aws-auth":{"enabled":false}}}`
	svcOn  = `{"loopholes":{"aws-auth":{"enabled":true}}}`
)

func newDoorwayFixture(t *testing.T, boot, now, extraEnv string) *doorwayFixture {
	t.Helper()
	isolatePackModules(t)
	mod := filepath.Join(t.TempDir(), "aws-auth")
	if err := os.MkdirAll(mod, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := `{"name":"aws-auth","transport":"loopback-tls","lifecycle":"spawned","host_daemon":{"cmd":["/bin/true","{socket}"],"publishes":"socket"}}`
	if err := os.WriteFile(filepath.Join(mod, "manifest.jsonc"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	modules := []loopholes.PackModule{{Dir: mod, HostExecApproved: true}}
	loopholes.SetPackModules(modules)
	f := &doorwayFixture{spawn: &fakeSpawner{}}
	env := "YOLO_HOST_LOOPBACK=requested\nYOLO_CONTRACT_TAGS=" + launchContractTagsFor("podman", false) + "\n" + extraEnv
	f.o, f.out = applyFixture(t, boot, now, applyJail{running: true, env: env})
	loopholes.SetPackModules(modules)
	f.live = liveFixture(t, f.spawn)
	swapSeam(t, &keeperOwnsJailSeam, func(string) bool { return true })
	swapSeam(t, &callKeeperSeam, func(_ context.Context, _ string, req liveRequest) (liveReply, error) {
		f.calls = append(f.calls, req)
		if f.intercept != nil {
			if r, err, handled := f.intercept(req); handled {
				return r, err
			}
		}
		return f.live.serve(req), nil
	})
	inner := f.o.Exec
	f.o.Exec = func(argv []string, dir string, e []string, d time.Duration) ExecResult {
		if slices.Contains(argv, ProbeEndpointVerb) {
			if f.witness != nil {
				return f.witness()
			}
			name, cert := argv[slices.Index(argv, ProbeEndpointVerb)+1], argv[slices.Index(argv, "--cert-sha256")+1]
			ep, err := svcendpoint.Read(f.live.endpointFile(name))
			if err != nil || ep.CertSHA256() != cert {
				return ExecResult{Ran: true, RC: 1, Stderr: "no such endpoint"}
			}
			return ExecResult{Ran: true}
		}
		return inner(argv, dir, e, d)
	}
	answer(f.o, "y")
	return f
}

// configOf is the merged config an apply of o would load.
func configOf(t *testing.T, o *Options) *jsonx.OrderedMap {
	t.Helper()
	cfg, ok := o.loadAndValidateConfig()
	if !ok {
		t.Fatal("the fixture's config does not load")
	}
	return cfg
}

func (f *doorwayFixture) ops() (ops []string) {
	for _, c := range f.calls {
		ops = append(ops, c.Op)
	}
	return ops
}

func (f *doorwayFixture) drifted(t *testing.T) bool {
	t.Helper()
	_, drifted, ok, err := config.WorkspaceConfigDrift(f.o.Workspace, "podman-self")
	if err != nil || !ok {
		t.Fatalf("drift: ok=%v err=%v", ok, err)
	}
	return drifted
}

func (f *doorwayFixture) apply(t *testing.T, want int) string {
	t.Helper()
	f.out.Reset()
	if rc := f.o.configApply(false); rc != want {
		t.Fatalf("rc = %d, want %d\n%s\ncalls: %v", rc, want, f.out.String(), f.ops())
	}
	return f.out.String()
}

func TestConfigApplyStartsAndStopsABrokerLive(t *testing.T) {
	f := newDoorwayFixture(t, svcOff, svcOn, "")
	out := f.apply(t, 0)
	if !strings.Contains(out, "+ loopholes.aws-auth: applied now") || f.spawn.running() != 1 || !published(f.live, "aws-auth") {
		t.Fatalf("the broker did not start:\n%s", out)
	}
	if f.drifted(t) {
		t.Error("a proven broker's key was not folded")
	}
	writeWorkspaceConfig(t, f.o.Workspace, svcOff)
	answer(f.o, "y")
	out = f.apply(t, 0)
	if !strings.Contains(out, "- loopholes.aws-auth: applied now") || f.spawn.running() != 0 || published(f.live, "aws-auth") {
		t.Fatalf("the broker did not stop:\n%s", out)
	}
	if f.drifted(t) {
		t.Error("a stopped broker's key was not folded")
	}
}

// WHAT CANNOT CHANGE LIVE WAITS, saying why, and nothing is asked to start.
func TestALoopholeThatCannotStartLiveWaits(t *testing.T) {
	for _, c := range []struct {
		name, env, why string
		tune           func(t *testing.T, f *doorwayFixture)
	}{
		{"an older jail", "", oldJailNoDoorway, func(_ *testing.T, f *doorwayFixture) {
			inner := f.o.Exec
			f.o.Exec = func(argv []string, d string, e []string, to time.Duration) ExecResult {
				if len(argv) > 1 && argv[1] == "inspect" {
					return ExecResult{Ran: true, Stdout: podmanInspectFixture("YOLO_HOST_LOOPBACK=requested\nYOLO_CONTRACT_TAGS=" + launchContractTagsValue() + "\n")}
				}
				return inner(argv, d, e, to)
			}
		}},
		{"no keeper", "", keeperUnreachable, func(t *testing.T, _ *doorwayFixture) {
			swapSeam(t, &keeperOwnsJailSeam, func(string) bool { return false })
		}},
		{"started with the jail", "YOLO_SERVICE_AWS_AUTH_ENDPOINT=/run/yolo-services/aws-auth.endpoint\n", "it started with this jail", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newDoorwayFixture(t, svcOff, svcOn, c.env)
			if c.tune != nil {
				c.tune(t, f)
			}
			out := f.apply(t, 3)
			if !strings.Contains(out, "loopholes.aws-auth: at next restart") || !strings.Contains(out, c.why) {
				t.Errorf("want a restart line saying %q:\n%s", c.why, out)
			}
			if slices.Contains(f.ops(), liveOpActivate) || !f.drifted(t) {
				t.Errorf("ops %v, drifted %v; want no activation and a pending key", f.ops(), f.drifted(t))
			}
		})
	}
}

// A WITNESS THAT FAILS takes down exactly what this apply made, and leaves the key pending.
func TestAFailedWitnessRollsBackItsOwnActivation(t *testing.T) {
	f := newDoorwayFixture(t, svcOff, svcOn, "")
	f.witness = func() ExecResult { return ExecResult{Ran: true, RC: 1, Stderr: "connection refused"} }
	out := f.apply(t, 3)
	if !strings.Contains(out, "connection refused") || f.spawn.running() != 0 || !f.drifted(t) {
		t.Fatalf("running=%d drifted=%v:\n%s", f.spawn.running(), f.drifted(t), out)
	}
	last := f.calls[len(f.calls)-1]
	if last.Op != liveOpDeactivate || last.ActivationID == "" {
		t.Errorf("the rollback was %+v, want a deactivate naming its activation", last)
	}
}

// ROLLBACK ACTIVATION-ID MISMATCH: between the reply and the rollback another activation took the
// name. It is not this apply's to end, and the cleanup is not confirmed.
func TestARollbackNeverEndsAnotherActivation(t *testing.T) {
	f := newDoorwayFixture(t, svcOff, svcOn, "")
	f.witness = func() ExecResult {
		st := f.live.status()
		f.live.deactivate(context.Background(), "aws-auth", st.Active[0].ActivationID)
		f.live.activate(context.Background(), reqB, liveSpec("aws-auth", `{"other":1}`))
		return ExecResult{Ran: true, RC: 1, Stderr: "stale"}
	}
	out := f.apply(t, 3)
	if f.spawn.running() != 1 || !published(f.live, "aws-auth") {
		t.Errorf("the other activation was ended:\n%s", out)
	}
	if !strings.Contains(out, "cleanup is unconfirmed") {
		t.Errorf("a mismatch was reported as a confirmed cleanup:\n%s", out)
	}
}

// AN ESTABLISHED BROKER SURVIVES: one the record names is not taken down by a witness that failed.
func TestAnEstablishedBrokerSurvivesAFailedWitness(t *testing.T) {
	f := newDoorwayFixture(t, svcOn, svcOn, "")
	run := &applyRun{cfg: configOf(t, f.o), rt: "podman", cname: f.o.jailName()}
	spec, err := f.o.liveSpecFor(run, "aws-auth")
	if err != nil {
		t.Fatal(err)
	}
	if r := f.live.activate(context.Background(), reqA, *spec); !r.OK {
		t.Fatal(r)
	}
	f.witness = func() ExecResult { return ExecResult{Ran: true, RC: 1, Stderr: "busy"} }
	c := &applyChange{kind: changeBrokerOn, broker: "aws-auth"}
	if err := f.o.applyStep(run, c, time.Now().Add(time.Minute)); err == nil || !strings.Contains(err.Error(), "left alone") {
		t.Errorf("err = %v", err)
	}
	if f.spawn.running() != 1 || !published(f.live, "aws-auth") {
		t.Error("the established broker was taken down")
	}
}

// THE LOST REPLY is ended by a cancel of its own request ID. A status, however empty, is never the
// answer.
func TestALostActivationReplyIsCanceledNeverAssumed(t *testing.T) {
	for _, committed := range []bool{true, false} {
		f := newDoorwayFixture(t, svcOff, svcOn, "")
		f.intercept = func(req liveRequest) (liveReply, error, bool) {
			if req.Op != liveOpActivate {
				return liveReply{}, nil, false
			}
			if committed {
				f.live.serve(req)
			}
			return liveReply{}, errors.New("connection reset"), true
		}
		out := f.apply(t, 3)
		i := slices.Index(f.ops(), liveOpActivate)
		if i+1 >= len(f.calls) || f.calls[i+1].Op != liveOpCancel || f.calls[i+1].RequestID != f.calls[i].RequestID {
			t.Fatalf("after the lost reply came %v, want a cancel of the same request", f.ops()[i:])
		}
		if f.spawn.running() != 0 || !f.drifted(t) || strings.Contains(out, "unconfirmed") {
			t.Errorf("committed=%v: running=%d drifted=%v\n%s", committed, f.spawn.running(), f.drifted(t), out)
		}
		// The request itself, arriving now, is refused.
		if r := f.live.serve(f.calls[i]); r.OK {
			t.Errorf("the lost request was admitted after its cancel: %+v", r)
		}
	}
}

// AN UNCONFIRMED CLEANUP is loud, recorded, and finished by the next apply.
func TestAnUnconfirmedCleanupIsRecordedAndTheNextApplyFinishesIt(t *testing.T) {
	f := newDoorwayFixture(t, svcOff, svcOn, "")
	f.intercept = func(req liveRequest) (liveReply, error, bool) {
		switch req.Op {
		case liveOpActivate:
			f.live.serve(req)
			return liveReply{}, errors.New("connection reset"), true
		case liveOpCancel:
			return liveReply{}, context.DeadlineExceeded, true
		}
		return liveReply{}, nil, false
	}
	out := f.apply(t, 3)
	for _, want := range []string{"cleanup is unconfirmed", "may still be running", "yolo config apply", "yolo stop"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
	read, err := jailhistory.Read(f.o.Workspace)
	if err != nil {
		t.Fatal(err)
	}
	events := read.Events
	if !slices.ContainsFunc(events, func(e jailhistory.Event) bool {
		return e.Kind == jailhistory.KindBrokerCleanupUnconfirmed && e.Name == "aws-auth" && e.Key != "" && e.Next != ""
	}) {
		t.Errorf("the history does not record it: %+v", events)
	}
	if n := LiveBrokerReport(f.o.Workspace, f.o.jailName(), f.o.Exec, nil); !n.Ready || !slices.Equal(n.Unrecorded, []string{"aws-auth"}) {
		t.Errorf("yolo check would report %+v, want aws-auth unrecorded", n)
	}

	// The config goes back, so no key asks for aws-auth: the orphan is still found and ended.
	f.intercept = nil
	writeWorkspaceConfig(t, f.o.Workspace, svcOff)
	answer(f.o, "y")
	out = f.apply(t, 0)
	if f.spawn.running() != 0 || published(f.live, "aws-auth") || !strings.Contains(out, "host service aws-auth") {
		t.Errorf("the orphan was not reconciled: running=%d\n%s", f.spawn.running(), out)
	}
}

// AN ACTIVATION STILL STARTING from an apply that died is canceled by its request ID.
func TestAnOrphanStillStartingIsCanceled(t *testing.T) {
	f := newDoorwayFixture(t, svcOff, svcOff, "")
	f.spawn.entered, f.spawn.gate = make(chan string, 1), make(chan struct{})
	ended := make(chan liveReply, 1)
	go func() { ended <- f.live.activate(context.Background(), reqA, liveSpec("aws-auth", `{}`)) }()
	<-f.spawn.entered
	f.intercept = func(req liveRequest) (liveReply, error, bool) {
		if req.Op == liveOpCancel {
			close(f.spawn.gate)
		}
		return liveReply{}, nil, false
	}
	out := f.apply(t, 0)
	<-ended
	if f.spawn.running() != 0 || published(f.live, "aws-auth") {
		t.Errorf("the orphan outlived the apply:\n%s", out)
	}
}

// THE CLEANUP HAS A BUDGET OF ITS OWN: the step's deadline has passed, and the cancel still runs.
func TestCleanupDoesNotInheritTheStepsSpentDeadline(t *testing.T) {
	f := newDoorwayFixture(t, svcOff, svcOn, "")
	inner := callKeeperSeam
	var cleanup time.Duration
	callKeeperSeam = func(ctx context.Context, cname string, req liveRequest) (liveReply, error) {
		if req.Op == liveOpActivate {
			_, _ = inner(ctx, cname, req)
			return liveReply{}, context.DeadlineExceeded
		}
		if req.Op == liveOpCancel {
			if err := ctx.Err(); err != nil {
				return liveReply{}, err
			}
			d, _ := ctx.Deadline()
			cleanup = time.Until(d)
		}
		return inner(ctx, cname, req)
	}
	run := &applyRun{cfg: configOf(t, f.o), rt: "podman", cname: f.o.jailName()}
	c := &applyChange{kind: changeBrokerOn, broker: "aws-auth"}
	err := f.o.applyStep(run, c, time.Now().Add(-time.Second))
	var step *brokerStepError
	if !errors.As(err, &step) || step.unconfirmed || cleanup <= 0 || f.spawn.running() != 0 {
		t.Errorf("err=%v cleanup budget=%v running=%d", err, cleanup, f.spawn.running())
	}
}

// stopTimesOut makes every deactivate and cancel of the fixture's keeper run out of time, the way a
// broker that has not exited at its deadline does: the keeper answers with its own refusal, and its
// entry stays listed as ending.
func stopTimesOut(f *doorwayFixture) func(req liveRequest) (liveReply, error, bool) {
	return func(req liveRequest) (liveReply, error, bool) {
		switch req.Op {
		case liveOpDeactivate:
			return f.live.deactivate(expired(), req.Name, req.ActivationID), nil, true
		case liveOpCancel:
			return f.live.cancelActivation(expired(), req.Name, req.RequestID), nil, true
		}
		return liveReply{}, nil, false
	}
}

// cleanupRecorded says the history of workspace ws records an unconfirmed cleanup of name.
func cleanupRecorded(t *testing.T, ws, name string) bool {
	t.Helper()
	read, err := jailhistory.Read(ws)
	if err != nil {
		t.Fatal(err)
	}
	return slices.ContainsFunc(read.Events, func(e jailhistory.Event) bool {
		return e.Kind == jailhistory.KindBrokerCleanupUnconfirmed && e.Name == name
	})
}

// rollbackWhoseStopTimedOut is a config that asks for aws-auth, whose witness fails, and whose
// rollback stop ran out of time: the keeper still lists the broker as ending, and the key is pending.
func rollbackWhoseStopTimedOut(t *testing.T) *doorwayFixture {
	t.Helper()
	f := newDoorwayFixture(t, svcOff, svcOn, "")
	f.spawn.stuck = true
	f.witness = func() ExecResult { return ExecResult{Ran: true, RC: 1, Stderr: "connection refused"} }
	f.intercept = stopTimesOut(f)
	f.apply(t, 3)
	st := f.live.status()
	if len(st.Active) != 1 || !st.Active[0].Ending || !f.drifted(t) || !cleanupRecorded(t, f.o.Workspace, "aws-auth") {
		t.Fatalf("want one ending broker, a pending key and cleanup_unconfirmed: active=%+v drifted=%v",
			st.Active, f.drifted(t))
	}
	return f
}

// THE NEXT APPLY FINISHES AN ENDING STOP BY ACTIVATION ID, then activates the name again, proves it
// from inside the jail, and folds the key, although the config asks for the broker the same way as
// before.
func TestAnEndingRollbackIsFinishedByActivationIDBeforeTheNameActivates(t *testing.T) {
	f := rollbackWhoseStopTimedOut(t)
	ending := f.live.status().Active[0]
	f.spawn.brokers[0].die() // the process has exited by now
	f.intercept, f.witness, f.calls = nil, nil, nil
	answer(f.o, "y")
	out := f.apply(t, 0)
	d, a := slices.Index(f.ops(), liveOpDeactivate), slices.Index(f.ops(), liveOpActivate)
	if d < 0 || a < 0 || d > a || f.calls[d].ActivationID != ending.ActivationID {
		t.Fatalf("ops %v, want a deactivate of %s before the activation:\n%s", f.ops(), ending.ActivationID, out)
	}
	if f.spawn.running() != 1 || !published(f.live, "aws-auth") || f.drifted(t) {
		t.Errorf("running=%d published=%v drifted=%v:\n%s", f.spawn.running(), published(f.live, "aws-auth"), f.drifted(t), out)
	}
}

// AN INCOMPLETE EARLIER STOP keeps the name unactivated: apply says so with its next step, records
// the unconfirmed cleanup again, and leaves the ending broker listed.
func TestAnIncompleteEarlierStopNeverActivatesTheName(t *testing.T) {
	f := rollbackWhoseStopTimedOut(t)
	f.witness = nil
	answer(f.o, "y")
	f.calls = nil
	out := f.apply(t, 3)
	if slices.Contains(f.ops(), liveOpActivate) || f.spawn.running() != 1 || !f.live.status().Active[0].Ending {
		t.Errorf("ops %v: the name was activated over an incomplete stop:\n%s", f.ops(), out)
	}
	for _, want := range []string{"aws-auth", "yolo config apply", "yolo stop"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
	if !cleanupRecorded(t, f.o.Workspace, "aws-auth") || !f.drifted(t) {
		t.Errorf("cleanup_unconfirmed was not recorded again, or the key folded")
	}
}

// A RECORDED BROKER turned off whose stop timed out, then turned back on: apply plans its restart
// rather than finding nothing to apply, and the broker runs again with its key folded.
func TestATurnedOffBrokerWhoseStopTimedOutIsRestartedWhenTurnedBackOn(t *testing.T) {
	f := newDoorwayFixture(t, svcOn, svcOff, "")
	f.spawn.stuck = true
	if r := f.live.activate(context.Background(), reqA, liveSpec("aws-auth", `{}`)); !r.OK {
		t.Fatal(r)
	}
	f.intercept = stopTimesOut(f)
	f.apply(t, 3)
	if f.spawn.running() != 1 || !f.drifted(t) || !cleanupRecorded(t, f.o.Workspace, "aws-auth") {
		t.Fatalf("the stop was not left incomplete: running=%d drifted=%v", f.spawn.running(), f.drifted(t))
	}

	writeWorkspaceConfig(t, f.o.Workspace, svcOn)
	f.spawn.brokers[0].die()
	f.intercept, f.calls = nil, nil
	answer(f.o, "y")
	out := f.apply(t, 0)
	if strings.Contains(out, "Nothing to apply") || !strings.Contains(out, "+ loopholes.aws-auth: applied now") {
		t.Fatalf("apply found nothing to do for an ending broker:\n%s", out)
	}
	d, a := slices.Index(f.ops(), liveOpDeactivate), slices.Index(f.ops(), liveOpActivate)
	if d < 0 || a < 0 || d > a {
		t.Errorf("ops %v, want the ending stop finished before the activation", f.ops())
	}
	if f.spawn.running() != 1 || !published(f.live, "aws-auth") || f.drifted(t) {
		t.Errorf("running=%d published=%v drifted=%v:\n%s", f.spawn.running(), published(f.live, "aws-auth"), f.drifted(t), out)
	}
}
