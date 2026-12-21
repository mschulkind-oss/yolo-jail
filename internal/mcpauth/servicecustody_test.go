package mcpauth

import (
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

func evalTempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("EvalSymlinks(t.TempDir()): %v", err)
	}
	return dir
}

func TestResolveClientSecretFileAndCommand(t *testing.T) {
	dir := evalTempDir(t)
	secretPath := filepath.Join(dir, "oauth.secret")
	const secretVal = "super-secret-value-never-leak"
	if err := os.WriteFile(secretPath, []byte(secretVal), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	got, err := ResolveClientSecret(context.Background(), ClientSecretSource{File: secretPath})
	if err != nil {
		t.Fatalf("ResolveClientSecret(file): %v", err)
	}
	if got != secretVal {
		t.Fatalf("got %q, want %q", got, secretVal)
	}

	// Mutually exclusive file + command.
	if _, err := ResolveClientSecret(context.Background(), ClientSecretSource{
		File:    secretPath,
		Command: []string{"echo", "x"},
	}); err == nil || !strings.Contains(err.Error(), "mutually exclusive") {
		t.Fatalf("expected mutually exclusive error, got %v", err)
	}

	// Public client (neither set).
	got, err = ResolveClientSecret(context.Background(), ClientSecretSource{})
	if err != nil || got != "" {
		t.Fatalf("public client = (%q, %v), want (\"\", nil)", got, err)
	}

	// Symlink file must be rejected without leaking path or secret.
	linkPath := filepath.Join(dir, "link.secret")
	if err := os.Symlink(secretPath, linkPath); err != nil {
		t.Fatalf("Symlink: %v", err)
	}
	if _, err := ResolveClientSecret(context.Background(), ClientSecretSource{File: linkPath}); err == nil {
		t.Fatal("expected symlink client_secret_file to be rejected")
	} else if strings.Contains(err.Error(), linkPath) || strings.Contains(err.Error(), secretVal) {
		t.Fatalf("error leaked path or secret: %v", err)
	}

	// Unsafe permissions must be rejected.
	badMode := filepath.Join(dir, "world.secret")
	if err := os.WriteFile(badMode, []byte(secretVal), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if _, err := ResolveClientSecret(context.Background(), ClientSecretSource{File: badMode}); err == nil {
		t.Fatal("expected 0644 client_secret_file to be rejected")
	} else if strings.Contains(err.Error(), badMode) || strings.Contains(err.Error(), secretVal) {
		t.Fatalf("error leaked path or secret: %v", err)
	}

	// Command resolution with trailing newline trimmed.
	got, err = ResolveClientSecret(context.Background(), ClientSecretSource{
		Command: []string{"printf", "%s\\n", secretVal},
	})
	if err != nil {
		t.Fatalf("ResolveClientSecret(command): %v", err)
	}
	if got != secretVal {
		t.Fatalf("command got %q, want %q", got, secretVal)
	}

	// Command producing control character must fail.
	if _, err := ResolveClientSecret(context.Background(), ClientSecretSource{
		Command: []string{"printf", "bad\\007secret"},
	}); err == nil {
		t.Fatal("expected control character in command output to fail")
	}

	// Command exceeding 8 KiB must fail.
	if _, err := ResolveClientSecret(context.Background(), ClientSecretSource{
		Command: []string{"head", "-c", "9000", "/dev/zero"},
	}); err == nil {
		t.Fatal("expected >8KiB command output to fail")
	}
}

func TestServiceBrokerRefreshWithHostOnlySecretAndRotation(t *testing.T) {
	dir := evalTempDir(t)
	store, err := NewServiceCustodyStore(dir)
	if err != nil {
		t.Fatalf("NewServiceCustodyStore: %v", err)
	}

	secretFile := filepath.Join(dir, "svc.secret")
	const hostSecret = "host-only-secret-xyz"
	if err := os.WriteFile(secretFile, []byte(hostSecret), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if err := r.ParseForm(); err != nil {
			http.Error(w, "bad form", http.StatusBadRequest)
			return
		}
		if r.Form.Get("grant_type") != "refresh_token" ||
			r.Form.Get("client_id") != "cid-1" ||
			r.Form.Get("client_secret") != hostSecret ||
			r.Form.Get("refresh_token") != "rt-old" ||
			r.Form.Get("resource") != "https://api.example.com" ||
			r.Form.Get("audience") != "example-aud" {
			http.Error(w, `{"error":"invalid_client"}`, http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token":  "at-new",
			"refresh_token": "rt-rotated",
			"expires_in":    3600,
			"token_type":    "Bearer",
		})
	}))
	defer srv.Close()

	now := time.Unix(1700000000, 0).UTC()
	if err := store.WithLock(func(file *ServiceCustodyFile) error {
		file.Records = []ServiceRecord{{
			Service:       "example-svc",
			Generation:    1,
			State:         "live",
			Issuer:        "https://auth.example.com",
			TokenEndpoint: srv.URL + "/token",
			ClientID:      "cid-1",
			Resource:      "https://api.example.com",
			Audience:      "example-aud",
			AccessToken:   "at-expiring",
			RefreshToken:  "rt-old",
			ExpiresAtMS:   now.Add(5 * time.Minute).UnixMilli(), // within 10m margin -> triggers refresh
			LifetimeMS:    time.Hour.Milliseconds(),
		}}
		return nil
	}); err != nil {
		t.Fatalf("seed WithLock: %v", err)
	}

	// Verify 0600 permissions on records.json.
	info, err := os.Stat(filepath.Join(dir, "records.json"))
	if err != nil {
		t.Fatalf("stat records.json: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("records.json mode = %o, want 0600", info.Mode().Perm())
	}

	broker := &ServiceBroker{
		Custody: store,
		Client:  TokenClient{HTTP: srv.Client()},
		Now:     func() time.Time { return now },
	}
	token, err := broker.EnsureFresh(context.Background(), "example-svc", ClientSecretSource{File: secretFile})
	if err != nil {
		t.Fatalf("EnsureFresh: %v", err)
	}
	if token != "at-new" {
		t.Fatalf("EnsureFresh returned %q, want %q", token, "at-new")
	}
	if calls.Load() != 1 {
		t.Fatalf("token endpoint calls = %d, want 1", calls.Load())
	}

	// Second call within freshness window must NOT hit the token endpoint.
	token2, err := broker.EnsureFresh(context.Background(), "example-svc", ClientSecretSource{File: secretFile})
	if err != nil || token2 != "at-new" {
		t.Fatalf("second EnsureFresh = (%q, %v), want (at-new, nil)", token2, err)
	}
	if calls.Load() != 1 {
		t.Fatalf("token endpoint calls after cached read = %d, want 1", calls.Load())
	}

	// Verify rotated refresh token was persisted and client_secret is not in records.json.
	rawBytes, err := os.ReadFile(filepath.Join(dir, "records.json"))
	if err != nil {
		t.Fatalf("ReadFile records.json: %v", err)
	}
	if strings.Contains(string(rawBytes), hostSecret) {
		t.Fatal("records.json persisted host client_secret on disk")
	}
	snap, err := store.Read()
	if err != nil {
		t.Fatalf("store.Read: %v", err)
	}
	if len(snap.Records) != 1 || snap.Records[0].RefreshToken != "rt-rotated" || snap.Records[0].Generation != 2 {
		t.Fatalf("unexpected persisted record: %+v", snap.Records)
	}
}

func TestServiceBrokerQuarantinesDefinitiveFailure(t *testing.T) {
	dir := evalTempDir(t)
	store, err := NewServiceCustodyStore(dir)
	if err != nil {
		t.Fatalf("NewServiceCustodyStore: %v", err)
	}

	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
	}))
	defer srv.Close()

	now := time.Unix(1700000000, 0).UTC()
	_ = store.WithLock(func(file *ServiceCustodyFile) error {
		file.Records = []ServiceRecord{{
			Service:       "revoked-svc",
			Generation:    1,
			State:         "live",
			TokenEndpoint: srv.URL + "/token",
			ClientID:      "cid-1",
			RefreshToken:  "rt-bad",
			ExpiresAtMS:   now.Add(-time.Minute).UnixMilli(),
			LifetimeMS:    time.Hour.Milliseconds(),
		}}
		return nil
	})

	broker := &ServiceBroker{
		Custody: store,
		Client:  TokenClient{HTTP: srv.Client()},
		Now:     func() time.Time { return now },
	}
	if _, err := broker.EnsureFresh(context.Background(), "revoked-svc", ClientSecretSource{}); err == nil || !strings.Contains(err.Error(), "yolo auth login revoked-svc") {
		t.Fatalf("expected re-auth error, got %v", err)
	}
	if _, err := broker.EnsureFresh(context.Background(), "revoked-svc", ClientSecretSource{}); err == nil {
		t.Fatal("expected second call to fail closed")
	}
	if calls.Load() != 1 {
		t.Fatalf("expected definitive failure to quarantine after 1 call, got %d", calls.Load())
	}
}

