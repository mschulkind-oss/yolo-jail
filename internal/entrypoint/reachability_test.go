package entrypoint

// reachability_test.go covers the in-jail witness. The test that matters most is
// the SILENT one: a probe that warns when everything is fine trains people to
// ignore it, and this probe is on its way to being fatal (OQ-R2), where a
// misfire costs a jail rather than a log line.
//
// Everything here runs in-process against a real loopback-TLS listener — no
// container, so it belongs in the unit gate. What it deliberately CANNOT cover is
// the bug itself: reproducing "the runtime forwards the host gateway somewhere
// else" needs a real jail on a real pasta host, which is why the end-to-end
// assertion lives in integration/reachability_test.go.

import (
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/jailhistory"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/svcendpoint"
)

// shrinkReachabilityBudget shortens the probe's timings for the duration of one
// test and restores them after.
//
// The shipped numbers are a POLICY (30s of anti-starvation headroom, retries for a
// daemon caught mid-republish); what the tests exercise is the MECHANISM. Leaving
// them at their real values would make the unreachable cases spend a second each
// re-learning an answer that arrives instantly, for no added coverage.
func shrinkReachabilityBudget(t *testing.T) {
	t.Helper()
	dial, retries, delay, budget :=
		reachabilityDialTimeout, reachabilityRetries, reachabilityRetryDelay, reachabilityBudget
	t.Cleanup(func() {
		reachabilityDialTimeout, reachabilityRetries, reachabilityRetryDelay, reachabilityBudget =
			dial, retries, delay, budget
	})
	reachabilityDialTimeout = 2 * time.Second
	reachabilityRetries = 1
	reachabilityRetryDelay = 10 * time.Millisecond
	reachabilityBudget = 5 * time.Second
}

// servicesDir returns a 0700 directory to publish endpoint files into.
// svcendpoint.Publish refuses a group- or world-accessible directory (it holds a
// credential), and t.TempDir already creates 0700 — this asserts that rather than
// assuming it, so a change in Go's tempdir mode surfaces here and not as a
// confusing publish error.
func servicesDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

// liveEndpoint stands a real authenticated loopback-TLS listener advertising
// 127.0.0.1 — the in-test stand-in for "the runtime forwards the gateway to the
// host's loopback" — and accepts (and drops) whatever connects, which is exactly
// what the probe's connect-and-close does.
func liveEndpoint(t *testing.T, dir, name string) string {
	t.Helper()
	path := filepath.Join(dir, name+paths.ServiceEndpointExt)
	ln, err := svcendpoint.Listen(path, "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			_ = conn.Close()
		}
	}()
	return path
}

