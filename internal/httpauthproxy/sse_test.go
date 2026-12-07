package httpauthproxy

import (
	"bufio"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestProxyStreamsSSEWithoutBufferingAndCancelsUpstreamOnDisconnect(t *testing.T) {
	dir := realTempDir(t)
	tokenPath := writeTestTokenFile(t, dir, "sse-secret-token")

	sendSecond := make(chan struct{})
	upstreamCancelled := make(chan struct{})

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer sse-secret-token" {
			http.Error(w, "missing auth", http.StatusUnauthorized)
			return
		}
		flusher, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "no flusher", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("data: chunk-1\n\n"))
		flusher.Flush()

		select {
		case <-sendSecond:
			_, _ = w.Write([]byte("data: chunk-2\n\n"))
			flusher.Flush()
		case <-r.Context().Done():
			close(upstreamCancelled)
			return
		}

		<-r.Context().Done()
		close(upstreamCancelled)
	}))
	defer upstream.Close()

	proxySrv := httptest.NewServer(NewProxy(Policy{
		UpstreamURL: mustParseURL(t, upstream.URL),
		TokenFile:   tokenPath,
	}))
	defer proxySrv.Close()

	resp, err := http.Get(proxySrv.URL + "/events")
	if err != nil {
		t.Fatalf("GET /events: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		_ = resp.Body.Close()
		t.Fatalf("Content-Type = %q, want text/event-stream", ct)
	}

	reader := bufio.NewReader(resp.Body)
	line1, err := reader.ReadString('\n')
	if err != nil {
		_ = resp.Body.Close()
		t.Fatalf("ReadString(chunk-1): %v", err)
	}
	if line1 != "data: chunk-1\n" {
		_ = resp.Body.Close()
		t.Fatalf("first SSE line = %q, want %q", line1, "data: chunk-1\n")
	}
	// Consume blank SSE separator line before releasing chunk-2.
	if sep, err := reader.ReadString('\n'); err != nil || sep != "\n" {
		_ = resp.Body.Close()
		t.Fatalf("separator = %q, err = %v", sep, err)
	}

	// Only now allow upstream to send chunk-2, proving chunk-1 was flushed unbuffered.
	close(sendSecond)
	line2, err := reader.ReadString('\n')
	if err != nil {
		_ = resp.Body.Close()
		t.Fatalf("ReadString(chunk-2): %v", err)
	}
	if line2 != "data: chunk-2\n" {
		_ = resp.Body.Close()
		t.Fatalf("second SSE line = %q, want %q", line2, "data: chunk-2\n")
	}

	// Disconnect client and assert upstream context is cancelled.
	_ = resp.Body.Close()
	select {
	case <-upstreamCancelled:
	case <-time.After(5 * time.Second):
		t.Fatal("upstream request was not cancelled after client disconnected")
	}
}
