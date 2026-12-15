package httpauthproxy

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/loopholegrant"
)

func TestAuthServiceProxyDefaultOffRefusalAndApprovedDelivery(t *testing.T) {
	var upstreamAuth string
	upstreamHits := 0
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamHits++
		upstreamAuth = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	defer upstream.Close()

	u, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}

	providerCalls := 0
	provider := func(_ context.Context, service string) (string, error) {
		providerCalls++
		if service != "example-api" {
			t.Fatalf("unexpected service %q", service)
		}
		return "short-lived-access-token", nil
	}

	// 1. Default-off: workspace grant block has no auth_services grant for example-api.
	deniedProxy := NewProxy(Policy{
		UpstreamURL:          u,
		AuthService:          "example-api",
		ServiceTokenProvider: provider,
		Grants: &loopholegrant.Block{
			Pack:         "example-pack",
			Workspace:    "/w",
			Kinds:        map[string]loopholegrant.Kind{"use": {Standing: loopholegrant.Granted}},
			AuthServices: nil,
		},
	})
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "http://http-auth-proxy.local/v1/items", nil)
	deniedProxy.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("default-off status = %d, want 403; body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "yolo request auth_services example-api") ||
		!strings.Contains(rec.Body.String(), "yolo allow auth_services on_request example-api") {
		t.Fatalf("refusal missing next step: %q", rec.Body.String())
	}
	if providerCalls != 0 || upstreamHits != 0 {
		t.Fatalf("default-off must never fetch token or hit upstream (providerCalls=%d upstreamHits=%d)", providerCalls, upstreamHits)
	}

	// 2. Approved workspace: grants.AuthServices includes example-api.
	allowedProxy := NewProxy(Policy{
		UpstreamURL:          u,
		AuthService:          "example-api",
		ServiceTokenProvider: provider,
		Grants: &loopholegrant.Block{
			Pack:         "example-pack",
			Workspace:    "/w",
			Kinds:        map[string]loopholegrant.Kind{"use": {Standing: loopholegrant.Granted}},
			AuthServices: []string{"example-api"},
		},
	})
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "http://http-auth-proxy.local/v1/items", nil)
	allowedProxy.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("approved status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	if providerCalls != 1 || upstreamHits != 1 {
		t.Fatalf("expected 1 provider call and 1 upstream hit, got %d/%d", providerCalls, upstreamHits)
	}
	if upstreamAuth != "Bearer short-lived-access-token" {
		t.Fatalf("upstream Authorization = %q, want Bearer short-lived-access-token", upstreamAuth)
	}
}

func TestLoadPolicyFromSettingsAuthServiceAndMutualExclusion(t *testing.T) {
	dir := t.TempDir()

	validPath := filepath.Join(dir, "valid.json")
	if err := os.WriteFile(validPath, []byte(`{"url":"https://api.example.test","auth_service":"example-api"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	policy, err := LoadPolicyFromSettings(validPath, PolicyOverrides{})
	if err != nil {
		t.Fatalf("LoadPolicyFromSettings(auth_service): %v", err)
	}
	if policy.AuthService != "example-api" || policy.TokenFile != "" {
		t.Fatalf("unexpected policy: %+v", policy)
	}

	conflictPath := filepath.Join(dir, "conflict.json")
	if err := os.WriteFile(conflictPath, []byte(`{"url":"https://api.example.test","auth_service":"example-api","token_file":"/tmp/tok"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadPolicyFromSettings(conflictPath, PolicyOverrides{}); err == nil || !strings.Contains(err.Error(), "mutually exclusive") {
		t.Fatalf("expected mutual exclusion error, got %v", err)
	}
}
