package httpauthproxy

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholegrant"
	"github.com/mschulkind-oss/yolo-jail/internal/svcendpoint"
	"github.com/mschulkind-oss/yolo-jail/internal/testtmp"
)

func shortSocketDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp(testtmp.ShortDir(), "hap-*")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func waitForFile(t *testing.T, path string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); err == nil {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", path)
}

func TestDaemonBehindSvcendpointFrontHTTPAndSSEDisconnect(t *testing.T) {
	dir := realTempDir(t)
	sockDir := shortSocketDir(t)
	tokenPath := writeTestTokenFile(t, dir, "fronted-secret-token")

	sseChunk1Sent := make(chan struct{})
	sseUpstreamCancelled := make(chan struct{})

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/echo":
			if r.Header.Get("Authorization") != "Bearer fronted-secret-token" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]string{
				"actor":   r.Header.Get("X-Actor"),
				"jail_id": r.Header.Get("X-Jail-ID"),
			})
		case "/v1/events":
			flusher, ok := w.(http.Flusher)
			if !ok {
				http.Error(w, "no flusher", http.StatusInternalServerError)
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("data: hello\n\n"))
			flusher.Flush()
			close(sseChunk1Sent)
			<-r.Context().Done()
			close(sseUpstreamCancelled)
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()

	settingsPath := filepath.Join(dir, "settings.json")
	settingsBytes, err := json.Marshal(map[string]any{
		"url":             upstream.URL,
		"token_file":      tokenPath,
		"allowed_routes":  []string{"/v1/*"},
		"allowed_methods": []string{"GET"},
	})
	if err != nil {
		t.Fatalf("Marshal settings: %v", err)
	}
	grantsBytes, err := loopholegrant.Merge(settingsBytes, loopholegrant.Block{
		Pack:      "flapboard",
		Workspace: "/host/work/demo",
		Container: "yolo-demo",
		LaunchID:  "launch-1",
		PID:       os.Getpid(),
		Kinds: map[string]loopholegrant.Kind{
			"read": {Standing: loopholegrant.Granted},
		},
	})
	if err != nil {
		t.Fatalf("loopholegrant.Merge: %v", err)
	}
	if err := os.WriteFile(settingsPath, grantsBytes, 0o600); err != nil {
		t.Fatalf("WriteFile settings: %v", err)
	}

	policy, err := LoadPolicyFromSettings(settingsPath, PolicyOverrides{
		StripHeaders: []string{"X-Actor", "X-Jail-ID"},
		InjectHeaders: []loopholedecl.HTTPProxyInjectHeader{
			{Name: "X-Actor", Value: "{actor}"},
			{Name: "X-Jail-ID", Value: "{jail_id}"},
		},
		Actor: "host-user",
	})
	if err != nil {
		t.Fatalf("LoadPolicyFromSettings: %v", err)
	}

	upstreamSock := filepath.Join(sockDir, "proxy.sock")
	daemonStop := make(chan struct{})
	daemonErr := make(chan error, 1)
	go func() {
		daemonErr <- ServeUnix(upstreamSock, policy, daemonStop)
	}()
	t.Cleanup(func() {
		close(daemonStop)
		if err := <-daemonErr; err != nil {
			t.Errorf("ServeUnix: %v", err)
		}
	})
	waitForFile(t, upstreamSock)

	endpointDir := filepath.Join(sockDir, "jail-99")
	if err := os.MkdirAll(endpointDir, 0o700); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	endpointPath := filepath.Join(endpointDir, "flapboard.endpoint")
	frontStop := make(chan struct{})
	frontErr := make(chan error, 1)
	go func() {
		frontErr <- svcendpoint.ServeFrontWithOptions(endpointPath, "127.0.0.1", upstreamSock, frontStop, svcendpoint.FrontOptions{})
	}()
	t.Cleanup(func() {
		close(frontStop)
		if err := <-frontErr; err != nil {
			t.Errorf("ServeFrontWithOptions: %v", err)
		}
	})
	waitForFile(t, endpointPath)

	// 1. Bare readiness probe (connect + close without writing payload) must not break the daemon.
	probeConn, err := svcendpoint.Dial(endpointPath, 2*time.Second)
	if err != nil {
		t.Fatalf("probe Dial: %v", err)
	}
	_ = probeConn.Close()

	// 2. HTTP request over svcendpoint front verifies preamble jail_id, stripping, injection, and ceiling.
	client := &http.Client{
		Transport: &http.Transport{
			DisableKeepAlives: true,
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return svcendpoint.Dial(endpointPath, 5*time.Second)
			},
		},
	}
	req, err := http.NewRequest(http.MethodGet, "http://flapboard.internal/v1/echo", nil)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	req.Header.Set("Authorization", "Bearer spoofed")
	req.Header.Set("X-Actor", "spoofed-actor")
	req.Header.Set("X-Jail-ID", "spoofed-jail")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("GET /v1/echo: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /v1/echo status = %d, body = %s", resp.StatusCode, body)
	}
	var echo map[string]string
	if err := json.Unmarshal(body, &echo); err != nil {
		t.Fatalf("Unmarshal echo: %v (%s)", err, body)
	}
	if echo["actor"] != "host-user" || echo["jail_id"] != "jail-99" {
		t.Fatalf("echo = %+v, want actor=host-user jail_id=jail-99", echo)
	}

	// Disallowed route returns 403 over the fronted connection.
	blockedResp, err := client.Get("http://flapboard.internal/admin")
	if err != nil {
		t.Fatalf("GET /admin: %v", err)
	}
	_ = blockedResp.Body.Close()
	if blockedResp.StatusCode != http.StatusForbidden {
		t.Fatalf("GET /admin status = %d, want 403", blockedResp.StatusCode)
	}

	// 3. SSE stream over svcendpoint front + disconnect cancellation.
	sseResp, err := client.Get("http://flapboard.internal/v1/events")
	if err != nil {
		t.Fatalf("GET /v1/events: %v", err)
	}
	if sseResp.StatusCode != http.StatusOK {
		_ = sseResp.Body.Close()
		t.Fatalf("GET /v1/events status = %d", sseResp.StatusCode)
	}
	select {
	case <-sseChunk1Sent:
	case <-time.After(5 * time.Second):
		_ = sseResp.Body.Close()
		t.Fatal("upstream did not send SSE chunk 1")
	}
	line, err := bufio.NewReader(sseResp.Body).ReadString('\n')
	if err != nil || !strings.HasPrefix(line, "data: hello") {
		_ = sseResp.Body.Close()
		t.Fatalf("SSE line = %q, err = %v", line, err)
	}
	_ = sseResp.Body.Close()

	select {
	case <-sseUpstreamCancelled:
	case <-time.After(5 * time.Second):
		t.Fatal("upstream SSE request was not cancelled after fronted client closed")
	}
}
