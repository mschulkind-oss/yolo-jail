package supervisor

// admit.go adds a daemon to a running supervisor (docs/design/attach-daemon-activation.md §§3-6).
//
// The admitter starts only what the launch froze as eligible (additions.go), as children of this
// supervisor, so an added daemon belongs to the jail and not to the session that asked for it. The
// protocol is two steps because the host composes the clients of an address before anything listens
// there: `prepare` reserves the address and starts nothing, the host writes the entry snapshot, and
// `commit` reads that snapshot and starts what is missing.
//
// It adds and never replaces. A daemon that has been ready once is stopped only with the
// supervisor; its address and token never change, even when it is started again after a failure.

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/jailtrace"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

const (
	// reservationTTL is how long a prepared address waits for its commit.
	reservationTTL = 30 * time.Second
	// readyDeadline is how long a committed daemon has to answer ready for the first time.
	readyDeadline = 30 * time.Second
	// cleanupMargin is how long past the terminate grace a stopped child may take to be reaped
	// before the reply says its cleanup is unconfirmed.
	cleanupMargin = time.Second
)

// clock is the admitter's timer, so a test advances time instead of waiting for it.
type clock interface {
	After(d time.Duration) <-chan time.Time
}

type realClock struct{}

func (realClock) After(d time.Duration) <-chan time.Time { return time.After(d) }

// Inputs is what one entry's yolo-user-env.sh gives every process: never the per-agent files.
type Inputs struct {
	// Exports are the channel's plain exports, which win over the launch environment.
	Exports map[string]string
	// Defaults are the env_sources lines, which lose to it.
	Defaults map[string]string
	// Tokens are the caller tokens, exported or only recorded, by variable.
	Tokens map[string]string
}

// InputReader reads the Inputs of the named entry snapshot under home, or of the shared file the
// boot hydrated when snapshot is "". It is handed in because the file's grammar belongs to
// internal/entrypoint, which imports this package.
type InputReader func(home, snapshot string) (Inputs, error)

// The states a daemon is reported in.
const (
	StateEligible = "eligible" // never started; startable
	StatePrepared = "prepared" // its address is reserved; nothing runs
	StateStarting = "starting" // supervised, and the current process has not answered ready
	StateReady    = "ready"    // the current process answered ready
	StateStopping = "stopping" // never became ready; being stopped
	StateFailed   = "failed"   // never became ready; stopped
	StateExited   = "exited"   // was ready once; ended, and its restart policy gave up
	StateRunning  = "running"  // a boot daemon with a live process: it reports readiness to the boot
	StateDown     = "down"     // a boot daemon with no live process
)

// attempt is one commit's supervision of one daemon, across its restarts. Guarded by admitter.mu.
type attempt struct {
	a         *admitter
	rec       *added
	c         *child
	state     string
	err       string
	everReady bool
	// generation counts this attempt's processes and live says the latest is running, so an answer
	// left in a dead process's pipe never vouches for its successor.
	generation int
	live       bool
	pid        int
	quit       chan struct{} // ends the supervise loop
	quitting   bool
	gone       chan struct{} // closed when the supervise loop has returned
	settled    chan struct{} // closed at the first ready, or once a failure is cleaned up
	isSettled  bool
}

// added is one eligible daemon's whole history in this jail.
type added struct {
	Addition
	// published says a commit named this daemon's address and token to clients: both are fixed.
	published bool
	address   string
	token     string
	held      *reservation
	cur       *attempt
}

// preparation is one `prepare`, by its handle.
type preparation struct {
	handle    string
	requestID string
	names     []string
	state     string // prepPending, prepCommitted, prepCancelled or prepExpired
	snapshot  string
	done      chan struct{} // closed when it leaves prepPending
}

const (
	prepPending   = "pending"
	prepCommitted = "committed"
	prepCancelled = "cancelled"
	prepExpired   = "expired"
)

type admitter struct {
	mu        sync.Mutex
	instance  string
	home      string
	base      map[string]string
	inputs    InputReader
	clk       clock
	trace     *jailtrace.Writer
	slog      *supervisorLogger
	daemons   map[string]*added
	order     []string
	conflicts map[string]bool
	handles   map[string]*preparation
	requests  map[string]*preparation
	closed    bool
	closing   chan struct{}
	// supervise runs a child's loop in the supervisor's own accounting; Run sets it.
	supervise func(c *child, stop <-chan struct{}, finished func())
	// boot reports the daemons started at boot; Run sets it.
	boot func() []DaemonStatus
}

