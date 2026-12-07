package httpauthproxy

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
	"github.com/mschulkind-oss/yolo-jail/internal/svcendpoint"
	"github.com/mschulkind-oss/yolo-jail/internal/testtmp"
)

func randomTestToken(t *testing.T) string {
	t.Helper()
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b[:])
}

func TestAdapterCallerTokenAndEndpointGuards(t *testing.T) {
	tok := randomTestToken(t)
	h := NewAdapterHandler(AdapterOptions{
		Loophole:           "flapboard",
		Endpoint:           "",
		RequireCallerToken: true,
		CallerToken:        tok,
	})

	// Missing token -> 401
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/v1/items", nil)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("missing token status = %d, want 401", rec.Code)
	}

	// Wrong token -> 401
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/v1/items", nil)
	req.Header.Set("Authorization", "Bearer wrong")
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong token status = %d, want 401", rec.Code)
	}

	// Valid token, missing endpoint -> 503
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/v1/items", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("missing endpoint status = %d, want 503", rec.Code)
	}
}

func TestAdapterEndToEndWithHostDaemonAndSSE(t *testing.T) {
	upstreamCanceled := make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/echo":
			if got := r.Header.Get("Authorization"); got != "Bearer secret-upstream-token" {
				t.Errorf("upstream Authorization = %q, want Bearer secret-upstream-token", got)
			}
			if got := r.Header.Get("X-Actor"); got != "alice" {
				t.Errorf("upstream X-Actor = %q, want alice", got)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"ok":true}`)
		case "/v1/events":
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			flusher := w.(http.Flusher)
			_, _ = io.WriteString(w, "data: chunk1\n\n")
			flusher.Flush()
			<-r.Context().Done()
			close(upstreamCanceled)
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()

	tokenFile := filepath.Join(realTempDir(t), "token")
	if err := os.WriteFile(tokenFile, []byte("secret-upstream-token"), 0o600); err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}

	sockDir, err := os.MkdirTemp(testtmp.ShortDir(), "hap-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
	sockPath := filepath.Join(sockDir, "proxy.sock")
	endpointPath := filepath.Join(sockDir, "flapboard.endpoint")

	stopDaemon := make(chan struct{})
	daemonDone := make(chan error, 1)
	go func() {
		daemonDone <- ServeUnix(sockPath, Policy{
			UpstreamURL: u,
			TokenFile:   tokenFile,
			StripHeaders: []string{
				"X-Actor",
			},
			InjectHeaders: []loopholedecl.HTTPProxyInjectHeader{
				{Name: "X-Actor", Value: "{actor}"},
			},
			Actor: "alice",
		}, stopDaemon)
	}()

	// Wait for socket to be ready.
	deadline := time.Now().Add(5 * time.Second)
	for {
		c, err := net.DialTimeout("unix", sockPath, 100*time.Millisecond)
		if err == nil {
			_ = c.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("daemon socket never became ready: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}

	stopFront := make(chan struct{})
	frontDone := make(chan error, 1)
	go func() {
		frontDone <- svcendpoint.ServeFrontWithOptions(endpointPath, "127.0.0.1", sockPath, stopFront, svcendpoint.FrontOptions{})
	}()
	defer func() {
		close(stopFront)
		<-frontDone
		close(stopDaemon)
		<-daemonDone
	}()

	deadline = time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(endpointPath); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("endpoint file %s never appeared", endpointPath)
		}
		time.Sleep(10 * time.Millisecond)
	}

	callerTok := randomTestToken(t)
	adapterLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	stopAdapter := make(chan struct{})
	adapterDone := make(chan error, 1)
	go func() {
		adapterDone <- ServeAdapter(adapterLn, AdapterOptions{
			Loophole:           "flapboard",
			Endpoint:           endpointPath,
			RequireCallerToken: true,
			CallerToken:        callerTok,
		}, stopAdapter)
	}()
	defer func() {
		close(stopAdapter)
		<-adapterDone
	}()

	baseURL := "http://" + adapterLn.Addr().String()

	// 1. Regular HTTP request with spoofed X-Actor and caller token.
	req, err := http.NewRequest(http.MethodGet, baseURL+"/v1/echo", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+callerTok)
	req.Header.Set("X-Actor", "mallory")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != `{"ok":true}` {
		t.Fatalf("echo status=%d body=%q, want 200 {\"ok\":true}", resp.StatusCode, body)
	}

	// 2. SSE streaming + upstream cancellation on client disconnect.
	sseCtx, cancelSSE := context.WithCancel(context.Background())
	sseReq, err := http.NewRequestWithContext(sseCtx, http.MethodGet, baseURL+"/v1/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	sseReq.Header.Set("Authorization", "Bearer "+callerTok)
	sseResp, err := http.DefaultClient.Do(sseReq)
	if err != nil {
		t.Fatal(err)
	}
	if sseResp.StatusCode != http.StatusOK {
		t.Fatalf("sse status = %d, want 200", sseResp.StatusCode)
	}
	reader := bufio.NewReader(sseResp.Body)
	line, err := reader.ReadString('\n')
	if err != nil {
		t.Fatalf("reading first SSE line: %v", err)
	}
	if line != "data: chunk1\n" {
		t.Fatalf("first SSE line = %q, want %q", line, "data: chunk1\n")
	}
	cancelSSE()
	_ = sseResp.Body.Close()

	select {
	case <-upstreamCanceled:
	case <-time.After(5 * time.Second):
		t.Fatal("upstream SSE request was not canceled after client disconnect")
	}
}

func TestDoorwayPrepareRequiresValidCallerToken(t *testing.T) {
	prep := DoorwayPrepare("flapboard", "")
	if _, err := prep(func(string) string { return "" }); err == nil {
		t.Fatal("expected error when caller token is missing")
	}
	if _, err := prep(func(string) string { return "not-a-token" }); err == nil {
		t.Fatal("expected error when caller token is malformed")
	}
	tok := randomTestToken(t)
	serve, err := prep(func(k string) string {
		switch k {
		case CallerTokenEnv("flapboard"):
			return tok
		case EndpointEnv("flapboard"):
			return "/tmp/flapboard.endpoint"
		default:
			return ""
		}
	})
	if err != nil || serve == nil {
		t.Fatalf("doorwayPrepare valid inputs = (%v, %v), want non-nil serve and nil err", serve != nil, err)
	}
	_ = fmt.Sprint(tok)
}
