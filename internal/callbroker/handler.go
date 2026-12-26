package callbroker

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/awsec2"
	"github.com/mschulkind-oss/yolo-jail/internal/brokeraudit"
	"github.com/mschulkind-oss/yolo-jail/internal/brokercore"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerpolicy"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
	"github.com/mschulkind-oss/yolo-jail/internal/callbrokerinput"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/frameproto"
	"github.com/mschulkind-oss/yolo-jail/internal/hostservice"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
)

// CLIHandler is core's hostservice operation handler. The launch-input file is
// host-owned, written from the approved gate result. Selected packs may start
// its read front. A bound launch may file, approve and spend exact Allow once
// only after current host authority passes on each operation.
type CLIHandler struct {
	inputFile     string
	original      []byte
	input         callbrokerinput.Launch
	workspace     string
	scopePath     string
	bound         brokerscope.File
	start         string
	shutdown      context.Context
	classifier    Classifier
	program       pinnedCLI
	lookupProgram pinnedCLI
	httpClient    httpExecutor
	store         *brokerstore.Store
	audit         *brokeraudit.Log
	// serviceToken fetches a host-only [auth_services.<key>] token after a live allow
	// decision (GS-D4). Nil refuses auth_service bindings; set only by MainWithServiceTokenProvider.
	serviceToken func(ctx context.Context, service string) (string, error)
	// livePolicy substitutes the decision leaf. Nothing in a launch publishes
	// scoped asks to a daemon yet, so only a test sets it; the frozen launch
	// authority is otherwise expressed as the same leaf (operationPolicy).
	livePolicy func() (brokerpolicy.Policy, error)
	// timers are the hold's clocks; the zero value is real time (hold.go). Tests inject.
	timers holdTimers
	// lifetimes are the jails this broker served, whose pending requests Main closes at stop.
	lifetimes brokercore.Lifetimes
	// declaration is the selected declaration the last currentAuthority proved equal to
	// the launch's pinned hash; routedContextFor reads its context block from it.
	declaration atomic.Pointer[loopholedecl.CallBroker]
	// awsEC2QuotaLocks maps each EC2 fence name to the *sync.Mutex that serializes its
	// quota-gated launches (see lockAWSEC2Quota).
	awsEC2QuotaLocks sync.Map
	// followRoot is the directory of broker sources a follows rule reads a working set from;
	// empty is the host's paths.BrokerDir. Tests inject one.
	followRoot string
	// loadAWSEC2Fences loads host user-scope `[aws_ec2_fences.<name>]` policies for aws-broker
	// EC2/SSM calls; nil uses config.LoadUserAWSEC2Fences. Tests inject one.
	loadAWSEC2Fences func() (map[string]config.AWSEC2Fence, error)
	// now returns the current wall clock for EC2/SSM ExpiresAt TTL injection; nil uses time.Now.
	now func() time.Time
	// ebsUpload overrides the default host awsebs.Upload executor in tests.
	ebsUpload func(ctx context.Context, workspace string, fence config.AWSEC2Fence, spec awsec2.EBSUploadSpec, tags []awsec2.Tag) (CLIResult, error)
}

