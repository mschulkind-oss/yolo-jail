package cli

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/mcpauth"
)

func TestAuthDispatchAndHelp(t *testing.T) {
	rc, _, stderr := captureDispatchRC(t, []string{"auth"})
	if rc != 2 || !strings.Contains(stderr, "Usage: yolo auth <login|status|logout>") {
		t.Fatalf("`yolo auth` rc=%d stderr=%q", rc, stderr)
	}

	rc, stdout, stderr := captureDispatchRC(t, []string{"auth", "--help"})
	if rc != 0 || !strings.Contains(stdout, "Usage: yolo auth <login|status|logout>") {
		t.Fatalf("`yolo auth --help` rc=%d stdout=%q stderr=%q", rc, stdout, stderr)
	}

	rc, stdout, stderr = captureDispatchRC(t, []string{"auth", "status", "--json"})
	if rc != 0 {
		t.Fatalf("`yolo auth status --json` rc=%d stderr=%q", rc, stderr)
	}
	var parsed struct {
		Services []any `json:"services"`
	}
	if err := json.Unmarshal([]byte(stdout), &parsed); err != nil {
		t.Fatalf("unmarshal status json: %v\nstdout=%s", err, stdout)
	}
}

func TestAuthLoginRefusesInJailAndUnknownService(t *testing.T) {
	var stdout, stderr bytes.Buffer
	rc := authMain([]string{"login", "example"}, true, &stdout, &stderr, defaultAuthDeps())
	if rc != 2 || !strings.Contains(stderr.String(), "run it on the host") {
		t.Fatalf("in-jail login rc=%d stderr=%q", rc, stderr.String())
	}

	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))

	stdout.Reset()
	stderr.Reset()
	rc = authMain([]string{"login", "missing-svc"}, false, &stdout, &stderr, authDeps{
		custodyDir: filepath.Join(home, ".local", "share", "yolo-jail", "service-auth"),
	})
	if rc != 1 || !strings.Contains(stderr.String(), "not registered in your user config") {
		t.Fatalf("unknown service login rc=%d stderr=%q", rc, stderr.String())
	}
}