// deadEndpoint publishes a COMPLETE, well-formed endpoint whose address answers
// nothing: a listener is stood up, its publication captured, the listener closed,
// and the same publication written back. That is the shape of the real outage —
// the file is perfect and the address is unreachable — and it is the only way to
// produce it without a second network namespace.
func deadEndpoint(t *testing.T, dir, name string) string {
	t.Helper()
	path := filepath.Join(dir, name+paths.ServiceEndpointExt)
	ln, err := svcendpoint.Listen(path, "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	ep, err := svcendpoint.Read(path)
	if err != nil {
		t.Fatal(err)
	}
	// Close unlinks the publication with the listener, so republish it afterwards.
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	if err := svcendpoint.Publish(path, ep); err != nil {
		t.Fatal(err)
	}
	return path
}

// newReachabilityEnv builds an Env whose Workspace is an isolated t.TempDir()
// (unless the caller passed YOLO_WORKSPACE) so ProbeServiceReachability writes
// jailhistory events there instead of /workspace/.yolo/events.jsonl.
func newReachabilityEnv(t *testing.T, vars map[string]string) *Env {
	t.Helper()
	e := NewEnv(vars)
	if vars["YOLO_WORKSPACE"] == "" {
		e.Workspace = t.TempDir()
	}
	return e
}

// probeWarnings runs the probe over one env matrix and returns everything it said.
func probeWarnings(t *testing.T, vars map[string]string) string {
	t.Helper()
	var out strings.Builder
	e := newReachabilityEnv(t, vars)
	e.Stderr = &out
	ProbeServiceReachability(e)
	return out.String()
}

// TestReachabilityProbeSaysNothingWithNoServices is the "a jail with no loopholes
// must print nothing" requirement, and it covers the near-miss too: the RETIRING
// _SOCKET spelling names a bind-mounted AF_UNIX socket, which no forwarding
// decision can break, so probing it would be noise about a hop that does not
// exist.
func TestReachabilityProbeSaysNothingWithNoServices(t *testing.T) {
	shrinkReachabilityBudget(t)

	if got := probeWarnings(t, map[string]string{"JAIL_HOME": t.TempDir()}); got != "" {
		t.Errorf("a jail with no jail-facing services must print NOTHING, got:\n%s", got)
	}

	got := probeWarnings(t, map[string]string{
		"JAIL_HOME": t.TempDir(),
		// A path that does not exist: were this spelling probed at all, it would
		// warn loudly, so silence here proves the filter and not just an empty run.
		paths.ServiceEnvVarPrefix + "CGROUP_DELEGATE_SOCKET": "/run/yolo-services/cgroup-delegate.sock",
	})
	if got != "" {
		t.Errorf("the _SOCKET spelling is a bind-mounted unix socket with no forwarding "+
			"hop to get wrong and must not be probed, got:\n%s", got)
	}
}

// TestReachabilityProbeSilentWhenReachable: the healthy path is silent. This is
// the test that has to hold before OQ-R2 flips the warning to a launch failure.
func TestReachabilityProbeSilentWhenReachable(t *testing.T) {
	shrinkReachabilityBudget(t)
	dir := servicesDir(t)
	path := liveEndpoint(t, dir, "host-processes")

	got := probeWarnings(t, map[string]string{
		"JAIL_HOME": t.TempDir(),
		paths.ServiceEnvVarPrefix + "HOST_PROCESSES" + paths.ServiceEnvVarSuffix: path,
	})
	if got != "" {
		t.Errorf("a reachable service must produce no output at all, got:\n%s", got)
	}
}

// TestReachabilityProbeNamesServiceAndAddress is the finding itself. Without BOTH
// the service name and the address it could not reach, the line is unactionable —
// the reader cannot tell which loophole is down, nor that the address is a
// gateway name rather than a host they control.
func TestReachabilityProbeNamesServiceAndAddress(t *testing.T) {
	shrinkReachabilityBudget(t)
	dir := servicesDir(t)
	path := deadEndpoint(t, dir, "claude-oauth-broker")

	ep, err := svcendpoint.Read(path)
	if err != nil {
		t.Fatal(err)
	}

	got := probeWarnings(t, map[string]string{
		"JAIL_HOME": t.TempDir(),
		paths.ServiceEnvVarPrefix + "CLAUDE_OAUTH_BROKER" + paths.ServiceEnvVarSuffix: path,
	})
	if !strings.Contains(got, "claude-oauth-broker") {
		t.Errorf("the warning must NAME the service, got:\n%s", got)
	}
	if !strings.Contains(got, ep.HostPort) {
		t.Errorf("the warning must name the ADVERTISED address it could not reach (%s), got:\n%s",
			ep.HostPort, got)
	}
	if !strings.Contains(got, "cannot connect to the host service") {
		t.Errorf("an unreachable service must be attributed as such, not as a missing or "+
			"stale endpoint — those have different fixes. got:\n%s", got)
	}
}

// TestReachabilityProbeNeverPrintsTheToken. The endpoint file is a CREDENTIAL: it
// carries this jail's bearer token next to the address, and every diagnostic in
// the tree is bound by the rule that the path may be named and the contents may
// not. A warning is printed on a failure path, which is exactly where that rule
// tends to get forgotten.
func TestReachabilityProbeNeverPrintsTheToken(t *testing.T) {
	shrinkReachabilityBudget(t)
	dir := servicesDir(t)
	path := deadEndpoint(t, dir, "journal")

	ep, err := svcendpoint.Read(path)
	if err != nil {
		t.Fatal(err)
	}
	got := probeWarnings(t, map[string]string{
		"JAIL_HOME": t.TempDir(),
		paths.ServiceEnvVarPrefix + "JOURNAL" + paths.ServiceEnvVarSuffix: path,
	})
	if strings.Contains(got, ep.Token) {
		t.Error("the probe leaked this jail's bearer token into a boot warning")
	}
}

// TestReachabilityProbeAttributesAnUnpublishedEndpoint. "The launcher wired the
// variable and the host half never published" is a different fault with a
// different fix from "the address does not answer", and collapsing the two sends
// the reader hunting the network stack for a missing file.
func TestReachabilityProbeAttributesAnUnpublishedEndpoint(t *testing.T) {
	shrinkReachabilityBudget(t)
	missing := filepath.Join(servicesDir(t), "host-processes"+paths.ServiceEndpointExt)

	got := probeWarnings(t, map[string]string{
		"JAIL_HOME": t.TempDir(),
		paths.ServiceEnvVarPrefix + "HOST_PROCESSES" + paths.ServiceEnvVarSuffix: missing,
	})
	if !strings.Contains(got, "host-processes") {
		t.Errorf("the warning must name the service, got:\n%s", got)
	}
	if !strings.Contains(got, missing) {
		t.Errorf("the warning must name the endpoint file that is absent, got:\n%s", got)
	}
	if strings.Contains(got, "cannot connect to the host service") {
		t.Errorf("an unpublished endpoint is not a reachability failure and must not be "+
			"reported as one, got:\n%s", got)
	}
	if strings.Contains(got, "Every program in the jail that uses these services will fail the same way") {
		t.Errorf("the network-stack diagnosis belongs only to an actual reachability "+
			"failure; a missing file has nothing to do with forwarding, got:\n%s", got)
	}
}

// TestReachabilityProbeAttributesAStaleToken is the third fault class, and the one
// that makes OQ-R4's shape concrete: the class governs the DIAGNOSIS and no longer
// governs the SEVERITY.
//
// A listener that restarts republishes a new token; a jail holding the previous file
// is REACHABLE and refused. Under OQ-R4 that is still a service this jail cannot use,
// so it refuses the launch exactly like an address that does not answer — the fix is
// a relaunch and the launch it refuses is the one that would have handed an agent a
// broken transport. What must NOT follow it across is the wording: the forwarding
// diagnosis belongs to the unreachable class alone, and printing it here — as folding
// this into classifyReachability's transport default silently would — sends the
// reader after a network stack that is demonstrably working, since the address
// answered.
func TestReachabilityProbeAttributesAStaleToken(t *testing.T) {
	shrinkReachabilityBudget(t)
	dir := servicesDir(t)

	// A live listener, and a SECOND file naming it with the wrong credential — the
	// shape of a daemon that restarted and republished under a jail holding the
	// previous publication.
	live := liveEndpoint(t, dir, "claude-oauth-broker")
	ep, err := svcendpoint.Read(live)
	if err != nil {
		t.Fatal(err)
	}
	ep.Token = strings.Repeat("a", len(ep.Token))
	stale := filepath.Join(dir, "host-processes"+paths.ServiceEndpointExt)
	if err := svcendpoint.Publish(stale, ep); err != nil {
		t.Fatal(err)
	}

	got, err := runProbe(t, map[string]string{
		"JAIL_HOME": t.TempDir(),
		// The launcher DID request forwarding, so the disposition permits escalation
		// and the fault class is the only thing left that could stop it.
		paths.HostLoopbackEnvVar: paths.HostLoopbackRequested,
		paths.ServiceEnvVarPrefix + "HOST_PROCESSES" + paths.ServiceEnvVarSuffix: stale,
	})
	if err == nil {
		t.Fatal("a service that answers and refuses this jail's credential is enabled and " +
			"unusable, which OQ-R4 rules a failed launch; genFailuresError returned nil")
	}
	if !strings.Contains(err.Error(), "host-processes") {
		t.Errorf("the abort must name the service that caused it, got: %v", err)
	}
	if !strings.Contains(got, "did not accept this jail's key") {
		t.Errorf("the warning must name the fault the user can actually fix, got:\n%s", got)
	}
	// The whole PHRASE, not the bare word — unlike its siblings, this launch is
	// refused, so the refusal prints the escape hatch, and YOLO_ALLOW_UNREACHABLE_
	// SERVICES carries the word in its own name. A bare-word assertion here would
	// fail on the hatch rather than on the thing it is about.
	if strings.Contains(got, "is enabled but UNREACHABLE") {
		t.Errorf("the address answered — reporting this as unreachable sends the reader "+
			"after a network stack that is working. got:\n%s", got)
	}
	// The severity moved; the diagnosis did not. Neither the fault paragraph's
	// opening nor the wide paragraph's command may appear for a class that has
	// nothing to do with forwarding — that is the distinction OQ-R4 says severity
	// must not duplicate, and it is now the ONLY thing separating the two.
	for _, misleading := range []string{"yolo DID ask", "podman info --format"} {
		if strings.Contains(got, misleading) {
			t.Errorf("the forwarding diagnosis belongs to the unreachable class alone; %q "+
				"under a stale-credential finding is an afternoon on a working network. got:\n%s",
				misleading, got)
		}
	}
}

// TestReachabilityProbeRefusesAnUnpublishedEndpointWithoutBlamingTheNetwork is the
// third fault class under OQ-R4, and the one the design doc flags as the largest
// behaviour change in the whole document: the broker's env var is wired on the
// loophole being active with no publish gate, because the broker is a host-wide
// singleton rather than a per-jail daemon. So "broker configured, singleton down"
// reaches every jail on the host as an unpublished endpoint — and now refuses every
// one of them. That was accepted deliberately (2026-08-18): §1 calls a jail with no
// Claude auth the case closest to fatal.
//
// The other half is what must NOT happen. Nothing about a file that was never written
// is a forwarding failure, so the disposition paragraph — the one that walks pasta and
// names the command that identifies the rootless stack — must stay out of it even
// though the disposition is what let the refusal through. Severity reads the
// disposition; the diagnosis reads the fault; the two answer different questions and
// this is the launch where a reader would be sent furthest wrong by conflating them.
func TestReachabilityProbeRefusesAnUnpublishedEndpointWithoutBlamingTheNetwork(t *testing.T) {
	shrinkReachabilityBudget(t)
	missing := filepath.Join(servicesDir(t), "claude-oauth-broker"+paths.ServiceEndpointExt)

	got, err := runProbe(t, map[string]string{
		"JAIL_HOME":              t.TempDir(),
		paths.HostLoopbackEnvVar: paths.HostLoopbackRequested,
		paths.ServiceEnvVarPrefix + "CLAUDE_OAUTH_BROKER" + paths.ServiceEnvVarSuffix: missing,
	})
	if err == nil {
		t.Fatal("an enabled service whose endpoint was never published is a transport this " +
			"jail was promised and does not have (OQ-R4); genFailuresError returned nil")
	}
	if !strings.Contains(err.Error(), "claude-oauth-broker") {
		t.Errorf("the abort must name the service that caused it, got: %v", err)
	}
	if !strings.Contains(got, missing) {
		t.Errorf("the warning must still name the endpoint file that is absent, got:\n%s", got)
	}
	for _, misleading := range []string{
		"Every program in the jail that uses these services will fail the same way", // the wide paragraph's command
		"yolo DID ask", // the fault paragraph's opening
	} {
		if strings.Contains(got, misleading) {
			t.Errorf("a file the host never wrote has nothing to do with forwarding; %q sends "+
				"the reader to the network for a missing file. got:\n%s", misleading, got)
		}
	}
}

// TestReachabilityProbeReportsEveryBrokenService, in a stable order. One warning
// per service, because a jail that lost its whole transport should say so once per
// thing the agent is about to reach for — and Go's map iteration order is random,
// so an unsorted probe would reorder boot output run to run and make two identical
// boots look different.
func TestReachabilityProbeReportsEveryBrokenService(t *testing.T) {
	shrinkReachabilityBudget(t)
	dir := servicesDir(t)
	broker := deadEndpoint(t, dir, "claude-oauth-broker")
	hostProcs := deadEndpoint(t, dir, "host-processes")

	vars := map[string]string{
		"JAIL_HOME": t.TempDir(),
		paths.ServiceEnvVarPrefix + "CLAUDE_OAUTH_BROKER" + paths.ServiceEnvVarSuffix: broker,
		paths.ServiceEnvVarPrefix + "HOST_PROCESSES" + paths.ServiceEnvVarSuffix:      hostProcs,
	}
	got := probeWarnings(t, vars)
	brokerAt := strings.Index(got, "claude-oauth-broker")
	procsAt := strings.Index(got, "host-processes")
	if brokerAt < 0 || procsAt < 0 {
		t.Fatalf("both broken services must be reported, got:\n%s", got)
	}
	if brokerAt > procsAt {
		t.Errorf("warnings must be ordered by service name so two identical boots read "+
			"identically, got:\n%s", got)
	}

	// The shared diagnosis appears ONCE, however many services broke. On a host
	// with the forwarding bug every jail-facing service fails at the same instant
	// for the same reason, so repeating the paragraph per service is how the
	// finding gets skimmed past.
	if n := strings.Count(got, "Every program in the jail that uses these services will fail the same way"); n != 1 {
		t.Errorf("the shared explanation must be printed exactly once, saw it %d times:\n%s", n, got)
	}

	// Same matrix, again: the order must not depend on which way the map iterated.
	for i := 0; i < 5; i++ {
		if again := probeWarnings(t, vars); again != got {
			t.Fatalf("probe output is not deterministic across runs:\nfirst:\n%s\nrun %d:\n%s",
				got, i, again)
		}
	}
}

// TestReachabilityProbeAlwaysDialsAtLeastOnce. An exhausted budget must not turn
// into a silent pass: a probe that returns "reachable" without having touched the
// service is indistinguishable from a healthy jail, so the failure would never be
// noticed — and once OQ-R2 makes this fatal, a silent pass is the only bug class
// that cannot be caught by watching for false alarms.
func TestReachabilityProbeAlwaysDialsAtLeastOnce(t *testing.T) {
	shrinkReachabilityBudget(t)
	reachabilityBudget = 0 // the deadline is already gone before the first attempt
	dir := servicesDir(t)
	path := deadEndpoint(t, dir, "host-processes")

	got := probeWarnings(t, map[string]string{
		"JAIL_HOME": t.TempDir(),
		paths.ServiceEnvVarPrefix + "HOST_PROCESSES" + paths.ServiceEnvVarSuffix: path,
	})
	if !strings.Contains(got, "cannot connect to the host service") {
		t.Errorf("an exhausted budget skipped the dial and reported nothing — silence here "+
			"is indistinguishable from a healthy jail. got:\n%s", got)
	}
}

// TestReachabilityProbeNeverAbortsAnUnattributedBoot is OQ-R3's outer edge, asserted
// through both of the values a caller could read.
//
// Main calls ProbeServiceReachability immediately above genFailuresError, and
// e.genFailure is where OQ-R2's fatal plugs in. That proximity is deliberate and it
// is also the hazard: the difference between "a jail that warns" and "a jail that
// will not start" is one call, in a function whose every other failure path is fatal
// by convention. So the guard is spelled against genFailuresError as well as against
// the slice — that is the value Main actually branches on.
//
// The env below sets NO disposition, which since OQ-R6 means one thing: a launcher
// older than the variable. Nothing about this launch was established, so nothing may
// be escalated however broken the services are — and the two below cover BOTH fault
// classes a real host produces (an address that does not answer, and an endpoint the
// host half never published), because a widening could plausibly be written to gate
// one of them on the disposition and not the other.
func TestReachabilityProbeNeverAbortsAnUnattributedBoot(t *testing.T) {
	shrinkReachabilityBudget(t)
	dir := servicesDir(t)
	dead := deadEndpoint(t, dir, "claude-oauth-broker")
	unpublished := filepath.Join(dir, "host-processes"+paths.ServiceEndpointExt)

	var out strings.Builder
	e := newReachabilityEnv(t, map[string]string{
		"JAIL_HOME": t.TempDir(),
		paths.ServiceEnvVarPrefix + "CLAUDE_OAUTH_BROKER" + paths.ServiceEnvVarSuffix: dead,
		paths.ServiceEnvVarPrefix + "HOST_PROCESSES" + paths.ServiceEnvVarSuffix:      unpublished,
	})
	e.Stderr = &out
	ProbeServiceReachability(e)

	// Guard the guard: if this ever stops warning, the assertions below pass for
	// the wrong reason and the test silently stops covering anything.
	if out.String() == "" {
		t.Fatal("the fixture is meant to be broken; the probe said nothing")
	}
	if fails := e.GenFailures(); len(fails) != 0 {
		t.Errorf("a launch nothing can be attributed to must record no generator failure "+
			"(OQ-R3), got: %v", fails)
	}
	if err := genFailuresError(e); err != nil {
		t.Errorf("a launcher too old to say what it decided must never cost a jail; "+
			"genFailuresError returned: %v", err)
	}
}

// TestReachabilityProbeSurvivesAnUnwritableStderr. Every warning this file
// produces goes through e.warn, which no-ops on a nil Stderr — but a probe is the
// kind of code that grows a direct fmt.Fprintln, and the boot path constructs the
// Env before it assigns Stderr. A nil write here is a panic in PID 1's boot, which
// is a jail that does not start, reported as an entrypoint crash with no mention
// of networking.
func TestReachabilityProbeSurvivesAnUnwritableStderr(t *testing.T) {
	shrinkReachabilityBudget(t)
	dir := servicesDir(t)
	dead := deadEndpoint(t, dir, "journal")

	e := newReachabilityEnv(t, map[string]string{
		"JAIL_HOME": t.TempDir(),
		paths.ServiceEnvVarPrefix + "JOURNAL" + paths.ServiceEnvVarSuffix: dead,
	})
	e.Stderr = nil // as Main has it until boot.go assigns os.Stderr
	ProbeServiceReachability(e)
}

// TestReachabilityProbeSurvivesAMalformedEndpointFile. Each service is dialled on
// its OWN GOROUTINE, and a panic in a goroutine is not recoverable by the caller:
// it takes down the entrypoint process, which is a jail that never starts. Nothing
// in the boot wraps this call. So every shape the probe can be handed by a
// half-written, truncated or squatted endpoint path has to end in a warning.
//
// These are not hypothetical shapes. The endpoint file is published by a rename,
// but the PATH comes from a launcher-set environment variable that a `jail_endpoint`
// override in a third-party loophole manifest can point anywhere, including at a
// directory or at a file the host half is still writing.
func TestReachabilityProbeSurvivesAMalformedEndpointFile(t *testing.T) {
	shrinkReachabilityBudget(t)

	cases := []struct {
		name  string
		write func(t *testing.T, path string)
	}{
		{"empty file", func(t *testing.T, p string) { writeEndpointRaw(t, p, "") }},
		{"one field", func(t *testing.T, p string) { writeEndpointRaw(t, p, "127.0.0.1:1\n") }},
		{"cert is not base64", func(t *testing.T, p string) {
			writeEndpointRaw(t, p, "127.0.0.1:1 not-base64!!! "+strings.Repeat("a", 64)+"\n")
		}},
		{"cert is base64 but not a certificate", func(t *testing.T, p string) {
			writeEndpointRaw(t, p, "127.0.0.1:1 aGVsbG8= "+strings.Repeat("a", 64)+"\n")
		}},
		{"address does not split", func(t *testing.T, p string) {
			writeEndpointRaw(t, p, "not-a-host-port aGVsbG8= "+strings.Repeat("a", 64)+"\n")
		}},
		{"a directory sits where the endpoint should be", func(t *testing.T, p string) {
			if err := os.MkdirAll(p, 0o700); err != nil {
				t.Fatal(err)
			}
		}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := servicesDir(t)
			path := filepath.Join(dir, "host-processes"+paths.ServiceEndpointExt)
			tc.write(t, path)

			got := probeWarnings(t, map[string]string{
				"JAIL_HOME": t.TempDir(),
				paths.ServiceEnvVarPrefix + "HOST_PROCESSES" + paths.ServiceEnvVarSuffix: path,
			})
			if got == "" {
				t.Fatal("a service the probe cannot even read must still be reported")
			}
			if !strings.Contains(got, "host-processes") {
				t.Errorf("the warning must name the service, got:\n%s", got)
			}
		})
	}
}

