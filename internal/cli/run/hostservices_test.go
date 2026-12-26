package run

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/frameproto"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholegrant"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
	"github.com/mschulkind-oss/yolo-jail/internal/svcendpoint"
)

// TestHostServicesDirIsPrivate: the per-jail host-services dir must be created
// 0700, because it holds endpoint files and an endpoint file carries that
// service's bearer token. svcendpoint refuses to publish a credential into a
// group/world-accessible directory, so a 0755 dir does not merely look untidy —
// every host service dies at spawn.
func TestHostServicesDirIsPrivate(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "yolo-host-services-deadbeef")
	mkdirHostServicesDir(dir)
	st, err := os.Lstat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if perm := st.Mode().Perm(); perm != 0o700 {
		t.Errorf("fresh host-services dir mode = %#o, want 0700", perm)
	}
}

// TestHostServicesDirTightensExisting: a host upgrading from a yolo that created
// the dir 0755 must not be left with an unusable one. MkdirAll leaves an existing
// directory's mode alone, so the Chmod is the only thing carrying that host over.
func TestHostServicesDirTightensExisting(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "yolo-host-services-deadbeef")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o755); err != nil { // MkdirAll applies umask
		t.Fatal(err)
	}
	mkdirHostServicesDir(dir)
	st, err := os.Lstat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if perm := st.Mode().Perm(); perm != 0o700 {
		t.Errorf("pre-existing 0755 dir left at %#o, want tightened to 0700", perm)
	}
}

// TestHostServiceEnvVarIsEndpoint pins the CANONICAL spelling. The producer here
// and the consumers (yolo-ps, the OAuth terminator) must never drift — a drifted
// name once silently disabled the cgroup delegate in every jail.
func TestHostServiceEnvVarIsEndpoint(t *testing.T) {
	cases := map[string]string{
		"host-processes":      "YOLO_SERVICE_HOST_PROCESSES_ENDPOINT",
		"cgroup-delegate":     "YOLO_SERVICE_CGROUP_DELEGATE_ENDPOINT",
		"claude-oauth-broker": "YOLO_SERVICE_CLAUDE_OAUTH_BROKER_ENDPOINT",
		"journal":             "YOLO_SERVICE_JOURNAL_ENDPOINT",
		"weird.name-here":     "YOLO_SERVICE_WEIRD_NAME_HERE_ENDPOINT",
		"_leading":            "YOLO_SERVICE_LEADING_ENDPOINT",
	}
	for name, want := range cases {
		if got := hostServiceEnvVar(name); got != want {
			t.Errorf("hostServiceEnvVar(%q) = %q, want %q", name, got, want)
		}
		if strings.HasSuffix(hostServiceEnvVar(name), "_SOCKET") {
			t.Errorf("hostServiceEnvVar(%q) produced a _SOCKET name", name)
		}
	}
	// The retiring spelling still exists, and still says SOCKET — a service whose
	// value is a socket path must not advertise an endpoint file. Exactly ONE
	// service still uses it: the cgroup delegate, and NOT because its client is
	// unported (cmd/yolo-cglimit is a baked Go binary). SO_PEERCRED is what does
	// not survive the hop; see startCgroupDelegate.
	if got := hostServiceSocketEnvVar(paths.BuiltinCgroupLoopholeName); got != "YOLO_SERVICE_CGROUP_DELEGATE_SOCKET" {
		t.Errorf("hostServiceSocketEnvVar(cgroup-delegate) = %q", got)
	}
}

// TestOnlyTheCgroupDelegateStillPublishesASocket is the guard on the ONE
// remaining AF_UNIX service.
//
// It is a naming test on purpose: the delegate is an in-process goroutine that
// needs cgroup v2 to start, so a behavioural test would skip on most machines —
// and a skip here would turn "the flip half-applied" into invisible
// non-coverage. What it pins is the pair of decisions that make the delegate the
// exception: its jail-side value is a SOCKET path, and the variable naming it
// says so.
//
// If a future change makes the delegate reachable over loopback-tls, this test
// must be DELETED rather than adjusted, and deleting it should force reading
// the SO_PEERCRED argument above startCgroupDelegate first: a TCP hop carries no
// peer credential, and a front would attest yolo's own pid, moving the yolo run
// process into the jail's job cgroup.
func TestOnlyTheCgroupDelegateStillPublishesASocket(t *testing.T) {
	if !strings.HasSuffix(paths.CgdSocketName, ".sock") {
		t.Errorf("CgdSocketName = %q, want a .sock name", paths.CgdSocketName)
	}
	// Every OTHER service yolo ships is on loopback-tls and must therefore advertise an
	// endpoint file. This used to iterate paths.BuiltinLoopholeNames minus the delegate
	// — a one-element loop over `journal`. That list is GONE (both its names became
	// pack-shipped loopholes on 2026-08-18), so the names are spelled out: they are what
	// yolo ships, and no runtime list enumerates them any more.
	for _, name := range []string{"journal", "host-processes", "claude-oauth-broker"} {
		if got := hostServiceEnvVar(name); !strings.HasSuffix(got, "_ENDPOINT") {
			t.Errorf("service %q advertises %q — every service but the cgroup "+
				"delegate is on loopback-tls now", name, got)
		}
	}
}

// TestEmittedAddressIsAStablePath: what the run pipeline injects into the container
// is ALWAYS a path, never a port and never an address.
//
// That is the bootstrap-ordering invariant. The container's environment is frozen at
// `podman run` time, so anything that can change later — a restarted daemon's
// kernel-assigned port, a rotated token — has to live behind a stable path the
// client re-reads on every dial.
func TestEmittedAddressIsAStablePath(t *testing.T) {
	got := hostServiceEndpointPath("host-processes")
	want := paths.JailHostServicesDir + "/host-processes" + paths.ServiceEndpointExt
	if got != want {
		t.Errorf("hostServiceEndpointPath = %q, want %q", got, want)
	}
	if !strings.HasPrefix(got, "/") {
		t.Errorf("emitted value %q is not an absolute path", got)
	}
	if _, _, err := net.SplitHostPort(got); err == nil {
		t.Errorf("emitted value %q parses as host:port; it must be a path", got)
	}
}

// startExternalServiceHarness spawns a fake daemon whose whole job is to write
// whatever the script says into the path the framework substituted, so the WAIT
// PREDICATE is what is under test.
//
// The script receives that path as $1 via the {endpoint} placeholder — which also
// exercises the substitution itself: a template the framework failed to fill would
// leave the script with an empty $1 and every one of these tests would pass
// vacuously. TestExternalServiceAcceptsCompleteEndpoint is the control that catches
// exactly that. Any other path a script names is a temp path, which may hold a space, so
// the callers embed it with shquote.Quote.
//
// readyTimeout is the readiness deadline (Options.ServiceReadyTimeout); 0 keeps the
// production default. A POSITIVE test passes 0: it returns the moment the daemon is
// ready, so the deadline costs nothing unless the test is failing, and a generous one
// keeps a loaded machine from reading as a regression. A NEGATIVE test waits out the
// whole deadline by construction, so it passes a short one — and must then show that
// what it is refusing actually happened inside that window (see
// TestExternalServiceWaitsForCompleteEndpoint), or a short deadline makes it vacuous.
func startExternalServiceHarness(t *testing.T, socketsDir, script, transport string, readyTimeout time.Duration) (loopholeDaemon, bool) {
	t.Helper()
	spec := jsonx.NewOrderedMap()
	spec.Set("command", []any{"sh", "-c", script, "fake-svc", "{endpoint}"})
	o := &Options{}
	fillDefaults(o)
	o.helperPin = testPin()
	o.Stderr = io.Discard
	o.ServiceReadyTimeout = readyTimeout
	return o.startExternalService("fake-svc", spec, socketsDir, transport, "127.0.0.1", nil)
}

