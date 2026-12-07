package copilotauth

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func testBrokerInTemp(t *testing.T) Broker {
	t.Helper()
	dir := t.TempDir()
	return Broker{
		StatePath: filepath.Join(dir, StateFileName),
		LockPath:  filepath.Join(dir, LockFileName),
	}
}

func TestLoginDeviceFlowSuccessAndEnterprise(t *testing.T) {
	var gotDeviceReq, gotTokenReq int32
	var gotDeviceBody, gotTokenBody map[string]string
	var gotAuthHeader string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login/device/code":
			atomic.AddInt32(&gotDeviceReq, 1)
			if err := json.NewDecoder(r.Body).Decode(&gotDeviceBody); err != nil {
				t.Errorf("decode device code req: %v", err)
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(DeviceCodeResponse{
				DeviceCode:      "dev-123",
				UserCode:        "ABCD-EFGH",
				VerificationURI: "https://ghe.example.com/login/device",
				ExpiresIn:       600,
				Interval:        1,
			})
		case "/login/oauth/access_token":
			n := atomic.AddInt32(&gotTokenReq, 1)
			if err := json.NewDecoder(r.Body).Decode(&gotTokenBody); err != nil {
				t.Errorf("decode access token req: %v", err)
			}
			w.Header().Set("Content-Type", "application/json")
			switch n {
			case 1:
				_ = json.NewEncoder(w).Encode(map[string]any{"error": "authorization_pending"})
			case 2:
				_ = json.NewEncoder(w).Encode(map[string]any{"error": "slow_down", "interval": 2})
			default:
				_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "ghu_device_secret"})
			}
		case "/copilot_internal/v2/token":
			gotAuthHeader = r.Header.Get("Authorization")
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"token":      "tid=1;exp=1900000000;proxy-ep=proxy.enterprise.ghe.example.com",
				"expires_at": int64(1900000000),
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	broker := testBrokerInTemp(t)
	var out bytes.Buffer
	var waitIntervals []time.Duration

	state, err := Login(context.Background(), LoginOptions{
		EnterpriseDomain: "https://ghe.example.com/some/path",
		Broker:           broker,
		Exchanger:        Upstream{TokenURL: srv.URL + "/copilot_internal/v2/token", Client: srv.Client()},
		DeviceFlow: DeviceFlowClient{
			DeviceCodeURL:  srv.URL + "/login/device/code",
			AccessTokenURL: srv.URL + "/login/oauth/access_token",
			Client:         srv.Client(),
			Wait: func(ctx context.Context, d time.Duration) error {
				waitIntervals = append(waitIntervals, d)
				return nil
			},
		},
		Out: &out,
	})
	if err != nil {
		t.Fatalf("Login: %v", err)
	}

	if gotDeviceBody["client_id"] != GitHubDeviceFlowClientID || gotDeviceBody["scope"] != GitHubDeviceFlowScope {
		t.Errorf("device code body = %+v, want client_id=%s scope=%s", gotDeviceBody, GitHubDeviceFlowClientID, GitHubDeviceFlowScope)
	}
	if gotTokenBody["client_id"] != GitHubDeviceFlowClientID || gotTokenBody["device_code"] != "dev-123" {
		t.Errorf("access token body = %+v", gotTokenBody)
	}
	if len(waitIntervals) != 3 || waitIntervals[0] != time.Second || waitIntervals[1] != time.Second || waitIntervals[2] != 2*time.Second {
		t.Errorf("wait intervals = %v, want [1s 1s 2s]", waitIntervals)
	}
	if gotAuthHeader != "Bearer ghu_device_secret" {
		t.Errorf("copilot exchange Authorization = %q, want Bearer ghu_device_secret", gotAuthHeader)
	}
	if !strings.Contains(out.String(), "ABCD-EFGH") || !strings.Contains(out.String(), "https://ghe.example.com/login/device") {
		t.Errorf("output missing code or verification URI:\n%s", out.String())
	}
	if state.EnterpriseDomain != "ghe.example.com" || state.GitHubToken != "ghu_device_secret" {
		t.Errorf("state = %+v", state)
	}
	if state.APIBaseURL != "https://api.enterprise.ghe.example.com" {
		t.Errorf("APIBaseURL = %q, want https://api.enterprise.ghe.example.com", state.APIBaseURL)
	}

	info, err := os.Stat(broker.StatePath)
	if err != nil {
		t.Fatalf("stat credentials.json: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("credentials.json mode = %04o, want 0600", perm)
	}
}