// TestReachabilityProbeNeverOpensANonRegularEndpoint is the shape the malformed-file
// table above cannot express, because it does not end in a warning — it does not end.
//
// Reading the path OPENS it, and opening a fifo with no writer blocks forever. No
// timeout in this file can reach that: the dial timeout is never entered, and
// reachabilityBudget only bounds the retry loop. The result is PID 1 wedged in the boot
// path with nothing printed — a jail that never starts, which is strictly worse than the
// launch failure OQ-R2 is still debating.
//
// It is reachable without an attacker: /run/yolo-services is bind-mounted READ-WRITE,
// its per-jail directory is keyed on the container name and so is the same directory
// every launch, and the endpoint variable is wired on the LOOPHOLE being active rather
// than on the daemon having published.
//
// THE GUARD NO LONGER LIVES IN THIS PACKAGE — it is svcendpoint.Read's own stat gate
// (readEndpointFile), so every reader of an endpoint file inherits it and not just the
// boot probe. This test is deliberately KEPT AS AN END-TO-END ASSERTION anyway, against
// ProbeServiceReachability rather than against Read: what the boot path owes is not "the
// gate exists" but "a fifo produces a NAMED, non-escalating warning and the boot
// continues", and that is a property of this file's classification and wording, both of
// which could regress with svcendpoint untouched. svcendpoint's own
// TestReadRefusesNonRegularFiles covers the layer below.
//
// The assertion is time-bounded on purpose. A regression here HANGS rather than fails,
// and a hung test is reported as a package-wide timeout minutes later with no name
// attached to it — so the probe runs on its own goroutine and the deadline is the
// failure.
func TestReachabilityProbeNeverOpensANonRegularEndpoint(t *testing.T) {
	shrinkReachabilityBudget(t)

	cases := []struct {
		name string
		make func(t *testing.T, path string)
		want string // a word the warning must carry, so the reader knows what is there
	}{
		{
			name: "a fifo nobody is writing to",
			make: func(t *testing.T, p string) {
				if err := syscall.Mkfifo(p, 0o600); err != nil {
					t.Skipf("mkfifo unavailable here: %v", err)
				}
			},
			want: "named pipe",
		},
		{
			name: "a directory",
			make: func(t *testing.T, p string) {
				if err := os.MkdirAll(p, 0o700); err != nil {
					t.Fatal(err)
				}
			},
			want: "directory",
		},
		{
			// The shape the OTHER half of this directory leaves lying around. Every
			// per-jail loophole socket used to live here, and the transports moved out
			// one at a time (the relay's own socket left in 9b77742); a leftover from a
			// jail that predates the move, or a pack hook that binds one by hand, puts
			// a socket exactly where an endpoint file belongs. It is also the one
			// non-regular shape whose failure mode without the stat gate is NOT a hang:
			// open(2) on a unix socket gives ENXIO, which readPathError passes through
			// untouched as an untyped error — straight into faultUnreachable, the class
			// that sends the reader to the network for a local file.
			name: "a unix socket",
			make: func(t *testing.T, p string) {
				l, err := net.Listen("unix", p)
				if err != nil {
					t.Skipf("cannot bind a unix socket here: %v", err)
				}
				t.Cleanup(func() { _ = l.Close() })
			},
			want: "unix socket",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := servicesDir(t)
			path := filepath.Join(dir, "host-processes"+paths.ServiceEndpointExt)
			tc.make(t, path)

			vars := map[string]string{
				"JAIL_HOME": t.TempDir(),
				paths.ServiceEnvVarPrefix + "HOST_PROCESSES" + paths.ServiceEnvVarSuffix: path,
			}
			done := make(chan string, 1)
			go func() { done <- probeWarnings(t, vars) }()

			var got string
			select {
			case got = <-done:
			case <-time.After(10 * time.Second):
				t.Fatal("the probe never returned — it opened the path instead of stat'ing it first. " +
					"This is not a slow probe; a writer-less fifo blocks in open(2) forever, which " +
					"is PID 1 wedged in the boot with nothing printed.")
			}
			// The assertion is on the PHRASE, not on the bare word, because the bare
			// word is already in this warning twice over for the directory case: once
			// in the path (t.TempDir names its directory after the test) and once in
			// the standing advice about "this jail's services directory". Checked
			// against the word alone, the directory case stayed green with the
			// shape-naming replaced by a constant "not a regular file" — dead coverage
			// that looked healthy, measured while mutation-testing this.
			if !strings.Contains(got, "is a "+tc.want) {
				t.Errorf("the warning must name what is actually at the path (%q), got:\n%s", tc.want, got)
			}
			// And it must not be attributed to the network. Nothing about a local file
			// shape is a transport failure — a directory used to land there, via
			// classifyReachability's transport default over os.ReadFile's EISDIR.
			//
			// Since OQ-R4 the ATTRIBUTION is all this buys, because every class escalates:
			// what it still decides is whether the reader is sent to the pasta paragraph
			// (printed for faultUnreachable alone) or to the file the host never wrote.
			if strings.Contains(got, "cannot connect to the host service") {
				t.Errorf("a %s at the endpoint path is not a reachability failure and must never "+
					"reach the escalation set, got:\n%s", tc.want, got)
			}
		})
	}
}

