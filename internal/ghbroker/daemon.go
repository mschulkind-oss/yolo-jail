package ghbroker

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/brokeraudit"
	"github.com/mschulkind-oss/yolo-jail/internal/brokercore"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerpolicy"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/hostservice"
	"github.com/mschulkind-oss/yolo-jail/internal/jailhistory"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
	"github.com/mschulkind-oss/yolo-jail/internal/termsafe"
)

// daemon.go is the github-broker's host daemon, `yolo internal daemon github-broker`
// (docs/design/boundary-broker.md §4, step 1 of §11): one per jail, a loophole's host daemon
// behind yolo's own loopback-TLS front, so every connection carries the host-asserted jail
// id in its preamble (BB-D1).
//
// The read path is standing within host scope; an in-scope write files a pending request and
// waits for an exact host Allow-once decision before required audit and dispatch.

// Source is the GitHub broker's source name: the approval record's scope key, the store's
// directory and the audit log's `service`. It is also what packs/github's manifest declares
// as `brokered.source`, which is the spelling core reads.
const Source = "github"

// ReadCapability is what packs/github's manifest declares as `brokered.read_capability`: the
// capability `yolo allow github read` writes, which a refusal for want of a read grant names to
// a TOML user (config.BrokerNoReadRefusal). TestReadCapabilityIsTheManifests pins the two
// spellings together.
const ReadCapability = "read"

// SourceHost is the forge's hostname: what packs/github's manifest declares as
// `brokered.remote_host`, and what a wildcard scope note names (`*/*` on this host is "every
// repository on github.com"). The broker talks to no other host.
const SourceHost = "github.com"

// Request is the forwarder's frame, and the whole of what a jail can say: an argv, the
// repository it resolved, its stdin, and an agent name it reports. None of it is a
// decision, a grant, a jail identity or a duration (§9.3).
type Request struct {
	writeDeadline func(time.Time) // host connection sink bound, never decoded from a jail frame
	Invalid       string
	Op            string
	Version       int
	Mode          string
	Operation     string
	RequestID     string
	Number        int
	Numbers       []int
	Argv          []string
	Repo          string
	Stdin         []byte
	// StdinSent says the forwarder sent stdin, which is audited by digest even when the
	// command does not read it.
	StdinSent bool
	Agent     string
}

// Broker answers one jail's calls.
type Broker struct {
	authority *Authority
	delivery  RequiredDelivery
	execute   func(context.Context, []string, []byte, func([]byte), func([]byte)) RunResult
	waitLimit time.Duration
	shutdown  context.Context
	runner    *Runner // nil when the host has no gh, or one the broker will not run
	// unavailable is what a call is told when runner is nil; "" means the host has no gh.
	unavailable string
	scope       Scope
	workspace   string
	startID     string
	store       *brokerstore.Store
	lifetimes   brokercore.Lifetimes
	audit       *brokeraudit.Log
	log         io.Writer
	now         func() time.Time
	predictions brokercore.PredictionTracker
	// actVerdictOverrideForTest is a test-only seam to simulate a divergent act
	// verdict on equal inputs_digest through the real Handle path.
	actVerdictOverrideForTest func(string) string
	timers                    holdTimers
	livePolicy                func(repo string) (brokerpolicy.Policy, error)
	// resolveInjectedCell is a test seam for adapter-boundary differing-candidate cases.
	resolveInjectedCell func(ctx context.Context, fs *factSession, repo string) (string, error)
}

func (b *Broker) currentTime() time.Time {
	if b.now != nil {
		return b.now()
	}
	return time.Now()
}

func (b *Broker) checkPredictionDivergence(ctx context.Context, holder string, argv, repos []string, set string, stdin []byte, inputsDigest, actVerdict string) {
	if b == nil || b.audit == nil || inputsDigest == "" || actVerdict == "" {
		return
	}
	if b.actVerdictOverrideForTest != nil {
		actVerdict = b.actVerdictOverrideForTest(actVerdict)
	}
	sum := sha256.Sum256(stdin)
	stdinDigest := hex.EncodeToString(sum[:])
	cmdDigest := brokerstore.CommandDigest(brokerstore.Request{
		Argv:        argv,
		Repo:        strings.Join(repos, ","),
		StdinDigest: stdinDigest,
		Set:         set,
	})
	diverged, predicted := b.predictions.CheckAct(b.currentTime(), b.workspace, cmdDigest, inputsDigest, actVerdict)
	if !diverged {
		return
	}
	auditCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	b.audit.AppendContext(auditCtx, brokeraudit.Event{
		Event:            "prediction-diverged",
		Service:          Source,
		Jail:             holder,
		Workspace:        b.workspace,
		Argv:             argv,
		Repo:             strings.Join(repos, ","),
		CommandDigest:    cmdDigest,
		StdinDigest:      stdinDigest,
		InputsDigest:     inputsDigest,
		PredictedVerdict: predicted,
		ActVerdict:       actVerdict,
		Set:              "prediction-diverged",
		Outcome:          actVerdict,
		Reason:           fmt.Sprintf("predicted %s, act %s", predicted, actVerdict),
	})
}