func newAdmitter(additions []Addition, conflicts map[string]bool, inputs InputReader, clk clock) *admitter {
	home := os.Getenv("JAIL_HOME")
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	a := &admitter{
		instance: os.Getenv(paths.LaunchIDEnv), home: home, inputs: inputs, clk: clk,
		daemons: map[string]*added{}, conflicts: conflicts,
		handles: map[string]*preparation{}, requests: map[string]*preparation{},
		closing: make(chan struct{}),
	}
	if a.instance == "" {
		// A launch that recorded no id: status still tells the host what to name.
		a.instance = randomID()
	}
	for _, add := range additions {
		a.daemons[add.Name] = &added{Addition: add}
		a.order = append(a.order, add.Name)
	}
	a.base = launchEnviron(os.Environ(), home, inputs)
	return a
}

func randomID() string {
	var b [16]byte
	_, _ = rand.Read(b[:]) // crypto/rand.Read never fails (Go 1.24)
	return hex.EncodeToString(b[:])
}

// launchEnviron is environ without what the boot hydrated from its own entry's channel: a daemon
// added later gets the committing entry's values, and a boot value left here would beat that
// entry's env_sources defaults or outlive a variable it no longer sets.
func launchEnviron(environ []string, home string, inputs InputReader) map[string]string {
	env := map[string]string{}
	for _, kv := range environ {
		if k, v, ok := strings.Cut(kv, "="); ok {
			env[k] = v
		}
	}
	if inputs == nil {
		return env
	}
	boot, err := inputs(home, "")
	if err != nil {
		return env // no channel was hydrated
	}
	for _, m := range []map[string]string{boot.Exports, boot.Defaults} {
		for k, v := range m {
			if cur, ok := env[k]; ok && cur == v {
				delete(env, k)
			}
		}
	}
	return env
}

// daemonEnviron is the environment of rec's processes: the launch's, the snapshot's shared
// inputs, and the caller token of rec alone.
func (a *admitter) daemonEnviron(rec *added, in Inputs, token string) []string {
	env := map[string]string{}
	for k, v := range a.base {
		env[k] = v
	}
	for k, v := range in.Defaults {
		// As at boot: a default loses to the launch, and never sets the launcher's own contract.
		if _, set := env[k]; !set && !strings.HasPrefix(k, "YOLO_") {
			env[k] = v
		}
	}
	for k, v := range in.Exports {
		env[k] = v
	}
	for k := range env {
		if paths.IsServiceCallerTokenEnv(k) || k == paths.JailDaemonReadyFDEnv || k == paths.JailDaemonReadyNamesEnv {
			delete(env, k)
		}
	}
	if token != "" {
		env[paths.ServiceCallerTokenEnv(rec.Name)] = token
	}
	out := make([]string, 0, len(env))
	for k, v := range env {
		out = append(out, k+"="+v)
	}
	sort.Strings(out)
	return out
}

// handle answers one request.
func (a *admitter) handle(req ControlRequest) ControlReply {
	if req.Version != ControlVersion {
		return a.refuse(CodeUnsupportedVersion, "", fmt.Sprintf("this supervisor speaks version %d", ControlVersion))
	}
	// Only status may leave the instance out: it is how a caller learns it.
	if req.Instance != a.instance && !(req.Op == OpStatus && req.Instance == "") {
		return a.refuse(CodeStaleInstance, "", "the request names another jail instance; ask for status again")
	}
	switch req.Op {
	case OpStatus:
		return a.status()
	case OpPrepare:
		return a.prepare(req)
	case OpCommit:
		return a.commit(req)
	case OpCancel:
		return a.cancel(req)
	}
	return a.refuse(CodeMalformed, "", fmt.Sprintf("unknown operation %q", req.Op))
}

func (a *admitter) refuse(code, daemon, message string) ControlReply {
	return ControlReply{Version: ControlVersion, Instance: a.instance,
		Failure: &ControlFailure{Code: code, Daemon: daemon, Message: message}}
}

func (a *admitter) reply(p *preparation, names []string) ControlReply {
	r := ControlReply{Version: ControlVersion, Instance: a.instance, OK: true}
	if p != nil {
		r.Handle = p.handle
	}
	for _, name := range names {
		r.Daemons = append(r.Daemons, a.daemons[name].status())
	}
	return r
}