// TestExternalServiceWaitsForCompleteEndpoint: a daemon that publishes an INCOMPLETE
// endpoint file must not be accepted.
//
// Existence is not health. The old predicate was a path-existence poll; keeping it
// would let a truncated or older-format file read as healthy forever, so a dead
// daemon is never respawned and the jail can never reach it.
func TestExternalServiceWaitsForCompleteEndpoint(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("spawns a host process")
	}
	socketsDir := t.TempDir()
	// The deadline is short so this negative does not wait out the production 30s, and
	// the marker is what keeps a short deadline honest: the daemon touches it right
	// after publishing, so its mtime says WHEN the 2-field file appeared. Only a
	// publication in the first half of the window — many 50ms polls before the kill —
	// proves a lax predicate would have been given the chance to accept it. A later
	// one (a loaded machine starting sh slowly) retries at the production deadline
	// rather than passing vacuously.
	marker := filepath.Join(t.TempDir(), "published")
	for _, timeout := range []time.Duration{time.Second, serviceReadyTimeoutDefault} {
		_ = os.Remove(marker)
		start := time.Now()
		// Two fields: the format an older publisher wrote, and also what a torn write
		// looks like. It must NOT satisfy the wait.
		h, ok := startExternalServiceHarness(t, socketsDir,
			`test -n "$1" || exit 9; printf '127.0.0.1:1 Y29zdA==\n' > "$1"; : > `+shquote.Quote(marker)+`; exec sleep 30`,
			loopholes.TransportLoopbackTLS, timeout)
		if ok {
			if h.stop != nil {
				h.stop()
			}
			t.Fatal("a 2-field endpoint file satisfied the wait; want the daemon killed and no handle")
		}
		if fi, err := os.Stat(marker); err == nil && fi.ModTime().Sub(start) <= timeout/2 {
			return
		}
	}
	t.Fatal("the fake daemon never published its 2-field endpoint early in the readiness " +
		"window, so the refusal above was never exercised")
}

// TestExternalServiceAcceptsCompleteEndpoint is the control for the test above: the
// same harness with a REAL published endpoint must succeed, so the negative above is
// not just "the harness never works".
func TestExternalServiceAcceptsCompleteEndpoint(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("spawns a host process")
	}
	socketsDir := t.TempDir()
	real := filepath.Join(t.TempDir(), "seed")
	if err := os.Mkdir(real, 0o700); err != nil {
		t.Fatal(err)
	}
	seed := filepath.Join(real, "seed.endpoint")
	ln, err := svcendpoint.Listen(seed, "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	h, ok := startExternalServiceHarness(t, socketsDir,
		`test -n "$1" || exit 9; cp `+shquote.Quote(seed)+` "$1"; exec sleep 30`, loopholes.TransportLoopbackTLS, 0)
	if !ok {
		t.Fatal("a complete endpoint file did not satisfy the wait")
	}
	defer h.stop()
	if h.envVarName != "YOLO_SERVICE_FAKE_SVC_ENDPOINT" {
		t.Errorf("envVarName = %q, want YOLO_SERVICE_FAKE_SVC_ENDPOINT", h.envVarName)
	}
	if h.jailPath != paths.JailHostServicesDir+"/fake-svc"+paths.ServiceEndpointExt {
		t.Errorf("jailPath = %q", h.jailPath)
	}
	if filepath.Base(h.hostPath) != "fake-svc"+paths.ServiceEndpointExt {
		t.Errorf("hostPath = %q, want a .endpoint leaf", h.hostPath)
	}
}

// TestExternalServiceRemovesStaleEndpoint: a dead predecessor's endpoint file must be
// gone before the spawn.
//
// Otherwise the wait succeeds instantly against a file naming a port nobody is on,
// and every client in the jail dials a dead address for the container's whole life.
func TestExternalServiceRemovesStaleEndpoint(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("spawns a host process")
	}
	socketsDir := t.TempDir()
	if err := os.Chmod(socketsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	stale := filepath.Join(socketsDir, "fake-svc"+paths.ServiceEndpointExt)
	// A COMPLETE-looking predecessor: a real listener's publication, then the
	// listener is closed so the port is dead.
	dead, err := svcendpoint.Listen(stale, "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(stale); err != nil {
		t.Fatal(err)
	}
	// Close() unlinks, so re-publish the same bytes to simulate a crashed daemon
	// that left its file behind.
	ep, err := svcendpoint.Read(stale)
	if err != nil {
		t.Fatal(err)
	}
	_ = dead.Close()
	if err := svcendpoint.Publish(stale, ep); err != nil {
		t.Fatal(err)
	}
	// The fake daemon publishes NOTHING. If the stale file survived the spawn, the
	// wait would be satisfied by it and we would get a handle.
	//
	// The deadline's magnitude cannot matter here: the stale file is removed (or not)
	// synchronously BEFORE the spawn, so a survivor is on disk for the wait's first
	// poll, and the Stat below checks the removal directly. Short, like its siblings.
	h, ok := startExternalServiceHarness(t, socketsDir, `exec sleep 30`, loopholes.TransportLoopbackTLS,
		300*time.Millisecond)
	if ok {
		if h.stop != nil {
			h.stop()
		}
		t.Fatal("a stale predecessor endpoint satisfied the wait; it must be removed before the spawn")
	}
	if _, err := os.Stat(stale); err == nil {
		t.Error("the stale endpoint file still exists after the spawn attempt")
	}
}

// TestExternalServiceReportsCrashImmediately: a daemon that exits non-zero at
// startup is reported the moment it dies, with its exit status — not after the
// full readiness deadline.
//
// The old early-exit check read cmd.ProcessState, which only cmd.Wait() populates
// and nothing called, so it was dead code: every crashed daemon silently burned
// the whole 5s deadline, serially, one per daemon.
func TestExternalServiceReportsCrashImmediately(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("spawns a host process")
	}
	socketsDir := t.TempDir()
	var buf strings.Builder
	o := &Options{}
	fillDefaults(o)
	o.helperPin = testPin()
	o.Stderr = &buf
	spec := jsonx.NewOrderedMap()
	spec.Set("command", []any{"sh", "-c", "exit 3"})
	start := time.Now()
	_, ok := o.startExternalService("fake-svc", spec, socketsDir,
		loopholes.TransportLoopbackTLS, "127.0.0.1", nil)
	elapsed := time.Since(start)
	if ok {
		t.Fatal("an instantly-exiting daemon produced a handle")
	}
	if elapsed >= 4*time.Second {
		t.Errorf("failure took %v; a crashed daemon must be reported immediately, "+
			"not after the readiness deadline", elapsed)
	}
	out := buf.String()
	for _, want := range []string{"fake-svc", "host-service-fake-svc.log", "exit status 3"} {
		if !strings.Contains(out, want) {
			t.Errorf("crash warning missing %q; got %q", want, out)
		}
	}
}

