package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/frameproto"
	"github.com/mschulkind-oss/yolo-jail/internal/mcpauth"
	"github.com/mschulkind-oss/yolo-jail/internal/mcpauthdaemon"
)

// The jail half's exchange: one framed {"op":"header","server":…} request, the broker's stdout
// passed through untouched (it is the header value pi sends), its stderr too, and its exit status
// returned. A fake broker on a net.Pipe stands in for the daemon (mcpauthdaemon's own tests run
// the real handler behind a real front).
func TestMCPAuthHeaderExchangePassesTheBrokersAnswerThrough(t *testing.T) {
	for _, tc := range []struct {
		name           string
		stdout, stderr string
		rc             int
	}{
		{"token", "Bearer at-2\n", "", 0},
		{"refusal", "", "mcp-auth: slack is not signed in yet\n", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, server := net.Pipe()
			defer client.Close()
			asked := make(chan map[string]string, 1)
			go func() {
				defer server.Close()
				body, err := frameproto.ReadRequestBytes(server)
				if err != nil {
					return
				}
				var req map[string]string
				_ = json.Unmarshal(body, &req)
				asked <- req
				if tc.stdout != "" {
					_, _ = frameproto.WriteFrame(server, frameproto.StreamStdout, []byte(tc.stdout))
				}
				if tc.stderr != "" {
					_, _ = frameproto.WriteFrame(server, frameproto.StreamStderr, []byte(tc.stderr))
				}
				_, _ = frameproto.WriteExit(server, tc.rc)
			}()
			var stdout, stderr strings.Builder
			rc := mcpAuthExchange(client, "slack", &stdout, &stderr)
			if req := <-asked; req["op"] != "header" || req["server"] != "slack" {
				t.Fatalf("request = %v", req)
			}
			if rc != tc.rc || stdout.String() != tc.stdout || stderr.String() != tc.stderr {
				t.Fatalf("rc=%d stdout=%q stderr=%q", rc, stdout.String(), stderr.String())
			}
		})
	}
}

// In a jail with no broker endpoint, the verb says so and names the way to one; it never falls
// back to the host's store, which a jail cannot read.
func TestMCPAuthHeaderInAJailWithNoBrokerSaysSo(t *testing.T) {
	t.Setenv("YOLO_VERSION", "test")
	called := false
	prev := mcpAuthHostHeader
	t.Cleanup(func() { mcpAuthHostHeader = prev })
	mcpAuthHostHeader = func(context.Context, string, func(string)) (string, error) { called = true; return "", nil }
	var stdout, stderr strings.Builder
	rc := mcpAuthMain([]string{"header", "slack"}, func(string) string { return "" }, &stdout, &stderr)
	if rc != 1 || stdout.String() != "" || !strings.Contains(stderr.String(), mcpAuthEndpointEnv) || !strings.Contains(stderr.String(), "yolo pack add mcp-auth") {
		t.Fatalf("rc=%d stdout=%q stderr=%q", rc, stdout.String(), stderr.String())
	}
	if called {
		t.Fatal("a jail read the host's store")
	}
}

// The host answer composes the user's own config the way `yolo host` does: a sign_in = "once"
// server it declares is served (here: no known delivered or existing native sign-in point,
// so the refusal gives the own-client alternative), and a server it does not declare
// is refused with exit 2. No authorization server is reached: nothing is signed in.
func TestMCPAuthHostHeaderComposesTheUsersOwnConfig(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the real home's store is a source on Linux")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("YOLO_VERSION", "")
	t.Setenv("YOLO_USER_LAYER", "")
	// slack is granted (GS-D5 default-off): an ungranted once server is withheld, not served.
	writeUserConfig(t, `{"packs":["claude"],"allow":{"mcp_servers":{"always":["slack"]}},"mcp_servers":{"slack":{"url":"https://mcp.slack.com/mcp","sign_in":"once"}}}`)
	_, err := mcpAuthHostHeader(context.Background(), "slack", nil)
	var refusal *mcpauthdaemon.HeaderRefusal
	if !errors.As(err, &refusal) || refusal.Code != 1 || !strings.Contains(refusal.Message, "no agent here can sign in") ||
		!strings.Contains(refusal.Message, "yolo config set mcp_servers.slack.oauth.client_id <id> --user") {
		t.Fatalf("slack: %v", err)
	}
	_, err = mcpAuthHostHeader(context.Background(), "linear", nil)
	if !errors.As(err, &refusal) || refusal.Code != 2 {
		t.Fatalf("linear: %v", err)
	}
}

