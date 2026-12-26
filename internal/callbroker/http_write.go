package callbroker

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/brokeraudit"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerpolicy"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
)

func (h *HTTPHandler) requestHTTPWrite(jail string, result HTTPResult) brokerstore.Request {
	q := brokerstore.Request{Workspace: h.workspace, Jail: jail, Start: h.start, LaunchID: h.bound.LaunchID,
		Set: h.input.Source, Repo: h.input.Source, Argv: []string{"http"}, StdinDigest: result.OriginalIntentSHA256,
		HTTPOriginalDigest: result.OriginalIntentSHA256, HTTPCanonicalDigest: result.CanonicalSHA256,
		HTTPDeclarationHash: h.input.DeclarationHash, Policy: oncePolicy}
	for _, write := range result.Writes {
		entry := brokerstore.CallWrite{Cell: write.Cell}
		for _, r := range write.Chain {
			entry.Chain = append(entry.Chain, brokerstore.CallResource{Type: r.Type, ID: r.ID})
		}
		q.CallWrites = append(q.CallWrites, entry)
	}
	q.Digest = brokerstore.CommandDigest(q)
	return q
}

// httpBundle is the request one HTTP call files: its writes, then the reads that ask, bound
// by one digest. A read that runs under standing authority is not a subject.
func (h *HTTPHandler) httpBundle(jail string, result HTTPResult, call Classification, decided bundleDecision) brokerstore.Request {
	return bundleSubjects(h.requestHTTPWrite(jail, result), call, decided)
}

// storedCall is the operations a stored HTTP request names, for a decision that cannot
// replay the original: the host approval adapter has no body to classify again.
func storedCall(source string, q brokerstore.Request) Classification {
	var call Classification
	chainOf := func(in []brokerstore.CallResource) []Resource {
		chain := make([]Resource, len(in))
		for i, resource := range in {
			chain[i] = Resource{Type: resource.Type, ID: resource.ID}
		}
		return chain
	}
	for _, read := range q.CallReads {
		chain := chainOf(read.Chain)
		call.Reads = append(call.Reads, chain)
		call.Operations = append(call.Operations, operation(source, brokerpolicy.Read, read.Cell, "", chain))
	}
	for _, write := range q.CallWrites {
		chain := chainOf(write.Chain)
		call.Writes = append(call.Writes, Write{Cell: write.Cell, Chain: chain})
		call.Operations = append(call.Operations, operation(source, brokerpolicy.Write, write.Cell, "", chain))
	}
	return call
}

// revalidateHTTP is used by the host approval adapter and by the exact store
// transaction. It cannot replay a body from pending storage: act reclassifies
// the resubmitted original inside dispatch before any request is transmitted.
func (h *HTTPHandler) revalidateHTTP(q brokerstore.Request) (brokerstore.Policy, error) {
	// A read subject is a scoped role this front decides; a candidate set needs a withheld
	// lookup, which no HTTP lookup is, and a context has no execution path yet.
	if q.ContextDigest != "" || q.ContextName != "" || slices.ContainsFunc(q.CallWrites, func(w brokerstore.CallWrite) bool { return w.Role != "" || len(w.Candidates) != 0 }) {
		return brokerstore.Policy{}, errors.New("yolo cannot yet send this kind of web request, so nothing was sent. Ask the human to do this on the host")
	}
	sf, user, err := h.currentAuthority()
	if err != nil {
		return brokerstore.Policy{}, err
	}
	if q.Set != h.input.Source || q.Repo != h.input.Source || q.Start != h.start || q.LaunchID != sf.LaunchID || q.Workspace != sf.Workspace || q.Jail != h.input.FrontJailID || q.HTTPDeclarationHash != h.input.DeclarationHash || q.StdinDigest != q.HTTPOriginalDigest || len(q.Argv) != 1 || q.Argv[0] != "http" || len(q.OriginalArgv) != 0 || len(q.CallWrites)+len(q.CallReads) == 0 || q.Digest != brokerstore.CommandDigest(q) || !validHTTPHash(q.HTTPOriginalDigest) || !validHTTPHash(q.HTTPCanonicalDigest) {
		return brokerstore.Policy{}, errors.New("this approval is not for the jail that is running, so nothing was sent. Send the request again")
	}
	cells, err := h.cellsFromAuthority(sf, user)
	if err != nil {
		return brokerstore.Policy{}, err
	}
	for _, read := range q.CallReads {
		if len(read.Chain) == 0 || !readAdmitted(sf, read.Chain[len(read.Chain)-1].ID) {
			return brokerstore.Policy{}, errors.New("this read is outside the projects this workspace may use, so nothing was sent. Run yolo request for the project you meant, ask the human to run yolo config apply on the host, then send the request again")
		}
	}
	held, heldAt, _ := q.WorkingState()
	policy, err := h.operationPolicy(len(q.CallReads) != 0)
	if err != nil {
		return brokerstore.Policy{}, err
	}
	if decideBundle(policy, storedCall(h.input.Source, q), held, q.Workspace, h.input.Source, heldAt).Verdict.Verdict == "refused" {
		return brokerstore.Policy{}, errors.New("the human withdrew approval for one part of this request, so nothing was sent. Ask the human to run yolo allow and yolo config apply on the host, then send the request again")
	}
	for _, write := range q.CallWrites {
		if len(write.Chain) == 0 || !slices.Contains(sf.Repos, write.Chain[len(write.Chain)-1].ID) {
			return brokerstore.Policy{}, errors.New("this write is outside the projects this workspace may use, so nothing was sent. Run yolo request for the project you meant, ask the human to run yolo config apply on the host, then send the request again")
		}
		working, now, _ := q.WorkingState()
		chain := make([]Resource, len(write.Chain))
		for i, resource := range write.Chain {
			chain[i] = Resource{Type: resource.Type, ID: resource.ID}
		}
		table := selectedWriteTable(Write{Cell: write.Cell, Chain: chain}, working, q.Workspace, h.input.Source, now)
		policy, exists := cells[write.Cell]
		frozen, declared := policy.Tables[table]
		current := config.CallBrokerCurrentCeiling(user, h.input.Source, table, write.Cell)
		if !h.policyIsLive() && (!exists || !declared || frozen.Decision == "refuse" || frozen.Request == "false" || frozen.Ceiling == "off" || current == "off" || frozen.Ceiling == "always" && current != "always") {
			return brokerstore.Policy{}, errors.New("the human withdrew approval for this write, so nothing was sent. Ask the human to run yolo allow and yolo config apply on the host, then send the request again")
		}
	}
	return oncePolicy, nil
}