// status is the daemon's row; admitter.mu is held.
func (d *added) status() DaemonStatus {
	s := DaemonStatus{Name: d.Name, State: StateEligible, Address: d.address, Log: logPath(d.Name)}
	if d.held != nil {
		s.State, s.Address = StatePrepared, d.held.addr
	}
	if t := d.cur; t != nil {
		if d.held == nil {
			s.State = t.state
		}
		s.Error, s.Generation = t.err, t.generation
		if t.live {
			s.PID = t.pid
		}
	}
	return s
}

// supervised reports whether d has a supervise loop a commit joins rather than starts.
func (d *added) supervised() bool {
	return d.cur != nil && (d.cur.state == StateStarting || d.cur.state == StateReady)
}

func (a *admitter) status() ControlReply {
	var boot []DaemonStatus
	if a.boot != nil {
		boot = a.boot()
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	r := a.reply(nil, a.order)
	r.Daemons = append(boot, r.Daemons...)
	return r
}

func (a *admitter) prepare(req ControlRequest) ControlReply {
	if req.RequestID == "" || len(req.Daemons) == 0 || req.Handle != "" || req.Snapshot != "" {
		return a.refuse(CodeMalformed, "", "prepare takes a request_id and daemon names, and nothing else")
	}
	names := slices.Clone(req.Daemons)
	sort.Strings(names)
	names = slices.Compact(names)

	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		return a.refuse(CodeShuttingDown, "", "the jail is stopping")
	}
	for _, name := range names {
		if a.conflicts[name] {
			return a.refuse(CodeConflict, name, "this jail's launch names it more than once, or started it at boot")
		}
		if a.daemons[name] == nil {
			return a.refuse(CodeUnknownDaemon, name, "it is not one of the daemons this jail's launch made eligible")
		}
	}
	if p := a.requests[req.RequestID]; p != nil && p.state != prepExpired {
		if !slices.Equal(p.names, names) {
			return a.refuse(CodeConflict, "", "that request_id already prepared other daemons")
		}
		if p.state == prepCancelled {
			return a.refuse(CodeCancelled, "", "that request was cancelled")
		}
		return a.reply(p, p.names)
	}
	for _, name := range names {
		if d := a.daemons[name]; d.cur != nil && d.cur.state == StateStopping {
			return a.refuse(CodeBusy, name, "its last start failed and is still being stopped; try again")
		}
	}
	var reserved []*added
	for _, name := range names {
		d := a.daemons[name]
		if d.Listen == "" || d.held != nil || d.supervised() {
			continue
		}
		want, anyPort := d.Listen, d.AnyPort
		if d.published {
			// Clients already hold this address, so it is that one or a refusal.
			want, anyPort = d.address, false
		}
		held, err := reserveAddress(want, anyPort)
		if err != nil {
			for _, r := range reserved {
				r.held.release()
				r.held = nil
			}
			return a.refuse(CodeAddress, name, fmt.Sprintf("cannot reserve %s: %v", want, err))
		}
		d.held = held
		reserved = append(reserved, d)
	}
	p := &preparation{handle: randomID(), requestID: req.RequestID, names: names,
		state: prepPending, done: make(chan struct{})}
	a.handles[p.handle], a.requests[p.requestID] = p, p
	expire := a.clk.After(reservationTTL)
	go func() {
		select {
		case <-expire:
			a.mu.Lock()
			defer a.mu.Unlock()
			a.end(p, prepExpired)
		case <-p.done:
		case <-a.closing:
		}
	}()
	return a.reply(p, names)
}

// end moves a pending preparation to state and releases each address no other pending one holds.
// A committed one keeps its state. admitter.mu is held.
func (a *admitter) end(p *preparation, state string) {
	if p.state != prepPending {
		return
	}
	p.state = state
	close(p.done)
	for _, name := range p.names {
		wanted := false
		for _, other := range a.handles {
			wanted = wanted || other.state == prepPending && slices.Contains(other.names, name)
		}
		if d := a.daemons[name]; !wanted && d.held != nil {
			d.held.release()
			d.held = nil
		}
	}
}

// named is the preparation req's handle names, or the refusal. admitter.mu is held.
func (a *admitter) named(req ControlRequest) (*preparation, *ControlReply) {
	p := a.handles[req.Handle]
	if p == nil {
		r := a.refuse(CodeUnknownHandle, "", "no preparation has that handle")
		return nil, &r
	}
	return p, nil
}

