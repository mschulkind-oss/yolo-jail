package cli

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/hostfloor"
	"github.com/mschulkind-oss/yolo-jail/internal/hostfloor/floortest"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

func TestHostStartTokenRoundTrips(t *testing.T) {
	start := time.Unix(1700000000, 123456789)
	pid, got, ok := parseHostStartToken(hostStartTokenFormat(4242, start))
	if !ok || pid != 4242 || !got.Equal(start) {
		t.Fatalf("round trip = pid %d start %v ok %v", pid, got, ok)
	}
}

func TestParseHostStartTokenRefusesMalformed(t *testing.T) {
	for _, tok := range []string{"", "nope", "12", "0:5", "-3:5", "12:", "12:abc", "12:0", ":5"} {
		if _, _, ok := parseHostStartToken(tok); ok {
			t.Errorf("token %q parsed as valid", tok)
		}
	}
}

func TestHostStartTokenLiveForThisProcess(t *testing.T) {
	start, ok := hostProcStart(os.Getpid())
	if !ok {
		t.Skip("this platform has no process start-time reader")
	}
	if !hostStartTokenLive(hostStartTokenFormat(os.Getpid(), start)) {
		t.Fatal("a token naming this live process is not live")
	}
}

func TestHostStartTokenNotLiveWhenStartTimeDiffers(t *testing.T) {
	start, ok := hostProcStart(os.Getpid())
	if !ok {
		t.Skip("this platform has no process start-time reader")
	}
	// A reused PID carries a different start time, so the same PID with another start is not live.
	if hostStartTokenLive(hostStartTokenFormat(os.Getpid(), start.Add(-time.Hour))) {
		t.Fatal("a token whose start time differs from the live process is live")
	}
}

func TestHostStartTokenNotLiveForDeadOrMalformed(t *testing.T) {
	if hostStartTokenLive("") || hostStartTokenLive("garbage") {
		t.Fatal("an absent or malformed token is live")
	}
	if hostStartTokenLive(hostStartTokenFormat(2147483646, time.Unix(1, 0))) {
		t.Fatal("a token for a pid that is not running is live")
	}
}

func TestHostStartTokenInheritedNestsAndIsForwarded(t *testing.T) {
	start, ok := hostProcStart(os.Getpid())
	if !ok {
		t.Skip("this platform has no process start-time reader")
	}
	live := hostStartTokenFormat(os.Getpid(), start)
	tok, nested := hostStartToken([]string{paths.HostStartTokenEnv + "=" + live})
	if !nested || tok != live {
		t.Fatalf("live inherited token: token %q nested %v, want %q nested true", tok, nested, live)
	}
}

func TestHostStartTokenDeadInheritedIsReMinted(t *testing.T) {
	tok, nested := hostStartToken([]string{paths.HostStartTokenEnv + "=2147483646:1"})
	if nested {
		t.Fatal("a dead inherited token made the launch nested")
	}
	if pid, _, ok := parseHostStartToken(tok); !ok || pid != os.Getpid() {
		t.Fatalf("re-minted token %q does not name this process", tok)
	}
}

func TestWithHostStartTokenReplacesEveryEntry(t *testing.T) {
	env := []string{"A=1", paths.HostStartTokenEnv + "=old", "B=2"}
	out := withHostStartToken(env, "7:9")
	var tokens []string
	for _, kv := range out {
		if strings.HasPrefix(kv, paths.HostStartTokenEnv+"=") {
			tokens = append(tokens, kv)
		}
	}
	if len(tokens) != 1 || tokens[0] != paths.HostStartTokenEnv+"=7:9" {
		t.Fatalf("tokens = %v", tokens)
	}
	if env[1] != paths.HostStartTokenEnv+"=old" {
		t.Fatal("the input environ was modified")
	}
}

// startTokenFixture is a floor with floorcli, which declares a pre-launch refresh (a launch that
// runs it says "Refreshing floorcli"), installed by a first launch with no token. The clock is then
// two hours on and the registry has a newer floorcli, so a launch that checks polls it.
func startTokenFixture(t *testing.T) *floortest.Dist {
	t.Helper()
	dist, _ := floorHostFixtureWith(t,
		`{"kind":"program","bin":"floorcli","via":"npm","package":"floorcli-pkg","refresh":{"argv":["update","--extensions"],"lock":".floorcli/.yolo-update.lock"}}`, "")
	t.Setenv(paths.HostStartTokenEnv, "")
	os.Unsetenv(paths.HostStartTokenEnv)
	captureHostExec(t)
	var serr bytes.Buffer
	if rc := hostExec(nil, []string{"floorcli"}, io.Discard, &serr, nil); rc != 0 {
		t.Fatalf("setup launch rc = %d\n%s", rc, serr.String())
	}
	orig := newHostFloor
	newHostFloor = func(out io.Writer, progs []hostfloor.Program) *hostfloor.Floor {
		f := orig(out, progs)
		f.Now = func() time.Time { return time.Now().Add(2 * time.Hour) }
		return f
	}
	t.Cleanup(func() { newHostFloor = orig })
	dist.Publish("floorcli-pkg", "1.1.0", "bin=floorcli")
	return dist
}