// Through Main, as pi runs it at `yolo host`: the routed verb prints ONLY the header value (no
// banner, no update notice), and a refusal keeps its exit status. Deleting the early route or the
// host answer fails here.
func TestMCPAuthHeaderThroughMainPrintsOnlyTheHeaderValue(t *testing.T) {
	t.Setenv("YOLO_VERSION", "")
	prev := mcpAuthHostHeader
	t.Cleanup(func() { mcpAuthHostHeader = prev })
	mcpAuthHostHeader = func(_ context.Context, server string, _ func(string)) (string, error) {
		if server != "slack" {
			return "", &mcpauthdaemon.HeaderRefusal{Code: 2, Message: "mcp-auth: not served"}
		}
		return "at-9", nil
	}
	rc, out, errs := captureStd(t, func() int { return Main([]string{"yolo", "mcp-auth", "header", "slack"}) })
	if rc != 0 || out != "Bearer at-9\n" || errs != "" {
		t.Fatalf("rc=%d stdout=%q stderr=%q", rc, out, errs)
	}
	rc, out, errs = captureStd(t, func() int { return Main([]string{"yolo", "mcp-auth", "header", "linear"}) })
	if rc != 2 || out != "" || !strings.Contains(errs, "not served") {
		t.Fatalf("rc=%d stdout=%q stderr=%q", rc, out, errs)
	}
	rc, _, errs = captureStd(t, func() int { return Main([]string{"yolo", "mcp-auth", "status", "--unknown"}) })
	if rc != 2 || !strings.Contains(errs, "yolo mcp-auth --help") {
		t.Fatalf("a usage error: rc=%d stderr=%q", rc, errs)
	}
}

// wakeSeams replaces the wake client and the host header with stubs for one test.
func wakeSeams(t *testing.T, wake func(context.Context, string, string, string) error, header func(context.Context, string, func(string)) (string, error)) *int {
	t.Helper()
	calls := new(int)
	prevWake, prevHeader := mcpAuthWakeRequest, mcpAuthHostHeader
	mcpAuthWakeRequest = func(ctx context.Context, socket, token, server string) error {
		*calls++
		return wake(ctx, socket, token, server)
	}
	mcpAuthHostHeader = func(ctx context.Context, server string, warn func(string)) (string, error) {
		return header(ctx, server, warn)
	}
	t.Cleanup(func() { mcpAuthWakeRequest, mcpAuthHostHeader = prevWake, prevHeader })
	return calls
}

// Outside `yolo host --` an expired token is refused read-only: no wake, no background spawn, and
// the refusal names `yolo host --`.
func TestMCPAuthHostWakeRefusesOutsideYoloHostWithoutWaking(t *testing.T) {
	calls := wakeSeams(t, func(context.Context, string, string, string) error { return nil },
		func(context.Context, string, func(string)) (string, error) { return "", nil })
	none := func(string) string { return "" }
	_, err := mcpAuthHostWake(context.Background(), none, "slack", nil)
	if err == nil || !strings.Contains(err.Error(), "yolo host --") {
		t.Fatalf("error = %v, want a refusal naming yolo host --", err)
	}
	if !errors.Is(err, mcpauth.ErrTokenExpired) {
		t.Fatalf("error does not carry ErrTokenExpired: %v", err)
	}
	if *calls != 0 {
		t.Fatalf("a standalone call reached the wake socket %d time(s)", *calls)
	}
}

// Inside `yolo host --` the wake succeeds and the committed token is read back from the store.
func TestMCPAuthHostWakeReadsTheCommittedTokenAfterAWake(t *testing.T) {
	calls := wakeSeams(t, func(_ context.Context, socket, token, server string) error {
		if socket != "/run/w.sock" || token != "caller" || server != "slack" {
			return errors.New("unexpected wake request")
		}
		return nil
	}, func(context.Context, string, func(string)) (string, error) { return "fresh", nil })
	env := map[string]string{mcpauthdaemon.WakeSocketEnv: "/run/w.sock", mcpauthdaemon.WakeTokenEnv: "caller"}
	token, err := mcpAuthHostWake(context.Background(), func(k string) string { return env[k] }, "slack", nil)
	if err != nil || token != "fresh" || *calls != 1 {
		t.Fatalf("token = %q, err = %v, wakes = %d; want fresh, nil, 1", token, err, *calls)
	}
}

// A failed wake fails closed with a token-free line naming `yolo mcp-auth status`.
func TestMCPAuthHostWakeFailsClosedWithoutEchoingTheToken(t *testing.T) {
	wakeSeams(t, func(context.Context, string, string, string) error {
		return errors.New("the session's wake socket is unreachable")
	}, func(context.Context, string, func(string)) (string, error) { return "", nil })
	env := map[string]string{mcpauthdaemon.WakeSocketEnv: "/run/w.sock", mcpauthdaemon.WakeTokenEnv: "secret-caller-token"}
	_, err := mcpAuthHostWake(context.Background(), func(k string) string { return env[k] }, "slack", nil)
	if err == nil || !strings.Contains(err.Error(), "yolo mcp-auth status") {
		t.Fatalf("error = %v, want a refusal naming yolo mcp-auth status", err)
	}
	if strings.Contains(err.Error(), "secret-caller-token") {
		t.Fatalf("the refusal echoes the caller token: %v", err)
	}
}

