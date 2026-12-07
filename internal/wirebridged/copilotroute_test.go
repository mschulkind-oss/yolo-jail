package wirebridged

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/copilotauth"
	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/launchservice"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/svcendpoint"
	"github.com/mschulkind-oss/yolo-jail/internal/testtmp"
)

const testWireBridgeToken = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func shortSocketDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp(testtmp.ShortDir(), "cwb-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func testCopilotCache(t *testing.T, upstreamURL string, nowFn func() time.Time) (*copilotTokenCache, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	cache := newCopilotTokenCache(func(_ context.Context, req copilotauth.TokenRequest) (copilotauth.TokenResult, error) {
		n := uint64(calls.Add(1))
		return copilotauth.TokenResult{
			CopilotToken: "copilot-tok-" + string(rune('0'+n)),
			ExpiresAt:    nowFn().Add(30 * time.Minute).Unix(),
			APIBaseURL:   upstreamURL,
			Generation:   n,
		}, nil
	})
	cache.now = nowFn
	return cache, &calls
}

func TestCopilotRouteCallerTokenAuth(t *testing.T) {
	var upstreamHits atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamHits.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer upstream.Close()

	now := time.Unix(1700000000, 0)
	cache, _ := testCopilotCache(t, upstream.URL, func() time.Time { return now })
	h := requireOpenAICaller(testWireBridgeToken, "the via address",
		combineViaHandlers(nil, newCopilotHandlerWithCache(cache)))
	srv := httptest.NewServer(h)
	defer srv.Close()

	for _, tc := range []struct {
		name   string
		header string
		value  string
		want   int
	}{
		{name: "missing", want: http.StatusUnauthorized},
		{name: "wrong bearer", header: "Authorization", value: "Bearer wrong-token", want: http.StatusUnauthorized},
		{name: "wrong x-api-key", header: "x-api-key", value: "wrong-token", want: http.StatusUnauthorized},
		{name: "valid bearer", header: "Authorization", value: "Bearer " + testWireBridgeToken, want: http.StatusOK},
		{name: "valid x-api-key", header: "x-api-key", value: testWireBridgeToken, want: http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req, err := http.NewRequest(http.MethodPost, srv.URL+CopilotRoutePrefix+"/chat/completions", strings.NewReader(`{}`))
			if err != nil {
				t.Fatal(err)
			}
			if tc.header != "" {
				req.Header.Set(tc.header, tc.value)
			}
			resp, err := srv.Client().Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != tc.want {
				t.Fatalf("status = %d, want %d", resp.StatusCode, tc.want)
			}
			if tc.want == http.StatusUnauthorized {
				if got := resp.Header.Get("WWW-Authenticate"); got != `Bearer realm="wire-bridge"` {
					t.Errorf("WWW-Authenticate = %q, want Bearer realm=\"wire-bridge\"", got)
				}
			}
		})
	}
	if got := upstreamHits.Load(); got != 2 {
		t.Errorf("upstreamHits = %d, want 2 (only authenticated requests)", got)
	}
}

