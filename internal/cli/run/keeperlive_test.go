package run

// keeperlive_test.go pins the keeper doorway's protocol (keeperlive.go, keepercontrol.go) at its
// fault edges: a request that arrives after the cancel of it, a cancel in the middle of a spawn, a
// reply lost after publication, a stop that outlives its deadline. Every wait is on an event.

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/svcendpoint"
	"github.com/mschulkind-oss/yolo-jail/internal/testtmp"
)

const (
	reqA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	reqB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

// fakeBroker is one broker a fakeSpawner started. Its stop is refused until exit is closed.
type fakeBroker struct {
	name string
	exit chan struct{}
	once sync.Once
}

func (b *fakeBroker) die() { b.once.Do(func() { close(b.exit) }) }

// fakeSpawner starts brokers that are only bookkeeping.
type fakeSpawner struct {
	mu      sync.Mutex
	brokers []*fakeBroker
	entered chan string   // each spawn's request ID, when set
	gate    chan struct{} // a spawn waits here for a close, when set, ignoring its context
	stuck   bool          // brokers do not exit when stopped, until die
	fail    error
}

func (s *fakeSpawner) spawn(_ context.Context, requestID string, spec liveBrokerSpec) (*liveBrokerInstance, error) {
	if s.entered != nil {
		s.entered <- requestID
	}
	if s.gate != nil {
		<-s.gate
	}
	if s.fail != nil {
		return nil, s.fail
	}
	b := &fakeBroker{name: spec.Name, exit: make(chan struct{})}
	s.mu.Lock()
	s.brokers = append(s.brokers, b)
	stuck := s.stuck
	s.mu.Unlock()
	ep := svcendpoint.Endpoint{HostPort: "127.0.0.1:4242", CertDER: []byte("cert of " + requestID), Token: strings.Repeat("ab", 32)}
	return &liveBrokerInstance{endpoint: ep, stop: func(ctx context.Context) error {
		if !stuck {
			b.die()
		}
		select {
		case <-b.exit:
			return nil
		case <-ctx.Done():
			return errors.New("the process has not exited yet")
		}
	}}, nil
}

// running counts brokers that have not exited.
func (s *fakeSpawner) running() (n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, b := range s.brokers {
		select {
		case <-b.exit:
		default:
			n++
		}
	}
	return n
}

func liveFixture(t *testing.T, s *fakeSpawner) *keeperLive {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "live")
	if err := resetLiveBrokersDir(dir); err != nil {
		t.Fatal(err)
	}
	return newKeeperLive(dir, s.spawn)
}

func liveSpec(name, config string) liveBrokerSpec {
	return liveBrokerSpec{Name: name, Config: []byte(config)}
}

func published(l *keeperLive, name string) bool {
	_, err := os.Lstat(l.endpointFile(name))
	return err == nil
}

// expired is a context whose deadline has passed: an incomplete stop at the deadline, with no clock.
func expired() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx
}

func TestALiveActivationPublishesOnceAndIsIdempotent(t *testing.T) {
	s := &fakeSpawner{}
	l := liveFixture(t, s)
	r := l.activate(context.Background(), reqA, liveSpec("b", `{}`))
	if !r.OK || !r.Created || r.ActivationID == "" || r.CertSHA256 == "" ||
		r.EndpointPath != paths.JailLiveBrokersDir+"/b"+paths.ServiceEndpointExt {
		t.Fatalf("activate = %+v", r)
	}
	st, err := os.Lstat(l.endpointFile("b"))
	if err != nil || st.Mode().Perm() != 0o600 || !st.Mode().IsRegular() {
		t.Fatalf("the endpoint file is %v, %v; want a regular 0600 file", st, err)
	}
	if entries, _ := os.ReadDir(l.dir); len(entries) != 1 {
		t.Errorf("the live directory holds %d entries, want the endpoint alone", len(entries))
	}
	again := l.activate(context.Background(), reqB, liveSpec("b", `{}`))
	if !again.OK || again.Created || again.ActivationID != r.ActivationID {
		t.Errorf("the same spec again = %+v, want the first activation, not created", again)
	}
	if c := l.activate(context.Background(), reqB, liveSpec("b", `{"x":1}`)); c.OK || c.Error != liveReasonConflict {
		t.Errorf("another spec = %+v, want %s", c, liveReasonConflict)
	}
	if n := s.running(); n != 1 || !published(l, "b") {
		t.Errorf("%d brokers run and published=%v, want the one", n, published(l, "b"))
	}
}