// newCLIHandler consumes the private selected launch input, not a jail frame or
// a mutable workspace config. The live file and staged program are checked again
// on each operation; losing either refuses further calls.
func newCLIHandler(inputFile, workspace string, store *brokerstore.Store, audit *brokeraudit.Log) (*CLIHandler, error) {
	data, err := readPrivateInput(inputFile)
	if err != nil {
		return nil, err
	}
	var input callbrokerinput.Launch
	if err := json.Unmarshal(data, &input); err != nil {
		return nil, errors.New("yolo could not read this jail's pack settings, so the broker did not start. This is a yolo bug. Restart the jail and report it at the issues page with yolo --version")
	}
	if callbrokerinput.ValidateAuthorityVersion(input, data) != nil || !loopholedecl.ValidBrokerSourceName(input.Source) || input.Loophole == "" || input.Front != "cli" || input.Program == "" || store == nil || store.SourceName() != input.Source || audit == nil || workspace == "" {
		return nil, errors.New("this jail's pack settings are incomplete, so the broker did not start. Restart the jail with the pack selected")
	}
	var program, lookupProgram pinnedCLI
	if input.Executor == "" || input.Executor == "core" {
		program, err = pinCLI(input.Program, input.HostEnvNames)
		if err != nil {
			return nil, err
		}
		if why := brokercore.PlacementRefusal(input.Program, workspace)(program.path); why != "" {
			return nil, errors.New(why)
		}
		lookupProgram = program
	} else if strings.HasPrefix(input.Executor, "{program:") && strings.HasSuffix(input.Executor, "}") {
		program, err = pinPackExecutor(input.Executor, input.Pack, input.ProgramIdentities, input.HostEnvNames)
		if err != nil {
			return nil, err
		}
		if why := brokercore.PlacementRefusal(program.bin, workspace)(program.path); why != "" {
			return nil, errors.New(why)
		}
		if lp, lpErr := pinCLI(input.Program, input.HostEnvNames); lpErr == nil {
			if why := brokercore.PlacementRefusal(input.Program, workspace)(lp.path); why == "" {
				lookupProgram = lp
			}
		}
	} else {
		return nil, errors.New("the program this pack runs for requests is not valid, so the broker did not start. Restart the jail with the pack selected")
	}
	c := Classifier{Source: input.Source, Argv: input.Classifier, Identities: input.ProgramIdentities,
		Roots: input.Roots, DefaultReadOnlyRoots: slices.Clone(input.DefaultReadOnlyRoots), Resources: input.Resources, Cells: input.Cells, Lookups: input.Lookups, Joins: input.Joins,
		ReadGrant: input.Version == callbrokerinput.SnapshotLaunchVersion || input.ReadStanding || input.ReadGrantStanding != ""}
	return &CLIHandler{inputFile: inputFile, original: append([]byte(nil), data...), input: input,
		workspace: workspace, shutdown: context.Background(), classifier: c, program: program, lookupProgram: lookupProgram, store: store, audit: audit}, nil
}

func readPrivateInput(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 {
		return nil, errors.New("this jail's pack settings file is missing or not private, so the broker did not start. Restart the jail")
	}
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, errors.New("yolo cannot read this jail's pack settings, so the broker did not start. Restart the jail")
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !opened.Mode().IsRegular() || opened.Mode().Perm() != 0o600 || !os.SameFile(info, opened) {
		return nil, errors.New("this jail's pack settings changed while yolo was reading them, so the broker did not start. Restart the jail")
	}
	data, err := io.ReadAll(io.LimitReader(file, (1<<20)+1))
	if err != nil || len(data) > 1<<20 {
		return nil, errors.New("this jail's pack settings are too large to read, so the broker did not start. Restart the jail")
	}
	return data, nil
}

var (
	errSelectedInputUnavailable = errors.New("this jail's pack settings are no longer available, so nothing ran. Restart the jail")
	errSelectedInputChanged     = errors.New("this jail's pack settings changed while it was running, so nothing ran. Restart the jail")
)

func (h *CLIHandler) live() error {
	data, err := readPrivateInput(h.inputFile)
	if err != nil {
		return errSelectedInputUnavailable
	}
	if !bytes.Equal(data, h.original) {
		return errSelectedInputChanged
	}
	if h.start != "" {
		if _, err := brokercore.Live(h.input.Source, h.scopePath, h.bound, h.start); err != nil {
			return errSelectedInputUnavailable
		}
	}
	return nil
}

func selectedInputAuditReason(err error) string {
	if errors.Is(err, errSelectedInputChanged) {
		return "selected-input-changed"
	}
	return "selected-input-unavailable"
}