func validHTTPHash(hash string) bool {
	if len(hash) != 64 {
		return false
	}
	for _, c := range hash {
		if c < '0' || c > '9' && c < 'a' || c > 'f' {
			return false
		}
	}
	return true
}

func (h *HTTPHandler) boundHTTPWrite(ctx context.Context, op, jail string, original HTTPCall, result HTTPResult, call Classification, decided bundleDecision) (Verdict, HTTPExecution, error) {
	var reply HTTPExecution
	predicted := decided.Verdict
	q := h.httpBundle(jail, result, call, decided)
	set := "write"
	if len(call.Writes) == 0 {
		set = "read"
	}
	_, _, initialWorking, initialNow, err := h.store.InspectContext(ctx)
	if err != nil {
		return Verdict{Verdict: "refused", Next: "yolo could not read its saved requests, so nothing was sent. Send the request again. If it fails the same way, restart the jail."}, reply, err
	}
	q = q.WithWorkingState(initialWorking, initialNow).WithExecutionContext(ctx)
	predicted.Digest = q.Digest
	if predicted.Verdict == "refused" {
		return predicted, reply, nil
	}
	if h.input.Executor != "core" {
		return Verdict{Verdict: "refused", Rule: "yolo cannot send requests this pack signs itself", Next: "yolo cannot yet send requests that this pack signs in its own way, so nothing was sent. Use a pack that lets yolo sign the request, or ask the human to do this on the host.", Digest: q.Digest}, reply, nil
	}
	if _, err := h.revalidateHTTP(q); err != nil {
		return Verdict{Verdict: "refused", Next: err.Error(), Digest: q.Digest}, reply, err
	}
	var fresh HTTPResult
	gate := func(held brokerstore.Request) (brokerstore.Policy, error) {
		ctx := snapshotTransactionContext(ctx)
		currentRequest := q.WithWorkingStateFrom(held)
		if _, err := h.revalidateHTTP(currentRequest); err != nil {
			return brokerstore.Policy{}, err
		}
		q = currentRequest
		// Store calls this under its source transaction before it can change a
		// grant's uses. No archived HTTP bytes can satisfy this check.
		sf, _, err := h.currentAuthority()
		if err != nil {
			return brokerstore.Policy{}, err
		}
		classifier := h.classifier
		classifier.Roots = slices.Clone(sf.Repos)
		classifier.DefaultReadOnlyRoots = slices.Clone(sf.DefaultReadOnlyRoots)
		heldWorking, heldNow, _ := currentRequest.WorkingState()
		ctx = withWorkingState(ctx, heldWorking, heldNow)
		current, err := classifier.ClassifyHTTPWithLookups(ctx, original, h.input.HTTPBinding.HTTP.RequestHeaders, h.lookupHTTP(jail))
		if err != nil || current.Refused != nil || current.OriginalIntentSHA256 != q.HTTPOriginalDigest || current.CanonicalSHA256 != q.HTTPCanonicalDigest {
			return brokerstore.Policy{}, errors.New("what this request would change is different now from when it was filed, so nothing was sent. Send the request again to file a new one")
		}
		currentCall := Classification{Reads: current.Reads, Writes: current.Writes, Operations: current.Operations}
		currentPolicy, err := h.operationPolicy(len(currentCall.Reads) != 0)
		if err != nil {
			return brokerstore.Policy{}, err
		}
		currentDecided := decideBundle(currentPolicy, currentCall, heldWorking, h.workspace, h.input.Source, heldNow)
		if currentDecided.Verdict.Verdict == "refused" {
			return brokerstore.Policy{}, errors.New("the current rules refuse one part of this request, so nothing was sent. Change the request, then send it again")
		}
		currentBundle := h.httpBundle(jail, current, currentCall, currentDecided)
		if !reflect.DeepEqual(currentBundle.CallWrites, q.CallWrites) || !reflect.DeepEqual(currentBundle.CallReads, q.CallReads) {
			return brokerstore.Policy{}, errors.New("what this request would change is different now from when it was filed, so nothing was sent. Send the request again to file a new one")
		}
		if err := h.verifyHTTPNativeWriteChains(ctx, jail, current.Writes); err != nil {
			return brokerstore.Policy{}, err
		}
		rebound, err := reboundRequest(held, currentRequest)
		if err != nil {
			return brokerstore.Policy{}, err
		}
		policy, err := h.revalidateHTTP(rebound)
		if err == nil && op == "act" {
			err = h.audit.RequiredContext(ctx, brokeraudit.Event{Event: "call-preflight", Service: h.input.Source, Jail: jail,
				Set: set, Outcome: "verified-before-store-dispatch", CommandDigest: q.Digest})
		}
		if err == nil {
			fresh = current
		}
		return policy, err
	}
	inspection, err := h.store.InspectExactGrantContext(ctx, q, gate)
	if err != nil || inspection.EligibilityErr != nil {
		if err == nil {
			err = inspection.EligibilityErr
		}
		return Verdict{Verdict: "refused", Next: "yolo could not confirm the host's current approval, so nothing was sent. Send the request again. If it fails the same way, restart the jail.", Digest: q.Digest}, reply, err
	}
	if inspection.Eligible {
		predicted.Verdict, predicted.Rule = "runs", "the human's one-time approval is available"
	}
	if op == "evaluate" {
		return predicted, reply, nil
	}
	attempted := false
	var credential string
	var preparedRequest *preparedHTTPRequest
	defer func() {
		if preparedRequest != nil {
			preparedRequest.close()
		}
	}()
	prepared := false
	preflightFailed := false
	// Each prepare that passes begin holds one in-flight count until this call returns, whether
	// or not its dispatch runs (a spend that fails after prepare never dispatches).
	begun := 0
	defer func() {
		for ; begun > 0; begun-- {
			h.end()
		}
	}()
	prepare := func() (err error) {
		defer func() {
			if err != nil {
				preflightFailed = true
			}
		}()
		if h.beforeHTTPCommit != nil {
			h.beforeHTTPCommit()
		}
		if _, err := h.revalidateHTTP(q); err != nil {
			return err
		}
		credential, err = h.loadCredential(ctx, h.input.HTTPBinding.HTTP.Credential, []string{h.input.HTTPBinding.HTTP.Credential.Key})
		if err != nil {
			return err
		}
		if httpURLContainsCredential(original, credential) {
			return errors.New("the request URL contains a credential that belongs to the host, so nothing was sent. Remove it from the URL and send the request again")
		}
		if _, err := h.revalidateHTTP(q); err != nil {
			return err
		}
		preparedRequest, err = h.httpClient.preflight(ctx, h.input.HTTPBinding.HTTP, fresh.Canonical, credential)
		if err != nil {
			return err
		}
		if _, err := h.revalidateHTTP(q); err != nil {
			return err
		}
		// LAST: a withdrawal before this leaves the spend uncommitted (slice 3.3).
		if err := h.begin(); err != nil {
			return err
		}
		begun++
		prepared = true
		return nil
	}
	dispatch := func() error {
		// The source transaction validated the resubmitted original and
		// captured host-only credentials before any use was committed.
		if !prepared || preparedRequest == nil || fresh.CanonicalSHA256 != q.HTTPCanonicalDigest {
			return errors.New("yolo could not recheck this request before sending it, so nothing was sent. Send the request again")
		}
		var err error
		reply, err = preparedRequest.send()
		attempted = reply.PossibleTransmission
		return err
	}
	ranUnderCoverage := false
	coverage := func(working []brokerstore.WorkingEntry, now time.Time) (bool, error) {
		policy, err := h.operationPolicy(len(call.Reads) != 0)
		if err != nil {
			return false, err
		}
		decision := decideBundle(policy, call, working, q.Workspace, h.input.Source, now).Verdict
		if decision.Verdict == "refused" {
			return false, errors.New("the current rules refuse one part of this request, so nothing was sent. Change the request, then send it again")
		}
		if decision.Verdict != "runs" {
			return false, nil
		}
		if op == "act" {
			if err := prepare(); err != nil {
				return false, err
			}
			if err := dispatch(); err != nil {
				return false, err
			}
			ranUnderCoverage = true
		}
		return true, nil
	}
	if resumed, ok := resumeOf(ctx); ok && resumed.Once && op == "act" {
		// This call waited for its own Allow once: it spends that answer or learns it is used,
		// and never files a second request.
		_, spent, spendErr := h.store.SpendExactPreparedContext(ctx, q, gate, prepare, dispatch)
		if spendErr != nil {
			return h.httpWriteFailure(q.Digest, attempted, preflightFailed, spendErr), reply, spendErr
		}
		if spent || reply.PossibleTransmission {
			return Verdict{Verdict: "runs", Rule: "the human's one-time approval was used", Digest: q.Digest}, reply, nil
		}
		return usedVerdict(q.Digest, resumed.ID), reply, nil
	}
	filed, _, covered, err := h.store.FileIfStillAsksWithCoverageContext(ctx, q, gate, coverage)
	if err != nil {
		return h.httpWriteFailure(q.Digest, attempted, preflightFailed, err), reply, err
	}
	if ranUnderCoverage {
		// Standing coverage already dispatched; spending an answer as well would file a request.
		return Verdict{Verdict: "runs", Rule: "standing coverage", Digest: q.Digest}, reply, nil
	}
	if covered {
		if op == "ask" {
			return Verdict{Verdict: "runs", Rule: "covered without spending", Digest: q.Digest}, reply, nil
		}
		_, spent, next, spendErr := h.store.SpendExactOrFilePreparedContext(ctx, q, gate, prepare, dispatch)
		if spendErr != nil {
			return h.httpWriteFailure(q.Digest, attempted, preflightFailed, spendErr), reply, spendErr
		}
		if spent || reply.PossibleTransmission {
			return Verdict{Verdict: "runs", Rule: "the human's one-time approval was used", Digest: q.Digest}, reply, nil
		}
		filed = next
	}
	if filed.ID == "" {
		return Verdict{Verdict: "refused", Next: "yolo filed no request and found no approval that covers this one, so nothing was sent. Run yolo approve on the host to check, then send the request again.", Digest: q.Digest}, reply, errors.New("yolo filed no request and found no approval that covers this one, so nothing was sent")
	}
	return Verdict{Verdict: "asks", Rule: "the human must approve this first", Next: timedApprovalNext(filed, "send the request again"), Digest: q.Digest, RequestID: filed.ID}, reply, nil
}

