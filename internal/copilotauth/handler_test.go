package copilotauth

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestHandlerTokenAndStatusZeroSecretExposure(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	now := time.Unix(1_800_000_000, 0)
	const secretGH = "ghu_super_secret_github_token_never_expose"
	const secretCopilot = "tid=copilot_tok_1;proxy-ep=proxy.enterprise.ghe.example.com"

	b := Broker{
		StatePath: filepath.Join(dir, StateFileName),
		LockPath:  filepath.Join(dir, LockFileName),
		Now:       func() time.Time { return now },
		Exchanger: fakeExchanger{fn: func(ctx context.Context, gh, ent string) (ExchangedToken, error) {
			return ExchangedToken{
				CopilotToken: secretCopilot,
				ExpiresAt:    now.Add(30 * time.Minute).Unix(),
			}, nil
		}},
	}
	h := NewHandler(b)

	// 1. Unauthenticated: GET /v1/status -> logged_in: false, POST /v1/token -> 401 login_required.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/status", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status unauth code = %d", rec.Code)
	}
	var st StatusResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if st.LoggedIn {
		t.Errorf("expected logged_in=false, got %+v", st)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/token", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("token unauth code = %d, want 401", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "login_required") ||
		!strings.Contains(rec.Body.String(), "yolo copilot-auth login") ||
		!strings.Contains(rec.Body.String(), "yolo copilot-auth import") {
		t.Errorf("401 body missing guidance: %s", rec.Body.String())
	}

	// 2. Authenticated: POST /v1/token returns copilot_token, never github_token.
	if _, err := b.Replace(secretGH, "ghe.example.com", ExchangedToken{
		CopilotToken: secretCopilot,
		ExpiresAt:    now.Add(30 * time.Minute).Unix(),
	}); err != nil {
		t.Fatal(err)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/token", bytes.NewBufferString(`{}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("token auth code = %d, body=%s", rec.Code, rec.Body.String())
	}
	rawTokenBody := rec.Body.String()
	if strings.Contains(rawTokenBody, "github_token") || strings.Contains(rawTokenBody, secretGH) {
		t.Fatalf("POST /v1/token leaked github_token: %s", rawTokenBody)
	}
	var tokRes TokenResult
	if err := json.Unmarshal(rec.Body.Bytes(), &tokRes); err != nil {
		t.Fatal(err)
	}
	if tokRes.CopilotToken != secretCopilot || tokRes.APIBaseURL != "https://api.enterprise.ghe.example.com" || tokRes.Generation != 1 {
		t.Errorf("unexpected TokenResult: %+v", tokRes)
	}

	// 3. GET /v1/status returns metadata, never github_token or copilot_token.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/status", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status auth code = %d", rec.Code)
	}
	rawStatusBody := rec.Body.String()
	if strings.Contains(rawStatusBody, secretGH) || strings.Contains(rawStatusBody, secretCopilot) ||
		strings.Contains(rawStatusBody, "github_token") || strings.Contains(rawStatusBody, "copilot_token") {
		t.Fatalf("GET /v1/status leaked secret: %s", rawStatusBody)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if !st.LoggedIn || st.EnterpriseDomain != "ghe.example.com" || st.Generation != 1 {
		t.Errorf("unexpected StatusResponse: %+v", st)
	}

	// 4. Method and body validation.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/token", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET /v1/token = %d, want 405", rec.Code)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/token", bytes.NewBufferString(`{bad`)))
	if rec.Code != http.StatusBadRequest {
		t.Errorf("bad JSON POST /v1/token = %d, want 400", rec.Code)
	}
}

func TestHandlerErrorStatusMapping(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	now := time.Unix(1_800_000_000, 0)

	b := Broker{
		StatePath: filepath.Join(dir, StateFileName),
		LockPath:  filepath.Join(dir, LockFileName),
		Now:       func() time.Time { return now },
		Exchanger: fakeExchanger{fn: func(ctx context.Context, gh, ent string) (ExchangedToken, error) {
			return ExchangedToken{}, &UpstreamError{StatusCode: http.StatusBadGateway}
		}},
	}
	if _, err := b.Replace("ghu_secret", "", ExchangedToken{
		CopilotToken: "tid=1",
		ExpiresAt:    now.Add(30 * time.Minute).Unix(),
	}); err != nil {
		t.Fatal(err)
	}

	h := NewHandler(b)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/token", bytes.NewBufferString(`{"force_refresh":true}`)))
	if rec.Code != http.StatusBadGateway {
		t.Errorf("upstream failure code = %d, want 502", rec.Code)
	}
	// github_token must still be intact.
	if st, err := b.Current(); err != nil || st.GitHubToken != "ghu_secret" {
		t.Errorf("state after 502 = %+v, err=%v", st, err)
	}
}
