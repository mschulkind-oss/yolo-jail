package callbroker

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"

	"github.com/mschulkind-oss/yolo-jail/internal/brokeraudit"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
	"github.com/mschulkind-oss/yolo-jail/internal/callbrokerinput"
	"github.com/mschulkind-oss/yolo-jail/internal/hostservice"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
)

// HTTPHandler uses the same selected launch and live host authority as the CLI
// handler, but cannot run or inspect a host CLI to make an HTTP decision.
type HTTPHandler struct {
	*CLIHandler
	beforeHTTPCommit func() // deterministic store-boundary test seam; nil in production
	beforeSealWrite  func() // between the token and seal leaf writes; test seam, nil in production
	// published decides whether a client/setup cell receives its front's URL, token and trust.
	// It is callbrokerinput.HTTPClientCellPublished in production; a test may name a cell.
	published func(callbrokerinput.HTTPClientCell) bool
	// front is this broker start's sealed selected front, if any. Only Handle
	// reads it; approval authority never builds or consults it.
	front httpFrontState
}

func newHTTPHandler(inputFile, workspace string, store *brokerstore.Store, audit *brokeraudit.Log) (*HTTPHandler, error) {
	data, err := readPrivateInput(inputFile)
	if err != nil {
		return nil, err
	}
	if err := callbrokerinput.RejectDuplicateLaunchHTTPFrontGeneration(data); err != nil {
		return nil, errors.New("this jail's web broker settings are not valid, so the broker did not start. This is a yolo bug. Restart the jail and report it at the issues page with yolo --version")
	}
	var in callbrokerinput.Launch
	if err := json.Unmarshal(data, &in); err != nil || callbrokerinput.ValidateAuthorityVersion(in, data) != nil || !loopholedecl.ValidBrokerSourceName(in.Source) || in.Front != "http" || in.HTTPBinding == nil || in.HTTPBinding.Pack != in.Pack || in.HTTPBinding.Source != in.Source || in.DeclarationHash == "" || in.HTTPBinding.DeclarationHash != in.DeclarationHash || store == nil || store.SourceName() != in.Source || audit == nil || workspace == "" {
		return nil, errors.New("this jail's web broker settings do not match its pack, so the broker did not start. Restart the jail with the pack selected")
	}
	if in.HTTPFrontGeneration != "" {
		if _, err := validatePreparedHTTPGeneration(inputFile, in); err != nil {
			return nil, err
		}
	}
	c := Classifier{Source: in.Source, Argv: in.Classifier, Identities: in.ProgramIdentities,
		Roots: in.Roots, DefaultReadOnlyRoots: slices.Clone(in.DefaultReadOnlyRoots), Resources: in.Resources, Cells: in.Cells, Lookups: in.Lookups,
		ReadOverPost: slices.Clone(in.HTTPBinding.ReadOverPost), ReadGrant: in.Version == callbrokerinput.SnapshotLaunchVersion || in.ReadStanding || in.ReadGrantStanding != ""}
	return &HTTPHandler{CLIHandler: &CLIHandler{inputFile: inputFile, original: bytes.Clone(data), input: in,
		workspace: workspace, shutdown: context.Background(), classifier: c, store: store, audit: audit},
		published: callbrokerinput.HTTPClientCellPublished}, nil
}

func validatePreparedHTTPGeneration(inputFile string, in callbrokerinput.Launch) (callbrokerinput.PreparedHTTPClientGeneration, error) {
	if len(in.HTTPFrontGeneration) != 32 {
		return callbrokerinput.PreparedHTTPClientGeneration{}, errors.New("this jail's web broker settings are not valid, so the broker did not start. Restart the jail")
	}
	if _, err := hex.DecodeString(in.HTTPFrontGeneration); err != nil {
		return callbrokerinput.PreparedHTTPClientGeneration{}, errors.New("this jail's web broker settings are not valid, so the broker did not start. Restart the jail")
	}
	preparedPath := inputFile + ".prepared"
	data, err := readPrivateInput(preparedPath)
	if err != nil {
		return callbrokerinput.PreparedHTTPClientGeneration{}, errors.New("this jail's web broker settings are missing or unsafe, so the broker did not start. Restart the jail")
	}
	prepared, err := callbrokerinput.DecodePreparedHTTPClientGeneration(data)
	if err != nil {
		return callbrokerinput.PreparedHTTPClientGeneration{}, errors.New("this jail's web broker settings are not valid, so the broker did not start. Restart the jail")
	}
	scope, err := brokerscope.ReadFile(in.ScopeFile)
	if err != nil {
		return callbrokerinput.PreparedHTTPClientGeneration{}, errors.New("yolo cannot read this jail's scope, so the broker did not start. Restart the jail")
	}
	if err := callbrokerinput.ValidatePreparedHTTPClientLaunch(prepared, in, scope.Container, scope.LaunchID, scope.Source, scope.Repos); err != nil {
		return callbrokerinput.PreparedHTTPClientGeneration{}, errors.New("this jail's web broker settings do not match its scope, so the broker did not start. Restart the jail")
	}
	return prepared, nil
}