func TestLoginLeavesExistingCredentialsUntouchedOnErrorOrCancel(t *testing.T) {
	broker := testBrokerInTemp(t)
	orig, err := broker.Replace("ghu_existing", "", ExchangedToken{
		CopilotToken: "tid=orig;proxy-ep=proxy.individual.githubcopilot.com",
		ExpiresAt:    1900000000,
	})
	if err != nil {
		t.Fatalf("seed existing credentials: %v", err)
	}

	cases := []struct {
		name      string
		pollError string
		cancel    bool
		tokenCode int
	}{
		{name: "access denied", pollError: "access_denied"},
		{name: "expired token", pollError: "expired_token"},
		{name: "cancelled", cancel: true},
		{name: "copilot exchange 401", tokenCode: http.StatusUnauthorized},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/login/device/code":
					_ = json.NewEncoder(w).Encode(DeviceCodeResponse{
						DeviceCode:      "dev-x",
						UserCode:        "CODE-1234",
						VerificationURI: "https://github.com/login/device",
						ExpiresIn:       60,
						Interval:        1,
					})
				case "/login/oauth/access_token":
					if tc.pollError != "" {
						_ = json.NewEncoder(w).Encode(map[string]any{"error": tc.pollError})
						return
					}
					_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "ghu_new_candidate"})
				case "/copilot_internal/v2/token":
					code := tc.tokenCode
					if code == 0 {
						code = http.StatusOK
					}
					w.WriteHeader(code)
				}
			}))
			defer srv.Close()

			_, err := Login(ctx, LoginOptions{
				Broker:    broker,
				Exchanger: Upstream{TokenURL: srv.URL + "/copilot_internal/v2/token", Client: srv.Client()},
				DeviceFlow: DeviceFlowClient{
					DeviceCodeURL:  srv.URL + "/login/device/code",
					AccessTokenURL: srv.URL + "/login/oauth/access_token",
					Client:         srv.Client(),
					Wait: func(ctx context.Context, d time.Duration) error {
						if tc.cancel {
							cancel()
							return ctx.Err()
						}
						return nil
					},
				},
			})
			if err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}

			got, err := broker.Current()
			if err != nil {
				t.Fatalf("broker.Current: %v", err)
			}
			if got != orig {
				t.Errorf("existing credentials mutated: got %+v, want %+v", got, orig)
			}
		})
	}
}

