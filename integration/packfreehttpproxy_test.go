package integration

// packfreehttpproxy_test.go is the container tier of pack-free [http_proxy.<name>] and
// [requests.http_proxy.<name>] (docs/design/pack-free-http-proxy.md, PFHP-D1..PFHP-D8). The unit
// tiers pin the resolver and the launch synthesis against fixtures; only a real launch shows the
// pieces joined: what the user config grants is what the granted jail sees, what the host proxy
// injects and strips is what the upstream receives, and what a non-granted jail is never told
// about is absent from that jail. Every assertion reads what the JAIL, the UPSTREAM, or the
// status document shows, never a message's wording alone.
//
// No pack is written: packs = [] in every fixture, so the only declaration is the user-scope
// [http_proxy.<name>] table (PFHP-D1) and, for the two-layer case, the workspace's
// [requests.http_proxy.<name>] opt-in.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// pfhpListen is the jail-side loopback address the granted proxy claims. It is distinct from every
// other integration fixture's listen port (httpauthproxy_test.go uses 18311, httpproxyclientenv_test.go
// 18317), so two launches in one run never collide on it.
const pfhpListen = "127.0.0.1:18320"

// pfhpEcho is what the upstream stub recorded about the last request it received.
type pfhpEcho struct {
	Method        string
	Path          string
	Authorization string
	SpoofMe       string
	ScopeProject  string
}

// pfhpUpstream is a host-loopback HTTP stub standing in for LiteLLM. It serves the two routes the
// tests name and records the headers the proxy forwarded, so a test can assert what the upstream
// received rather than what the jail sent.
type pfhpUpstream struct {
	srv  *httptest.Server
	mu   sync.Mutex
	last pfhpEcho
	seen bool
}