// Main is `yolo internal daemon github-broker`: the core's daemon (brokercore.Daemon) around
// this source's broker.
func Main(argv []string) int {
	var b *Broker
	return brokercore.Daemon{
		Name:           "github-broker",
		Source:         Source,
		SelfCheck:      SelfCheck,
		SelfCheckUsage: "report the host gh and exit (used by `yolo check`)",
		NewHandler: func(ctx context.Context, scopeFile string, sf brokerscope.File, spawnCwd string, stderr io.Writer) (brokercore.Launch, int) {
			var cleanup func()
			b, cleanup = newBroker(sf, spawnCwd, stderr)
			l := brokercore.Launch{Handle: b.Handle, Store: b.store, Start: b.startID, Log: b.log, Cleanup: cleanup}
			if err := b.bindDaemonAuthority(ctx, scopeFile, sf, stderr); err != nil {
				return l, 1
			}
			return l, 0
		},
		// TOLD TO STOP, END gh FIRST: a gh in its own process group never saw the SIGTERM, so
		// the broker kills its gh children itself, the calls return inside the grace, and the
		// deferred cleanup, which removes the copy of the host's hosts.yml, runs.
		OnStop: func() {
			if b != nil && b.runner != nil {
				b.runner.Shutdown()
			}
		},
	}.Main(argv)
}

// bindDaemonAuthority binds the daemon's host authority and, for a snapshot launch, publishes
// the daemon's proof that it reads the snapshot. The proof is written only here (real daemon
// Main), once the lease is bound; failing either step refuses the launch with its next step.
func (b *Broker) bindDaemonAuthority(ctx context.Context, scopeFile string, sf brokerscope.File, stderr io.Writer) error {
	var err error
	b.authority, err = BindAuthority(scopeFile, sf, b.startID)
	if err != nil {
		fmt.Fprintln(stderr, "github-broker: refusing host authority:", err, "; relaunch the jail")
		return err
	}
	if err := brokerscope.PublishLaunchConsumer(b.authority.scope, b.startID); err != nil {
		fmt.Fprintln(stderr, "github-broker: cannot publish snapshot consumer proof:", err, "; relaunch the jail")
		return err
	}
	b.store.Revalidate = b.authority.Revalidate
	b.store.Audit = StoreAudit(b.audit)
	b.shutdown = ctx
	return nil
}

// newBroker builds a broker for one launch's scope file, logging what it starts with.
// spawnCwd is the directory the launch spawned it from, the workspace.
//
// THE LOG NAMES NO WORKSPACE, NO REPOSITORY AND NO HOST PATH. It is the daemon's stderr,
// which the launch appends to one file per loophole name under logs/, shared by every jail
// on the machine, and logs/ is the directory a `mounts` entry commonly exposes to a jail. So
// one jail could read every other workspace's path and approved private repositories there.
// The launch already discloses the scope, with each repository's sources, on its own terminal
// (writeScopeFiles), the jail's
// stderr names a refused gh, and the audit log, which yolo mounts into no jail, holds the rest.
func newBroker(sf brokerscope.File, spawnCwd string, log io.Writer) (*Broker, func()) {
	sweepRunDirs()
	runDir := newRunDir()
	startID, startErr := brokerstore.NewStartID()
	store := &brokerstore.Store{Dir: paths.BrokerSourceDir(Source), Source: Source, PublishRecords: true,
		PublishFailed: func(q brokerstore.Request, err error) {
			fmt.Fprintln(log, "github-broker: could not write the jail's record of request", q.ID+" (`yolo wait` there will not see its answer):", err)
		}}
	b := &Broker{
		// The start-time copy, used only by a broker no host authority is bound to; a bound
		// broker classifies against the file as it re-reads it (ServeContext).
		scope:     scopeOfFile(sf),
		workspace: sf.Workspace,
		startID:   startID,
		store:     store,
		audit: brokeraudit.Open(paths.BrokerAuditLog(), func(msg string) {
			fmt.Fprintln(log, "github-broker:", msg)
		}),
		// Production requests are surfaced in the host broker log; a configured on_request hook
		// may notify the user, while manual yolo approve remains the answer path without one.
		delivery: &logRequestDelivery{log: log},
		log:      log,
		now:      time.Now,
	}
	cleanup := func() {
		_ = b.authority.Close()
		b.endLifetimes()
		_ = os.RemoveAll(runDir)
	}
	if startErr != nil {
		b.unavailable = "could not create a fresh broker lifetime identity"
		fmt.Fprintln(log, "github-broker: refusing to start without a fresh broker lifetime identity:", startErr)
		return b, cleanup
	}
	r, err := NewRunner(RunnerOptions{RunDir: runDir, Getenv: os.Getenv,
		Refuse: placementRefusal(sf.Workspace, spawnCwd)})
	if err != nil {
		var refused *RefusedGHError
		if errors.As(err, &refused) {
			b.unavailable = refused.Why
			fmt.Fprintln(log, "github-broker: the host gh on PATH is inside a tree an agent writes, so the "+
				"broker will not run it; every call answers 69 and says why")
		} else {
			fmt.Fprintln(log, "github-broker: no gh on the host's PATH; every call answers 69")
		}
		return b, cleanup
	}
	b.runner = r
	fmt.Fprintln(log, "github-broker:", r.Summary())
	return b, func() {
		r.Close()
		cleanup()
	}
}

// placementRefusal is the loophole placement rule applied to the host gh
// (brokercore.PlacementRefusal).
func placementRefusal(workspaces ...string) func(gh string) string {
	return brokercore.PlacementRefusal("gh", workspaces...)
}

