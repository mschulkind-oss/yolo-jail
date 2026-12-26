package run

// keeperlive.go is the state of the KEEPER DOORWAY (docs/design/zero-restart-live-operation.md): the
// host brokers a jail's background yolo process (its keeper) starts and stops after the container
// is up, at the request of `yolo config apply` over the keeper's control socket (keepercontrol.go).
//
// Terms, coined here. An ACTIVATION is one started, supervised and published broker, named by an
// activation ID the keeper mints. A REQUEST ID is the client's own name for its ask to make one,
// minted before it is sent, so a client that never saw a reply can still cancel. A TOMBSTONE is a
// request ID the keeper has been told to cancel, kept for the keeper's life.
//
// THE FENCE. A client whose reply was lost cannot tell "never arrived" from "still starting" from
// "published", and an empty status answers none of them: the request may be admitted a moment
// later. So cancel writes its tombstone FIRST, under the one lock admission and commit also take.
// After it, an activation under that request ID is refused at admission, stopped at commit, or
// already active and torn down here. Only then, with its endpoint and process gone, is the cancel
// acknowledged.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/svcendpoint"
)

// liveBrokerSpec is everything an activation starts its broker from: the name, and what the
// config-change gate approved for it. It carries no argv, because the keeper takes that from the
// loophole's record in the jail's own staged pack tree, exactly as it did for the brokers it
// started at launch; a client therefore cannot have a keeper run a command of its choosing.
type liveBrokerSpec struct {
	Name           string                                             `json:"name"`
	Config         json.RawMessage                                    `json:"config"`
	Scopes         map[string][]config.ScopeRepo                      `json:"scopes,omitempty"`
	DefaultRoots   map[string][]config.DefaultCallRoot                `json:"default_roots,omitempty"`
	Cells          map[string]map[string]config.CallBrokerCellPolicy  `json:"cells,omitempty"`
	Delivered      map[string]brokerscope.DeliveredAsks               `json:"delivered,omitempty"`
	HTTPBindings   map[string]config.ApprovedCallBrokerHTTP           `json:"http_bindings,omitempty"`
	Grants         map[string][]brokerscope.Grant                     `json:"grants,omitempty"`
	LoopholeGrants map[string]map[string]config.LoopholeGrantStanding `json:"loophole_grants,omitempty"`
	ReadNoScope    map[string]string                                  `json:"read_without_scope,omitempty"`
}

