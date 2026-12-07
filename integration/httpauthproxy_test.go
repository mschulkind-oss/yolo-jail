package integration

import (
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// writeHTTPAuthProxyPack stages a synthetic local pack declaring one [http_proxy]
// loophole and an env contribution served by its jail-side loopback adapter.
func writeHTTPAuthProxyPack(t *testing.T, packName, loopholeName, listenAddr string) string {
	t.Helper()
	packDir := filepath.Join(os.Getenv("HOME"), ".config", "yolo-jail", "packs", packName)
	loopholeDir := filepath.Join(packDir, "loopholes", loopholeName)
	if err := os.MkdirAll(loopholeDir, 0o755); err != nil {
		t.Fatalf("mkdir loophole dir: %v", err)
	}

	packTOML := fmt.Sprintf(`name = %q
description = "Synthetic HTTP/SSE auth-proxy test pack"

[[loophole]]
from = "loopholes/%s"

[[env]]
served_by = %q
vars.DEMO_PROXY_URL = "http://{listen}"
`, packName, loopholeName, loopholeName)
	if err := os.WriteFile(filepath.Join(packDir, "pack.toml"), []byte(packTOML), 0o644); err != nil {
		t.Fatalf("write pack.toml: %v", err)
	}

	loopholeTOML := fmt.Sprintf(`name = %q
description = "Synthetic HTTP/SSE auth-proxy loophole"

[settings.url]
type = "string"
scope = "user"
description = "Upstream API base URL"

[settings.token_file]
type = "string"
scope = "user"
description = "Host-owned 0600 bearer token file"

[settings.allowed_routes]
type = "string_list"
scope = "user"

[settings.allowed_methods]
type = "string_list"
scope = "user"

[http_proxy]
listen = %q
caller_token = true
strip_headers = ["X-Spoof-Me", "X-Actor", "X-Scope-Project"]

[http_proxy.inject_headers]
"X-Actor" = "{actor}"
"X-Scope-Project" = "{workspace_name}"
`, loopholeName, listenAddr)
	if err := os.WriteFile(filepath.Join(loopholeDir, "loophole.toml"), []byte(loopholeTOML), 0o644); err != nil {
		t.Fatalf("write loophole.toml: %v", err)
	}
	return packDir
}

// writeFencedTokenFile writes a 0600 token file inside a symlink-resolved directory so
// O_NOFOLLOW parent walks succeed on both Linux and macOS (/var -> /private/var).
func writeFencedTokenFile(t *testing.T, token string, perm os.FileMode) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("EvalSymlinks(TempDir): %v", err)
	}
	tokenPath := filepath.Join(dir, "bearer.token")
	if err := os.WriteFile(tokenPath, []byte(token), perm); err != nil {
		t.Fatalf("write token file: %v", err)
	}
	if err := os.Chmod(tokenPath, perm); err != nil {
		t.Fatalf("chmod token file: %v", err)
	}
	return tokenPath
}