// THE DELAYED ADMISSION: status says nothing is there, the cancel is acknowledged, and only then does
// the request arrive. The tombstone refuses it, so the acknowledgment stays true.
func TestARequestThatArrivesAfterItsCancelNeverStarts(t *testing.T) {
	s := &fakeSpawner{}
	l := liveFixture(t, s)
	if st := l.status(); len(st.Active)+len(st.InFlight) != 0 {
		t.Fatalf("status = %+v, want empty", st)
	}
	if c := l.cancelActivation(context.Background(), "b", reqA); !c.OK || c.Status != liveStatusNeverUp {
		t.Fatalf("cancel = %+v", c)
	}
	if r := l.activate(context.Background(), reqA, liveSpec("b", `{}`)); r.OK || r.Error != liveReasonCanceled {
		t.Fatalf("the delayed activation = %+v, want %q", r, liveReasonCanceled)
	}
	if s.running() != 0 || published(l, "b") {
		t.Error("the delayed activation left something behind")
	}
	if r := l.activate(context.Background(), reqB, liveSpec("b", `{}`)); !r.OK {
		t.Errorf("a new request ID = %+v, want it admitted", r)
	}
}

// A CANCEL IN MID-SPAWN is not acknowledged while the spawn runs, and says so at its own deadline.
func TestACancelInMidSpawnWaitsForTheSpawnToEnd(t *testing.T) {
	s := &fakeSpawner{entered: make(chan string, 1), gate: make(chan struct{})}
	l := liveFixture(t, s)
	activated := make(chan liveReply, 1)
	go func() { activated <- l.activate(context.Background(), reqA, liveSpec("b", `{}`)) }()
	<-s.entered
	if st := l.status(); len(st.InFlight) != 1 || st.InFlight[0] != (livePending{Name: "b", RequestID: reqA}) {
		t.Fatalf("status mid-spawn = %+v", st)
	}
	if c := l.cancelActivation(expired(), "b", reqA); c.OK || !strings.Contains(c.Error, "not confirmed") {
		t.Fatalf("cancel at its deadline = %+v, want an error: the spawn still runs", c)
	}
	close(s.gate)
	if c := l.cancelActivation(context.Background(), "b", reqA); !c.OK {
		t.Fatalf("cancel after the spawn ended = %+v", c)
	}
	// Acknowledged means gone, before the activation's own reply is even read.
	if s.running() != 0 || published(l, "b") {
		t.Error("the cancel was acknowledged with the broker still there")
	}
	if r := <-activated; r.OK || r.Error != liveReasonCanceled {
		t.Errorf("the canceled activation = %+v", r)
	}
}

// The window between a finished spawn and its commit is the cancel's too.
func TestACancelBetweenSpawnAndCommitStopsTheBroker(t *testing.T) {
	s := &fakeSpawner{}
	l := liveFixture(t, s)
	l.afterStage = func() {
		if c := l.cancelActivation(expired(), "b", reqA); c.OK {
			t.Errorf("cancel before commit = %+v, want it unconfirmed", c)
		}
	}
	if r := l.activate(context.Background(), reqA, liveSpec("b", `{}`)); r.OK || r.Error != liveReasonCanceled {
		t.Fatalf("activate = %+v, want it canceled", r)
	}
	if s.running() != 0 || published(l, "b") {
		t.Error("the broker outlived its cancel")
	}
}

