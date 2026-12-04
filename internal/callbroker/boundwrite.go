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
		h.joinCreated(ctx, q, call, result)
	}
	return verdict, result, err
}

func (h *CLIHandler) boundWriteDecided(ctx context.Context, op string, q brokerstore.Request, call Classification, predicted Verdict, decided bundleDecision, stdin []byte) (Verdict, CLIResult, error) {
	refused := func(err error) (Verdict, CLIResult, error) {
		if executionCompleted(err) {
			return Verdict{Verdict: "refused", Rule: "host CLI response rejected after completed write",
					Next: "The host write may already have executed; inspect host state before retrying", Digest: q.Digest},
				CLIResult{}, completedWriteResponseError{err: err}
		}
		next := "Run yolo check on the host, then retry this selected launch"
		if _, lapsed := brokerstore.IsLapsedAllow(err); lapsed {
			next = "The Allow once expired; retry the same call to file a new request for host approval"
		}
		return Verdict{Verdict: "refused", Rule: "current host authority unavailable", Next: next, Digest: q.Digest}, CLIResult{}, err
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
			result, err = h.program.run(ctx, call, stdin)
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
		return refused(errors.New("call broker neither filed nor covered the call; retry"))
	}
	return Verdict{Verdict: "asks", Rule: "host approval required", Digest: q.Digest, RequestID: filed.ID,
		Next: timedApprovalNext(filed, "retry the same call")}, CLIResult{}, nil
}