// serveCLI is the operation used by Handle; it accepts only original argv and
// stdin bytes. A read runs through the same classifier and canonical executor as
// a lookup. A bound write revalidates current host authority, files one request
// or spends one exact grant, then invokes the canonical CLI with original stdin.
func (h *CLIHandler) serveCLI(ctx context.Context, op, jail string, argv []string, stdin []byte) (verdict Verdict, result CLIResult, err error) {
	auditSet, auditOutcome, auditReason, auditDigest := "refused", "refused", "request-invalid", ""
	defer func() {
		h.audit.Append(brokeraudit.Event{Event: "call", Service: h.input.Source, Jail: jail,
			Set: auditSet, Outcome: auditOutcome, Reason: auditReason, CommandDigest: auditDigest})
	}()
	if err := h.live(); err != nil {
		auditReason = selectedInputAuditReason(err)
		return Verdict{Verdict: "refused", Next: "Restart the jail with this pack selected."}, CLIResult{}, err
	}
	auditReason = "request-invalid"
	if jail == "" || len(argv) == 0 || (op != "evaluate" && op != "ask" && op != "act") {
		return Verdict{Verdict: "refused", Next: "Run the command again. If it fails the same way, restart the jail."}, CLIResult{}, errors.New("the broker received a request it cannot answer, so nothing ran")
	}
	if h.start == "" && (h.input.Version == callbrokerinput.SnapshotLaunchVersion || !h.input.ReadStanding || h.input.ReadGrantStanding != "granted" || h.input.ReadWithheld) {
		auditReason = "read-standing-missing"
		return Verdict{Verdict: "refused", Rule: "this pack has no read access", Next: "Ask the human to give this pack read access with yolo allow on the host."}, CLIResult{}, nil
	}
	classifier := h.classifier
	if h.start != "" {
		if jail != h.input.FrontJailID {
			return Verdict{Verdict: "refused", Next: "Run the command from the jail it was started in."}, CLIResult{}, errors.New("this request came from a different jail from the one this broker serves, so nothing ran")
		}
		sf, _, currentErr := h.currentAuthority()
		if currentErr != nil {
			return Verdict{Verdict: "refused", Next: currentErr.Error()}, CLIResult{}, currentErr
		}
		classifier.Roots = slices.Clone(sf.Repos)
		classifier.DefaultReadOnlyRoots = slices.Clone(sf.DefaultReadOnlyRoots)
	}
	answer, err := classifier.ClassifyCLI(ctx, argv, stdin, h.lookupWithClassifier(jail, classifier))
	if err != nil {
		var withheld *WithheldFactError
		if errors.As(err, &withheld) {
			auditReason = "read-withheld"
			return Verdict{Verdict: "refused", Rule: "a lookup needs approval first", Next: err.Error()}, CLIResult{}, nil
		}
		var readOnly *ReadOnlyDefaultRootError
		if errors.As(err, &readOnly) {
			auditReason = "read-only-default-root"
			return Verdict{Verdict: "refused", Rule: "a default read-only root cannot be written", Next: readOnly.NextStep()}, CLIResult{}, nil
		}
		auditReason = "classifier-failed"
		return Verdict{Verdict: "refused", Next: "The pack could not tell what this command would change, so nothing ran. This is a bug in the pack: report it to the pack's author. Running it again will fail the same way."}, CLIResult{}, err
	}
	if answer.Refused != nil {
		auditReason = "classifier-refused"
		return Verdict{Verdict: "refused", Rule: answer.Refused.Reason, Next: answer.Refused.NextStep}, CLIResult{}, nil
	}
	if answer.Local || answer.Classification == nil {
		auditReason = "local-command"
		return Verdict{Verdict: "refused", Next: "This command runs inside the jail, not through the host. Run it in the jail."}, CLIResult{}, nil
	}
	call := *answer.Classification
	h.applyFollows(ctx, &call, h.workspace)
	if len(call.Writes) != 0 {
		auditSet = "write"
	} else if len(call.Reads) != 0 {
		auditSet = "read"
	} else {
		auditReason = "classification-unknown"
		return Verdict{Verdict: "refused", Next: "The pack found nothing this command would change, so nothing ran. This is a bug in the pack: report it to the pack's author. Running it again will fail the same way."}, CLIResult{}, errors.New("the pack found nothing this command would change, so nothing ran")
	}
	// Routing is chosen from the host user config as it is now, after classification and
	// before any decision, and never from anything the jail sent (design 7.2).
	rc, ctxErr := h.routedContextFor(call)
	if ctxErr != nil {
		auditReason = "context-unavailable"
		return Verdict{Verdict: "refused", Rule: "yolo could not set up where this command runs", Next: ctxErr.Error()}, CLIResult{}, nil
	}
	call.contextDigest = rc.digest()
	ctx = withRoutedContext(ctx, rc)
	q := callRequest(h.input.Source, h.workspace, jail, h.start, h.bound.LaunchID, call, stdin)
	if rc != nil {
		q.ContextName, q.ContextDigest = rc.Name, rc.Digest
		q.Digest = brokerstore.CommandDigest(q)
	}
	auditDigest = q.Digest
	_, _, working, now, err := h.store.InspectContext(ctx)
	if err != nil {
		auditReason = "decision-store-failed"
		return Verdict{Verdict: "refused", Next: "yolo could not read its saved requests, so nothing ran. Run the command again. If it fails the same way, restart the jail."}, CLIResult{}, err
	}
	policy, err := h.operationPolicy(len(call.Reads) != 0)
	if err != nil {
		return Verdict{Verdict: "refused", Next: err.Error()}, CLIResult{}, err
	}
	decided := decideBundle(policy, call, working, h.workspace, h.input.Source, now)
	verdict = decided.Verdict
	bound := h.start != "" && (len(call.Writes) != 0 || len(decided.AskReads) != 0)
	if bound {
		q.OriginalArgv = slices.Clone(argv)
		q.Policy = oncePolicy
		q = bundleSubjects(q, call, decided)
	}
	auditDigest = q.Digest
	q = q.WithWorkingState(working, now).WithExecutionContext(ctx)
	verdict.Digest = q.Digest
	if bound {
		verdict, result, err = h.boundWrite(ctx, op, q, call, verdict, decided, stdin)
		auditReason = "decision-refused"
		if completedWriteResponse(err) {
			auditOutcome, auditReason = "ran", "host-cli-response-rejected"
		} else if op == "evaluate" {
			auditReason = "evaluation-only"
		}
		if op == "ask" && verdict.Verdict == "asks" {
			auditOutcome, auditReason = "pending", "approval-requested"
		}
		if op == "act" && verdict.Verdict == "runs" && err == nil {
			auditOutcome, auditReason = "ran", ""
		}
		return verdict, result, err
	}
	if len(call.Writes) != 0 {
		if verdict.Verdict == "runs" {
			verdict = Verdict{Verdict: "refused", Rule: "packs cannot make changes through the host yet", Next: "This pack cannot make changes through the host yet; yolo does not support that for packs. Nothing ran. Ask the human to do this on the host.", Digest: q.Digest}
			auditReason = "approval-inactive"
		} else if verdict.Verdict == "asks" {
			verdict.Next = "This pack cannot make changes through the host yet; yolo does not support that for packs. Nothing ran. Ask the human to do this on the host."
			auditReason = "approval-inactive"
		} else {
			auditReason = "decision-refused"
		}
	} else if verdict.Verdict != "runs" {
		auditReason = "decision-refused"
	}
	if op == "evaluate" {
		auditReason = "evaluation-only"
		return verdict, CLIResult{}, nil
	}
	if op == "ask" && len(call.Writes) != 0 {
		if verdict.Verdict == "asks" {
			auditReason = "approval-inactive"
		}
		return verdict, CLIResult{}, nil
	}
	if len(call.Writes) != 0 {
		return verdict, CLIResult{}, nil
	}
	if verdict.Verdict != "runs" {
		return verdict, CLIResult{}, nil
	}
	if err := h.live(); err != nil {
		auditReason = selectedInputAuditReason(err)
		return Verdict{Verdict: "refused", Next: "Restart the jail."}, CLIResult{}, err
	}
	if h.start != "" {
		if _, _, err := h.currentAuthority(); err != nil {
			return Verdict{Verdict: "refused", Next: err.Error()}, CLIResult{}, err
		}
	}
	err = h.snapshotReadTransaction(ctx, func(ctx context.Context) error {
		if err := h.validateSnapshotReadRoots(call); err != nil {
			return err
		}
		// The route is selected again at dispatch; an edit since the decision stops the call.
		if current, err := h.routedContextFor(call); err != nil || !sameContext(current, rc) {
			return errors.New("where this command runs changed while it was starting, so nothing ran. Run the command again")
		}
		var err error
		result, err = h.runProgramWithFences(ctx, call, stdin)
		return err
	})
	if err != nil {
		if executionCompleted(err) {
			auditOutcome, auditReason = "ran", "host-cli-response-rejected"
		} else {
			auditReason = "host-cli-failed"
		}
		if ctx.Err() != nil {
			auditOutcome = "canceled"
			auditReason = "host-cli-canceled"
		}
		return verdict, CLIResult{}, err
	}
	auditOutcome, auditReason = "ran", ""
	return verdict, result, nil
}