// TestExternalServiceWarnsOnReadinessTimeout: a daemon that starts and never
// publishes must produce a WARNING naming the loophole, the awaited path, and its
// log file. Before this existed the timeout branch returned false with no output
// at all — the printer was plumbed to the call site and discarded — so the
// failure was completely silent until the agent hit it in-jail.
func TestExternalServiceWarnsOnReadinessTimeout(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("spawns a host process")
	}
	socketsDir := t.TempDir()
	var buf strings.Builder
	o := &Options{}
	fillDefaults(o)
	o.helperPin = testPin()
	o.Stderr = &buf
	o.ServiceReadyTimeout = 300 * time.Millisecond
	spec := jsonx.NewOrderedMap()
	spec.Set("command", []any{"sh", "-c", "exec sleep 30"})
	h, ok := o.startExternalService("fake-svc", spec, socketsDir,
		loopholes.TransportLoopbackTLS, "127.0.0.1", nil)
	if ok {
		if h.stop != nil {
			h.stop()
		}
		t.Fatal("a daemon that never published satisfied the wait")
	}
	out := buf.String()
	wantPath := filepath.Join(socketsDir, "fake-svc"+paths.ServiceEndpointExt)
	// "within 300ms" — the DEADLINE is part of the answer. A timeout that names only
	// what it waited for leaves a reader unable to tell a daemon that is slow from one
	// that never came up, and the magnitude is a seam, so there is no constant to look
	// up either.
	for _, want := range []string{"Warning", "fake-svc", wantPath, "host-service-fake-svc.log",
		"within 300ms"} {
		if !strings.Contains(out, want) {
			t.Errorf("timeout warning missing %q; got %q", want, out)
		}
	}
}

// frontUpstreamChildMain is the publishes:"socket" daemon child (dispatched from
// TestMain): it binds a REAL AF_UNIX socket at socketPath and serves a trivial
// protocol. It deliberately does NOT unlink a pre-existing file first — the
// framework owns stale-socket retirement (the pre-spawn unlink), so binding
// fresh here also asserts that retirement happened.
//
// mode "line": read one newline-terminated request, answer "pong\n" to "ping".
// mode "eof": read the request TO EOF (the request_end:"eof" daemon shape),
// answer "got:<request>".
// mode "dies": as "line", and exit 3 once the file $YJ_FRONT_CHILD_DIE names
// exists: a daemon that goes down on its own while its jail is up (keeperwatch_test.go).
// mode "lingers": as "line", writing its pid to $YJ_FRONT_CHILD_PID; a SIGTERM
// touches $YJ_FRONT_CHILD_TERMED and the child then exits 0 only once
// $YJ_FRONT_CHILD_RELEASE exists, which is a credential daemon finishing the refresh in
// flight when its jail ended (hostdaemonperjail_test.go).
func frontUpstreamChildMain(mode, socketPath string) int {
	ln, err := net.Listen("unix", socketPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "front-upstream-child:", err)
		return 1
	}
	if mode == "lingers" {
		lingerAfterSIGTERM()
	}
	if die := os.Getenv("YJ_FRONT_CHILD_DIE"); mode == "dies" && die != "" {
		go func() {
			for {
				if _, err := os.Stat(die); err == nil {
					os.Exit(3)
				}
				time.Sleep(20 * time.Millisecond)
			}
		}()
	}
	for {
		conn, err := ln.Accept()
		if err != nil {
			return 0
		}
		go func(c net.Conn) {
			defer c.Close()
			if mode == "eof" {
				req, err := io.ReadAll(c)
				if err != nil {
					return
				}
				_, _ = c.Write(append([]byte("got:"), req...))
				return
			}
			line, err := bufio.NewReader(c).ReadString('\n')
			if err != nil {
				return
			}
			if strings.TrimSpace(line) == "ping" {
				_, _ = c.Write([]byte("pong\n"))
			}
		}(conn)
	}
}

// TestFrontedServiceComesUpBehindFront: a daemon declaring publishes:"socket"
// binds a plain unix socket, and yolo waits for it BY CONNECT, then runs the
// svcendpoint front and publishes the endpoint file itself — so the jail sees
// exactly what a self-publishing daemon gives it: the same env var name, the
// same in-jail endpoint path, dialable with the same client
// (docs/reference/loophole-transport.md#two-server-shapes-and-how-a-manifest-selects-one).
func TestFrontedServiceComesUpBehindFront(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("spawns a host process")
	}
	socketsDir := t.TempDir()
	if err := os.Chmod(socketsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	var buf strings.Builder
	o := &Options{}
	fillDefaults(o)
	o.helperPin = testPin()
	o.Stderr = &buf
	spec := jsonx.NewOrderedMap()
	spec.Set("command", []any{os.Args[0], "-front-upstream-child", "line", "{socket}"})
	hd := &loopholes.HostDaemon{
		Publishes:  loopholes.PublishesSocket,
		RequestEnd: loopholes.RequestEndFramed,
	}
	h, ok := o.startExternalService("fronted", spec, socketsDir,
		loopholes.TransportLoopbackTLS, "127.0.0.1", hd)
	if !ok {
		t.Fatalf("fronted service failed to come up; output: %q", buf.String())
	}
	stopped := false
	defer func() {
		if !stopped {
			h.stop()
		}
	}()

	// The jail-facing shape is IDENTICAL to a self-publishing loopback-TLS
	// daemon's: endpoint env var, endpoint jail path, endpoint file in the
	// mounted services dir.
	if h.envVarName != "YOLO_SERVICE_FRONTED_ENDPOINT" {
		t.Errorf("envVarName = %q, want YOLO_SERVICE_FRONTED_ENDPOINT", h.envVarName)
	}
	if h.jailPath != hostServiceEndpointPath("fronted") {
		t.Errorf("jailPath = %q, want %q", h.jailPath, hostServiceEndpointPath("fronted"))
	}
	wantEndpoint := filepath.Join(socketsDir, "fronted"+paths.ServiceEndpointExt)
	if h.hostPath != wantEndpoint {
		t.Errorf("hostPath = %q, want %q", h.hostPath, wantEndpoint)
	}
	// The upstream socket lives OUTSIDE the mounted services dir: the dir holds
	// endpoint files and nothing else, or the retired socket transport would
	// stay reachable from inside the jail.
	upstream := frontSocketFile(frontShortHash(socketsDir), "fronted")
	if !fileExists(upstream) {
		t.Errorf("upstream socket %q missing while the service is up", upstream)
	}
	entries, err := os.ReadDir(socketsDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".sock") {
			t.Errorf("a socket %q leaked into the mounted services dir", e.Name())
		}
	}

	// A request round-trips through the front: pinned TLS + token auth from the
	// endpoint file, spliced to the daemon's plain socket.
	conn, err := svcendpoint.DialLocal(h.hostPath, 5*time.Second)
	if err != nil {
		t.Fatalf("dial through the front: %v", err)
	}
	boundConn(t, conn)
	if _, err := conn.Write([]byte("ping\n")); err != nil {
		t.Fatal(err)
	}
	reply, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil {
		t.Fatalf("read through the front: %v", err)
	}
	_ = conn.Close()
	if strings.TrimSpace(reply) != "pong" {
		t.Errorf("reply = %q, want pong", reply)
	}

	// Teardown retires all three artifacts: the endpoint file (the credential),
	// the daemon group, and the upstream socket a SIGKILLed daemon cannot unlink.
	h.stop()
	stopped = true
	if fileExists(h.hostPath) {
		t.Error("endpoint file survived teardown")
	}
	if fileExists(upstream) {
		t.Error("upstream socket survived teardown")
	}
}

