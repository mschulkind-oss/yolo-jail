package callbroker

import (
	"context"
	"errors"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/brokeraudit"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
)

// boundWrite keeps Evaluate read-only and puts filing, standing coverage,
// exact-once spending and the original host CLI invocation behind one store
// transaction. There is no external CLI rollback guarantee after dispatch.
func (h *CLIHandler) boundWrite(ctx context.Context, op string, q brokerstore.Request, call Classification, predicted Verdict, decided bundleDecision, stdin []byte) (Verdict, CLIResult, error) {
	verdict, result, err := h.boundWriteDecided(ctx, op, q, call, predicted, decided, stdin)
	// Extraction runs after the store transaction that spent the answer has returned: it
	// records a working-set entry through the store, which would wait on that same lock.
	if op == "act" && err == nil && verdict.Verdict == "runs" {
		joinCtx := ctx
		if se := streamExecutionOf(ctx); se != nil {
			joinCtx = se.execCtx
		}
		h.joinCreated(joinCtx, q, call, result)
	}
	return verdict, result, err
}

func (h *CLIHandler) boundWriteDecided(ctx context.Context, op string, q brokerstore.Request, call Classification, predicted Verdict, decided bundleDecision, stdin []byte) (Verdict, CLIResult, error) {
	refused := func(err error) (Verdict, CLIResult, error) {
		if executionCompleted(err) {
			return Verdict{Verdict: "refused", Rule: "the host program finished, but its answer was rejected",
					Next: "The change may already have happened on the host before the program's answer was rejected. Check the host to see whether it did before you run the command again.", Digest: q.Digest},
				CLIResult{}, completedWriteResponseError{err: err}
		}
		if reason, ok := isAWSEC2FenceRefusal(err); ok {
			return Verdict{Verdict: "refused", Rule: "refused by host EC2/SSM fence", Next: reason, Digest: q.Digest}, CLIResult{}, nil
		}
		var policyRefusal policyRefusalError
		if errors.As(err, &policyRefusal) {
			return Verdict{Verdict: "refused", Rule: policyRefusal.rule, Next: policyRefusal.next, Digest: q.Digest}, CLIResult{}, nil
		}
		next := "Ask the human to run yolo check on the host, then run the command again."
		if _, lapsed := brokerstore.IsLapsedAllow(err); lapsed {
			next = "The human's one-time approval ran out before it was used. Run the same command again to file a new request."
		}
		return Verdict{Verdict: "refused", Rule: "yolo could not confirm the host's current policy", Next: next, Digest: q.Digest}, CLIResult{}, err
	}
	if predicted.Verdict == "refused" {
		return predicted, CLIResult{}, nil
	}
	if _, err := h.prevalidate(q); err != nil {
		return refused(err)
	}
	// The exact grant's stored parent is not the invocation. Revalidate both,
	// even when the digest matches but the authenticated caller changed.
	gate := func(held brokerstore.Request) (brokerstore.Policy, error) {
		current := q.WithWorkingStateFrom(held)
		if _, err := h.revalidate(current); err != nil {
			return brokerstore.Policy{}, err
		}
		rebound, err := reboundRequest(held, current)
		if err != nil {
			return brokerstore.Policy{}, err
		}
		return h.revalidate(rebound)
	}
	inspection, err := h.store.InspectExactGrantContext(ctx, q, gate)
	if err != nil {
		return refused(err)
	}
	if inspection.EligibilityErr != nil {
		return refused(inspection.EligibilityErr)
	}
	if inspection.Eligible {
		predicted.Verdict, predicted.Rule = "runs", "exact Allow once is available"
	}
	if op == "evaluate" {
		return predicted, CLIResult{}, nil
	}
	var result CLIResult
	didRun := false
	var resolvedRefusal *Verdict
	set := "write"
	if len(call.Writes) == 0 {
		set = "read"
	}
	run := func() error {
		if err := h.audit.RequiredContext(ctx, brokeraudit.Event{Event: "call-authorization", Service: h.input.Source, Jail: q.Jail,
			Set: set, Outcome: "authorized-before-dispatch", CommandDigest: q.Digest}); err != nil {
			return err
		}
		var err error
		if decided.resolving() {
			result, resolvedRefusal, err = h.resolveAndRun(ctx, q, call, stdin)
		} else {
			result, err = h.runProgramWithFences(ctx, call, stdin)
		}
		if err == nil && resolvedRefusal == nil {
			didRun = true
		}
		return err
	}
	coverage := func(working []brokerstore.WorkingEntry, now time.Time) (bool, error) {
		policy, err := h.operationPolicy(len(call.Reads) != 0)
		if err != nil {
			return false, err
		}
		current := decideBundle(policy, call, working, q.Workspace, h.input.Source, now).Verdict
		if current.Verdict == "refused" {
			return false, errors.New("one operation was refused by the current policy; change the request and retry")
		}
		if current.Verdict != "runs" {
			return false, nil
		}
		if _, err := h.revalidate(q.WithWorkingState(working, now)); err != nil {
			return false, err
		}
		if op == "act" {
			if err := run(); err != nil {
				return false, err
			}
		}
		return true, nil
	}
	if resumed, ok := resumeOf(ctx); ok && resumed.Once && op == "act" {
		// This call waited for its own Allow once: it spends that answer or learns it is used,
		// and never files a second request.
		_, spent, err := h.store.SpendExactPreparedContext(ctx, q, gate, nil, run)
		if err != nil {
			return refused(err)
		}
		switch {
		case spent && didRun:
			return Verdict{Verdict: "runs", Rule: "exact Allow once spent", Digest: q.Digest}, result, nil
		case spent && resolvedRefusal != nil:
			resolvedRefusal.Digest = q.Digest
			return *resolvedRefusal, CLIResult{}, nil
		}
		return usedVerdict(q.Digest, resumed.ID), CLIResult{}, nil
	}
	filed, _, covered, err := h.store.FileIfStillAsksWithCoverageContext(ctx, q, gate, coverage)
	if err != nil {
		return refused(err)
	}
	if didRun {
		return Verdict{Verdict: "runs", Rule: "standing coverage", Digest: q.Digest}, result, nil
	}
	if covered {
		if op == "ask" {
			return Verdict{Verdict: "runs", Rule: "covered without spending", Digest: q.Digest}, CLIResult{}, nil
		}
		_, spent, next, err := h.store.SpendExactOrFileContext(ctx, q, gate, run)
		if err != nil {
			return refused(err)
		}
		if spent && didRun {
			return Verdict{Verdict: "runs", Rule: "exact Allow once spent", Digest: q.Digest}, result, nil
		}
		if spent && resolvedRefusal != nil {
			// The answer was spent at the lookup's first send and is not refunded.
			resolvedRefusal.Digest = q.Digest
			return *resolvedRefusal, CLIResult{}, nil
		}
		filed = next
	}
	if filed.ID == "" {
		return refused(errors.New("yolo neither filed a request nor found one that covers this command, so nothing ran. Run the command again"))
	}
	return Verdict{Verdict: "asks", Rule: "host approval required", Digest: q.Digest, RequestID: filed.ID,
		Next: timedApprovalNext(filed, "run the same command again")}, CLIResult{}, nil
}
