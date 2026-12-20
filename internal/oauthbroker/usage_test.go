package oauthbroker

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/oauthterminator"
)

func usageFixture(t *testing.T, handler http.HandlerFunc) (*usageCache, string, *time.Time) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("YOLO_BROKER_STATE_DIR", dir)
	now := time.Now().UTC().Truncate(time.Second)
	body, _ := json.Marshal(map[string]any{"claudeAiOauth": map[string]any{
		"accessToken": "usage-access", "refreshToken": "usage-refresh", "expiresAt": now.Add(24 * time.Hour).UnixMilli(), "scopes": []string{"user:inference"},
	}})
	creds := filepath.Join(dir, "creds.json")
	if err := os.WriteFile(creds, body, 0o600); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	old := usageURL
	usageURL = srv.URL
	t.Cleanup(func() { usageURL = old })
	cache := newUsageCache(dir)
	cache.now = func() time.Time { return now }
	cache.jitter = func(time.Duration) time.Duration { return 0 }
	return cache, creds, &now
}

func usageStatus(t *testing.T, response *jsonx.OrderedMap, want int) []byte {
	t.Helper()
	status, _ := response.Get("status")
	got, _ := asInt64(status)
	if got != int64(want) {
		t.Fatalf("response = %v, want status %d", response, want)
	}
	encoded, _ := stringField(response, "body_b64")
	body, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func TestUsageCacheTTLAndHeaders(t *testing.T) {
	var calls atomic.Int32
	body := `{"five_hour":{"utilization":12,"resets_at":null}}`
	c, creds, now := usageFixture(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != "GET" || r.Header.Get("Authorization") != "Bearer usage-access" || r.Header.Get("User-Agent") != userAgent || r.Header.Get("Accept-Encoding") != "identity" || r.Header.Get("anthropic-beta") != OAuthBetaHeader {
			t.Errorf("unexpected upstream request: %s %v", r.Method, r.Header)
		}
		fmt.Fprint(w, body)
	})
	for range 2 {
		if got := string(usageStatus(t, c.get(creds), 200)); got != body {
			t.Fatalf("body = %s", got)
		}
	}
	*now = now.Add(c.ttl - time.Second)
	usageStatus(t, c.get(creds), 200)
	if calls.Load() != 1 {
		t.Fatalf("cache miss: %d calls", calls.Load())
	}
	*now = now.Add(time.Second)
	usageStatus(t, c.get(creds), 200)
	if calls.Load() != 2 {
		t.Fatalf("TTL did not expire: %d calls", calls.Load())
	}
	for _, name := range []string{"usage.lock", "usage-cache.json"} {
		st, err := os.Stat(filepath.Join(c.dir, name))
		if err != nil || st.Mode().Perm() != 0o600 {
			t.Fatalf("private cache mode: %v %v", st, err)
		}
	}
}

func TestUsageSingleFlightAcrossIndependentCaches(t *testing.T) {
	var calls atomic.Int32
	entered, release := make(chan struct{}), make(chan struct{})
	c, creds, _ := usageFixture(t, func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) == 1 {
			close(entered)
		}
		<-release
		fmt.Fprint(w, `{"five_hour":{"utilization":7}}`)
	})
	const clients = 16
	results := make(chan *jsonx.OrderedMap, clients)
	var ready sync.WaitGroup
	ready.Add(clients)
	start := make(chan struct{})
	for range clients {
		// Separate handler caches sharing a directory exercise flock, not only mu.
		other := newUsageCache(c.dir)
		go func() { ready.Done(); <-start; results <- other.get(creds) }()
	}
	ready.Wait()
	close(start)
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("no upstream request")
	}
	close(release)
	for range clients {
		select {
		case res := <-results:
			usageStatus(t, res, 200)
		case <-time.After(10 * time.Second):
			t.Fatal("single-flight hung")
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("got %d calls, want 1", calls.Load())
	}
}