func TestImportCandidatesValidationAndImmutability(t *testing.T) {
	dir := t.TempDir()
	sharedAuth := filepath.Join(dir, "shared", "auth.json")
	agentAuth := filepath.Join(dir, "agent", "auth.json")
	if err := os.MkdirAll(filepath.Dir(sharedAuth), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(agentAuth), 0o700); err != nil {
		t.Fatal(err)
	}

	// sharedAuth exists but has only another provider; agentAuth has github-copilot.
	if err := os.WriteFile(sharedAuth, []byte(`{"anthropic":{"type":"api_key","key":"sk-ant"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	agentBytes := []byte(`{
  "github-copilot": {
    "type": "oauth",
    "refresh": "ghu_imported_secret",
    "access": "old",
    "expires": 123,
    "enterpriseUrl": "https://corp.ghe.com"
  }
}`)
	if err := os.WriteFile(agentAuth, agentBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"token":      "tid=imp;exp=1900000500;proxy-ep=proxy.corp.ghe.com",
			"expires_at": int64(1900000500),
		})
	}))
	defer srv.Close()

	broker := testBrokerInTemp(t)
	res, err := Import(context.Background(), ImportOptions{
		Candidates: []string{sharedAuth, agentAuth},
		Broker:     broker,
		Exchanger:  Upstream{TokenURL: srv.URL, Client: srv.Client()},
	})
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	if res.SourcePath != agentAuth {
		t.Errorf("SourcePath = %q, want %q", res.SourcePath, agentAuth)
	}
	if gotAuth != "Bearer ghu_imported_secret" {
		t.Errorf("validation auth = %q", gotAuth)
	}
	if res.State.EnterpriseDomain != "corp.ghe.com" || res.State.GitHubToken != "ghu_imported_secret" {
		t.Errorf("State = %+v", res.State)
	}
	afterSource, err := os.ReadFile(agentAuth)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(afterSource, agentBytes) {
		t.Errorf("source auth.json was mutated:\ngot:  %s\nwant: %s", afterSource, agentBytes)
	}
	info, err := os.Stat(broker.StatePath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("credentials.json perm = %04o, want 0600", info.Mode().Perm())
	}
}

func TestStatusAndLogout(t *testing.T) {
	dir := t.TempDir()
	legacy := filepath.Join(dir, "auth.json")
	if err := os.WriteFile(legacy, []byte(`{"github-copilot":{"type":"oauth","refresh":"ghu_legacy"}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	broker := testBrokerInTemp(t)
	report, err := Status(broker, []string{legacy})
	if err != nil {
		t.Fatalf("Status (unauthenticated): %v", err)
	}
	if report.LoggedIn || report.LegacyImportPath != legacy {
		t.Errorf("unauthenticated report = %+v, want LoggedIn=false LegacyImportPath=%q", report, legacy)
	}

	_, err = broker.Replace("ghu_secret_never_show", "", ExchangedToken{
		CopilotToken: "tid=secret_copilot_tok;exp=1900001000;proxy-ep=proxy.individual.githubcopilot.com",
		ExpiresAt:    1900001000,
	})
	if err != nil {
		t.Fatal(err)
	}

	report, err = Status(broker, []string{legacy})
	if err != nil {
		t.Fatalf("Status (authenticated): %v", err)
	}
	if !report.LoggedIn || report.EnterpriseDomain != "github.com" || report.APIBaseURL != "https://api.individual.githubcopilot.com" {
		t.Errorf("authenticated report = %+v", report)
	}

	if err := broker.Logout(); err != nil {
		t.Fatalf("Logout: %v", err)
	}
	if _, err := os.Stat(broker.StatePath); !os.IsNotExist(err) {
		t.Errorf("credentials.json still exists after Logout: %v", err)
	}
	// Idempotent second logout.
	if err := broker.Logout(); err != nil {
		t.Fatalf("second Logout: %v", err)
	}
}

func TestHasLoginAndSyntheticPlaceholderRejection(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))

	if HasLogin() {
		t.Fatal("HasLogin() = true when credentials.json is absent")
	}

	// Synthetic placeholder from older yolo-copilot-auth.js is rejected and not offered for import.
	poisoned := filepath.Join(home, "poisoned-auth.json")
	if err := os.WriteFile(poisoned, []byte(`{"github-copilot":{"type":"oauth","refresh":"yolo-wire-bridge","access":"deadbeef","expires":9999999999999}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ReadPiCopilotEntry(poisoned); err == nil || !strings.Contains(err.Error(), "yolo copilot-auth login") {
		t.Errorf("ReadPiCopilotEntry(poisoned) = %v, want error naming yolo copilot-auth login", err)
	}
	if got, ok := FindLegacyPiCopilotAuth([]string{poisoned}); ok {
		t.Errorf("FindLegacyPiCopilotAuth accepted poisoned entry: %q", got)
	}
	if msg := UnloggedInPiNotice([]string{poisoned}); !strings.Contains(msg, "yolo copilot-auth login") {
		t.Errorf("UnloggedInPiNotice(poisoned) = %q, want login guidance", msg)
	}

	validLegacy := filepath.Join(home, "valid-auth.json")
	if err := os.WriteFile(validLegacy, []byte(`{"github-copilot":{"type":"oauth","refresh":"ghu_valid_legacy"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if msg := UnloggedInPiNotice([]string{validLegacy}); !strings.Contains(msg, "yolo copilot-auth import") || !strings.Contains(msg, "auth.json") {
		t.Errorf("UnloggedInPiNotice(validLegacy) = %q, want import guidance", msg)
	}

	broker := DefaultBroker()
	if _, err := broker.Replace("ghu_host_token", "", ExchangedToken{
		CopilotToken: "tid=ok;exp=1900001000;proxy-ep=proxy.individual.githubcopilot.com",
		ExpiresAt:    1900001000,
	}); err != nil {
		t.Fatal(err)
	}
	if !HasLogin() {
		t.Fatal("HasLogin() = false after broker.Replace")
	}
}