// SelfCheck is `doctor_cmd`: it reports the host gh the broker would run, and fails only
// when there is none.
func SelfCheck(w io.Writer) int {
	// Under run/ like a broker's, not the system temp dir: the check copies the host's
	// hosts.yml too, and run/ is where a copy a killed check left is collected.
	sweepRunDirs()
	dir := newRunDir()
	// `yolo check` runs this from the workspace, as a launch spawns the daemon, so the cwd is
	// checked as the workspace.
	cwd, _ := os.Getwd()
	r, err := NewRunner(RunnerOptions{RunDir: dir, Getenv: os.Getenv, Refuse: placementRefusal(cwd)})
	if err != nil {
		_ = os.RemoveAll(dir)
		var refused *RefusedGHError
		if errors.As(err, &refused) {
			fmt.Fprintln(w, "github-broker: "+refused.Why)
			return 1
		}
		fmt.Fprintln(w, "github-broker: no gh on the host's PATH; install the GitHub CLI and run `gh auth login`")
		return 1
	}
	defer r.Close()
	fmt.Fprintln(w, "github-broker: "+r.Describe())
	if !r.TokenRead {
		fmt.Fprintln(w, "github-broker: the host gh reports no GitHub login it can use; run `gh auth status` on the host")
	}
	return 0
}

// Handle is the hostservice handler: one frame in, gh's output and an exit code out.
func (b *Broker) Handle(s *hostservice.Session) {
	b.trackJail(b.holder(s.JailID))
	req := requestFrom(s)
	req.writeDeadline = func(deadline time.Time) { _ = s.Conn().SetWriteDeadline(deadline) }
	ctx := b.shutdown
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	// One request per connection. Any EOF or extra client bytes cancel its wait.
	done := make(chan struct{})
	go func() { defer close(done); var one [1]byte; _, _ = s.Conn().Read(one[:]); cancel() }()
	code := b.ServeContext(ctx, req, s.JailID, s.StdoutBytes, func(p []byte) { s.Stderr(string(p)) })
	_ = s.Conn().SetReadDeadline(time.Now())
	<-done
	s.Exit(code)
}

func (b *Broker) trackJail(jail string) { b.lifetimes.Track(jail) }

// holder is the request holder for a connection whose host-asserted jail identity is crossing
// (docs/reference/github-write-approval.md GWA-D1). The holder the request store, Authority.Revalidate
// and the standing check compare is paths.JailShortHash of the launch's container, taken from
// the scope file this broker bound; the crossing identity is the BASE NAME of the dir the
// launch published its endpoint in (svcendpoint's crossingIdentity), which is never that hash.
// So the crossing identity only GATES the holder: when it names a dir this launch publishes
// in — its container dir or one of its macos-user/`yolo host` session dirs — the holder is
// this launch's; any other value is returned unchanged, and since it is not this launch's
// holder, a connection through another launch's endpoint files, waits on and spends nothing
// for this one. The audit line keeps the crossing identity as its attribution.
func (b *Broker) holder(crossing string) string {
	if b.authority == nil {
		return crossing
	}
	return launchHolder(b.authority.scope.Container, crossing)
}

// launchHolder maps crossing to paths.JailShortHash(container) when it is one of the endpoint
// dir names a launch of container publishes under, and returns it unchanged otherwise.
func launchHolder(container, crossing string) string {
	if container == "" {
		return crossing
	}
	hash := paths.JailShortHash(container)
	dir := paths.HostServicesDirName(hash)
	if crossing == dir || (strings.HasPrefix(crossing, paths.HostServicesSessionPrefix(container)) && paths.IsHostServicesSessionDirName(crossing)) {
		return hash
	}
	return crossing
}

// endLifetimes refuses every request still pending from a jail served by this broker process;
// it ends no grant (brokercore.Lifetimes.EndAll).
func (b *Broker) endLifetimes() {
	b.lifetimes.EndAll(brokercore.LifetimeOwner{Name: "github-broker", Start: b.startID, Store: b.store, Log: b.log})
}