func TestUsageRetryAfterAndExponentialBackoff(t *testing.T) {
	var calls atomic.Int32
	retry := "120"
	c, creds, now := usageFixture(t, func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.Header().Set("Retry-After", retry)
		w.WriteHeader(429)
		fmt.Fprint(w, `{"error":"rate_limit"}`)
	})
	for i, want := range []time.Duration{2 * time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute, 15 * time.Minute, 15 * time.Minute} {
		res := c.get(creds)
		usageStatus(t, res, 429)
		if got := c.state.BackoffUntil.Sub(*now); got != want {
			t.Fatalf("attempt %d delay=%v want %v", i, got, want)
		}
		headers, _ := res.Get("headers")
		value, _ := headers.(*jsonx.OrderedMap).Get("Retry-After")
		if value != fmt.Sprint(int(want/time.Second)) {
			t.Fatalf("retry metadata = %v", value)
		}
		other := newUsageCache(c.dir)
		other.now = c.now
		usageStatus(t, other.get(creds), 429)
		if calls.Load() != int32(i+1) {
			t.Fatal("upstream called during backoff")
		}
		*now = c.state.BackoffUntil
		retry = ""
	}
	for _, tc := range []struct {
		header string
		want   time.Duration
	}{
		{"90", 90 * time.Second}, {now.Add(5 * time.Minute).Format(http.TimeFormat), 5 * time.Minute}, {"garbage", 0}, {"-1", 0}, {now.Add(-time.Minute).Format(http.TimeFormat), 0},
	} {
		if got := usageRetryAfter(tc.header, *now); got != tc.want {
			t.Errorf("Retry-After %q=%v want %v", tc.header, got, tc.want)
		}
	}
}

func TestUsageStaleWhile429AndResetWindows(t *testing.T) {
	var calls atomic.Int32
	var body string
	c, creds, now := usageFixture(t, func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) > 1 {
			w.Header().Set("Retry-After", "600")
			w.WriteHeader(429)
			fmt.Fprint(w, `{"error":"limited"}`)
			return
		}
		fmt.Fprint(w, body)
	})
	body = fmt.Sprintf(`{"five_hour":{"resets_at":%q},"seven_day":{"resets_at":%q},"seven_day_sonnet":{"resets_at":null}}`, now.Add(5*time.Minute).Format(time.RFC3339), now.Add(24*time.Hour).Format(time.RFC3339))
	usageStatus(t, c.get(creds), 200)
	*now = now.Add(3 * time.Minute)
	if got := string(usageStatus(t, c.get(creds), 200)); got != body {
		t.Fatalf("stale body=%s", got)
	}
	*now = now.Add(time.Minute)
	usageStatus(t, c.get(creds), 200)
	*now = now.Add(time.Minute) // reset equality must invalidate, including during backoff
	usageStatus(t, c.get(creds), 429)
	if calls.Load() != 2 {
		t.Fatalf("upstream hammered during backoff: %d", calls.Load())
	}
	if usageWindowsValid([]byte(`{"new_window":{"resets_at":"bad"}}`), *now) {
		t.Fatal("malformed reset accepted")
	}
}

func TestUsageBuildHandlerEndpointRoundTrip(t *testing.T) {
	var calls atomic.Int32
	c, creds, _ := usageFixture(t, func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		fmt.Fprint(w, `{"five_hour":{"utilization":42}}`)
	})
	endpoint := serveBroker(t, creds) // real BuildHandler + ServeEndpoint
	request := jsonx.NewOrderedMap()
	request.Set("action", "usage")
	for range 2 {
		res, err := oauthterminator.AskHostBroker(endpoint, request)
		if err != nil {
			t.Fatal(err)
		}
		usageStatus(t, res, 200)
	}
	// A second independent BuildHandler reads the same host-wide snapshot.
	endpoint2 := serveBroker(t, creds)
	res, err := oauthterminator.AskHostBroker(endpoint2, request)
	if err != nil {
		t.Fatal(err)
	}
	usageStatus(t, res, 200)
	if calls.Load() != 1 {
		t.Fatalf("two handlers made %d upstream requests", calls.Load())
	}
	if err := os.Remove(creds); err != nil {
		t.Fatal(err)
	}
	res, err = oauthterminator.AskHostBroker(endpoint, request)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := res.Get("error"); !ok {
		t.Fatal("usage served without valid credentials")
	}
	_ = c
}