// expiredHeaderRefusal is what HostHeader answers for an expired access token: a HeaderRefusal
// carrying the sentinel, as the daemon's read path returns it.
func expiredHeaderRefusal() error {
	return &mcpauthdaemon.HeaderRefusal{Code: 1, Message: "mcp-auth: expired", Err: mcpauth.ErrTokenExpired}
}

// runMCPAuthHeaderMain drives the real mcpAuthMain (the call site, not its helpers) for one server.
func runMCPAuthHeaderMain(getenv func(string) string) (int, string, string) {
	var out, errw bytes.Buffer
	rc := mcpAuthMain([]string{"header", "slack"}, getenv, &out, &errw)
	return rc, out.String(), errw.String()
}

// The unexpired fast path through mcpAuthMain on the host: the canonical read answers, and the wake
// socket is never dialled, even with both wake variables set.
func TestMCPAuthMainAnUnexpiredTokenNeverReachesTheWakeSocket(t *testing.T) {
	t.Setenv("YOLO_VERSION", "")
	calls := wakeSeams(t, func(context.Context, string, string, string) error { return errors.New("must not wake") },
		func(context.Context, string, func(string)) (string, error) { return "at-live", nil })
	env := map[string]string{mcpauthdaemon.WakeSocketEnv: "/run/w.sock", mcpauthdaemon.WakeTokenEnv: "caller"}
	rc, out, errs := runMCPAuthHeaderMain(func(k string) string { return env[k] })
	if rc != 0 || out != "Bearer at-live\n" || errs != "" || *calls != 0 {
		t.Fatalf("rc=%d stdout=%q stderr=%q wakes=%d; want 0, the bearer line, no stderr, no wake", rc, out, errs, *calls)
	}
}

// An expired token with both wake variables set wakes the session once and prints the fresh token
// the canonical store then answers.
func TestMCPAuthMainAnExpiredTokenWakesTheSessionAndPrintsTheFreshToken(t *testing.T) {
	t.Setenv("YOLO_VERSION", "")
	reads := 0
	calls := wakeSeams(t, func(context.Context, string, string, string) error { return nil },
		func(context.Context, string, func(string)) (string, error) {
			reads++
			if reads == 1 {
				return "", expiredHeaderRefusal()
			}
			return "at-fresh", nil
		})
	env := map[string]string{mcpauthdaemon.WakeSocketEnv: "/run/w.sock", mcpauthdaemon.WakeTokenEnv: "caller"}
	rc, out, errs := runMCPAuthHeaderMain(func(k string) string { return env[k] })
	if rc != 0 || out != "Bearer at-fresh\n" || errs != "" || *calls != 1 {
		t.Fatalf("rc=%d stdout=%q stderr=%q wakes=%d; want 0, the fresh bearer line, one wake", rc, out, errs, *calls)
	}
}

// Outside `yolo host --` (no wake variables) an expired token exits 1 through mcpAuthMain, names
// `yolo host --` on stderr, prints no token, and never dials a wake socket.
func TestMCPAuthMainOutsideYoloHostRefusesAnExpiredTokenWithoutWaking(t *testing.T) {
	t.Setenv("YOLO_VERSION", "")
	calls := wakeSeams(t, func(context.Context, string, string, string) error { return nil },
		func(context.Context, string, func(string)) (string, error) { return "", expiredHeaderRefusal() })
	rc, out, errs := runMCPAuthHeaderMain(func(string) string { return "" })
	if rc != 1 || out != "" || !strings.Contains(errs, "yolo host --") || *calls != 0 {
		t.Fatalf("rc=%d stdout=%q stderr=%q wakes=%d; want 1, no token, a refusal naming yolo host --, no wake", rc, out, errs, *calls)
	}
}

// A failed wake through mcpAuthMain exits 1 with a token-free line naming `yolo mcp-auth status`,
// and prints no token.
func TestMCPAuthMainAFailedWakeRefusesWithoutEchoingTheToken(t *testing.T) {
	t.Setenv("YOLO_VERSION", "")
	calls := wakeSeams(t, func(context.Context, string, string, string) error {
		return errors.New("the session's wake socket is unreachable")
	}, func(context.Context, string, func(string)) (string, error) { return "", expiredHeaderRefusal() })
	env := map[string]string{mcpauthdaemon.WakeSocketEnv: "/run/w.sock", mcpauthdaemon.WakeTokenEnv: "secret-caller-token"}
	rc, out, errs := runMCPAuthHeaderMain(func(k string) string { return env[k] })
	if rc != 1 || out != "" || !strings.Contains(errs, "yolo mcp-auth status") || *calls != 1 {
		t.Fatalf("rc=%d stdout=%q stderr=%q wakes=%d; want 1, no token, a refusal naming yolo mcp-auth status, one wake", rc, out, errs, *calls)
	}
	if strings.Contains(errs, "secret-caller-token") {
		t.Fatalf("the refusal echoes the caller token: %s", errs)
	}
}