func TestCopilotRouteAllowlistAndTraversal(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"path":"` + r.URL.Path + `"}`))
	}))
	defer upstream.Close()

	now := time.Unix(1700000000, 0)
	cache, _ := testCopilotCache(t, upstream.URL, func() time.Time { return now })
	h := newCopilotHandlerWithCache(cache)
	srv := httptest.NewServer(h)
	defer srv.Close()

	allowed := []struct {
		method string
		path   string
	}{
		{http.MethodPost, "/chat/completions"},
		{http.MethodPost, "/responses"},
		{http.MethodPost, "/v1/messages"},
		{http.MethodPost, "/v1/decisions"},
		{http.MethodPost, "/v1/systemone"},
		{http.MethodGet, "/models"},
		{http.MethodPost, "/models/gpt-4o/policy"},
	}
	for _, tc := range allowed {
		req, _ := http.NewRequest(tc.method, srv.URL+CopilotRoutePrefix+tc.path, strings.NewReader(`{}`))
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Errorf("%s %s: status = %d, want 200", tc.method, tc.path, resp.StatusCode)
		}
	}

	disallowed := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/chat/completions"},
		{http.MethodPost, "/models"},
		{http.MethodGet, "/models/gpt-4o/policy"},
		{http.MethodPost, "/models/a/b/policy"},
		{http.MethodPost, "/models//policy"},
		{http.MethodPost, "/embeddings"},
		{http.MethodPost, "/copilot_internal/v2/token"},
		{http.MethodPost, "/chat/completions/"},
		{http.MethodGet, "/"},
	}
	for _, tc := range disallowed {
		req, _ := http.NewRequest(tc.method, srv.URL+CopilotRoutePrefix+tc.path, nil)
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		want := http.StatusNotFound
		if tc.path == "/models//policy" {
			// Empty segment is caught by path-segment hygiene (400).
			want = http.StatusBadRequest
		}
		if resp.StatusCode != want {
			t.Errorf("%s %s: status = %d, want %d", tc.method, tc.path, resp.StatusCode, want)
		}
	}

	traversal := []string{
		"/../chat/completions",
		"/./chat/completions",
		"//chat/completions",
		"/%2e%2e/chat/completions",
		"/chat%3F/completions",
		"/chat%23/completions",
		`/models/..\policy`,
	}
	for _, p := range traversal {
		// Send raw request path without net/http client cleaning it.
		req, _ := http.NewRequest(http.MethodPost, srv.URL, nil)
		req.URL.Opaque = CopilotRoutePrefix + p
		// Use raw HTTP over TCP so Go's client doesn't normalize '..' before sending.
		conn, err := net.Dial("tcp", strings.TrimPrefix(srv.URL, "http://"))
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.WriteString(conn, "POST "+CopilotRoutePrefix+p+" HTTP/1.1\r\nHost: localhost\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
		resp, err := http.ReadResponse(bufio.NewReader(conn), req)
		_ = conn.Close()
		if err != nil {
			t.Fatalf("path %s: %v", p, err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Errorf("traversal %s: status = %d, want 400", p, resp.StatusCode)
		}
	}
}

func TestCopilotRouteHeaderStripAndInject(t *testing.T) {
	var gotHeaders http.Header
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHeaders = r.Header.Clone()
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()

	now := time.Unix(1700000000, 0)
	cache := newCopilotTokenCache(func(_ context.Context, _ copilotauth.TokenRequest) (copilotauth.TokenResult, error) {
		return copilotauth.TokenResult{
			CopilotToken: "tid=minted-copilot-secret",
			ExpiresAt:    now.Add(30 * time.Minute).Unix(),
			APIBaseURL:   upstream.URL,
			Generation:   1,
		}, nil
	})
	cache.now = func() time.Time { return now }

	h := requireOpenAICaller(testWireBridgeToken, "the via address", newCopilotHandlerWithCache(cache))
	srv := httptest.NewServer(h)
	defer srv.Close()

	req, _ := http.NewRequest(http.MethodPost, srv.URL+CopilotRoutePrefix+"/v1/messages", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer "+testWireBridgeToken)
	req.Header.Set("x-api-key", testWireBridgeToken)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("anthropic-version", "2023-06-01")
	req.Header.Set("anthropic-beta", "interleaved-thinking-2025-05-14")
	req.Header.Set("X-GitHub-Api-Version", "2025-05-01")
	req.Header.Set("Copilot-Vision-Request", "true")
	req.Header.Set("X-Initiator", "user")
	req.Header.Set("Openai-Intent", "conversation-panel")
	req.Header.Set("Cookie", "secret=dropme")
	req.Header.Set("User-Agent", "caller-ua-should-be-overridden")

	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}

	if got := gotHeaders.Get("Authorization"); got != "Bearer tid=minted-copilot-secret" {
		t.Errorf("Authorization = %q, want Bearer tid=minted-copilot-secret", got)
	}
	if got := gotHeaders.Get("x-api-key"); got != "" {
		t.Errorf("x-api-key = %q, want stripped", got)
	}
	if got := gotHeaders.Get("Cookie"); got != "" {
		t.Errorf("Cookie = %q, want stripped", got)
	}
	for k, want := range copilotauth.CopilotHeaders {
		if got := gotHeaders.Get(k); got != want {
			t.Errorf("header %s = %q, want %q", k, got, want)
		}
	}
	for k, want := range map[string]string{
		"Content-Type":           "application/json",
		"Accept":                 "text/event-stream",
		"anthropic-version":      "2023-06-01",
		"anthropic-beta":         "interleaved-thinking-2025-05-14",
		"X-GitHub-Api-Version":   "2025-05-01",
		"Copilot-Vision-Request": "true",
		"X-Initiator":            "user",
		"Openai-Intent":          "conversation-panel",
	} {
		if got := gotHeaders.Get(k); got != want {
			t.Errorf("operational header %s = %q, want %q", k, got, want)
		}
	}
}

func TestCopilotRouteSingleflightAndProactiveRefresh(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(r.Header.Get("Authorization")))
	}))
	defer upstream.Close()

	var mu sync.Mutex
	now := time.Unix(1700000000, 0)
	nowFn := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}
	setNow := func(ts time.Time) {
		mu.Lock()
		now = ts
		mu.Unlock()
	}

	var brokerCalls atomic.Int32
	fetchStarted := make(chan struct{}, 1)
	releaseFetch := make(chan struct{})
	cache := newCopilotTokenCache(func(_ context.Context, _ copilotauth.TokenRequest) (copilotauth.TokenResult, error) {
		n := brokerCalls.Add(1)
		if n == 1 {
			select {
			case fetchStarted <- struct{}{}:
			default:
			}
			<-releaseFetch
		}
		return copilotauth.TokenResult{
			CopilotToken: "tok-" + string(rune('0'+n)),
			ExpiresAt:    nowFn().Add(30 * time.Minute).Unix(),
			APIBaseURL:   upstream.URL,
			Generation:   uint64(n),
		}, nil
	})
	cache.now = nowFn

	srv := httptest.NewServer(newCopilotHandlerWithCache(cache))
	defer srv.Close()

	const workers = 6
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp, err := srv.Client().Post(srv.URL+CopilotRoutePrefix+"/chat/completions", "application/json", strings.NewReader(`{}`))
			if err != nil {
				errs <- err
				return
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				errs <- errors.New("unexpected status")
			}
		}()
	}
	<-fetchStarted
	close(releaseFetch)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	if got := brokerCalls.Load(); got != 1 {
		t.Fatalf("concurrent cold fetch brokerCalls = %d, want 1 (singleflight)", got)
	}

	// 24m later (6m remaining > 5m margin): still cached.
	setNow(now.Add(24 * time.Minute))
	resp, err := srv.Client().Post(srv.URL+CopilotRoutePrefix+"/chat/completions", "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if got := brokerCalls.Load(); got != 1 {
		t.Fatalf("within margin brokerCalls = %d, want 1", got)
	}

	// 25m01s later (< 5m remaining): proactive refresh triggers.
	setNow(now.Add(25*time.Minute + time.Second))
	resp, err = srv.Client().Post(srv.URL+CopilotRoutePrefix+"/chat/completions", "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if got := brokerCalls.Load(); got != 2 {
		t.Fatalf("after proactive margin brokerCalls = %d, want 2", got)
	}
	if string(body) != "Bearer tok-2" {
		t.Errorf("body = %q, want Bearer tok-2", string(body))
	}
}

func TestCopilotRouteSingle401RetryAndPassthroughErrors(t *testing.T) {
	var upstreamBodies []string
	var upstreamAuths []string
	var upstreamMode atomic.Int32 // 0: 401 on tok-1 then 200 on tok-2; 1: always 401; 2: 429 passthrough

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		upstreamBodies = append(upstreamBodies, string(b))
		upstreamAuths = append(upstreamAuths, r.Header.Get("Authorization"))
		switch upstreamMode.Load() {
		case 0:
			if r.Header.Get("Authorization") == "Bearer tok-1" {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":"stale"}`))
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ok":true}`))
		case 1:
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"still_unauthorized_passthrough"}`))
		case 2:
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Retry-After", "42")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":{"message":"rate limited upstream"}}`))
		}
	}))
	defer upstream.Close()

	var brokerReqs []copilotauth.TokenRequest
	var gen atomic.Uint64
	now := time.Unix(1700000000, 0)
	cache := newCopilotTokenCache(func(_ context.Context, req copilotauth.TokenRequest) (copilotauth.TokenResult, error) {
		brokerReqs = append(brokerReqs, req)
		g := gen.Add(1)
		return copilotauth.TokenResult{
			CopilotToken: "tok-" + string(rune('0'+g)),
			ExpiresAt:    now.Add(30 * time.Minute).Unix(),
			APIBaseURL:   upstream.URL,
			Generation:   g,
		}, nil
	})
	cache.now = func() time.Time { return now }

	srv := httptest.NewServer(newCopilotHandlerWithCache(cache))
	defer srv.Close()

	// Case 0: 401 -> force_refresh with stale_generation=1 -> retry succeeds.
	resp, err := srv.Client().Post(srv.URL+CopilotRoutePrefix+"/chat/completions", "application/json", strings.NewReader(`{"msg":"hi"}`))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != `{"ok":true}` {
		t.Fatalf("retry status=%d body=%s", resp.StatusCode, body)
	}
	if len(brokerReqs) != 2 || !brokerReqs[1].ForceRefresh || brokerReqs[1].StaleGeneration != 1 {
		t.Fatalf("brokerReqs = %+v, want second req ForceRefresh=true StaleGeneration=1", brokerReqs)
	}
	if len(upstreamBodies) != 2 || upstreamBodies[0] != `{"msg":"hi"}` || upstreamBodies[1] != `{"msg":"hi"}` {
		t.Fatalf("upstreamBodies = %v, want body replayed", upstreamBodies)
	}

	// Case 1: Always 401 -> at most 1 retry, second 401 body passed through unchanged.
	upstreamMode.Store(1)
	upstreamBodies = nil
	brokerReqs = nil
	resp, err = srv.Client().Post(srv.URL+CopilotRoutePrefix+"/responses", "application/json", strings.NewReader(`{"msg":"two"}`))
	if err != nil {
		t.Fatal(err)
	}
	body, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized || string(body) != `{"error":"still_unauthorized_passthrough"}` {
		t.Fatalf("double 401 status=%d body=%s", resp.StatusCode, body)
	}
	if len(upstreamBodies) != 2 {
		t.Fatalf("upstream attempts = %d, want 2 (1 initial + 1 retry)", len(upstreamBodies))
	}
	if len(brokerReqs) != 1 || !brokerReqs[0].ForceRefresh || brokerReqs[0].StaleGeneration != 2 {
		t.Fatalf("brokerReqs = %+v, want single ForceRefresh=true StaleGeneration=2", brokerReqs)
	}

	// Case 2: Upstream 429 passed through unchanged with headers.
	upstreamMode.Store(2)
	resp, err = srv.Client().Post(srv.URL+CopilotRoutePrefix+"/v1/messages", "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	body, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusTooManyRequests ||
		resp.Header.Get("Retry-After") != "42" ||
		string(body) != `{"error":{"message":"rate limited upstream"}}` {
		t.Fatalf("429 passthrough status=%d retry-after=%q body=%s", resp.StatusCode, resp.Header.Get("Retry-After"), body)
	}
}

