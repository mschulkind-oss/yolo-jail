package openauthclient

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/hostservice"
	"github.com/mschulkind-oss/yolo-jail/internal/svcendpoint"
	"github.com/mschulkind-oss/yolo-jail/internal/testtmp"
)

func clientEndpoint(t *testing.T, handler hostservice.Handler) string {
	t.Helper()
	dir := shortSocketDir(t)
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(dir, "broker.sock")
	endpoint := filepath.Join(dir, "broker.endpoint")
	daemonStop := make(chan struct{})
	frontStop := make(chan struct{})
	t.Cleanup(func() { close(frontStop); close(daemonStop) })
	go func() { _ = hostservice.ServeFrontedUnix(handler, socket, daemonStop) }()
	deadline := time.Now().Add(2 * time.Second)
	for {
		if _, err := os.Stat(socket); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("broker socket was not published")
		}
		time.Sleep(time.Millisecond)
	}
	go func() { _ = svcendpoint.ServeFront(endpoint, "127.0.0.1", socket, frontStop) }()
	for !svcendpoint.Probe(endpoint) {
		if time.Now().After(deadline) {
			t.Fatal("broker endpoint was not published")
		}
		time.Sleep(time.Millisecond)
	}
	return endpoint
}

func clientUnixSocket(t *testing.T, handler hostservice.Handler) string {
	t.Helper()
	socket := filepath.Join(shortSocketDir(t), "broker.sock")
	stop := make(chan struct{})
	t.Cleanup(func() { close(stop) })
	go func() { _ = hostservice.ServeUnix(handler, socket, stop) }()
	deadline := time.Now().Add(2 * time.Second)
	for {
		if _, err := os.Stat(socket); err == nil {
			return socket
		}
		if time.Now().After(deadline) {
			t.Fatal("host broker socket was not published")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestRequestUsesAuthenticatedFramingAndForwardsStderr(t *testing.T) {
	endpoint := clientEndpoint(t, func(s *hostservice.Session) {
		action, _ := s.Get("action")
		if action != "token" {
			s.Stderr("wrong action\n")
			s.Exit(2)
			return
		}
		s.Stderr("refreshing cached generation\n")
		_ = s.JSON(map[string]any{"access_token": "access-1", "expires_at": int64(4_102_444_800_000)})
		s.Exit(0)
	})
	var stderr bytes.Buffer
	response, err := Request(endpoint, map[string]any{"action": "token"}, &stderr)
	if err != nil {
		t.Fatal(err)
	}
	if stderr.String() != "refreshing cached generation\n" {
		t.Fatalf("stderr = %q", stderr.String())
	}
	var got map[string]any
	if err := json.Unmarshal(response, &got); err != nil {
		t.Fatal(err)
	}
	if got["access_token"] != "access-1" {
		t.Fatalf("response = %s", response)
	}
}

func TestRequestReturnsRemoteExitWithoutSwallowingDiagnostics(t *testing.T) {
	endpoint := clientEndpoint(t, func(s *hostservice.Session) {
		s.Stderr("login required\n")
		s.Exit(7)
	})
	var stderr bytes.Buffer
	_, err := Request(endpoint, map[string]any{"action": "token"}, &stderr)
	var exitErr *RemoteExitError
	if !errors.As(err, &exitErr) || exitErr.Code != 7 {
		t.Fatalf("error = %v, want remote exit 7", err)
	}
	if stderr.String() != "login required\n" {
		t.Fatalf("stderr = %q", stderr.String())
	}
}

func TestRequestUnixUsesDirectHostFraming(t *testing.T) {
	socket := clientUnixSocket(t, func(s *hostservice.Session) {
		action, _ := s.Get("action")
		if action != "status" {
			s.Exit(2)
			return
		}
		s.Stderr("host status\n")
		_ = s.JSON(map[string]any{"logged_in": true})
		s.Exit(0)
	})
	var stderr bytes.Buffer
	response, err := RequestUnix(socket, map[string]any{"action": "status"}, &stderr)
	if err != nil {
		t.Fatal(err)
	}
	var view map[string]any
	if err := json.Unmarshal(response, &view); err != nil || view["logged_in"] != true || stderr.String() != "host status\n" {
		t.Fatalf("response=%s stderr=%q", response, stderr.String())
	}
}

func TestRunFallsBackToManagedHostSocket(t *testing.T) {
	socket := clientUnixSocket(t, func(s *hostservice.Session) {
		_ = s.JSON(map[string]any{"logged_in": true})
		s.Exit(0)
	})
	var stdout, stderr bytes.Buffer
	rc := Run([]string{"status"}, func(name string) string {
		if name == HostSocketEnv {
			return socket
		}
		return ""
	}, &stdout, &stderr)
	if rc != 0 || strings.TrimSpace(stdout.String()) != `{"logged_in":true}` {
		t.Fatalf("rc=%d stdout=%q stderr=%q", rc, stdout.String(), stderr.String())
	}
}

func TestRunTokenWritesSafeJSON(t *testing.T) {
	endpoint := clientEndpoint(t, func(s *hostservice.Session) {
		_ = s.JSON(map[string]any{
			"access_token": "access-1", "expires_at": int64(4_102_444_800_000), "account_id": "acct-1",
		})
		s.Exit(0)
	})
	var stdout, stderr bytes.Buffer
	rc := Run([]string{"token"}, func(name string) string {
		if name == EndpointEnv {
			return endpoint
		}
		return ""
	}, &stdout, &stderr)
	if rc != 0 || stderr.Len() != 0 {
		t.Fatalf("rc=%d stderr=%q", rc, stderr.String())
	}
	if strings.TrimSpace(stdout.String()) != `{"access_token":"access-1","account_id":"acct-1","expires_at":4102444800000}` {
		t.Fatalf("stdout = %q", stdout.String())
	}
}

func TestRequestAccessTokenUsesTheRestrictedAccessView(t *testing.T) {
	endpoint := clientEndpoint(t, func(s *hostservice.Session) {
		view, _ := s.Get("view")
		if view != "access" {
			s.Stderr("bridge must request the access-only view\n")
			s.Exit(2)
			return
		}
		_ = s.JSON(map[string]any{
			"access_token": "access-bridge", "expires_at": time.Now().Add(time.Hour).UnixMilli(),
			"account_id": "acct-bridge", "generation": int64(9),
		})
		s.Exit(0)
	})

	view, err := RequestAccessToken(endpoint, nil)
	if err != nil {
		t.Fatal(err)
	}
	if view.Token != "access-bridge" || view.AccountID != "acct-bridge" || view.Generation != 9 {
		t.Fatalf("access view = %#v", view)
	}
	if view.ExpiresAt.Before(time.Now()) {
		t.Fatalf("access view expiry = %s, want a current token", view.ExpiresAt)
	}
}

func TestDecodeAccessTokenViewRejectsCredentialEscalation(t *testing.T) {
	for _, response := range []json.RawMessage{
		json.RawMessage(`{"access_token":"access","expires_at":4102444800000,"generation":1,"refresh_token":"canonical-secret"}`),
		json.RawMessage(`{"access_token":"access","expires_at":4102444800000,"generation":1,"id_token":"id-secret"}`),
	} {
		if _, err := decodeAccessTokenView(response, time.Now()); err == nil {
			t.Fatalf("decodeAccessTokenView(%s) succeeded with a credential outside the access view", response)
		}
	}
}

func TestRunMapsOperationalCommandsToBrokerActions(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
	}{
		{name: "login", args: []string{"login"}},
		{name: "status", args: []string{"status"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			endpoint := clientEndpoint(t, func(s *hostservice.Session) {
				action, _ := s.Get("action")
				if action != tc.name {
					s.Stderr("wrong action\n")
					s.Exit(2)
					return
				}
				if _, present := s.Get("path"); present {
					s.Stderr("client must not select the host import path\n")
					s.Exit(2)
					return
				}
				_ = s.JSON(map[string]any{"ok": true})
				s.Exit(0)
			})
			var stdout, stderr bytes.Buffer
			rc := Run(tc.args, func(name string) string {
				if name == EndpointEnv {
					return endpoint
				}
				return ""
			}, &stdout, &stderr)
			if rc != 0 || strings.TrimSpace(stdout.String()) != `{"ok":true}` {
				t.Fatalf("rc=%d stdout=%q stderr=%q", rc, stdout.String(), stderr.String())
			}
		})
	}
}

// THE MACHINE-WIDE MUTATIONS NEVER TOUCH A JAIL'S DOOR.
//
// This asserted that `import` and `logout` were not verbs at all. They are verbs now — the
// daemon serves them on its private host socket (openaiauthdaemon's two handlers) — so what
// this pins is the property that survived: the client refuses to COMPOSE one without a private
// socket, and in particular never sends it to the endpoint, which is the only door a jail has.
// A client that fell back to the endpoint would turn a boundary into a round trip whose only
// outcome is a refusal, and would read as though the endpoint served these.
func TestRunRefusesMachineWideMutationsWithoutAPrivateHostSocket(t *testing.T) {
	for _, action := range []string{"import", "logout"} {
		argv := []string{action}
		if action == "import" {
			argv = append(argv, "--from", "/tmp/auth.json")
		}
		// No environment at all: refused, and the message names the variable and the flag.
		var stdout, stderr bytes.Buffer
		if rc := Run(argv, func(string) string { return "" }, &stdout, &stderr); rc != 2 {
			t.Errorf("%s rc = %d, want usage refusal 2", action, rc)
		}
		if !strings.Contains(stderr.String(), "every jail on this machine") ||
			!strings.Contains(stderr.String(), "yolo openai-auth "+action) {
			t.Errorf("%s refusal = %q, want it to name the operation's scope and the host command",
				action, stderr.String())
		}
		// A JAIL'S SITUATION: the endpoint is set and the host socket is not. The endpoint
		// here is a live one whose handler would answer anything — so if the client used it,
		// this would succeed.
		endpoint := clientEndpoint(t, func(s *hostservice.Session) {
			_ = s.JSON(map[string]any{"ok": true})
			s.Exit(0)
		})
		stdout.Reset()
		stderr.Reset()
		if rc := Run(argv, func(name string) string {
			if name == EndpointEnv {
				return endpoint
			}
			return ""
		}, &stdout, &stderr); rc != 2 {
			t.Errorf("%s with only the jail endpoint set: rc = %d, want refusal 2 — the client "+
				"put a machine-wide mutation on a jail's door\nstdout: %s", action, rc, stdout.String())
		}
	}
}

// `import` needs the file NAMED. A default path would make the verb silently adopt whatever
// ~/.codex/auth.json happens to hold, and the point of the verb is that a human chose this
// grant; the daemon refuses an empty path too, which is the half that holds.
func TestImportRequiresTheSourcePath(t *testing.T) {
	var stdout, stderr bytes.Buffer
	rc := Run([]string{"import"}, func(name string) string {
		if name == HostSocketEnv {
			return "/tmp/never-dialed.sock"
		}
		return ""
	}, &stdout, &stderr)
	if rc != 2 || !strings.Contains(stderr.String(), "--from") {
		t.Fatalf("rc = %d, stderr = %q, want a usage refusal naming --from", rc, stderr.String())
	}
}

// AND THE VERBS REACH THE PRIVATE SOCKET, with the wire keys the daemon reads: `import` carries
// `path` and `logout` carries nothing but its action.
func TestHostOnlyVerbsGoToThePrivateSocketWithTheirWireKeys(t *testing.T) {
	for _, tc := range []struct {
		action  string
		args    []string
		wantKey string
	}{
		{action: "import", args: []string{"import", "--from", "/host/auth.json"}, wantKey: "/host/auth.json"},
		{action: "logout", args: []string{"logout"}},
	} {
		t.Run(tc.action, func(t *testing.T) {
			socket := clientUnixSocket(t, func(s *hostservice.Session) {
				action, _ := s.Get("action")
				if action != tc.action {
					s.Stderr("wrong action\n")
					s.Exit(2)
					return
				}
				path, present := s.Get("path")
				if tc.wantKey == "" && present {
					s.Stderr("logout must carry no path\n")
					s.Exit(2)
					return
				}
				if tc.wantKey != "" && path != tc.wantKey {
					s.Stderr("wrong path\n")
					s.Exit(2)
					return
				}
				_ = s.JSON(map[string]any{"ok": true})
				s.Exit(0)
			})
			var stdout, stderr bytes.Buffer
			// THE FLAG, not the variable: a human running this has no $YOLO_OPENAI_AUTH_HOST_SOCKET
			// (only `yolo host -- <agent>` sets one for its child), so the flag is the path a
			// person actually takes.
			rc := Run(append(tc.args, "--host-socket", socket),
				func(string) string { return "" }, &stdout, &stderr)
			if rc != 0 || strings.TrimSpace(stdout.String()) != `{"ok":true}` {
				t.Fatalf("rc=%d stdout=%q stderr=%q", rc, stdout.String(), stderr.String())
			}
		})
	}
}

func TestRunTokenWritesCodexViewAtomically(t *testing.T) {
	dir := t.TempDir()
	authPath := filepath.Join(dir, ".codex", "auth.json")
	endpoint := clientEndpoint(t, func(s *hostservice.Session) {
		view, _ := s.Get("view")
		if view != "codex" {
			s.Exit(2)
			return
		}
		_ = s.JSON(map[string]any{
			"access_token": "access-1", "id_token": "id-1", "refresh_token": "yolo-broker:1",
			"expires_at": int64(4_102_444_800_000), "account_id": "acct-1",
		})
		s.Exit(0)
	})
	var stdout, stderr bytes.Buffer
	rc := Run([]string{"token", "--codex-auth", authPath}, func(name string) string {
		if name == EndpointEnv {
			return endpoint
		}
		return ""
	}, &stdout, &stderr)
	if rc != 0 {
		t.Fatalf("rc=%d stderr=%q", rc, stderr.String())
	}
	data, err := os.ReadFile(authPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(stdout.String(), "yolo-broker:1") {
		t.Fatalf("stdout exposed canonical refresh token: %q", stdout.String())
	}
	var auth struct {
		AuthMode string `json:"auth_mode"`
		Tokens   struct {
			AccessToken  string `json:"access_token"`
			IDToken      string `json:"id_token"`
			RefreshToken string `json:"refresh_token"`
			AccountID    string `json:"account_id"`
		} `json:"tokens"`
	}
	if err := json.Unmarshal(data, &auth); err != nil {
		t.Fatal(err)
	}
	if auth.AuthMode != "chatgpt" || auth.Tokens.AccessToken != "access-1" ||
		auth.Tokens.IDToken != "id-1" || auth.Tokens.RefreshToken != "yolo-broker:1" || auth.Tokens.AccountID != "acct-1" {
		t.Fatalf("Codex auth view = %s", data)
	}
	info, err := os.Stat(authPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("Codex auth mode = %o, want 600", info.Mode().Perm())
	}
}

func TestWriteCodexAuthRejectsCanonicalRefreshSecret(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".codex", "auth.json")
	response := json.RawMessage(`{"access_token":"access","id_token":"id","refresh_token":"canonical-secret","expires_at":4102444800000}`)
	if err := WriteCodexAuth(path, response, ""); err == nil || !strings.Contains(err.Error(), "non-broker") {
		t.Fatalf("WriteCodexAuth error = %v, want non-broker credential refusal", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("refused credential wrote %s: %v", path, err)
	}
}

// shortSocketDir returns a per-test directory short enough to hold an AF_UNIX socket path.
//
// darwin's sun_path is 104 bytes including the NUL (Linux's is 108), and t.TempDir() is rooted
// at TMPDIR — which on macOS is /var/folders/<2>/<26>/T/, ~49 bytes before the test name is
// appended. This package's sockets overran it.
//
// ⚠ THE SYMPTOM IS NOT A BIND ERROR, which is why it cost a CI run to find: the listener is
// reached through a helper, so an over-long path surfaces as "socket was not published" after a
// timeout. MEASURED 2026-09-15 — check-macos red on `35bf7b47`; reproduced on Linux by pointing
// TMPDIR at an 80-byte path, which is stricter than darwin's own ~49.
//
// The same helper, with the same comment, exists in internal/oauthbroker and eight other
// packages take the same MkdirTemp(testtmp.ShortDir(), …) approach. It is per-package because a test helper
// cannot be imported across them.
func shortSocketDir(t *testing.T) string {
	t.Helper()
	d, err := os.MkdirTemp(testtmp.ShortDir(), "yj-openauth-")
	if err != nil {
		t.Fatal(err)
	}
	if len(d)+len("/broker.endpoint") > 103 {
		t.Fatalf("short socket dir is not short: %s", d)
	}
	t.Cleanup(func() { _ = os.RemoveAll(d) })
	return d
}

func TestRunTokenMergesPiViewWithoutCanonicalRefreshSecret(t *testing.T) {
	authPath := filepath.Join(t.TempDir(), ".pi", "agent", "auth.json")
	if err := os.MkdirAll(filepath.Dir(authPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(authPath, []byte(`{"anthropic":{"type":"api_key","key":"keep-me"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	endpoint := clientEndpoint(t, func(s *hostservice.Session) {
		if _, present := s.Get("view"); present {
			s.Stderr("Pi must use the access-only view\n")
			s.Exit(2)
			return
		}
		_ = s.JSON(map[string]any{
			"access_token": "access-pi", "expires_at": int64(4_102_444_800_000),
			"account_id": "acct-pi", "generation": int64(7),
			// A compromised response must not trick the writer into persisting this.
			"refresh_token": "canonical-must-not-escape",
		})
		s.Exit(0)
	})
	var stdout, stderr bytes.Buffer
	rc := Run([]string{"token", "--pi-auth", authPath}, func(name string) string {
		if name == EndpointEnv {
			return endpoint
		}
		return ""
	}, &stdout, &stderr)
	if rc != 0 {
		t.Fatalf("rc=%d stderr=%q", rc, stderr.String())
	}
	data, err := os.ReadFile(authPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "canonical-must-not-escape") || strings.Contains(stdout.String(), "access-pi") {
		t.Fatalf("Pi materialization exposed broker response: file=%s stdout=%q", data, stdout.String())
	}
	var got map[string]map[string]any
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	pi := got["openai-codex"]
	if pi["type"] != "oauth" || pi["access"] != "access-pi" || pi["refresh"] != "yolo-broker:7" ||
		pi["expires"] != float64(4_102_444_800_000) || pi["accountId"] != "acct-pi" {
		t.Fatalf("Pi credential = %#v", pi)
	}
	if got["anthropic"]["key"] != "keep-me" {
		t.Fatalf("Pi writer lost existing provider: %s", data)
	}
	if info, err := os.Stat(authPath); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("Pi auth mode = %v, %v; want 0600", info, err)
	}
}

func TestWritePiAuthWaitsForPisProperLockfile(t *testing.T) {
	authPath := filepath.Join(t.TempDir(), "auth.json")
	lockPath := authPath + ".lock"
	if err := os.Mkdir(lockPath, 0o700); err != nil {
		t.Fatal(err)
	}
	go func() {
		time.Sleep(50 * time.Millisecond)
		_ = os.Remove(lockPath)
	}()
	response := json.RawMessage(`{"access_token":"access","expires_at":4102444800000,"generation":2}`)
	if err := WritePiAuth(authPath, response); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(lockPath); !os.IsNotExist(err) {
		t.Fatalf("Pi-compatible lock remained: %v", err)
	}
}