func TestServiceCustodyDeleteRemovesOnlyMatchingRecord(t *testing.T) {
	dir := evalTempDir(t)
	store, err := NewServiceCustodyStore(dir)
	if err != nil {
		t.Fatalf("NewServiceCustodyStore: %v", err)
	}
	if err := store.WithLock(func(file *ServiceCustodyFile) error {
		file.Version = storeVersion
		file.Records = []ServiceRecord{
			{Service: "alpha", Generation: 1, State: "live", RefreshToken: "rt-a"},
			{Service: "beta", Generation: 2, State: "live", RefreshToken: "rt-b"},
		}
		return nil
	}); err != nil {
		t.Fatalf("seed: %v", err)
	}

	before, err := os.Stat(filepath.Join(dir, "records.json"))
	if err != nil {
		t.Fatalf("Stat before delete: %v", err)
	}
	removed, err := store.Delete("alpha")
	if err != nil || !removed {
		t.Fatalf("Delete(alpha) = (%v, %v), want (true, nil)", removed, err)
	}
	snap, err := store.Read()
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if len(snap.Records) != 1 || snap.Records[0].Service != "beta" || snap.Records[0].RefreshToken != "rt-b" || snap.Records[0].Generation != 2 {
		t.Fatalf("siblings not preserved: %+v", snap.Records)
	}
	info, err := os.Stat(filepath.Join(dir, "records.json"))
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if os.SameFile(before, info) {
		t.Fatal("Delete rewrote records.json in place; want an atomic write-and-rename replacement (GS-D3)")
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("records.json mode = %o, want 0600", info.Mode().Perm())
	}

	removed, err = store.Delete("alpha")
	if err != nil || removed {
		t.Fatalf("second Delete(alpha) = (%v, %v), want (false, nil)", removed, err)
	}
	if _, err := store.Delete("../bad"); err == nil {
		t.Fatal("Delete must reject an invalid service name")
	}
}