func (a *admitter) cancel(req ControlRequest) ControlReply {
	if req.Handle == "" || len(req.Daemons) != 0 || req.Snapshot != "" {
		return a.refuse(CodeMalformed, "", "cancel takes a handle, and nothing else")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	p, refusal := a.named(req)
	if refusal != nil {
		return *refusal
	}
	a.end(p, prepCancelled)
	return a.reply(p, p.names)
}

func (a *admitter) commit(req ControlRequest) ControlReply {
	if req.Handle == "" || req.Snapshot == "" || len(req.Daemons) != 0 {
		return a.refuse(CodeMalformed, "", "commit takes a handle and a snapshot, and no daemon names")
	}
	p, waits, refusal := a.admit(req)
	if refusal != nil {
		return *refusal
	}
	// Each wait ends: at ready, or once the deadline or a failure has stopped the child.
	for _, t := range waits {
		select {
		case <-t.settled:
		case <-a.closing:
			return a.refuse(CodeShuttingDown, "", "the jail is stopping")
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	r := a.reply(p, p.names)
	var notReady []string
	for _, d := range r.Daemons {
		if d.State != StateReady {
			notReady = append(notReady, d.Name)
		}
	}
	if len(notReady) > 0 {
		r.OK = false
		r.Failure = &ControlFailure{Code: CodeNotReady, Daemon: notReady[0],
			Message: "not ready: " + strings.Join(notReady, ", ") + "; each daemon's error and log are in its row"}
	}
	return r
}

// admit is commit's transaction: it checks every name against the snapshot before it starts any.
func (a *admitter) admit(req ControlRequest) (*preparation, []*attempt, *ControlReply) {
	refuse := func(code, daemon, message string) (*preparation, []*attempt, *ControlReply) {
		r := a.refuse(code, daemon, message)
		return nil, nil, &r
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		return refuse(CodeShuttingDown, "", "the jail is stopping")
	}
	p, refusal := a.named(req)
	if refusal != nil {
		return nil, nil, refusal
	}
	switch p.state {
	case prepExpired:
		return refuse(CodeExpired, "", "the preparation expired; prepare again")
	case prepCancelled:
		return refuse(CodeCancelled, "", "the preparation was cancelled")
	case prepCommitted:
		if p.snapshot != req.Snapshot {
			return refuse(CodeConflict, "", "that handle was committed with another snapshot")
		}
		return p, a.attempts(p.names), nil
	}
	if a.inputs == nil {
		return refuse(CodeSnapshot, "", "this supervisor cannot read entry snapshots")
	}
	in, err := a.inputs(a.home, req.Snapshot)
	if err != nil {
		return refuse(CodeSnapshot, "", err.Error())
	}
	served := map[string]string{}
	if raw := in.Exports[paths.ServedAddressesEnv]; raw != "" {
		if err := json.Unmarshal([]byte(raw), &served); err != nil {
			return refuse(CodeSnapshot, "", "its served addresses are unreadable: "+err.Error())
		}
	}
	type start struct {
		d              *added
		address, token string
	}
	var starts []start
	for _, name := range p.names {
		d := a.daemons[name]
		if d.cur != nil && d.cur.state == StateStopping {
			return refuse(CodeBusy, name, "its last start failed and is still being stopped; try again")
		}
		address := d.address
		if d.held != nil {
			address = d.held.addr
		}
		if d.Listen != "" {
			told := served[d.Listen]
			if told == "" {
				told = d.Listen
			}
			if told != address {
				return refuse(CodeIdentity, name, "the snapshot sends its clients to "+told+", not to "+address)
			}
		}
		token := ""
		if d.CallerToken {
			variable := paths.ServiceCallerTokenEnv(name)
			if token = in.Tokens[variable]; token == "" {
				return refuse(CodeSnapshot, name, "the snapshot carries no caller token ($"+variable+") for it")
			}
		}
		if d.published && token != d.token {
			return refuse(CodeIdentity, name, "the snapshot carries another caller token than the one it was started with")
		}
		if !d.supervised() {
			starts = append(starts, start{d, address, token})
		}
	}
	p.snapshot = req.Snapshot
	for _, s := range starts {
		s.d.published, s.d.address, s.d.token = true, s.address, s.token
		a.start(s.d, a.daemonEnviron(s.d, in, s.token))
	}
	a.end(p, prepCommitted)
	return p, a.attempts(p.names), nil
}

func (a *admitter) attempts(names []string) []*attempt {
	var out []*attempt
	for _, name := range names {
		if t := a.daemons[name].cur; t != nil {
			out = append(out, t)
		}
	}
	return out
}

// start supervises d as a new attempt. admitter.mu is held, and a is not closed.
func (a *admitter) start(d *added, env []string) {
	t := &attempt{a: a, rec: d, state: StateStarting,
		quit: make(chan struct{}), gone: make(chan struct{}), settled: make(chan struct{})}
	t.c = &child{spec: d.at(d.address), backoff: RestartBackoffInitial, trace: a.trace, slog: a.slog,
		env: env, life: t, clk: a.clk}
	d.cur = t
	a.slog.logf("daemon %s: added at %q", d.Name, d.address)
	deadline := a.clk.After(readyDeadline)
	// The port is free from here until the daemon binds it; one lost in between fails its bind.
	d.held.release()
	d.held = nil
	a.supervise(t.c, t.quit, t.ended)
	go func() {
		select {
		case <-deadline:
			a.mu.Lock()
			defer a.mu.Unlock()
			t.fail(fmt.Sprintf("it did not report ready within %s", readyDeadline))
		case <-t.settled:
		case <-a.closing:
		}
	}()
}

// stopLoop ends the supervise loop once; admitter.mu is held.
func (t *attempt) stopLoop() {
	if !t.quitting {
		t.quitting = true
		close(t.quit)
	}
}

func (t *attempt) settle() {
	if !t.isSettled {
		t.isSettled = true
		close(t.settled)
	}
}

// fail stops a daemon that has never been ready, and changes nothing for one that has.
// admitter.mu is held.
func (t *attempt) fail(reason string) {
	if t.everReady || t.state != StateStarting || t.quitting {
		return
	}
	t.state, t.err = StateStopping, reason
	t.a.slog.logf("daemon %s: stopping, it never became ready: %s", t.rec.Name, reason)
	t.stopLoop()
	go func() {
		t.c.terminate(childTerminateGrace)
		unconfirmed := false
		select {
		case <-t.gone:
		case <-t.a.clk.After(cleanupMargin):
			unconfirmed = true
		}
		t.a.mu.Lock()
		defer t.a.mu.Unlock()
		if unconfirmed && t.state == StateStopping {
			t.err += "; its process has not been confirmed stopped"
		}
		t.settle()
	}()
}

// ended is the supervise loop's return.
func (t *attempt) ended() {
	t.a.mu.Lock()
	defer t.a.mu.Unlock()
	t.live = false
	switch {
	case t.everReady:
		t.state = StateExited
	case t.state == StateStarting:
		t.state = StateFailed
		if t.err == "" {
			t.err = "it exited before it reported ready, and its restart policy does not start it again"
		}
		t.settle()
	default:
		t.state = StateFailed
	}
	close(t.gone)
}

// spawned, exited, spawnFailed and answered are what the child tells its attempt (child.life).

func (t *attempt) spawned(pid int) int {
	t.a.mu.Lock()
	defer t.a.mu.Unlock()
	t.generation++
	t.live, t.pid = true, pid
	return t.generation
}

func (t *attempt) exited() {
	t.a.mu.Lock()
	defer t.a.mu.Unlock()
	t.live = false
	if t.state == StateReady {
		t.state = StateStarting
	}
}

func (t *attempt) spawnFailed(err error) {
	t.a.mu.Lock()
	defer t.a.mu.Unlock()
	t.fail("it could not be started: " + err.Error())
}

// answered takes one line of generation's readiness pipe.
func (t *attempt) answered(generation int, line string) {
	t.a.mu.Lock()
	defer t.a.mu.Unlock()
	if generation != t.generation || !t.live || t.state != StateStarting {
		return // a dead process's answer, a repeat, or one that came too late
	}
	fields := strings.Fields(line)
	switch {
	case len(fields) == 2 && fields[0] == "ready" && fields[1] == t.rec.Name:
		t.state, t.err, t.everReady = StateReady, "", true
		t.a.slog.logf("daemon %s: ready (pid %d, start %d)", t.rec.Name, t.pid, generation)
		t.settle()
		return
	case len(fields) >= 2 && fields[0] == "failed" && fields[1] == t.rec.Name:
		reason := strings.Join(fields[2:], " ")
		if reason == "" {
			reason = "it reported no reason"
		}
		t.err = reason
	default:
		t.err = fmt.Sprintf("it reported %q, which is not a readiness answer", line)
	}
	t.fail(t.err)
}

// close admits nothing more, frees every reservation and returns the children to terminate.
func (a *admitter) close() []*child {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.closed = true
	close(a.closing)
	var children []*child
	for _, name := range a.order {
		d := a.daemons[name]
		d.held.release()
		d.held = nil
		if d.cur != nil {
			d.cur.stopLoop()
			children = append(children, d.cur.c)
		}
	}
	return children
}