// TestBundledHostProcessesRunsBehindTheFront drives the REAL shipped
// host-processes record — DISCOVERED, not hand-built, so the manifest's own argv
// and its publishes/preamble values are on the path — through the spawn, and
// pins the compatibility claim the flip rests on rather than arguing it.
//
// It discovers through PACK MODULES since 2026-08-18: the manifest moved out of
// `bundled_loopholes/` into the official `host-processes` pack. Nothing else about
// the record changed, which is the point — the same manifest, read through the pack
// loader (hence the pack-shipped subset), still spawns and still answers. (There is
// no `IncludeBundled` left to pass at all now; the channel is retired.)
//
// WHAT THE CLAIM IS: nothing jail-facing moves. The env var name, the in-jail
// path, the endpoint leaf in the mounted services dir and therefore cmd/yolo-ps
// are functions of the loophole NAME and the transport alone; `fronted` enters
// only the upstream socket path and the front. So the flip needed no client
// change, and this test says so with a running daemon instead of by reading
// loopholesruntime.go.
//
// The `bogus` query at the end is the PREAMBLE DISCRIMINATOR, and it is why the
// request is not simply `mode: list`. If ServeFrontedUnix ever stopped consuming
// the framework's preamble, the daemon would read that frame AS the request —
// and the preamble carries no `mode`, which the handler treats as `list`. A
// list-shaped request would therefore answer identically whether the preamble
// was consumed or not; a mode the handler must REJECT cannot.
func TestBundledHostProcessesRunsBehindTheFront(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("spawns a host process")
	}
	// The manifest's argv now names {settings}, which resolves at RECORD LOAD to a
	// file under the loophole's state dir — so the redirect has to be in place before
	// Discover runs, or the record bakes in a path under the real ~/.local/share and
	// the test writes its allowlist somewhere the daemon is not reading.
	stateRoot := t.TempDir()
	realStateDir := loopholes.StateDirFor
	loopholes.StateDirFor = func(name string) string { return filepath.Join(stateRoot, name) }
	t.Cleanup(func() { loopholes.StateDirFor = realStateDir })

	var lp *loopholes.Loophole
	for _, cand := range loopholes.Discover(loopholes.DiscoverOptions{
		IncludeDisabled: true,
		PackModules:     []loopholes.PackModule{shippedPackLoopholeModule(t, "host-processes")},
	}) {
		if cand.Name == "host-processes" {
			lp = cand
		}
	}
	if lp == nil || lp.HostDaemon == nil {
		t.Fatal("the shipped host-processes loophole did not discover with a host_daemon")
	}
	if lp.HostDaemon.Publishes != loopholes.PublishesSocket {
		t.Fatalf("publishes = %q; the manifest flip did not survive load", lp.HostDaemon.Publishes)
	}
	if !lp.HostDaemon.Preamble {
		t.Fatal("preamble = false — the manifest declares nothing, so the decoder's default ON " +
			"must survive internal/loopholes' field-by-field resolve (the ca_cert silent-drop class)")
	}

	// THE ALLOWLIST ARRIVES THROUGH THE GRANT FILE, written by the same launch-path
	// function the run pipeline calls, from the standings the config-change gate approved
	// — not through $YOLO_HOST_PROCESSES_CONFIG, which the daemon no longer reads at all
	// (docs/reference/pack-system.md OQ-K3). Going through writeLoopholeSettings rather
	// than hand-writing the JSON is deliberate: the manifest's [[grants]] and settings, the
	// launch's grant block, the writer and the daemon's reader have to agree on one file,
	// and only an end-to-end path proves they do.
	//
	// A granted name that matches no real process keeps the `ps` exec deterministic;
	// PATH carries a fake one so it does not run at all on a host whose `ps` prints
	// something else.
	o := &Options{}
	fillDefaults(o)
	o.helperPin = testPin()
	o.approvedLoopholeGrants = map[string]map[string]config.LoopholeGrantStanding{
		"host-processes": {"view": {Standing: string(loopholegrant.Granted), Values: []string{"yolo-fake-proc"}}},
	}
	settingsCfg := jsonx.NewOrderedMap()
	loopBlock := jsonx.NewOrderedMap()
	hpEntry := jsonx.NewOrderedMap()
	hpSettings := jsonx.NewOrderedMap()
	hpSettings.Set("fields", []any{"pid", "comm"})
	hpEntry.Set("settings", hpSettings)
	loopBlock.Set("host-processes", hpEntry)
	settingsCfg.Set("loopholes", loopBlock)

	psDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(psDir, "ps"),
		[]byte("#!/bin/sh\necho \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	socketsDir := t.TempDir()
	if err := os.Chmod(socketsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	env := jsonx.NewOrderedMap()
	env.Set("PATH", psDir+":"+os.Getenv("PATH"))
	spec := jsonx.NewOrderedMap()
	spec.Set("command", toAnyList(lp.HostDaemon.Cmd))
	spec.Set("env", env)
	var buf strings.Builder
	o.Stderr = &buf
	o.writeLoopholeSettings([]*loopholes.Loophole{lp}, settingsCfg)
	snapshot := o.settingsSnapshots["host-processes"]
	if snapshot == nil {
		t.Fatalf("no grant file for host-processes; output: %q", buf.String())
	}
	defer o.cleanupSettingsSnapshots()
	if _, block, err := loopholegrant.Read(snapshot.path); err != nil || block == nil ||
		block.Kinds["view"].Standing != loopholegrant.Granted || block.Access != "see host processes" {
		t.Fatalf("grant file %s: block %+v, err %v; want view granted and the manifest's access",
			snapshot.path, block, err)
	}
	h, ok := o.startExternalService("host-processes", spec, socketsDir,
		lp.Transport, "127.0.0.1", lp.HostDaemon)
	if !ok {
		t.Fatalf("the bundled host-processes daemon failed to come up; output: %q", buf.String())
	}
	defer h.stop()

	// The three values cmd/yolo-ps depends on, spelled out rather than derived:
	// yolo-ps reads YOLO_SERVICE_HOST_PROCESSES_ENDPOINT (cmd/yolo-ps/main.go) and
	// dials the file it names, which the container mounts at the jail path below.
	if h.envVarName != "YOLO_SERVICE_HOST_PROCESSES_ENDPOINT" {
		t.Errorf("envVarName = %q, want YOLO_SERVICE_HOST_PROCESSES_ENDPOINT — the flip must "+
			"not move what yolo-ps reads", h.envVarName)
	}
	if h.jailPath != "/run/yolo-services/host-processes.endpoint" {
		t.Errorf("jailPath = %q, want /run/yolo-services/host-processes.endpoint", h.jailPath)
	}
	wantEndpoint := filepath.Join(socketsDir, "host-processes"+paths.ServiceEndpointExt)
	if h.hostPath != wantEndpoint {
		t.Errorf("hostPath = %q, want %q", h.hostPath, wantEndpoint)
	}
	// The upstream socket is host-only, outside the :rw-mounted services dir.
	upstream := frontSocketFile(frontShortHash(socketsDir), "host-processes")
	if !fileExists(upstream) {
		t.Errorf("upstream socket %q missing while the service is up", upstream)
	}
	for _, e := range mustReadDir(t, socketsDir) {
		if strings.HasSuffix(e, ".sock") {
			t.Errorf("a socket %q leaked into the mounted services dir", e)
		}
	}

	// A real request round-trips: through the front's pinned TLS + token auth,
	// across the preamble, into the daemon's allowlisted exec and back as frames.
	stdout, stderr, rc := queryThroughFront(t, h.hostPath, map[string]any{"mode": "list"})
	if rc != 0 {
		t.Fatalf("list mode rc = %d, stderr = %q", rc, stderr)
	}
	if got := strings.TrimSpace(string(stdout)); got != "-o pid,comm -C yolo-fake-proc" {
		t.Errorf("list mode stdout = %q, want the allowlisted ps argv", got)
	}

	// The discriminator (see the doc comment): a mode the handler must reject.
	_, stderr, rc = queryThroughFront(t, h.hostPath, map[string]any{"mode": "bogus"})
	if rc != 2 || !strings.Contains(string(stderr), "unknown mode") {
		t.Errorf("bogus mode gave rc=%d stderr=%q, want rc=2 and 'unknown mode' — a rc=0 "+
			"list-shaped answer here means the daemon consumed the framework's PREAMBLE as "+
			"the request and this one never reached the handler", rc, stderr)
	}
}

// queryThroughFront is the yolo-ps client shape, minus yolo-ps: dial the endpoint
// file, write one framed request, drain the reply frames until the exit frame.
func queryThroughFront(t *testing.T, endpoint string, req map[string]any) (stdout, stderr []byte, rc int) {
	t.Helper()
	conn, err := svcendpoint.DialLocal(endpoint, 5*time.Second)
	if err != nil {
		t.Fatalf("dial through the front: %v", err)
	}
	defer conn.Close()
	boundConn(t, conn)
	body, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	if err := frameproto.WriteRequest(conn, body); err != nil {
		t.Fatal(err)
	}
	for {
		f, err := frameproto.ReadFrame(conn)
		if err != nil {
			t.Fatalf("reading the reply: %v (stdout=%q stderr=%q)", err, stdout, stderr)
		}
		switch f.StreamID {
		case frameproto.StreamStdout:
			stdout = append(stdout, f.Payload...)
		case frameproto.StreamStderr:
			stderr = append(stderr, f.Payload...)
		case frameproto.StreamExit:
			rc, _ = frameproto.ExitCode(f.Payload)
			return stdout, stderr, rc
		}
	}
}

// mustReadDir returns the entry names of dir.
func mustReadDir(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// TestConfigLoopholeComesUpBehindFront is the end-to-end proof of the
// discover.go flip
// (docs/reference/loophole-transport.md#two-server-shapes-and-how-a-manifest-selects-one): a yolo-jail.jsonc `loopholes:`
// entry whose daemon binds a plain unix socket, driven through the REAL
// pipeline — Discover synthesis, startLoopholes' spec/transport/daemon plumbing,
// the fronted spawn — comes up with a published endpoint file, dialable via
// svcendpoint, request round-tripping. And it gets its env var + endpoint file
// exactly like a manifest loophole: the generic handle emission is what mounts
// and advertises it, so the handle's fields ARE the contract (R11).
func TestConfigLoopholeComesUpBehindFront(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("spawns a host process")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	emptyLoopholeDirs(t)

	loopCfg := jsonx.NewOrderedMap()
	entry := jsonx.NewOrderedMap()
	entry.Set("description", "echo daemon on a plain unix socket")
	entry.Set("command", []any{os.Args[0], "-front-upstream-child", "line", "{socket}"})
	loopCfg.Set("echoer", entry)
	cfg := newConfig("loopholes", loopCfg)

	o := &Options{}
	fillDefaults(o)
	o.helperPin = testPin()
	var buf strings.Builder
	o.Stderr = &buf
	// No cgroup delegate (its gate is a PathExists probe), no journal (absent key), and
	// a runtime that ANSWERS "no such container": the teardown below removes the sockets
	// dir only on an answer, so a runtime that cannot be asked (Ran:false) would leave
	// it in /tmp and fail the last assertion.
	o.PathExists = func(string) bool { return false }
	o.Exec = func([]string, string, []string, time.Duration) ExecResult { return ExecResult{Ran: true} }

	cname := "yolo-e2e-" + sha1Hex8(home)
	socketsDir := hostServiceSocketsDir(cname, false)
	crossings := captureCrossingsIn(t, socketsDir)
	handles := o.startLoopholes(cname, "podman", cfg)
	stopped := false
	stopAll := func() {
		if !stopped {
			stopped = true
			o.stopLoopholes(handles, socketsDir, cname, "podman")
		}
	}
	defer stopAll()

	var h *loopholeDaemon
	for i := range handles {
		if handles[i].name == "echoer" {
			h = &handles[i]
		}
	}
	if h == nil {
		t.Fatalf("no handle for the config loophole; handles=%v output=%q", handles, buf.String())
	}

	// R11: the jail-facing contract is IDENTICAL to a manifest loophole's — the
	// endpoint env var (run.go inserts `-e envVarName=jailPath` generically for
	// every handle), the in-jail endpoint path, and the endpoint file inside the
	// mounted services dir.
	if h.envVarName != "YOLO_SERVICE_ECHOER_ENDPOINT" {
		t.Errorf("envVarName = %q, want YOLO_SERVICE_ECHOER_ENDPOINT", h.envVarName)
	}
	if h.jailPath != hostServiceEndpointPath("echoer") {
		t.Errorf("jailPath = %q, want %q", h.jailPath, hostServiceEndpointPath("echoer"))
	}
	wantEndpoint := filepath.Join(socketsDir, "echoer"+paths.ServiceEndpointExt)
	if h.hostPath != wantEndpoint {
		t.Errorf("hostPath = %q, want %q (inside the mounted services dir)", h.hostPath, wantEndpoint)
	}
	if !svcendpoint.Probe(h.hostPath) {
		t.Fatalf("endpoint file %q not published/complete", h.hostPath)
	}

	// The request round-trips through the front to the daemon's plain socket.
	conn, err := svcendpoint.DialLocal(h.hostPath, 5*time.Second)
	if err != nil {
		t.Fatalf("dial through the front: %v", err)
	}
	if _, err := conn.Write([]byte("ping\n")); err != nil {
		t.Fatal(err)
	}
	reply, err := bufio.NewReader(conn).ReadString('\n')
	_ = conn.Close()
	if err != nil {
		t.Fatalf("read through the front: %v", err)
	}
	if strings.TrimSpace(reply) != "pong" {
		t.Errorf("reply = %q, want pong", reply)
	}
	// The front's crossing names this launch's container and workspace code, which the launch
	// handed it (crossingLabelFor), so crossings.log names the jail as launches.log does.
	if got, want := crossings.first(t).Label, crossingLabelFor(cname, "podman"); got != want || got.Container != cname {
		t.Errorf("the front's crossing label = %+v, want %+v", got, want)
	}

	upstream := frontSocketFile(frontShortHash(socketsDir), "echoer")
	if !fileExists(upstream) {
		t.Errorf("upstream socket %q missing while the service is up", upstream)
	}
	stopAll()
	if fileExists(h.hostPath) {
		t.Error("endpoint file survived teardown")
	}
	if fileExists(upstream) {
		t.Error("upstream socket survived teardown")
	}
	if fileExists(socketsDir) {
		t.Error("sockets dir survived teardown")
	}
}

// TestManifestEOFDaemonRoundTripsBehindFront: a MANIFEST loophole declaring
// publishes:"socket" + request_end:"eof" — loaded through the real loader, so
// the enum parsing, the {socket} survival, and the FrontOptions wiring are all
// on the path — serves a daemon that reads its request TO EOF. Without the
// half-close mapping this daemon works on a bare socket and hangs forever
// behind the front
// (docs/reference/loophole-transport.md#request_end--how-a-request-ends-behind-the-front).
func TestManifestEOFDaemonRoundTripsBehindFront(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("spawns a host process")
	}
	// Through a PACK MODULE: it is the only on-disk module source left (the hand-placed
	// user dir went with OQ-LP10 and `bundled_loopholes/` with OQ-BP4), and the manifest
	// below is inside the pack-shipped subset — `publishes: "socket"` plus two keys the
	// subset has no opinion about. The loophole is discovered by the REAL loader, which is
	// the point.
	moduleRoot := t.TempDir()
	mod := filepath.Join(moduleRoot, "eofd")
	if err := os.MkdirAll(mod, 0o755); err != nil {
		t.Fatal(err)
	}
	// `preamble: false` is load-bearing, and this test is the in-tree coverage of
	// the key: the child at frontUpstreamChildMain is a genuine DUMB PIPE — it
	// io.ReadAlls the connection and echoes `got:<everything>` — so with the
	// manifest default (preamble ON) the framework's own frame would arrive as
	// part of the request body and the response would come back as
	// `got:<preamble>payload`. That is exactly the third-party-daemon failure the
	// opt-out exists for, reproduced end to end through the real loader.
	manifest := `{
  "name": "eofd",
  "description": "reads its request to EOF",
  "host_daemon": {
    "cmd": [` + fmt.Sprintf("%q", os.Args[0]) + `, "-front-upstream-child", "eof", "{socket}"],
    "publishes": "socket",
    "request_end": "eof",
    "preamble": false
  }
}`
	if err := os.WriteFile(filepath.Join(mod, "manifest.jsonc"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	discovered := loopholes.Discover(loopholes.DiscoverOptions{
		PackModules: []loopholes.PackModule{{Dir: mod, HostExecApproved: true}}})
	if len(discovered) != 1 || discovered[0].HostDaemon == nil {
		t.Fatalf("discovered %+v, want the one eofd loophole", discovered)
	}
	lp := discovered[0]
	if lp.HostDaemon.Preamble {
		t.Fatal("the manifest's 'preamble': false did not survive load — the front " +
			"below would then prepend a frame to a daemon that reads to EOF")
	}

	socketsDir := t.TempDir()
	if err := os.Chmod(socketsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	spec := jsonx.NewOrderedMap()
	spec.Set("command", toAnyList(lp.HostDaemon.Cmd))
	o := &Options{}
	fillDefaults(o)
	o.helperPin = testPin()
	var buf strings.Builder
	o.Stderr = &buf
	h, ok := o.startExternalService("eofd", spec, socketsDir,
		lp.Transport, "127.0.0.1", lp.HostDaemon)
	if !ok {
		t.Fatalf("eof daemon failed to come up; output: %q", buf.String())
	}
	defer h.stop()

	conn, err := svcendpoint.DialLocal(h.hostPath, 5*time.Second)
	if err != nil {
		t.Fatalf("dial through the front: %v", err)
	}
	boundConn(t, conn)
	if _, err := conn.Write([]byte("payload")); err != nil {
		t.Fatal(err)
	}
	// End the request direction; the eof front must half-close upstream so the
	// daemon's read-to-EOF returns and the response flows back.
	type closeWriter interface{ CloseWrite() error }
	if err := conn.(closeWriter).CloseWrite(); err != nil {
		t.Fatal(err)
	}
	resp, err := io.ReadAll(conn)
	_ = conn.Close()
	if err != nil {
		t.Fatalf("reading the response failed or timed out — the request_end:\"eof\" "+
			"front did not half-close the upstream socket, so the daemon's "+
			"read-to-EOF never returned: %v", err)
	}
	if got := string(resp); got != "got:payload" {
		t.Errorf("response = %q, want %q", got, "got:payload")
	}
}

// boundConn bounds every read on a conn dialed through svcendpoint: DialLocal's
// handshake clears the dial deadlines it set, so without this a lost EOF anywhere
// in client → front → upstream half-close → daemon blocks io.ReadAll forever and
// the whole PACKAGE dies on go test's 10-minute timeout panic. That failure names
// no cause and truncates the goroutine dump; a deadline turns the same regression
// into a one-line assertion. (Observed once as a nondeterministic 9m49s hang in
// TestManifestEOFDaemonRoundTripsBehindFront.)
func boundConn(t *testing.T, conn net.Conn) {
	t.Helper()
	// 10s: the round trip is milliseconds once readiness has been waited for, and a
	// bound that is generous by three orders of magnitude still cannot flake under
	// load — but it does have to be a bound.
	d := 10 * time.Second
	if td, ok := t.Deadline(); ok {
		if left := time.Until(td) - time.Second; left > 0 && left < d {
			d = left
		}
	}
	if err := conn.SetDeadline(time.Now().Add(d)); err != nil {
		t.Fatal(err)
	}
}

// toAnyList converts a string slice into the []any shape a decoded config
// carries.
func toAnyList(ss []string) []any {
	out := make([]any, len(ss))
	for i, s := range ss {
		out[i] = s
	}
	return out
}

// TestFrontedServiceStaleUpstreamNeitherSatisfiesNorBlocks: the upstream wait is
// a CONNECT with the stale file unlinked pre-spawn — a leftover from a SIGKILLed
// predecessor must neither satisfy the wait instantly (the §2.1b hazard: front
// publishes, Probe succeeds, jail authenticates, every request dropped at the
// dial) nor fail the fresh daemon's bind with EADDRINUSE.
func TestFrontedServiceStaleUpstreamNeitherSatisfiesNorBlocks(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("spawns a host process")
	}
	socketsDir := t.TempDir()
	var buf strings.Builder
	o := &Options{}
	fillDefaults(o)
	o.helperPin = testPin()
	o.Stderr = &buf
	o.ServiceReadyTimeout = 300 * time.Millisecond
	upstream := frontSocketFile(frontShortHash(socketsDir), "fake-svc")
	if err := os.WriteFile(upstream, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	defer os.Remove(upstream)
	// The daemon never binds anything. If the wait were existence-based, the
	// stale file would satisfy it instantly and we would get a handle.
	spec := jsonx.NewOrderedMap()
	spec.Set("command", []any{"sh", "-c", "exec sleep 30"})
	hd := &loopholes.HostDaemon{Publishes: loopholes.PublishesSocket}
	h, ok := o.startExternalService("fake-svc", spec, socketsDir,
		loopholes.TransportLoopbackTLS, "127.0.0.1", hd)
	if ok {
		h.stop()
		t.Fatal("a stale upstream file satisfied the readiness wait; it must be a CONNECT")
	}
	if fileExists(upstream) {
		t.Error("the stale upstream file survived the spawn; it must be unlinked " +
			"BEFORE the spawn or the fresh daemon's bind fails with EADDRINUSE")
	}
	out := buf.String()
	for _, want := range []string{"Warning", "fake-svc", upstream, "host-service-fake-svc.log"} {
		if !strings.Contains(out, want) {
			t.Errorf("upstream-wait warning missing %q; got %q", want, out)
		}
	}
}

// TestStopLoopholesRetiresFrontSockets: a jail that simply ENDS (no relaunch)
// must not leave fronted daemons' upstream sockets in /tmp — stopLoopholes
// covers them beside the relay's socket, which the sockets-dir rmtree no longer
// reaches since both went host-only.
func TestStopLoopholesRetiresFrontSockets(t *testing.T) {
	shortHash := sha1Hex8(t.TempDir())
	socketsDir := filepath.Join(t.TempDir(), hostServicesDirPrefix+shortHash)
	if err := os.MkdirAll(socketsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	sock := frontSocketFile(shortHash, "fake-svc")
	if err := os.WriteFile(sock, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	defer os.Remove(sock)
	o := &Options{}
	fillDefaults(o)
	o.helperPin = testPin()
	o.Stderr = io.Discard
	o.PIDAlive = func(int) bool { return false }
	o.stopLoopholes(nil, socketsDir, "", "podman")
	if fileExists(sock) {
		t.Errorf("front socket %q survived stopLoopholes", sock)
	}
	if fileExists(socketsDir) {
		t.Errorf("sockets dir %q survived stopLoopholes", socketsDir)
	}
}

// TestExternalServiceTeardownKillsProcessGroup: stop() must signal the daemon's
// whole PROCESS GROUP, not just the direct child.
//
// The spawn sets Setsid, so the daemon leads its own group — and the old
// teardown signalled cmd.Process alone, so anything the daemon forked survived
// deselection, the lockfile entry, and `yolo loopholes list` knowing the name
// (docs/reference/loophole-system.md#retirement-what-happens-when-a-pack-goes-away).
func TestExternalServiceTeardownKillsProcessGroup(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("spawns a host process")
	}
	socketsDir := t.TempDir()
	real := filepath.Join(t.TempDir(), "seed")
	if err := os.Mkdir(real, 0o700); err != nil {
		t.Fatal(err)
	}
	seed := filepath.Join(real, "seed.endpoint")
	ln, err := svcendpoint.Listen(seed, "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	pidFile := filepath.Join(t.TempDir(), "forked.pid")
	// The daemon FORKS a sleeper, records its pid, publishes, and keeps running.
	h, ok := startExternalServiceHarness(t, socketsDir,
		`sleep 300 & echo $! > `+shquote.Quote(pidFile)+`; cp `+shquote.Quote(seed)+` "$1"; exec sleep 300`,
		loopholes.TransportLoopbackTLS, 0)
	if !ok {
		t.Fatal("the harness daemon never became ready")
	}
	data, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatalf("the daemon never recorded its forked child: %v", err)
	}
	forked, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Kill(forked, syscall.SIGKILL) })
	h.stop()
	// The forked child must be dead (or a zombie awaiting its reaper — its
	// parent died with the group, so /proc state Z is as dead as it gets here).
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		state, alive := procState(forked)
		if !alive || state == "Z" {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	state, _ := procState(forked)
	t.Fatalf("forked child %d still alive (state %q) after teardown; "+
		"stop() must kill the process GROUP", forked, state)
}

// procState reads /proc/<pid>/stat's state field; alive=false when the process
// is gone entirely.
func procState(pid int) (state string, alive bool) {
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return "", false
	}
	// The state is the first field after the parenthesised comm.
	s := string(data)
	if i := strings.LastIndexByte(s, ')'); i >= 0 && i+2 < len(s) {
		return string(s[i+2]), true
	}
	return "?", true
}

// TestNoTokenInLaunchArgv: no bearer token ever crosses the container launch argv
// or the container's environment.
//
// This is the POSITIVE form of a property #32 tried to protect with an argv-redacting
// debug helper. With the token delivered only inside the 0600 endpoint file, there is
// nothing to redact — so the invariant is asserted directly instead, and it cannot
// creep back: YOLO_DEBUG prints the whole argv verbatim, and a token there would land
// in logs and transcripts that no secret scan of ours would catch.
func TestNoTokenInLaunchArgv(t *testing.T) {
	ws := "/ws"
	home := t.TempDir()
	t.Setenv("HOME", home)
	emptyLoopholeDirs(t)
	o := goldenOptions(ws, home)
	// PathExists true so the broker/host-services env is emitted at all — the
	// assertion is about what that env CONTAINS, so it must not be vacuous.
	o.PathExists = func(string) bool { return true }

	sec := jsonx.NewOrderedMap()
	sec.Set("blocked_tools", []any{})
	cfg := newConfig("agents", []any{"claude"}, "security", sec)
	in := &assembleInput{
		cfg: cfg, rt: "podman", cname: "yolo-ws-abcd1234",
		packs: claudePackFixture(t), agentsPath: "/agents/yolo-ws-abcd1234",
		wsState: "/ws/.yolo/home", miseStore: "/mise-store", yoloVersion: "9.9.9-test",
		mountTargets: map[string]struct{}{},
	}
	argv := o.assembleRunCmd(in)

	hex64 := regexp.MustCompile(`\b[0-9a-f]{64}\b`)
	sawHostServices := false
	for i, a := range argv {
		if strings.Contains(a, "yolo-host-services-") || strings.Contains(a, "YOLO_SERVICE_") {
			sawHostServices = true
		}
		if hex64.MatchString(a) {
			t.Errorf("argv[%d] contains a 64-hex run: %q", i, a)
		}
		if strings.Contains(a, "_TOKEN=") {
			t.Errorf("argv[%d] carries a token env var: %q", i, a)
		}
	}
	if !sawHostServices {
		t.Fatal("the assembled argv mentions no host services at all; the assertion above proved nothing")
	}
}

// TestAdvertiseHostFollowsTheNetworkNamespace: what a loopback-TLS daemon publishes
// must match whether the jail will SHARE the launcher's network namespace.
//
// This is not cosmetic. A daemon binds the launcher's 127.0.0.1. When the jail shares
// that namespace — `--net=host`, forced for podman-in-podman and selectable as
// network.mode: "host" — the gateway name resolves to the launcher's own upstream
// host, where nothing is listening, and every dial is refused. Measured that way in a
// nested jail before this existed. The two decisions live in different files
// (assemble.go writes the flag, this picks the address) so they must be pinned
// together.
func TestAdvertiseHostFollowsTheNetworkNamespace(t *testing.T) {
	bridge := jsonx.NewOrderedMap()
	hostNet := jsonx.NewOrderedMap()
	netSec := jsonx.NewOrderedMap()
	netSec.Set("mode", "host")
	hostNet.Set("network", netSec)

	cases := []struct {
		name        string
		rt          string
		cfg         *jsonx.OrderedMap
		inContainer bool
		want        string
	}{
		// Bridge on a real host: the gateway name is right, so leave the default.
		{"podman bridge on a host", "podman", bridge, false, ""},
		// Nested: the assembler forces --net=host, so the jail's loopback IS ours.
		{"podman nested (net=host forced)", "podman", bridge, true, "127.0.0.1"},
		// Explicit host networking: same shared namespace, same answer.
		{"network.mode host", "podman", hostNet, false, "127.0.0.1"},
		// Apple Container gets no host services at all.
		{"apple container", "container", bridge, false, ""},
	}
	for _, tc := range cases {
		o := &Options{}
		fillDefaults(o)
		o.helperPin = testPin()
		o.IsMacOS = false
		// No --network typed, so the config's mode decides (G25).
		o.PathExists = func(string) bool { return tc.inContainer }
		if got := o.advertiseHostFor(tc.rt, tc.cfg); got != tc.want {
			t.Errorf("%s: advertiseHostFor = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// The placement rule at the SPAWN: a daemon program inside the workspace
// this launch mounts :rw is one the agent rewrites, so it is refused instead of
// started. This is the face config validation cannot cover — a manifest's
// host_daemon.cmd never passes through the config validator at all.
func TestExternalServiceRefusesADaemonInsideTheWorkspace(t *testing.T) {
	ws := t.TempDir()
	daemon := filepath.Join(ws, "tool.py")
	if err := os.WriteFile(daemon, []byte("#!/bin/sh\nsleep 60\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	var buf strings.Builder
	o := &Options{Workspace: ws}
	fillDefaults(o)
	o.helperPin = testPin()
	o.Stderr = &buf
	spec := jsonx.NewOrderedMap()
	spec.Set("command", []any{daemon, "--socket", "{socket}"})

	if _, ok := o.startExternalService("wsdaemon", spec, t.TempDir(),
		loopholes.TransportLoopbackTLS, "127.0.0.1", nil); ok {
		t.Fatal("a daemon inside the mounted workspace must not be spawned")
	}
	for _, want := range []string{"wsdaemon", daemon, "is inside the workspace this launch bind-mounts :rw"} {
		if !strings.Contains(buf.String(), want) {
			t.Errorf("refusal %q does not name %q", buf.String(), want)
		}
	}
}

// Control: the same spec outside both agent-writable trees still starts, and the
// bundled ["yolo", …] shape is untouched by the check — it runs BEFORE SelfExecArgv
// precisely so yolo's own path (which lives in the workspace during nested-jail
// verification) cannot trip it.
func TestExternalServiceStartsADaemonOutsideTheWorkspace(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("spawns a host process")
	}
	socketsDir := t.TempDir()
	if err := os.Chmod(socketsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	var buf strings.Builder
	o := &Options{Workspace: t.TempDir()}
	fillDefaults(o)
	o.helperPin = testPin()
	o.Stderr = &buf
	spec := jsonx.NewOrderedMap()
	spec.Set("command", []any{os.Args[0], "-front-upstream-child", "line", "{socket}"})
	hd := &loopholes.HostDaemon{
		Publishes:  loopholes.PublishesSocket,
		RequestEnd: loopholes.RequestEndFramed,
	}
	h, ok := o.startExternalService("outside", spec, socketsDir,
		loopholes.TransportLoopbackTLS, "127.0.0.1", hd)
	if !ok {
		t.Fatalf("a daemon outside the workspace must still start; output: %q", buf.String())
	}
	h.stop()
}

// TestExternalServiceAcceptsADaemonizingWrapper: the R1 refinement. A daemon whose
// launcher FORKS the real server and exits 0 is a legitimate shape (every
// daemonizing wrapper), so a clean pre-readiness exit must keep polling to the
// deadline rather than be judged a failure — the crash report is for a NON-zero
// exit. Without the status check, this whole class of daemon was refused the
// moment the crash-report fix landed.
func TestExternalServiceAcceptsADaemonizingWrapper(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("spawns a host process")
	}
	socketsDir := t.TempDir()
	real := filepath.Join(t.TempDir(), "seed")
	if err := os.Mkdir(real, 0o700); err != nil {
		t.Fatal(err)
	}
	seed := filepath.Join(real, "seed.endpoint")
	ln, err := svcendpoint.Listen(seed, "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	// The wrapper publishes from a BACKGROUND child, then exits 0 immediately —
	// so the exited channel closes well before the endpoint appears.
	h, ok := startExternalServiceHarness(t, socketsDir,
		`( sleep 0.4; cp `+shquote.Quote(seed)+` "$1" ) & exit 0`, loopholes.TransportLoopbackTLS, 0)
	if !ok {
		t.Fatal("a wrapper that exits 0 after backgrounding its publisher must still " +
			"reach readiness; the clean exit is not a failure")
	}
	h.stop()
}

// TestExternalServiceReportsCleanExitWithNoService: the other side of that
// refinement. A daemon that exits 0 and publishes NOTHING must still be reported,
// with its own message — "exited (status 0)" rather than the crash text or the bare
// timeout text, because the two have different causes and different fixes.
func TestExternalServiceReportsCleanExitWithNoService(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("spawns a host process")
	}
	socketsDir := t.TempDir()
	var buf strings.Builder
	o := &Options{}
	fillDefaults(o)
	o.helperPin = testPin()
	o.Stderr = &buf
	o.ServiceReadyTimeout = 300 * time.Millisecond
	spec := jsonx.NewOrderedMap()
	spec.Set("command", []any{"sh", "-c", "exit 0"})
	if _, ok := o.startExternalService("quiet-svc", spec, socketsDir,
		loopholes.TransportLoopbackTLS, "127.0.0.1", nil); ok {
		t.Fatal("a daemon that published nothing produced a handle")
	}
	for _, want := range []string{"quiet-svc", "exited (status 0)", "never became reachable"} {
		if !strings.Contains(buf.String(), want) {
			t.Errorf("warning %q does not carry %q", buf.String(), want)
		}
	}
}

// shippedPackLoopholeModule locates an official loophole-only pack's module,
// materialized from the binary's own embed.
//
// The EMBED rather than the repo tree, matching what the launch path stages: a test
// that walked packs/ would pass in this checkout and say nothing about the manifest a
// release carries. HostExecApproved is true because an embedded pack's origin carries
// yolo's own authority — the same answer packLoopholeModules gives it.
//
// Takes the pack NAME because there are three such packs now (`audio`,
// `host-processes`, `journal`) and two of them are driven through the spawn path by
// tests that must not each grow their own copy of this loop.
func shippedPackLoopholeModule(t *testing.T, pack string) loopholes.PackModule {
	t.Helper()
	for _, p := range packload.Embedded() {
		if p.Name != pack {
			continue
		}
		decls := packLoopholeDecls([]*packload.Pack{p})
		if len(decls) != 1 {
			t.Fatalf("the %s pack declares %d loopholes, want 1", pack, len(decls))
		}
		return loopholes.PackModule{Dir: decls[0].Dir, HostExecApproved: true}
	}
	t.Skip("no embedded packs registered in this test binary")
	return loopholes.PackModule{}
}

func TestServiceReadyTimeoutDefaults(t *testing.T) {
	if serviceReadyTimeoutDefault != 30*time.Second {
		t.Fatalf("serviceReadyTimeoutDefault = %s, want 30s", serviceReadyTimeoutDefault)
	}
	if !(serviceReadyTimeoutDefault < mcpAuthReadinessBudget) {
		t.Fatalf("serviceReadyTimeoutDefault (%s) must be strictly below mcpAuthReadinessBudget (%s)",
			serviceReadyTimeoutDefault, mcpAuthReadinessBudget)
	}

	var o Options
	if got := o.serviceReadyTimeout(); got != 30*time.Second {
		t.Errorf("(*Options).serviceReadyTimeout() = %s, want 30s", got)
	}

	for _, tc := range []struct {
		name string
		hd   *loopholes.HostDaemon
		want time.Duration
	}{
		{name: "nil daemon", hd: nil, want: 30 * time.Second},
		{name: "ordinary daemon", hd: &loopholes.HostDaemon{}, want: 30 * time.Second},
		{name: "non-detached mcp-auth-share", hd: &loopholes.HostDaemon{LaunchInput: "mcp-auth-share"}, want: 30 * time.Second},
		{name: "detached other input", hd: &loopholes.HostDaemon{Detach: true, LaunchInput: "other"}, want: 30 * time.Second},
		{name: "detached mcp-auth-share", hd: &loopholes.HostDaemon{Detach: true, LaunchInput: "mcp-auth-share"}, want: mcpAuthReadinessBudget},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := o.serviceReadyTimeoutFor(tc.hd); got != tc.want {
				t.Errorf("serviceReadyTimeoutFor(%+v) = %s, want %s", tc.hd, got, tc.want)
			}
		})
	}

	o.ServiceReadyTimeout = 2 * time.Second
	if got := o.serviceReadyTimeout(); got != 2*time.Second {
		t.Errorf("(*Options).serviceReadyTimeout() with override = %s, want 2s", got)
	}
	if got := o.serviceReadyTimeoutFor(&loopholes.HostDaemon{}); got != 2*time.Second {
		t.Errorf("(*Options).serviceReadyTimeoutFor(ordinary) with override = %s, want 2s", got)
	}
	if got := o.serviceReadyTimeoutFor(&loopholes.HostDaemon{Detach: true, LaunchInput: "mcp-auth-share"}); got != mcpAuthReadinessBudget {
		t.Errorf("(*Options).serviceReadyTimeoutFor(detached mcp-auth-share) = %s, want %s", got, mcpAuthReadinessBudget)
	}
}

func TestWaitServiceReadyReportsCrashBeforeDefaultTimeout(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("spawns a host process")
	}
	cmd := exec.Command("sh", "-c", "exit 3")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(exited)
	}()

	var o Options
	timeout := o.serviceReadyTimeout()
	start := time.Now()
	failure := o.waitServiceReadyUntilWithTimeout(
		start.Add(timeout),
		func() bool { return false },
		exited,
		nil,
		cmd,
		timeout,
	)
	elapsed := time.Since(start)
	if !strings.Contains(failure, "exited at startup (exit status 3)") {
		t.Fatalf("failure = %q, want exited at startup (exit status 3)", failure)
	}
	if elapsed >= timeout/2 {
		t.Errorf("crash-exit wait took %s, expected well before %s", elapsed, timeout)
	}
}