// TestReachabilityProbeRefusesAnEnormousEndpointFile is the same argument one step
// along: an unbounded read has no ceiling, an endpoint is three fields under 2 KiB, and
// slurping a file something in that read-write directory grew without bound is an OOM
// in PID 1 rather than a warning.
//
// The ceiling is svcendpoint's, referenced rather than respelled — a second copy of the
// number here would be a boundary that drifts away from the one actually enforced, and
// this test would keep passing while testing nothing.
func TestReachabilityProbeRefusesAnEnormousEndpointFile(t *testing.T) {
	shrinkReachabilityBudget(t)
	dir := servicesDir(t)
	path := filepath.Join(dir, "host-processes"+paths.ServiceEndpointExt)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	// Sparse: the test cares about the declared SIZE, which is what the gate reads.
	if err := f.Truncate(svcendpoint.MaxEndpointFileSize + 1); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	got := probeWarnings(t, map[string]string{
		"JAIL_HOME": t.TempDir(),
		paths.ServiceEnvVarPrefix + "HOST_PROCESSES" + paths.ServiceEnvVarSuffix: path,
	})
	if !strings.Contains(got, "host-processes") {
		t.Errorf("the warning must name the service, got:\n%s", got)
	}
	if strings.Contains(got, "cannot connect to the host service") {
		t.Errorf("an oversized file is not a reachability failure, got:\n%s", got)
	}
	// The SIZE has to appear in the warning, and that is what makes this test
	// discriminating rather than accidentally green. A megabyte of NUL bytes is one
	// whitespace-free field, so with the ceiling removed entirely the probe reads the
	// whole thing and Parse rejects it — same fault class, same service name, same
	// two assertions above satisfied, and the OOM this cap exists to stop restored.
	// Only the byte count separates "refused to read it" from "read it and disliked
	// it" (measured: without this line, deleting the cap left this test passing).
	if !strings.Contains(got, strconv.Itoa(svcendpoint.MaxEndpointFileSize+1)) {
		t.Errorf("the warning must name the file's size, got:\n%s", got)
	}
}

// writeEndpointRaw drops arbitrary bytes at path, bypassing svcendpoint.Publish —
// which is the point: Publish only ever writes well-formed files, and the shapes
// under test are the ones a reader can be handed anyway.
func writeEndpointRaw(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestReachabilityProbeIgnoresLookalikeVariables. "A jail with no loopholes prints
// nothing" is only true if the ENDPOINT filter is exact, and the environment a
// jail boots with is not a curated list — env_sources hydration and the user's own
// shell put arbitrary names in it. Every variable below names a path that does not
// exist, so anything the filter lets through warns loudly and the silence is proof
// rather than an artefact of an empty matrix.
func TestReachabilityProbeIgnoresLookalikeVariables(t *testing.T) {
	shrinkReachabilityBudget(t)
	const absent = "/nonexistent/yolo-services/whatever.endpoint"

	got := probeWarnings(t, map[string]string{
		"JAIL_HOME": t.TempDir(),
		// The retiring AF_UNIX spelling — a bind-mounted socket with no
		// forwarding hop to get wrong.
		paths.ServiceEnvVarPrefix + "CGROUP_DELEGATE_SOCKET": absent,
		// Right prefix, no suffix at all.
		paths.ServiceEnvVarPrefix + "HOST_PROCESSES": absent,
		// Right suffix, wrong prefix.
		"MY_APP" + paths.ServiceEnvVarSuffix: absent,
		// Both affixes, but EMPTY — the launcher never wires a service without an
		// address, so an empty value is somebody else's variable, not a service
		// this jail is expected to reach.
		paths.ServiceEnvVarPrefix + "HOST_PROCESSES" + paths.ServiceEnvVarSuffix: "",
		// Ordinary jail environment, for good measure.
		"YOLO_VERSION": "9.9.9-test",
		"PATH":         "/bin",
	})
	if got != "" {
		t.Errorf("only YOLO_SERVICE_<NAME>_ENDPOINT with a value names a jail-facing service; "+
			"the probe spoke about something else:\n%s", got)
	}
}

// TestReachabilityProbeStaysWithinItsBudget. The budget is the thing that makes
// the eventual fatal survivable, so it must actually bound the probe — including
// when nothing answers and the retry loop is the only thing stopping it. A blocked
// probe is a jail that never starts.
func TestReachabilityProbeStaysWithinItsBudget(t *testing.T) {
	shrinkReachabilityBudget(t)
	// The blackhole spends one whole dial timeout, so the test costs about this much.
	// Unbounded retrying would cost a thousand of them, far past the 5s bound below.
	reachabilityBudget = 250 * time.Millisecond
	reachabilityDialTimeout = 250 * time.Millisecond
	reachabilityRetries = 1000 // as if it would retry forever

	// A listener that accepts and then says nothing: the TLS handshake hangs, so
	// only the dial timeout can end this. That is the blackhole shape — the one
	// case where the anti-starvation ceiling is genuinely spent.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			// Hold it open; never handshake.
			t.Cleanup(func() { _ = conn.Close() })
		}
	}()

	dir := servicesDir(t)
	path := filepath.Join(dir, "blackhole"+paths.ServiceEndpointExt)
	donor := deadEndpoint(t, dir, "donor")
	ep, err := svcendpoint.Read(donor)
	if err != nil {
		t.Fatal(err)
	}
	ep.HostPort = net.JoinHostPort("127.0.0.1", strconv.Itoa(ln.Addr().(*net.TCPAddr).Port))
	if err := svcendpoint.Publish(path, ep); err != nil {
		t.Fatal(err)
	}

	start := time.Now()
	got := probeWarnings(t, map[string]string{
		"JAIL_HOME": t.TempDir(),
		paths.ServiceEnvVarPrefix + "BLACKHOLE" + paths.ServiceEnvVarSuffix: path,
	})
	elapsed := time.Since(start)
	if elapsed > 5*time.Second {
		t.Errorf("the probe must be bounded by its budget (%s); it took %s",
			reachabilityBudget, elapsed)
	}
	if !strings.Contains(got, "blackhole") {
		t.Errorf("a service that never completes its handshake is unreachable and must be "+
			"reported, got:\n%s", got)
	}
}

// --- OQ-R2's severity: the scoping, the escalation set, and the escape hatch ---

// withReachabilityWarn runs the rest of the test in the mode this witness SHIPPED in
// until 2026-08-18, and restores the fatal afterwards.
//
// Warn mode is now a test seam and nothing else — no boot path can reach it — and it
// is kept for one property that is unobservable without it: the escape hatch may
// speak only where it is actually suppressing a launch failure, and the guard that
// enforces that (`reachabilityFatal &&` in reportUnusableServices) reads as dead
// weight in a binary that is always fatal. Deleting the guard is a one-character
// change that silently turns the override notice into something a user sees on
// launches it saved nothing on; this is the only thing that would notice.
func withReachabilityWarn(t *testing.T) {
	t.Helper()
	prev := reachabilityFatal
	t.Cleanup(func() { reachabilityFatal = prev })
	reachabilityFatal = false
}

// runProbe drives the probe over one env matrix and hands back both of its
// outputs: what it said, and whether it recorded a failure that would abort the
// boot. The second is the one the flip is about, and it is read through
// genFailuresError — the value Main actually branches on.
func runProbe(t *testing.T, vars map[string]string) (string, error) {
	t.Helper()
	var out strings.Builder
	e := newReachabilityEnv(t, vars)
	e.Stderr = &out
	ProbeServiceReachability(e)
	return out.String(), genFailuresError(e)
}

// brokenServiceVars is a jail with one enabled jail-facing service whose
// advertised address answers nothing — the shape of the real outage — plus
// whatever the launcher told this jail about host-loopback forwarding.
func brokenServiceVars(t *testing.T, extra map[string]string) map[string]string {
	t.Helper()
	vars := map[string]string{
		"JAIL_HOME": t.TempDir(),
		paths.ServiceEnvVarPrefix + "CLAUDE_OAUTH_BROKER" + paths.ServiceEnvVarSuffix: deadEndpoint(t, servicesDir(t), "claude-oauth-broker"),
	}
	for k, v := range extra {
		vars[k] = v
	}
	return vars
}

// TestReachabilityProbeScopesAnUnsupportedHostAsALimitation is the substantive
// half of "unsupported is not broken" (OQ-R3, which re-ruled refusal out the same
// day it ruled it in).
//
// On a host where yolo could not get the network stack to forward the host's
// loopback, an unreachable service is a KNOWN LIMITATION: the user has done nothing
// wrong, launching is the correct outcome, and no future severity may change that.
// It runs in the SHIPPED mode, which is now the fatal — a rule that only held while
// nothing was at stake was never the rule OQ-R3 needs. Without this scoping the two
// rulings collide and an old-passt host cannot launch a jail at all, which is
// precisely the refusal that was rejected.
func TestReachabilityProbeScopesAnUnsupportedHostAsALimitation(t *testing.T) {
	shrinkReachabilityBudget(t)

	got, err := runProbe(t, brokenServiceVars(t, map[string]string{
		paths.HostLoopbackEnvVar: paths.HostLoopbackUnsupported,
	}))
	if err != nil {
		t.Errorf("a host yolo could not ask must never fail a launch — that is OQ-R3's "+
			"refusal arriving by the back door. genFailuresError: %v", err)
	}
	if !strings.Contains(got, "claude-oauth-broker") {
		t.Errorf("the service must still be named, got:\n%s", got)
	}
	if !strings.Contains(got, "cannot reach services on the host") {
		t.Errorf("an unsupported host must be reported as a limitation, not as a fault, got:\n%s", got)
	}
	if strings.Contains(got, "so the network is not what is missing") {
		t.Errorf("this host did nothing wrong; calling it a fault sends the reader after the "+
			"wrong thing entirely. got:\n%s", got)
	}
	if strings.Contains(got, paths.AllowUnreachableServicesEnv) {
		t.Errorf("nothing was suppressed and nothing was at risk, so the escape hatch has no "+
			"business being mentioned, got:\n%s", got)
	}
}

// TestReachabilityProbeCallsRequestedForwardingAFault is the other side of the
// split. yolo asked this host's stack to forward loopback and the service is still
// unreachable, so the network option is the one thing already ruled out — saying so
// is what stops a reader spending an afternoon on pasta flags for a daemon that is
// simply not running.
//
// This is the disposition the fatal was written for, so the verdict and the refusal
// are asserted together: the same launch that gets the fault WORDING gets the fault
// SEVERITY, and a change that split them would leave a jail told it has a fault and
// started anyway.
func TestReachabilityProbeCallsRequestedForwardingAFault(t *testing.T) {
	shrinkReachabilityBudget(t)

	got, err := runProbe(t, brokenServiceVars(t, map[string]string{
		paths.HostLoopbackEnvVar: paths.HostLoopbackRequested,
	}))
	if err == nil {
		t.Error("forwarding was requested and the service is still unreachable — the case " +
			"OQ-R2's fatal exists for; genFailuresError returned nil")
	}
	if !strings.Contains(got, "so the network is not what is missing") {
		t.Errorf("a launch that requested forwarding and still cannot reach the service must be "+
			"attributed as a fault, got:\n%s", got)
	}
	if strings.Contains(got, "cannot reach services on the host") {
		t.Errorf("forwarding was requested, so this is not a host limitation, got:\n%s", got)
	}
	// The refusal has to carry the way past itself; the hatch is only silent where
	// it is suppressing nothing, and here it is the difference between a shell and
	// no jail.
	if !strings.Contains(got, paths.AllowUnreachableServicesEnv) {
		t.Errorf("a refusal must name the override that gets past it, got:\n%s", got)
	}
}

