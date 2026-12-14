package httpauthproxy

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholegrant"
)

func writeTestTokenFile(t *testing.T, dir, content string) string {
	t.Helper()
	p := filepath.Join(dir, "token")
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatalf("WriteFile(%q): %v", p, err)
	}
	return p
}

func mustParseURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("url.Parse(%q): %v", raw, err)
	}
	return u
}

func TestProxyStripsAndInjectsHeadersAndReadsTokenPerRequest(t *testing.T) {
	dir := realTempDir(t)
	tokenPath := writeTestTokenFile(t, dir, "secret-token-v1")

	type captured struct {
		auth      string
		actor     string
		project   string
		jailID    string
		grants    string
		grantRead string
		spoofed   string
		yoloHdr   string
		proxyHdr  string
		custom    string
	}
	gotCh := make(chan captured, 2)

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotCh <- captured{
			auth:      r.Header.Get("Authorization"),
			actor:     r.Header.Get("X-Actor"),
			project:   r.Header.Get("X-Scope-Project"),
			jailID:    r.Header.Get("X-Jail-ID"),
			grants:    r.Header.Get("X-Grants"),
			grantRead: r.Header.Get("X-Grant-Read"),
			spoofed:   r.Header.Get("X-Spoofed"),
			yoloHdr:   r.Header.Get("Yolo-Internal"),
			proxyHdr:  r.Header.Get("Proxy-Authorization"),
			custom:    r.Header.Get("X-Allowed"),
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	defer upstream.Close()

	proxy := NewProxy(Policy{
		UpstreamURL:  mustParseURL(t, upstream.URL),
		TokenFile:    tokenPath,
		StripHeaders: []string{"X-Spoofed"},
		InjectHeaders: []loopholedecl.HTTPProxyInjectHeader{
			{Name: "X-Actor", Value: "{actor}"},
			{Name: "X-Scope-Project", Value: "{workspace_name}"},
			{Name: "X-Jail-ID", Value: "{jail_id}"},
			{Name: "X-Grants", Value: "{grants}"},
			{Name: "X-Grant-Read", Value: "{grant.read}"},
		},
		Actor:     "alice",
		Workspace: "/host/repos/my-project",
		Grants: &loopholegrant.Block{
			Pack:      "flapboard",
			Workspace: "/host/repos/my-project",
			Kinds: map[string]loopholegrant.Kind{
				"read": {Standing: loopholegrant.Granted, Values: []string{"proj-1", "proj-2"}},
			},
		},
	})

	req := httptest.NewRequest(http.MethodGet, "http://proxy.local/v1/items?q=1", nil)
	req = req.WithContext(WithConnectionIdentity(req.Context(), ConnectionIdentity{JailID: "jail-42", Service: "flapboard"}))
	req.Header.Set("Authorization", "Bearer jail-forged")
	req.Header.Set("X-Actor", "mallory")
	req.Header.Set("X-Scope-Project", "other-project")
	req.Header.Set("X-Spoofed", "evil")
	req.Header.Set("Yolo-Internal", "forged")
	req.Header.Set("Proxy-Authorization", "Basic evil")
	req.Header.Set("X-Allowed", "keep-me")

	rec := httptest.NewRecorder()
	proxy.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body.String())
	}

	got := <-gotCh
	if got.auth != "Bearer secret-token-v1" {
		t.Errorf("Authorization = %q, want %q", got.auth, "Bearer secret-token-v1")
	}
	if got.actor != "alice" {
		t.Errorf("X-Actor = %q, want alice", got.actor)
	}
	if got.project != "my-project" {
		t.Errorf("X-Scope-Project = %q, want my-project", got.project)
	}
	if got.jailID != "jail-42" {
		t.Errorf("X-Jail-ID = %q, want jail-42", got.jailID)
	}
	if got.grants != "read" {
		t.Errorf("X-Grants = %q, want read", got.grants)
	}
	if got.grantRead != "proj-1,proj-2" {
		t.Errorf("X-Grant-Read = %q, want proj-1,proj-2", got.grantRead)
	}
	if got.spoofed != "" {
		t.Errorf("X-Spoofed = %q, want empty", got.spoofed)
	}
	if got.yoloHdr != "" {
		t.Errorf("Yolo-Internal = %q, want empty", got.yoloHdr)
	}
	if got.proxyHdr != "" {
		t.Errorf("Proxy-Authorization = %q, want empty", got.proxyHdr)
	}
	if got.custom != "keep-me" {
		t.Errorf("X-Allowed = %q, want keep-me", got.custom)
	}

	// Rotate token_file on host and verify the next request reads the new token.
	writeTestTokenFile(t, dir, "secret-token-v2")
	rec2 := httptest.NewRecorder()
	proxy.ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, "http://proxy.local/v1/items", nil))
	if rec2.Code != http.StatusOK {
		t.Fatalf("status after rotation = %d, want 200", rec2.Code)
	}
	got2 := <-gotCh
	if got2.auth != "Bearer secret-token-v2" {
		t.Errorf("Authorization after rotation = %q, want %q", got2.auth, "Bearer secret-token-v2")
	}

	// Break token_file permissions and verify fail-closed without leaking path or token bytes.
	if err := os.Chmod(tokenPath, 0o644); err != nil {
		t.Fatalf("Chmod: %v", err)
	}
	rec3 := httptest.NewRecorder()
	proxy.ServeHTTP(rec3, httptest.NewRequest(http.MethodGet, "http://proxy.local/v1/items", nil))
	if rec3.Code != http.StatusBadGateway {
		t.Fatalf("status with bad token_file mode = %d, want 502", rec3.Code)
	}
	if strings.Contains(rec3.Body.String(), tokenPath) || strings.Contains(rec3.Body.String(), "secret-token") {
		t.Fatalf("error body leaked token_file path or secret: %q", rec3.Body.String())
	}
}

