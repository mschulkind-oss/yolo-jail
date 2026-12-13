package callbroker

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestCanonicalCLIExecutorNeverStartsPreCancelledCall(t *testing.T) {
	marker := filepath.Join(canonicalTempDir(t), "started")
	binary := filepath.Join(canonicalTempDir(t), "fixture")
	if err := os.WriteFile(binary, []byte(fmt.Sprintf("#!/bin/sh\nprintf started > %q\n", marker)), 0o700); err != nil {
		t.Fatal(err)
	}
	p, err := pinCLI(binary, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	started := false
	originalStart := startOwnedCommand
	startOwnedCommand = func(cmd *exec.Cmd) error { started = true; return cmd.Start() }
	t.Cleanup(func() { startOwnedCommand = originalStart })
	result, err := p.run(ctx, Classification{Argv: []string{"write"}, StdinSHA256: fmt.Sprintf("%x", sha256.Sum256(nil))}, nil)
	if started {
		t.Fatal("pre-cancelled canonical CLI reached cmd.Start")
	}
	if !errors.Is(err, context.Canceled) || len(result.Stdout) != 0 || len(result.Stderr) != 0 {
		t.Fatalf("pre-cancelled call: result=%+v err=%v", result, err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("pre-cancelled host CLI executed: %v", err)
	}
}

func TestCanonicalCLIExecutorPinsHostProgramAndRedactsResponse(t *testing.T) {
	dir := canonicalTempDir(t)
	log := filepath.Join(dir, "calls")
	stdinLog := filepath.Join(dir, "stdin")
	binary := filepath.Join(dir, "fixture")
	body := fmt.Sprintf(`#!/bin/sh
[ "$PWD" = / ] && [ -z "$JAIL_ONLY" ] && [ ! -t 0 ] && [ ! -t 1 ] || exit 19
printf '%%s|%%s|%%s' "$1" "$2" "$HOME" > %q
cat > %q
printf 'out:%%s' "$HOST_TOKEN"
printf 'err:%%s' "$HOST_TOKEN" >&2
`, log, stdinLog)
	if err := os.WriteFile(binary, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", "/host-home")
	t.Setenv("HOST_TOKEN", "synthetic-only-secret")
	t.Setenv("JAIL_ONLY", "not-forwarded")
	if _, err := pinCLI(binary, []string{"HOST_TOKEN\nJAIL_ONLY"}); err == nil {
		t.Fatal("invalid environment declaration was accepted")
	}
	p, err := pinCLI(binary, []string{"HOST_TOKEN"})
	if err != nil {
		t.Fatal(err)
	}
	stdin := []byte("original stdin")
	canonical := Classification{Argv: []string{"update", "a1"}, StdinSHA256: fmt.Sprintf("%x", sha256.Sum256(stdin))}
	wrong := canonical
	wrong.StdinSHA256 = strings.Repeat("0", 64)
	if _, err := p.run(context.Background(), wrong, stdin); err == nil {
		t.Fatal("changed canonical digest executed")
	}
	if _, err := os.Stat(log); !os.IsNotExist(err) {
		t.Fatalf("host program ran before canonical digest check: %v", err)
	}
	result, err := p.run(context.Background(), canonical, stdin)
	if err != nil || result.ExitCode != 0 || string(result.Stdout) != "out:[redacted]" || string(result.Stderr) != "err:[redacted]" {
		t.Fatalf("redacted canonical result=%+v err=%v", result, err)
	}
	actual, err := os.ReadFile(log)
	if err != nil || string(actual) != "update|a1|/host-home" {
		t.Fatalf("canonical invocation=%q err=%v", actual, err)
	}
	actual, err = os.ReadFile(stdinLog)
	if err != nil || !bytes.Equal(actual, stdin) {
		t.Fatalf("original stdin=%q err=%v", actual, err)
	}
}

func TestCanonicalCLIExecutorRedactsAndBoundsCompletedExitError(t *testing.T) {
	binary := filepath.Join(canonicalTempDir(t), "fixture")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\nprintf 'out:%s' \"$HOST_TOKEN\"\nprintf 'err:%s' \"$HOST_TOKEN\" >&2\nexit 7\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOST_TOKEN", "synthetic-secret")
	p, err := pinCLI(binary, []string{"HOST_TOKEN"})
	if err != nil {
		t.Fatal(err)
	}
	canonical := Classification{Argv: []string{"read"}, StdinSHA256: fmt.Sprintf("%x", sha256.Sum256(nil))}
	result, err := p.run(context.Background(), canonical, nil)
	if err != nil || result.ExitCode != 7 || string(result.Stdout) != "out:[redacted]" || string(result.Stderr) != "err:[redacted]" {
		t.Fatalf("completed nonzero exit: result=%+v err=%v", result, err)
	}
	if err := os.WriteFile(binary, []byte("#!/bin/sh\nhead -c 33554433 /dev/zero | tr '\\000' x\nexit 7\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	// This test is about output bounds, not a changed pinned CLI. Re-pin the
	// synthetic program after replacing its contents.
	p, err = pinCLI(binary, []string{"HOST_TOKEN"})
	if err != nil {
		t.Fatal(err)
	}
	result, err = p.run(context.Background(), canonical, nil)
	if err == nil || !strings.Contains(err.Error(), "32 MiB") || len(result.Stdout) != 0 || len(result.Stderr) != 0 {
		t.Fatalf("completed nonzero oversized response: stdout=%d stderr=%d err=%v", len(result.Stdout), len(result.Stderr), err)
	}
}

func TestCanonicalCLIExecutorBoundsResponse(t *testing.T) {
	binary := filepath.Join(canonicalTempDir(t), "fixture")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\nhead -c 33554433 /dev/zero | tr '\\000' x\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	p, err := pinCLI(binary, nil)
	if err != nil {
		t.Fatal(err)
	}
	result, err := p.run(context.Background(), Classification{Argv: []string{"read"}, StdinSHA256: fmt.Sprintf("%x", sha256.Sum256(nil))}, nil)
	if err == nil || !strings.Contains(err.Error(), "32 MiB") || len(result.Stdout) != 0 {
		t.Fatalf("oversized response crossed to jail: result=%d err=%v", len(result.Stdout), err)
	}
}

func TestCanonicalCLIExecutorBoundsRedactedResponseWithoutReturningPartialSecrets(t *testing.T) {
	binary := filepath.Join(canonicalTempDir(t), "fixture")
	// Exactly 32 MiB pre-redaction. The one-byte declared synthetic value would
	// expand the result beyond the cap; no prefix may be returned to the caller.
	if err := os.WriteFile(binary, []byte("#!/bin/sh\nhead -c 33554432 /dev/zero | tr '\\000' x\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SYNTHETIC_HOST_TOKEN", "x")
	p, err := pinCLI(binary, []string{"SYNTHETIC_HOST_TOKEN"})
	if err != nil {
		t.Fatal(err)
	}
	result, err := p.run(context.Background(), Classification{Argv: []string{"read"}, StdinSHA256: fmt.Sprintf("%x", sha256.Sum256(nil))}, nil)
	if err == nil || !strings.Contains(err.Error(), "32 MiB") || len(result.Stdout) != 0 || len(result.Stderr) != 0 {
		t.Fatalf("expanded response crossed boundary: stdout=%d stderr=%d err=%v", len(result.Stdout), len(result.Stderr), err)
	}
	// Longest value first avoids exposing the suffix of a declared value when
	// declared values share a prefix.
	t.Setenv("SYNTHETIC_HOST_TOKEN", "ab")
	t.Setenv("SYNTHETIC_LONGER_TOKEN", "abc")
	p, err = pinCLI(binary, []string{"SYNTHETIC_HOST_TOKEN", "SYNTHETIC_LONGER_TOKEN"})
	if err != nil {
		t.Fatal(err)
	}
	got, err := redactBounded([]byte("abc ab"), p.secrets)
	if err != nil || string(got) != "[redacted] [redacted]" {
		t.Fatalf("overlap redaction=%q err=%v", got, err)
	}
}

// The descendant keeps the leader's stdout and blocks reading hold, so a runner that leaves it
// alive either fails the call or leaves a reader on hold; nothing waits on a clock.
func TestCanonicalCLIExecutorStopsOwnedDescendantAfterSuccessfulWrapperExit(t *testing.T) {
	hold := fixtureFIFO(t, "hold")
	marker := filepath.Join(canonicalTempDir(t), "survived")
	binary := filepath.Join(canonicalTempDir(t), "fixture")
	body := fmt.Sprintf("#!/bin/sh\n(read x < %q; printf alive > %q) &\nprintf ok\n", hold, marker)
	if err := os.WriteFile(binary, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	p, err := pinCLI(binary, nil)
	if err != nil {
		t.Fatal(err)
	}
	result, err := p.run(context.Background(), Classification{Argv: []string{"read"}, StdinSHA256: fmt.Sprintf("%x", sha256.Sum256(nil))}, nil)
	if err != nil || string(result.Stdout) != "ok" {
		t.Fatalf("normal wrapper exit: output=%q err=%v", result.Stdout, err)
	}
	if fifoHasReader(t, hold) {
		t.Fatal("owned child survived normal exit: it still reads hold")
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("owned child survived normal exit: %v", err)
	}
}

// TestCanonicalCLIExecutorCancelsLiveLeaderAfterClosingOutput: a leader that closed its output
// and stays live, with a live descendant, is ended by cancellation, descendant and all. Every
// step waits on an event: the descendant saying it is live, the call returning after the
// cancel, and the descendant's exit closing the one write end of the alive FIFO it holds. The
// leader and descendant block on hold, which nothing writes, so neither ends by itself.
func TestCanonicalCLIExecutorCancelsLiveLeaderAfterClosingOutput(t *testing.T) {
	hold := fixtureFIFO(t, "hold")
	ready := fixtureFIFO(t, "ready")
	alive := fixtureFIFO(t, "alive")
	descendantGone := awaitFIFO(alive)
	descendantLive := awaitFIFO(ready)
	binary := filepath.Join(canonicalTempDir(t), "fixture")
	body := fmt.Sprintf("#!/bin/sh\nexec 1>&- 2>&-\n(exec 3>%q; printf live > %q; read x < %q) &\nread x < %q\n",
		alive, ready, hold, hold)
	if err := os.WriteFile(binary, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	p, err := pinCLI(binary, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	type outcome struct {
		result CLIResult
		err    error
	}
	finished := make(chan outcome, 1)
	go func() {
		result, err := p.run(ctx, Classification{Argv: []string{"read"}, StdinSHA256: fmt.Sprintf("%x", sha256.Sum256(nil))}, nil)
		finished <- outcome{result, err}
	}()
	select {
	case <-descendantLive:
	case got := <-finished:
		t.Fatalf("the call ended before its descendant was live: %v", got.err)
	case <-time.After(testEventGuard):
		t.Fatal("the fixture's descendant never reported live")
	}
	cancel()
	var got outcome
	select {
	case got = <-finished:
	case <-time.After(testEventGuard):
		t.Fatal("cancellation did not end the call while its leader was live")
	}
	if err := got.err; err == nil || !strings.Contains(err.Error(), "was stopped") || len(got.result.Stdout) != 0 {
		t.Fatalf("live closed-pipe leader was not cancelled: output=%d err=%v", len(got.result.Stdout), err)
	}
	// Only the descendant holds the alive FIFO open for writing, so its EOF is that exit.
	select {
	case <-descendantGone:
	case <-time.After(testEventGuard):
		t.Fatal("owned child survived cancellation")
	}
}

// testEventGuard is a failure guard only: it turns a hang into a red test, and no assertion
// depends on beating it.
const testEventGuard = time.Minute

// fixtureFIFO makes a named pipe a fixture script and its test meet at. It is released at
// cleanup (releaseFIFO), so a fixture or a reader still blocked on it ends.
func fixtureFIFO(t *testing.T, name string) string {
	t.Helper()
	path := filepath.Join(canonicalTempDir(t), name)
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { releaseFIFO(path) })
	return path
}

// releaseFIFO ends, with EOF, every reader of path still waiting for a writer. None waiting is
// not an error.
func releaseFIFO(path string) {
	if f, err := os.OpenFile(path, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
		_ = f.Close()
	}
}

// awaitFIFO opens path for reading and returns a channel closed once every writer has opened and
// closed it again: the event of a fixture writing to it, or of the last process holding it open
// for writing exiting.
func awaitFIFO(path string) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = os.ReadFile(path)
	}()
	return done
}

func TestHostLimitRefusalsNameTheLimitWithoutHostBytes(t *testing.T) {
	binary := filepath.Join(canonicalTempDir(t), "fixture")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\nhead -c 33554433 /dev/zero | tr '\\000' x\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	p, err := pinCLI(binary, nil)
	if err != nil {
		t.Fatal(err)
	}
	result, err := p.run(context.Background(), Classification{Argv: []string{"read"}, StdinSHA256: fmt.Sprintf("%x", sha256.Sum256(nil))}, nil)
	got := cliRefusalNext(Verdict{Verdict: "runs"}, err)
	if !strings.Contains(got, "32 MiB") || strings.Contains(got, "Check the host broker") || strings.Contains(got, "xxxx") || len(result.Stdout) != 0 {
		t.Fatalf("oversized refusal=%q stdout=%d", got, len(result.Stdout))
	}
}

func TestHostTimeoutRefusalNamesTheCommandLimit(t *testing.T) {
	hold := fixtureFIFO(t, "hold")
	binary := filepath.Join(canonicalTempDir(t), "fixture")
	if err := os.WriteFile(binary, []byte(fmt.Sprintf("#!/bin/sh\nread x < %q\n", hold)), 0o700); err != nil {
		t.Fatal(err)
	}
	p, err := pinCLI(binary, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	result, err := p.run(ctx, Classification{Argv: []string{"read"}, StdinSHA256: fmt.Sprintf("%x", sha256.Sum256(nil))}, nil)
	got := cliRefusalNext(Verdict{Verdict: "runs"}, err)
	if !strings.Contains(got, "30-second command limit") || strings.Contains(got, "Check the host broker") || len(result.Stdout) != 0 {
		t.Fatalf("timeout refusal=%q stdout=%d err=%v", got, len(result.Stdout), err)
	}
}

func TestCLIRefusalNextKeepsVerdictAndGenericFallback(t *testing.T) {
	if got := cliRefusalNext(Verdict{Next: "Restart the jail."}, errors.New("x")); got != "Restart the jail." {
		t.Fatalf("got %q", got)
	}
	if got := cliRefusalNext(Verdict{}, errors.New("secret detail")); got != "Check the host broker and retry" {
		t.Fatalf("got %q", got)
	}
}

func TestIsSecretEnvName(t *testing.T) {
	cases := []struct {
		name string
		want bool
	}{
		{"AWS_PROFILE", false},
		{"AWS_REGION", false},
		{"AWS_DEFAULT_REGION", false},
		{"AWS_CONFIG_FILE", false},
		{"AWS_SHARED_CREDENTIALS_FILE", false},
		{"AWS_ENDPOINT_URL", false},
		{"AWS_ENDPOINT_URL_S3", false},
		{"XDG_CONFIG_HOME", false},
		{"DBUS_SESSION_BUS_ADDRESS", false},
		{"SSH_AUTH_SOCK", false},
		{"SYNTHETIC_PROFILE", false},
		{"FIXTURE_ACCOUNT", false},
		{"AWS_ACCESS_KEY_ID", true},
		{"AWS_SECRET_ACCESS_KEY", true},
		{"AWS_SESSION_TOKEN", true},
		{"CIRCLE_TOKEN", true},
		{"CIRCLE_CLI_TOKEN", true},
		{"HOST_TOKEN", true},
		{"DB_PASSWORD", true},
		{"API_KEY", true},
		{"AUTH_HEADER", true},
		{"CLIENT_CREDENTIALS", true},
	}
	for _, tc := range cases {
		if got := isSecretEnvName(tc.name); got != tc.want {
			t.Errorf("isSecretEnvName(%q) = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// Regression test for YOLO-JAIL-68: a short non-secret routed AWS_PROFILE ("qa")
// or non-secret env_from_host config vars must never be redacted from binary stdout,
// while real credential env vars like AWS_SECRET_ACCESS_KEY must still be redacted.
func TestBinaryStdoutPreservesNonSecretRoutedProfileAndRedactsSecrets(t *testing.T) {
	dir := canonicalTempDir(t)
	var zipPayload bytes.Buffer
	zipPayload.Write([]byte("PK\x03\x04\x14\x00\x00\x00\x08\x00"))
	for i := 0; i < 166; i++ {
		zipPayload.Write([]byte{0x00, byte(0x80 + (i % 0x80)), 'q', 'a', 0xff, 0xfe})
	}
	zipPayload.WriteString("us-east-1/tmp/creds")
	payloadPath := filepath.Join(dir, "payload.zip")
	if err := os.WriteFile(payloadPath, zipPayload.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	binary := filepath.Join(dir, "aws-fixture")
	script := fmt.Sprintf(`#!/bin/sh
case "$1" in
  zip) cat %q ;;
  leak) printf 'out:%%s' "$AWS_SECRET_ACCESS_KEY"; printf 'err:%%s' "$AWS_SECRET_ACCESS_KEY" >&2 ;;
  *) exit 1 ;;
esac
`, payloadPath)
	if err := os.WriteFile(binary, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}

	const secretKey = "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"
	t.Setenv("AWS_PROFILE", "qa")
	t.Setenv("AWS_REGION", "us-east-1")
	t.Setenv("AWS_DEFAULT_REGION", "us-east-1")
	t.Setenv("AWS_CONFIG_FILE", "/tmp/config")
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", "/tmp/creds")
	t.Setenv("AWS_ENDPOINT_URL", "https://s3.example")
	t.Setenv("AWS_ENDPOINT_URL_S3", "https://s3.example")
	t.Setenv("AWS_ACCESS_KEY_ID", "AKIAIOSFODNN7EXAMPLE")
	t.Setenv("AWS_SECRET_ACCESS_KEY", secretKey)
	t.Setenv("AWS_SESSION_TOKEN", "synthetic-session-token-value")

	envFromHost := []string{
		"AWS_PROFILE", "AWS_REGION", "AWS_DEFAULT_REGION", "AWS_CONFIG_FILE",
		"AWS_SHARED_CREDENTIALS_FILE", "AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY",
		"AWS_SESSION_TOKEN", "AWS_ENDPOINT_URL", "AWS_ENDPOINT_URL_S3",
	}
	p, err := pinCLI(binary, envFromHost)
	if err != nil {
		t.Fatal(err)
	}

	rc := &routedContext{
		Name:   "qa",
		Digest: "test-digest",
		set:    []envPair{{name: "AWS_PROFILE", value: "qa"}},
	}
	ctx := withRoutedContext(context.Background(), rc)

	zipCall := Classification{Argv: []string{"zip"}, StdinSHA256: fmt.Sprintf("%x", sha256.Sum256(nil))}
	res, err := p.run(ctx, zipCall, nil)
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("binary zip call failed: res=%+v err=%v", res, err)
	}
	if !bytes.Equal(res.Stdout, zipPayload.Bytes()) {
		t.Fatalf("binary stdout corrupted: got %d bytes, want %d bytes (delta=%+d)",
			len(res.Stdout), zipPayload.Len(), len(res.Stdout)-zipPayload.Len())
	}

	leakCall := Classification{Argv: []string{"leak"}, StdinSHA256: fmt.Sprintf("%x", sha256.Sum256(nil))}
	res, err = p.run(ctx, leakCall, nil)
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("secret leak call failed: res=%+v err=%v", res, err)
	}
	if string(res.Stdout) != "out:[redacted]" || string(res.Stderr) != "err:[redacted]" {
		t.Fatalf("real secret was not redacted: stdout=%q stderr=%q", res.Stdout, res.Stderr)
	}
}
