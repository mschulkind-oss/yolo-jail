package ghbroker

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/approvalwait"
	"github.com/mschulkind-oss/yolo-jail/internal/brokeraudit"
	"github.com/mschulkind-oss/yolo-jail/internal/brokercore"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerlock"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerpolicy"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// RequiredDelivery is the host-side visibility path for a pending request. The background
// broker log points to the existing host yolo approve command; a configured on_request hook
// may complement it, but manual host approval is always available.
type RequiredDelivery interface {
	Ready() bool
	Request(context.Context, brokerstore.Request) error
}

type logRequestDelivery struct {
	log io.Writer
}

func (d *logRequestDelivery) Ready() bool { return d != nil && d.log != nil }

func (d *logRequestDelivery) Request(ctx context.Context, q brokerstore.Request) error {
	if !d.Ready() {
		return errors.New("host broker log is unavailable")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	_, err := fmt.Fprintf(d.log, "github-broker: request %s is pending; run `yolo approve %s` on the host\n", q.ID, q.ID)
	return err
}

// StoreAudit is the github store's required audit hook (brokercore.StoreAudit).
func StoreAudit(log *brokeraudit.Log) func(context.Context, string, brokerstore.Request, brokerstore.Grant) error {
	return brokercore.StoreAudit(log, Source)
}
func (b *Broker) exactGrantGate(ctx context.Context, invocation brokerstore.Request) brokerstore.Revalidate {
	return func(parent brokerstore.Request) (brokerstore.Policy, error) {
		if err := ctx.Err(); err != nil {
			return brokerstore.Policy{}, err
		}
		if !brokerstore.SameWorkspace(parent.Workspace, invocation.Workspace) {
			return brokerstore.Policy{}, errors.New("the approval belongs to another workspace")
		}
		// Grants are held by workspace, not by the jail/start that filed their parent. Recheck
		// that parent under the current invocation's live holder, then check the actual argv.
		held := parent
		held.Jail, held.Start, held.LaunchID, held.Workspace = invocation.Jail, invocation.Start, invocation.LaunchID, invocation.Workspace
		if _, err := b.authority.Revalidate(held); err != nil {
			return brokerstore.Policy{}, fmt.Errorf("the approval's own request no longer passes this launch's approved scope and policy (%w). Run the command again to file a new request", err)
		}
		return b.authority.Revalidate(invocation)
	}
}

func (b *Broker) windowWithScope(parentCtx context.Context, fs *factSession, req Request, jail string, scope Scope, stdout, stderr func([]byte), ev *brokeraudit.Event) (int, string) {
	decideCtx, cancelDecide := b.budget(parentCtx, decideBudget)
	defer cancelDecide()
	if b.delivery == nil || !b.delivery.Ready() {
		return ExitNoPerm, "The broker cannot send the human a request or receive their answer right now, so nothing ran. Ask the user to run the command on the host."
	}
	if b.authority == nil || b.store == nil || b.store.Audit == nil || (b.runner == nil && b.execute == nil) {
		return ExitUnavailable, "The broker on the host cannot check, record or run this command right now, so nothing ran. Restart the jail so its broker starts again."
	}
	d, p, err := b.authority.Classify(req.Argv, req.Repo)
	if err != nil {
		return ExitNoPerm, err.Error()
	}
	// Both act and evaluate enter the same pre-effect decision function. The effectful
	// transaction below still revalidates the live launch and exact request before dispatch.
	assessment := b.evaluateWrite(decideCtx, fs, req, jail, d, p)
	inputsDigest := ghInputsDigest(jail, d, p, scope, req.Stdin, b.runner != nil, false, assessment.facts)
	b.checkPredictionDivergence(decideCtx, jail, d.Argv, d.Repos, d.Set, req.Stdin, inputsDigest, assessment.Verdict)
	if len(assessment.facts.candidates) > 0 && fs.sends == 0 {
		ev.Candidates = slices.Clone(assessment.facts.candidates)
	} else if assessment.facts.withheldFact && fs.sends == 0 {
		ev.Candidates = []string{withheldCellOf(targetOf(d.Argv, d.Repos))}
	}
	if assessment.Verdict == "refused" && (assessment.facts.limitExceeded || assessment.facts.refused) {
		return ExitNoPerm, assessment.Rule
	}
	if assessment.Verdict == "refused" && strings.Contains(assessment.Rule, "unavailable") {
		return ExitUnavailable, assessment.Rule + "; restart the host broker"
	}
	if d.Outcome == OutcomeStanding {
		code := ExitTempFail
		err := brokerlock.WithTransactionContext(decideCtx, b.store.Dir, func() error {
			if err := decideCtx.Err(); err != nil {
				return err
			}
			if jail != paths.JailShortHash(b.authority.scope.Container) || b.startID != b.authority.start {
				return errors.New("the broker that checked this command is no longer this jail's broker")
			}
			current, _, err := b.authority.Classify(req.Argv, req.Repo)
			if err != nil {
				return err
			}
			if current.Outcome != OutcomeStanding || current.Set != d.Set {
				return errors.New("the policy for this command changed while it was being checked")
			}
			if err := b.audit.RequiredContext(decideCtx, brokeraudit.Event{Event: "standing-authorized", Service: Source, Jail: jail, Workspace: b.workspace, Argv: current.Argv, Repo: strings.Join(current.Repos, ","), Set: current.Set, Outcome: "authorized-before-dispatch"}); err != nil {
				return err
			}
			if err := decideCtx.Err(); err != nil {
				return err
			}
			code = b.dispatch(decideCtx, req, current, stdout, stderr, ev)
			return nil
		})
		if err != nil {
			return ExitUnavailable, "The broker could not check or record this command (" + err.Error() + "), so nothing ran. Run the command again; if it fails again, ask the human to run `yolo check` on the host."
		}
		return code, ""
	}
	// The decision facts above determine whether this write reaches the covered-write effects.
	// A non-covering fact read is not repeated after the decision; merged-item cleanup is the
	// existing act-only consequence of that fact.
	t := targetOf(d.Argv, d.Repos)
	var pendingNotice string
	emitPendingNotice := func() {
		if pendingNotice != "" {
			stderr([]byte(pendingNotice))
			pendingNotice = ""
		}
	}
	if assessment.Verdict == "runs" {
		if assessment.facts.merged {
			_, _ = b.store.EndWorkingResource(b.workspace, t.storeRepo(), t.resource(), endReasonOf(assessment.facts.closedItem),
				mergedEndKinds()...)
		}
		if code, msg, ok := b.coveredWrite(decideCtx, fs, req, jail, d, t, stdout, stderr, ev, &assessment.facts); ok {
			return code, msg
		}
	} else if assessment.Verdict == "asks" {
		pendingNotice = assessment.message
		if assessment.endMerged || assessment.endClosed {
			_, _ = b.store.EndWorkingResource(b.workspace, t.storeRepo(), t.resource(), endReasonOf(assessment.endClosed),
				mergedEndKinds()...)
		}
	}
	sum := sha256.Sum256(req.Stdin)
	q := brokerstore.Request{Jail: jail, Start: b.startID, Workspace: b.workspace, LaunchID: b.authority.scope.LaunchID, Launch: b.jailLaunchID(), Argv: d.Argv, Repo: strings.Join(d.Repos, ","), Set: d.Set, Policy: p, StdinDigest: hex.EncodeToString(sum[:])}
	if assessment.facts.withheldFact || assessment.facts.role == brokerstore.RoleWithheldWrite {
		cell := withheldCellOf(t)
		if len(assessment.facts.candidates) > 0 {
			cell = assessment.facts.candidates[0]
		}
		q.CallWrites = []brokerstore.CallWrite{{
			Cell:       cell,
			Chain:      storeRepoChain(t.Repo),
			Role:       brokerstore.RoleWithheldWrite,
			Candidates: slices.Clone(assessment.facts.candidates),
		}}
		if assessment.facts.boundReadAsk {
			q.CallReads = []brokerstore.CallRead{{Cell: "", Chain: storeRepoChain(t.Repo)}}
		}
	}
	q.Digest = brokerstore.CommandDigest(q)
	var heldRunRead *HeldRun
	if approval, ok := approveRunOf(d.Argv, t); ok {
		// Best effort: a failed read leaves the description saying it could not read the run.
		if run, err := b.readRun(decideCtx, fs, t.Repo, approval); err == nil {
			heldRunRead = &run
		}
	}
	q.About = aboutOf(d.Argv, t, heldRunRead)
	ev.CommandDigest, ev.StdinDigest = q.Digest, q.StdinDigest
	// run spends a grant through consume and, when one covers the command, dispatches it under
	// the store's lock and reports its exit.
	run := func(phaseCtx context.Context, dispatchedOut *bool, consume func(dispatch func() error) (brokerstore.Grant, bool, error)) (bool, int, string) {
		if phaseCtx.Err() != nil {
			return true, ExitTempFail, "caller disconnected or broker stopped; nothing ran; run the same command again: a grant approved for it is kept across a broker or jail restart and covers the retry"
		}
		code := ExitTempFail
		refusedAfterSpend := false
		refusedMsg := ""
		var captured bytes.Buffer
		used, ok, err := consume(func() error {
			if assessment.facts.boundReadAsk {
				// Spend happens at the first fact send with no refund if the resolved real cell refuses.
				fs.authorizedReads = true
				if b.resolveInjectedCell != nil {
					resolvedCell, resErr := b.resolveInjectedCell(phaseCtx, fs, t.Repo)
					if resErr != nil {
						refusedAfterSpend = true
						refusedMsg = resErr.Error()
						return nil
					}
					if pol, polErr := b.livePolicy(t.Repo); polErr == nil {
						dec := pol.Decide([]brokerpolicy.Operation{{Source: Source, Cell: resolvedCell, Kind: brokerpolicy.Write, Chain: repoChain(t.Repo)}}, b.workspace, nil)
						if dec.Decision == brokerpolicy.Refuse {
							refusedAfterSpend = true
							refusedMsg = fmt.Sprintf("resolved cell %s is refused", resolvedCell)
							return nil
						}
					}
				}
			}
			if dispatchedOut != nil {
				*dispatchedOut = true
			}
			code = b.dispatch(phaseCtx, req, d, captureInto(&captured, stdout), stderr, ev)
			return nil
		})
		if ok {
			ev.Request, ev.Grant = used.Request, used.ID
		}
		if err != nil {
			return true, ExitUnavailable, "The broker could not check or record this write (" + err.Error() + "), so nothing ran. Run the command again; if it fails again, ask the human to run `yolo check` on the host."
		}
		if !ok {
			return false, 0, ""
		}
		if refusedAfterSpend {
			ev.Outcome = "refused"
			return true, ExitNoPerm, refusedMsg
		}
		if code == ghExitAuth {
			return true, ExitUnavailable, noHostLogin
		}
		// What an Allow once created joins the working set by that grant; a merge it ran ends
		// the PR's entry.
		b.afterWrite(t, d.Argv, code, captured.Bytes(), used.ID, stderr)
		return true, code, ""
	}
	// Spending and filing are one transaction: an answer landing between them would allow a
	// request no longer joined, leaving its grant unspent and this command waiting on a new one.
	decideGate := b.exactGrantGate(decideCtx, q)
	var filed brokerstore.Request
	var filing *brokerstore.FilingError
	var preWaitDispatched bool
	if ok, code, msg := run(decideCtx, &preWaitDispatched, func(dispatch func() error) (brokerstore.Grant, bool, error) {
		used, ok, f, err := b.store.SpendExactOrFileContext(decideCtx, q, decideGate, dispatch)
		filed = f
		if errors.As(err, &filing) {
			return used, false, nil
		}
		return used, ok, err
	}); ok {
		if !preWaitDispatched {
			emitPendingNotice()
		}
		return code, msg
	}
	q = filed
	if filing != nil {
		emitPendingNotice()
		err := filing.Err
		var limit *brokerstore.PendingLimitError
		if errors.As(err, &limit) {
			return ExitTempFail, approvalwait.PendingLimitMessage(limit.Requests)
		}
		if id, ok := brokerstore.IsLapsedAllow(err); ok {
			return ExitNoPerm, lapsedMessage(id)
		}
		var denial *brokerstore.DenialCooldownError
		if errors.As(err, &denial) {
			return ExitNoPerm, approvalwait.DenialMessage(denial.Request, denial.Until)
		}
		return ExitUnavailable, "The broker could not file a request for the human (" + err.Error() + "), so nothing ran. Ask the human to run `yolo check` on the host, which names what is wrong, then run this command again."
	}
	ev.Request = q.ID
	if err = b.delivery.Request(parentCtx, q); err != nil {
		emitPendingNotice()
		return ExitTempFail, fmt.Sprintf("Request %s is waiting, but the human was not notified. Ask them to run `yolo approve %s` on the host.", q.ID, q.ID)
	}
	status, err := b.waitStatus(parentCtx, jail, q.ID)
	if err != nil {
		emitPendingNotice()
		return ExitTempFail, pendingMessage(t, d.Argv, q.ID, b.notifierNote(jail, q.ID))
	}
	if status.State != "allowed" {
		emitPendingNotice()
		return ExitNoPerm, fmt.Sprintf("Request %s is %s, so nothing ran. Ask the human before you try it again.", q.ID, status.State)
	}
	// Post-answer execution gets a fresh 30 s execution budget on parentCtx without
	// inheriting the decide budget's remainder deadline.
	cancelDecide()
	execCtx, cancelExec := b.budget(parentCtx, executeBudget)
	defer cancelExec()
	execGate := b.exactGrantGate(execCtx, q)
	if ok, code, msg := run(execCtx, nil, func(dispatch func() error) (brokerstore.Grant, bool, error) {
		return b.store.ConsumeExactDispatchContext(execCtx, b.workspace, jail, d.Set, q.Digest, execGate, dispatch)
	}); ok {
		if code == 0 && msg == "" {
			stderr(approvalConfirmedMessage(q.ID))
		}
		return code, naming(q.ID, msg)
	}
	// Answered with `--add` or `--for`: no command grant, but an entry on the resource now.
	if code, msg, ok := b.coveredWrite(execCtx, fs, req, jail, d, t, stdout, stderr, ev, nil); ok {
		if code == 0 && msg == "" {
			stderr(approvalConfirmedMessage(q.ID))
		}
		return code, naming(q.ID, msg)
	}
	emitPendingNotice()
	return ExitNoPerm, allowedUncoveredMessage(q.ID)
}

func (b *Broker) holdAndRunRead(parentCtx context.Context, req Request, jail string, d Decision, stdout, stderr func([]byte), ev *brokeraudit.Event) (int, string) {
	decideCtx, cancelDecide := b.budget(parentCtx, decideBudget)
	defer cancelDecide()
	if b.delivery == nil || !b.delivery.Ready() || b.authority == nil || b.store == nil || b.store.Audit == nil {
		return ExitUnavailable, "The broker cannot file a request for the human right now, so nothing ran. Restart the jail so its broker starts again."
	}
	repo := firstRepo(d.Repos)
	sum := sha256.Sum256(req.Stdin)
	q := brokerstore.Request{
		Jail:        jail,
		Start:       b.startID,
		Workspace:   b.workspace,
		LaunchID:    b.authority.scope.LaunchID,
		Argv:        d.Argv,
		Repo:        strings.Join(d.Repos, ","),
		Set:         d.Set,
		Policy:      brokerstore.Policy{Window: brokerstore.TimedGrantDefault, MaxWindow: 12 * time.Hour, Uses: 1},
		StdinDigest: hex.EncodeToString(sum[:]),
		About:       brokerstore.About{Headline: "read GitHub repository " + repo, Target: repo},
		CallReads:   []brokerstore.CallRead{{Cell: "", Chain: storeRepoChain(repo)}},
	}
	q.Digest = brokerstore.CommandDigest(q)
	ev.CommandDigest, ev.StdinDigest = q.Digest, q.StdinDigest
	gate := b.exactGrantGate(decideCtx, q)
	runRead := func(phaseCtx context.Context, consume func(dispatch func() error) (brokerstore.Grant, bool, error)) (bool, int, string) {
		if phaseCtx.Err() != nil {
			return true, ExitTempFail, "caller disconnected or broker stopped; nothing ran"
		}
		code := ExitTempFail
		used, ok, err := consume(func() error {
			if b.runner == nil && b.execute == nil {
				return nil
			}
			code = b.dispatch(phaseCtx, req, d, stdout, stderr, ev)
			return nil
		})
		if ok {
			ev.Request, ev.Grant = used.Request, used.ID
		}
		if err != nil {
			return true, ExitUnavailable, "authorization or required audit failed: " + err.Error()
		}
		if !ok {
			return false, 0, ""
		}
		if code == ghExitAuth {
			return true, ExitUnavailable, noHostLogin
		}
		return true, code, ""
	}
	var filed brokerstore.Request
	var filing *brokerstore.FilingError
	if ok, code, msg := runRead(decideCtx, func(dispatch func() error) (brokerstore.Grant, bool, error) {
		used, ok, f, err := b.store.SpendExactOrFileContext(decideCtx, q, gate, dispatch)
		filed = f
		if errors.As(err, &filing) {
			return used, false, nil
		}
		return used, ok, err
	}); ok {
		return code, msg
	}
	q = filed
	if filing != nil {
		return ExitTempFail, filing.Err.Error()
	}
	ev.Request = q.ID
	if err := b.delivery.Request(parentCtx, q); err != nil {
		return ExitTempFail, fmt.Sprintf("Request %s is waiting, but the human was not notified. Ask them to run `yolo approve %s` on the host.", q.ID, q.ID)
	}
	status, err := b.waitStatus(parentCtx, jail, q.ID)
	if err != nil {
		return ExitTempFail, fmt.Sprintf("github-broker: %s is pending; run `yolo approve %s` on the host", q.ID, q.ID)
	}
	if status.State != "allowed" {
		return ExitNoPerm, fmt.Sprintf("Request %s is %s, so nothing ran. Ask the human before you try it again.", q.ID, status.State)
	}
	cancelDecide()
	execCtx, cancelExec := b.budget(parentCtx, executeBudget)
	defer cancelExec()
	execGate := b.exactGrantGate(execCtx, q)
	if ok, code, msg := runRead(execCtx, func(dispatch func() error) (brokerstore.Grant, bool, error) {
		return b.store.ConsumeExactDispatchContext(execCtx, b.workspace, jail, d.Set, q.Digest, execGate, dispatch)
	}); ok {
		if code == 0 && msg == "" {
			stderr(approvalConfirmedMessage(q.ID))
		}
		return code, naming(q.ID, msg)
	}
	if dec, _, by, _, err := b.decideRead(execCtx, repo); err == nil && dec == brokerpolicy.Run {
		if b.runner == nil && b.execute == nil {
			return ExitUnavailable, "host gh is unavailable"
		}
		ev.Set, ev.Grant = setTimed, by
		code := b.dispatch(execCtx, req, d, stdout, stderr, ev)
		if code == 0 {
			stderr(approvalConfirmedMessage(q.ID))
		}
		return code, ""
	}
	return ExitNoPerm, allowedUncoveredMessage(q.ID)
}

func approvalConfirmedMessage(id string) []byte {
	return []byte(fmt.Sprintf("github-broker: request %s was approved by the human; command ran and succeeded (exit 0).\n", id))
}

// naming is msg, a refusal after request id was filed, led by id when msg does not already
// name it, so the agent can relay which request it concerns; "" stays "".
func naming(id, msg string) string {
	if msg == "" || strings.Contains(msg, id) {
		return msg
	}
	return id + ": " + msg
}

// allowedUncoveredMessage is the refusal when the host allowed request id but this broker
// finds no grant or working-set entry of that answer covering the command: the answer was
// revoked or ran out first, or it was recorded by a yolo newer than this running broker, which
// cannot read it. Nothing ran, and a new run files a new request.
func allowedUncoveredMessage(id string) string {
	return "The human allowed " + id + ", but the approval no longer covers this command: it was revoked or has expired. " +
		"Nothing ran. Run the same command again to file a new request, and ask the human to run " +
		"`yolo approve <its id>` on the host. If this happens again right after they answer, restart the jail so it " +
		"runs the host's current yolo."
}

// notifierNote is a sentence for the agent when the user's on_request failed for request
// id, "" otherwise. It says only that it failed, never its output.
func (b *Broker) notifierNote(jail, id string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if q, err := b.store.StatusContext(ctx, jail, b.startID, id); err == nil && q.HookFailure != "" {
		return NotifierFailed
	}
	return ""
}

// NotifierFailed is what the agent is told when the user's on_request failed for its
// request.
const NotifierFailed = "; the user's notifier failed, so they may not have seen this request: tell them to run `yolo approve` on the host"

// waitStatus polls request id until it is answered, the wait limit passes, or ctx ends. The
// limit bounds the wait for an answer, never a read: each status read runs under ctx alone,
// so an answer already recorded is returned even when the read itself outlasts the limit
// (a slow store on a loaded host). A limit that passes while the request is still pending
// returns context.DeadlineExceeded.
func (b *Broker) waitStatus(ctx context.Context, jail, id string) (brokerstore.Request, error) {
	limit := holdBudget
	if b.waitLimit > 0 && b.waitLimit < limit {
		limit = b.waitLimit
	}
	timers := b.timers
	if timers.Expire == nil || timers.Poll == nil {
		timers = realHoldTimers()
	}
	expired, stopExpire := timers.Expire(limit)
	defer stopExpire()
	tick, stopTick := timers.Poll()
	defer stopTick()
	for {
		q, err := b.store.StatusContext(ctx, jail, b.startID, id)
		if err != nil {
			return q, err
		}
		if q.State != "pending" {
			return q, nil
		}
		select {
		case <-ctx.Done():
			return q, ctx.Err()
		case <-expired:
			if last, err := b.store.StatusContext(ctx, jail, b.startID, id); err == nil && last.State != "pending" {
				return last, nil
			}
			return q, context.DeadlineExceeded
		case <-tick:
		}
	}
}
func (b *Broker) requestStatus(ctx context.Context, req Request, jail string, stdout, stderr func([]byte)) int {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if b.store == nil || b.authority == nil {
		stderr([]byte("github-broker: status unavailable; restart the broker on the host\n"))
		return ExitUnavailable
	}
	if _, err := b.authority.live(); err != nil {
		stderr([]byte("github-broker: " + err.Error() + "; relaunch the jail\n"))
		return ExitNoPerm
	}
	var q brokerstore.Request
	var err error
	if req.Operation == "wait" {
		q, err = b.waitStatus(ctx, jail, req.RequestID)
	} else {
		q, err = b.store.StatusContext(ctx, jail, b.startID, req.RequestID)
	}
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			return ExitTempFail
		}
		stderr([]byte("github-broker: request not found for this jail; run `yolo approve` on the host\n"))
		return ExitNoPerm
	}
	stdout([]byte(q.ID + " " + q.State + "\n"))
	if q.State == "pending" && q.HookFailure != "" {
		stderr([]byte("github-broker: " + strings.TrimPrefix(NotifierFailed, "; ") + "\n"))
	}
	switch q.State {
	case "allowed":
		return 0
	case "pending":
		return ExitTempFail
	default:
		return ExitNoPerm
	}
}

func (b *Broker) dispatch(ctx context.Context, req Request, d Decision, stdout, stderr func([]byte), ev *brokeraudit.Event) int {
	if req.writeDeadline != nil {
		if deadline, ok := ctx.Deadline(); ok {
			req.writeDeadline(deadline)
		}
		stop := context.AfterFunc(ctx, func() { req.writeDeadline(time.Now()) })
		defer stop()
	}
	var stdin []byte
	if d.ReadsStdin {
		stdin = req.Stdin
		if stdin == nil {
			stdin = []byte{}
		}
	}
	var res RunResult
	if b.execute != nil {
		res = b.execute(ctx, d.Argv, stdin, stdout, stderr)
	} else {
		res = b.runner.RunContext(ctx, d.Argv, stdin, stdout, stderr)
	}
	ev.Outcome = "ran"
	ev.BytesOut = res.BytesOut
	ev.Redactions = res.Redactions
	return res.Exit
}