// requestFrom refuses malformed fields instead of dropping bytes or arguments.
func requestFrom(s *hostservice.Session) Request {
	var r Request
	if access, has := s.Get("access"); has {
		object, ok := access.(*jsonx.OrderedMap)
		if !ok || len(s.Request.Keys()) != 1 || s.Request.Keys()[0] != "access" {
			r.Invalid = "malformed access envelope"
			return r
		}
		for _, key := range object.Keys() {
			if key == "access" {
				r.Invalid = "nested access envelope"
				return r
			}
		}
		inner := requestFrom(&hostservice.Session{Request: object, JailID: s.JailID})
		if inner.Invalid == "" && (inner.Op == "" || inner.Version != AccessProtocolVersion) {
			inner.Invalid = "access envelope requires a versioned operation"
		}
		return inner
	}
	str := func(key string, dst *string) {
		if v, has := s.Get(key); has {
			var ok bool
			*dst, ok = v.(string)
			if !ok {
				r.Invalid = "malformed " + key
			}
		}
	}
	str("op", &r.Op)
	if v, has := s.Get("version"); has {
		typ := reflect.TypeOf(v)
		if typ == nil || typ.Name() != "jsonInt" || typ.PkgPath() != "github.com/mschulkind-oss/yolo-jail/internal/jsonx" || fmt.Sprint(v) != "1" {
			r.Invalid = "unsupported access protocol version"
		} else {
			r.Version = 1
		}
	}
	str("mode", &r.Mode)
	str("operation", &r.Operation)
	str("request", &r.RequestID)
	str("repo", &r.Repo)
	str("agent", &r.Agent)
	if v, has := s.Get("argv"); has {
		list, ok := v.([]any)
		if !ok {
			r.Invalid = "malformed argv"
		} else {
			for _, v := range list {
				a, ok := v.(string)
				if !ok {
					r.Invalid = "malformed argv"
					break
				}
				r.Argv = append(r.Argv, a)
			}
		}
	}
	if v, has := s.Get("stdin"); has {
		str, ok := v.(string)
		if !ok {
			r.Invalid = "malformed stdin"
		} else {
			data, err := base64.StdEncoding.DecodeString(str)
			if err != nil {
				r.Invalid = "malformed stdin"
			} else {
				r.Stdin, r.StdinSent = data, true
			}
		}
	}
	if r.Op != "" || r.Version != 0 {
		if r.Op == "" || r.Version != AccessProtocolVersion || (r.Op != "status" && r.Op != "evaluate" && r.Op != "ask" && r.Op != OpWorkingSetRequest) {
			r.Invalid = "unsupported access operation or version"
		}
		allowed := map[string]bool{"op": true, "version": true}
		if r.Op == "evaluate" || r.Op == "ask" {
			allowed["argv"], allowed["repo"], allowed["stdin"], allowed["agent"] = true, true, true, true
			if _, ok := s.Get("argv"); !ok || len(r.Argv) == 0 {
				r.Invalid = "access evaluate/ask requires argv"
			}
		}
		if r.Op == OpWorkingSetRequest {
			allowed["repo"], allowed["number"], allowed["numbers"], allowed["agent"] = true, true, true, true
			_, hasNum := s.Get("number")
			_, hasNums := s.Get("numbers")
			switch {
			case hasNum && hasNums:
				r.Invalid = "working-set-request cannot combine number and numbers"
			case hasNums:
				nums, errMsg := wireNumbers(s)
				if errMsg != "" {
					r.Invalid = errMsg
				} else {
					r.Numbers = nums
				}
			default:
				if n, ok := wireNumber(s); !ok || n <= 0 {
					r.Invalid = "working-set-request requires a positive number"
				} else {
					r.Number = n
				}
			}
		}
		for _, key := range s.Request.Keys() {
			if !allowed[key] {
				r.Invalid = "unsupported field in versioned access request: " + key
				break
			}
		}
		if r.Mode != "" || r.Operation != "" || r.RequestID != "" {
			r.Invalid = "access operation cannot be combined with a legacy operation"
		}
		if r.Op == "evaluate" {
			r.Mode = "evaluate"
		}
		if r.Op == "ask" {
			r.Mode = "ask"
		}
	} else if r.Mode != "" {
		r.Invalid = "unversioned decision mode"
	}
	return r
}

// Serve classifies and, for a standing read, runs one call, returning its exit code. It
// appends the audit line whatever happened (BB-P7).
func (b *Broker) Serve(req Request, jail string, stdout, stderr func([]byte)) int {
	return b.ServeContext(context.Background(), req, jail, stdout, stderr)
}

func (b *Broker) jailLaunchID() string {
	if b.authority != nil && b.authority.scope.JailLaunchID != "" {
		return b.authority.scope.JailLaunchID
	}
	return jailhistory.NoLaunchID
}

func ghCallAuthority(ev brokeraudit.Event) string {
	switch {
	case ev.Request != "":
		return "approval " + ev.Request
	case ev.Grant != "":
		return "grant " + ev.Grant
	case ev.Set == "read" && ev.Outcome == "ran":
		return "read"
	case ev.Outcome == "ran":
		return "standing"
	default:
		return ev.Outcome
	}
}

