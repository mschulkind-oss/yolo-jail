package mcpauthdaemon

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/frameproto"
	"github.com/mschulkind-oss/yolo-jail/internal/hostservice"
	"github.com/mschulkind-oss/yolo-jail/internal/mcpauth"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/svcendpoint"
	"github.com/mschulkind-oss/yolo-jail/internal/testtmp"
)

// headerReply is one framed answer: stdout, stderr and the exit status.
type headerReply struct {
	stdout, stderr string
	rc             int
}

// askBroker serves b's request handler (the one serve hands ServeFrontedUnix) behind a jail
// front named for b's jail, sends one request and reads the whole answer.
func askBroker(t *testing.T, b *broker, request map[string]any) headerReply {
	t.Helper()
	parent, err := os.MkdirTemp(testtmp.ShortDir(), "yj-mcp-header-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(parent)
	frontDir := filepath.Join(parent, b.share.Jail)
	if err := os.Mkdir(frontDir, 0o700); err != nil {
		t.Fatal(err)
	}
	upstream := filepath.Join(parent, "upstream.sock")
	endpoint := filepath.Join(frontDir, "front.endpoint")
	local := *b
	local.session = BindShareSession(b.share, b.share.Jail, endpoint)
	daemonStop, frontStop := make(chan struct{}), make(chan struct{})
	daemonDone, frontDone := make(chan struct{}), make(chan struct{})
	go func() { _ = hostservice.ServeFrontedUnix(local.handleStatus, upstream, daemonStop); close(daemonDone) }()
	waitForMCPStatusPath(t, upstream)
	go func() { _ = svcendpoint.ServeFront(endpoint, "127.0.0.1", upstream, frontStop); close(frontDone) }()
	waitForMCPStatusPath(t, endpoint)
	defer func() { close(frontStop); <-frontDone; close(daemonStop); <-daemonDone }()
	conn, err := svcendpoint.DialLocal(endpoint, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	body, _ := json.Marshal(request)
	if err := frameproto.WriteRequest(conn, body); err != nil {
		t.Fatal(err)
	}
	var reply headerReply
	var stdout, stderr strings.Builder
	for {
		frame, err := frameproto.ReadFrame(conn)
		if err != nil {
			t.Fatal(err)
		}
		switch frame.StreamID {
		case frameproto.StreamStdout:
			stdout.Write(frame.Payload)
		case frameproto.StreamStderr:
			stderr.Write(frame.Payload)
		case frameproto.StreamExit:
			reply.rc, _ = frameproto.ExitCode(frame.Payload)
			reply.stdout, reply.stderr = stdout.String(), stderr.String()
			return reply
		}
	}
}

// The broker's request handler answers the header op: before any sign-in it refuses naming the
// sign-in; after the adoption it hands over the whole `Bearer <token>` header value and audits
// it; a server this launch did not compose is refused with exit 2. Deleting the header dispatch
// in handleStatus fails every case here.
func TestTheBrokerAnswersTheHeaderOp(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	f := newOnceDaemonFixture(t)
	if reply := askBroker(t, f.b, map[string]any{"op": "header", "server": "slack"}); reply.rc != 1 || reply.stdout != "" ||
		!strings.Contains(reply.stderr, "source entry awaits this launch's broker") || !strings.Contains(reply.stderr, "yolo mcp-auth status") {
		t.Fatalf("before the sign-in: %+v", reply)
	}
	once, err := f.b.newOnceBroker()
	if err != nil {
		t.Fatal(err)
	}
	if err := f.b.passAll(context.Background(), once, f.b.onceSources()); err != nil {
		t.Fatal(err)
	}
	<-f.refreshs
	reply := askBroker(t, f.b, map[string]any{"op": "header", "server": "slack"})
	if reply.rc != 0 || reply.stdout != "Bearer at-2\n" || reply.stderr != "" {
		t.Fatalf("after the sign-in: %+v", reply)
	}
	if strings.Contains(reply.stdout, "rt-2") {
		t.Fatal("the header route handed over the refresh token")
	}
	reply = askBroker(t, f.b, map[string]any{"op": "header", "server": "linear"})
	if reply.rc != 2 || reply.stdout != "" || !strings.Contains(reply.stderr, "yolo config set mcp_servers.linear.sign_in once --user") {
		t.Fatalf("an uncomposed server: %+v", reply)
	}
}

// The `header` audit event is written for each token handed over, never with the token.
func TestTheHeaderOpAuditsEachTokenItHandsOver(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	f := newOnceDaemonFixture(t)
	b, err := launcherBroker(f.b.canonical.Dir, f.b.share, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := BoundaryPass(context.Background(), f.b.canonical.Dir, f.b.share, nil); err != nil {
		t.Fatal(err)
	}
	<-f.refreshs
	if reply := askBroker(t, b, map[string]any{"op": "header", "server": "slack"}); reply.rc != 0 {
		t.Fatalf("header: %+v", reply)
	}
	audit, _ := os.ReadFile(filepath.Join(paths.BrokerDir(), "audit.jsonl"))
	if !strings.Contains(string(audit), `"header"`) || strings.Contains(string(audit), "at-2") {
		t.Fatalf("audit = %s", audit)
	}
}

// HostHeader is the route at `yolo host`, where no daemon runs: the same canonical store, so a
// sign-in a jail's broker adopted is served, and a share with no source refreshes nothing back.
func TestHostHeaderServesTheCanonicalSignIn(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	f := newOnceDaemonFixture(t)
	if err := BoundaryPass(context.Background(), f.b.canonical.Dir, f.b.share, nil); err != nil {
		t.Fatal(err)
	}
	<-f.refreshs
	headerOnly := f.b.share
	headerOnly.Jail, headerOnly.Sources = "host", nil
	token, err := HostHeader(context.Background(), f.b.canonical.Dir, headerOnly, "slack", nil)
	if err != nil || token != "at-2" {
		t.Fatalf("HostHeader = %q, %v", token, err)
	}
	if _, err := HostHeader(context.Background(), f.b.canonical.Dir, headerOnly, "linear", nil); err == nil {
		t.Fatal("served a server the composition does not name")
	}
}

// wakeTestDir gives the wake socket a short TMPDIR of the test's own, removed at cleanup.
func wakeTestDir(t *testing.T) {
	t.Helper()
	dir, err := os.MkdirTemp(testtmp.ShortDir(), "yj-wake-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	t.Setenv("TMPDIR", dir)
}

// setOnceRecordExpiry rewrites every canonical record's access-token expiry, leaving its refresh token.
func setOnceRecordExpiry(t *testing.T, canonicalDir string, expiresAt int64) {
	t.Helper()
	store, err := mcpauth.NewOnceStore(filepath.Join(canonicalDir, "once"))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.WithLock(func(f *mcpauth.CanonicalFile) error {
		for i := range f.Records {
			f.Records[i].ExpiresAtMS = expiresAt
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// The unexpired fast path (MS-D10): an unexpired token is answered from the canonical store, with
// no renewal and no wake socket involved.
func TestHostHeaderAnswersAnUnexpiredTokenWithoutRenewing(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	f := newOnceDaemonFixture(t)
	if err := BoundaryPass(context.Background(), f.b.canonical.Dir, f.b.share, nil); err != nil {
		t.Fatal(err)
	}
	<-f.refreshs
	headerOnly := f.b.share
	headerOnly.Jail, headerOnly.Sources = "host", nil
	token, err := HostHeader(context.Background(), f.b.canonical.Dir, headerOnly, "slack", nil)
	if err != nil || token != "at-2" {
		t.Fatalf("HostHeader = %q, %v", token, err)
	}
	if n := len(f.refreshs); n != 0 {
		t.Fatalf("an unexpired token triggered %d refresh(es)", n)
	}
}

// A standalone read of an expired token refuses with the sentinel, through HeaderRefusal, and never
// renews: outside a session there is no poll owner to ask.
func TestHostHeaderRefusesAnExpiredTokenWithTheSentinelAndNoRenewal(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	f := newOnceDaemonFixture(t)
	if err := BoundaryPass(context.Background(), f.b.canonical.Dir, f.b.share, nil); err != nil {
		t.Fatal(err)
	}
	<-f.refreshs
	setOnceRecordExpiry(t, f.b.canonical.Dir, time.Now().Add(-time.Minute).UnixMilli())
	headerOnly := f.b.share
	headerOnly.Jail, headerOnly.Sources = "host", nil
	_, err := HostHeader(context.Background(), f.b.canonical.Dir, headerOnly, "slack", nil)
	if !errors.Is(err, mcpauth.ErrTokenExpired) {
		t.Fatalf("HostHeader error = %v, want ErrTokenExpired through HeaderRefusal", err)
	}
	var refusal *HeaderRefusal
	if !errors.As(err, &refusal) {
		t.Fatalf("error is not a HeaderRefusal: %T", err)
	}
	if n := len(f.refreshs); n != 0 {
		t.Fatalf("a standalone read renewed the token (%d refresh(es))", n)
	}
}

// A wake request renews an expired record through the session's own poll owner (oncePoll.request ->
// runOnce), and the caller then reads the fresh token from the canonical store.
func TestWakeRequestRenewsAnExpiredTokenThroughTheSessionsPoll(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	wakeTestDir(t)
	f := newOnceDaemonFixture(t)
	ticks, passed := make(chan time.Time), make(chan struct{}, 16)
	restore := setOnceSeams(ticks, func() { passed <- struct{}{} })
	t.Cleanup(restore)
	wake, err := ListenWake(nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(wake.Close)
	stop, served := make(chan struct{}), make(chan error, 1)
	go func() { served <- ServeOnceWake(f.b.canonical.Dir, f.b.share, nil, stop, wake.SetRenewer) }()
	<-passed // the session's start pass has finished (it may refresh the record once)
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	headerOnly := f.b.share
	headerOnly.Jail, headerOnly.Sources = "host", nil
	before, err := HostHeader(ctx, f.b.canonical.Dir, headerOnly, "slack", nil)
	if err != nil {
		t.Fatalf("before the expiry, HostHeader: %v", err)
	}
	refreshesBefore := len(f.refreshs)
	setOnceRecordExpiry(t, f.b.canonical.Dir, time.Now().Add(-time.Minute).UnixMilli())
	if err := WakeRequest(ctx, wake.Socket(), wake.Token(), "slack"); err != nil {
		t.Fatalf("WakeRequest: %v", err)
	}
	if n := len(f.refreshs) - refreshesBefore; n != 1 {
		t.Fatalf("the wake caused %d refresh(es), want exactly 1", n)
	}
	token, err := HostHeader(ctx, f.b.canonical.Dir, headerOnly, "slack", nil)
	if err != nil || token == before || token == "" {
		t.Fatalf("after the wake, HostHeader = %q, %v; want a fresh token, not %q", token, err, before)
	}
	close(stop)
	if err := <-served; err != nil {
		t.Fatal(err)
	}
}

// A wake request with the wrong caller token, or to a socket nobody serves, is refused without
// renewing anything and without echoing the token.
func TestWakeRequestFailsClosedOnAnInvalidTokenOrAnUnreachableSocket(t *testing.T) {
	wakeTestDir(t)
	wake, err := ListenWake(nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(wake.Close)
	renewed := make(chan string, 1)
	wake.SetRenewer(func(server string, _ time.Duration) error { renewed <- server; return nil })
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	wrong := "00000000000000000000000000000000000000000000000000000000000000ff"
	if wrong == wake.Token() {
		wrong = "00000000000000000000000000000000000000000000000000000000000000fe"
	}
	err = WakeRequest(ctx, wake.Socket(), wrong, "slack")
	if err == nil {
		t.Fatal("a wrong caller token woke the session")
	}
	if strings.Contains(err.Error(), wake.Token()) || strings.Contains(err.Error(), wrong) {
		t.Fatalf("the refusal echoes a token: %v", err)
	}
	select {
	case server := <-renewed:
		t.Fatalf("a refused caller renewed %q", server)
	default:
	}
	if err := WakeRequest(ctx, filepath.Join(t.TempDir(), "absent.sock"), wake.Token(), "slack"); err == nil {
		t.Fatal("an unreachable wake socket answered")
	}
}

// Closing the listener removes its socket directory, and the socket is private (0700 directory,
// 0600 socket).
func TestWakeListenerIsPrivateAndRemovedOnClose(t *testing.T) {
	wakeTestDir(t)
	wake, err := ListenWake(nil)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(wake.Socket())
	if info, _ := os.Stat(dir); info.Mode().Perm() != 0o700 {
		t.Fatalf("socket directory mode = %v, want 0700", info.Mode().Perm())
	}
	if info, _ := os.Stat(wake.Socket()); info.Mode().Perm() != 0o600 {
		t.Fatalf("socket mode = %v, want 0600", info.Mode().Perm())
	}
	wake.Close()
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("socket directory survived Close: %v", err)
	}
}

// A wake whose durable commit outlasts the caller's wait is answered pending, with no token, and
// the poll still commits the fresh token under its own bound once the refresh is released.
func TestWakeRequestPendingRefusalIsTokenFreeAndTheCommitSurvives(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	wakeTestDir(t)
	f := newOnceDaemonFixture(t)
	ticks, passed := make(chan time.Time), make(chan struct{}, 16)
	restore := setOnceSeams(ticks, func() { passed <- struct{}{} })
	t.Cleanup(restore)
	wake, err := ListenWake(nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(wake.Close)
	wake.setWait(time.Millisecond)
	stop, served := make(chan struct{}), make(chan error, 1)
	go func() { served <- ServeOnceWake(f.b.canonical.Dir, f.b.share, nil, stop, wake.SetRenewer) }()
	<-passed // the session's start pass has finished
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	headerOnly := f.b.share
	headerOnly.Jail, headerOnly.Sources = "host", nil
	before, err := HostHeader(ctx, f.b.canonical.Dir, headerOnly, "slack", nil)
	if err != nil {
		t.Fatalf("before the expiry, HostHeader: %v", err)
	}
	setOnceRecordExpiry(t, f.b.canonical.Dir, time.Now().Add(-time.Minute).UnixMilli())
	held := &heldMCPRefresh{next: http.DefaultTransport, entered: make(chan struct{}), release: make(chan struct{})}
	previous := http.DefaultTransport
	http.DefaultTransport = held
	t.Cleanup(func() { http.DefaultTransport = previous })
	var release sync.Once
	defer release.Do(func() { close(held.release) })
	err = WakeRequest(ctx, wake.Socket(), wake.Token(), "slack")
	if err == nil || !strings.Contains(err.Error(), "pending") {
		t.Fatalf("WakeRequest = %v, want a pending refusal while the refresh is held", err)
	}
	if strings.Contains(err.Error(), wake.Token()) {
		t.Fatalf("the pending refusal echoes the caller token: %v", err)
	}
	release.Do(func() { close(held.release) })
	select {
	case <-passed:
	case <-ctx.Done():
		t.Fatal("the wake's commit did not finish after the caller gave up")
	}
	if n := held.calls.Load(); n != 1 {
		t.Fatalf("the wake caused %d refresh(es), want exactly 1", n)
	}
	token, err := HostHeader(ctx, f.b.canonical.Dir, headerOnly, "slack", nil)
	if err != nil || token == before || token == "" {
		t.Fatalf("after the commit, HostHeader = %q, %v; want a fresh token, not %q", token, err, before)
	}
	close(stop)
	if err := <-served; err != nil {
		t.Fatal(err)
	}
}