func TestRunHostUsageCleansUpTemporaryHome(t *testing.T) {
	dir := t.TempDir()
	cmd := exec.Command(os.Args[0], "-test.run=^TestRunHostUsageCachesPollsAndEmitsStructured429WithoutTokens$")
	cmd.Env = append(os.Environ(), "TMPDIR="+dir)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("host usage test: %v\n%s", err, out)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		t.Errorf("host usage test left %q in TMPDIR", entry.Name())
	}
}

func TestRunHostUsageCachesPollsAndEmitsStructured429WithoutTokens(t *testing.T) {
	var calls atomic.Int32
	var status atomic.Int32
	status.Store(http.StatusOK)
	c, creds, _ := usageFixture(t, func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		if status.Load() == http.StatusTooManyRequests {
			w.Header().Set("Retry-After", "90")
			w.WriteHeader(http.StatusTooManyRequests)
			fmt.Fprint(w, `{"error":"rate_limited"}`)
			return
		}
		fmt.Fprint(w, `{"five_hour":{"utilization":31}}`)
	})
	t.Setenv("HOME", t.TempDir())
	// Ensure LegacyCredsPath points at our fixture creds by copying it there if needed.
	legacy := LegacyCredsPath()
	if legacy != creds {
		raw, err := os.ReadFile(creds)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(legacy), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(legacy, raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	// Refused inside a jail.
	var out, errOut bytes.Buffer
	if rc := runHostUsageWithCache(nil, true, c, &out, &errOut); rc != 2 {
		t.Fatalf("in-jail rc = %d, want 2 (%s)", rc, errOut.String())
	}
	if !strings.Contains(errOut.String(), "yolo internal claude-usage") {
		t.Fatalf("in-jail refusal missing next step: %s", errOut.String())
	}

	// First host call fetches upstream; second call hits shared cache (1 upstream call total).
	for i := range 2 {
		out.Reset()
		errOut.Reset()
		if rc := runHostUsageWithCache(nil, false, c, &out, &errOut); rc != 0 {
			t.Fatalf("call %d rc = %d, stderr=%s", i, rc, errOut.String())
		}
		if strings.TrimSpace(out.String()) != `{"five_hour":{"utilization":31}}` {
			t.Fatalf("call %d stdout = %q", i, out.String())
		}
		if strings.Contains(out.String()+errOut.String(), "tok-") {
			t.Fatalf("call %d leaked OAuth token", i)
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("expected 1 upstream call across 2 host usage invocations, got %d", calls.Load())
	}

	// Clear cache and return 429: stdout emits structured cooldown metadata without tokens.
	if err := os.Remove(filepath.Join(c.dir, "usage-cache.json")); err != nil {
		t.Fatal(err)
	}
	status.Store(http.StatusTooManyRequests)
	out.Reset()
	errOut.Reset()
	if rc := runHostUsageWithCache(nil, false, c, &out, &errOut); rc != 1 {
		t.Fatalf("429 rc = %d, want 1", rc)
	}
	var cooldown struct {
		Error             string `json:"error"`
		Status            int    `json:"status"`
		RetryAfterSeconds int64  `json:"retry_after_seconds"`
		BackoffUntil      string `json:"backoff_until"`
	}
	if err := json.Unmarshal(out.Bytes(), &cooldown); err != nil {
		t.Fatalf("429 stdout not valid JSON (%q): %v", out.String(), err)
	}
	if cooldown.Error != "rate_limited" || cooldown.Status != 429 || cooldown.RetryAfterSeconds < 89 || cooldown.BackoffUntil == "" {
		t.Fatalf("unexpected 429 cooldown payload: %+v", cooldown)
	}
	if strings.Contains(out.String()+errOut.String(), "tok-") {
		t.Fatalf("429 output leaked OAuth token")
	}
}
