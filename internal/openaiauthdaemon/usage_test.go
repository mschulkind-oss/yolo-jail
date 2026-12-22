package openaiauthdaemon

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/hostservice"
	"github.com/mschulkind-oss/yolo-jail/internal/openaiauth"
	"github.com/mschulkind-oss/yolo-jail/internal/openauthclient"
	"github.com/mschulkind-oss/yolo-jail/internal/svcendpoint"
	"github.com/mschulkind-oss/yolo-jail/internal/testtmp"
)

type stubRefresher struct {
	tokens openaiauth.Tokens
	err    error
	calls  atomic.Int32
}

func (s *stubRefresher) Refresh(_ context.Context, _ string) (openaiauth.Tokens, error) {
	s.calls.Add(1)
	if s.err != nil {
		return openaiauth.Tokens{}, s.err
	}
	return s.tokens, nil
}

func usageBrokerFixture(t *testing.T, handler http.HandlerFunc) (*usageCache, openaiauth.Broker, *stubRefresher, *time.Time) {
	t.Helper()
	dir := t.TempDir()
	now := time.Date(2026, 12, 22, 18, 0, 0, 0, time.UTC)
	refresher := &stubRefresher{
		tokens: openaiauth.Tokens{
			AccessToken:  "refreshed-access",
			IDToken:      "refreshed-id",
			RefreshToken: "refreshed-refresh",
			ExpiresAt:    now.Add(24 * time.Hour),
			AccountID:    "acct_test",
		},
	}
	broker := openaiauth.Broker{
		StatePath: filepath.Join(dir, "credentials.json"),
		LockPath:  filepath.Join(dir, "refresh.lock"),
		Refresher: refresher,
		Now:       func() time.Time { return now },
	}
	if _, err := broker.Replace(openaiauth.Tokens{
		AccessToken:  "usage-access",
		IDToken:      "usage-id",
		RefreshToken: "usage-refresh",
		ExpiresAt:    now.Add(24 * time.Hour),
		AccountID:    "acct_test",
	}); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	oldURL := usageURL
	usageURL = srv.URL
	t.Cleanup(func() { usageURL = oldURL })

	cache := newUsageCache(dir)
	cache.now = func() time.Time { return now }
	return cache, broker, refresher, &now
}

func assertUsageEnvelope(t *testing.T, res map[string]any, wantStatus int) []byte {
	t.Helper()
	wire, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	var env struct {
		Status  int               `json:"status"`
		Headers map[string]string `json:"headers"`
		Body    string            `json:"body_b64"`
	}
	if err := json.Unmarshal(wire, &env); err != nil {
		t.Fatalf("unmarshal %s: %v", wire, err)
	}
	if env.Status != wantStatus {
		t.Fatalf("status = %d, want %d (wire=%s)", env.Status, wantStatus, wire)
	}
	body, err := base64.StdEncoding.DecodeString(env.Body)
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func TestUsageCacheHitHeadersAndResetInvalidation(t *testing.T) {
	var calls atomic.Int32
	resetAt := time.Date(2026, 12, 22, 18, 2, 0, 0, time.UTC).Unix()
	payload := `{"plan_type":"pro","rate_limit":{"primary_window":{"used_percent":42,"reset_at":` +
		strconvInt64(resetAt) + `}}}`

	cache, broker, _, now := usageBrokerFixture(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != http.MethodGet ||
			r.Header.Get("Authorization") != "Bearer usage-access" ||
			r.Header.Get("ChatGPT-Account-Id") != "acct_test" ||
			r.Header.Get("Accept-Encoding") != "identity" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(payload))
	})

	got1 := string(assertUsageEnvelope(t, cache.get(context.Background(), broker, "j1"), http.StatusOK))
	if got1 != payload {
		t.Fatalf("got %q, want %q", got1, payload)
	}
	// Second call within TTL and before reset_at hits cache.
	*now = now.Add(1 * time.Minute)
	got2 := string(assertUsageEnvelope(t, cache.get(context.Background(), broker, "j2"), http.StatusOK))
	if got2 != payload || calls.Load() != 1 {
		t.Fatalf("expected cache hit (calls=%d), got %q", calls.Load(), got2)
	}
	// Advancing past reset_at invalidates cache even within TTL.
	*now = time.Unix(resetAt, 0).UTC()
	assertUsageEnvelope(t, cache.get(context.Background(), broker, "j3"), http.StatusOK)
	if calls.Load() != 2 {
		t.Fatalf("expected upstream refetch after reset_at, calls=%d", calls.Load())
	}
	for _, name := range []string{"usage.lock", "usage-cache.json"} {
		if _, err := os.Stat(filepath.Join(cache.dir, name)); err != nil {
			t.Errorf("expected %s: %v", name, err)
		}
	}
	rawCache, _ := os.ReadFile(filepath.Join(cache.dir, "usage-cache.json"))
	if strings.Contains(string(rawCache), "usage-access") || strings.Contains(string(rawCache), "usage-refresh") {
		t.Fatal("usage-cache.json must never store tokens")
	}
}