// serveHTTP is reached only from the host-authenticated operation handler. A
// parent-chain read without fresh native facts is refused, never trusted merely
// because the selected classifier asserted its ancestry.
func (h *HTTPHandler) serveHTTP(ctx context.Context, op, jail string, original HTTPCall) (verdict Verdict, response HTTPExecution, err error) {
	outcome, reason, set, digest := "refused", "request-invalid", "read", ""
	defer func() {
		h.audit.Append(brokeraudit.Event{Event: "call", Service: h.input.Source, Jail: jail, Set: set,
			Outcome: outcome, Reason: reason, CommandDigest: digest})
	}()
	if op != "evaluate" && op != "ask" && op != "act" || h.start == "" || jail == "" || jail != h.input.FrontJailID {
		return Verdict{Verdict: "refused", Next: "Send the request from the jail it was started in."}, response, errors.New("the broker received a web request it cannot answer, so nothing was sent")
	}
	sf, _, err := h.currentAuthority()
	if err != nil {
		return Verdict{Verdict: "refused", Next: err.Error()}, response, err
	}
	classifier := h.classifier
	classifier.Roots = slices.Clone(sf.Repos)
	classifier.DefaultReadOnlyRoots = slices.Clone(sf.DefaultReadOnlyRoots)
	classified, err := classifier.ClassifyHTTPWithLookups(ctx, original, h.input.HTTPBinding.HTTP.RequestHeaders, h.lookupHTTP(jail))
	var readOnly *ReadOnlyDefaultRootError
	if errors.As(err, &readOnly) {
		reason = "read-only-default-root"
		return Verdict{Verdict: "refused", Rule: "a default read-only root cannot be written", Next: readOnly.NextStep()}, HTTPExecution{}, nil
	}
	if err != nil {
		reason = "classifier-failed"
		return Verdict{Verdict: "refused", Next: "The pack could not tell what this request would change, so nothing was sent. This is a bug in the pack: report it to the pack's author. Running the call again will fail the same way."}, response, err
	}
	if classified.Refused != nil {
		reason = "classifier-refused"
		return Verdict{Verdict: "refused", Rule: classified.Refused.Reason, Next: classified.Refused.NextStep}, response, nil
	}
	digest = classified.CanonicalSHA256
	call := Classification{Reads: classified.Reads, Writes: classified.Writes, Operations: classified.Operations}
	if len(call.Writes) != 0 {
		set = "write"
		for _, write := range call.Writes {
			if len(write.Chain) == 0 || !slices.Contains(sf.Repos, write.Chain[len(write.Chain)-1].ID) {
				return Verdict{Verdict: "refused", Rule: "this write is outside the projects this workspace may use", Next: "Run yolo request for the project you meant, then ask the human to run yolo config apply on the host.", Digest: digest}, response, nil
			}
		}
	}
	for _, chain := range call.Reads {
		if len(chain) == 0 || !readAdmitted(sf, chain[len(chain)-1].ID) {
			reason = "native-facts-unavailable"
			return Verdict{Verdict: "refused", Rule: "this read is outside the projects this workspace may use", Next: "Run yolo request for the project you meant, then ask the human to run yolo config apply on the host.", Digest: digest}, response, nil
		}
	}
	// The one bundle decision is made before any ancestry lookup: a refused operation never
	// reaches the provider, and the lookups below are decided on their own reads.
	_, _, working, now, err := h.store.InspectContext(ctx)
	if err != nil {
		reason = "decision-store-failed"
		return Verdict{Verdict: "refused", Next: "yolo could not read its saved requests, so nothing was sent. Send the request again. If it fails the same way, restart the jail."}, response, err
	}
	policy, err := h.operationPolicy(len(call.Reads) != 0)
	if err != nil {
		return Verdict{Verdict: "refused", Next: err.Error()}, response, err
	}
	decided := decideBundle(policy, call, working, h.workspace, h.input.Source, now)
	if decided.Verdict.Verdict == "refused" {
		reason = "decision-refused"
		refused := decided.Verdict
		refused.Digest = digest
		return refused, response, nil
	}
	if len(call.Writes) != 0 {
		if err := h.verifyHTTPNativeWriteChains(ctx, jail, call.Writes); err != nil {
			reason = "native-facts-unavailable"
			return Verdict{Verdict: "refused", Rule: "yolo could not confirm which project this write belongs to", Next: err.Error(), Digest: digest}, response, nil
		}
	}
	if err := h.verifyHTTPNativeReads(ctx, jail, call.Reads); err != nil {
		reason = "native-facts-unavailable"
		return Verdict{Verdict: "refused", Rule: "yolo could not confirm which project this read belongs to", Next: err.Error(), Digest: digest}, response, nil
	}
	if len(call.Writes) != 0 || len(decided.AskReads) != 0 {
		verdict, response, err = h.boundHTTPWrite(ctx, op, jail, original, classified, call, decided)
		if response.PossibleTransmission {
			outcome, reason = "ran", "possible-transmission"
		} else if verdict.Verdict == "asks" && op == "ask" {
			outcome, reason = "pending", "approval-requested"
		} else if op == "evaluate" {
			reason = "evaluation-only"
		}
		return verdict, response, err
	}
	verdict = Verdict{Verdict: "runs", Rule: "current standing read", Digest: digest}
	if op != "act" {
		reason = "evaluation-only"
		return verdict, response, nil
	}
	if _, _, err := h.currentAuthority(); err != nil {
		return Verdict{Verdict: "refused", Next: err.Error(), Digest: digest}, response, err
	}
	if h.input.Executor != "core" {
		return Verdict{Verdict: "refused", Rule: "yolo cannot send requests this pack signs itself", Next: "yolo cannot yet send requests that this pack signs in its own way, so nothing was sent. Use a pack that lets yolo sign the request, or ask the human to do this on the host.", Digest: digest}, response, nil
	}
	if err := h.audit.RequiredContext(ctx, brokeraudit.Event{Event: "call-authorization", Service: h.input.Source, Jail: jail,
		Set: "read", Outcome: "authorized-before-dispatch", CommandDigest: digest}); err != nil {
		return Verdict{Verdict: "refused", Next: "yolo could not write its audit log, so nothing was sent. Ask the human to check the host's disk space and permissions, then send the request again.", Digest: digest}, response, err
	}
	credential, err := h.loadCredential(ctx, h.input.HTTPBinding.HTTP.Credential, []string{h.input.HTTPBinding.HTTP.Credential.Key})
	if err != nil {
		return Verdict{Verdict: "refused", Next: err.Error(), Digest: digest}, response, err
	}
	if httpURLContainsCredential(original, credential) {
		return Verdict{Verdict: "refused", Next: "The request URL contains a credential that belongs to the host, so nothing was sent. Remove it from the URL and send the request again.", Digest: digest}, response, errors.New("the request URL contains a credential that belongs to the host, so nothing was sent")
	}
	if _, _, err := h.currentAuthority(); err != nil {
		return Verdict{Verdict: "refused", Next: err.Error(), Digest: digest}, response, err
	}
	err = h.snapshotReadTransaction(ctx, func(ctx context.Context) error {
		if err := h.validateSnapshotReadRoots(Classification{Reads: classified.Reads}); err != nil {
			return err
		}
		var err error
		response, err = h.runStandingHTTP(ctx, classified.Canonical, credential)
		return err
	})
	if response.PossibleTransmission {
		outcome, reason = "ran", "possible-transmission"
	}
	if err != nil {
		if response.PossibleTransmission {
			return Verdict{Verdict: "refused", Next: "The request may have reached the server before the connection failed, so it may have taken effect. Check whether the change happened before you send it again.", Digest: digest}, response, err
		}
		return Verdict{Verdict: "refused", Next: err.Error(), Digest: digest}, response, err
	}
	reason = ""
	return verdict, response, nil
}