// TestHTTPAuthProxyEndToEndLoopbackHTTP exercises a declarative [http_proxy] loophole
// end to end in a real jail against a host loopback HTTP upstream:
//   - caller-token enforcement (401 on missing/wrong token);
//   - header stripping and host-derived header injection (Authorization, X-Spoof-Me,
//     X-Actor, X-Scope-Project, while preserving benign X-Keep-Me);
//   - redirect refusal (302 returned without following to a second host);
//   - SSE chunked streaming without response buffering + upstream cancellation on client
//     disconnect;
//   - non-suppressible coarse-ceiling launch disclosure (OQ-HP2) without leaking token or
//     token_file path.
func TestHTTPAuthProxyEndToEndLoopbackHTTP(t *testing.T) {
	requireJail(t)

	const hostToken = "httpauthproxy-loopback-host-secret-token"

	var redirectTargetHits atomic.Int32
	redirectTarget := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirectTargetHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(redirectTarget.Close)

	type echoRecord struct {
		Authorization string `json:"authorization"`
		SpoofMe       string `json:"spoof_me"`
		Actor         string `json:"actor"`
		ScopeProject  string `json:"scope_project"`
		KeepMe        string `json:"keep_me"`
	}
	var mu sync.Mutex
	var gotEcho echoRecord
	var echoSeen bool

	sseCancelled := make(chan struct{})
	var sseCancelOnce sync.Once

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/echo":
			rec := echoRecord{
				Authorization: r.Header.Get("Authorization"),
				SpoofMe:       r.Header.Get("X-Spoof-Me"),
				Actor:         r.Header.Get("X-Actor"),
				ScopeProject:  r.Header.Get("X-Scope-Project"),
				KeepMe:        r.Header.Get("X-Keep-Me"),
			}
			mu.Lock()
			gotEcho = rec
			echoSeen = true
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(rec)

		case "/v1/redirect":
			w.Header().Set("Location", redirectTarget.URL+"/stolen")
			w.WriteHeader(http.StatusFound)

		case "/v1/events":
			flusher, ok := w.(http.Flusher)
			if !ok {
				http.Error(w, "no flusher", http.StatusInternalServerError)
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			w.Header().Set("Cache-Control", "no-cache")
			w.WriteHeader(http.StatusOK)
			_, _ = fmt.Fprint(w, "data: event-1\n\n")
			flusher.Flush()
			_, _ = fmt.Fprint(w, "data: event-2\n\n")
			flusher.Flush()
			<-r.Context().Done()
			sseCancelOnce.Do(func() { close(sseCancelled) })

		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(upstream.Close)

	tokenPath := writeFencedTokenFile(t, hostToken, 0o600)
	dir := writeWorkspaceTOML(t, "")
	writeUserTOML(t, fmt.Sprintf(`packs = ["local/demo-http-proxy"]

[allow."local/demo-http-proxy"]
url = %q
token_file = %q
allowed_routes = ["*"]
allowed_methods = ["*"]
`, upstream.URL, tokenPath))
	writeHTTPAuthProxyPack(t, "demo-http-proxy", "demo-http-proxy", "127.0.0.1:18311")

	script := `set -eu
# Wait for the jail-side adapter to accept connections (event-driven TCP probe).
python3 - "$DEMO_PROXY_URL" <<'PY'
import sys, time, urllib.parse, socket
u = urllib.parse.urlparse(sys.argv[1])
deadline = time.monotonic() + 15.0
while True:
    try:
        with socket.create_connection((u.hostname, u.port), timeout=0.5):
            break
    except OSError:
        if time.monotonic() >= deadline:
            raise
        time.sleep(0.05)
PY

none=$(curl -sS -o /dev/null -w '%{http_code}' "$DEMO_PROXY_URL/v1/echo")
wrong=$(curl -sS -o /dev/null -w '%{http_code}' \
  -H 'Authorization: Bearer 0000000000000000000000000000000000000000000000000000000000000000' \
  "$DEMO_PROXY_URL/v1/echo")

echo_code=$(curl -sS -o /workspace/echo.json -w '%{http_code}' \
  -H "Authorization: Bearer $YOLO_SERVICE_DEMO_HTTP_PROXY_TOKEN" \
  -H 'X-Spoof-Me: evil' \
  -H 'X-Actor: fake-actor' \
  -H 'X-Scope-Project: fake-project' \
  -H 'X-Keep-Me: kept-value' \
  "$DEMO_PROXY_URL/v1/echo")

redir_code=$(curl -sS -o /dev/null -D /workspace/redir.headers -w '%{http_code}' \
  -H "Authorization: Bearer $YOLO_SERVICE_DEMO_HTTP_PROXY_TOKEN" \
  "$DEMO_PROXY_URL/v1/redirect")

echo "NONE=$none WRONG=$wrong ECHO=$echo_code REDIR=$redir_code"
if [ "$echo_code" != "200" ]; then
  echo "ECHO_BODY=$(cat /workspace/echo.json)"
fi

# Stream two SSE events incrementally and disconnect immediately without waiting for EOF.
python3 - "$DEMO_PROXY_URL" "$YOLO_SERVICE_DEMO_HTTP_PROXY_TOKEN" > /workspace/sse.txt <<'PY'
import sys, http.client, urllib.parse
u = urllib.parse.urlparse(sys.argv[1])
tok = sys.argv[2]
conn = http.client.HTTPConnection(u.hostname, u.port, timeout=15)
conn.request("GET", "/v1/events", headers={"Authorization": "Bearer " + tok})
resp = conn.getresponse()
if resp.status != 200:
    body = resp.read().decode("utf-8", errors="replace")
    raise AssertionError(f"unexpected status {resp.status}: {body!r}")
assert "text/event-stream" in (resp.getheader("Content-Type") or ""), f"bad content-type {resp.getheader('Content-Type')}"
seen = []
while len(seen) < 2:
    line = resp.fp.readline().decode("utf-8", errors="replace").strip()
    if line.startswith("data:"):
        seen.append(line)
print("\n".join(seen))
conn.close()
PY

env | grep -E '^YOLO_SERVICE_DEMO_HTTP_PROXY_ENDPOINT='
`
	r := runYolo(t, dir, script)
	if r.rc != 0 {
		t.Fatalf("loopback HTTP auth-proxy launch failed: rc=%d\n%s", r.rc, r.combined())
	}

	if !strings.Contains(r.stdout, "NONE=401 WRONG=401 ECHO=200 REDIR=302") {
		t.Fatalf("unexpected HTTP statuses:\n%s", r.stdout)
	}
	if !strings.Contains(r.stdout, "YOLO_SERVICE_DEMO_HTTP_PROXY_ENDPOINT=/run/yolo-services/demo-http-proxy.endpoint") {
		t.Errorf("missing endpoint env var in jail:\n%s", r.stdout)
	}

	// Verify header strip & host-derived injection at the upstream.
	mu.Lock()
	seen := echoSeen
	rec := gotEcho
	mu.Unlock()
	if !seen {
		t.Fatal("upstream /v1/echo was never called")
	}
	if rec.Authorization != "Bearer "+hostToken {
		t.Errorf("upstream Authorization = %q, want %q", rec.Authorization, "Bearer "+hostToken)
	}
	if rec.SpoofMe != "" {
		t.Errorf("upstream X-Spoof-Me = %q, want stripped", rec.SpoofMe)
	}
	if rec.Actor == "" || rec.Actor == "fake-actor" {
		t.Errorf("upstream X-Actor = %q, want host-derived actor (not spoofed)", rec.Actor)
	}
	wantProject := filepath.Base(dir)
	if rec.ScopeProject != wantProject {
		t.Errorf("upstream X-Scope-Project = %q, want %q", rec.ScopeProject, wantProject)
	}
	if rec.KeepMe != "kept-value" {
		t.Errorf("upstream X-Keep-Me = %q, want %q", rec.KeepMe, "kept-value")
	}

	// Verify redirect refusal: Location returned to jail, redirect target never contacted.
	redirHeaders, err := os.ReadFile(filepath.Join(dir, "redir.headers"))
	if err != nil {
		t.Fatalf("read redir.headers: %v", err)
	}
	if !strings.Contains(string(redirHeaders), redirectTarget.URL+"/stolen") {
		t.Errorf("redirect Location header missing:\n%s", redirHeaders)
	}
	if hits := redirectTargetHits.Load(); hits != 0 {
		t.Errorf("redirect target received %d hits, want 0", hits)
	}

	// Verify SSE chunks arrived and disconnect cancelled upstream request.
	sseOut, err := os.ReadFile(filepath.Join(dir, "sse.txt"))
	if err != nil {
		t.Fatalf("read sse.txt: %v", err)
	}
	if !strings.Contains(string(sseOut), "data: event-1") || !strings.Contains(string(sseOut), "data: event-2") {
		t.Errorf("SSE output missing streamed events:\n%s", sseOut)
	}
	select {
	case <-sseCancelled:
	case <-time.After(10 * time.Second):
		t.Fatal("upstream SSE request context was not cancelled after jail client disconnected")
	}

	// Verify coarse-ceiling disclosure (OQ-HP2) and non-leakage of token/path.
	launchOut := r.combined() + "\n" + launchLogOf(t, dir)
	wantDisclosure := "HTTP/SSE auth-proxy targeting " + upstream.URL + " with broad coarse-ceiling access"
	if !strings.Contains(launchOut, wantDisclosure) || !strings.Contains(launchOut, "OQ-HP2") {
		t.Errorf("launch output missing coarse-ceiling disclosure (%q):\n%s", wantDisclosure, launchOut)
	}
	if strings.Contains(launchOut, hostToken) {
		t.Errorf("host bearer token leaked into launch output")
	}
	if strings.Contains(launchOut, tokenPath) {
		t.Errorf("token_file path leaked into launch output")
	}
}

// TestHTTPAuthProxyHTTPS exercises an [http_proxy] loophole targeting an https://
// upstream with a narrowed route and HTTP method ceiling.
func TestHTTPAuthProxyHTTPS(t *testing.T) {
	requireJail(t)

	const hostToken = "httpauthproxy-https-host-secret-token"

	var pingAuth atomic.Value
	tlsUpstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/ping" {
			pingAuth.Store(r.Header.Get("Authorization"))
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("https-pong"))
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("unexpected"))
	}))
	t.Cleanup(tlsUpstream.Close)

	certPEM := pem.EncodeToMemory(&pem.Block{
		Type:  "CERTIFICATE",
		Bytes: tlsUpstream.Certificate().Raw,
	})
	if _, err := x509.ParseCertificate(tlsUpstream.Certificate().Raw); err != nil {
		t.Fatalf("parse test TLS cert: %v", err)
	}
	certFile := filepath.Join(t.TempDir(), "upstream-ca.pem")
	if err := os.WriteFile(certFile, certPEM, 0o644); err != nil {
		t.Fatalf("write certFile: %v", err)
	}

	tokenPath := writeFencedTokenFile(t, hostToken, 0o600)
	dir := writeWorkspaceTOML(t, "")
	writeUserTOML(t, fmt.Sprintf(`packs = ["local/demo-https-proxy"]

[allow."local/demo-https-proxy"]
url = %q
token_file = %q
allowed_routes = ["/v1/ping"]
allowed_methods = ["GET"]
`, tlsUpstream.URL, tokenPath))
	writeHTTPAuthProxyPack(t, "demo-https-proxy", "demo-https-proxy", "127.0.0.1:18312")

	script := `set -eu
python3 - "$DEMO_PROXY_URL" <<'PY'
import sys, time, urllib.parse, socket
u = urllib.parse.urlparse(sys.argv[1])
deadline = time.monotonic() + 15.0
while True:
    try:
        with socket.create_connection((u.hostname, u.port), timeout=0.5):
            break
    except OSError:
        if time.monotonic() >= deadline:
            raise
        time.sleep(0.05)
PY

get_ping=$(curl -sS -o /workspace/ping.txt -w '%{http_code}' \
  -H "Authorization: Bearer $YOLO_SERVICE_DEMO_HTTPS_PROXY_TOKEN" \
  "$DEMO_PROXY_URL/v1/ping")
post_ping=$(curl -sS -X POST -o /dev/null -w '%{http_code}' \
  -H "Authorization: Bearer $YOLO_SERVICE_DEMO_HTTPS_PROXY_TOKEN" \
  "$DEMO_PROXY_URL/v1/ping")
get_other=$(curl -sS -o /dev/null -w '%{http_code}' \
  -H "Authorization: Bearer $YOLO_SERVICE_DEMO_HTTPS_PROXY_TOKEN" \
  "$DEMO_PROXY_URL/v1/other")
echo "GET_PING=$get_ping POST_PING=$post_ping GET_OTHER=$get_other"
`
	r := runYolo(t, dir, script, withEnv("SSL_CERT_FILE="+certFile))
	if r.rc != 0 {
		t.Fatalf("HTTPS auth-proxy launch failed: rc=%d\n%s", r.rc, r.combined())
	}
	if !strings.Contains(r.stdout, "GET_PING=200 POST_PING=403 GET_OTHER=403") {
		t.Fatalf("unexpected HTTPS ceiling results:\n%s", r.stdout)
	}
	body, err := os.ReadFile(filepath.Join(dir, "ping.txt"))
	if err != nil || string(body) != "https-pong" {
		t.Fatalf("ping body = %q (%v), want %q", body, err, "https-pong")
	}
	if got, _ := pingAuth.Load().(string); got != "Bearer "+hostToken {
		t.Errorf("HTTPS upstream Authorization = %q, want %q", got, "Bearer "+hostToken)
	}

	launchOut := r.combined() + "\n" + launchLogOf(t, dir)
	wantNarrow := "HTTP/SSE auth-proxy targeting " + tlsUpstream.URL + " (routes: /v1/ping; methods: GET)"
	if !strings.Contains(launchOut, wantNarrow) {
		t.Errorf("launch output missing narrowed HTTPS disclosure (%q):\n%s", wantNarrow, launchOut)
	}
	if strings.Contains(launchOut, "broad coarse-ceiling access") {
		t.Errorf("narrowed ceiling should not report broad coarse-ceiling access:\n%s", launchOut)
	}
}