func TestUsage401RetriesAfterBrokerRefresh(t *testing.T) {
	var calls atomic.Int32
	cache, broker, refresher, _ := usageBrokerFixture(t, func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		if n == 1 {
			if r.Header.Get("Authorization") != "Bearer usage-access" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.Header.Get("Authorization") != "Bearer refreshed-access" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		_, _ = w.Write([]byte(`{"plan_type":"plus"}`))
	})

	body := string(assertUsageEnvelope(t, cache.get(context.Background(), broker, "j1"), http.StatusOK))
	if body != `{"plan_type":"plus"}` {
		t.Fatalf("body = %q", body)
	}
	if calls.Load() != 2 || refresher.calls.Load() != 1 {
		t.Fatalf("calls=%d refresher=%d, want 2 and 1", calls.Load(), refresher.calls.Load())
	}
}

func TestUsage429BackoffAndCachedWindowServing(t *testing.T) {
	var calls atomic.Int32
	cache, broker, _, now := usageBrokerFixture(t, func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.Header().Set("Retry-After", "90")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":"rate_limited"}`))
	})

	assertUsageEnvelope(t, cache.get(context.Background(), broker, "j1"), http.StatusTooManyRequests)
	// Second call during backoff must not hit upstream.
	*now = now.Add(30 * time.Second)
	res := cache.get(context.Background(), broker, "j2")
	assertUsageEnvelope(t, res, http.StatusTooManyRequests)
	if calls.Load() != 1 {
		t.Fatalf("expected 1 upstream call during 429 backoff, got %d", calls.Load())
	}
}

func serveUsageEndpoint(t *testing.T, handler hostservice.Handler) string {
	t.Helper()
	dir, err := os.MkdirTemp(testtmp.ShortDir(), "usage-*")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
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

func TestBuildHandlerAndAccessHandlerUsage(t *testing.T) {
	cache, broker, _, _ := usageBrokerFixture(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	cfg := HandlerConfig{Broker: broker, UsageDir: cache.dir}

	// Jail handler allows "usage".
	ep1 := serveUsageEndpoint(t, BuildHandler(cfg))
	var stderr bytes.Buffer
	raw, err := openauthclient.Request(ep1, map[string]any{"action": "usage"}, &stderr)
	if err != nil {
		t.Fatalf("BuildHandler usage err=%v stderr=%s", err, stderr.String())
	}
	var env struct {
		Status int `json:"status"`
	}
	if err := json.Unmarshal(raw, &env); err != nil || env.Status != http.StatusOK {
		t.Fatalf("BuildHandler usage env=%+v err=%v raw=%s", env, err, string(raw))
	}

	// Access-only handler refuses "usage".
	ep2 := serveUsageEndpoint(t, BuildAccessHandler(cfg))
	stderr.Reset()
	_, err = openauthclient.Request(ep2, map[string]any{"action": "usage"}, &stderr)
	if err == nil || !strings.Contains(stderr.String(), "refuses this operation") {
		t.Fatalf("BuildAccessHandler expected refusal, got err=%v stderr=%s", err, stderr.String())
	}
}

func TestRunHostUsage(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if rc := runHostUsageWithCache([]string{"--help"}, false, nil, openaiauth.Broker{}, &stdout, &stderr); rc != 0 || !strings.Contains(stdout.String(), "yolo openai-auth usage") {
		t.Fatalf("help rc=%d stdout=%q", rc, stdout.String())
	}
	stdout.Reset()
	stderr.Reset()
	if rc := runHostUsageWithCache(nil, true, nil, openaiauth.Broker{}, &stdout, &stderr); rc != 2 || !strings.Contains(stderr.String(), "yolo internal codex-usage") {
		t.Fatalf("inJail rc=%d stderr=%q", rc, stderr.String())
	}

	cache, broker, _, _ := usageBrokerFixture(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"plan_type":"pro"}`))
	})
	stdout.Reset()
	stderr.Reset()
	if rc := runHostUsageWithCache(nil, false, cache, broker, &stdout, &stderr); rc != 0 || stdout.String() != `{"plan_type":"pro"}` {
		t.Fatalf("ok rc=%d stdout=%q stderr=%q", rc, stdout.String(), stderr.String())
	}

	cache429, broker429, _, _ := usageBrokerFixture(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "75")
		w.WriteHeader(http.StatusTooManyRequests)
	})
	stdout.Reset()
	stderr.Reset()
	if rc := runHostUsageWithCache(nil, false, cache429, broker429, &stdout, &stderr); rc != 1 || !strings.Contains(stdout.String(), `"error":"rate_limited"`) {
		t.Fatalf("429 rc=%d stdout=%q stderr=%q", rc, stdout.String(), stderr.String())
	}
}

func strconvInt64(v int64) string {
	b, _ := json.Marshal(v)
	return string(b)
}