// ServeContext is the same production handler with a cancellable caller lifetime.
func (b *Broker) ServeContext(ctx context.Context, req Request, jail string, stdout, stderr func([]byte)) int {
	start := b.now()
	ev := brokeraudit.Event{Event: "call", Service: Source, Jail: jail, Workspace: b.workspace,
		Agent: agentName(req.Agent), AgentReported: agentName(req.Agent) != "", Argv: req.Argv}
	if b.runner != nil {
		ev.GHVersion = b.runner.Version
	}
	if req.StdinSent {
		sum := sha256.Sum256(req.Stdin)
		ev.Stdin = &brokeraudit.Stdin{Bytes: len(req.Stdin), SHA256: hex.EncodeToString(sum[:])}
	}
	say := func(msg string) { stderr([]byte("github-broker: " + msg + "\n")) }
	finish := func(code int) int {
		ev.Exit = &code
		ev.ElapsedMs = b.now().Sub(start).Milliseconds()
		// A canceled host command may have partially completed. Record that terminal state
		// without implying it is safe to retry, using a bounded context for this audit only.
		if ctx.Err() != nil && ev.Outcome == "ran" && ev.Request != "" && ev.Grant != "" {
			ev.Outcome = "canceled"
			ev.Reason = "caller canceled while the host command was running; inspect its effect before any retry"
		}
		auditBudget := 5 * time.Second
		if ctx.Err() != nil {
			auditBudget = 250 * time.Millisecond
		}
		auditCtx, cancel := context.WithTimeout(context.Background(), auditBudget)
		defer cancel()
		b.audit.AppendContext(auditCtx, ev)
		if ev.Event == "call" {
			authority := ghCallAuthority(ev)
			if b.log != nil {
				reqPart := ""
				if ev.Request != "" {
					reqPart = " request=" + ev.Request
				}
				fmt.Fprintf(b.log, "github-broker: call: set=%s outcome=%s authority=%s rc=%d elapsed_ms=%d%s\n",
					ev.Set, ev.Outcome, authority, code, ev.ElapsedMs, reqPart)
			}
			// Emit call.* event for writes, refusals, and approvals only (JH-D19: plain reads stay in audit.jsonl).
			plainRead := ev.Set == "read" && ev.Outcome == "ran" && ev.Request == "" && ev.Grant == ""
			if !plainRead && b.workspace != "" && b.store != nil && b.store.PublishRecords {
				kind := jailhistory.KindCallRan
				if ev.Outcome == "refused" || ev.Outcome == "needs-approval" {
					kind = jailhistory.KindCallRefused
				}
				jailhistory.AppendBestEffort(b.workspace, jailhistory.Event{
					Launch:    b.jailLaunchID(),
					By:        jailhistory.SideHost,
					Kind:      kind,
					ID:        ev.Request,
					Source:    Source,
					Command:   termsafe.Visible(shquote.JoinDisplay(brokerstore.SummaryArgv(req.Argv))),
					Authority: authority,
					RC:        jailhistory.IntPtr(code),
					ElapsedMS: jailhistory.Int64Ptr(ev.ElapsedMs),
					Reason:    ev.Reason,
				})
			}
		}
		return code
	}
	var responseDecision Decision
	var responsePolicy brokerstore.Policy
	var responseScope Scope
	var responseAuthInvalid bool
	answerEvaluation := func(v evaluation) int {
		if req.Mode == "evaluate" || req.Mode == "ask" {
			if v.Canonical == nil {
				v.Canonical = req.Argv
			}
			if v.InputsDigest == "" {
				v.InputsDigest = ghInputsDigest(b.holder(jail), responseDecision, responsePolicy, responseScope, req.Stdin, b.runner != nil, responseAuthInvalid, v.facts)
			}
			v = newPrediction(req, responseDecision, v)
			b.predictions.Record(b.currentTime(), b.workspace, v.CommandDigest, v.InputsDigest, v.Verdict)
		}
		ev.Event, ev.Set, ev.Outcome, ev.Reason = "evaluate", "evaluate", v.Verdict, v.Rule
		ev.CommandDigest, ev.InputsDigest = v.CommandDigest, v.InputsDigest
		stdout(writeEvaluationJSON(v))
		return finish(0)
	}
	if req.Op != "" {
		if req.Version != AccessProtocolVersion || (req.Op != "status" && req.Op != "evaluate" && req.Op != "ask" && req.Op != OpWorkingSetRequest) {
			req.Invalid = "unsupported access operation or version"
		}
		if req.Op == "evaluate" {
			req.Mode = "evaluate"
		}
		if req.Op == "ask" {
			req.Mode = "ask"
		}
		if req.Op == "status" && (req.Mode != "" || req.Operation != "" || req.RequestID != "") {
			req.Invalid = "access status cannot be combined with a legacy operation"
		}
	} else if req.Version != 0 {
		req.Invalid = "access protocol version requires an operation"
	}
	if req.Mode != "" && req.Mode != "evaluate" && req.Mode != "ask" {
		ev.Set, ev.Outcome, ev.Reason = "refused", "refused", "unknown decision mode"
		say("unknown decision mode; retry with an act or evaluate request")
		return finish(ExitUsage)
	}
	if req.Invalid != "" {
		ev.Set = "refused"
		ev.Outcome = "refused"
		ev.Reason = req.Invalid
		say(req.Invalid + "; retry with a valid forwarder frame")
		return finish(ExitUsage)
	}
	if (req.Mode == "evaluate" || req.Mode == "ask") && req.Operation != "" {
		ev.Set, ev.Outcome, ev.Reason = "refused", "refused", "evaluate cannot be combined with a status operation"
		say(ev.Reason + "; send either a status operation or an evaluate call")
		return finish(ExitUsage)
	}
	holder := b.holder(jail)
	if (req.Mode == "evaluate" || req.Mode == "ask") && b.authority != nil && holder != paths.JailShortHash(b.authority.scope.Container) {
		v := evaluation{Verdict: "refused", Rule: "this endpoint does not serve the asserted jail", Canonical: req.Argv}
		return answerEvaluation(v)
	}
	if req.Op == OpWorkingSetRequest {
		return finish(b.serveWorkingSetRequest(ctx, req, jail, stdout, stderr, &ev))
	}
	if req.Op == "status" {
		bounded, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		status, err := b.accessStatus(bounded, jail)
		if err != nil {
			status.State = "unreachable"
			status.Next = "run `yolo check` on the host, then relaunch this jail"
		}
		stdout(marshalAccess(status))
		if err != nil {
			ev.Set, ev.Outcome, ev.Reason = "status", "unreachable", safe(err.Error())
		} else {
			ev.Set, ev.Outcome = "status", "status"
		}
		return finish(0)
	}
	if req.Operation != "" {
		bounded, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		ctx = bounded
		ev.Set = "status"
		ev.Outcome = "status"
		if req.Operation != "status" && req.Operation != "wait" {
			say("unknown operation; use `yolo gh status <request>`")
			return finish(ExitUsage)
		}
		return finish(b.requestStatus(ctx, req, b.holder(jail), stdout, stderr))
	}

	if len(req.Stdin) > StdinCap {
		ev.Set, ev.Outcome, ev.Reason = "refused", "refused", "stdin over the 1 MiB cap"
		say(fmt.Sprintf("refused: standard input is %d bytes, over the %d-byte cap", len(req.Stdin), StdinCap))
		return finish(ExitUsage)
	}
	// A BOUND BROKER CLASSIFIES AGAINST THE SCOPE FILE AS IT READS IT NOW, not the copy it took
	// at start (docs/reference/live-config-apply.md "GitHub scope live", LA-D10): a host `yolo config apply` that
	// rewrote the file's repositories widens or narrows this broker at this request.
	scope := b.scope
	if b.authority != nil {
		f, err := b.authority.live()
		if err != nil {
			ev.Set, ev.Outcome, ev.Reason = "refused", "refused", err.Error()
			if req.Mode == "evaluate" || req.Mode == "ask" {
				return answerEvaluation(evaluation{Verdict: "refused", Rule: err.Error(), Canonical: req.Argv})
			}
			say("current host authority refused: " + err.Error() + "; repair the host policy or relaunch the jail")
			return finish(ExitNoPerm)
		}
		scope = scopeOfFile(f)
	}
	d := Classify(req.Argv, req.Repo, scope)
	responseDecision = d
	responseScope = scope
	fs := b.newFactSession()
	scoped := b.scopedMode()
	// READ IS THE FLOOR in legacy mode (BB-D108): a selected pack's broker grants nothing
	// until a read grant covers the repository. In scoped policy mode, reads are mediated
	// by the single repository read cell and do not gate writes.
	if !scoped && (!brokerscope.HoldsRead(scope.grants) || d.Outcome == OutcomeStanding || d.Outcome == OutcomeWindowed) {
		if repo, missing := scope.unread(d.Repos); missing {
			ev.Repo = strings.Join(d.Repos, ",")
			ev.Set, ev.Outcome, ev.Reason = "refused", "refused", "no read grant"
			if req.Mode == "evaluate" || req.Mode == "ask" {
				return answerEvaluation(evaluation{Verdict: "refused", Rule: "no read grant", Canonical: d.Argv})
			}
			say("refused: " + config.BrokerNoReadRefusal(Source, ReadCapability, repo, scope.live))
			return finish(ExitUsage)
		}
	}
	var policy brokerstore.Policy
	if b.authority != nil && (d.Outcome == OutcomeStanding || d.Outcome == OutcomeWindowed) {
		current, resolved, err := b.authority.Classify(req.Argv, req.Repo)
		if err != nil {
			ev.Set = "refused"
			ev.Outcome = "refused"
			ev.Reason = err.Error()
			if req.Mode == "evaluate" || req.Mode == "ask" {
				return answerEvaluation(evaluation{Verdict: "refused", Rule: err.Error(), Canonical: d.Argv})
			}
			say("current host authority refused: " + err.Error() + "; repair the host policy or relaunch the jail")
			return finish(ExitNoPerm)
		}
		// Authority.Classify rejects a standing read-write policy before reaching this point;
		// standing reads keep their original path and windowed writes stay request-gated.
		d = current
		policy = resolved
		responseDecision = d
		responsePolicy = policy
	}
	ev.Repo = strings.Join(d.Repos, ",")
	if d.Argv != nil {
		ev.Argv = d.Argv
	}
	if req.Mode == "evaluate" || req.Mode == "ask" {
		v := evaluation{Verdict: "runs", Rule: d.Reason, Canonical: d.Argv}
		switch d.Outcome {
		case OutcomeRefused, OutcomeOutOfScope:
			v = decideWrite(d, writeDecisionFacts{})
		case OutcomeWindowed:
			v = b.evaluateWrite(ctx, fs, req, holder, d, policy)
		case OutcomeStanding:
			if scoped {
				readDec, opDec, coveredBy, until, readErr := b.decideRead(ctx, firstRepo(d.Repos))
				if readErr != nil {
					v = evaluation{Verdict: "refused", Rule: readErr.Error(), Canonical: d.Argv}
				} else {
					switch readDec {
					case brokerpolicy.Refuse:
						rule := "read is refused by policy"
						if opDec.Ceiling.Origin != "" {
							rule = "read is refused by " + opDec.Ceiling.Origin
						} else if opDec.Ask.Origin != "" {
							rule = "read is refused by " + opDec.Ask.Origin
						}
						v = evaluation{Verdict: "refused", Rule: rule, Canonical: d.Argv}
					case brokerpolicy.Hold:
						v = evaluation{Verdict: "asks", Rule: "read requires approval", Canonical: d.Argv}
					case brokerpolicy.Run:
						if coveredBy != "" {
							v.CoveredBy = coveredBy
							if !until.IsZero() {
								v.facts.reliesOnUntil = until
							}
						}
					}
				}
			}
			if v.Verdict == "runs" {
				if b.runner == nil && b.execute == nil {
					v = evaluation{Verdict: "refused", Rule: "host gh is unavailable", Canonical: d.Argv}
				} else if d.Path == "auth status" && !slices.Contains(d.Argv, "--help") {
					_, invalid := authStatusJSONField(d.Argv)
					if invalid != nil {
						responseAuthInvalid = true
						v = evaluation{Verdict: "refused", Rule: "auth status: unknown JSON field " + fmt.Sprintf("%q", *invalid), Canonical: d.Argv}
					}
				}
			}
		}
		if req.Mode == "ask" && v.Verdict == "asks" {
			var requestID string
			var coverage askCoverage
			var askErr error
			if d.Outcome == OutcomeStanding {
				requestID, coverage, askErr = b.fileReadAsk(ctx, req, holder, d)
			} else {
				requestID, coverage, askErr = b.fileAsk(ctx, fs, req, holder, d, policy, v.facts)
			}
			if askErr != nil {
				v.Verdict = "refused"
				v.Rule = safe(askErr.Error())
				v.Next = []accessNext{{Who: "human", Where: "host", Run: "repair the broker policy or limits, then retry `yolo access --ask`"}}
			} else if coverage.By != "" {
				v.Verdict = "runs"
				v.CoveredBy = coverage.By
				if strings.HasPrefix(coverage.By, "timed grant ") || strings.HasPrefix(coverage.By, "Allow once ") {
					v.Rule = coverage.By + " arrived before filing; it was not spent"
				} else {
					v.Rule = coverage.By + " arrived before filing; no request was filed"
				}
				if !coverage.Expires.IsZero() {
					expires := coverage.Expires
					v.ReliesOnUntil = &expires
				}
			} else {
				v.RequestID = requestID
				v.Next = []accessNext{{Who: "agent", Where: "jail", Run: "yolo wait " + requestID}, {Who: "human", Where: "host", Run: "yolo approve " + requestID}}
			}
		}
		return answerEvaluation(v)
	}
	switch d.Outcome {
	case OutcomeRefused:
		inputsDigest := ghInputsDigest(holder, d, policy, scope, req.Stdin, b.runner != nil, false, writeDecisionFacts{})
		b.checkPredictionDivergence(ctx, holder, d.Argv, d.Repos, d.Set, req.Stdin, inputsDigest, "refused")
		ev.Set, ev.Outcome, ev.Reason = "refused", "refused", d.Reason
		say("refused: " + d.Reason)
		return finish(ExitUsage)
	case OutcomeOutOfScope:
		inputsDigest := ghInputsDigest(holder, d, policy, scope, req.Stdin, b.runner != nil, false, writeDecisionFacts{})
		b.checkPredictionDivergence(ctx, holder, d.Argv, d.Repos, d.Set, req.Stdin, inputsDigest, "refused")
		ev.Set, ev.Outcome, ev.Reason = "out-of-scope", "refused", d.Reason
		say("out of scope: " + d.Reason)
		return finish(ExitUsage)
	case OutcomeWindowed:
		code, msg := b.windowWithScope(ctx, fs, req, b.holder(jail), scope, stdout, stderr, &ev)
		if ev.Set == "" {
			// A write a user grant, working-set entry or timed grant covered names that set.
			ev.Set = d.Set
		}
		if ev.Outcome != "ran" {
			ev.Outcome = "refused"
			if code == ExitTempFail {
				ev.Outcome = "pending"
			}
		}
		ev.Reason, _, _ = strings.Cut(msg, "\n") // the audit keeps the sentence, not the menu
		if msg != "" {
			say(msg)
		}
		return finish(code)
	}

	// A standing read.
	if scoped {
		readDec, opDec, _, _, readErr := b.decideRead(ctx, firstRepo(d.Repos))
		if readErr != nil {
			ev.Set, ev.Outcome, ev.Reason = "refused", "refused", readErr.Error()
			say("refused: " + readErr.Error())
			return finish(ExitNoPerm)
		}
		switch readDec {
		case brokerpolicy.Refuse:
			rule := "read is refused by policy"
			if opDec.Ceiling.Origin != "" {
				rule = "read is refused by " + opDec.Ceiling.Origin
			} else if opDec.Ask.Origin != "" {
				rule = "read is refused by " + opDec.Ask.Origin
			}
			ev.Set, ev.Outcome, ev.Reason = "refused", "refused", rule
			say("refused: " + rule)
			return finish(ExitNoPerm)
		case brokerpolicy.Hold:
			code, msg := b.holdAndRunRead(ctx, req, b.holder(jail), d, stdout, stderr, &ev)
			ev.Set = d.Set
			if ev.Outcome != "ran" {
				ev.Outcome = "refused"
				if code == ExitTempFail {
					ev.Outcome = "pending"
				}
			}
			ev.Reason, _, _ = strings.Cut(msg, "\n")
			if msg != "" {
				say(msg)
			}
			return finish(code)
		}
	}
	ev.Set = d.Set
	if b.runner == nil {
		inputsDigest := ghInputsDigest(holder, d, policy, scope, req.Stdin, false, false, writeDecisionFacts{})
		b.checkPredictionDivergence(ctx, holder, d.Argv, d.Repos, d.Set, req.Stdin, inputsDigest, "refused")
		ev.Outcome, ev.Reason = "unavailable", "no gh on the host"
		msg := "the host has no gh on its PATH; install the GitHub CLI on the host and run `gh auth login` there"
		if b.unavailable != "" {
			ev.Reason, msg = "host gh refused", b.unavailable
		}
		say(msg)
		return finish(ExitUnavailable)
	}
	if d.Path == "auth status" && !slices.Contains(d.Argv, "--help") {
		_, invalid := authStatusJSONField(d.Argv)
		actVerdict := "runs"
		if invalid != nil {
			actVerdict = "refused"
		}
		inputsDigest := ghInputsDigest(holder, d, policy, scope, req.Stdin, true, invalid != nil, writeDecisionFacts{})
		b.checkPredictionDivergence(ctx, holder, d.Argv, d.Repos, d.Set, req.Stdin, inputsDigest, actVerdict)
		return finish(b.answerAuthStatus(d.Argv, scope, &ev, stdout, stderr, say))
	}
	inputsDigest := ghInputsDigest(holder, d, policy, scope, req.Stdin, true, false, writeDecisionFacts{})
	b.checkPredictionDivergence(ctx, holder, d.Argv, d.Repos, d.Set, req.Stdin, inputsDigest, "runs")
	var stdin []byte
	if d.ReadsStdin {
		stdin = req.Stdin
		if stdin == nil {
			stdin = []byte{}
		}
	}
	res := b.runner.RunWithTimeout(b.runner.TimeoutFor(d), d.Argv, stdin, stdout, stderr)
	ev.Outcome = "ran"
	ev.BytesOut, ev.Redactions = res.BytesOut, res.Redactions
	if res.Redactions > 0 {
		fmt.Fprintf(b.log, "github-broker: redacted the host token %d time(s) from `gh %s` — a "+
			"classifier bug: that command should have been refused\n", res.Redactions, d.Path)
	}
	code := res.Exit
	if code == ghExitAuth {
		// §3.5: no host login is the broker's unavailability, not the jail's missing token.
		say(noHostLogin)
		ev.Reason = "gh exited 4: no host login"
		code = ExitUnavailable
	}
	return finish(code)
}

