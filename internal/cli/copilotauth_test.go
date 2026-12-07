package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/copilotauth"
)

func testCopilotAuthDeps(t *testing.T, srv *httptest.Server, candidates []string) copilotAuthDeps {
	t.Helper()
	dir := t.TempDir()
	var exchanger copilotauth.Exchanger
	var flow copilotauth.DeviceFlowClient
	if srv != nil {
		exchanger = copilotauth.Upstream{
			TokenURL: srv.URL + "/copilot_internal/v2/token",
			Client:   srv.Client(),
		}
		flow = copilotauth.DeviceFlowClient{
			DeviceCodeURL:  srv.URL + "/login/device/code",
			AccessTokenURL: srv.URL + "/login/oauth/access_token",
			Client:         srv.Client(),
			Wait:           func(context.Context, time.Duration) error { return nil },
		}
	}
	return copilotAuthDeps{
		broker: copilotauth.Broker{
			StatePath: filepath.Join(dir, copilotauth.StateFileName),
			LockPath:  filepath.Join(dir, copilotauth.LockFileName),
		},
		exchanger:  exchanger,
		deviceFlow: flow,
		candidates: candidates,
	}
}

func TestCopilotAuthIsAPublicVerb(t *testing.T) {
	rc, _, stderr := captureDispatchRC(t, []string{"copilot-auth"})
	if rc != 2 {
		t.Fatalf("`yolo copilot-auth` rc = %d, want 2\nstderr: %s", rc, stderr)
	}
	if !strings.Contains(stderr, "Usage: yolo copilot-auth <login|import|status|logout>") {
		t.Errorf("`yolo copilot-auth` did not print copilotAuthUsage:\n%s", stderr)
	}

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	t.Setenv("PI_CODING_AGENT_DIR", "")
	rc, stdout, stderr := captureDispatchRC(t, []string{"copilot-auth", "status"})
	if rc != 0 || !strings.Contains(stdout, "not logged in") {
		t.Fatalf("`yolo copilot-auth status` rc = %d, want 0 and 'not logged in'\nstdout: %s\nstderr: %s",
			rc, stdout, stderr)
	}
}

func TestCopilotAuthLoginStatusLogoutCLI(t *testing.T) {
	const (
		ghSecret      = "ghu_cli_super_secret"
		copilotSecret = "tid=copilot_cli_secret;exp=1900002000;proxy-ep=proxy.corp.ghe.example"
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login/device/code":
			_ = json.NewEncoder(w).Encode(copilotauth.DeviceCodeResponse{
				DeviceCode:      "dev-cli",
				UserCode:        "WXYZ-1234",
				VerificationURI: "https://corp.ghe.example/login/device",
				ExpiresIn:       300,
				Interval:        1,
			})
		case "/login/oauth/access_token":
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": ghSecret})
		case "/copilot_internal/v2/token":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"token":      copilotSecret,
				"expires_at": int64(1900002000),
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	deps := testCopilotAuthDeps(t, srv, nil)

	// In-jail refusal for mutations.
	for _, verb := range []string{"login", "import", "logout"} {
		var out, errw bytes.Buffer
		if rc := copilotAuthMain([]string{verb}, true, &out, &errw, deps); rc != 2 {
			t.Errorf("%s inJail rc = %d, want 2 (stderr: %s)", verb, rc, errw.String())
		}
	}

	// Host login with --enterprise.
	var out, errw bytes.Buffer
	rc := copilotAuthMain([]string{"login", "--enterprise", "corp.ghe.example"}, false, &out, &errw, deps)
	if rc != 0 {
		t.Fatalf("login rc = %d, stderr: %s", rc, errw.String())
	}
	if !strings.Contains(out.String(), "WXYZ-1234") || !strings.Contains(out.String(), "https://api.corp.ghe.example") {
		t.Errorf("login stdout unexpected:\n%s", out.String())
	}
	if strings.Contains(out.String(), ghSecret) || strings.Contains(out.String(), copilotSecret) ||
		strings.Contains(errw.String(), ghSecret) || strings.Contains(errw.String(), copilotSecret) {
		t.Fatalf("login leaked secret material")
	}

	// Status when logged in.
	out.Reset()
	errw.Reset()
	rc = copilotAuthMain([]string{"status"}, false, &out, &errw, deps)
	if rc != 0 {
		t.Fatalf("status rc = %d, stderr: %s", rc, errw.String())
	}
	for _, want := range []string{
		"logged in",
		"corp.ghe.example",
		"https://api.corp.ghe.example",
		"2030-03-17T18:20:00Z",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("status stdout missing %q:\n%s", want, out.String())
		}
	}
	if strings.Contains(out.String(), ghSecret) || strings.Contains(out.String(), copilotSecret) {
		t.Fatalf("status leaked secret material:\n%s", out.String())
	}

	// Logout removes credentials.json.
	out.Reset()
	errw.Reset()
	rc = copilotAuthMain([]string{"logout"}, false, &out, &errw, deps)
	if rc != 0 {
		t.Fatalf("logout rc = %d, stderr: %s", rc, errw.String())
	}
	if !strings.Contains(errw.String(), "MACHINE-WIDE") {
		t.Errorf("logout stderr missing machine-wide notice:\n%s", errw.String())
	}
	if _, err := os.Stat(deps.broker.StatePath); !os.IsNotExist(err) {
		t.Errorf("credentials.json still exists after logout: %v", err)
	}
}

func TestCopilotAuthImportAndUnauthStatusHintCLI(t *testing.T) {
	const (
		ghSecret      = "ghu_legacy_secret"
		copilotSecret = "tid=copilot_imp_secret;exp=1900003000;proxy-ep=proxy.individual.githubcopilot.com"
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/copilot_internal/v2/token" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+ghSecret {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"token":      copilotSecret,
			"expires_at": int64(1900003000),
		})
	}))
	defer srv.Close()

	authDir := t.TempDir()
	authPath := filepath.Join(authDir, "auth.json")
	authBytes := []byte(`{"github-copilot":{"type":"oauth","refresh":"` + ghSecret + `"}}`)
	if err := os.WriteFile(authPath, authBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	deps := testCopilotAuthDeps(t, srv, []string{authPath})

	// Unauthenticated status with legacy auth.json names both import and login.
	var out, errw bytes.Buffer
	rc := copilotAuthMain([]string{"status"}, false, &out, &errw, deps)
	if rc != 0 {
		t.Fatalf("status rc = %d, stderr: %s", rc, errw.String())
	}
	for _, want := range []string{"not logged in", "yolo copilot-auth import", "yolo copilot-auth login", authPath} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("unauthenticated status missing %q:\n%s", want, out.String())
		}
	}

	// Import with --from leaves source untouched and prints removal next step.
	out.Reset()
	errw.Reset()
	rc = copilotAuthMain([]string{"import", "--from", authPath}, false, &out, &errw, deps)
	if rc != 0 {
		t.Fatalf("import rc = %d, stderr: %s", rc, errw.String())
	}
	for _, want := range []string{authPath, "github-copilot", "https://api.individual.githubcopilot.com"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("import stdout missing %q:\n%s", want, out.String())
		}
	}
	if strings.Contains(out.String(), ghSecret) || strings.Contains(out.String(), copilotSecret) {
		t.Fatalf("import leaked secret material:\n%s", out.String())
	}
	after, err := os.ReadFile(authPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(after, authBytes) {
		t.Errorf("source auth.json was mutated:\ngot:  %s\nwant: %s", after, authBytes)
	}
}
