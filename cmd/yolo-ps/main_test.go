package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/loopholegrant"
	"github.com/mschulkind-oss/yolo-jail/internal/svcendpoint"
	"github.com/mschulkind-oss/yolo-jail/internal/testtmp"
)

// The request this client puts on the wire is now a pure statement of what was
// ASKED — a mode, and for pid mode a number. Everything below exists to pin the
// absence of the fourth field it used to carry, jail_id, because an absence has
// no other way to fail loudly: re-adding it would break no assertion that
// existed before this file, and the symptom in production would be an audit
// column quietly reverting to a value the client chose for itself.
//
// Byte-exact rather than key-wise on purpose. json.Marshal of a map emits keys
// in sorted order, so the encoding is deterministic and a whole-body comparison
// costs nothing while catching a field nobody thought to look for.

func TestRequestBodyCarriesTheModeAndNothingElse(t *testing.T) {
	cases := []struct {
		name   string
		pidSet bool
		pid    int
		tree   bool
		want   string
	}{
		{"list is the default", false, 0, false, `{"mode":"list"}`},
		{"tree", false, 0, true, `{"mode":"tree"}`},
		{"pid", true, 4242, false, `{"mode":"pid","pid":4242}`},
		// --pid 0 is a query about pid 0, not an absent flag: run() detects the
		// flag by presence (flag.Visit), so the zero value must survive here.
		{"pid 0 is a real pid", true, 0, false, `{"mode":"pid","pid":0}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := string(requestBody(buildRequest(tc.pidSet, tc.pid, tc.tree, "table", false)))
			if got != tc.want {
				t.Errorf("request body = %s, want %s", got, tc.want)
			}
			if strings.Contains(got, "jail_id") {
				t.Errorf("the client named its own jail: %s\n"+
					"The host asserts the jail's identity in the connection preamble "+
					"(internal/svcendpoint/preamble.go); a client-supplied jail_id is "+
					"overridden there and must not be sent.", got)
			}
		})
	}
}

// TestPidBeatsTree pins the priority order, which is only observable when both
// selectors are set at once.
func TestPidBeatsTree(t *testing.T) {
	got := string(requestBody(buildRequest(true, 7, true, "table", false)))
	if got != `{"mode":"pid","pid":7}` {
		t.Errorf("--pid --tree together = %s, want the pid query", got)
	}
}

// TestRequestReadsNoIdentityFromTheEnvironment. The two variables that used to
// feed jail_id are set here to values a leak would spell out verbatim.
//
// $YOLO_JAIL_ID is set by NOTHING in this repo, so the old code's value was
// always $HOSTNAME — which in a nested jail (forced --net=host) is the HOST's
// hostname. The field was wrong in a real configuration, not just redundant.
func TestRequestReadsNoIdentityFromTheEnvironment(t *testing.T) {
	t.Setenv("YOLO_JAIL_ID", "jail-id-from-the-environment")
	t.Setenv("HOSTNAME", "hostname-from-the-environment")

	for _, req := range []map[string]any{
		buildRequest(false, 0, false, "table", false),
		buildRequest(false, 0, true, "table", false),
		buildRequest(true, 1, false, "table", false),
	} {
		got := string(requestBody(req))
		if strings.Contains(got, "from-the-environment") {
			t.Errorf("request body carries an environment-derived identity: %s", got)
		}
	}
}

// captureStdio swaps os.Stdout and os.Stderr for pipes while fn runs and returns
// what was written to each. The client writes directly to os.Stdout/os.Stderr —
// that is the contract a baked jail binary has with its user — so the only
// honest way to assert on output is to read the real fds.
func captureStdio(t *testing.T, fn func()) (stdout, stderr string) {
	t.Helper()
	outR, outW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	errR, errW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	prevOut, prevErr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = outW, errW
	outDone := make(chan string, 1)
	errDone := make(chan string, 1)
	go func() {
		b, _ := io.ReadAll(outR)
		outDone <- string(b)
	}()
	go func() {
		b, _ := io.ReadAll(errR)
		errDone <- string(b)
	}()
	fn()
	os.Stdout, os.Stderr = prevOut, prevErr
	_ = outW.Close()
	_ = errW.Close()
	stdout = <-outDone
	stderr = <-errDone
	_ = outR.Close()
	_ = errR.Close()
	return stdout, stderr
}

func captureStderr(t *testing.T, fn func()) string {
	t.Helper()
	_, stderr := captureStdio(t, fn)
	return stderr
}

// TestDeadDaemonBehindALiveFrontIsAttributed is the failure half of the
// publishes:"socket" flip, and it is a REGRESSION TEST: the success path was
// pinned before the flip landed and did not move, but the failure path did.
//
// While the daemon published its own endpoint file, a dead daemon was a DIAL
// failure — the file was gone, or named a port nobody was on — so the client
// printed one of its three attributed messages and exited 2. Now yolo owns the
// listener: the front authenticates the jail from a file that is perfectly
// valid, then cannot reach the daemon and hangs up. The dial SUCCEEDS and the
// stream ends with no exit frame, which used to be `return 1` with no output at
// all — indistinguishable, from inside the jail, from a query that matched
// nothing.
//
// The front here is real (svcendpoint.ServeFront) with an upstream socket that
// is deliberately never bound, which is exactly the state a crashed or SIGKILLed
// host daemon leaves behind while `yolo run` keeps the front up.
func TestDeadDaemonBehindALiveFrontIsAttributed(t *testing.T) {
	// os.MkdirTemp is 0700; svcendpoint REFUSES to publish a credential into the
	// 0755 directory t.TempDir() creates.
	dir, err := os.MkdirTemp(testtmp.ShortDir(), "yj-ps-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	endpoint := filepath.Join(dir, "host-processes.endpoint")
	upstream := filepath.Join(dir, "never-bound.sock")

	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = svcendpoint.ServeFront(endpoint, "127.0.0.1", upstream, stop)
	}()
	t.Cleanup(func() { close(stop); <-done })
	deadline := time.Now().Add(10 * time.Second)
	for !svcendpoint.Probe(endpoint) {
		if time.Now().After(deadline) {
			t.Fatal("the front never published a usable endpoint file")
		}
		time.Sleep(10 * time.Millisecond)
	}

	var rc int
	stderr := captureStderr(t, func() {
		rc = call(endpoint, buildRequest(false, 0, false, "table", false))
	})
	if rc == 0 {
		t.Fatalf("rc = 0 with no daemon behind the front; stderr = %q", stderr)
	}
	if strings.TrimSpace(stderr) == "" {
		t.Fatal("a dial that authenticated and then produced no exit frame said NOTHING. " +
			"The daemon is behind yolo's front now, so its death is no longer a dial " +
			"error — without a message here the whole failure is a silent non-zero exit.")
	}
	if !strings.Contains(stderr, endpoint) {
		t.Errorf("the message does not name the endpoint that failed: %q", stderr)
	}
	// The endpoint file is this jail's bearer token. Naming its path is the fix;
	// quoting its contents would be a credential leak in a terminal.
	published, err := os.ReadFile(endpoint)
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range strings.Fields(string(published)) {
		if len(field) < 16 {
			continue // the host:port is short and is not a secret
		}
		if strings.Contains(stderr, field) {
			t.Fatalf("the diagnostic echoed %d bytes of the endpoint file, which carries "+
				"this jail's bearer token", len(field))
		}
	}
}

// TestYoloPsPrintsTheInertLine: on a setup where the host-processes loophole is inert, the
// launch sets YOLO_LOOPHOLE_INERT_HOST_PROCESSES to the inert note's reason (plan PD-8), and
// yolo-ps prints design §5's inert line from it BEFORE it looks for an endpoint, so an
// --endpoint naming nothing still yields the inert line rather than a dial error.
func TestYoloPsPrintsTheInertLine(t *testing.T) {
	t.Setenv("YOLO_LOOPHOLE_INERT_HOST_PROCESSES", "the container backend admits no host service")
	t.Setenv("YOLO_SERVICE_HOST_PROCESSES_ENDPOINT", "")
	missing := filepath.Join(t.TempDir(), "nope.endpoint")
	for _, args := range [][]string{nil, {"--endpoint", missing}, {"--tree"}} {
		var rc int
		stderr := captureStderr(t, func() { rc = runArgs(args) })
		want := "yolo-ps: the host-processes loophole does nothing on this setup " +
			"(the container backend admits no host service); nothing is missing to install.\n"
		if stderr != want {
			t.Errorf("args %v: stderr = %q, want %q", args, stderr, want)
		}
		if rc != 64 {
			t.Errorf("args %v: rc = %d, want 64, the grant refusal status (PD-7)", args, rc)
		}
	}
}

// TestYoloPsPrintsZeroGrantRefusalAndExits64: when the host-processes pack is selected and
// active here but holds zero granted kinds, the launch skips spawning its host daemon, leaves
// YOLO_SERVICE_HOST_PROCESSES_ENDPOINT unset, and sets YOLO_LOOPHOLE_NO_GRANT_HOST_PROCESSES
// so yolo-ps prints §5's refusal naming the next step and exits 64 (LG-D2, PD-7).
func TestYoloPsPrintsZeroGrantRefusalAndExits64(t *testing.T) {
	t.Setenv("YOLO_LOOPHOLE_INERT_HOST_PROCESSES", "")
	t.Setenv("YOLO_SERVICE_HOST_PROCESSES_ENDPOINT", "")
	encoded := loopholegrant.Refusal{
		Pack:      "host-processes",
		Access:    "see host processes",
		Kind:      "view",
		ValueNoun: "process names",
		Standing:  loopholegrant.NotAllowed,
	}.MarshalEnv()
	t.Setenv(noGrantEnv, encoded)
	want := loopholegrant.Refusal{
		Client:    "yolo-ps",
		Pack:      "host-processes",
		Access:    "see host processes",
		Kind:      "view",
		ValueNoun: "process names",
		Standing:  loopholegrant.NotAllowed,
	}.Text()
	for _, args := range [][]string{nil, {"--tree"}, {"--pid", "1"}} {
		var rc int
		stderr := captureStderr(t, func() { rc = runArgs(args) })
		if stderr != want {
			t.Errorf("args %v: stderr = %q, want %q", args, stderr, want)
		}
		if rc != 64 {
			t.Errorf("args %v: rc = %d, want 64, the grant refusal status (PD-7)", args, rc)
		}
	}
	if noGrantEnv != "YOLO_LOOPHOLE_NO_GRANT_HOST_PROCESSES" {
		t.Errorf("noGrantEnv = %q, want YOLO_LOOPHOLE_NO_GRANT_HOST_PROCESSES", noGrantEnv)
	}
}

// TestYoloPsWithNoEndpointNamesTheRequest: with no endpoint the loophole is not running here,
// and the client's own fallback names the request and the pack selection, never the retired
// `loopholes.<name>.enabled` recipe.
func TestYoloPsWithNoEndpointNamesTheRequest(t *testing.T) {
	t.Setenv("YOLO_LOOPHOLE_INERT_HOST_PROCESSES", "")
	t.Setenv("YOLO_LOOPHOLE_NO_GRANT_HOST_PROCESSES", "")
	t.Setenv("YOLO_SERVICE_HOST_PROCESSES_ENDPOINT", "")
	var rc int
	stderr := captureStderr(t, func() { rc = runArgs(nil) })
	if rc != 4 {
		t.Errorf("rc = %d, want 4", rc)
	}
	for _, want := range []string{
		"yolo request host-processes view <process names>",
		"yolo pack add host-processes",
		"Restart the jail",
	} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr does not name %q:\n%s", want, stderr)
		}
	}
	// `yolo request` refuses a loophole whose pack is not selected, so selecting the pack
	// comes first, and the request is approved with `yolo config apply`.
	if strings.Index(stderr, "yolo pack add") > strings.Index(stderr, "yolo request") {
		t.Errorf("stderr names the request before the pack selection it needs:\n%s", stderr)
	}
	if !strings.Contains(stderr, "yolo config apply") {
		t.Errorf("stderr does not say how the request is approved:\n%s", stderr)
	}
	for _, gone := range []string{"enabled", "config.jsonc", "visible"} {
		if strings.Contains(stderr, gone) {
			t.Errorf("stderr still teaches the retired recipe (%q):\n%s", gone, stderr)
		}
	}
}

func TestHelpWritesUsageAndExamplesToStdout(t *testing.T) {
	for _, arg := range []string{"--help", "-h"} {
		t.Run(arg, func(t *testing.T) {
			var rc int
			stdout, stderr := captureStdio(t, func() { rc = runArgs([]string{arg}) })
			if rc != 0 {
				t.Errorf("runArgs([%s]) = %d, want 0", arg, rc)
			}
			if stderr != "" {
				t.Errorf("runArgs([%s]) wrote to stderr: %q", arg, stderr)
			}
			for _, want := range []string{"Usage:", "Examples:", "yolo-ps --tree", "yolo-ps --pid"} {
				if !strings.Contains(stdout, want) {
					t.Errorf("stdout missing %q:\n%s", want, stdout)
				}
			}
		})
	}
}

func TestUnknownFlagExits2ToStderr(t *testing.T) {
	var rc int
	stdout, stderr := captureStdio(t, func() { rc = runArgs([]string{"--bogus-flag"}) })
	if rc != 2 {
		t.Errorf("runArgs([--bogus-flag]) = %d, want 2", rc)
	}
	if stdout != "" {
		t.Errorf("unknown flag wrote to stdout: %q", stdout)
	}
	if !strings.Contains(stderr, "Usage:") {
		t.Errorf("unknown flag stderr missing Usage:\n%s", stderr)
	}
}

func TestRequestCarriesFormatAndWideOnlyWhenNonDefault(t *testing.T) {
	cases := []struct {
		name   string
		pidSet bool
		pid    int
		tree   bool
		format string
		wide   bool
		want   string
	}{
		{"json", false, 0, false, "json", false, `{"format":"json","mode":"list"}`},
		{"wide", false, 0, false, "table", true, `{"mode":"list","wide":true}`},
		{"json and wide", false, 0, false, "json", true, `{"format":"json","mode":"list","wide":true}`},
		{"tree wide", false, 0, true, "table", true, `{"mode":"tree","wide":true}`},
		{"pid json", true, 9, false, "json", false, `{"format":"json","mode":"pid","pid":9}`},
	}
	for _, tc := range cases {
		got := string(requestBody(buildRequest(tc.pidSet, tc.pid, tc.tree, tc.format, tc.wide)))
		if got != tc.want {
			t.Errorf("%s: body = %s, want %s", tc.name, got, tc.want)
		}
	}
}

func TestInvalidFormatFailsLocallyWithExit2(t *testing.T) {
	t.Setenv("YOLO_SERVICE_HOST_PROCESSES_ENDPOINT", filepath.Join(t.TempDir(), "never-dialed"))
	var rc int
	_, stderr := captureStdio(t, func() { rc = runArgs([]string{"--format", "yaml"}) })
	if rc != 2 {
		t.Errorf("exit = %d, want 2", rc)
	}
	if !strings.Contains(stderr, `"table"`) || !strings.Contains(stderr, `"json"`) {
		t.Errorf("stderr does not name the accepted values: %q", stderr)
	}
	if strings.Contains(stderr, "cannot connect") || strings.Contains(stderr, "never started") {
		t.Errorf("client dialed despite invalid --format: %q", stderr)
	}
}

func TestWideAndFormatFlagsParse(t *testing.T) {
	for _, args := range [][]string{{"--wide"}, {"-w"}, {"--format", "json", "-w", "-t"}, {"--format=table", "--pid", "3"}} {
		t.Setenv("YOLO_SERVICE_HOST_PROCESSES_ENDPOINT", "")
		var rc int
		_, stderr := captureStdio(t, func() { rc = runArgs(args) })
		if strings.Contains(stderr, "invalid --format") || strings.Contains(stderr, "Usage:") {
			t.Errorf("%v rejected: %q (rc %d)", args, stderr, rc)
		}
	}
}

func TestDocsFlagIsReadOnlyAndHelpPointsAtIt(t *testing.T) {
	t.Setenv("YOLO_SERVICE_HOST_PROCESSES_ENDPOINT", "")
	var rc int
	out, errOut := captureStdio(t, func() { rc = runArgs([]string{"--docs", "--json"}) })
	if rc != 0 || errOut != "" || !strings.Contains(out, `"exit_codes"`) {
		t.Fatalf("docs json: rc=%d stdout=%q stderr=%q", rc, out, errOut)
	}
	out, errOut = captureStdio(t, func() { rc = runArgs([]string{"--help"}) })
	if rc != 0 || errOut != "" || !strings.Contains(out, "yolo-ps --docs") || !strings.Contains(out, "Exit codes:") {
		t.Fatalf("help: rc=%d stdout=%q stderr=%q", rc, out, errOut)
	}
}

func TestDocsHintsUseTheFlagForm(t *testing.T) {
	if doc.DocsCmd != "yolo-ps --docs" {
		t.Fatalf("DocsCmd = %q: the hints would name a docs verb this binary lacks", doc.DocsCmd)
	}
}

// TestFailedDialIsARuntimeFaultAndReferenceFlagWorks pins the GF-D4 exit for a transport
// fault (1, never the usage code 2) and GF-D2's `--docs --reference`.
func TestFailedDialIsARuntimeFaultAndReferenceFlagWorks(t *testing.T) {
	absent := filepath.Join(t.TempDir(), "absent.endpoint")
	var rc int
	captureStderr(t, func() { rc = runArgs([]string{"--endpoint", absent}) })
	if rc != 1 {
		t.Errorf("a failed dial exited %d, want 1", rc)
	}
	if rc := runArgs([]string{"--docs", "--reference"}); rc != 0 {
		t.Errorf("--docs --reference = %d, want 0", rc)
	}
}