// TestReachabilityProbeExplainsASharedNamespaceOnItsOwnTerms is the third diagnosis,
// and the reason it is a paragraph of its own rather than a fourth caller of the wide
// one: in a jail that shares the launcher's network namespace there IS no forwarding
// hop, so every sentence about pasta, slirp4netns or the gateway name describes
// machinery that is not in the path. Printed here it would not be vague, it would be
// wrong — an afternoon spent on a network stack that this launch never used.
//
// The forbidden strings are the ACTIONABLE halves of the other three paragraphs —
// the command that names the rootless stack, the flag to upgrade for, the two verdict
// phrases — because each is a specific instruction to go and look somewhere this jail
// does not have. The shared text does name pasta and slirp4netns, and that is the
// opposite failure: it names them to say they are NOT in the path, which is the first
// thing a reader of this repo will otherwise go and check.
//
// OQ-R5 also puts this disposition in the ESCALATING set, and the two halves are
// asserted together on purpose. `shared` is the strongest case in the set — no
// forwarding hop means no host limitation to hide behind — so it refuses the launch;
// and the verdict it refuses with is the reason the widening could not ship before
// the spellings did, because the single verdict this file used to have opened "yolo
// requested host-loopback forwarding", which is false of a launch that never needed
// any. That phrase is in the forbidden list below for exactly that reason.
func TestReachabilityProbeExplainsASharedNamespaceOnItsOwnTerms(t *testing.T) {
	shrinkReachabilityBudget(t)

	got, err := runProbe(t, brokenServiceVars(t, map[string]string{
		paths.HostLoopbackEnvVar: paths.HostLoopbackShared,
	}))
	if err == nil {
		t.Error("a shared namespace has no forwarding hop to blame, which OQ-R5 calls the " +
			"strongest case in the set; genFailuresError returned nil")
	}
	if !strings.Contains(got, "claude-oauth-broker") {
		t.Errorf("the service must still be named, got:\n%s", got)
	}
	if !strings.Contains(got, "uses the network of the program that launched it") {
		t.Errorf("a shared namespace must be named as the reason there is nothing to forward, "+
			"got:\n%s", got)
	}
	for _, misleading := range []string{
		"podman info --format",                    // the unattributed paragraph's command
		"--map-host-loopback",                     // the flag an old-passt host is told to upgrade for
		"cannot reach services on the host",       // the unsupported verdict
		"yolo DID ask",                            // the fault paragraph's opening
		"yolo requested host-loopback forwarding", // the requested verdict's opening
	} {
		if strings.Contains(got, misleading) {
			t.Errorf("this jail has no forwarding hop, so %q sends the reader to check machinery "+
				"that is not in its path. got:\n%s", misleading, got)
		}
	}
	// And it has to leave the reader somewhere to go, or it is only a correction.
	if !strings.Contains(got, "yolo check") {
		t.Errorf("with the network ruled out, the daemon is the whole subject — say where to "+
			"look. got:\n%s", got)
	}
}

// TestReachabilityProbeRecordsWhichLauncherStateItSaw pins the four spellings and the
// name for having seen none, through the boot log — which is the only place the
// distinction is observable on a jail that is otherwise fine.
//
// `unknown` and an ABSENT variable behave identically (neither escalates, both get
// the same explanation), so the log line is what keeps them from collapsing into one
// state in practice. They mean different things about the LAUNCHER: "unknown" is a
// launcher that ran and reached no conclusion, "unattributed" is one too old to have
// the variable at all — since OQ-R6 that is the only thing absence can mean, and it
// is the first thing to check when a jail's disposition looks wrong.
func TestReachabilityProbeRecordsWhichLauncherStateItSaw(t *testing.T) {
	shrinkReachabilityBudget(t)

	cases := map[string]string{
		paths.HostLoopbackRequested:   "disposition=" + paths.HostLoopbackRequested,
		paths.HostLoopbackShared:      "disposition=" + paths.HostLoopbackShared,
		paths.HostLoopbackUnsupported: "disposition=" + paths.HostLoopbackUnsupported,
		paths.HostLoopbackUnknown:     "disposition=" + paths.HostLoopbackUnknown,
		// The launcher that predates the variable, and the one that is newer than
		// this image and invented a state: both land on the same name, and neither
		// may be read as a claim.
		"":                             "disposition=unattributed",
		"a-spelling-from-a-newer-yolo": "disposition=unattributed",
	}
	for value, want := range cases {
		t.Run(orNone(value), func(t *testing.T) {
			dir := servicesDir(t)
			vars := map[string]string{
				"JAIL_HOME": t.TempDir(),
				paths.ServiceEnvVarPrefix + "HOST_PROCESSES" + paths.ServiceEnvVarSuffix: liveEndpoint(t, dir, "host-processes"),
			}
			if value != "" {
				vars[paths.HostLoopbackEnvVar] = value
			}
			_, log, err := runProbeBothSinks(t, vars)
			if err != nil {
				t.Fatalf("a reachable service must not fail the launch: %v", err)
			}
			if !strings.Contains(log, want) {
				t.Errorf("the record must name the state the launcher reported; missing %q\n--- log ---\n%s",
					want, log)
			}
		})
	}
}

// TestReachabilityProbeRefusesAFaultAndNamesTheWayPast asserts both halves of
// OQ-R2's ruling at once: a fault aborts the boot, and the refusal names the way
// past itself.
//
// The escape hatch is not optional politeness here. The daemon the user has to fix
// is on the HOST, and the shell they would fix it from is in the jail that just
// refused to start; a fatal with no override is a tool that locks the door and
// posts the key inside.
func TestReachabilityProbeRefusesAFaultAndNamesTheWayPast(t *testing.T) {
	shrinkReachabilityBudget(t)

	got, err := runProbe(t, brokenServiceVars(t, map[string]string{
		paths.HostLoopbackEnvVar: paths.HostLoopbackRequested,
	}))
	if err == nil {
		t.Fatal("a requested-and-still-unreachable service is what OQ-R2's fatal is for; " +
			"genFailuresError returned nil")
	}
	if !strings.Contains(err.Error(), "claude-oauth-broker") {
		t.Errorf("the abort must name the service that caused it, got: %v", err)
	}
	if !strings.Contains(got, paths.AllowUnreachableServicesEnv+"=1") {
		t.Errorf("a refusal must name the override that gets past it, or the user cannot open a "+
			"shell to fix the daemon that is failing. got:\n%s", got)
	}
}

// TestReachabilityProbeEscapeHatchKeepsTheJail: the hatch, honoured. It mirrors
// YOLO_ALLOW_STALE_IMAGE in both directions — the launch proceeds, AND the output
// says what is being suppressed rather than going quiet, including the part that
// matters most: nothing was repaired.
func TestReachabilityProbeEscapeHatchKeepsTheJail(t *testing.T) {
	shrinkReachabilityBudget(t)

	got, err := runProbe(t, brokenServiceVars(t, map[string]string{
		paths.HostLoopbackEnvVar:          paths.HostLoopbackRequested,
		paths.AllowUnreachableServicesEnv: "1",
	}))
	if err != nil {
		t.Errorf("%s must keep the jail launching: %v", paths.AllowUnreachableServicesEnv, err)
	}
	if !strings.Contains(got, paths.AllowUnreachableServicesEnv) {
		t.Errorf("a hatch that suppresses a launch failure silently is indistinguishable from a "+
			"jail with no problem, got:\n%s", got)
	}
	if !strings.Contains(got, "so the jail starts although it cannot reach the service 'claude-oauth-broker'") {
		t.Errorf("the override must state, in a sentence that parses, that it is continuing anyway, got:\n%s", got)
	}
	if !strings.Contains(got, "claude-oauth-broker") {
		t.Errorf("the override must name what it is continuing past, got:\n%s", got)
	}
}