func (h *HTTPHandler) httpWriteFailure(digest string, attempted, preflightFailed bool, err error) Verdict {
	if attempted {
		return Verdict{Verdict: "refused", Rule: "the request may have reached the server", Next: "The request may have reached the server before the connection failed, so it may have taken effect. Its one-time approval is used up. Check whether the change happened before you send it again.", Digest: digest}
	}
	if errors.Is(err, errFrontWithdrawn) {
		return Verdict{Verdict: "refused", Rule: "the web broker was withdrawn before sending", Next: errFrontWithdrawn.Error(), Digest: digest}
	}
	if preflightFailed {
		return Verdict{Verdict: "refused", Rule: "the request failed before it was sent", Next: "Nothing was sent, and the human's one-time approval was not used. Ask the human to run yolo check on the host to see why, then send the request again.", Digest: digest}
	}
	if _, lapsed := brokerstore.IsLapsedAllow(err); lapsed {
		return Verdict{Verdict: "refused", Next: "The human's one-time approval expired, so nothing was sent. Send the request again to file a new request.", Digest: digest}
	}
	return Verdict{Verdict: "refused", Rule: "yolo did not see the request leave", Next: "yolo did not see the request leave, but the human's one-time approval may already be used. Run yolo approve on the host to check before you send the request again.", Digest: digest}
}