// noHostLogin is what a call is told when the host gh has no login the broker can use.
const noHostLogin = "the host's gh has no usable GitHub login; run `gh auth status` on the host. " +
	"The broker never starts a login."

// answerAuthStatus is a jail's `gh auth status`, which the broker answers itself (BB-D65):
// who the jail is logged in as, through what, and which repositories it may use. gh's own
// answer describes the host's login, the path of the run dir's hosts.yml copy, the token's
// prefix and its scopes, none of which means anything in the jail or decides anything there:
// the broker's sets and scope do. The host gh is asked only for the active account, and only
// the login and the state of gh's check of it are used.
//
// The text keeps gh's own first lines (`github.com`, then `✓ Logged in to github.com account
// <login>`), so a script that greps for them still matches; `--json hosts` keeps gh's shape,
// with the token source naming the broker and no scopes. Exit 0 when logged in, as gh's; no
// usable host login is the broker's 69, as for every other call.
func authStatusJSONField(argv []string) (string, *string) {
	jsonFields := ""
	found := false
	for i, a := range argv {
		if v, ok := strings.CutPrefix(a, "--json="); ok {
			jsonFields, found = v, true
		} else if a == "--json" {
			jsonFields, found = "", true
			if i+1 < len(argv) {
				jsonFields = argv[i+1]
			}
		}
	}
	if !found {
		return "", nil
	}
	for _, field := range strings.Split(jsonFields, ",") {
		field = strings.TrimSpace(field)
		if field == "" || field != "hosts" {
			invalid := field
			return jsonFields, &invalid
		}
	}
	return jsonFields, nil
}