func TestProxyEnforcesRouteAndMethodCeilingsAndGrants(t *testing.T) {
	dir := realTempDir(t)
	tokenPath := writeTestTokenFile(t, dir, "tok")

	var upstreamHits atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()

	proxy := NewProxy(Policy{
		UpstreamURL:       mustParseURL(t, upstream.URL),
		TokenFile:         tokenPath,
		AllowedRoutes:     []string{"/v1/items/*", "/health"},
		AllowedRoutesSet:  true,
		AllowedMethods:    []string{"GET", "POST"},
		AllowedMethodsSet: true,
	})

	cases := []struct {
		name   string
		method string
		target string
		want   int
	}{
		{name: "allowed GET", method: http.MethodGet, target: "http://proxy.local/v1/items/123", want: http.StatusOK},
		{name: "allowed POST exact", method: http.MethodPost, target: "http://proxy.local/health", want: http.StatusOK},
		{name: "disallowed method", method: http.MethodDelete, target: "http://proxy.local/v1/items/123", want: http.StatusForbidden},
		{name: "disallowed route", method: http.MethodGet, target: "http://proxy.local/v1/admin/users", want: http.StatusForbidden},
		{name: "traversal blocked", method: http.MethodGet, target: "http://proxy.local/v1/items/../admin", want: http.StatusForbidden},
		{name: "encoded traversal blocked", method: http.MethodGet, target: "http://proxy.local/v1/items/%2e%2e/admin", want: http.StatusForbidden},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			proxy.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.target, nil))
			if rec.Code != tc.want {
				t.Errorf("%s %s = %d, want %d", tc.method, tc.target, rec.Code, tc.want)
			}
		})
	}
	if got := upstreamHits.Load(); got != 2 {
		t.Errorf("upstreamHits = %d, want 2 (blocked requests must never reach upstream)", got)
	}

	// Empty ceiling denies everything.
	emptyProxy := NewProxy(Policy{
		UpstreamURL:      mustParseURL(t, upstream.URL),
		TokenFile:        tokenPath,
		AllowedRoutes:    []string{},
		AllowedRoutesSet: true,
	})
	rec := httptest.NewRecorder()
	emptyProxy.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://proxy.local/health", nil))
	if rec.Code != http.StatusForbidden {
		t.Errorf("empty route ceiling status = %d, want 403", rec.Code)
	}

	// Ungranted declared grant kind denies everything.
	ungrantedProxy := NewProxy(Policy{
		UpstreamURL: mustParseURL(t, upstream.URL),
		TokenFile:   tokenPath,
		Grants: &loopholegrant.Block{
			Pack: "flapboard",
			Kinds: map[string]loopholegrant.Kind{
				"read": {Standing: loopholegrant.Pending},
			},
		},
	})
	rec2 := httptest.NewRecorder()
	ungrantedProxy.ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, "http://proxy.local/health", nil))
	if rec2.Code != http.StatusForbidden {
		t.Errorf("ungranted proxy status = %d, want 403", rec2.Code)
	}
}

