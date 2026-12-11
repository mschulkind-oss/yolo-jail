package hostprocesses

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/frameproto"
	"github.com/mschulkind-oss/yolo-jail/internal/hostservice"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholegrant"
	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
	"github.com/mschulkind-oss/yolo-jail/internal/svcendpoint"
	"github.com/mschulkind-oss/yolo-jail/internal/testtmp"
)

// The black-box suite: drive the daemon over the REAL TRANSPORT (cert-pinned,
// token-authenticated loopback TLS) with a PATH-shimmed fake `ps`, covering
// list/tree/pid, the exit-code contract (0/1/2/64/124), the LAUNCH FREEZE of the
// settings (TestBlackboxSettingsAreFrozenAtStart), the refusal with no grant, and the
// failure/edge paths (non-string mode, tree timeout, tree
// ps-nonzero-empty -> exit 0). Byte-level where the fake ps makes output
// deterministic. The daemon runs in-process (BuildHandler + hostservice.ServeEndpoint).
//
// EVERY ASSERTION BELOW IS UNCHANGED BY THE TRANSPORT MIGRATION — only how a
// connection is obtained changed. That is the proof the daemon never learns which
// transport carried its bytes.

func startDaemon(t *testing.T, cfg Config, fakePSDir string) (endpoint string, stop func()) {
	t.Helper()
	// Publish 127.0.0.1 rather than the runtime's gateway name: the client here is on
	// the same machine as the listener. Only the name inside the file differs from
	// production — the pin, the token frame and the ack are the real ones.
	t.Setenv(svcendpoint.AdvertiseHostEnv, "127.0.0.1")
	// os.MkdirTemp creates 0700, which svcendpoint requires of a directory it
	// publishes a credential into. t.TempDir() creates 0755 and is REFUSED.
	dir, err := os.MkdirTemp(testtmp.ShortDir(), "yj-hp-bb-")
	if err != nil {
		t.Fatal(err)
	}
	endpoint = filepath.Join(dir, "hp.endpoint")
	// Prepend the fake-ps dir to PATH for the daemon's exec of `ps`.
	//
	// t.Setenv, NOT os.Setenv, and the difference is a flake. This was a global mutation
	// hand-restored inside stop() — and stop() restored PATH BEFORE closing stopCh, so the
	// daemon went on serving with the REAL ps on PATH for the whole teardown window. Any
	// exec in that window runs `ps -o pid,comm -C sway -C waykeeper`, which on a host with
	// no such processes prints NOTHING and still succeeds: rc=0 with empty stdout, which is
	// exactly what TestBlackboxFrontedListModeIsIdentical saw in CI on 2026-08-22
	// (bytes_out=9 — one 9-byte exit frame, zero stdout frames).
	//
	// t.Setenv restores in test cleanup, which runs AFTER the test's deferred stop(), so the
	// fake outlives the daemon by construction. It also PANICS if this test is ever made
	// parallel, which turns the same race into a loud failure instead of a rare empty read.
	//
	// An EMPTY fakePSDir leaves PATH alone, for bsdps_darwin_test.go's runs against the
	// host's real ps. Prepending "" would put the current directory on PATH instead.
	if fakePSDir != "" {
		t.Setenv("PATH", fakePSDir+":"+os.Getenv("PATH"))
	}
	stopCh := make(chan struct{})
	done := make(chan struct{})
	go func() {
		_ = hostservice.ServeEndpoint(BuildHandler(cfg), endpoint, stopCh)
		close(done)
	}()
	waitEndpoint(t, endpoint)
	return endpoint, func() {
		close(stopCh)
		<-done
		os.RemoveAll(dir)
	}
}

// startFrontedDaemon is startDaemon's OTHER shape, and the pair is the point.
//
// Here the daemon publishes NOTHING: it binds a plain AF_UNIX socket
// (hostservice.ServeFrontedUnix) and yolo's own front (svcendpoint.ServeFront)
// owns the jail-facing endpoint, authenticates, prepends the connection preamble
// and splices. This is what `publishes: "socket"` looks like in production.
//
// The client below is the SAME query() the endpoint suite uses, unchanged. That
// is the demonstration: neither the daemon nor its client learns which of the two
// shapes carried the bytes.
func startFrontedDaemon(t *testing.T, cfg Config, fakePSDir string) (endpoint string, stop func()) {
	t.Helper()
	t.Setenv(svcendpoint.AdvertiseHostEnv, "127.0.0.1")
	// 0700, as svcendpoint requires of a directory it publishes a credential into.
	dir, err := os.MkdirTemp(testtmp.ShortDir(), "yj-hp-front-")
	if err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(dir, "hp.sock")
	endpoint = filepath.Join(dir, "hp.endpoint")

	// t.Setenv for the same reason as startDaemon above: the fake must outlive the daemon,
	// and a global mutation restored inside stop() does the opposite.
	t.Setenv("PATH", fakePSDir+":"+os.Getenv("PATH"))

	daemonStop := make(chan struct{})
	daemonDone := make(chan struct{})
	go func() {
		_ = hostservice.ServeFrontedUnix(BuildHandler(cfg), sock, daemonStop)
		close(daemonDone)
	}()
	waitSocket(t, sock)

	frontStop := make(chan struct{})
	frontDone := make(chan struct{})
	go func() {
		_ = svcendpoint.ServeFront(endpoint, "127.0.0.1", sock, frontStop)
		close(frontDone)
	}()
	waitEndpoint(t, endpoint)

	return endpoint, func() {
		close(frontStop)
		<-frontDone
		close(daemonStop)
		<-daemonDone
		os.RemoveAll(dir)
	}
}

// waitSocket waits for the daemon's bind by TYPE, never by dialing: a
// connect-and-close poll is yolo's readiness-probe shape and would leave
// "conn closed without a request" lines behind it.
func waitSocket(t *testing.T, path string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if fi, err := os.Lstat(path); err == nil && fi.Mode()&os.ModeSocket != 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the daemon never bound its socket")
}

// waitEndpoint waits for a COMPLETE, USABLE endpoint file — Probe, not existence.
func waitEndpoint(t *testing.T, endpoint string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if svcendpoint.Probe(endpoint) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("daemon never published a usable endpoint")
}

// query sends a request and returns (stdout, stderr, rc).
func query(t *testing.T, endpoint string, req map[string]any) ([]byte, []byte, int) {
	t.Helper()
	c, err := svcendpoint.Dial(endpoint, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	body, _ := json.Marshal(req)
	if err := frameproto.WriteRequest(c, body); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr []byte
	for {
		f, err := frameproto.ReadFrame(c)
		if err != nil {
			return stdout, stderr, -999
		}
		switch f.StreamID {
		case frameproto.StreamStdout:
			stdout = append(stdout, f.Payload...)
		case frameproto.StreamStderr:
			stderr = append(stderr, f.Payload...)
		case frameproto.StreamExit:
			rc, _ := frameproto.ExitCode(f.Payload)
			return stdout, stderr, rc
		}
	}
}

// accessLog redirects hostservice's package Logger into a buffer for the
// duration of one test, so the TIER-2 access line — the daemon's own record of
// what was asked and by whom — can be asserted on. Restored on cleanup; the
// tests in this file are sequential, and nothing here may run in parallel while
// a global logger is swapped.
type accessLog struct {
	mu sync.Mutex
	b  strings.Builder
}

func (a *accessLog) Write(p []byte) (int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.b.Write(p)
}

func (a *accessLog) String() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.b.String()
}

func captureAccessLog(t *testing.T) *accessLog {
	t.Helper()
	buf := &accessLog{}
	prev := hostservice.Logger
	hostservice.Logger = log.New(buf, "", 0)
	t.Cleanup(func() { hostservice.Logger = prev })
	return buf
}