// TestReachabilityProbeHatchStaysQuietWhereItSuppressesNothing is the hatch's OTHER
// contract, and the one a green suite was not holding: it may only speak where it is
// actually saving a launch.
//
// The sibling tests assert that the hatch is not mentioned — but they never SET it,
// so they hold whatever the code does with it. What goes wrong is not cosmetic: the
// override notice REPLACES the finding, so a user who set the variable once — on the
// host, in front of `yolo`, from where it is forwarded into every jail — would get
// "CONTINUING with … unusable" on a launch that was never at risk, and would lose the
// attribution that says where to look. That is the same rule
// internal/cli/run/hostloopback.go's own opt-out follows, and it is pinned there.
//
// There are two ways to be suppressing nothing and they are guarded by two different
// pieces of code, so both are here:
//
//   - A DISPOSITION THAT CANNOT ESCALATE. This is the live one — `unsupported` on a
//     shipped, fatal binary — and what keeps it quiet is the early return in
//     ProbeServiceReachability, not the hatch's own guard.
//   - WARN MODE, which no boot path can reach any more and which exists as a test seam
//     for precisely this: it is the only thing that would notice `reachabilityFatal &&`
//     being dropped from reportUnusableServices, since in a binary that is always fatal
//     that conjunct is a tautology.
func TestReachabilityProbeHatchStaysQuietWhereItSuppressesNothing(t *testing.T) {
	shrinkReachabilityBudget(t)

	t.Run("a disposition that cannot escalate", func(t *testing.T) {
		got, err := runProbe(t, brokenServiceVars(t, map[string]string{
			paths.HostLoopbackEnvVar:          paths.HostLoopbackUnsupported,
			paths.AllowUnreachableServicesEnv: "1",
		}))
		if err != nil {
			t.Errorf("OQ-R3 keeps this launch alive with or without the hatch: %v", err)
		}
		if !strings.Contains(got, "cannot reach services on the host") {
			t.Errorf("the hatch suppressed a finding it was not saving anything from — the "+
				"limitation attribution is the whole content of this warning. got:\n%s", got)
		}
		if strings.Contains(got, "CONTINUING") {
			t.Errorf("nothing was continued past: this host was never going to be refused, "+
				"and an override that announces itself on launches it is not saving is one "+
				"people stop reading. got:\n%s", got)
		}
		if strings.Contains(got, paths.AllowUnreachableServicesEnv) {
			t.Errorf("the hatch must stay quiet while it is suppressing nothing, got:\n%s", got)
		}
	})

	t.Run("warn mode", func(t *testing.T) {
		withReachabilityWarn(t)

		got, err := runProbe(t, brokenServiceVars(t, map[string]string{
			paths.HostLoopbackEnvVar:          paths.HostLoopbackRequested,
			paths.AllowUnreachableServicesEnv: "1",
		}))
		if err != nil {
			t.Errorf("a warn-mode witness may not abort the boot: %v", err)
		}
		if !strings.Contains(got, "so the network is not what is missing") {
			t.Errorf("the hatch suppressed a finding it was not saving anything from — the "+
				"fault attribution is the whole content of this warning. got:\n%s", got)
		}
		if strings.Contains(got, "CONTINUING") {
			t.Errorf("nothing was continued past: the launch was never at risk in warn mode. "+
				"got:\n%s", got)
		}
		if strings.Contains(got, paths.AllowUnreachableServicesEnv) {
			t.Errorf("the hatch must stay quiet while it is suppressing nothing, got:\n%s", got)
		}
	})
}

// TestReachabilityProbeFatalModeStaysSilentOnAHealthyJail. The single most
// important property of the flip: a working jail must be untouched by it. A fatal
// that fires on a reachable service is not a strict check, it is a product that
// will not start.
func TestReachabilityProbeFatalModeStaysSilentOnAHealthyJail(t *testing.T) {
	shrinkReachabilityBudget(t)
	dir := servicesDir(t)

	got, err := runProbe(t, map[string]string{
		"JAIL_HOME":              t.TempDir(),
		paths.HostLoopbackEnvVar: paths.HostLoopbackRequested,
		paths.ServiceEnvVarPrefix + "HOST_PROCESSES" + paths.ServiceEnvVarSuffix: liveEndpoint(t, dir, "host-processes"),
	})
	if err != nil {
		t.Errorf("a reachable service must not fail the launch, even in fatal mode: %v", err)
	}
	if got != "" {
		t.Errorf("silence is the healthy output in every mode, got:\n%s", got)
	}
}

// TestReachabilityProbeEscalatesOnTheDispositionAndNotTheFault is the whole severity
// rule stated as a sweep rather than as a handful of examples, in the mode that ships.
// Every cell of {what shape the endpoint is in} × {what the launcher said} × {is the
// hatch set} is driven through genFailuresError — the value Main branches on, and so
// the only honest subject — and the expected answer is computed from the two axes that
// are allowed to matter.
//
// The point of the sweep is the SHAPE axis being absent from that computation. Since
// OQ-R4 the fault class does not enter into severity at all: an endpoint the host never
// published, one that does not parse, a directory squatting the path and an address
// that answers nothing are four different things to go and fix and the same thing to a
// jail, which is a transport it was promised and does not have. Before the widening,
// three of these four columns were warnings and one was a refusal.
//
// The disposition axis carries a value this binary does not know, because the image and
// the launcher version independently (AGENTS.md: the baked binaries are frozen at the
// last host `just load`), and an unrecognised spelling must never be read as permission
// to fail a launch. The hatch axis carries "0" and "false" because the hatch is an "any
// non-empty value" switch, and a reader who assumes otherwise would be wrong in the
// direction that keeps a jail down.
func TestReachabilityProbeEscalatesOnTheDispositionAndNotTheFault(t *testing.T) {
	shrinkReachabilityBudget(t)

	shapes := map[string]func(t *testing.T, dir string) string{
		"an address that answers nothing": func(t *testing.T, dir string) string {
			return deadEndpoint(t, dir, "claude-oauth-broker")
		},
		"an endpoint the host never published": func(t *testing.T, dir string) string {
			return filepath.Join(dir, "claude-oauth-broker"+paths.ServiceEndpointExt)
		},
		"a truncated endpoint file": func(t *testing.T, dir string) string {
			p := filepath.Join(dir, "claude-oauth-broker"+paths.ServiceEndpointExt)
			writeEndpointRaw(t, p, "127.0.0.1:1\n")
			return p
		},
		"a directory where the endpoint belongs": func(t *testing.T, dir string) string {
			p := filepath.Join(dir, "claude-oauth-broker"+paths.ServiceEndpointExt)
			if err := os.MkdirAll(p, 0o700); err != nil {
				t.Fatal(err)
			}
			return p
		},
	}
	// The second field is the whole of what severity is allowed to depend on. Absent,
	// unsupported, unknown and a spelling from the future are all false, and OQ-R3 is
	// the reason: a host yolo could not ask, or a launch nothing was established
	// about, must never be refused for what it cannot help.
	dispositions := []struct {
		value     string
		escalates bool
	}{
		{"", false},
		{paths.HostLoopbackRequested, true},
		{paths.HostLoopbackShared, true},
		{paths.HostLoopbackUnsupported, false},
		{paths.HostLoopbackUnknown, false},
		{"a-spelling-from-a-newer-launcher", false},
	}
	hatches := []string{"", "1", "0", "false"}

	for shapeName, mkShape := range shapes {
		for _, disp := range dispositions {
			for _, hatch := range hatches {
				name := shapeName + "/disposition=" + orNone(disp.value) + "/hatch=" + orNone(hatch)
				t.Run(name, func(t *testing.T) {
					vars := map[string]string{
						"JAIL_HOME": t.TempDir(),
						paths.ServiceEnvVarPrefix + "CLAUDE_OAUTH_BROKER" + paths.ServiceEnvVarSuffix: mkShape(t, servicesDir(t)),
					}
					if disp.value != "" {
						vars[paths.HostLoopbackEnvVar] = disp.value
					}
					if hatch != "" {
						vars[paths.AllowUnreachableServicesEnv] = hatch
					}
					got, err := runProbe(t, vars)

					// The hatch is the second gate and it applies only where there was
					// something to suppress: an escalating launch with any non-empty value
					// keeps its jail, and says so.
					wantAbort := disp.escalates && hatch == ""
					switch {
					case wantAbort && err == nil:
						t.Errorf("this launch is enabled-and-unusable with a disposition that can "+
							"carry a verdict; it must refuse (OQ-R2/R4). output:\n%s", got)
					case !wantAbort && err != nil:
						t.Errorf("nothing here may cost a jail: %v", err)
					}
					if disp.escalates && hatch != "" && !strings.Contains(got, "so the jail starts although") {
						t.Errorf("the hatch saved this launch and must say so, got:\n%s", got)
					}
					// Guard the guard: a sweep whose fixtures stopped being broken would
					// pass for the wrong reason and cover nothing.
					if got == "" {
						t.Error("the fixture is meant to be broken; the probe said nothing")
					}
				})
			}
		}
	}
}

// orNone renders an empty axis value as something a subtest name can carry.
func orNone(s string) string {
	if s == "" {
		return "absent"
	}
	return s
}

// TestReachabilityProbeNeverEscalatesWhatItCannotAttribute sweeps the values that
// mean "the launcher established nothing": `unknown` (an explicit network.mode, the
// YOLO_NO_HOST_LOOPBACK opt-out, a rootful or unrecognised runtime, Apple
// Container), absent — which since OQ-R6 means a launcher older than the variable —
// empty, and a spelling from some future launcher this binary does not know.
//
// The last two are the ones worth having a test for. The image and the launcher
// version independently (AGENTS.md: the baked binaries are frozen at the last host
// `just load`), so an unrecognised value is a real state, and reading one as
// permission to fail a launch would turn a version skew into a jail nobody can
// start. `unknown` is here because it is now a POSITIVE claim on the wire — the
// launcher asserting it has no opinion — and a positive claim is exactly the kind of
// thing a future edit might mistake for something to act on.
func TestReachabilityProbeNeverEscalatesWhatItCannotAttribute(t *testing.T) {
	shrinkReachabilityBudget(t)

	cases := map[string]map[string]string{
		"absent":                 {},
		"empty":                  {paths.HostLoopbackEnvVar: ""},
		"unknown":                {paths.HostLoopbackEnvVar: paths.HostLoopbackUnknown},
		"a value we do not know": {paths.HostLoopbackEnvVar: "requested-via-some-future-mechanism"},
	}
	for name, extra := range cases {
		t.Run(name, func(t *testing.T) {
			got, err := runProbe(t, brokenServiceVars(t, extra))
			if err != nil {
				t.Errorf("an unattributable failure must never abort the boot: %v", err)
			}
			if !strings.Contains(got, "cannot connect to the host service") {
				t.Errorf("it must still be reported, just not escalated, got:\n%s", got)
			}
		})
	}
}

// TestBootRunsTheWitnessAboveTheGateThatAbortsTheBoot: the witness must run AFTER every
// generator — an unreachable daemon reports both on the same boot instead of one per restart
// (A12's rule, which genStep already follows) — and BEFORE genFailuresError, or its
// e.genFailure lands after the value Main branches on has already been read and the refusal
// simply never happens. Neither half is visible in a diff that moves one line, and the second
// half is a fatal that silently reverts to a warning.
//
// The first half is the table's: the probe is the container boot's LAST step. The second is
// Main's, which runs the whole table above the gate (TestBothBootsRunTheTable).
func TestBootRunsTheWitnessAboveTheGateThatAbortsTheBoot(t *testing.T) {
	names := bootStepNames(bootContainer)
	if len(names) == 0 || names[len(names)-1] != "probe_service_reachability" {
		t.Errorf("the witness must be the container boot's last step, after every generator, "+
			"or a boot with two problems reports one of them per restart (A12): %v", names)
	}
	src, err := os.ReadFile(filepath.Join(repoRoot(t), "internal", "entrypoint", "boot.go"))
	if err != nil {
		t.Fatalf("reading boot.go: %v", err)
	}
	run := callIndex(string(src), "runBootSteps(&bootRun{e: e, target: bootContainer")
	gate := callIndex(string(src), "if err := genFailuresError(e); err != nil {")
	if run < 0 || gate < 0 || run > gate {
		t.Errorf("the witness must run BEFORE genFailuresError, or the failure it records is "+
			"collected after the boot has already decided to continue (table=%d, gate=%d)", run, gate)
	}
}