func (h *CLIHandler) lookupWithClassifier(jail string, classifier Classifier) LookupReader {
	return h.lookupReader(jail, classifier, false)
}

// lookupReader reads a declared lookup. Unless force is set it first decides the lookup's own
// read under the current policy and withholds the send when that read refuses or asks and no
// live answer covers it; force is for a spend whose request already names that read.
func (h *CLIHandler) lookupReader(jail string, classifier Classifier, force bool) LookupReader {
	return func(ctx context.Context, declared loopholedecl.CallBrokerLookup, args []string) (json.RawMessage, error) {
		if h.input.Version == callbrokerinput.SnapshotLaunchVersion && !snapshotTransactionHeld(ctx) {
			var data json.RawMessage
			if _, held := ctx.Value(workingStateKey{}).(workingState); !held && !force {
				// The transaction below holds the source lock, which the store snapshot also takes.
				working, now, err := h.workingFor(ctx)
				if err != nil {
					return nil, err
				}
				ctx = withWorkingState(ctx, working, now)
			}
			err := h.snapshotReadTransaction(ctx, func(ctx context.Context) error {
				sf, _, err := h.currentAuthority()
				if err != nil {
					return err
				}
				current := classifier
				current.Roots = slices.Clone(sf.Repos)
				current.DefaultReadOnlyRoots = slices.Clone(sf.DefaultReadOnlyRoots)
				data, err = h.lookupReader(jail, current, force)(ctx, declared, args)
				return err
			})
			return data, err
		}
		outcome, reason := "refused", "request-invalid"
		digest := ""
		defer func() {
			h.audit.Append(brokeraudit.Event{Event: "lookup", Service: h.input.Source, Jail: jail,
				Set: "read", Outcome: outcome, Reason: reason, CommandDigest: digest})
		}()
		if err := h.live(); err != nil {
			reason = selectedInputAuditReason(err)
			return nil, err
		}
		if h.start != "" {
			if _, _, err := h.currentAuthority(); err != nil {
				reason = "read-standing-missing"
				return nil, err
			}
		}
		if len(declared.CLI) == 0 || len(args) != 1 || args[0] == "" || strings.ContainsAny(args[0], "\x00\r\n") {
			return nil, errors.New("a lookup this pack makes was given values it cannot use, so it did not run. This is a bug in the pack: report it to the pack's author")
		}
		argv := make([]string, len(declared.CLI))
		used := false
		for i, word := range declared.CLI {
			if word == "{id}" {
				argv[i], used = args[0], true
			} else {
				argv[i] = word
			}
			if strings.Contains(argv[i], "{") {
				return nil, errors.New("a lookup this pack makes is missing a value, so it did not run. This is a bug in the pack: report it to the pack's author")
			}
		}
		if !used {
			return nil, errors.New("a lookup this pack makes names no id to look up, so it did not run. This is a bug in the pack: report it to the pack's author")
		}
		answer, err := classifier.ClassifyCLI(ctx, argv, nil, nil)
		if err != nil {
			reason = "classifier-failed"
			return nil, errors.New("a lookup this pack makes is not the read the pack declares, so it did not run. This is a bug in the pack: report it to the pack's author")
		}
		if answer.Refused != nil {
			reason = "classifier-refused"
			return nil, errors.New("a lookup this pack makes is not the read the pack declares, so it did not run. This is a bug in the pack: report it to the pack's author")
		}
		if answer.Classification == nil || len(answer.Classification.Writes) != 0 || len(answer.Classification.Reads) == 0 || !reflect.DeepEqual(answer.Classification.Argv, argv) {
			reason = "classifier-failed"
			return nil, errors.New("a lookup this pack makes is not the read the pack declares, so it did not run. This is a bug in the pack: report it to the pack's author")
		}
		if !force {
			held, err := h.gateLookup(ctx, declared.Name, args, *answer.Classification)
			if err != nil {
				return nil, err
			}
			if held != nil {
				reason = "read-withheld"
				return nil, held
			}
		}
		if err := h.live(); err != nil {
			reason = selectedInputAuditReason(err)
			return nil, err
		}
		if h.start != "" {
			if _, _, err := h.currentAuthority(); err != nil {
				reason = "read-standing-missing"
				return nil, err
			}
		}
		digest = callRequest(h.input.Source, h.workspace, jail, "", "", *answer.Classification, nil).Digest
		if err := h.validateSnapshotReadRoots(*answer.Classification); err != nil {
			return nil, err
		}
		if h.lookupProgram.path == "" {
			reason = "host-cli-failed"
			return nil, errors.New("the host program failed to look this up, so nothing ran. Check that the program works on the host, then run the command again")
		}
		result, err := h.lookupProgram.run(withoutStreamExecution(ctx), *answer.Classification, nil)
		if err != nil {
			if executionCompleted(err) {
				outcome, reason = "ran", "host-cli-response-rejected"
			} else if ctx.Err() != nil {
				outcome, reason = "canceled", "host-cli-canceled"
			} else {
				reason = "host-cli-failed"
			}
			return nil, errors.New("the host program failed to look this up, so nothing ran. Check that the program works on the host, then run the command again")
		}
		outcome = "ran"
		if result.ExitCode != 0 {
			reason = "host-cli-failed"
			return nil, errors.New("the host program failed to look this up, so nothing ran. Check that the program works on the host, then run the command again")
		}
		if len(result.Stdout) > classifierLimit || !json.Valid(result.Stdout) {
			reason = "host-cli-response-rejected"
			return nil, errors.New("the host program's answer to a lookup was not valid JSON or was too large, so nothing ran. Ask for less in the lookup, then run the command again")
		}
		if err := h.live(); err != nil {
			reason = selectedInputAuditReason(err)
			return nil, err
		}
		reason = ""
		return json.RawMessage(result.Stdout), nil
	}
}