// TestHTTPAuthProxyFencedTokenFileRefusal verifies that fenced token_file violations
// (non-0600 mode and symlink) are refused on the host without contacting the upstream or
// leaking the token_file path or secret bytes, and that non-loopback plain http:// URLs
// are refused at config validation before launching.
func TestHTTPAuthProxyFencedTokenFileRefusal(t *testing.T) {
	requireJail(t)

	const hostToken = "httpauthproxy-fenced-secret-never-sent"

	var upstreamHits atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(upstream.Close)

	t.Run("bad-mode-0644", func(t *testing.T) {
		upstreamHits.Store(0)
		badModePath := writeFencedTokenFile(t, hostToken, 0o644)
		dir := writeWorkspaceTOML(t, "")
		writeUserTOML(t, fmt.Sprintf(`packs = ["local/demo-fenced-proxy"]

[allow."local/demo-fenced-proxy"]
url = %q
token_file = %q
`, upstream.URL, badModePath))
		writeHTTPAuthProxyPack(t, "demo-fenced-proxy", "demo-fenced-proxy", "127.0.0.1:18313")

		script := `set -eu
python3 - "$DEMO_PROXY_URL" <<'PY'
import sys, time, urllib.parse, socket
u = urllib.parse.urlparse(sys.argv[1])
deadline = time.monotonic() + 15.0
while True:
    try:
        with socket.create_connection((u.hostname, u.port), timeout=0.5):
            break
    except OSError:
        if time.monotonic() >= deadline:
            raise
        time.sleep(0.05)
PY
code=$(curl -sS -o /workspace/err.txt -w '%{http_code}' \
  -H "Authorization: Bearer $YOLO_SERVICE_DEMO_FENCED_PROXY_TOKEN" \
  "$DEMO_PROXY_URL/v1/test")
echo "CODE=$code"
`
		r := runYolo(t, dir, script)
		if r.rc != 0 {
			t.Fatalf("launch failed: rc=%d\n%s", r.rc, r.combined())
		}
		if !strings.Contains(r.stdout, "CODE=502") {
			t.Fatalf("expected 502 refusal for 0644 token_file, got:\n%s", r.stdout)
		}
		if hits := upstreamHits.Load(); hits != 0 {
			t.Errorf("upstream received %d requests despite 0644 token_file", hits)
		}
		errBody, _ := os.ReadFile(filepath.Join(dir, "err.txt"))
		if strings.Contains(string(errBody), badModePath) || strings.Contains(string(errBody), hostToken) {
			t.Errorf("error body leaked token_file path or secret: %q", errBody)
		}
	})

	t.Run("symlink-refused", func(t *testing.T) {
		upstreamHits.Store(0)
		realPath := writeFencedTokenFile(t, hostToken, 0o600)
		linkPath := filepath.Join(filepath.Dir(realPath), "token-link")
		if err := os.Symlink(realPath, linkPath); err != nil {
			t.Fatalf("symlink: %v", err)
		}
		dir := writeWorkspaceTOML(t, "")
		writeUserTOML(t, fmt.Sprintf(`packs = ["local/demo-fenced-proxy"]

[allow."local/demo-fenced-proxy"]
url = %q
token_file = %q
`, upstream.URL, linkPath))
		writeHTTPAuthProxyPack(t, "demo-fenced-proxy", "demo-fenced-proxy", "127.0.0.1:18313")

		script := `set -eu
python3 - "$DEMO_PROXY_URL" <<'PY'
import sys, time, urllib.parse, socket
u = urllib.parse.urlparse(sys.argv[1])
deadline = time.monotonic() + 15.0
while True:
    try:
        with socket.create_connection((u.hostname, u.port), timeout=0.5):
            break
    except OSError:
        if time.monotonic() >= deadline:
            raise
        time.sleep(0.05)
PY
code=$(curl -sS -o /workspace/err.txt -w '%{http_code}' \
  -H "Authorization: Bearer $YOLO_SERVICE_DEMO_FENCED_PROXY_TOKEN" \
  "$DEMO_PROXY_URL/v1/test")
echo "CODE=$code"
`
		r := runYolo(t, dir, script)
		if r.rc != 0 {
			t.Fatalf("launch failed: rc=%d\n%s", r.rc, r.combined())
		}
		if !strings.Contains(r.stdout, "CODE=502") {
			t.Fatalf("expected 502 refusal for symlink token_file, got:\n%s", r.stdout)
		}
		if hits := upstreamHits.Load(); hits != 0 {
			t.Errorf("upstream received %d requests despite symlink token_file", hits)
		}
		errBody, _ := os.ReadFile(filepath.Join(dir, "err.txt"))
		if strings.Contains(string(errBody), linkPath) || strings.Contains(string(errBody), realPath) || strings.Contains(string(errBody), hostToken) {
			t.Errorf("error body leaked symlink/target path or secret: %q", errBody)
		}
	})

	t.Run("non-loopback-http-refused", func(t *testing.T) {
		validPath := writeFencedTokenFile(t, hostToken, 0o600)
		dir := writeWorkspaceTOML(t, "")
		writeUserTOML(t, fmt.Sprintf(`packs = ["local/demo-fenced-proxy"]

[allow."local/demo-fenced-proxy"]
url = "http://api.example.com"
token_file = %q
`, validPath))
		writeHTTPAuthProxyPack(t, "demo-fenced-proxy", "demo-fenced-proxy", "127.0.0.1:18313")

		r := runYoloCLI(t, dir, "config", "check")
		if r.rc == 0 {
			t.Fatalf("expected yolo config check to refuse non-loopback plain http:// url, got rc=0:\n%s", r.combined())
		}
		if !strings.Contains(r.combined(), "https://") {
			t.Errorf("refusal should explain https:// requirement:\n%s", r.combined())
		}
	})
}