func (b *Broker) answerAuthStatus(argv []string, scope Scope, ev *brokeraudit.Event, stdout, stderr func([]byte),
	say func(string)) int {
	jsonFields, invalid := authStatusJSONField(argv)
	if invalid != nil {
		stderr([]byte(fmt.Sprintf("Unknown JSON field: %q\nAvailable fields:\n  hosts\n", *invalid)))
		ev.Outcome, ev.Reason = "refused", "auth status: unknown JSON field"
		return 1
	}
	acct, err := b.runner.ActiveAccount()
	ev.Outcome = "ran"
	if err != nil || acct.Login == "" || acct.State != "success" {
		ev.Reason = "auth status: no usable host login"
		say(noHostLogin)
		return ExitUnavailable
	}
	ev.Reason = "auth status: answered by the broker"
	login := termsafe.Visible(acct.Login)
	var out []byte
	if jsonFields != "" {
		type entry struct {
			State       string `json:"state"`
			Active      bool   `json:"active"`
			Host        string `json:"host"`
			Login       string `json:"login"`
			TokenSource string `json:"tokenSource"`
			GitProtocol string `json:"gitProtocol"`
		}
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		_ = enc.Encode(map[string]any{"hosts": map[string][]entry{"github.com": {{State: "success",
			Active: true, Host: "github.com", Login: acct.Login, TokenSource: "github-broker (host)",
			GitProtocol: acct.GitProtocol}}}})
		out = buf.Bytes()
	} else {
		out = []byte("github.com\n" +
			"  ✓ Logged in to github.com account " + login + " through yolo's github-broker; the token " +
			"stays on the host\n" +
			"  - Repositories this jail can use: " + scope.describe() + "\n")
	}
	ev.BytesOut = int64(len(out))
	stdout(out)
	return 0
}

// agentName keeps a reported agent name to something printable and short, since it is
// the jail's word.
func agentName(s string) string {
	if len(s) > 40 {
		s = s[:40]
	}
	for _, r := range s {
		if !(r == '-' || r == '_' || r == '.' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z') {
			return ""
		}
	}
	return s
}