// sha256 is the spec's identity: two equal hashes start the same broker.
func (s liveBrokerSpec) sha256() (string, error) {
	b, err := json.Marshal(s)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

// liveBrokerInstance is one broker a spawner started: the endpoint its front serves, and its stop.
type liveBrokerInstance struct {
	endpoint svcendpoint.Endpoint
	// stop ends the broker and returns nil only once its processes are gone. It may be called
	// again after an error, and then goes on waiting for the same stop.
	stop func(ctx context.Context) error
}

// liveBrokerSpawner starts one broker under supervision. When it returns an error, every process it
// started has exited: that return is what a cancel waits for.
type liveBrokerSpawner func(ctx context.Context, requestID string, spec liveBrokerSpec) (*liveBrokerInstance, error)

// The doorway's bounds. liveCanceledCap is never evicted to make room: a forgotten tombstone would
// let a delayed request through.
const (
	liveCanceledCap       = 4096
	liveActivateBudget    = 10 * time.Second
	liveKeeperStopBudget  = 6500 * time.Millisecond // inside the client's own cleanup budget, so its error is heard
	liveReasonStopping    = "jail stopping; applies at next launch"
	liveReasonCanceled    = "activation canceled"
	liveReasonDuplicate   = "duplicate request_id"
	liveReasonTableFull   = "keeper canceled-request table full; restart jail"
	liveReasonInProgress  = "activation_in_progress"
	liveReasonConflict    = "spec_conflict"
	liveReasonIDMismatch  = "activation_mismatch"
	liveStatusDeactivated = "deactivated"
	liveStatusPreserved   = "preserved_existing"
	liveStatusNeverUp     = "canceled_before_publish"
)

var liveRequestIDRE = regexp.MustCompile(`^[0-9a-f]{32}$`)

// liveNameRE admits a loophole name as the one path element it becomes, and nothing else.
var liveNameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$`)

// liveFlight is one activation between admission and commit.
type liveFlight struct {
	name   string
	cancel context.CancelFunc
	// canceled is set under the lock by a cancel, so commit sees it even when the tombstone table
	// is full.
	canceled bool
	done     chan struct{}
}

// liveActive is one activation after commit.
type liveActive struct {
	name, activationID, requestID, specSHA string
	certSHA                                string
	inst                                   *liveBrokerInstance
	// ending is set once a stop began. The entry stays until that stop is proven, so a stop that ran
	// out of time is still listed and can be finished by a later call.
	ending bool
}

// keeperLive is the doorway's state. mu is held for table reads and writes and for publication,
// never across a spawn or a stop.
type keeperLive struct {
	dir   string // the host side of the jail's read-only live endpoint directory
	spawn liveBrokerSpawner

	mu       sync.Mutex
	active   map[string]*liveActive
	inFlight map[string]*liveFlight
	canceled map[string]struct{}
	cap      int
	nextID   uint64
	stopping bool

	activateBudget time.Duration
	// afterStage is a test seam, nil outside tests: it runs between a spawn's return and its commit.
	afterStage func()
}

func newKeeperLive(dir string, spawn liveBrokerSpawner) *keeperLive {
	return &keeperLive{dir: dir, spawn: spawn, active: map[string]*liveActive{},
		inFlight: map[string]*liveFlight{}, canceled: map[string]struct{}{}, cap: liveCanceledCap,
		activateBudget: liveActivateBudget}
}

// liveBrokerStatus is one row of the status reply.
type liveBrokerStatus struct {
	Name         string `json:"name"`
	ActivationID string `json:"activation_id"`
	RequestID    string `json:"request_id"`
	SpecSHA256   string `json:"spec_sha256"`
	EndpointPath string `json:"endpoint_path"`
	CertSHA256   string `json:"cert_sha256"`
	Ending       bool   `json:"ending,omitempty"`
}

// livePending is one activation not yet committed, listed so an apply can cancel one its
// predecessor left behind.
type livePending struct {
	Name      string `json:"name"`
	RequestID string `json:"request_id"`
}

// liveReply is the control protocol's one reply shape.
type liveReply struct {
	OK           bool               `json:"ok"`
	Error        string             `json:"error,omitempty"`
	Status       string             `json:"status,omitempty"`
	ActivationID string             `json:"activation_id,omitempty"`
	Created      bool               `json:"created,omitempty"`
	EndpointPath string             `json:"endpoint_path,omitempty"`
	CertSHA256   string             `json:"cert_sha256,omitempty"`
	Active       []liveBrokerStatus `json:"active,omitempty"`
	InFlight     []livePending      `json:"in_flight,omitempty"`
	Stopping     bool               `json:"stopping,omitempty"`
}

func liveRefusal(reason string) liveReply { return liveReply{Error: reason} }

func (l *keeperLive) endpointFile(name string) string {
	return filepath.Join(l.dir, name+paths.ServiceEndpointExt)
}

// status lists what is active and what is starting. It is an observation, never a proof of absence:
// only cancel and deactivate answer that.
func (l *keeperLive) status() liveReply {
	l.mu.Lock()
	defer l.mu.Unlock()
	r := liveReply{OK: true, Stopping: l.stopping}
	for _, a := range l.active {
		r.Active = append(r.Active, liveBrokerStatus{Name: a.name, ActivationID: a.activationID,
			RequestID: a.requestID, SpecSHA256: a.specSHA, CertSHA256: a.certSHA, Ending: a.ending,
			EndpointPath: svcendpoint.LiveEndpointPath(a.name)})
	}
	for id, f := range l.inFlight {
		r.InFlight = append(r.InFlight, livePending{Name: f.name, RequestID: id})
	}
	sort.Slice(r.Active, func(i, j int) bool { return r.Active[i].Name < r.Active[j].Name })
	sort.Slice(r.InFlight, func(i, j int) bool { return r.InFlight[i].RequestID < r.InFlight[j].RequestID })
	return r
}

// activate starts and publishes the spec's broker, or answers with the one already serving it.
func (l *keeperLive) activate(ctx context.Context, requestID string, spec liveBrokerSpec) liveReply {
	if !liveRequestIDRE.MatchString(requestID) || !liveNameRE.MatchString(spec.Name) {
		return liveRefusal("malformed activation request")
	}
	sha, err := spec.sha256()
	if err != nil {
		return liveRefusal("malformed activation request: " + err.Error())
	}

	l.mu.Lock()
	refuse := func(reason string) liveReply { l.mu.Unlock(); return liveRefusal(reason) }
	if l.stopping {
		return refuse(liveReasonStopping)
	}
	if _, ok := l.canceled[requestID]; ok {
		return refuse(liveReasonCanceled)
	}
	if _, ok := l.inFlight[requestID]; ok {
		return refuse(liveReasonDuplicate)
	}
	if len(l.canceled) >= l.cap {
		return refuse(liveReasonTableFull)
	}
	if a := l.active[spec.Name]; a != nil {
		switch {
		case a.ending:
			return refuse(liveReasonInProgress)
		case a.specSHA != sha:
			return refuse(liveReasonConflict)
		}
		r := l.activeReply(a, false)
		l.mu.Unlock()
		return r
	}
	for _, f := range l.inFlight {
		if f.name == spec.Name {
			return refuse(liveReasonInProgress)
		}
	}
	spawnCtx, cancel := context.WithTimeout(ctx, l.activateBudget)
	defer cancel()
	f := &liveFlight{name: spec.Name, cancel: cancel, done: make(chan struct{})}
	l.inFlight[requestID] = f
	l.mu.Unlock()

	inst, spawnErr := l.spawn(spawnCtx, requestID, spec)
	if l.afterStage != nil {
		l.afterStage()
	}

	// COMMIT, under the lock a cancel writes its tombstone under: one of the two comes first.
	l.mu.Lock()
	// done closes only on the return below that leaves nothing of this flight running.
	settle := func() { delete(l.inFlight, requestID); close(f.done); l.mu.Unlock() }
	if spawnErr != nil {
		stopped := f.canceled || l.stopping
		settle()
		if stopped {
			return liveRefusal(liveReasonCanceled)
		}
		return liveRefusal(spawnErr.Error())
	}
	reason := ""
	switch {
	case f.canceled, l.stopping:
		reason = liveReasonCanceled
	case spawnCtx.Err() != nil:
		reason = fmt.Sprintf("the broker did not start within %s", l.activateBudget)
	default:
		if err := svcendpoint.Publish(l.endpointFile(spec.Name), inst.endpoint); err != nil {
			_ = os.Remove(l.endpointFile(spec.Name))
			reason = err.Error()
		}
	}
	if reason != "" {
		l.mu.Unlock()
		// Unbounded on purpose: the flight stays in the table, and a cancel of it unacknowledged,
		// until the process is gone. Each canceller waits under its own bound.
		_ = inst.stop(context.Background())
		l.mu.Lock()
		settle()
		return liveRefusal(reason)
	}
	l.nextID++
	a := &liveActive{name: spec.Name, activationID: "a-" + strconv.FormatUint(l.nextID, 10),
		requestID: requestID, specSHA: sha, certSHA: inst.endpoint.CertSHA256(), inst: inst}
	l.active[spec.Name] = a
	r := l.activeReply(a, true)
	settle()
	return r
}

func (l *keeperLive) activeReply(a *liveActive, created bool) liveReply {
	return liveReply{OK: true, ActivationID: a.activationID, Created: created,
		EndpointPath: svcendpoint.LiveEndpointPath(a.name), CertSHA256: a.certSHA}
}

// cancelActivation makes sure no activation under requestID runs, now or later, and only then says
// so. A broker of the same name that another request activated is left alone and named.
func (l *keeperLive) cancelActivation(ctx context.Context, name, requestID string) liveReply {
	if !liveRequestIDRE.MatchString(requestID) || !liveNameRE.MatchString(name) {
		return liveRefusal("malformed cancel request")
	}
	l.mu.Lock()
	// THE TOMBSTONE COMES FIRST. A full table needs none for a request not yet admitted: activate
	// refuses every new one from then on.
	if len(l.canceled) < l.cap {
		l.canceled[requestID] = struct{}{}
	}
	if f := l.inFlight[requestID]; f != nil {
		f.canceled = true
		f.cancel()
		l.mu.Unlock()
		select {
		case <-f.done:
		case <-ctx.Done():
			return liveRefusal("cleanup not confirmed: the activation of " + f.name + " is still stopping")
		}
		l.mu.Lock()
	}
	a := l.active[name]
	if a == nil {
		err := l.unpublish(name)
		l.mu.Unlock()
		if err != nil {
			return liveRefusal("cleanup not confirmed: " + err.Error())
		}
		return liveReply{OK: true, Status: liveStatusNeverUp}
	}
	if a.requestID != requestID {
		l.mu.Unlock()
		return liveReply{OK: true, Status: liveStatusPreserved, ActivationID: a.activationID}
	}
	if err := l.endLocked(ctx, a); err != nil {
		return liveRefusal("cleanup not confirmed: " + err.Error())
	}
	return liveReply{OK: true, Status: liveStatusDeactivated, ActivationID: a.activationID}
}

// deactivate ends the named broker, only if it is still activationID when one is given. Ending a
// broker that is not there succeeds, once its endpoint is gone.
func (l *keeperLive) deactivate(ctx context.Context, name, activationID string) liveReply {
	if !liveNameRE.MatchString(name) {
		return liveRefusal("malformed deactivate request")
	}
	l.mu.Lock()
	a := l.active[name]
	if a == nil {
		err := l.unpublish(name)
		l.mu.Unlock()
		if err != nil {
			return liveRefusal("cleanup not confirmed: " + err.Error())
		}
		return liveReply{OK: true, Status: liveStatusDeactivated}
	}
	if activationID != "" && a.activationID != activationID {
		id := a.activationID
		l.mu.Unlock()
		return liveReply{Error: liveReasonIDMismatch, ActivationID: id}
	}
	if err := l.endLocked(ctx, a); err != nil {
		return liveRefusal("cleanup not confirmed: " + err.Error())
	}
	return liveReply{OK: true, Status: liveStatusDeactivated, ActivationID: a.activationID}
}

// unpublish removes a name's live endpoint file. An absent one is the wanted state.
func (l *keeperLive) unpublish(name string) error {
	if err := os.Remove(l.endpointFile(name)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// endLocked is called with mu held and returns with it released. The endpoint goes first, so no new
// client finds a broker being stopped; the entry goes last, once the stop is proven.
func (l *keeperLive) endLocked(ctx context.Context, a *liveActive) error {
	a.ending = true
	err := l.unpublish(a.name)
	l.mu.Unlock()
	if err != nil {
		return err
	}
	if err := a.inst.stop(ctx); err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.active[a.name] == a {
		delete(l.active, a.name)
	}
	return nil
}

// beginStopping refuses every activation from here on, and cancels the ones still starting.
func (l *keeperLive) beginStopping() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.stopping = true
	for _, f := range l.inFlight {
		f.cancel()
	}
}

// shutdown ends everything the doorway runs, for the jail's end.
func (l *keeperLive) shutdown(ctx context.Context) error {
	l.beginStopping()
	l.mu.Lock()
	var flights []*liveFlight
	for _, f := range l.inFlight {
		flights = append(flights, f)
	}
	l.mu.Unlock()
	var errs []error
	for _, f := range flights {
		select {
		case <-f.done:
		case <-ctx.Done():
			errs = append(errs, fmt.Errorf("live broker %s is still stopping", f.name))
		}
	}
	l.mu.Lock()
	var ending []*liveActive
	for _, a := range l.active {
		ending = append(ending, a)
	}
	l.mu.Unlock()
	results := make(chan error, len(ending))
	for _, a := range ending {
		go func() {
			l.mu.Lock()
			err := l.endLocked(ctx, a)
			if err != nil {
				err = fmt.Errorf("live broker %s: %w", a.name, err)
			}
			results <- err
		}()
	}
	for range ending {
		errs = append(errs, <-results)
	}
	return errors.Join(errs...)
}
