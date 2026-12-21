package httpauthproxy

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"sync/atomic"
	"testing"
)

// TestAuthServiceTwoWorkspaceIsolationAndLiveRevocation pins c5/c7 for http-auth-proxy: two
// proxies for different workspaces share one upstream and one host token source. Only workspace A
// is granted live, so concurrent requests from B never fetch a token or reach upstream, and
// revoking A refuses its next request before any token fetch.
func TestAuthServiceTwoWorkspaceIsolationAndLiveRevocation(t *testing.T) {
	var upstreamHits atomic.Int64
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamHits.Add(1)
		if r.Header.Get("Authorization") != "Bearer tok-a" {
			t.Errorf("upstream saw Authorization %q", r.Header.Get("Authorization"))
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()
	u, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	granted := map[string]bool{"/wa": true}
	live := func(workspace, service string) error {
		mu.Lock()
		defer mu.Unlock()
		if service != "example-api" || !granted[workspace] {
			return errors.New("auth_service \"example-api\" is not granted to " + workspace)
		}
		return nil
	}
	var providerCalls atomic.Int64
	provider := func(context.Context, string) (string, error) {
		providerCalls.Add(1)
		return "tok-a", nil
	}
	proxyFor := func(ws string) *Proxy {
		return NewProxy(Policy{UpstreamURL: u, AuthService: "example-api", ServiceTokenProvider: provider,
			Workspace: ws, LiveAuthServiceGrant: live})
	}
	pa, pb := proxyFor("/wa"), proxyFor("/wb")

	serve := func(p *Proxy) int {
		rec := httptest.NewRecorder()
		p.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://http-auth-proxy.local/v1/items", nil))
		return rec.Code
	}

	var wg sync.WaitGroup
	var aOK, bOK atomic.Int64
	for i := 0; i < 16; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			if serve(pa) == http.StatusOK {
				aOK.Add(1)
			}
		}()
		go func() {
			defer wg.Done()
			if serve(pb) == http.StatusOK {
				bOK.Add(1)
			}
		}()
	}
	wg.Wait()
	if aOK.Load() != 16 || bOK.Load() != 0 {
		t.Fatalf("A served %d/16, B served %d/16 (B must be refused)", aOK.Load(), bOK.Load())
	}
	if providerCalls.Load() != 16 || upstreamHits.Load() != 16 {
		t.Fatalf("provider=%d upstream=%d, want 16/16: B must never fetch a token or reach upstream",
			providerCalls.Load(), upstreamHits.Load())
	}

	mu.Lock()
	delete(granted, "/wa")
	mu.Unlock()
	if code := serve(pa); code != http.StatusForbidden {
		t.Fatalf("revoked workspace A status = %d, want 403", code)
	}
	if providerCalls.Load() != 16 || upstreamHits.Load() != 16 {
		t.Fatal("revoked request fetched a token or reached upstream")
	}
}