// startTokenLaunch is one `yolo host -- floorcli` whose inherited start token is inherited (absent
// when hasToken is false): the child's environment as exec was handed it, and what errw said.
type startTokenLaunch struct {
	rc    int
	errw  string
	env   []string
	execd bool
}

func runStartTokenLaunch(t *testing.T, inherited string, hasToken bool) startTokenLaunch {
	t.Helper()
	t.Setenv(paths.HostStartTokenEnv, "")
	os.Unsetenv(paths.HostStartTokenEnv)
	if hasToken {
		t.Setenv(paths.HostStartTokenEnv, inherited)
	}
	got := captureHostExec(t)
	var errw bytes.Buffer
	rc := hostExec(nil, []string{"floorcli"}, io.Discard, &errw, nil)
	return startTokenLaunch{rc: rc, errw: errw.String(), env: got.env, execd: got.execed}
}

// tokenOf is the start token in env, "" when there is none.
func tokenOf(env []string) string { return envValue(env, paths.HostStartTokenEnv) }

// TestHostStartSetsTheStartTokenInTheChildOnly pins the host start's token at its call site: the
// child is handed a token that names this process, and the launching process's environment is untouched.
func TestHostStartSetsTheStartTokenInTheChildOnly(t *testing.T) {
	startTokenFixture(t)
	before := os.Environ()
	l := runStartTokenLaunch(t, "", false)
	if l.rc != 0 || !l.execd {
		t.Fatalf("launch rc=%d execd=%v\n%s", l.rc, l.execd, l.errw)
	}
	tok := tokenOf(l.env)
	pid, _, ok := parseHostStartToken(tok)
	if !ok || pid != os.Getpid() || !hostStartTokenLive(tok) {
		t.Fatalf("child token %q does not name this live process", tok)
	}
	if _, set := os.LookupEnv(paths.HostStartTokenEnv); set {
		t.Errorf("the launching process's environment carries %s", paths.HostStartTokenEnv)
	}
	after := os.Environ()
	if len(after) != len(before) {
		t.Fatalf("os.Environ changed size: %d -> %d", len(before), len(after))
	}
	for i := range before {
		if before[i] != after[i] {
			t.Errorf("os.Environ()[%d] changed: %q -> %q", i, before[i], after[i])
		}
	}
}

// TestALiveInheritedStartTokenNestsTheLaunch: a launch under a live host start forwards that token
// unchanged, polls nothing and refreshes nothing.
func TestALiveInheritedStartTokenNestsTheLaunch(t *testing.T) {
	dist := startTokenFixture(t)
	start, ok := hostProcStart(os.Getpid())
	if !ok {
		t.Skip("this platform has no process start-time reader")
	}
	live := hostStartTokenFormat(os.Getpid(), start)
	polls := len(dist.NpmCalls("view"))
	l := runStartTokenLaunch(t, live, true)
	if l.rc != 0 || !l.execd {
		t.Fatalf("nested launch rc=%d execd=%v\n%s", l.rc, l.execd, l.errw)
	}
	if got := tokenOf(l.env); got != live {
		t.Errorf("the child token = %q, want the inherited %q forwarded unchanged", got, live)
	}
	if n := len(dist.NpmCalls("view")) - polls; n != 0 {
		t.Errorf("the nested launch polled the registry %d time(s), want none:\n%s", n, l.errw)
	}
	if strings.Contains(l.errw, "Refreshing floorcli") {
		t.Errorf("the nested launch ran its pre-launch refresh:\n%s", l.errw)
	}
}

// TestAnUnusableStartTokenFailsOpenToAStart: a launch whose token is dead (its helper was reaped),
// malformed, or absent runs the check phase and the pre-launch refresh, and mints its own token.
func TestAnUnusableStartTokenFailsOpenToAStart(t *testing.T) {
	dead := deadHelperToken(t)
	for _, tc := range []struct {
		name     string
		token    string
		hasToken bool
	}{
		{"a dead helper's token", dead, true},
		{"a malformed token", "not-a-token", true},
		{"no token", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dist := startTokenFixture(t)
			polls := len(dist.NpmCalls("view"))
			l := runStartTokenLaunch(t, tc.token, tc.hasToken)
			if l.rc != 0 || !l.execd {
				t.Fatalf("launch rc=%d execd=%v\n%s", l.rc, l.execd, l.errw)
			}
			if n := len(dist.NpmCalls("view")) - polls; n == 0 {
				t.Errorf("the start polled no registry: the check phase did not run\n%s", l.errw)
			}
			if !strings.Contains(l.errw, "Refreshing floorcli") {
				t.Errorf("the start ran no pre-launch refresh:\n%s", l.errw)
			}
			if pid, _, ok := parseHostStartToken(tokenOf(l.env)); !ok || pid != os.Getpid() {
				t.Errorf("the start's child token %q does not name this process", tokenOf(l.env))
			}
		})
	}
}

// deadHelperToken is a token naming a helper process that has exited and been reaped: its PID
// names no live process, so the token is dead.
func deadHelperToken(t *testing.T) string {
	t.Helper()
	cmd := exec.Command("sh", "-c", "exit 0")
	if err := cmd.Start(); err != nil {
		t.Skipf("no helper process: %v", err)
	}
	pid := cmd.Process.Pid
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	return hostStartTokenFormat(pid, time.Unix(1700000000, 0))
}