// runProbeBothSinks runs the witness with the terminal and the log-only sink kept
// SEPARATE, which is the whole point of Env.LogOnly: a healthy launch must stay
// silent for the person watching it while still leaving evidence for the person
// reading the log afterwards.
func runProbeBothSinks(t *testing.T, vars map[string]string) (term, log string, err error) {
	t.Helper()
	var termBuf, logBuf strings.Builder
	e := newReachabilityEnv(t, vars)
	e.Stderr = &termBuf
	e.LogOnly = &logBuf
	ProbeServiceReachability(e)
	return termBuf.String(), logBuf.String(), genFailuresError(e)
}

// A witness that says nothing when healthy is indistinguishable from a witness that
// never ran — and once the flip lands, "no complaint" IS the evidence the launch was
// allowed on. So the healthy boot has to leave a positive record, in the log only.
//
// Observed 2026-08-18 at a real boot: the entrypoint's log carried the config-render
// notices and the cgroup line and NOTHING from this witness, which was correct and
// unreadable. Establishing that it had run took the perf log and a grep.
func TestReachabilityProbeRecordsThatItRanOnAHealthyJail(t *testing.T) {
	shrinkReachabilityBudget(t)
	dir := servicesDir(t)

	term, log, err := runProbeBothSinks(t, map[string]string{
		"JAIL_HOME":              t.TempDir(),
		paths.HostLoopbackEnvVar: paths.HostLoopbackRequested,
		paths.ServiceEnvVarPrefix + "HOST_PROCESSES" + paths.ServiceEnvVarSuffix: liveEndpoint(t, dir, "host-processes"),
	})
	if err != nil {
		t.Fatalf("a reachable service must not fail the launch: %v", err)
	}

	// The terminal is unchanged: silence is still the healthy output there.
	if term != "" {
		t.Errorf("a healthy jail must stay silent on the TERMINAL, got:\n%s", term)
	}
	// The log is not.
	for _, want := range []string{"reachability:", "1/1", "requested"} {
		if !strings.Contains(log, want) {
			t.Errorf("the boot log must record that the witness ran; missing %q\n--- log ---\n%s", want, log)
		}
	}
}

// The record has to be TRUE, not merely present: a count that cannot distinguish a
// reachable service from a broken one is worse than no count, because it reads as
// confirmation.
func TestReachabilityRecordCountsOnlyWhatItReached(t *testing.T) {
	shrinkReachabilityBudget(t)
	dir := servicesDir(t)

	_, log, _ := runProbeBothSinks(t, map[string]string{
		"JAIL_HOME":              t.TempDir(),
		paths.HostLoopbackEnvVar: paths.HostLoopbackUnsupported,
		paths.ServiceEnvVarPrefix + "HOST_PROCESSES" + paths.ServiceEnvVarSuffix:      liveEndpoint(t, dir, "host-processes"),
		paths.ServiceEnvVarPrefix + "CLAUDE_OAUTH_BROKER" + paths.ServiceEnvVarSuffix: deadEndpoint(t, dir, "claude-oauth-broker"),
	})

	if !strings.Contains(log, "1/2") {
		t.Errorf("one of two services was unreachable; the log must say so\n--- log ---\n%s", log)
	}
	if !strings.Contains(log, "unsupported") {
		t.Errorf("the record must carry the disposition that governs severity\n--- log ---\n%s", log)
	}
}

// A nil LogOnly is every caller that is not a real boot, including every other test
// in this file. It must not panic and must not leak the record onto the terminal.
func TestReachabilityRecordIsSilentWithNoLog(t *testing.T) {
	shrinkReachabilityBudget(t)
	dir := servicesDir(t)

	got, err := runProbe(t, map[string]string{
		"JAIL_HOME": t.TempDir(),
		paths.ServiceEnvVarPrefix + "HOST_PROCESSES" + paths.ServiceEnvVarSuffix: liveEndpoint(t, dir, "host-processes"),
	})
	if err != nil {
		t.Fatalf("unexpected failure: %v", err)
	}
	if got != "" {
		t.Errorf("the log-only record must never reach Stderr, got:\n%s", got)
	}
}

// In a real boot both sinks are the SAME FILE, so their relative order is a real
// property that two separate test buffers cannot see. Observed 2026-08-18 in an
// actual boot log: the summary landed between a service's warning and the
// explanation of that warning, splitting the two things a reader holds together.
func TestReachabilityRecordLandsAfterTheFindingsItSummarises(t *testing.T) {
	shrinkReachabilityBudget(t)

	// One buffer for both sinks: this IS the boot log's shape.
	var both strings.Builder
	e := newReachabilityEnv(t, brokenServiceVars(t, map[string]string{
		paths.HostLoopbackEnvVar: paths.HostLoopbackRequested,
	}))
	e.Stderr = &both
	e.LogOnly = &both
	ProbeServiceReachability(e)

	out := both.String()
	summary := strings.Index(out, "reachability:")
	if summary < 0 {
		t.Fatalf("no summary recorded:\n%s", out)
	}
	// The explanation is the last thing the witness says about a broken service.
	explain := strings.LastIndex(out, paths.AllowUnreachableServicesEnv+"=1 yolo")
	if explain < 0 {
		t.Fatalf("no explanation emitted for a broken service:\n%s", out)
	}
	if summary < explain {
		t.Errorf("the summary must not split a finding from its explanation\n"+
			"  summary at %d, explanation ends at %d\n--- output ---\n%s", summary, explain, out)
	}
}