func TestCopilotRouteSSEStreamingAndDisconnectCancellation(t *testing.T) {
	firstChunkSent := make(chan struct{})
	upstreamCtxCanceled := make(chan struct{})
	releaseSecondChunk := make(chan struct{})

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		flusher, _ := w.(http.Flusher)
		_, _ = w.Write([]byte("data: chunk1\n\n"))
		if flusher != nil {
			flusher.Flush()
		}
		close(firstChunkSent)
		select {
		case <-r.Context().Done():
			close(upstreamCtxCanceled)
		case <-releaseSecondChunk:
			_, _ = w.Write([]byte("data: chunk2\n\n"))
		}
	}))
	defer upstream.Close()
	defer close(releaseSecondChunk)

	now := time.Unix(1700000000, 0)
	cache, _ := testCopilotCache(t, upstream.URL, func() time.Time { return now })
	srv := httptest.NewServer(newCopilotHandlerWithCache(cache))
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL+CopilotRoutePrefix+"/chat/completions", strings.NewReader(`{"stream":true}`))
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	<-firstChunkSent
	line, err := bufio.NewReader(resp.Body).ReadString('\n')
	if err != nil || line != "data: chunk1\n" {
		t.Fatalf("first SSE line = %q, err=%v", line, err)
	}

	// Cancel client context; upstream must observe cancellation promptly.
	cancel()
	select {
	case <-upstreamCtxCanceled:
	case <-time.After(5 * time.Second):
		t.Fatal("upstream context was not canceled after client disconnect")
	}
}

