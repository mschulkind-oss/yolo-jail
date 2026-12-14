package integration

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/svcendpoint"
)

// Exercise ordinary discovery in the actual jail startup path, not just the
// channel renderer. The upstream credential is synthetic and stays host-side.
func TestHTTPProxyClientEnvReachesConfinedShell(t *testing.T) {
	requireJail(t)
	hostToken, err := svcendpoint.NewToken()
	if err != nil {
		t.Fatal(err)
	}
	var accepted atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/probe" || r.Header.Get("Authorization") != "Bearer "+hostToken {
			http.Error(w, "wrong upstream authentication", http.StatusUnauthorized)
			return
		}
		accepted.Add(1)
		_, _ = fmt.Fprint(w, "authenticated")
	}))
	t.Cleanup(upstream.Close)
	tokenPath := writeFencedTokenFile(t, hostToken, 0o600)
	dir := writeWorkspaceTOML(t, "")
	writeUserTOML(t, fmt.Sprintf(`packs = ["local/shell-client-proxy"]

[allow."local/shell-client-proxy"]
url = %q
token_file = %q
always = ["use"]
`, upstream.URL, tokenPath))
	pack := writeHTTPAuthProxyPack(t, "shell-client-proxy", "shell-client-proxy", "127.0.0.1:18317")
	manifest := filepath.Join(pack, "loopholes", "shell-client-proxy", "loophole.toml")
	declaration, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatal(err)
	}
	// The existing no-grant proxy fixture needs an access description when we
	// declare a grant; keep that description at the manifest root.
	declaration = append([]byte("access = \"call the synthetic client proxy\"\n"), declaration...)
	declaration = append(declaration, []byte(`
[http_proxy.client_env]
url = "PROXY_CLIENT_URL"
token = "PROXY_CLIENT_TOKEN"

[[grants]]
kind = "use"
text = "Use the synthetic client proxy"
`)...)
	if err := os.WriteFile(manifest, declaration, 0o644); err != nil {
		t.Fatal(err)
	}

	// No profile, installing client, credential-file lookup, or special proxy mode.
	// Missing aliases fail before any request; a connection timeout is only a hang guard.
	r := runYolo(t, dir, `set -eu
python3 - <<'PY'
import os, urllib.request
url = os.environ["PROXY_CLIENT_URL"]
token = os.environ["PROXY_CLIENT_TOKEN"]
assert url == os.environ["DEMO_PROXY_URL"], "client URL differs from allocated adapter address"
assert len(token) == 64 and all(c in "0123456789abcdef" for c in token), "missing local caller capability"
request = urllib.request.Request(url + "/probe", headers={"Authorization": "Bearer " + token})
opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
with opener.open(request, timeout=30) as response:
    assert response.status == 200
    assert response.read() == b"authenticated"
print("ORDINARY_CLIENT_AUTH_OK")
PY`)
	if r.rc != 0 || !strings.Contains(r.stdout, "ORDINARY_CLIENT_AUTH_OK") {
		t.Fatalf("ordinary confined client failed (exit %d):\nstdout:\n%s\nstderr:\n%s", r.rc, r.stdout, r.stderr)
	}
	if got := accepted.Load(); got != 1 {
		t.Fatalf("upstream received %d authenticated client requests, want 1", got)
	}
	for _, forbidden := range []string{hostToken, tokenPath} {
		if strings.Contains(r.stdout+r.stderr, forbidden) {
			t.Fatal("host-only upstream credential or path leaked into launch output")
		}
	}
}