// INCOMPLETE TERMINATION: a stop past its deadline is an error, the broker stays listed, and a later
// call finishes the same stop.
func TestAStopPastItsDeadlineIsNeverAcknowledged(t *testing.T) {
	for _, op := range []struct {
		name string
		end  func(l *keeperLive, ctx context.Context, id string) liveReply
	}{
		{"cancel", func(l *keeperLive, ctx context.Context, _ string) liveReply {
			return l.cancelActivation(ctx, "b", reqA)
		}},
		{"deactivate", func(l *keeperLive, ctx context.Context, id string) liveReply { return l.deactivate(ctx, "b", id) }},
	} {
		t.Run(op.name, func(t *testing.T) {
			s := &fakeSpawner{stuck: true}
			l := liveFixture(t, s)
			r := l.activate(context.Background(), reqA, liveSpec("b", `{}`))
			if c := op.end(l, expired(), r.ActivationID); c.OK || !strings.Contains(c.Error, "not confirmed") {
				t.Fatalf("at the deadline = %+v, want an error", c)
			}
			st := l.status()
			if len(st.Active) != 1 || !st.Active[0].Ending || published(l, "b") {
				t.Fatalf("status = %+v published=%v, want it listed as ending with no endpoint", st, published(l, "b"))
			}
			if a := l.activate(context.Background(), reqB, liveSpec("b", `{}`)); a.OK {
				t.Errorf("an activation over a broker still stopping = %+v", a)
			}
			s.brokers[0].die()
			if c := op.end(l, context.Background(), r.ActivationID); !c.OK || c.Status != liveStatusDeactivated {
				t.Fatalf("after the exit = %+v", c)
			}
			if st := l.status(); len(st.Active) != 0 {
				t.Errorf("status = %+v, want empty", st)
			}
		})
	}
}

func TestADeactivationNamesTheActivationItMeans(t *testing.T) {
	s := &fakeSpawner{}
	l := liveFixture(t, s)
	r := l.activate(context.Background(), reqA, liveSpec("b", `{}`))
	if d := l.deactivate(context.Background(), "b", "a-999"); d.OK || d.Error != liveReasonIDMismatch || d.ActivationID != r.ActivationID {
		t.Errorf("a mismatched deactivate = %+v", d)
	}
	// The cancel of another request leaves the established broker and names it.
	if c := l.cancelActivation(context.Background(), "b", reqB); !c.OK || c.Status != liveStatusPreserved || c.ActivationID != r.ActivationID {
		t.Errorf("another request's cancel = %+v", c)
	}
	if s.running() != 1 || !published(l, "b") {
		t.Error("the established broker did not survive")
	}
}

// A FULL TOMBSTONE TABLE FAILS CLOSED: nothing is evicted, no new request is admitted, and a cancel
// still cleans up.
func TestAFullCanceledTableRefusesActivationsAndStillCancels(t *testing.T) {
	s := &fakeSpawner{}
	l := liveFixture(t, s)
	l.cap = 1
	if r := l.activate(context.Background(), reqA, liveSpec("b", `{}`)); !r.OK {
		t.Fatal(r)
	}
	_ = l.cancelActivation(context.Background(), "other", reqB)
	if r := l.activate(context.Background(), strings.Repeat("c", 32), liveSpec("c", `{}`)); r.OK || r.Error != liveReasonTableFull {
		t.Errorf("activate with a full table = %+v", r)
	}
	if r := l.activate(context.Background(), reqB, liveSpec("other", `{}`)); r.Error != liveReasonCanceled {
		t.Errorf("the tombstone was evicted: %+v", r)
	}
	if c := l.cancelActivation(context.Background(), "b", reqA); !c.OK || s.running() != 0 {
		t.Errorf("cancel with a full table = %+v, %d running", c, s.running())
	}
}

func TestAStoppingKeeperRefusesAndEndsItsBrokers(t *testing.T) {
	s := &fakeSpawner{}
	l := liveFixture(t, s)
	l.activate(context.Background(), reqA, liveSpec("b", `{}`))
	k := &keeper{live: l}
	k.beginStopping()
	if r := l.activate(context.Background(), reqB, liveSpec("c", `{}`)); r.OK || r.Error != liveReasonStopping {
		t.Errorf("activate while stopping = %+v", r)
	}
	if err := l.shutdown(context.Background()); err != nil || s.running() != 0 || published(l, "b") {
		t.Errorf("shutdown: %v, %d running", err, s.running())
	}
}