func TestAuthLoginAndStatusHostCustody(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/.well-known/oauth-authorization-server":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"issuer":                 srv.URL,
				"authorization_endpoint": srv.URL + "/authorize",
				"token_endpoint":         srv.URL + "/token",
			})
		case "/token":
			if err := r.ParseForm(); err != nil {
				t.Fatal(err)
			}
			if r.FormValue("client_secret") != "cli-secret-never-leaks" {
				http.Error(w, "bad client_secret", http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token":  "cli-access-never-printed",
				"refresh_token": "cli-refresh-never-printed",
				"expires_in":    3600,
				"token_type":    "Bearer",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))

	cfgDir := filepath.Join(home, ".config", "yolo-jail")
	secretsDir := filepath.Join(cfgDir, "secrets")
	if err := os.MkdirAll(secretsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	secretFile := filepath.Join(secretsDir, "example.secret")
	if err := os.WriteFile(secretFile, []byte("cli-secret-never-leaks"), 0o600); err != nil {
		t.Fatal(err)
	}
	userToml := `[auth_services.example-svc]
type = "oauth2"
issuer = "` + srv.URL + `"
client_id = "example-client"
client_secret_file = "` + secretFile + `"
scopes = ["read"]
`
	if err := os.WriteFile(filepath.Join(cfgDir, "config.toml"), []byte(userToml), 0o600); err != nil {
		t.Fatal(err)
	}

	custodyDir := filepath.Join(home, ".local", "share", "yolo-jail", "service-auth")
	deps := authDeps{
		httpClient: srv.Client(),
		custodyDir: custodyDir,
		now:        time.Now,
		openBrowser: func(authURL string) error {
			u, _ := url.Parse(authURL)
			cbURL, _ := url.Parse(u.Query().Get("redirect_uri"))
			q := cbURL.Query()
			q.Set("code", "code-xyz")
			q.Set("state", u.Query().Get("state"))
			cbURL.RawQuery = q.Encode()
			go func() {
				resp, getErr := http.Get(cbURL.String())
				if getErr == nil {
					_ = resp.Body.Close()
				}
			}()
			return nil
		},
	}

	var stdout, stderr bytes.Buffer
	rc := authMain([]string{"login", "example-svc"}, false, &stdout, &stderr, deps)
	if rc != 0 {
		t.Fatalf("login rc=%d stdout=%q stderr=%q", rc, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), "Signed in to example-svc") {
		t.Fatalf("unexpected login stdout: %q", stdout.String())
	}
	for _, secret := range []string{"cli-secret-never-leaks", "cli-access-never-printed", "cli-refresh-never-printed"} {
		if strings.Contains(stdout.String(), secret) || strings.Contains(stderr.String(), secret) {
			t.Fatalf("secret %q leaked in login output", secret)
		}
	}

	// Verify status reports signed_in and leaks zero secrets/tokens.
	stdout.Reset()
	stderr.Reset()
	rc = authMain([]string{"status", "example-svc"}, false, &stdout, &stderr, deps)
	if rc != 0 || !strings.Contains(stdout.String(), "signed_in") {
		t.Fatalf("status rc=%d stdout=%q stderr=%q", rc, stdout.String(), stderr.String())
	}
	for _, secret := range []string{"cli-secret-never-leaks", "cli-access-never-printed", "cli-refresh-never-printed"} {
		if strings.Contains(stdout.String(), secret) || strings.Contains(stderr.String(), secret) {
			t.Fatalf("secret %q leaked in status output", secret)
		}
	}

	// Verify records.json never stores client_secret.
	recBytes, err := os.ReadFile(filepath.Join(custodyDir, "records.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(recBytes), "cli-secret-never-leaks") {
		t.Fatal("records.json must never store client_secret")
	}
}

func TestAuthLogoutRefusesInJailAndValidatesName(t *testing.T) {
	var stdout, stderr bytes.Buffer
	rc := authMain([]string{"logout", "example"}, true, &stdout, &stderr, defaultAuthDeps())
	if rc != 2 || !strings.Contains(stderr.String(), "run it on the host") {
		t.Fatalf("in-jail logout rc=%d stderr=%q", rc, stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	rc = authMain([]string{"logout", "../bad"}, false, &stdout, &stderr, defaultAuthDeps())
	if rc != 2 || !strings.Contains(stderr.String(), "invalid service name") {
		t.Fatalf("invalid logout name rc=%d stderr=%q", rc, stderr.String())
	}
}

func TestAuthLogoutRemovesRecordIdempotently(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	cfgDir := filepath.Join(home, ".config", "yolo-jail")
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	userToml := "[auth_services.example-svc]\ntype = \"oauth2\"\nclient_id = \"example-client\"\n" +
		"[auth_services.other-svc]\ntype = \"oauth2\"\nclient_id = \"other-client\"\n"
	if err := os.WriteFile(filepath.Join(cfgDir, "config.toml"), []byte(userToml), 0o600); err != nil {
		t.Fatal(err)
	}
	custodyDir := filepath.Join(home, ".local", "share", "yolo-jail", "service-auth")
	deps := authDeps{custodyDir: custodyDir, now: time.Now}

	store, err := mcpauth.NewServiceCustodyStore(custodyDir)
	if err != nil {
		t.Fatal(err)
	}
	const tok = "logout-refresh-never-printed"
	if err := store.WithLock(func(file *mcpauth.ServiceCustodyFile) error {
		file.Version = 1
		file.Records = []mcpauth.ServiceRecord{
			{Service: "example-svc", Generation: 1, State: "live", RefreshToken: tok, ExpiresAtMS: time.Now().Add(time.Hour).UnixMilli()},
			{Service: "other-svc", Generation: 1, State: "live", RefreshToken: "other-refresh", ExpiresAtMS: time.Now().Add(time.Hour).UnixMilli()},
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	rc := authMain([]string{"logout", "example-svc"}, false, &stdout, &stderr, deps)
	if rc != 0 || strings.Contains(stdout.String()+stderr.String(), tok) {
		t.Fatalf("logout rc=%d stdout=%q stderr=%q", rc, stdout.String(), stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	rc = authMain([]string{"status", "example-svc"}, false, &stdout, &stderr, deps)
	if rc != 0 || !strings.Contains(stdout.String(), "example-svc (public, client=example-client): not_signed_in") {
		t.Fatalf("status after logout rc=%d stdout=%q stderr=%q", rc, stdout.String(), stderr.String())
	}

	// Sibling preserved.
	snap, err := store.Read()
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Records) != 1 || snap.Records[0].Service != "other-svc" {
		t.Fatalf("siblings after logout = %+v", snap.Records)
	}

	// Second logout is a clean no-op.
	stdout.Reset()
	stderr.Reset()
	rc = authMain([]string{"logout", "example-svc"}, false, &stdout, &stderr, deps)
	if rc != 0 || !strings.Contains(stdout.String(), "not signed in") || stderr.Len() != 0 {
		t.Fatalf("idempotent logout rc=%d stdout=%q stderr=%q", rc, stdout.String(), stderr.String())
	}
}