func newPFHPUpstream(t *testing.T) *pfhpUpstream {
	t.Helper()
	u := &pfhpUpstream{}
	u.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u.mu.Lock()
		u.last = pfhpEcho{
			Method:        r.Method,
			Path:          r.URL.Path,
			Authorization: r.Header.Get("Authorization"),
			SpoofMe:       r.Header.Get("X-Spoof-Me"),
			ScopeProject:  r.Header.Get("X-Scope-Project"),
		}
		u.seen = true
		u.mu.Unlock()
		switch r.URL.Path {
		case "/v1/audio/speech", "/v1/models":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = fmt.Fprint(w, `{"ok":true}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(u.srv.Close)
	return u
}

func (u *pfhpUpstream) echo() (pfhpEcho, bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.last, u.seen
}

// pfhpWaitListen is the jail-side readiness probe shared by the scripts below: an event-driven TCP
// connect loop on $LITELLM_TTS_URL, never a fixed sleep.
const pfhpWaitListen = `python3 - "$LITELLM_TTS_URL" <<'PY'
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
`

// pfhpTOMLList renders a TOML array of basic strings for the fixtures.
func pfhpTOMLList(items ...string) string {
	q := make([]string, len(items))
	for i, s := range items {
		q[i] = fmt.Sprintf("%q", s)
	}
	return "[" + strings.Join(q, ", ") + "]"
}

// pfhpCanonicalWorkspace is the canonical host path a workspace is named by in user config. The
// workspace is minted under t.TempDir(), which is a symlink on macOS (/var -> /private/var), so the
// resolved path is what the config must carry to match.
func pfhpCanonicalWorkspace(t *testing.T, dir string) string {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatalf("EvalSymlinks(%s): %v", dir, err)
	}
	return resolved
}

// pfhpStatusDoc is the subset of `yolo loopholes status --format json` the status test reads.
type pfhpStatusDoc struct {
	HTTPProxies []struct {
		Name     string `json:"name"`
		Standing string `json:"standing"`
		Granted  bool   `json:"granted"`
		Listen   string `json:"listen"`
	} `json:"http_proxies"`
}

// TestPackFreeHTTPProxyDirectTargetingAndZeroFootprint launches a granted workspace and a
// non-granted workspace with no pack at all. The granted workspace is targeted directly by user
// config (workspaces = [...]), so it needs no workspace opt-in and no launch-gate prompt (OQ-PFHP1).
// The granted jail must see the env export, reach the upstream with the host-fenced bearer injected
// and the spoofed headers stripped or overwritten, and get 403 out of the ceiling. The non-granted
// jail must have no env var, no .endpoint, and a refused connection on the listen address (PFHP-D6).
func TestPackFreeHTTPProxyDirectTargetingAndZeroFootprint(t *testing.T) {
	requireJail(t)

	const hostToken = "pfhp-direct-host-secret-token"
	upstream := newPFHPUpstream(t)
	tokenPath := writeFencedTokenFile(t, hostToken, 0o600)

	granted := writeWorkspaceTOML(t, "")
	other := writeWorkspaceTOML(t, "")
	grantedCanon := pfhpCanonicalWorkspace(t, granted)

	writeUserTOML(t, fmt.Sprintf(`packs = []

[http_proxy.litellm-tts]
url = %q
token_file = %q
listen = %q
env = "LITELLM_TTS_URL"
allowed_routes = %s
allowed_methods = %s
workspaces = %s
strip_headers = ["X-Spoof-Me"]

[http_proxy.litellm-tts.inject_headers]
"X-Scope-Project" = "{workspace_name}"
`, upstream.srv.URL, tokenPath, pfhpListen,
		pfhpTOMLList("/v1/audio/speech"), pfhpTOMLList("POST"), pfhpTOMLList(grantedCanon)))

	grantedScript := `set -u
` + pfhpWaitListen + `
echo "ENV=$LITELLM_TTS_URL"
ok=$(curl -sS -o /workspace/ok.json -w '%{http_code}' -X POST \
  -H 'Content-Type: application/json' \
  -H 'X-Spoof-Me: evil' -H 'X-Scope-Project: spoofed-project' \
  -d '{"input":"hi"}' "$LITELLM_TTS_URL/v1/audio/speech")
bad_route=$(curl -sS -o /dev/null -w '%{http_code}' -X POST "$LITELLM_TTS_URL/v1/models")
bad_method=$(curl -sS -o /dev/null -w '%{http_code}' "$LITELLM_TTS_URL/v1/audio/speech")
echo "OK=$ok BADROUTE=$bad_route BADMETHOD=$bad_method"
`
	r := runYolo(t, granted, grantedScript)
	if r.rc != 0 {
		t.Fatalf("granted launch failed: rc=%d\n%s", r.rc, r.combined())
	}
	if !strings.Contains(r.stdout, "ENV=http://"+pfhpListen) {
		t.Errorf("granted jail LITELLM_TTS_URL is not http://%s:\n%s", pfhpListen, r.stdout)
	}
	if !strings.Contains(r.stdout, "OK=200 BADROUTE=403 BADMETHOD=403") {
		t.Fatalf("unexpected statuses in granted jail (want OK=200 BADROUTE=403 BADMETHOD=403):\n%s", r.stdout)
	}

	echo, seen := upstream.echo()
	if !seen {
		t.Fatal("upstream was never reached from the granted jail")
	}
	if echo.Authorization != "Bearer "+hostToken {
		t.Errorf("upstream Authorization = %q, want the host-fenced bearer", echo.Authorization)
	}
	if echo.SpoofMe != "" {
		t.Errorf("upstream X-Spoof-Me = %q, want stripped", echo.SpoofMe)
	}
	if echo.ScopeProject != filepath.Base(granted) {
		t.Errorf("upstream X-Scope-Project = %q, want host-derived %q (not the jail's spoof)", echo.ScopeProject, filepath.Base(granted))
	}

	// The non-granted jail: no env var, no .endpoint, and nothing listening on the granted listen.
	otherScript := `set -u
echo "ENV=${LITELLM_TTS_URL-unset}"
if test -e /run/yolo-services/litellm-tts.endpoint; then echo ENDPOINT=present; else echo ENDPOINT=absent; fi
curl -sS -m 5 -o /dev/null "http://` + pfhpListen + `/v1/audio/speech" 2>/dev/null
echo "CONNECT_RC=$?"
`
	ro := runYolo(t, other, otherScript)
	if ro.rc != 0 {
		t.Fatalf("non-granted launch failed: rc=%d\n%s", ro.rc, ro.combined())
	}
	if !strings.Contains(ro.stdout, "ENV=unset") {
		t.Errorf("non-granted jail exports LITELLM_TTS_URL (PFHP-D6):\n%s", ro.stdout)
	}
	if !strings.Contains(ro.stdout, "ENDPOINT=absent") {
		t.Errorf("non-granted jail has a litellm-tts .endpoint (PFHP-D6):\n%s", ro.stdout)
	}
	// curl exit 7 is "failed to connect": the listen address is not served in that jail.
	if !strings.Contains(ro.stdout, "CONNECT_RC=7") {
		t.Errorf("non-granted jail reached %s, want connection refused (curl rc 7):\n%s", pfhpListen, ro.stdout)
	}
	if strings.Contains(ro.combined(), hostToken) {
		t.Errorf("host bearer token leaked into launch output")
	}
}

// TestPackFreeHTTPProxyTwoLayerOnRequestNarrowing launches with on_request = true in user config and a
// [requests.http_proxy.<name>] opt-in in yolo-jail.toml that narrows routes and methods within the user
// ceiling. The narrowed route and method must succeed; a route still inside the parent ceiling but
// outside the workspace narrowing, and a method the workspace dropped, must be 403 (OQ-PFHP1, OQ-PFHP2,
// PFHP-D7).
func TestPackFreeHTTPProxyTwoLayerOnRequestNarrowing(t *testing.T) {
	requireJail(t)

	const hostToken = "pfhp-two-layer-host-secret-token"
	upstream := newPFHPUpstream(t)
	tokenPath := writeFencedTokenFile(t, hostToken, 0o600)

	ws := writeWorkspaceTOML(t, `[requests.http_proxy.litellm-tts]
allowed_routes = ["/v1/audio/speech"]
allowed_methods = ["POST"]
`)

	writeUserTOML(t, fmt.Sprintf(`packs = []

[http_proxy.litellm-tts]
url = %q
token_file = %q
listen = %q
env = "LITELLM_TTS_URL"
allowed_routes = %s
allowed_methods = %s
on_request = true
`, upstream.srv.URL, tokenPath, pfhpListen,
		pfhpTOMLList("/v1/audio/speech", "/v1/models"), pfhpTOMLList("GET", "POST")))

	script := `set -u
` + pfhpWaitListen + `
narrow_ok=$(curl -sS -o /dev/null -w '%{http_code}' -X POST \
  -H 'Content-Type: application/json' -d '{"input":"hi"}' "$LITELLM_TTS_URL/v1/audio/speech")
parent_only_route=$(curl -sS -o /dev/null -w '%{http_code}' -X POST "$LITELLM_TTS_URL/v1/models")
parent_only_method=$(curl -sS -o /dev/null -w '%{http_code}' "$LITELLM_TTS_URL/v1/audio/speech")
echo "NARROW=$narrow_ok ROUTE=$parent_only_route METHOD=$parent_only_method"
`
	r := runYolo(t, ws, script)
	if r.rc != 0 {
		t.Fatalf("two-layer launch failed: rc=%d\n%s", r.rc, r.combined())
	}
	if !strings.Contains(r.stdout, "NARROW=200 ROUTE=403 METHOD=403") {
		t.Fatalf("unexpected statuses (want NARROW=200 ROUTE=403 METHOD=403):\n%s", r.stdout)
	}
	if echo, seen := upstream.echo(); !seen || echo.Path != "/v1/audio/speech" {
		t.Errorf("upstream last request = %+v (seen=%v), want the narrowed /v1/audio/speech", echo, seen)
	}
}

// TestPackFreeHTTPProxyFencedTokenRefusalAndStatus covers the host-fenced token boundary (PFHP-D2) at
// the two places it can leak: launch and status. A 0644 token_file and a symlinked token_file must each
// refuse the launch before any container runs (the marker the script would write is absent), and the
// refusal must not print the token bytes. Then `yolo loopholes status --format json` must report the
// granted proxy active and the other workspace's proxy skipped, without printing the token bytes.
func TestPackFreeHTTPProxyFencedTokenRefusalAndStatus(t *testing.T) {
	requireJail(t)

	const hostToken = "pfhp-fenced-host-secret-token"
	upstream := newPFHPUpstream(t)

	refuse := func(t *testing.T, name, tokenPath string) {
		t.Helper()
		ws := writeWorkspaceTOML(t, "")
		writeUserTOML(t, fmt.Sprintf(`packs = []

[http_proxy.litellm-tts]
url = %q
token_file = %q
listen = %q
env = "LITELLM_TTS_URL"
workspaces = %s
`, upstream.srv.URL, tokenPath, pfhpListen, pfhpTOMLList(pfhpCanonicalWorkspace(t, ws))))
		r := runYolo(t, ws, `touch /workspace/started`)
		if r.rc == 0 {
			t.Fatalf("%s: launch with an unfenced token_file succeeded, want refusal:\n%s", name, r.combined())
		}
		if _, err := os.Stat(filepath.Join(ws, "started")); err == nil {
			t.Errorf("%s: the jail started despite the refused token_file (PFHP-D2)", name)
		}
		if strings.Contains(r.combined(), hostToken) {
			t.Errorf("%s: host bearer token leaked into refusal output", name)
		}
	}

	t.Run("mode0644", func(t *testing.T) {
		refuse(t, "0644", writeFencedTokenFile(t, hostToken, 0o644))
	})

	t.Run("symlink", func(t *testing.T) {
		target := writeFencedTokenFile(t, hostToken, 0o600)
		link := filepath.Join(filepath.Dir(target), "linked.token")
		if err := os.Symlink(target, link); err != nil {
			t.Fatalf("symlink token_file: %v", err)
		}
		refuse(t, "symlink", link)
	})

	t.Run("status", func(t *testing.T) {
		tokenPath := writeFencedTokenFile(t, hostToken, 0o600)
		granted := writeWorkspaceTOML(t, "")
		other := writeWorkspaceTOML(t, "")
		writeUserTOML(t, fmt.Sprintf(`packs = []

[http_proxy.litellm-tts]
url = %q
token_file = %q
listen = %q
workspaces = %s

[http_proxy.other-svc]
url = %q
token_file = %q
listen = "127.0.0.1:18321"
workspaces = %s
`, upstream.srv.URL, tokenPath, pfhpListen, pfhpTOMLList(pfhpCanonicalWorkspace(t, granted)),
			upstream.srv.URL, tokenPath, pfhpTOMLList(pfhpCanonicalWorkspace(t, other))))

		r := runYoloCLI(t, granted, "loopholes", "status", "--format", "json")
		if strings.Contains(r.combined(), hostToken) {
			t.Fatalf("yolo loopholes status leaked token bytes:\n%s", r.combined())
		}
		var doc pfhpStatusDoc
		if err := json.Unmarshal([]byte(r.stdout), &doc); err != nil {
			t.Fatalf("parse status json: %v\n%s", err, r.combined())
		}
		standings := map[string]string{}
		for _, p := range doc.HTTPProxies {
			standings[p.Name] = p.Standing
		}
		if standings["litellm-tts"] != "active" {
			t.Errorf("litellm-tts standing = %q, want active; doc=%+v", standings["litellm-tts"], doc)
		}
		if standings["other-svc"] != "skipped" {
			t.Errorf("other-svc standing = %q, want skipped; doc=%+v", standings["other-svc"], doc)
		}
	})
}
