package mcpauth

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRunServiceLoginPKCEAndConfidentialCustody(t *testing.T) {
	var seenCodeChallenge string
	var seenScope string
	var seenPrompt string
	var seenAccessType string
	var seenClientSecret string
	var seenGrantType string
	var seenVerifier string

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
				t.Fatalf("ParseForm: %v", err)
			}
			seenGrantType = r.FormValue("grant_type")
			seenClientSecret = r.FormValue("client_secret")
			seenVerifier = r.FormValue("code_verifier")
			switch seenGrantType {
			case "authorization_code":
				sum := sha256.Sum256([]byte(seenVerifier))
				gotChallenge := base64.RawURLEncoding.EncodeToString(sum[:])
				if gotChallenge != seenCodeChallenge {
					t.Fatalf("PKCE challenge mismatch: got %q, want %q", gotChallenge, seenCodeChallenge)
				}
				_ = json.NewEncoder(w).Encode(map[string]any{
					"access_token":  "svc-access-1",
					"refresh_token": "svc-refresh-1",
					"expires_in":    3600,
					"token_type":    "Bearer",
				})
			case "refresh_token":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"access_token":  "svc-access-2",
					"refresh_token": "svc-refresh-2",
					"expires_in":    3600,
					"token_type":    "Bearer",
				})
			default:
				http.Error(w, "unsupported grant_type", http.StatusBadRequest)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	secretDir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	secretFile := filepath.Join(secretDir, "svc.secret")
	if err := os.WriteFile(secretFile, []byte("top-secret-client-secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	custodyDir := filepath.Join(t.TempDir(), "service-auth")
	custody, err := NewServiceCustodyStore(custodyDir)
	if err != nil {
		t.Fatalf("NewServiceCustodyStore: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	spec := ServiceLoginSpec{
		Service:  "example-drive",
		Issuer:   srv.URL,
		ClientID: "example-client-id",
		SecretSource: ClientSecretSource{
			File: secretFile,
		},
		Scopes:          []string{"read", "write"},
		ExtraAuthParams: map[string]string{"access_type": "offline", "prompt": "consent"},
	}

	rec, err := RunServiceLogin(ctx, custody, TokenClient{HTTP: srv.Client()}, spec, func(authURL string) {
		u, parseErr := url.Parse(authURL)
		if parseErr != nil {
			t.Errorf("parse authURL: %v", parseErr)
			return
		}
		q := u.Query()
		seenCodeChallenge = q.Get("code_challenge")
		seenScope = q.Get("scope")
		seenPrompt = q.Get("prompt")
		seenAccessType = q.Get("access_type")
		cbURL, cbErr := url.Parse(q.Get("redirect_uri"))
		if cbErr != nil {
			t.Errorf("parse redirect_uri: %v", cbErr)
			return
		}
		cbQ := cbURL.Query()
		cbQ.Set("code", "auth-code-123")
		cbQ.Set("state", q.Get("state"))
		cbURL.RawQuery = cbQ.Encode()
		go func() {
			resp, getErr := http.Get(cbURL.String())
			if getErr == nil {
				_ = resp.Body.Close()
			}
		}()
	})
	if err != nil {
		t.Fatalf("RunServiceLogin: %v", err)
	}

	if seenScope != "read write" || seenPrompt != "consent" || seenAccessType != "offline" {
		t.Fatalf("auth params mismatch: scope=%q prompt=%q access_type=%q", seenScope, seenPrompt, seenAccessType)
	}
	if seenClientSecret != "top-secret-client-secret" {
		t.Fatalf("token endpoint client_secret = %q, want top-secret-client-secret", seenClientSecret)
	}
	if rec.Service != "example-drive" || rec.State != "live" || rec.AccessToken != "svc-access-1" || rec.RefreshToken != "svc-refresh-1" {
		t.Fatalf("unexpected saved record: %+v", rec)
	}

	recordsPath := filepath.Join(custodyDir, "records.json")
	info, err := os.Stat(recordsPath)
	if err != nil {
		t.Fatalf("stat records.json: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("records.json mode = %o, want 0600", info.Mode().Perm())
	}
	raw, err := os.ReadFile(recordsPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "top-secret-client-secret") {
		t.Fatal("records.json must never store client_secret")
	}

	// Verify ServiceBroker refreshes using host-only client_secret when expired.
	now := time.Now().Add(2 * time.Hour)
	broker := &ServiceBroker{
		Custody: custody,
		Client:  TokenClient{HTTP: srv.Client()},
		Now:     func() time.Time { return now },
	}
	tok, err := broker.EnsureFresh(ctx, "example-drive", spec.SecretSource)
	if err != nil {
		t.Fatalf("EnsureFresh: %v", err)
	}
	if tok != "svc-access-2" {
		t.Fatalf("EnsureFresh token = %q, want svc-access-2", tok)
	}
	if seenGrantType != "refresh_token" {
		t.Fatalf("grant_type = %q, want refresh_token", seenGrantType)
	}
}

func TestRunServiceLoginRejectsStateMismatch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer srv.Close()

	custody, err := NewServiceCustodyStore(filepath.Join(t.TempDir(), "service-auth"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	spec := ServiceLoginSpec{
		Service:               "example-drive",
		AuthorizationEndpoint: srv.URL + "/authorize",
		TokenEndpoint:         srv.URL + "/token",
		ClientID:              "cid",
	}
	_, err = RunServiceLogin(ctx, custody, TokenClient{HTTP: srv.Client()}, spec, func(authURL string) {
		u, _ := url.Parse(authURL)
		cbURL, _ := url.Parse(u.Query().Get("redirect_uri"))
		q := cbURL.Query()
		q.Set("code", "c")
		q.Set("state", "wrong-state")
		cbURL.RawQuery = q.Encode()
		go func() {
			resp, getErr := http.Get(cbURL.String())
			if getErr == nil {
				_ = resp.Body.Close()
			}
		}()
	})
	if err == nil || !strings.Contains(err.Error(), "state mismatch") {
		t.Fatalf("RunServiceLogin error = %v, want state mismatch", err)
	}
}