// Handle consumes a bounded hostservice frame with its jail identity supplied by
// the authenticated preamble, never from caller-controlled HTTP headers.
func (h *HTTPHandler) Handle(s *hostservice.Session) {
	if !s.Fronted || s.JailID == "" || s.JailID == "unknown" {
		s.Stderr("The web broker could not tell which jail this request came from, so nothing was sent. Restart the jail.\n")
		s.Exit(64)
		return
	}
	originalFrame, err := jsonx.DumpsCompact(s.Request)
	if err != nil || validateHTTPBrokerFrame([]byte(originalFrame)) != nil {
		s.Stderr("The jail's tools and the host's yolo disagree on how to talk to each other, so nothing was sent. Restart the jail so its tools match the host's yolo.\n")
		s.Exit(64)
		return
	}
	for _, key := range s.Request.Keys() {
		if key != "op" && key != "http" && key != "jail_id" && key != "front_generation" && key != "front" && key != "client" {
			s.Stderr("The jail's tools and the host's yolo disagree on how to talk to each other, so nothing was sent. Restart the jail so its tools match the host's yolo.\n")
			s.Exit(64)
			return
		}
	}
	mode, ok := s.Get("op")
	if !ok {
		s.Stderr("The jail's tools and the host's yolo disagree on how to talk to each other, so nothing was sent. Restart the jail so its tools match the host's yolo.\n")
		s.Exit(64)
		return
	}
	op, ok := mode.(string)
	if ok && op == "status" {
		if h.start != "" && h.input.FrontJailID != "" && s.JailID != h.input.FrontJailID {
			s.Stderr("The web broker status can only be read from the jail it serves. Run it from that jail.\n")
			s.Exit(64)
			return
		}
		h.lifetimes.Track(s.JailID)
		ctx, cancel := h.budget(h.shutdown, decideBudget)
		defer cancel()
		status, err := h.accessStatus(ctx, s.JailID)
		if err != nil {
			s.Stderr("The web broker status is not available: " + err.Error() + "\n")
			s.Exit(64)
			return
		}
		data, err := json.Marshal(status)
		if err != nil {
			s.Stderr("yolo could not write the web broker status. This is a yolo bug. Restart the jail and report it at the issues page with yolo --version.\n")
			s.Exit(64)
			return
		}
		s.Stdout(string(data) + "\n")
		s.Exit(0)
		return
	}
	generationValue, generationPresent := s.Get("front_generation")
	generation, generationOK := generationValue.(string)
	if generationPresent && !generationOK {
		s.Stderr("HTTP broker refused: " + errFrontGenerationWrong.Error() + "\n")
		s.Exit(64)
		return
	}
	if ok && op == httpFrontSealOp {
		h.handleSeal(s, generation)
		return
	}
	if ok && op == callbrokerinput.HTTPClientPublishOp {
		h.handlePublish(s, generation)
		return
	}
	raw, present := s.Get("http")
	if !ok || !present {
		s.Stderr("The jail's tools and the host's yolo disagree on how to talk to each other, so nothing was sent. Restart the jail so its tools match the host's yolo.\n")
		s.Exit(64)
		return
	}
	encodedCall, err := jsonx.DumpsCompact(raw)
	if err != nil {
		s.Stderr("The jail's tools and the host's yolo disagree on how to talk to each other, so nothing was sent. Restart the jail so its tools match the host's yolo.\n")
		s.Exit(64)
		return
	}
	var original HTTPCall
	decoder := json.NewDecoder(bytes.NewBufferString(encodedCall))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&original); err != nil {
		s.Stderr("The jail's tools and the host's yolo disagree on how to talk to each other, so nothing was sent. Restart the jail so its tools match the host's yolo.\n")
		s.Exit(64)
		return
	}
	if err := h.checkFrontGeneration(generationPresent, generation, []byte(originalFrame), original.Body); err != nil {
		s.Stderr("HTTP broker refused: " + err.Error() + "\n")
		s.Exit(64)
		return
	}
	h.lifetimes.Track(s.JailID)
	ctx, cancel := h.budget(h.shutdown, decideBudget)
	defer cancel()
	verdict, reply, err := h.serveHTTP(ctx, op, s.JailID, original)
	if err == nil && op == "act" && verdict.Verdict == "asks" && verdict.RequestID != "" {
		// An asking act holds in place for its answer; the source lock is not held meanwhile.
		gone, stopWatch := watchDisconnect(s.Conn())
		held := h.holdOutcome(gone, s.JailID, verdict)
		stopWatch()
		verdict = held.Verdict
		if held.Run {
			exec, cancelExec := h.budget(withResume(h.shutdown, held.Resume), executeBudget)
			verdict, reply, err = h.serveHTTP(exec, op, s.JailID, original)
			cancelExec()
		}
	}
	if err != nil {
		s.Stderr("HTTP broker refused: " + verdict.Next + "\n")
		s.Exit(64)
		return
	}
	if op != "act" || verdict.Verdict != "runs" {
		encoded, _ := json.Marshal(verdict)
		s.Stdout(string(encoded) + "\n")
		if op == "act" && verdict.Verdict != "runs" {
			s.Exit(verdictExit(verdict.Verdict))
		} else {
			s.Exit(0)
		}
		return
	}
	encoded, err := json.Marshal(struct {
		Status  int         `json:"status"`
		Headers http.Header `json:"headers"`
		Body    []byte      `json:"body_base64"`
	}{reply.Status, reply.Headers, reply.Body})
	if err != nil {
		s.Stderr(fmt.Sprintf("yolo could not write the broker's reply, so check whether the request took effect before sending it again: %v\n", err))
		s.Exit(64)
		return
	}
	s.StdoutBytes(encoded)
	s.Exit(0)
}