// livePlainEndpoint stands a real PLAIN tcp listener and publishes its address
// in the plain endpoint format — the wire-bridge's shape (svcendpoint.ParsePlain:
// one bare host:port line, no credential). The accept-and-drop loop is the same
// stand-in liveEndpoint uses, because connect-then-close is what the plain dial
// does too.
func livePlainEndpoint(t *testing.T, dir, name string) string {
	t.Helper()
	path := filepath.Join(dir, name+paths.ServiceEndpointExt)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			_ = conn.Close()
		}
	}()
	if err := os.WriteFile(path, []byte(ln.Addr().String()+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// deadPlainEndpoint publishes a WELL-FORMED plain endpoint whose port answers
// nothing — the plain twin of deadEndpoint, and the only honest way to produce
// "the file is perfect, the address is dead" without a second netns.
func deadPlainEndpoint(t *testing.T, dir, name string) string {
	t.Helper()
	path := filepath.Join(dir, name+paths.ServiceEndpointExt)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(addr+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestReachabilityProbeCoversAPlainService: the witness's §5 promise to the
// wire-bridge — a service that publishes a plain endpoint is witnessed like any
// other, silent when its listener answers and attributed UNREACHABLE (with the
// address, not a malformed-file complaint) when it does not. The dead half is
// the one that would be loud if the sniff ever regressed to TLS-only: a plain
// file misread as an unpublished endpoint would refuse every bridged launch
// that merely started slowly.
func TestReachabilityProbeCoversAPlainService(t *testing.T) {
	shrinkReachabilityBudget(t)
	dir := servicesDir(t)

	path := livePlainEndpoint(t, dir, "wire-bridge")
	if got := probeWarnings(t, map[string]string{
		"JAIL_HOME": t.TempDir(),
		paths.ServiceEnvVarPrefix + "WIRE_BRIDGE" + paths.ServiceEnvVarSuffix: path,
	}); got != "" {
		t.Errorf("a plain service with a live listener must be silent, got:\n%s", got)
	}

	path = deadPlainEndpoint(t, dir, "wire-bridge")
	got := probeWarnings(t, map[string]string{
		"JAIL_HOME": t.TempDir(),
		paths.ServiceEnvVarPrefix + "WIRE_BRIDGE" + paths.ServiceEnvVarSuffix: path,
	})
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	wantAddr := strings.TrimSpace(string(data))
	if !strings.Contains(got, "wire-bridge") || !strings.Contains(got, wantAddr) {
		t.Errorf("the warning must name the plain service and its advertised address (%s):\n%s",
			wantAddr, got)
	}
	if !strings.Contains(got, "cannot connect to the host service") {
		t.Errorf("a dead plain listener is an unreachable fault, not an unpublished file:\n%s", got)
	}
}

// The witness runs under a progress line (a blackholed service costs a 30 s dial
// plus retries) that is opened before it and closed after it. Source-pinned for the
// reason the ordering test above is: Main is not drivable from a unit test.
func TestTheWitnessRunsUnderAProgressLine(t *testing.T) {
	src, err := os.ReadFile(filepath.Join(repoRoot(t), "internal", "entrypoint", "bootsteps.go"))
	if err != nil {
		t.Fatalf("reading bootsteps.go: %v", err)
	}
	got := string(src)
	open := strings.Index(got, `reach := b.e.progress("Checking that the jail can reach its host services")`)
	probe := strings.Index(got, "ProbeServiceReachability(b.e)")
	closeAt := strings.Index(got, `reach.Done("")`)
	if open < 0 || probe < open || closeAt < probe {
		t.Errorf("want the progress line opened before the witness and closed after it "+
			"(open=%d, probe=%d, close=%d)", open, probe, closeAt)
	}
}

func TestUnusableServicesMessageOnAttachNamesYoloStopAndNotColdBoot(t *testing.T) {
	for _, disp := range []loopbackDisposition{dispositionRequested, dispositionShared} {
		msg := unusableServicesMessage(disp, []string{"host-processes"}, true, false, true)
		for _, forbid := range []string{
			"yolo did not start the jail",
			"yolo removes this container now",
		} {
			if strings.Contains(msg, forbid) {
				t.Errorf("attach message (%v) printed cold-boot text %q:\n%s", disp, forbid, msg)
			}
		}
		for _, want := range []string{
			"host services are gone",
			"yolo stop",
			"relaunch",
		} {
			if !strings.Contains(msg, want) {
				t.Errorf("attach message (%v) missing %q:\n%s", disp, want, msg)
			}
		}
	}
}

func TestProbeServiceReachabilityOnAttachEmitsAttachRefusalWording(t *testing.T) {
	shrinkReachabilityBudget(t)
	var out strings.Builder
	e := newReachabilityEnv(t, map[string]string{
		paths.HostLoopbackEnvVar:               "requested",
		"YOLO_SERVICE_HOST_PROCESSES_ENDPOINT": filepath.Join(t.TempDir(), "missing.endpoint"),
	})
	e.Stderr = &out
	e.attachSession = true

	ProbeServiceReachability(e)

	got := out.String()
	for _, forbid := range []string{
		"yolo did not start the jail",
		"yolo removes this container now",
	} {
		if strings.Contains(got, forbid) {
			t.Errorf("ProbeServiceReachability on attach printed cold-boot text %q:\n%s", forbid, got)
		}
	}
	for _, want := range []string{
		"host services are gone",
		"yolo stop",
		"relaunch",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("ProbeServiceReachability on attach missing %q:\n%s", want, got)
		}
	}
	if len(e.serviceRefusals) == 0 {
		t.Error("expected attach ProbeServiceReachability to record a service refusal")
	}
}

// TestReachabilityProbeConsolidatesMultipleUnpublishedEndpoints pins the
// consolidated warning summary when multiple (or all) expected endpoint files
// are missing, while TestReachabilityProbeAttributesAnUnpublishedEndpoint keeps
// the single-endpoint warning behavior pinned.
func TestReachabilityProbeConsolidatesMultipleUnpublishedEndpoints(t *testing.T) {
	shrinkReachabilityBudget(t)

	t.Run("multiple missing endpoints in one directory", func(t *testing.T) {
		dir := servicesDir(t)
		vars := map[string]string{
			"JAIL_HOME": t.TempDir(),
			paths.ServiceEnvVarPrefix + "WIRE_BRIDGE" + paths.ServiceEnvVarSuffix:         filepath.Join(dir, "wire-bridge"+paths.ServiceEndpointExt),
			paths.ServiceEnvVarPrefix + "CLAUDE_OAUTH_BROKER" + paths.ServiceEnvVarSuffix: filepath.Join(dir, "claude-oauth-broker"+paths.ServiceEndpointExt),
			paths.ServiceEnvVarPrefix + "HOST_PROCESSES" + paths.ServiceEnvVarSuffix:      filepath.Join(dir, "host-processes"+paths.ServiceEndpointExt),
			paths.ServiceEnvVarPrefix + "JOURNAL" + paths.ServiceEnvVarSuffix:             filepath.Join(dir, "journal"+paths.ServiceEndpointExt),
		}

		got := probeWarnings(t, vars)
		if n := strings.Count(got, "Warning:"); n != 1 {
			t.Errorf("expected exactly 1 consolidated Warning block, got %d:\n%s", n, got)
		}
		if strings.Contains(got, "has no usable connection details") {
			t.Errorf("must not repeat the per-service singular warning block:\n%s", got)
		}
		if !strings.Contains(got, "4 host services") {
			t.Errorf("expected count of affected services in summary, got:\n%s", got)
		}
		if !strings.Contains(got, dir) {
			t.Errorf("expected shared services directory %q in summary, got:\n%s", dir, got)
		}

		expectedOrder := []string{"claude-oauth-broker", "host-processes", "journal", "wire-bridge"}
		prevIdx := -1
		for _, svc := range expectedOrder {
			idx := strings.Index(got, svc)
			if idx < 0 {
				t.Fatalf("consolidated warning must name service %q, got:\n%s", svc, got)
			}
			if idx <= prevIdx {
				t.Errorf("services must appear in deterministic sorted order (%v), got:\n%s", expectedOrder, got)
			}
			prevIdx = idx
		}

		// With an escalating disposition, the consolidated warning still pairs with
		// the launch refusal naming all affected services.
		vars[paths.HostLoopbackEnvVar] = paths.HostLoopbackRequested
		gotFatal, err := runProbe(t, vars)
		if err == nil {
			t.Fatal("expected refusal when disposition escalates and multiple endpoints are missing")
		}
		for _, svc := range expectedOrder {
			if !strings.Contains(err.Error(), svc) {
				t.Errorf("refusal error must name %q, got: %v", svc, err)
			}
		}
		if n := strings.Count(gotFatal, "Warning:"); n != 1 {
			t.Errorf("expected 1 consolidated Warning block even when escalating, got %d:\n%s", n, gotFatal)
		}
	})

	t.Run("multiple missing endpoints across different directories", func(t *testing.T) {
		dirA := servicesDir(t)
		dirB := servicesDir(t)
		got := probeWarnings(t, map[string]string{
			"JAIL_HOME": t.TempDir(),
			paths.ServiceEnvVarPrefix + "HOST_PROCESSES" + paths.ServiceEnvVarSuffix: filepath.Join(dirA, "host-processes"+paths.ServiceEndpointExt),
			paths.ServiceEnvVarPrefix + "JOURNAL" + paths.ServiceEnvVarSuffix:        filepath.Join(dirB, "journal"+paths.ServiceEndpointExt),
		})
		if n := strings.Count(got, "Warning:"); n != 1 {
			t.Errorf("expected 1 consolidated Warning block, got %d:\n%s", n, got)
		}
		if !strings.Contains(got, "2 host services (host-processes, journal)") {
			t.Errorf("expected both services named in summary, got:\n%s", got)
		}
		if strings.Contains(got, dirA) || strings.Contains(got, dirB) {
			t.Errorf("when missing endpoints live in different directories, summary should not claim one directory:\n%s", got)
		}
	})

	t.Run("mixed unpublished and unreachable services", func(t *testing.T) {
		dir := servicesDir(t)
		dead := deadEndpoint(t, dir, "claude-oauth-broker")
		got := probeWarnings(t, map[string]string{
			"JAIL_HOME": t.TempDir(),
			paths.ServiceEnvVarPrefix + "CLAUDE_OAUTH_BROKER" + paths.ServiceEnvVarSuffix: dead,
			paths.ServiceEnvVarPrefix + "HOST_PROCESSES" + paths.ServiceEnvVarSuffix:      filepath.Join(dir, "host-processes"+paths.ServiceEndpointExt),
			paths.ServiceEnvVarPrefix + "JOURNAL" + paths.ServiceEnvVarSuffix:             filepath.Join(dir, "journal"+paths.ServiceEndpointExt),
		})
		if n := strings.Count(got, "no usable connection details"); n != 1 {
			t.Errorf("expected 1 consolidated unpublished warning, got %d:\n%s", n, got)
		}
		if !strings.Contains(got, "2 host services (host-processes, journal)") {
			t.Errorf("expected unpublished summary for host-processes and journal, got:\n%s", got)
		}
		if !strings.Contains(got, "cannot connect to the host service 'claude-oauth-broker'") {
			t.Errorf("expected unreachable warning for claude-oauth-broker, got:\n%s", got)
		}
	})

	t.Run("native sandbox wording", func(t *testing.T) {
		dir := servicesDir(t)
		var out strings.Builder
		e := newReachabilityEnv(t, map[string]string{
			"JAIL_HOME": t.TempDir(),
			paths.ServiceEnvVarPrefix + "HOST_PROCESSES" + paths.ServiceEnvVarSuffix: filepath.Join(dir, "host-processes"+paths.ServiceEndpointExt),
			paths.ServiceEnvVarPrefix + "JOURNAL" + paths.ServiceEnvVarSuffix:        filepath.Join(dir, "journal"+paths.ServiceEndpointExt),
		})
		e.GNUStat = false
		e.Stderr = &out
		ProbeServiceReachability(e)
		got := out.String()
		if !strings.Contains(got, "this session's services directory") {
			t.Errorf("expected native sandbox wording in consolidated warning, got:\n%s", got)
		}
	})
}

func TestReachabilityTestsIsolateWorkspaceEvents(t *testing.T) {
	shrinkReachabilityBudget(t)

	const liveEventsPath = "/workspace/.yolo/events.jsonl"
	beforeInfo, beforeErr := os.Stat(liveEventsPath)

	e := newReachabilityEnv(t, brokenServiceVars(t, nil))
	if e.Workspace == "" || e.Workspace == "/workspace" {
		t.Fatalf("newReachabilityEnv must isolate Workspace from /workspace, got %q", e.Workspace)
	}
	var out strings.Builder
	e.Stderr = &out
	ProbeServiceReachability(e)

	res, err := jailhistory.Read(e.Workspace)
	if err != nil {
		t.Fatalf("jailhistory.Read(%q): %v", e.Workspace, err)
	}
	if len(res.Events) == 0 || res.Events[0].Kind != jailhistory.KindServiceUnreachable {
		t.Fatalf("expected %q event in isolated workspace, got %+v", jailhistory.KindServiceUnreachable, res.Events)
	}

	_ = probeWarnings(t, brokenServiceVars(t, nil))
	_, _ = runProbe(t, brokenServiceVars(t, nil))

	afterInfo, afterErr := os.Stat(liveEventsPath)
	switch {
	case os.IsNotExist(beforeErr):
		if !os.IsNotExist(afterErr) {
			t.Fatalf("%s was created by reachability tests (afterErr=%v)", liveEventsPath, afterErr)
		}
	case beforeErr == nil:
		if afterErr != nil {
			t.Fatalf("stat %s after test: %v", liveEventsPath, afterErr)
		}
		if afterInfo.Size() != beforeInfo.Size() || !afterInfo.ModTime().Equal(beforeInfo.ModTime()) {
			t.Fatalf("%s was modified by reachability tests: before(size=%d, mtime=%v) after(size=%d, mtime=%v)",
				liveEventsPath, beforeInfo.Size(), beforeInfo.ModTime(), afterInfo.Size(), afterInfo.ModTime())
		}
	}
}