// accessLine waits for the request line and returns it. The line is written by
// the connection goroutine's deferred summary, which runs AFTER the exit frame
// the client already read — so reading the buffer straight after query() is a
// race, and this poll is the fix.
func accessLine(t *testing.T, buf *accessLog) string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		for _, line := range strings.Split(buf.String(), "\n") {
			if strings.HasPrefix(line, "jail=") {
				return line
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("no access line was written within 5s; log was:\n%s", buf.String())
	return ""
}

// writeSettings writes the grant file the launch produces for this loophole and
// returns its path — the daemon's ONLY input. content is the fixture's shorthand: a
// JSON object of settings in which a `view` key, if present, is not a setting but the
// process names the grant block grants (standing granted). It deliberately goes
// through a real file, written by loopholegrant.Merge as the launch writes it, plus
// LoadSettings rather than building a Config literal: a suite that skipped the read
// would pass against a daemon that could not parse what yolo writes.
func writeSettings(t *testing.T, dir, content string) string {
	t.Helper()
	obj := map[string]any{}
	if err := json.Unmarshal([]byte(content), &obj); err != nil {
		t.Fatalf("fixture settings %q: %v", content, err)
	}
	var names []string
	if v, ok := obj["view"]; ok {
		delete(obj, "view")
		for _, n := range v.([]any) {
			names = append(names, n.(string))
		}
	}
	body, err := json.Marshal(obj)
	if err != nil {
		t.Fatal(err)
	}
	data, err := loopholegrant.Merge(body, loopholegrant.Block{
		Pack: "host-processes", Workspace: "/home/u/proj", Container: "yolo-proj",
		LaunchID: "launch-1", PID: os.Getpid(), Access: "see host processes",
		Kinds: map[string]loopholegrant.Kind{"view": {
			Standing: loopholegrant.Granted, Values: names,
			Text: "see these host processes", ValueNoun: "process names",
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// settings is writeSettings + LoadSettings: the two steps Main runs at startup,
// collapsed for the tests that only care about the resulting allowlist.
func settings(t *testing.T, content string) Config {
	t.Helper()
	return LoadSettings(writeSettings(t, t.TempDir(), content))
}

// withHostOS makes the daemon this test starts speak goos's ps, restoring the real
// host's on cleanup. It must run BEFORE startDaemon, because BuildHandler reads the
// dialect once.
//
// Every test that asserts one dialect's argv calls it. The default is runtime.GOOS, so
// without it the GNU assertions below would run the BSD arm on check-macos, where the
// fake ps's echo is not a process list and list mode answers exit 1.
func withHostOS(t *testing.T, goos string) {
	t.Helper()
	prev := hostOS
	hostOS = goos
	t.Cleanup(func() { hostOS = prev })
}

// fakePS writes a fake `ps` that echoes its argv (deterministic; real ps has
// volatile fields). Optional behavior knobs via extra shell.
func fakePS(t *testing.T, extra string) string {
	t.Helper()
	dir, err := os.MkdirTemp(testtmp.ShortDir(), "yj-fakeps-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	// Every invocation records itself BEFORE running the body, so a test that gets no
	// output can tell "the fake ran and produced nothing" from "the fake never ran".
	//
	// A file rather than stderr, because several tests below assert stderr BYTE-EXACTLY
	// ("unknown mode: '5'\n") and a marker there would break them. It appends, so a test
	// expecting exactly one exec can see two.
	script := "#!/bin/sh\nprintf '%s %s\\n' \"$0\" \"$*\" >> " +
		filepath.Join(dir, psInvocationLog) + "\n" + extra
	if err := os.WriteFile(filepath.Join(dir, "ps"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

// psInvocationLog is where fakePS records each exec, relative to the dir fakePS returns.
const psInvocationLog = "invoked.log"

// psInvocations reports what the fake ps was actually asked to do, for a failure message.
//
// This exists because the 2026-08-22 CI flake reported only `argv = ""` and left no way to
// tell whether the fake had run at all — the one datum that would have distinguished a
// transport bug from a PATH bug, discarded by the assertion that needed it.
func psInvocations(fakePSDir string) string {
	b, err := os.ReadFile(filepath.Join(fakePSDir, psInvocationLog))
	if err != nil {
		return "(the fake ps was NEVER INVOKED — the daemon exec'd some other ps, " +
			"or none at all)"
	}
	return string(b)
}

func TestBlackboxListMode(t *testing.T) {
	withHostOS(t, "linux")
	cfg := settings(t, `{"view":["sway","waykeeper"],"fields":["pid","comm"]}`)
	ps := fakePS(t, `echo "ARGS: $*"`+"\n")
	ep, stop := startDaemon(t, cfg, ps)
	defer stop()

	out, errOut, rc := query(t, ep, map[string]any{"mode": "list"})
	if rc != 0 {
		t.Fatalf("list rc=%d, want 0\nstderr=%q\nps invocations: %s", rc, errOut, psInvocations(ps))
	}
	// sorted comms, -C per comm. Same diagnostics as the fronted twin below: these two
	// exist to be compared, so they must FAIL comparably.
	if string(out) != "ARGS: -o pid,comm -C sway -C waykeeper\n" {
		t.Errorf("list argv = %q, want %q\nstderr=%q\nps invocations: %s",
			out, "ARGS: -o pid,comm -C sway -C waykeeper\n", errOut, psInvocations(ps))
	}
}

// TestBlackboxFrontedListModeIsIdentical is TestBlackboxListMode's twin, run
// behind yolo's front instead of on a self-published endpoint — same config, same
// fake ps, same query, and the assertion is that the answer is BYTE-IDENTICAL.
//
// Kept beside the endpoint suite rather than replacing it: one of them alone
// proves the daemon works over one transport, and only the PAIR proves the thing
// this file's header claims, that the daemon never learns which transport carried
// its bytes.
func TestBlackboxFrontedListModeIsIdentical(t *testing.T) {
	withHostOS(t, "linux")
	cfg := settings(t, `{"view":["sway","waykeeper"],"fields":["pid","comm"]}`)
	ps := fakePS(t, `echo "ARGS: $*"`+"\n")
	ep, stop := startFrontedDaemon(t, cfg, ps)
	defer stop()

	out, errOut, rc := query(t, ep, map[string]any{"mode": "list"})
	if rc != 0 {
		t.Fatalf("fronted list rc=%d, want 0\nstderr=%q\nps invocations: %s",
			rc, errOut, psInvocations(ps))
	}
	// The failure message carries stderr AND the fake's invocation log on purpose. This
	// assertion flaked once in CI (2026-08-22) reporting only `argv = ""`, which was
	// consistent with a transport bug, a handler bug and a PATH bug at the same time —
	// and the daemon's own bytes_out=9 (one exit frame, no stdout frame) could only be
	// read afterwards, from a log nobody keeps. These two fields separate the cases.
	if string(out) != "ARGS: -o pid,comm -C sway -C waykeeper\n" {
		t.Errorf("fronted list argv = %q, want %q\nstderr=%q\nps invocations: %s",
			out, "ARGS: -o pid,comm -C sway -C waykeeper\n", errOut, psInvocations(ps))
	}
}

// TestBlackboxAccessLineIsHostAttributed is the client-side half of the
// preamble work, seen from the daemon: yolo-ps no longer sends a jail_id, and
// the access line is not the poorer for it.
//
// Two things are asserted and both are observable ONLY here, in the daemon's own
// log:
//
//   - keys= now reads "mode" rather than "jail_id,mode". keys= is the sorted
//     list of the request's top-level key NAMES, so it is the direct readout of
//     what the client put on the wire — the one place a re-added field would
//     show up without anything else changing.
//   - jail= is still populated, and with the publication directory's name. The
//     value did not move when the client stopped supplying it, because the host
//     had already taken over asserting it in the connection preamble. That is
//     what makes this deletion a no-op for operators and not a lost column.
func TestBlackboxAccessLineIsHostAttributed(t *testing.T) {
	withHostOS(t, "linux")
	logs := captureAccessLog(t)
	cfg := settings(t, `{"view":["sway"],"fields":["pid","comm"]}`)
	ps := fakePS(t, `echo "ARGS: $*"`+"\n")
	ep, stop := startFrontedDaemon(t, cfg, ps)
	defer stop()

	// EXACTLY what cmd/yolo-ps now sends for the list default: a mode, and
	// nothing that names the caller.
	if _, _, rc := query(t, ep, map[string]any{"mode": "list"}); rc != 0 {
		t.Fatalf("list rc=%d, want 0", rc)
	}

	line := accessLine(t, logs)
	if !strings.Contains(line, "keys=mode ") {
		t.Errorf("access line keys= is not the bare mode: %q", line)
	}
	if strings.Contains(line, "keys=jail_id,mode") {
		t.Errorf("the client sent a jail_id; it must not name its own jail: %q", line)
	}
	wantJail := filepath.Base(filepath.Dir(ep))
	if !strings.Contains(line, "jail="+wantJail+" ") {
		t.Errorf("access line jail= is not the host's assertion (want %q): %q", wantJail, line)
	}
}

// TestBlackboxSpoofedJailIDIsOverridden is the NEGATIVE case, and it is kept
// rather than deleted alongside the client's jail_id: yolo-ps is not the only
// thing that can open this connection, and the guarantee is about the DAEMON,
// not about one well-behaved client. A request that names its own jail is
// attributed to the jail the host handed the endpoint to, and the lie survives
// only as a key NAME in keys= — visible as a thing that was asked, never adopted
// as a thing that is true.
func TestBlackboxSpoofedJailIDIsOverridden(t *testing.T) {
	withHostOS(t, "linux")
	logs := captureAccessLog(t)
	cfg := settings(t, `{"view":["sway"],"fields":["pid","comm"]}`)
	ps := fakePS(t, `echo "ARGS: $*"`+"\n")
	ep, stop := startFrontedDaemon(t, cfg, ps)
	defer stop()

	if _, _, rc := query(t, ep, map[string]any{"jail_id": "i-said-so", "mode": "list"}); rc != 0 {
		t.Fatalf("list rc=%d, want 0 (an unknown extra key is not an error)", rc)
	}

	line := accessLine(t, logs)
	if strings.Contains(line, "jail=i-said-so") {
		t.Errorf("the daemon took the client's word for its identity: %q", line)
	}
	wantJail := filepath.Base(filepath.Dir(ep))
	if !strings.Contains(line, "jail="+wantJail+" ") {
		t.Errorf("access line jail= is not the host's assertion (want %q): %q", wantJail, line)
	}
	if !strings.Contains(line, "keys=jail_id,mode") {
		t.Errorf("keys= must still report the spoofed field's NAME — the line "+
			"describes what was asked: %q", line)
	}
}

// TestBlackboxWithoutAGrantsKeyRefuses is the host-processes flip (plan F3, PD-12): a
// settings file with no `grants` key — the shape a launch before the flip wrote, with
// its `visible` allowlist — grants nothing. The request is refused, exit 64, with the
// not_allowed text naming the next steps, and ps never runs. The retired setting is
// never read and never named.
func TestBlackboxWithoutAGrantsKeyRefuses(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte(`{"visible":["sway"],"fields":["pid"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	ps := fakePS(t, `echo "ARGS: $*"`+"\n")
	ep, stop := startDaemon(t, LoadSettings(path), ps)
	defer stop()
	out, stderr, rc := query(t, ep, map[string]any{"mode": "list"})
	if rc != 64 {
		t.Errorf("no grants key: rc=%d, want 64 (out=%q stderr=%q)", rc, out, stderr)
	}
	got := string(stderr)
	for _, want := range []string{
		"yolo-ps: this project holds no grant to see host processes, so nothing ran.",
		"yolo allow host-processes on_request view",
		"yolo request host-processes view <process names>",
		"yolo config apply",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("stderr = %q, want it to contain %q", got, want)
		}
	}
	if strings.Contains(got, "visible") {
		t.Errorf("stderr names the retired setting: %q", got)
	}
	if calls := psCalls(ps); len(calls) != 0 {
		t.Errorf("a refused request ran ps: %v", calls)
	}

	// No --settings at all is the same refusal.
	ep2, stop2 := startDaemon(t, LoadSettings(""), ps)
	defer stop2()
	if _, stderr, rc := query(t, ep2, map[string]any{"mode": "tree"}); rc != 64 ||
		!strings.Contains(string(stderr), "yolo allow host-processes on_request view") {
		t.Errorf("no settings: rc=%d stderr=%q, want 64 and the not_allowed text", rc, stderr)
	}
}

func TestBlackboxNonStringModeExit2(t *testing.T) {
	cfg := settings(t, `{"view":["sway"]}`)
	ps := fakePS(t, "echo x\n")
	ep, stop := startDaemon(t, cfg, ps)
	defer stop()
	// A non-string mode (5) must be rejected exit 2, NOT silently run list.
	_, stderr, rc := query(t, ep, map[string]any{"mode": 5})
	if rc != 2 {
		t.Errorf("non-string mode rc=%d, want 2", rc)
	}
	if string(stderr) != "unknown mode: '5'\n" {
		t.Errorf("stderr = %q, want \"unknown mode: '5'\\n\"", stderr)
	}
}

func TestBlackboxUnknownModeExit2(t *testing.T) {
	cfg := settings(t, `{"view":["sway"]}`)
	ps := fakePS(t, "echo x\n")
	ep, stop := startDaemon(t, cfg, ps)
	defer stop()
	_, stderr, rc := query(t, ep, map[string]any{"mode": "bogus"})
	if rc != 2 || string(stderr) != "unknown mode: 'bogus'\n" {
		t.Errorf("unknown mode: rc=%d stderr=%q", rc, stderr)
	}
}

func TestBlackboxTreeNonzeroEmptyExit0(t *testing.T) {
	withHostOS(t, "linux")
	cfg := settings(t, `{"view":["sway"]}`)
	// fake ps exits 1 with EMPTY stdout -> stdout is read regardless ->
	// exit 0 empty, NOT an error.
	ps := fakePS(t, "exit 1\n")
	ep, stop := startDaemon(t, cfg, ps)
	defer stop()
	out, stderr, rc := query(t, ep, map[string]any{"mode": "tree"})
	if rc != 0 {
		t.Errorf("tree ps-nonzero-empty rc=%d, want 0 (stdout read regardless of exit)", rc)
	}
	if len(out) != 0 || len(stderr) != 0 {
		t.Errorf("tree ps-nonzero-empty out=%q stderr=%q, want empty", out, stderr)
	}
}

// TestBlackboxPidModeNotAllowlisted runs on the host's own dialect, whichever it is.
// On Linux handlePid resolves a pid's comm through /proc/<pid>/comm, the one read here
// outside the test's temp dirs; on darwin it asks ps (`ps -o ucomm= -p <pid>`), which
// is the fake below, whose "x" is not on the allowlist either. It used to skip off
// Linux, because without procfs the read failed into the exit-1 "not found" branch;
// the BSD arm is what made darwin reachable. Every other GOOS still skips, since
// neither name source exists there. (-short is not the flag for it: -short means "do
// not start containers", and this starts none.)
func TestBlackboxPidModeNotAllowlisted(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("handlePid names a pid through /proc (Linux) or BSD ps (darwin)")
	}
	cfg := settings(t, `{"view":["definitely-not-our-comm"]}`)
	ps := fakePS(t, "echo x\n")
	ep, stop := startDaemon(t, cfg, ps)
	defer stop()
	// Our own pid's comm won't be among the granted names -> the grant refusal, exit 64,
	// naming the request rather than the process.
	_, stderr, rc := query(t, ep, map[string]any{"mode": "pid", "pid": os.Getpid()})
	if rc != 64 {
		t.Errorf("pid not granted rc=%d, want 64 (stderr=%q)", rc, stderr)
	}
	if !strings.Contains(string(stderr), "does not cover this call") ||
		!strings.Contains(string(stderr), "yolo request host-processes view <process names>") {
		t.Errorf("pid not granted stderr=%q, want the uncovered refusal", stderr)
	}
}

// TestBlackboxSettingsAreFrozenAtStart pins the freeze the ruling made
// (docs/reference/pack-system.md OQ-K3) for what is still a setting, `fields`.
//
// The old daemon re-read its config on every request, which let an AGENT widen its
// own allowlist mid-session with no launch and therefore no config-approval gate.
// The allowlist is now the grant block, re-read per request but written only by the
// gate and `yolo config apply` (grants.go; TestHostprocessesReadsOnlyItsGrantFile
// pins that half). The settings stay frozen: a file rewritten underneath a running
// daemon changes no setting until the jail restarts.
func TestBlackboxSettingsAreFrozenAtStart(t *testing.T) {
	withHostOS(t, "linux")
	dir := t.TempDir()
	path := writeSettings(t, dir, `{"view":["sway"],"fields":["pid"]}`)
	// Loaded once, exactly as Main does before it accepts a connection.
	cfg := LoadSettings(path)
	ps := fakePS(t, `echo "ARGS: $*"`+"\n")
	ep, stop := startDaemon(t, cfg, ps)
	defer stop()
	if out, _, rc := query(t, ep, map[string]any{"mode": "list"}); rc != 0 || string(out) != "ARGS: -o pid -C sway\n" {
		t.Fatalf("pre-edit rc=%d out=%q", rc, out)
	}
	// Widen the settings under the running daemon. The fields may not change.
	writeSettings(t, dir, `{"view":["sway"],"fields":["pid","args"]}`)
	out, stderr, rc := query(t, ep, map[string]any{"mode": "list"})
	if rc != 0 || string(out) != "ARGS: -o pid -C sway\n" {
		t.Fatalf("post-edit rc=%d out=%q stderr=%q — the settings are resolved once at "+
			"launch, so rewriting the file must NOT change a running daemon's fields",
			rc, out, stderr)
	}
	// Reloading is what a restart does, and it must pick the new value up — the
	// freeze is about the running process, not about the file being ignored.
	if reloaded := LoadSettings(path); !reflect.DeepEqual(reloaded.Fields, []string{"pid", "args"}) {
		t.Errorf("a fresh load did not see the edit: %v — the freeze must be the daemon "+
			"holding values, not the settings file being unread", reloaded.Fields)
	}
}

// psCalls returns the argument list of each exec the fake ps recorded, in order: the
// "$*" half of each psInvocationLog line, the script's own path being the other half.
func psCalls(fakePSDir string) []string {
	b, err := os.ReadFile(filepath.Join(fakePSDir, psInvocationLog))
	if err != nil {
		return nil
	}
	var calls []string
	for _, line := range strings.Split(strings.TrimRight(string(b), "\n"), "\n") {
		_, args, _ := strings.Cut(line, " ")
		calls = append(calls, args)
	}
	return calls
}

// TestBlackboxTreeMatchesAProcessBelowTheRoot is the Linux tree-mode regression: an
// allowlisted process that is NOT a child of pid 0 must be shown, with its children.
//
// It failed on 5bdac0a8d with only the header returned. --forest draws its glyphs
// inside the comm column, so the daemon, splitting each line on whitespace, read `\_`
// as the comm of every process below the root. The name now comes from
// /proc/<pid>/comm, which is why the allowlisted row here belongs to a REAL process
// (a sleep this test starts) while the forest around it is the fake's: the line says
// `\_ sleep` and only procfs can say the comm is "sleep".
func TestBlackboxTreeMatchesAProcessBelowTheRoot(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("GNU tree mode names a process through /proc/<pid>/comm; procfs is Linux-only")
	}
	withHostOS(t, "linux")
	sl := exec.Command("sleep", "60")
	if err := sl.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sl.Process.Kill(); _, _ = sl.Process.Wait() })
	pid := sl.Process.Pid

	header := "    PID    PPID COMMAND         COMMAND"
	root := "      1       0 init            /sbin/init"
	match := fmt.Sprintf("%7d       1  \\_ sleep         \\_ sleep 60", pid)
	// A descendant of the match. Its pid exists nowhere, so nothing but its PARENT
	// can have kept it.
	child := fmt.Sprintf("999999999 %7d      \\_ child        \\_ child", pid)
	other := "      7       1  \\_ bash          \\_ bash"
	dir := t.TempDir()
	forest := filepath.Join(dir, "forest.txt")
	if err := os.WriteFile(forest, []byte(strings.Join([]string{header, root, match, child, other}, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ps := fakePS(t, "cat "+shquote.Quote(forest)+"\n")
	ep, stop := startDaemon(t, settings(t, `{"view":["sleep"]}`), ps)
	defer stop()

	out, errOut, rc := query(t, ep, map[string]any{"mode": "tree"})
	want := strings.Join([]string{header, match, child}, "\n") + "\n"
	if rc != 0 || string(out) != want {
		t.Errorf("tree = rc %d\n%s\nwant rc 0\n%s\nstderr=%q — an allowlisted process below the "+
			"root must be matched by its /proc name, not by the --forest column", rc, out, want, errOut)
	}
}

// ── The BSD arm, driven on any platform against a fake ps ──────────────────────────
//
// withHostOS(t, "darwin") is the whole switch. These pin the argv BSD ps is given and
// the Go-side selection and tree drawing that replace GNU's -C and --forest; the same
// three modes against a REAL BSD ps are bsdps_darwin_test.go's, on check-macos.

// bsdFake is a fake BSD ps that answers the snapshot query with snapshot, the
// name-free pid listing taken before it (bsdPidListArgv) with the first field of every
// snapshot line, and every other query with other (shell code), recording each call.
func bsdFake(t *testing.T, snapshotArgs, snapshot, other string) string {
	t.Helper()
	var pids []string
	for _, line := range strings.Split(snapshot, "\n") {
		if f := strings.Fields(line); len(f) > 0 {
			pids = append(pids, f[0])
		}
	}
	return bsdFakeListing(t, strings.Join(pids, "\n")+"\n", snapshotArgs, snapshot, other)
}

// bsdFakeListing is bsdFake with the name-free listing GIVEN, for a snapshot carrying
// rows that a process name forged and the kernel's own pid list does not.
//
// The files are named through shquote.Quote: t.TempDir() is under $TMPDIR, which may
// hold a space, and a bare path in this shell text would then be two words.
func bsdFakeListing(t *testing.T, pids, snapshotArgs, snapshot, other string) string {
	t.Helper()
	dir := t.TempDir()
	snap := filepath.Join(dir, "snapshot.txt")
	listing := filepath.Join(dir, "pids.txt")
	if err := os.WriteFile(snap, []byte(snapshot), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(listing, []byte(pids), 0o644); err != nil {
		t.Fatal(err)
	}
	return fakePS(t, "case \"$*\" in\n"+
		"  '-ax -o pid=') cat "+shquote.Quote(listing)+" ;;\n"+
		"  '"+snapshotArgs+"') cat "+shquote.Quote(snap)+" ;;\n"+
		"  *) "+other+" ;;\n"+
		"esac\n")
}

// TestBlackboxBSDListModeSelectsInGo: the snapshot is matched against the allowlist in
// Go, and ONLY the matching pids reach the streamed ps, comma-joined, under the
// translated fields (comm -> ucomm). A name with spaces matches whole.
func TestBlackboxBSDListModeSelectsInGo(t *testing.T) {
	withHostOS(t, "darwin")
	cfg := settings(t, `{"view":["sway","waykeeper","Google Chrome He"],"fields":["pid","comm"]}`)
	ps := bsdFake(t, "-ax -o pid=,ucomm=",
		"  101 sway            \n  102 bash\n  103 waykeeper\n  104 Google Chrome He\n  105 swayidle\n",
		`echo "ARGS: $*"`)
	ep, stop := startDaemon(t, cfg, ps)
	defer stop()

	out, errOut, rc := query(t, ep, map[string]any{"mode": "list"})
	if want := "ARGS: -o pid,ucomm -p 101,103,104\n"; rc != 0 || string(out) != want {
		t.Errorf("BSD list = rc %d out %q, want rc 0 out %q\nstderr=%q\nps invocations: %s",
			rc, out, want, errOut, psInvocations(ps))
	}
	if calls := psCalls(ps); len(calls) != 3 || calls[0] != "-ax -o pid=" || calls[1] != "-ax -o pid=,ucomm=" {
		t.Errorf("BSD list ran %q, want the name-free listing, the snapshot and then the one streamed ps", calls)
	}
}

// TestBlackboxBSDListModeNoMatchIsHeaderAndExit1 keeps GNU's no-match answer: the
// column header and exit 1. The header is taken from a query about the DAEMON's own
// pid and its data row is dropped; with every header suppressed there is nothing to
// show, and the row, the daemon's, must not leak.
//
// A header query ps complained about is GNU's answer too: GNU `ps -o <fields> -C x`
// prints its own error for a field it does not know, so BSD list mode passes the
// header query's stderr on, and names the setting to correct when ps failed. That
// covers both shapes a field BSD ps rejects can take: no output at all, and the
// columns it did know with a warning about the rest.
func TestBlackboxBSDListModeNoMatchIsHeaderAndExit1(t *testing.T) {
	withHostOS(t, "darwin")
	for _, tc := range []struct {
		name, fields, other, want, wantErr string
	}{
		{"header", `["pid","comm"]`, `printf '  PID UCOMM\n%s yolo\n' 4242`, "  PID UCOMM\n", ""},
		{"suppressed", `["pid=","comm="]`, `printf '%s yolo\n' 4242`, "", ""},
		{"a field ps refused", `["pid","cmd"]`, `echo 'ps: cmd: keyword not found' >&2; exit 1`, "",
			"ps: cmd: keyword not found\n" + checkFields},
		{"a field ps dropped", `["pid","cmd"]`,
			`printf '  PID\n%s\n' 4242; echo 'ps: cmd: keyword not found' >&2; exit 1`, "  PID\n",
			"ps: cmd: keyword not found\n" + checkFields},
		// A warning from a ps that then succeeded is passed on, and is no reason to tell
		// anyone to edit their fields.
		{"a warning, and ps carried on", `["pid"]`, `printf '  PID\n%s\n' 4242; echo 'ps: a warning' >&2`,
			"  PID\n", "ps: a warning\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := settings(t, `{"view":["sway"],"fields":`+tc.fields+`}`)
			ps := bsdFake(t, "-ax -o pid=,ucomm=", "  102 bash\n", tc.other)
			ep, stop := startDaemon(t, cfg, ps)
			defer stop()
			out, errOut, rc := query(t, ep, map[string]any{"mode": "list"})
			if rc != 1 || string(out) != tc.want || string(errOut) != tc.wantErr {
				t.Errorf("no match = rc %d out %q err %q, want rc 1 out %q err %q",
					rc, out, errOut, tc.want, tc.wantErr)
			}
			calls := psCalls(ps)
			wantHeaderQuery := "-p " + strconv.Itoa(os.Getpid())
			if len(calls) != 3 || !strings.HasSuffix(calls[2], wantHeaderQuery) {
				t.Errorf("header query = %q, want one ending %q, the daemon's own pid", calls, wantHeaderQuery)
			}
		})
	}
}

// TestBlackboxBSDListModeSnapshotFailureIsSaid: `ps -ax` lists the daemon itself, so a
// failing ps that listed nothing is reported with its own stderr rather than turned
// into a silent exit 1.
func TestBlackboxBSDListModeSnapshotFailureIsSaid(t *testing.T) {
	withHostOS(t, "darwin")
	ps := fakePS(t, "echo 'ps: boom' >&2\nexit 1\n")
	ep, stop := startDaemon(t, settings(t, `{"view":["sway"]}`), ps)
	defer stop()
	_, errOut, rc := query(t, ep, map[string]any{"mode": "list"})
	for _, want := range []string{"list mode failed", "ps: boom", "yolo check"} {
		if rc != 1 || !strings.Contains(string(errOut), want) {
			t.Errorf("failed snapshot = rc %d stderr %q, want rc 1 and %q: the failure, ps's "+
				"own words and the next step", rc, errOut, want)
		}
	}
}

// TestBlackboxBSDPidMode: the name comes from `ps -o ucomm= -p <pid>`, and the pid is
// one procfs has never heard of — on Linux /proc/999999999 cannot exist (pid_max is far
// below it), so a pass here is the BSD arm answering, never /proc.
func TestBlackboxBSDPidMode(t *testing.T) {
	withHostOS(t, "darwin")
	const pid = 999999999
	lookup := "-o ucomm= -p 999999999"
	// A name the grant does not cover is refused without being said (grants.go).
	notCovered := loopholegrant.Refusal{Client: "yolo-ps", Pack: "host-processes",
		Access: "see host processes", Kind: "view", ValueNoun: "process names",
		Standing: loopholegrant.Granted}.Text()
	for _, tc := range []struct {
		name, answer   string
		rc             int
		stdout, stderr string
	}{
		{"allowlisted", `printf 'sway            \n'`, 0, "ARGS: -o pid,ucomm,args -p 999999999\n", ""},
		{"not granted", `echo bash`, 64, "", notCovered},
		{"not found", `exit 1`, 1, "", "pid 999999999 not found\n"},
		// A ps that REFUSED the lookup is not an absent pid: it says so, in ps's own words,
		// and names the next step, as list mode does for a snapshot that listed nothing.
		{"ps refused the lookup", `echo 'ps: ucomm: keyword not found' >&2; exit 1`, 1, "",
			"pid mode failed: ['ps', '-o', 'ucomm=', '-p', '999999999'] exited 1 without listing a " +
				"process: ps: ucomm: keyword not found\n" + checkHostPS},
		// BSD ps prints ucomm raw, so a file name holding a newline prints two lines. The
		// name is ALL of them: its first line alone would be a name the process does not
		// have, here a granted one.
		{"newline in the name", `printf 'sway\nx               \n'`, 64, "", notCovered},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// The lookup gets tc.answer; the streamed query echoes its argv.
			ps := fakePS(t, "case \"$*\" in\n  '"+lookup+"') "+tc.answer+" ;;\n  *) echo \"ARGS: $*\" ;;\nesac\n")
			cfg := settings(t, `{"view":["sway"],"fields":["pid","comm","args"]}`)
			ep, stop := startDaemon(t, cfg, ps)
			defer stop()
			out, errOut, rc := query(t, ep, map[string]any{"mode": "pid", "pid": pid})
			if rc != tc.rc || string(out) != tc.stdout || string(errOut) != tc.stderr {
				t.Errorf("pid mode = rc %d out %q err %q, want rc %d out %q err %q\nps invocations: %s",
					rc, out, errOut, tc.rc, tc.stdout, tc.stderr, psInvocations(ps))
			}
			if calls := psCalls(ps); len(calls) == 0 || calls[0] != lookup {
				t.Errorf("first ps = %q, want the ucomm lookup %q", calls, lookup)
			}
		})
	}
}

// TestBlackboxBSDTreeBuildsTheForest pins the BSD tree byte for byte: kept = the
// allowlisted process and every descendant; rows in tree order with --forest's glyphs
// on both name columns; args from ONE query naming exactly the kept pids; a kept
// process that vanished before that query keeps its row as `(ucomm)`.
func TestBlackboxBSDTreeBuildsTheForest(t *testing.T) {
	withHostOS(t, "darwin")
	snapshot := "" +
		"    1     0 launchd\n" +
		"  100     1 sway\n" +
		"  101   100 waybar\n" +
		"  102   101 waybar-helper\n" +
		"  103   100 foot\n" +
		"  104   103 bash\n" +
		"  200     1 Google Chrome He\n" +
		"  201   200 Google Chrome He\n" +
		"  300     1 bash\n"
	args := `printf '  100 sway --my-config\n  101 waybar -c x\n  103 foot\n  104 -bash\n'`
	ps := bsdFake(t, "-ax -o pid=,ppid=,ucomm=", snapshot, args)
	ep, stop := startDaemon(t, settings(t, `{"view":["sway"]}`), ps)
	defer stop()

	out, errOut, rc := query(t, ep, map[string]any{"mode": "tree"})
	want := "" +
		"PID PPID UCOMM                 ARGS\n" +
		"100    1 sway                  sway --my-config\n" +
		"101  100  \\_ waybar             \\_ waybar -c x\n" +
		"102  101  |   \\_ waybar-helper  |   \\_ (waybar-helper)\n" +
		"103  100  \\_ foot               \\_ foot\n" +
		"104  103      \\_ bash               \\_ -bash\n"
	if rc != 0 || string(out) != want {
		t.Errorf("BSD tree = rc %d\n%s\nwant rc 0\n%s\nstderr=%q\nps invocations: %s",
			rc, out, want, errOut, psInvocations(ps))
	}
	calls := psCalls(ps)
	if wantCalls := []string{"-ax -o pid=", "-ax -o pid=,ppid=,ucomm=", "-o pid=,args= -p 100,101,102,103,104"}; !reflect.DeepEqual(calls, wantCalls) {
		t.Errorf("BSD tree ran %q, want %q — args are asked for the kept pids and no others", calls, wantCalls)
	}
}

// TestBlackboxBSDTreeEdges: no match is the header and exit 0 with no args query (GNU's
// kept list is the header alone), and an empty snapshot from a failing ps is exit 0 with
// no output, as TestBlackboxTreeNonzeroEmptyExit0 pins for GNU.
func TestBlackboxBSDTreeEdges(t *testing.T) {
	withHostOS(t, "darwin")
	t.Run("no match", func(t *testing.T) {
		ps := bsdFake(t, "-ax -o pid=,ppid=,ucomm=", "    1     0 launchd\n  300     1 bash\n", "echo unexpected")
		ep, stop := startDaemon(t, settings(t, `{"view":["sway"]}`), ps)
		defer stop()
		out, _, rc := query(t, ep, map[string]any{"mode": "tree"})
		if rc != 0 || string(out) != "PID PPID UCOMM ARGS\n" {
			t.Errorf("no match = rc %d out %q, want rc 0 and the header alone", rc, out)
		}
		if calls := psCalls(ps); len(calls) != 2 {
			t.Errorf("no match ran %q, want the name-free listing and the snapshot alone", calls)
		}
	})
	t.Run("empty snapshot", func(t *testing.T) {
		ps := fakePS(t, "exit 1\n")
		ep, stop := startDaemon(t, settings(t, `{"view":["sway"]}`), ps)
		defer stop()
		out, errOut, rc := query(t, ep, map[string]any{"mode": "tree"})
		if rc != 0 || len(out) != 0 || len(errOut) != 0 {
			t.Errorf("empty snapshot = rc %d out %q err %q, want rc 0 and nothing", rc, out, errOut)
		}
	})
}

// TestBlackboxBSDWithNoPSSaysWhatToDo: when the BSD arm cannot run ps at all, every
// mode fails with exit 1, says so, and names the next step, `yolo check` on the host,
// whose self-check asks the same ps the same question.
func TestBlackboxBSDWithNoPSSaysWhatToDo(t *testing.T) {
	withHostOS(t, "darwin")
	t.Setenv("PATH", t.TempDir())
	ep, stop := startDaemon(t, settings(t, `{"view":["sway"]}`), "")
	defer stop()
	for _, req := range []map[string]any{{"mode": "list"}, {"mode": "pid", "pid": 1}, {"mode": "tree"}} {
		_, errOut, rc := query(t, ep, req)
		want := req["mode"].(string) + " mode failed: "
		if rc != 1 || !strings.HasPrefix(string(errOut), want) || !strings.Contains(string(errOut), "`yolo check` on the host") {
			t.Errorf("%v with no ps = rc %d stderr %q, want rc 1, %q and the next step", req, rc, errOut, want)
		}
	}
}

// vanishAfter makes the fake ps in fakePSDir delete itself once it has answered the
// query whose arguments are args, and leaves PATH holding that fake and the two tools
// it runs and nothing else, so every later query finds no ps at all. The daemon must
// be started with an empty fakePSDir afterwards, so startDaemon leaves this PATH alone.
func vanishAfter(t *testing.T, fakePSDir, args string) {
	t.Helper()
	thenGone := "case \"$*\" in\n  '" + args + "') rm -f \"$0\" ;;\nesac\n"
	script := filepath.Join(fakePSDir, "ps")
	b, err := os.ReadFile(script)
	if err != nil {
		t.Fatal(err)
	}
	// Appended, so it runs after the case statement has printed its answer.
	if err := os.WriteFile(script, append(b, thenGone...), 0o755); err != nil {
		t.Fatal(err)
	}
	tools := t.TempDir()
	for _, tool := range []string{"cat", "rm"} {
		real, err := exec.LookPath(tool)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(real, filepath.Join(tools, tool)); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", fakePSDir+":"+tools)
}

// TestBlackboxBSDTreeArgsFailureSaysWhatToDo: the BSD tree's second ps, the args query,
// names the same next step when it cannot start. The fake deletes itself once it has
// answered the snapshot, so that query finds no ps.
func TestBlackboxBSDTreeArgsFailureSaysWhatToDo(t *testing.T) {
	withHostOS(t, "darwin")
	ps := bsdFake(t, "-ax -o pid=,ppid=,ucomm=", "    1     0 launchd\n  100     1 sway\n", "echo unexpected")
	vanishAfter(t, ps, "-ax -o pid=,ppid=,ucomm=")
	ep, stop := startDaemon(t, settings(t, `{"view":["sway"]}`), "")
	defer stop()
	_, errOut, rc := query(t, ep, map[string]any{"mode": "tree"})
	if rc != 1 || !strings.HasPrefix(string(errOut), "tree mode failed: ") ||
		!strings.Contains(string(errOut), "`yolo check` on the host") {
		t.Errorf("BSD tree whose args query finds no ps = rc %d stderr %q, want rc 1, the failure "+
			"and the next step\nps invocations: %s", rc, errOut, psInvocations(ps))
	}
}

// TestBlackboxBSDListHeaderQueryFailureSaysWhatToDo: a list that matched nothing asks
// ps for the column header, and a ps that cannot start by then is said, with the next
// step, rather than turned into a bare exit 1 that looks like an empty match.
func TestBlackboxBSDListHeaderQueryFailureSaysWhatToDo(t *testing.T) {
	withHostOS(t, "darwin")
	ps := bsdFake(t, "-ax -o pid=,ucomm=", "  102 bash\n", "echo unexpected")
	vanishAfter(t, ps, "-ax -o pid=,ucomm=")
	ep, stop := startDaemon(t, settings(t, `{"view":["sway"],"fields":["pid"]}`), "")
	defer stop()
	out, errOut, rc := query(t, ep, map[string]any{"mode": "list"})
	if rc != 1 || len(out) != 0 || !strings.HasPrefix(string(errOut), "list mode failed: ") ||
		!strings.HasSuffix(string(errOut), checkHostPS) {
		t.Errorf("BSD no-match whose header query finds no ps = rc %d out %q stderr %q, want rc 1, "+
			"no output, the failure and the next step\nps invocations: %s", rc, out, errOut, psInvocations(ps))
	}
}

// withTreeDeadline gives the daemon this test starts a tree deadline of secs, restoring
// the production 15 on cleanup. Like withHostOS it must run BEFORE startDaemon, because
// BuildHandler reads the deadline once.
func withTreeDeadline(t *testing.T, secs int) {
	t.Helper()
	prev := treeDeadlineSeconds
	treeDeadlineSeconds = secs
	t.Cleanup(func() { treeDeadlineSeconds = prev })
}

// TestBlackboxTreeDeadlineKeepsTheFrozenMessage drives tree mode to its deadline through
// the production call sites, on both dialects: stderr is exactly the frozen
// "tree mode failed: Command '<argv>' timed out after N seconds", naming the ps that was
// running when the deadline passed, with nothing appended, and the exit is 1. Only the
// formatter was pinned before, so a call site could pass the wrong deadline, or lose the
// timeout's own error, with the package green.
//
// The deadline is shortened here (15 in production, which
// TestTimeoutMessagesKeepTheFrozenForm pins) and the fake ps outlives it with an exec'd
// sleep, which the deadline's kill ends at once. A call site timing out on a longer
// deadline than it names therefore outwaits the sleep and answers rc 0 instead. A BSD
// case that must get past earlier ps runs first gets 2 seconds, so a loaded machine
// spawning those runs slowly does not move the deadline onto the wrong one.
func TestBlackboxTreeDeadlineKeepsTheFrozenMessage(t *testing.T) {
	const hang = "exec sleep 5"
	for _, tc := range []struct {
		name, goos string
		secs       int
		ps         func(t *testing.T) string
		argv       string
	}{
		{"gnu", "linux", 1, func(t *testing.T) string { return fakePS(t, hang+"\n") },
			"['ps', '-eo', 'pid,ppid,comm,args', '--forest']"},
		{"bsd pid listing", "darwin", 1, func(t *testing.T) string {
			return fakePS(t, "case \"$*\" in\n  '-ax -o pid=') "+hang+" ;;\nesac\n")
		}, "['ps', '-ax', '-o', 'pid=']"},
		{"bsd snapshot", "darwin", 2, func(t *testing.T) string {
			return fakePS(t, "case \"$*\" in\n  '-ax -o pid=') echo 100 ;;\n  *) "+hang+" ;;\nesac\n")
		}, "['ps', '-ax', '-o', 'pid=,ppid=,ucomm=']"},
		{"bsd args query", "darwin", 2, func(t *testing.T) string {
			return bsdFake(t, "-ax -o pid=,ppid=,ucomm=", "  100     1 sway\n", hang)
		}, "['ps', '-o', 'pid=,args=', '-p', '100']"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			withHostOS(t, tc.goos)
			withTreeDeadline(t, tc.secs)
			ps := tc.ps(t)
			ep, stop := startDaemon(t, settings(t, `{"view":["sway"]}`), ps)
			defer stop()
			out, errOut, rc := query(t, ep, map[string]any{"mode": "tree"})
			want := "tree mode failed: Command '" + tc.argv + "' timed out after " + strconv.Itoa(tc.secs) + " seconds\n"
			if rc != 1 || len(out) != 0 || string(errOut) != want {
				t.Errorf("tree at its deadline = rc %d out %q stderr %q, want rc 1, no output and %q\nps invocations: %s",
					rc, out, errOut, want, psInvocations(ps))
			}
		})
	}
}

// TestBlackboxTreeWithNoPSSaysWhatToDo is the GNU twin of the tree case above: a tree
// whose ps cannot be started names the same next step. (List and pid mode stream their
// ps through hostservice, which words its own spawn failure.)
func TestBlackboxTreeWithNoPSSaysWhatToDo(t *testing.T) {
	withHostOS(t, "linux")
	t.Setenv("PATH", t.TempDir())
	ep, stop := startDaemon(t, settings(t, `{"view":["sway"]}`), "")
	defer stop()
	_, errOut, rc := query(t, ep, map[string]any{"mode": "tree"})
	if rc != 1 || !strings.HasPrefix(string(errOut), "tree mode failed: ") ||
		!strings.Contains(string(errOut), "`yolo check` on the host") {
		t.Errorf("GNU tree with no ps = rc %d stderr %q, want rc 1, the failure and the next step", rc, errOut)
	}
}

// TestBlackboxBSDForgedRowsSelectNothing is the regression for a process name that
// writes rows into a BSD snapshot. BSD ps prints ucomm RAW (adv_cmds print.c, ucomm()),
// and darwin takes it from the executable's file name, which may hold a newline: a
// process run from a file named "a\n600 sway" prints a second line that claims pid 600
// is called sway. On macos-user the agent's own processes are in the host's `ps -ax`, so
// without this defense it could have the host stream any process's command line, the
// very thing Seatbelt denies it. Each case failed on ebd1ce7cf by selecting the forged
// pid. The secret-holder's pid must reach no ps the daemon runs after the snapshot; it
// is above every kernel's pid ceiling, so it can never be the daemon's own.
func TestBlackboxBSDForgedRowsSelectNothing(t *testing.T) {
	withHostOS(t, "darwin")
	for _, tc := range []struct {
		name, mode, snapshotArgs, pids, snapshot, want string
		rc                                             int
		victim                                         string
	}{
		{
			// pid 9000600 is on two rows. The kernel holds a pid once, so one is forged.
			name: "list, a second row for a live pid", mode: "list", snapshotArgs: "-ax -o pid=,ucomm=",
			pids:     "1\n500\n9000600\n",
			snapshot: "    1 launchd\n  500 a\n9000600 sway       \n  9000600 secret-holder\n",
			rc:       1, victim: "9000600",
		},
		{
			// pid 9000700 is on one row, but no process held it when the name-free listing
			// ran: whatever is born at 9000700 before the next ps would be shown.
			name: "list, a row for a pid nobody holds", mode: "list", snapshotArgs: "-ax -o pid=,ucomm=",
			pids:     "1\n500\n",
			snapshot: "    1 launchd\n  500 a\n9000700 sway       \n",
			rc:       1, victim: "9000700",
		},
		{
			// The forged row renames launchd, so every process on the machine would be
			// kept as its descendant and have its args asked for.
			name: "tree, a second row for launchd", mode: "tree", snapshotArgs: "-ax -o pid=,ppid=,ucomm=",
			pids:     "1\n400\n500\n9000600\n",
			snapshot: "    1     0 launchd\n  400     1 zsh\n  500   400 a\n1 0 sway      \n  9000600     1 secret-holder\n",
			want:     "PID PPID UCOMM ARGS\n", victim: "9000600",
		},
		{
			name: "tree, a row for a pid nobody holds", mode: "tree", snapshotArgs: "-ax -o pid=,ppid=,ucomm=",
			pids:     "1\n500\n",
			snapshot: "    1     0 launchd\n  500     1 a\n9000700 1 sway      \n",
			want:     "PID PPID UCOMM ARGS\n", victim: "9000700",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Every later query answers as if the victim existed, with its secret.
			ps := bsdFakeListing(t, tc.pids, tc.snapshotArgs, tc.snapshot,
				`printf '  PID UCOMM\n  '`+tc.victim+`' secret-holder --token=hunter2\n'`)
			ep, stop := startDaemon(t, settings(t, `{"view":["sway"]}`), ps)
			defer stop()
			out, errOut, rc := query(t, ep, map[string]any{"mode": tc.mode})
			if rc != tc.rc || strings.Contains(string(out), "hunter2") || (tc.mode == "tree" && string(out) != tc.want) {
				t.Errorf("%s = rc %d out %q (stderr=%q), want rc %d and no forged pid shown",
					tc.mode, rc, out, errOut, tc.rc)
			}
			calls := psCalls(ps)
			if len(calls) < 2 || calls[0] != "-ax -o pid=" || calls[1] != tc.snapshotArgs {
				t.Errorf("ps ran %q, want the name-free listing and then the snapshot", calls)
			}
			for _, c := range calls[min(2, len(calls)):] {
				for _, tok := range strings.FieldsFunc(c, func(r rune) bool { return r == ' ' || r == ',' }) {
					if tok == tc.victim {
						t.Errorf("ps was asked about the forged pid %s: %q", tc.victim, c)
					}
				}
			}
		})
	}
}

// TestBlackboxBSDListModeMatchesLongNamesAsGNUDoes: GNU list mode's -C matches a name of
// 15 bytes or more on its first 15 (procps-ng 4.0.7, measured 2026-10-04), so the BSD
// list compares the first 15 bytes of both names. The full program name, the 15 bytes a
// Linux ps shows and the 16 a Mac's ps shows all find `chrome-devtools-mcp`, whose ucomm
// is `chrome-devtools-`; a shorter name still matches whole (`sway` is not `swayidle`).
func TestBlackboxBSDListModeMatchesLongNamesAsGNUDoes(t *testing.T) {
	withHostOS(t, "darwin")
	snapshot := "  101 chrome-devtools-\n  102 chrome-devtools\n  103 chrome-devtoolX\n  104 swayidle\n  105 sway\n"
	for _, tc := range []struct{ name, granted, pids string }{
		{"the full name", `"chrome-devtools-mcp"`, "101,102"},
		{"what Linux shows", `"chrome-devtools"`, "101,102"},
		{"what a Mac shows", `"chrome-devtools-"`, "101,102"},
		{"a short name is whole", `"sway"`, "105"},
		{"fourteen bytes is whole", `"chrome-devtool"`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ps := bsdFake(t, "-ax -o pid=,ucomm=", snapshot, `echo "ARGS: $*"`)
			ep, stop := startDaemon(t, settings(t, `{"view":[`+tc.granted+`],"fields":["pid"]}`), ps)
			defer stop()
			out, errOut, rc := query(t, ep, map[string]any{"mode": "list"})
			if tc.pids == "" {
				if rc != 1 {
					t.Errorf("list %s = rc %d out %q, want rc 1 (no match)", tc.granted, rc, out)
				}
				return
			}
			if want := "ARGS: -o pid -p " + tc.pids + "\n"; rc != 0 || string(out) != want {
				t.Errorf("list %s = rc %d out %q (stderr=%q), want rc 0 out %q", tc.granted, rc, out, errOut, want)
			}
		})
	}
}

// ── --wide and --format json (YP-D2, YP-D3, YP-D4) ─────────────────────────────────

// answerPS is a fake ps that answers each query whose argv ("$*") is a key of answers with
// that text, and records the rest as "ARGS: …" so an unexpected query shows in the output.
func answerPS(t *testing.T, answers map[string]string) string {
	t.Helper()
	var b strings.Builder
	b.WriteString("case \"$*\" in\n")
	for args, out := range answers {
		b.WriteString("  " + shquote.Quote(args) + ") printf '%s' " + shquote.Quote(out) + " ;;\n")
	}
	b.WriteString("  *) echo \"UNEXPECTED: $*\" ;;\nesac\n")
	return fakePS(t, b.String())
}

// runningProc starts a process of the named program and returns its pid, so a GNU arm
// that names a pid through /proc/<pid>/comm sees a real one.
func runningProc(t *testing.T, name string, args ...string) int {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("GNU arm names a pid through /proc/<pid>/comm; procfs is Linux-only")
	}
	c := exec.Command(name, args...)
	if name == "cat" {
		c.Stdin = nil
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		c.Stdin = r
		t.Cleanup(func() { w.Close(); r.Close() })
	}
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Process.Kill(); _, _ = c.Process.Wait() })
	return c.Process.Pid
}

func TestBlackboxInvalidFormatOrWideExits2(t *testing.T) {
	withHostOS(t, "linux")
	ps := fakePS(t, "echo \"ARGS: $*\"\n")
	ep, stop := startDaemon(t, settings(t, `{"view":["sway"],"fields":["pid"]}`), ps)
	defer stop()
	for _, tc := range []struct {
		name string
		req  map[string]any
		want string
	}{
		{"unknown format", map[string]any{"mode": "list", "format": "yaml"}, "unknown format: 'yaml' (expected \"table\" or \"json\")\n"},
		{"numeric format", map[string]any{"mode": "list", "format": 5}, "unknown format: '5' (expected \"table\" or \"json\")\n"},
		{"boolean format", map[string]any{"mode": "tree", "format": true}, "unknown format: 'True' (expected \"table\" or \"json\")\n"},
		{"string wide", map[string]any{"mode": "list", "wide": "yes"}, "invalid wide: 'yes' (expected true or false)\n"},
		{"numeric wide", map[string]any{"mode": "pid", "pid": 1, "wide": 1}, "invalid wide: '1' (expected true or false)\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, errOut, rc := query(t, ep, tc.req)
			if rc != 2 || len(out) != 0 || string(errOut) != tc.want {
				t.Errorf("rc %d out %q err %q, want rc 2, no stdout, err %q", rc, out, errOut, tc.want)
			}
		})
	}
	if calls := psCalls(ps); len(calls) != 0 {
		t.Errorf("a rejected request ran ps: %q", calls)
	}
}

// TestBlackboxDefaultFormatSpellingsAreTheDefaultTable: absent, null, "" and "table" are
// one request, and so are absent, null and false for "wide".
func TestBlackboxDefaultFormatSpellingsAreTheDefaultTable(t *testing.T) {
	withHostOS(t, "linux")
	ps := fakePS(t, "echo \"ARGS: $*\"\n")
	ep, stop := startDaemon(t, settings(t, `{"view":["sway"],"fields":["pid","args","comm"]}`), ps)
	defer stop()
	for _, extra := range []map[string]any{
		{}, {"format": nil}, {"format": ""}, {"format": "table"}, {"wide": nil}, {"wide": false},
	} {
		req := map[string]any{"mode": "list"}
		for k, v := range extra {
			req[k] = v
		}
		out, _, rc := query(t, ep, req)
		if want := "ARGS: -o pid,args,comm -C sway\n"; rc != 0 || string(out) != want {
			t.Errorf("%v = rc %d out %q, want the unchanged table %q", extra, rc, out, want)
		}
	}
}

func TestBlackboxWideTableGNU(t *testing.T) {
	withHostOS(t, "linux")
	ps := fakePS(t, "echo \"ARGS: $*\"\n")
	ep, stop := startDaemon(t, settings(t, `{"view":["sleep"],"fields":["pid","args=CMD","comm","etime"]}`), ps)
	defer stop()

	out, errOut, rc := query(t, ep, map[string]any{"mode": "list", "wide": true})
	if want := "ARGS: -ww -o pid,comm,etime,args=CMD -C sleep\n"; rc != 0 || string(out) != want {
		t.Errorf("wide list = rc %d out %q (stderr=%q), want %q", rc, out, errOut, want)
	}

	out, errOut, rc = query(t, ep, map[string]any{"mode": "tree", "wide": true})
	if rc != 0 {
		t.Errorf("wide tree = rc %d out %q (stderr=%q)", rc, out, errOut)
	}
	out, errOut, rc = query(t, ep, map[string]any{"mode": "tree"})
	if rc != 0 {
		t.Errorf("tree = rc %d out %q (stderr=%q)", rc, out, errOut)
	}
	calls := psCalls(ps)
	if got := calls[len(calls)-2]; got != "-ww -eo pid,ppid,comm,args --forest" {
		t.Errorf("wide tree ran %q, want -ww added", got)
	}
	if got := calls[len(calls)-1]; got != "-eo pid,ppid,comm,args --forest" {
		t.Errorf("default tree ran %q, want the frozen argv", got)
	}
	if !reflect.DeepEqual(gnuTreeArgv, []string{"ps", "-eo", "pid,ppid,comm,args", "--forest"}) {
		t.Errorf("gnuTreeArgv was mutated: %q", gnuTreeArgv)
	}
}

func TestBlackboxWideTablePidGNU(t *testing.T) {
	withHostOS(t, "linux")
	pid := runningProc(t, "sleep", "60")
	ps := fakePS(t, "echo \"ARGS: $*\"\n")
	ep, stop := startDaemon(t, settings(t, `{"view":["sleep"],"fields":["pid","command","comm"]}`), ps)
	defer stop()
	out, errOut, rc := query(t, ep, map[string]any{"mode": "pid", "pid": pid, "wide": true})
	if want := fmt.Sprintf("ARGS: -ww -o pid,comm,command -p %d\n", pid); rc != 0 || string(out) != want {
		t.Errorf("wide pid = rc %d out %q (stderr=%q), want %q", rc, out, errOut, want)
	}
}

func TestBlackboxWideTableBSD(t *testing.T) {
	withHostOS(t, "darwin")
	ps := bsdFake(t, "-ax -o pid=,ucomm=", "  101 sway\n", `echo "ARGS: $*"`)
	ep, stop := startDaemon(t, settings(t, `{"view":["sway"],"fields":["pid","args","comm"]}`), ps)
	defer stop()
	out, errOut, rc := query(t, ep, map[string]any{"mode": "list", "wide": true})
	if want := "ARGS: -ww -o pid,ucomm,args -p 101\n"; rc != 0 || string(out) != want {
		t.Errorf("BSD wide list = rc %d out %q (stderr=%q), want %q", rc, out, errOut, want)
	}

	tree := bsdFake(t, "-ax -o pid=,ppid=,ucomm=", "    1     0 launchd\n  101     1 sway\n",
		"printf '  101 sway --config /a/very/long/path\\n'")
	ep2, stop2 := startDaemon(t, settings(t, `{"view":["sway"]}`), tree)
	defer stop2()
	out, errOut, rc = query(t, ep2, map[string]any{"mode": "tree", "wide": true})
	if rc != 0 || !strings.Contains(string(out), "sway --config /a/very/long/path") {
		t.Errorf("BSD wide tree = rc %d out %q (stderr=%q)", rc, out, errOut)
	}
	calls := psCalls(tree)
	if got := calls[len(calls)-1]; got != "-ww -o pid=,args= -p 101" {
		t.Errorf("BSD wide tree args query = %q, want -ww added", got)
	}
}

// The GNU JSON list: names from the fallback ps (the pids here are not in /proc), args
// and scalars from their own queries. A pid the args query no longer knows is left out.
func TestBlackboxJSONListGNU(t *testing.T) {
	withHostOS(t, "linux")
	ps := answerPS(t, map[string]string{
		"-o pid= -C sway -C sway-bar":                                          " 999999991\n 999999992\n 999999993\n",
		"-ww -o pid=,comm= -p 999999991,999999992,999999993":                   "999999991 sway\n999999992 sway bar\n999999993 sway\n",
		"-ww -o pid=,args= -p 999999991,999999992,999999993":                   "999999991 sway --config \"a b\" <x> & y\n999999992 sway bar -c  two  spaces\n",
		"-ww -o pid=,etime=,%cpu=,%mem=,rss= -p 999999991,999999992,999999993": " 999999991 01:26 0.5 1.25 2048\n 999999992 2-02:05:46 10.0 0.0 12\n 999999993 00:01 0.0 0.0 1\n",
	})
	ep, stop := startDaemon(t, settings(t, `{"view":["sway","sway-bar"]}`), ps)
	defer stop()
	out, errOut, rc := query(t, ep, map[string]any{"mode": "list", "format": "json"})
	want := `[{"pid":999999991,"comm":"sway","args":"sway --config \"a b\" <x> & y","elapsed":"01:26","cpu_pct":0.5,"mem_pct":1.25,"rss_kb":2048},` +
		`{"pid":999999992,"comm":"sway bar","args":"sway bar -c  two  spaces","elapsed":"2-02:05:46","cpu_pct":10,"mem_pct":0,"rss_kb":12}]` + "\n"
	if rc != 0 || string(out) != want {
		t.Errorf("JSON list = rc %d\n%s\nwant\n%s\nstderr=%q\nps: %s", rc, out, want, errOut, psInvocations(ps))
	}
	if !json.Valid(out) {
		t.Errorf("output is not valid JSON: %q", out)
	}
}

// settings.fields narrows the keys, header suffixes are stripped, an unknown keyword is
// omitted, and a query for a dropped column is never run.
func TestBlackboxJSONListNarrowedByFields(t *testing.T) {
	withHostOS(t, "linux")
	ps := answerPS(t, map[string]string{
		"-o pid= -C sway":                      "999999991\n",
		"-ww -o pid=,comm= -p 999999991":       "999999991 sway\n",
		"-ww -o pid=,ppid=,%cpu= -p 999999991": "999999991 7 3.5\n",
	})
	ep, stop := startDaemon(t, settings(t, `{"view":["sway"],"fields":["pid","comm=NAME","pcpu","ppid","vsz"]}`), ps)
	defer stop()
	out, errOut, rc := query(t, ep, map[string]any{"mode": "list", "format": "json", "wide": true})
	want := `[{"pid":999999991,"ppid":7,"comm":"sway","cpu_pct":3.5}]` + "\n"
	if rc != 0 || string(out) != want {
		t.Errorf("narrowed JSON list = rc %d out %q, want %q\nstderr=%q\nps: %s", rc, out, want, errOut, psInvocations(ps))
	}
}

func TestBlackboxJSONListNoMatchIsEmptyArrayExit1(t *testing.T) {
	for _, goos := range []string{"linux", "darwin"} {
		t.Run(goos, func(t *testing.T) {
			withHostOS(t, goos)
			ps := bsdFake(t, "-ax -o pid=,ucomm=", "  1 launchd\n", "exit 1")
			ep, stop := startDaemon(t, settings(t, `{"view":["sway"]}`), ps)
			defer stop()
			out, errOut, rc := query(t, ep, map[string]any{"mode": "list", "format": "json"})
			if rc != 1 || string(out) != "[]\n" {
				t.Errorf("no match = rc %d out %q (stderr=%q), want rc 1 out \"[]\\n\"", rc, out, errOut)
			}
		})
	}
}

// A pid listed by the identity query that has exited by the args query leaves the list.
func TestBlackboxJSONListVanishedPidIsOmitted(t *testing.T) {
	withHostOS(t, "linux")
	ps := answerPS(t, map[string]string{
		"-o pid= -C sway":                          "999999991\n999999992\n",
		"-ww -o pid=,comm= -p 999999991,999999992": "999999991 sway\n999999992 sway\n",
		"-ww -o pid=,args= -p 999999991,999999992": "999999992 sway -x\n",
	})
	ep, stop := startDaemon(t, settings(t, `{"view":["sway"],"fields":["pid","comm","args"]}`), ps)
	defer stop()
	out, errOut, rc := query(t, ep, map[string]any{"mode": "list", "format": "json"})
	if want := `[{"pid":999999992,"comm":"sway","args":"sway -x"}]` + "\n"; rc != 0 || string(out) != want {
		t.Errorf("vanished = rc %d out %q (stderr=%q), want %q", rc, out, errOut, want)
	}
}

func TestBlackboxJSONPidGNU(t *testing.T) {
	withHostOS(t, "linux")
	pid := runningProc(t, "sleep", "60")
	p := strconv.Itoa(pid)
	ps := answerPS(t, map[string]string{
		"-ww -o pid=,args= -p " + p:                   p + " sleep 60 <&>\n",
		"-ww -o pid=,etime=,%cpu=,%mem=,rss= -p " + p: p + " 00:05 0.0 0.1 900\n",
	})
	ep, stop := startDaemon(t, settings(t, `{"view":["sleep"]}`), ps)
	defer stop()

	out, errOut, rc := query(t, ep, map[string]any{"mode": "pid", "pid": pid, "format": "json"})
	want := fmt.Sprintf(`{"pid":%d,"comm":"sleep","args":"sleep 60 <&>","elapsed":"00:05","cpu_pct":0,"mem_pct":0.1,"rss_kb":900}`+"\n", pid)
	if rc != 0 || string(out) != want {
		t.Errorf("JSON pid = rc %d out %q (stderr=%q), want %q", rc, out, errOut, want)
	}

	// Absent.
	out, errOut, rc = query(t, ep, map[string]any{"mode": "pid", "pid": 999999999, "format": "json"})
	if rc != 1 || len(out) != 0 || string(errOut) != "pid 999999999 not found\n" {
		t.Errorf("absent pid = rc %d out %q err %q", rc, out, errOut)
	}
}

func TestBlackboxJSONPidVanishedAndUngranted(t *testing.T) {
	withHostOS(t, "linux")
	pid := runningProc(t, "sleep", "60")
	p := strconv.Itoa(pid)
	// The args query no longer knows the pid.
	ps := answerPS(t, map[string]string{"-ww -o pid=,args= -p " + p: ""})
	ep, stop := startDaemon(t, settings(t, `{"view":["sleep"],"fields":["pid","args"]}`), ps)
	defer stop()
	out, errOut, rc := query(t, ep, map[string]any{"mode": "pid", "pid": pid, "format": "json"})
	if rc != 1 || len(out) != 0 || string(errOut) != "pid "+p+" not found\n" {
		t.Errorf("vanished pid = rc %d out %q err %q", rc, out, errOut)
	}

	ep2, stop2 := startDaemon(t, settings(t, `{"view":["bash-not-sleep"]}`), ps)
	defer stop2()
	out, errOut, rc = query(t, ep2, map[string]any{"mode": "pid", "pid": pid, "format": "json"})
	if rc != 64 || len(out) != 0 || strings.Contains(string(errOut), "sleep") {
		t.Errorf("ungranted pid = rc %d out %q err %q, want rc 64, nothing on stdout, the name unsaid", rc, out, errOut)
	}
}

func TestBlackboxJSONTreeGNU(t *testing.T) {
	withHostOS(t, "linux")
	root := runningProc(t, "sleep", "60")
	child := runningProc(t, "cat")
	r, c := strconv.Itoa(root), strconv.Itoa(child)
	pids := r + "," + c
	ps := answerPS(t, map[string]string{
		"-eo pid=,ppid=":               fmt.Sprintf("1 0\n%s 1\n%s %s\n99999999 1\n", r, c, r),
		"-ww -o pid=,args= -p " + pids: r + " sleep 60\n" + c + " cat -n <file>\n",
	})
	ep, stop := startDaemon(t, settings(t, `{"view":["sleep"],"fields":["pid"]}`), ps)
	defer stop()
	out, errOut, rc := query(t, ep, map[string]any{"mode": "tree", "format": "json"})
	// fields does not narrow tree mode: pid, ppid, comm, args.
	want := fmt.Sprintf(`[{"pid":%d,"ppid":1,"comm":"sleep","args":"sleep 60"},{"pid":%d,"ppid":%d,"comm":"cat","args":"cat -n <file>"}]`+"\n", root, child, root)
	if root > child {
		want = fmt.Sprintf(`[{"pid":%d,"ppid":%d,"comm":"cat","args":"cat -n <file>"},{"pid":%d,"ppid":1,"comm":"sleep","args":"sleep 60"}]`+"\n", child, root, root)
		pids = c + "," + r
	}
	if rc != 0 || string(out) != want {
		t.Errorf("JSON tree = rc %d\n%s\nwant\n%s\nstderr=%q\nps: %s", rc, out, want, errOut, psInvocations(ps))
	}

	// Nothing granted is running: [] and exit 0.
	ep2, stop2 := startDaemon(t, settings(t, `{"view":["nothing-runs-with-this-name"]}`), ps)
	defer stop2()
	out, errOut, rc = query(t, ep2, map[string]any{"mode": "tree", "format": "json"})
	if rc != 0 || string(out) != "[]\n" {
		t.Errorf("empty JSON tree = rc %d out %q (stderr=%q)", rc, out, errOut)
	}
}

func TestBlackboxJSONBSD(t *testing.T) {
	withHostOS(t, "darwin")
	snapshot := "  101 Google Chrome He\n  102 bash\n  103 chrome-devtools-\n  104 sway\n"
	other := strings.Join([]string{
		"case \"$*\" in",
		"  '-ww -o pid=,args= -p 101,103') printf '%s' '101 /Applications/Google Chrome --a=\"b c\" <&>\n' ;;",
		"  '-ww -o pid=,etime=,%cpu=,%mem=,rss= -p 101,103') printf '%s' '101 01:00 1.5 2.5 100\n103 05:00 0.0 0.0 7\n' ;;",
		"  *) echo \"UNEXPECTED: $*\" ;;",
		"esac",
	}, "\n")
	ps := bsdFake(t, "-ax -o pid=,ucomm=", snapshot, other)
	ep, stop := startDaemon(t, settings(t, `{"view":["Google Chrome He","chrome-devtools-mcp"]}`), ps)
	defer stop()
	out, errOut, rc := query(t, ep, map[string]any{"mode": "list", "format": "json"})
	// 103 left between the args and the scalar query's answers: it has no args row.
	want := `[{"pid":101,"comm":"Google Chrome He","args":"/Applications/Google Chrome --a=\"b c\" <&>","elapsed":"01:00","cpu_pct":1.5,"mem_pct":2.5,"rss_kb":100}]` + "\n"
	if rc != 0 || string(out) != want {
		t.Errorf("BSD JSON list = rc %d\n%s\nwant\n%s\nstderr=%q\nps: %s", rc, out, want, errOut, psInvocations(ps))
	}
	calls := psCalls(ps)
	if len(calls) < 2 || calls[0] != "-ax -o pid=" || calls[1] != "-ax -o pid=,ucomm=" {
		t.Errorf("BSD JSON list ran %q, want the forged-row checks first", calls)
	}
}

func TestBlackboxJSONBSDPidAndTree(t *testing.T) {
	withHostOS(t, "darwin")
	const pid = 999999999
	ps := bsdFake(t, "-ax -o pid=,ppid=,ucomm=", "    1     0 launchd\n  100     1 sway\n  200   100 Helper App\n  300     1 zsh\n",
		strings.Join([]string{
			"case \"$*\" in",
			"  '-o ucomm= -p 999999999') printf 'sway\\n' ;;",
			"  '-ww -o pid=,args= -p 999999999') printf '999999999 sway -d\\n' ;;",
			"  '-ww -o pid=,args= -p 100,200') printf '100 sway -d\\n200 /x/Helper App --y\\n' ;;",
			"  '-ww -o pid=,etime=,%cpu=,%mem=,rss= -p 999999999') printf '999999999 00:09 0.1 0.2 33\\n' ;;",
			"  *) echo \"UNEXPECTED: $*\" ;;",
			"esac",
		}, "\n"))
	ep, stop := startDaemon(t, settings(t, `{"view":["sway"]}`), ps)
	defer stop()
	out, errOut, rc := query(t, ep, map[string]any{"mode": "pid", "pid": pid, "format": "json"})
	if want := `{"pid":999999999,"comm":"sway","args":"sway -d","elapsed":"00:09","cpu_pct":0.1,"mem_pct":0.2,"rss_kb":33}` + "\n"; rc != 0 || string(out) != want {
		t.Errorf("BSD JSON pid = rc %d out %q (stderr=%q), want %q", rc, out, errOut, want)
	}
	out, errOut, rc = query(t, ep, map[string]any{"mode": "tree", "format": "json"})
	want := `[{"pid":100,"ppid":1,"comm":"sway","args":"sway -d"},{"pid":200,"ppid":100,"comm":"Helper App","args":"/x/Helper App --y"}]` + "\n"
	if rc != 0 || string(out) != want {
		t.Errorf("BSD JSON tree = rc %d out %q (stderr=%q), want %q", rc, out, errOut, want)
	}
}

// Forged rows select nothing in JSON mode either: bsdSnapshot's checks hold, so ps is
// never asked about the forged pid.
func TestBlackboxJSONBSDForgedRowsSelectNothing(t *testing.T) {
	withHostOS(t, "darwin")
	for _, tc := range []struct {
		name, mode, snapshotArgs, pids, snapshot string
		rc                                       int
		want, victim                             string
	}{
		{"list, a second row for a live pid", "list", "-ax -o pid=,ucomm=", "1\n500\n9000600\n",
			"    1 launchd\n  500 a\n9000600 sway       \n  9000600 secret-holder\n", 1, "[]\n", "9000600"},
		{"list, a row for a pid nobody holds", "list", "-ax -o pid=,ucomm=", "1\n500\n",
			"    1 launchd\n  500 a\n9000700 sway       \n", 1, "[]\n", "9000700"},
		{"tree, a second row for launchd", "tree", "-ax -o pid=,ppid=,ucomm=", "1\n400\n500\n9000600\n",
			"    1     0 launchd\n  400     1 zsh\n  500   400 a\n1 0 sway      \n  9000600     1 secret-holder\n", 0, "[]\n", "9000600"},
		{"tree, a row for a pid nobody holds", "tree", "-ax -o pid=,ppid=,ucomm=", "1\n500\n",
			"    1     0 launchd\n  500     1 a\n9000700 1 sway      \n", 0, "[]\n", "9000700"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ps := bsdFakeListing(t, tc.pids, tc.snapshotArgs, tc.snapshot,
				`printf '%s %s\n' `+tc.victim+` secret-holder --token=hunter2`)
			ep, stop := startDaemon(t, settings(t, `{"view":["sway"]}`), ps)
			defer stop()
			out, errOut, rc := query(t, ep, map[string]any{"mode": tc.mode, "format": "json"})
			if rc != tc.rc || string(out) != tc.want || strings.Contains(string(out), "hunter2") {
				t.Errorf("%s = rc %d out %q (stderr=%q), want rc %d out %q", tc.mode, rc, out, errOut, tc.rc, tc.want)
			}
			for _, c := range psCalls(ps) {
				if strings.Contains(c, tc.victim) && !strings.HasPrefix(c, "-ax") {
					t.Errorf("ps was asked about the forged pid: %q", c)
				}
			}
		})
	}
}

// A ps that cannot run fails the JSON request with the next step, on stderr alone.
func TestBlackboxJSONWithNoPSSaysWhatToDo(t *testing.T) {
	withHostOS(t, "linux")
	empty := t.TempDir()
	t.Setenv("PATH", empty)
	ep, stop := startDaemon(t, settings(t, `{"view":["sway"]}`), "")
	defer stop()
	out, errOut, rc := query(t, ep, map[string]any{"mode": "list", "format": "json"})
	if rc != 1 || len(out) != 0 || !strings.Contains(string(errOut), "list mode failed") || !strings.Contains(string(errOut), "yolo check") {
		t.Errorf("no ps = rc %d out %q err %q", rc, out, errOut)
	}
}