const cliHandlerCallBudget = 30 * time.Second

// Handle is the production hostservice handler, not a test-only dispatcher.
// Only a fronted, host-identified connection reaches its operation boundary.
func (h *CLIHandler) Handle(s *hostservice.Session) {
	if !s.Fronted || s.JailID == "" || s.JailID == "unknown" {
		s.Stderr("Call broker requires the authenticated launch front; relaunch the jail.\n")
		s.Exit(64)
		return
	}
	allowed := map[string]bool{"op": true, "argv": true, "stdin": true, "stdin_mode": true, "aws_fence": true}
	for _, key := range s.Request.Keys() {
		if !allowed[key] {
			s.Stderr("Unsupported call broker field; update the client and retry.\n")
			s.Exit(64)
			return
		}
	}
	op, ok := s.Get("op")
	if !ok {
		s.Stderr("Missing operation; update the client and retry.\n")
		s.Exit(64)
		return
	}
	mode, ok := op.(string)
	if !ok {
		s.Stderr("Invalid operation; update the client and retry.\n")
		s.Exit(64)
		return
	}
	if mode == "status" {
		for _, key := range s.Request.Keys() {
			if key != "op" {
				s.Stderr("Unsupported status field; update the client and retry.\n")
				s.Exit(64)
				return
			}
		}
		h.lifetimes.Track(s.JailID)
		ctx, cancel := h.budget(h.shutdown, decideBudget)
		defer cancel()
		status, err := h.accessStatus(ctx, s.JailID)
		if err != nil {
			s.Stderr("Call broker status unavailable: " + err.Error() + "\n")
			s.Exit(64)
			return
		}
		data, err := json.Marshal(status)
		if err != nil {
			s.Stderr("Cannot encode status; check the selected pack and retry.\n")
			s.Exit(64)
			return
		}
		s.Stdout(string(data) + "\n")
		s.Exit(0)
		return
	}
	var argv []string
	raw, ok := s.Get("argv")
	if !ok {
		s.Stderr("Missing argv; update the client and retry.\n")
		s.Exit(64)
		return
	}
	list, ok := raw.([]any)
	if !ok || len(list) == 0 {
		s.Stderr("Invalid argv; update the client and retry.\n")
		s.Exit(64)
		return
	}
	for _, item := range list {
		word, ok := item.(string)
		if !ok {
			s.Stderr("Invalid argv; update the client and retry.\n")
			s.Exit(64)
			return
		}
		argv = append(argv, word)
	}
	var selector string
	if raw, has := s.Get("aws_fence"); has {
		var ok bool
		selector, ok = raw.(string)
		if !ok || h.input.Source != "aws" {
			s.Stderr("Invalid AWS fence selector; run YOLO_AWS_FENCE=<fence> aws ... with a configured fence name.\n")
			s.Exit(64)
			return
		}
	}
	requestContext := withAWSFenceSelector(h.shutdown, selector)
	var stdin []byte
	if encoded, has := s.Get("stdin"); has {
		value, ok := encoded.(string)
		if !ok || len(value) > 4<<20 {
			s.Stderr("Invalid stdin; narrow the request and retry.\n")
			s.Exit(64)
			return
		}
		var err error
		stdin, err = base64.StdEncoding.DecodeString(value)
		if err != nil {
			s.Stderr("Invalid stdin; retry with base64 bytes.\n")
			s.Exit(64)
			return
		}
	} else if mode == "act" {
		if rawMode, hasMode := s.Get("stdin_mode"); hasMode {
			stdinMode, ok := rawMode.(string)
			if !ok || stdinMode != "negotiate" {
				s.Stderr("Invalid stdin_mode; update the client and retry.\n")
				s.Exit(64)
				return
			}
			probeCtx, cancelProbe := h.budget(requestContext, decideBudget)
			wantsStream := h.probeStreamStdin(probeCtx, s.JailID, argv)
			cancelProbe()
			if !wantsStream {
				ctrl, err := json.Marshal(cliControlFrame{BufferStdin: true})
				if err != nil || s.WriteControl(ctrl) != nil {
					s.Exit(64)
					return
				}
				buf, err := frameproto.ReadRequestBytesBounded(s.Conn(), 3<<20)
				if err != nil {
					s.Exit(64)
					return
				}
				stdin = buf
			}
		}
	}
	h.lifetimes.Track(s.JailID)
	var se *streamExecution
	if mode == "act" {
		se = newStreamExecution(h.shutdown, s)
		defer se.close()
	}
	ctx, cancel := h.budget(requestContext, cliPhaseBudget(h.input.Source, mode, argv, decideBudget))
	defer cancel()
	verdict, result, err := h.serveCLI(withStreamExecution(ctx, se), mode, s.JailID, argv, stdin)
	if err == nil && mode == "act" && verdict.Verdict == "asks" && verdict.RequestID != "" {
		// An asking act holds in place for its answer; the source lock is not held meanwhile.
		gone, stopWatch := watchDisconnect(s.Conn())
		held := h.holdOutcome(gone, s.JailID, verdict)
		stopWatch()
		verdict = held.Verdict
		if held.Run {
			exec, cancelExec := h.budget(withResume(requestContext, held.Resume), cliPhaseBudget(h.input.Source, mode, argv, executeBudget))
			verdict, result, err = h.serveCLI(withStreamExecution(exec, se), mode, s.JailID, argv, stdin)
			cancelExec()
		}
	}
	if err != nil {
		if completedWriteResponse(err) {
			s.Stderr("Call broker host CLI response rejected after execution: " + verdict.Next + "\n")
			s.Exit(64)
			return
		}
		s.Stderr("Call broker refused: " + cliRefusalNext(verdict, err) + "\n")
		s.Exit(64)
		return
	}
	if mode == "evaluate" || mode == "ask" {
		data, err := json.Marshal(verdict)
		if err != nil {
			s.Stderr("Cannot encode verdict; check the selected pack and retry.\n")
			s.Exit(64)
			return
		}
		s.Stdout(string(data) + "\n")
		s.Exit(0)
		return
	}
	if verdict.Verdict != "runs" {
		s.Stderr(formatCLIVerdictMessage(h.input.Pack, h.input.Source, verdict) + "\n")
		s.Exit(verdictExit(verdict.Verdict))
		return
	}
	if se == nil || !se.streamed.Load() {
		s.StdoutBytes(result.Stdout)
		s.StderrBytes(result.Stderr)
	}
	s.Exit(result.ExitCode)
}