func TestCopilotRouteLoginRequiredErrorFormatting(t *testing.T) {
	dir := shortSocketDir(t)
	sock := filepath.Join(dir, "broker.sock")
	broker := copilotauth.Broker{
		StatePath: filepath.Join(t.TempDir(), "missing.json"),
		LockPath:  filepath.Join(t.TempDir(), "refresh.lock"),
		Exchanger: copilotauth.Upstream{},
	}
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	brokerSrv := &http.Server{Handler: copilotauth.NewHandler(broker)}
	go func() { _ = brokerSrv.Serve(ln) }()
	defer brokerSrv.Close()

	h := newCopilotHandlerUnix(sock)
	srv := httptest.NewServer(h)
	defer srv.Close()

	resp, err := srv.Client().Post(srv.URL+CopilotRoutePrefix+"/chat/completions", "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401; body=%s", resp.StatusCode, body)
	}
	if !strings.Contains(string(body), "yolo copilot-auth login") ||
		!strings.Contains(string(body), "yolo copilot-auth import") ||
		!strings.Contains(string(body), "login_required") {
		t.Fatalf("body = %s, want login_required naming login and import", body)
	}
}

func TestCopilotRouteLoopbackTLSAndHostSocketTransports(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(r.Header.Get("Authorization")))
	}))
	defer upstream.Close()

	stateDir := t.TempDir()
	statePath := filepath.Join(stateDir, copilotauth.StateFileName)
	b := copilotauth.Broker{
		StatePath: statePath,
		LockPath:  filepath.Join(stateDir, copilotauth.LockFileName),
		Exchanger: copilotauth.Upstream{},
	}
	stateJSON, err := json.Marshal(copilotauth.State{
		Version:          copilotauth.StateVersion,
		GitHubToken:      "ghu_test",
		CopilotToken:     "tid=real-broker-tok",
		CopilotExpiresAt: time.Now().Add(30 * time.Minute).Unix(),
		APIBaseURL:       upstream.URL,
		Generation:       1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(statePath, stateJSON, 0o600); err != nil {
		t.Fatal(err)
	}

	// 1. Host AF_UNIX socket transport
	sockDir := shortSocketDir(t)
	hostSock := filepath.Join(sockDir, "copilot.host.sock")
	hostLn, err := net.Listen("unix", hostSock)
	if err != nil {
		t.Fatal(err)
	}
	hostSrv := &http.Server{Handler: copilotauth.NewHandler(b)}
	go func() { _ = hostSrv.Serve(hostLn) }()
	defer hostSrv.Close()

	unixBridge := httptest.NewServer(newCopilotHandlerUnix(hostSock))
	defer unixBridge.Close()
	resp, err := unixBridge.Client().Post(unixBridge.URL+CopilotRoutePrefix+"/chat/completions", "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != "Bearer tid=real-broker-tok" {
		t.Fatalf("unix transport status=%d body=%q", resp.StatusCode, body)
	}

	// 2. Loopback-TLS transport via svcendpoint.ServeFront
	frontedSock := filepath.Join(sockDir, "copilot.fronted.sock")
	frontedLn, err := net.Listen("unix", frontedSock)
	if err != nil {
		t.Fatal(err)
	}
	// Wrap frontedLn with svcendpoint preamble consumption, matching copilot-auth-broker's fronted socket.
	frontedSrv := &http.Server{Handler: copilotauth.NewHandler(b)}
	go func() { _ = frontedSrv.Serve(&testPreambleListener{Listener: frontedLn}) }()
	defer frontedSrv.Close()

	epDir := t.TempDir()
	if err := os.Chmod(epDir, 0o700); err != nil {
		t.Fatal(err)
	}
	epFile := filepath.Join(epDir, "copilot-auth-broker.endpoint")
	frontStop := make(chan struct{})
	frontDone := make(chan error, 1)
	go func() {
		frontDone <- svcendpoint.ServeFront(epFile, "127.0.0.1", frontedSock, frontStop)
	}()
	defer func() {
		close(frontStop)
		select {
		case <-frontDone:
		case <-time.After(5 * time.Second):
		}
	}()
	deadline := time.Now().Add(5 * time.Second)
	var lastReadErr error
	for {
		select {
		case err := <-frontDone:
			t.Fatalf("ServeFront exited early: %v", err)
		default:
		}
		if _, err := svcendpoint.Read(epFile); err == nil {
			break
		} else {
			lastReadErr = err
		}
		if time.Now().After(deadline) {
			t.Fatalf("ServeFront did not publish %s in time (last err: %v)", epFile, lastReadErr)
		}
		time.Sleep(5 * time.Millisecond)
	}

	tlsBridge := httptest.NewServer(newCopilotHandler(epFile))
	defer tlsBridge.Close()
	resp, err = tlsBridge.Client().Post(tlsBridge.URL+CopilotRoutePrefix+"/chat/completions", "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	body, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != "Bearer tid=real-broker-tok" {
		t.Fatalf("loopback-TLS transport status=%d body=%q", resp.StatusCode, body)
	}
}

// testPreambleListener strips the svcendpoint connection preamble line before
// handing the connection to net/http, mirroring copilotauth's preambleListener.
type testPreambleListener struct{ net.Listener }

func (l *testPreambleListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return &testPreambleConn{Conn: c}, nil
}

type testPreambleConn struct {
	net.Conn
	once sync.Once
	err  error
}

func (c *testPreambleConn) Read(p []byte) (int, error) {
	c.once.Do(func() {
		_, c.err = svcendpoint.ReadPreamble(c.Conn)
	})
	if c.err != nil {
		return 0, c.err
	}
	return c.Conn.Read(p)
}

func TestCopilotRouteWillServeAndResolvePlanActivation(t *testing.T) {
	providers := jsonx.NewOrderedMap()
	resolved := map[string]packload.ResolvedProfile{
		"copilot": {Provider: "github-copilot"},
		"bedrock-bridge": {
			Provider: "bedrock",
			Via:      ServiceName,
			ViaBase:  "http://127.0.0.1:8216",
		},
	}

	// Default multi-provider pi (empty useProfiles), -p pi=copilot, and mixed sets.
	for _, tc := range []struct {
		name string
		use  string
	}{
		{name: "default multi-provider pi", use: `{}`},
		{name: "-p pi=copilot", use: `{"pi":"copilot"}`},
		{name: "mixed bedrock-bridge + copilot", use: `{"pi":["bedrock-bridge","copilot"]}`},
		{name: "mixed copilot + bedrock-bridge", use: `{"pi":["copilot","bedrock-bridge"]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var useMap *jsonx.OrderedMap
			if err := json.Unmarshal([]byte(tc.use), &useMap); err != nil {
				t.Fatal(err)
			}
			if !WillServeWithCopilot(providers, useMap, resolved, true) {
				t.Fatalf("WillServeWithCopilot = false, want true for %s", tc.name)
			}
			if WillServe(providers, useMap, resolved) {
				t.Fatalf("WillServe (without copilot) = true, want false for %s", tc.name)
			}
		})
	}

	// resolvePlan in jail (YOLO_SERVICE_COPILOT_AUTH_BROKER_ENDPOINT)
	jailEnv := entrypoint.NewEnv(map[string]string{
		CopilotBrokerEndpointEnv: "/run/yolo-services/copilot-auth-broker.endpoint",
		"YOLO_USE_PROFILES":      `{"pi":"copilot"}`,
	})
	jp := resolvePlan(jailEnv)
	if !jp.serves() || !jp.copilot.Active || jp.copilot.Endpoint != "/run/yolo-services/copilot-auth-broker.endpoint" || jp.viaListenAddr() != DefaultViaListenAddr {
		t.Fatalf("unexpected jail resolvePlan: %+v", jp)
	}

	// resolvePlan on host half (YOLO_COPILOT_AUTH_HOST_SOCKET + moved YOLO_PI_COPILOT_BRIDGE_URL)
	hostEnv := entrypoint.NewEnv(map[string]string{
		launchservice.HalfEnv: ServiceName,
		CopilotHostSocketEnv:  "/tmp/copilot.sock",
		CopilotBridgeURLEnv:   "http://127.0.0.1:49216/provider/github-copilot",
	})
	hp := resolvePlan(hostEnv)
	if !hp.serves() || !hp.copilot.Active || hp.copilot.HostSocket != "/tmp/copilot.sock" || hp.viaListenAddr() != "127.0.0.1:49216" {
		t.Fatalf("unexpected host-half resolvePlan: %+v", hp)
	}
}

func TestCopilotRouteCoexistsWithAgentViaRoutes(t *testing.T) {
	agentUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("agent-route:" + r.URL.Path))
	}))
	defer agentUpstream.Close()

	copilotUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("copilot-route:" + r.URL.Path))
	}))
	defer copilotUpstream.Close()

	agentMux := &viaMux{
		routes: map[string]http.Handler{
			"pi": newPassthroughHandler("pi", agentUpstream.URL, "agent-key", nil),
		},
	}
	now := time.Unix(1700000000, 0)
	cache, _ := testCopilotCache(t, copilotUpstream.URL, func() time.Time { return now })
	combined := requireOpenAICaller(testWireBridgeToken, "the via address",
		combineViaHandlers(agentMux, newCopilotHandlerWithCache(cache)))

	srv := httptest.NewServer(combined)
	defer srv.Close()

	// /agent/pi/chat/completions goes to agent route
	req1, _ := http.NewRequest(http.MethodPost, srv.URL+"/agent/pi/chat/completions", strings.NewReader(`{}`))
	req1.Header.Set("Authorization", "Bearer "+testWireBridgeToken)
	resp1, err := srv.Client().Do(req1)
	if err != nil {
		t.Fatal(err)
	}
	b1, _ := io.ReadAll(resp1.Body)
	resp1.Body.Close()
	if string(b1) != "agent-route:/chat/completions" {
		t.Errorf("/agent/pi/chat/completions = %q", b1)
	}

	// /provider/github-copilot/chat/completions goes to copilot route
	req2, _ := http.NewRequest(http.MethodPost, srv.URL+CopilotRoutePrefix+"/chat/completions", strings.NewReader(`{}`))
	req2.Header.Set("Authorization", "Bearer "+testWireBridgeToken)
	resp2, err := srv.Client().Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	b2, _ := io.ReadAll(resp2.Body)
	resp2.Body.Close()
	if string(b2) != "copilot-route:/chat/completions" {
		t.Errorf("/provider/github-copilot/chat/completions = %q", b2)
	}
}