func TestProxyDisablesRedirects(t *testing.T) {
	dir := realTempDir(t)
	tokenPath := writeTestTokenFile(t, dir, "super-secret-token")

	var secondHostHits atomic.Int32
	secondHost := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		secondHostHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer secondHost.Close()

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, secondHost.URL+"/steal", http.StatusFound)
	}))
	defer upstream.Close()

	proxy := NewProxy(Policy{
		UpstreamURL: mustParseURL(t, upstream.URL),
		TokenFile:   tokenPath,
	})
	srv := httptest.NewServer(proxy)
	defer srv.Close()

	client := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Get(srv.URL + "/redirect")
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.ReadAll(resp.Body)

	if resp.StatusCode != http.StatusFound {
		t.Fatalf("status = %d, want 302", resp.StatusCode)
	}
	if loc := resp.Header.Get("Location"); loc != secondHost.URL+"/steal" {
		t.Fatalf("Location = %q, want %q", loc, secondHost.URL+"/steal")
	}
	if secondHostHits.Load() != 0 {
		t.Fatalf("secondHostHits = %d, want 0 (proxy must never follow redirects)", secondHostHits.Load())
	}
}

// A jail client may send an absolute-form target and forged routing headers. Only the
// host's configured destination may receive the host bearer, including on redirects.
func TestProxyHostCredentialCannotBeRoutedByClient(t *testing.T) {
	const token = "host-only-flapboard-token"
	tokenFile := writeTestTokenFile(t, realTempDir(t), token)
	var attackerHits atomic.Int32
	attacker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attackerHits.Add(1)
		t.Error("client-selected destination received a request")
	}))
	defer attacker.Close()

	var upstreamHits atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamHits.Add(1)
		if got := r.Header.Get("Authorization"); got != "Bearer "+token {
			t.Errorf("host auth was not injected")
		}
		if r.Host == strings.TrimPrefix(attacker.URL, "http://") {
			t.Error("client-selected Host reached upstream")
		}
		for _, name := range []string{"Proxy-Authorization", "Yolo-Upstream", "X-Actor", "X-Scope-Project"} {
			if r.Header.Get(name) == "forged" {
				t.Errorf("forged %s reached upstream", name)
			}
		}
		if r.URL.Path == "/v1/redirect" {
			http.Redirect(w, r, attacker.URL+"/steal", http.StatusTemporaryRedirect)
			return
		}
		_, _ = io.WriteString(w, `{"projects":[]}`)
	}))
	defer upstream.Close()

	proxy := NewProxy(Policy{
		UpstreamURL: mustParseURL(t, upstream.URL), TokenFile: tokenFile,
		AllowedRoutesSet: true, AllowedRoutes: []string{"/v1/projects", "/v1/redirect"},
		AllowedMethodsSet: true, AllowedMethods: []string{http.MethodGet},
		InjectHeaders: []loopholedecl.HTTPProxyInjectHeader{
			{Name: "X-Actor", Value: "{actor}"},
			{Name: "X-Scope-Project", Value: "{workspace_name}"},
		},
		Actor: "project:yolo-jail/agent", Workspace: "/workspace/yolo-jail",
	})
	for _, tc := range []struct {
		method, path string
		status       int
	}{
		{http.MethodGet, "/v1/projects", http.StatusOK},
		{http.MethodGet, "/v1/redirect", http.StatusTemporaryRedirect},
		{http.MethodGet, "/admin", http.StatusForbidden},
		{http.MethodPost, "/v1/projects", http.StatusForbidden},
	} {
		t.Run(tc.method+tc.path, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, attacker.URL+tc.path, nil)
			for _, name := range []string{"Authorization", "Proxy-Authorization", "Yolo-Upstream", "X-Actor", "X-Scope-Project"} {
				req.Header.Set(name, "forged")
			}
			rec := httptest.NewRecorder()
			proxy.ServeHTTP(rec, req)
			if rec.Code != tc.status {
				t.Fatalf("status = %d, want %d", rec.Code, tc.status)
			}
			if strings.Contains(rec.Body.String(), token) || strings.Contains(rec.Body.String(), tokenFile) ||
				strings.Contains(rec.Header().Get("Authorization"), token) {
				t.Error("host credential or its path entered the client response")
			}
		})
	}
	if upstreamHits.Load() != 2 || attackerHits.Load() != 0 {
		t.Fatalf("upstream hits = %d, attacker hits = %d; want 2 and 0", upstreamHits.Load(), attackerHits.Load())
	}
}