// controlFixture is a listening control socket at a path short enough to bind.
func controlFixture(t *testing.T, s *fakeSpawner, tune func(*keeperControl)) (string, *keeperLive) {
	t.Helper()
	base, err := os.MkdirTemp(testtmp.ShortDir(), "ykc-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(base) })
	path := filepath.Join(base, "keeper-control", "abcd1234.sock")
	l := liveFixture(t, s)
	c, err := listenKeeperControl(path, l)
	if err != nil {
		t.Fatal(err)
	}
	if tune != nil {
		tune(c)
	}
	go c.run()
	t.Cleanup(c.close)
	return path, l
}

func TestTheControlSocketIsThisUsersAlone(t *testing.T) {
	path, _ := controlFixture(t, &fakeSpawner{}, nil)
	for p, want := range map[string]os.FileMode{path: 0o600, filepath.Dir(path): 0o700} {
		st, err := os.Lstat(p)
		if err != nil || st.Mode().Perm() != want {
			t.Errorf("%s: %v, %v; want mode %#o", p, st, err, want)
		}
	}
	if r, err := callKeeper(context.Background(), path, liveRequest{Op: liveOpStatus}); err != nil || !r.OK {
		t.Errorf("status over the socket = %+v, %v", r, err)
	}
}

func TestTheControlSocketRefusesAnotherUser(t *testing.T) {
	for name, peer := range map[string]func(*net.UnixConn) (int, error){
		"another uid": func(*net.UnixConn) (int, error) { return os.Geteuid() + 1, nil },
		"unreadable":  func(*net.UnixConn) (int, error) { return 0, errors.New("no credentials") },
	} {
		t.Run(name, func(t *testing.T) {
			s := &fakeSpawner{}
			path, _ := controlFixture(t, s, func(c *keeperControl) { c.peerUID = peer })
			spec := liveSpec("b", `{}`)
			if r, err := callKeeper(context.Background(), path, liveRequest{Op: liveOpActivate, RequestID: reqA, Spec: &spec}); err == nil {
				t.Errorf("another user was answered: %+v", r)
			}
			if s.running() != 0 {
				t.Error("another user started a broker")
			}
		})
	}
}

func TestTheControlSocketRefusesAnUnsafePlace(t *testing.T) {
	base := t.TempDir()
	long := filepath.Join(base, strings.Repeat("d", 120), "x.sock")
	if _, err := listenKeeperControl(long, nil); err == nil || !strings.Contains(err.Error(), long) {
		t.Errorf("an over-long path: %v, want a refusal naming it", err)
	}
	open := filepath.Join(base, "open")
	if err := os.Mkdir(open, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := ensureOwnPrivateDir(open); err == nil {
		t.Error("a 0755 directory was accepted")
	}
	link := filepath.Join(base, "link")
	if err := os.Symlink(open, link); err != nil {
		t.Fatal(err)
	}
	if err := ensureOwnPrivateDir(link); err == nil {
		t.Error("a symlinked directory was accepted")
	}
}

// THE LOST REPLY AFTER PUBLICATION: the client's connection dies while its broker is being started.
// The activation goes on, and only the cancel of its request ID, on a new connection, ends it.
func TestALostReplyIsCleanedUpByCancelOnAFreshConnection(t *testing.T) {
	s := &fakeSpawner{entered: make(chan string, 1), gate: make(chan struct{})}
	path, l := controlFixture(t, s, nil)
	ctx, drop := context.WithCancel(context.Background())
	lost := make(chan error, 1)
	spec := liveSpec("b", `{}`)
	go func() {
		_, err := callKeeper(ctx, path, liveRequest{Op: liveOpActivate, RequestID: reqA, Spec: &spec})
		lost <- err
	}()
	<-s.entered
	l.mu.Lock()
	done := l.inFlight[reqA].done
	l.mu.Unlock()
	drop()
	if err := <-lost; err == nil {
		t.Fatal("the dropped client read a reply")
	}
	close(s.gate)
	<-done
	if !published(l, "b") || s.running() != 1 {
		t.Fatal("the premise failed: the activation did not commit after its client left")
	}
	r, err := callKeeper(context.Background(), path, liveRequest{Op: liveOpCancel, Name: "b", RequestID: reqA})
	if err != nil || !r.OK || r.Status != liveStatusDeactivated || published(l, "b") || s.running() != 0 {
		t.Errorf("cancel = %+v, %v; published=%v running=%d", r, err, published(l, "b"), s.running())
	}
}

func FuzzParseLiveRequest(f *testing.F) {
	f.Add([]byte(`{"op":"status"}`))
	f.Add([]byte(`{"op":"cancel-activation","name":"b","request_id":"` + reqA + `"}`))
	f.Add([]byte(`{"op":"activate-broker","request_id":"` + reqA + `","spec":{"name":"../x","config":{}}}`))
	f.Fuzz(func(t *testing.T, line []byte) {
		req, err := parseLiveRequest(line)
		if err != nil {
			return
		}
		name := req.Name
		if req.Op == liveOpActivate {
			name = req.Spec.Name
		}
		if req.Op != liveOpStatus && (strings.ContainsAny(name, "/\x00") || strings.HasPrefix(name, ".") || name == "") {
			t.Errorf("a request naming %q was accepted", name)
		}
	})
}

func TestParseLiveRequestRefusesWhatItDoesNotKnow(t *testing.T) {
	for _, line := range []string{``, `{}`, `{"op":"run"}`, `{"op":"status","argv":["sh"]}`, `{"op":"status"}{"op":"status"}`,
		`{"op":"activate-broker","request_id":"` + reqA + `"}`, `{"op":"cancel-activation","name":"b","request_id":"short"}`,
		`{"op":"deactivate-broker","name":"../b"}`} {
		if req, err := parseLiveRequest([]byte(line)); err == nil {
			t.Errorf("%s was accepted as %+v", line, req)
		}
	}
}

// THE MOUNT AND ITS TAG go together: read-only on every podman launch that is not sealed, and gone
// from the argv, both, when the keeper cannot open the doorway.
func TestTheLiveMountIsReadOnlyAndNeverAdvertisedAlone(t *testing.T) {
	mount := liveBrokersMountArgs("podman", "c", false)
	if len(mount) != 2 || !strings.HasSuffix(mount[1], ":"+paths.JailLiveBrokersDir+":ro") {
		t.Fatalf("mount = %v", mount)
	}
	for _, c := range []struct {
		rt     string
		sealed bool
	}{{"podman", true}, {"container", false}, {"macos-user", false}} {
		if got := liveBrokersMountArgs(c.rt, "c", c.sealed); got != nil {
			t.Errorf("%+v mounts %v", c, got)
		}
		if jailHasLiveHostBrokers([]string{"YOLO_CONTRACT_TAGS=" + launchContractTagsFor(c.rt, c.sealed)}) {
			t.Errorf("%+v advertises a doorway it has no mount for", c)
		}
	}
	tags := "YOLO_CONTRACT_TAGS=" + launchContractTagsFor("podman", false)
	if !jailHasLiveHostBrokers([]string{tags}) {
		t.Fatalf("a podman launch does not advertise the doorway: %s", tags)
	}
	argv := append([]string{"podman", "run", "-e", tags}, append(mount, "image")...)
	got := withoutLiveBrokers(argv)
	if len(got) != len(argv)-2 || strings.Contains(strings.Join(got, " "), "live-brokers") || jailHasLiveHostBrokers([]string{got[3]}) {
		t.Errorf("argv without the doorway = %v", got)
	}
}

// A DOORWAY THAT CANNOT OPEN costs only live activation: the jail starts without the mount, the tag,
// and any mount change a launch-input daemon would be refused over.
func TestADoorwayThatCannotOpenLeavesTheLaunchWithoutIt(t *testing.T) {
	t.Setenv("HOME", filepath.Join(t.TempDir(), strings.Repeat("h", 120)))
	tag := "YOLO_CONTRACT_TAGS=" + launchContractTagsFor("podman", false)
	plan := &keeperPlan{Workspace: t.TempDir(), Cname: "c", Runtime: "podman", ImageRef: "image",
		RunCmd: append([]string{"podman", "run", "-e", tag}, append(liveBrokersMountArgs("podman", "c", false), "image")...)}
	k := newKeeper(plan, KeeperSeams{}, nil, nil, nil, nil)
	k.openLiveBrokers()
	if k.live != nil || len(k.plan.RunCmd) != 5 || jailHasLiveHostBrokers([]string{k.plan.RunCmd[3]}) {
		t.Errorf("the launch still advertises the doorway: %v", k.plan.RunCmd)
	}
	if !slices.Equal(k.o.launchInputMountArgv, k.plan.RunCmd) {
		t.Errorf("a launch-input daemon would see other mounts than the jail: %v", k.o.launchInputMountArgv)
	}
}

// THE CALL SITES: the keeper opens the doorway before a host service reads its launch input, and
// before it takes the argv it runs.
func TestTheKeeperOpensTheDoorwayBeforeItsContainer(t *testing.T) {
	src := sourceFunction(t, "keeper.go", "run")
	assertCallOrder(t, src, "k.openLiveBrokers()", "o.startPlannedLoopholes(")
	assertCallOrder(t, src, "k.openLiveBrokers()", "p.RunCmd...")
	for _, end := range []string{"endJail", "endJailOnSystemdShutdown", "unwindUnstarted"} {
		if !strings.Contains(sourceFunction(t, "keeper.go", end), "k.closeLiveBrokers()") {
			t.Errorf("%s leaves live brokers running", end)
		}
	}
}

// symlinkedStorageHome points HOME at a home whose yolo-jail state dir is a symlink to another
// directory, the shape of a home on a symlinked volume or a macOS /var that resolves to /private/var.
func symlinkedStorageHome(t *testing.T) string {
	t.Helper()
	base, err := os.MkdirTemp(testtmp.ShortDir(), "ykh-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(base) })
	home := filepath.Join(base, "home")
	real := filepath.Join(base, "real", "yolo-jail")
	for _, d := range []string{filepath.Dir(filepath.Join(home, paths.GlobalStorageRel())), real} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(real, filepath.Join(home, paths.GlobalStorageRel())); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	return home
}

// A SYMLINKED STORAGE HOME: resolveRunCmdBindSources rewrites the live-brokers source to its real
// path, and the doorway still opens, because the mount is found by its container target and not by
// the source the launch was planned with.
func TestTheDoorwayOpensThroughASymlinkedStorageHome(t *testing.T) {
	symlinkedStorageHome(t)
	tag := "YOLO_CONTRACT_TAGS=" + launchContractTagsFor("podman", false)
	plan := &keeperPlan{Workspace: t.TempDir(), Cname: "c", Runtime: "podman", ImageRef: "image",
		RunCmd: append([]string{"podman", "run", "-e", tag}, append(liveBrokersMountArgs("podman", "c", false), "image")...)}
	resolveRunCmdBindSources(plan.RunCmd)
	k := newKeeper(plan, KeeperSeams{}, nil, nil, nil, nil)
	t.Cleanup(func() {
		if k.control != nil {
			k.control.close()
		}
	})
	k.openLiveBrokers()
	if k.live == nil || k.control == nil {
		t.Fatalf("the doorway did not open: %v", k.plan.RunCmd)
	}
	if st, err := os.Stat(paths.LiveBrokersDir("c")); err != nil || !st.IsDir() {
		t.Errorf("the live-brokers directory was not created: %v", err)
	}
	if _, err := os.Lstat(paths.KeeperControlSocket("c")); err != nil {
		t.Errorf("the control socket was not started: %v", err)
	}
	if len(k.plan.RunCmd) != len(plan.RunCmd) {
		t.Errorf("the launch lost its doorway: %v", k.plan.RunCmd)
	}
}

// THE MOUNT IS TAKEN OUT BY ITS TARGET: a resolved source does not stop withoutLiveBrokers from
// removing the mount and its tag together.
func TestWithoutLiveBrokersRemovesAResolvedMount(t *testing.T) {
	symlinkedStorageHome(t)
	tag := "YOLO_CONTRACT_TAGS=" + launchContractTagsFor("podman", false)
	argv := append([]string{"podman", "run", "-e", tag}, append(liveBrokersMountArgs("podman", "c", false), "image")...)
	resolveRunCmdBindSources(argv)
	if argv[5] == paths.LiveBrokersDir("c") {
		t.Fatalf("the fixture did not resolve the mount source: %v", argv)
	}
	got := withoutLiveBrokers(argv)
	if len(got) != 5 || strings.Contains(strings.Join(got, " "), "live-brokers") || jailHasLiveHostBrokers([]string{got[3]}) {
		t.Errorf("argv without the resolved doorway = %v", got)
	}
}