// probeStreamStdin checks whether the classifier marks this CLI call as a
// bidirectional streaming command (StreamStdin: true) before asking the client
// to buffer stdin upfront. Any error returns false so the normal path handles it.
func (h *CLIHandler) probeStreamStdin(ctx context.Context, jail string, argv []string) bool {
	if err := h.live(); err != nil || jail == "" || len(argv) == 0 {
		return false
	}
	classifier := h.classifier
	if h.start != "" {
		if jail != h.input.FrontJailID {
			return false
		}
		sf, _, err := h.currentAuthority()
		if err != nil {
			return false
		}
		classifier.Roots = slices.Clone(sf.Repos)
		classifier.DefaultReadOnlyRoots = slices.Clone(sf.DefaultReadOnlyRoots)
	}
	const emptySHA256 = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	ans, err := classifier.ClassifyCLIDigest(ctx, argv, emptySHA256, h.lookupWithClassifier(jail, classifier))
	return err == nil && ans.Refused == nil && !ans.Local && ans.Classification != nil && ans.Classification.StreamStdin
}

func formatCLIVerdictMessage(pack, source string, verdict Verdict) string {
	var origin string
	switch {
	case pack != "" && source != "" && pack != source:
		origin = " (pack " + pack + ", source " + source + ")"
	case pack != "":
		origin = " (pack " + pack + ")"
	case source != "":
		origin = " (source " + source + ")"
	}
	detail := joinVerdictDetail(verdict.Rule, verdict.Next)
	if detail == "" {
		return "Call broker " + verdict.Verdict + origin
	}
	return "Call broker " + verdict.Verdict + origin + ": " + detail
}

func joinVerdictDetail(rule, next string) string {
	rule = strings.TrimSpace(rule)
	next = strings.TrimSpace(next)
	if rule == "" {
		return next
	}
	if next == "" {
		return rule
	}
	if strings.HasPrefix(strings.ToLower(next), strings.ToLower(rule)) {
		return next
	}
	if strings.HasSuffix(rule, ".") || strings.HasSuffix(rule, "!") || strings.HasSuffix(rule, "?") {
		return rule + " " + next
	}
	return rule + ". " + next
}

// cliRefusalNext is the next step shown for a failed CLI call: the verdict's own, else the
// plain statement of a size cap or timeout the broker enforced, else the generic one.
func cliRefusalNext(verdict Verdict, err error) string {
	if verdict.Next != "" {
		return verdict.Next
	}
	if limit, ok := hostLimitMessage(err); ok {
		return limit
	}
	return "Check the host broker and retry"
}
