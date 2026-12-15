package copilotauth

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/testtmp"
)

func startCopilotAccessUnixServer(t *testing.T, h http.Handler) string {
	t.Helper()
	dir, err := os.MkdirTemp(testtmp.ShortDir(), "copilot-tok-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	fronted := filepath.Join(dir, "broker.sock")
	hostSock := HostSocketPath(fronted)
	stop := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- serveHTTPDual(h, fronted, hostSock, stop, func() {})
	}()
	t.Cleanup(func() {
		close(stop)
		<-done
	})
	exited := make(chan struct{})
	if err := waitPrivateStatus(hostSock, exited); err != nil {
		t.Fatalf("waitPrivateStatus: %v", err)
	}
	return hostSock
}

func TestCopilotRunTokenSuccessAndRenewal(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	calls := 0
	b := Broker{
		StatePath: filepath.Join(dir, StateFileName),
		LockPath:  filepath.Join(dir, LockFileName),
		Exchanger: fakeExchanger{fn: func(ctx context.Context, gh, ent string) (ExchangedToken, error) {
			calls++
			return ExchangedToken{
				CopilotToken: "tid=copilot_renewed;proxy-ep=proxy.individual.githubcopilot.com",
				ExpiresAt:    time.Now().Add(30 * time.Minute).Unix(),
			}, nil
		}},
	}
	if _, err := b.Replace("ghu_forbidden_secret", "", ExchangedToken{
		CopilotToken: "tid=copilot_expired",
		ExpiresAt:    time.Now().Add(-time.Minute).Unix(),
	}); err != nil {
		t.Fatal(err)
	}

	hostSock := startCopilotAccessUnixServer(t, NewAccessHandler(b))
	var out, errs bytes.Buffer
	rc := RunToken(nil, func(string) string { return hostSock }, &out, &errs)
	if rc != 0 {
		t.Fatalf("RunToken rc=%d err=%s", rc, errs.String())
	}
	if strings.Contains(out.String(), "ghu_forbidden_secret") || strings.Contains(out.String(), "github_token") {
		t.Fatalf("output leaked github_token: %s", out.String())
	}
	var payload struct {
		AccessToken string `json:"access_token"`
		TokenType   string `json:"token_type"`
		ExpiresAt   int64  `json:"expires_at"`
		APIBaseURL  string `json:"api_base_url"`
	}
	if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
		t.Fatalf("decode output: %v\n%s", err, out.String())
	}
	if !strings.HasPrefix(payload.AccessToken, "tid=copilot_renewed") || payload.TokenType != "Bearer" || payload.APIBaseURL == "" {
		t.Fatalf("unexpected payload: %+v", payload)
	}
	if payload.ExpiresAt <= time.Now().UnixMilli() {
		t.Fatalf("expected Unix ms expires_at in future, got %d", payload.ExpiresAt)
	}
	if calls != 1 {
		t.Fatalf("expected 1 exchange call, got %d", calls)
	}
}

func TestCopilotRunTokenRejectsBroaderCredentialsAndSecretDiagnostics(t *testing.T) {
	for _, tc := range []string{"github_token", "expired", "missing_api_base_url", "zero_generation"} {
		t.Run(tc, func(t *testing.T) {
			h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/v1/status" {
					writeJSON(w, http.StatusOK, StatusResponse{LoggedIn: true})
					return
				}
				res := map[string]any{
					"copilot_token": "access-secret",
					"expires_at":    time.Now().Add(time.Hour).Unix(),
					"api_base_url":  "https://api.individual.githubcopilot.com",
					"generation":    1,
				}
				switch tc {
				case "github_token":
					res["github_token"] = "forbidden-gh-secret"
				case "expired":
					res["expires_at"] = int64(1)
				case "missing_api_base_url":
					res["api_base_url"] = ""
				case "zero_generation":
					res["generation"] = 0
				}
				writeJSON(w, http.StatusOK, res)
			})
			hostSock := startCopilotAccessUnixServer(t, h)
			var out, errs bytes.Buffer
			rc := RunToken(nil, func(string) string { return hostSock }, &out, &errs)
			if rc != 1 || out.Len() != 0 {
				t.Fatalf("rc=%d out=%s", rc, out.String())
			}
			for _, secret := range []string{"access-secret", "forbidden-gh-secret"} {
				if strings.Contains(errs.String(), secret) {
					t.Fatal("diagnostic leaked secret")
				}
			}
		})
	}
}

func TestCopilotStartAccessPassesRestrictedFlag(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, "data"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("GO_TEST_COPILOT_DAEMON", "1")

	shortDir, err := os.MkdirTemp(testtmp.ShortDir(), "copilot-acc-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(shortDir) })
	origDir := paths.HostSingletonDir
	paths.HostSingletonDir = shortDir
	t.Cleanup(func() { paths.HostSingletonDir = origDir })

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	statePath := filepath.Join(t.TempDir(), "state", StateFileName)
	sock, stop, err := startPrivateMode(os.Stderr, func() (string, error) { return exe, nil }, "test-jail", statePath, true)
	if err != nil {
		t.Fatalf("startPrivateMode accessOnly: %v", err)
	}
	defer stop()

	if _, err := RequestAccessTokenUnix(sock); err == nil {
		t.Fatal("expected login_required error on fresh state")
	}
}
