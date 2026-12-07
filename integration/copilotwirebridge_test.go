package integration

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/copilotauth"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/wirebridged"
)

type copilotUpstreamRecord struct {
	seen          bool
	method        string
	path          string
	authorization string
	userAgent     string
	editorVersion string
	pluginVersion string
	integrationID string
	body          string
}

type forgedCopilotCredentials struct {
	githubToken  string
	copilotToken string
	statePath    string
}

func seedForgedCopilotCredentials(t *testing.T, apiBaseURL string) forgedCopilotCredentials {
	t.Helper()
	raw := make([]byte, 12)
	if _, err := rand.Read(raw); err != nil {
		t.Fatal(err)
	}
	nonce := hex.EncodeToString(raw)
	creds := forgedCopilotCredentials{
		githubToken:  "ghu_forged_copilot_host_secret_" + nonce,
		copilotToken: "tid=forged-copilot-api-token-" + nonce + ";exp=" + strconv.FormatInt(time.Now().Add(24*time.Hour).Unix(), 10),
	}
	stateDir := loopholes.StateDirFor(copilotauth.LoopholeName)
	if !strings.HasPrefix(stateDir, paths.GlobalStorage()+string(filepath.Separator)) {
		t.Fatalf("copilot broker state dir %s is not under private state dir %s", stateDir, paths.GlobalStorage())
	}
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatalf("mkdir copilot state dir: %v", err)
	}
	creds.statePath = filepath.Join(stateDir, copilotauth.StateFileName)
	state := copilotauth.State{
		Version:          copilotauth.StateVersion,
		GitHubToken:      creds.githubToken,
		CopilotToken:     creds.copilotToken,
		CopilotExpiresAt: time.Now().Add(24 * time.Hour).Unix(),
		APIBaseURL:       apiBaseURL,
		Generation:       1,
	}
	data, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(creds.statePath, data, 0o600); err != nil {
		t.Fatalf("write forged credentials.json: %v", err)
	}
	return creds
}

// TestCopilotWireBridgeEndToEndInJail exercises packs = ["pi", "copilot-auth"] end to end
// in a real container jail:
//   - only .mount-sentinel is mounted for copilot-auth-broker (credentials.json stays host-only);
//   - wire-bridge joins automatically via packs/copilot-auth's conditional needs (when_bins = ["pi"])
//     and serves /provider/github-copilot/* with YOLO_SERVICE_WIRE_BRIDGE_TOKEN caller-token auth;
//   - yolo-copilot-auth.js routes github-copilot through wire-bridge even when a stale
//     "github-copilot" entry exists in .pi-shared-credentials/auth.json.
func TestCopilotWireBridgeEndToEndInJail(t *testing.T) {
	requireJail(t)
	if rt := detectRuntime(); rt != "podman" || goruntime.GOOS != "linux" {
		t.Skipf("runs on podman on Linux (got %q on %s)", rt, goruntime.GOOS)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen host upstream stub: %v", err)
	}
	stubPort := ln.Addr().(*net.TCPAddr).Port
	var mu sync.Mutex
	var record copilotUpstreamRecord
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		raw, _ := io.ReadAll(req.Body)
		mu.Lock()
		record = copilotUpstreamRecord{
			seen:          true,
			method:        req.Method,
			path:          req.URL.Path,
			authorization: req.Header.Get("Authorization"),
			userAgent:     req.Header.Get("User-Agent"),
			editorVersion: req.Header.Get("Editor-Version"),
			pluginVersion: req.Header.Get("Editor-Plugin-Version"),
			integrationID: req.Header.Get("Copilot-Integration-Id"),
			body:          string(raw),
		}
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"chatcmpl-copilot-e2e","choices":[{"message":{"role":"assistant","content":"copilot wire-bridge e2e ok"}}]}`)
	})}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })

	dir := writeProject(t, `{}`)
	packHome(t, `{
		"packs": ["pi", "copilot-auth"],
		"network": {"forward_host_ports": [`+strconv.Itoa(stubPort)+`]}
	}`)
	macArchivePrivateState(t)

	forged := seedForgedCopilotCredentials(t, "http://127.0.0.1:"+strconv.Itoa(stubPort))

	// Seed a stale "github-copilot" OAuth entry in .pi-shared-credentials/auth.json.
	// yolo-copilot-auth.js must defeat it and route through wire-bridge.
	sharedCredsDir := filepath.Join(paths.GlobalHome(), ".pi-shared-credentials")
	if err := os.MkdirAll(sharedCredsDir, 0o700); err != nil {
		t.Fatalf("mkdir .pi-shared-credentials: %v", err)
	}
	staleAuth := map[string]any{
		"github-copilot": map[string]any{
			"type":          "oauth",
			"refresh":       "ghu_stale_legacy_secret",
			"access":        "tid=stale;exp=1;proxy-ep=proxy.stale.invalid",
			"expires":       1,
			"enterpriseUrl": "stale.invalid",
		},
	}
	staleBytes, err := json.Marshal(staleAuth)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sharedCredsDir, "auth.json"), staleBytes, 0o600); err != nil {
		t.Fatalf("write stale .pi-shared-credentials/auth.json: %v", err)
	}

	script := `set -eu
# 1. Confirm credentials.json never crosses into the jail: copilot-auth-broker has no
#    [jail_daemon] so nothing from its host state dir is mounted, and even if the dir
#    existed only .mount-sentinel could appear (never credentials.json or refresh.lock).
state_dir="/var/lib/yolo-jail/loopholes/copilot-auth-broker"
if [ -d "$state_dir" ]; then
  entries=$(ls -A "$state_dir" | tr '\n' ',')
  echo "STATE_ENTRIES=$entries"
else
  echo "STATE_ENTRIES=unmounted"
fi
[ ! -e "$state_dir/credentials.json" ] && echo "HOST_CREDS_ABSENT=yes"
[ ! -e "$state_dir/refresh.lock" ] && echo "HOST_LOCK_ABSENT=yes"

# 2. Confirm wire-bridge joined and exported bridge URL + caller token.
echo "BRIDGE_URL=${YOLO_PI_COPILOT_BRIDGE_URL:-}"
[ -n "${YOLO_SERVICE_WIRE_BRIDGE_TOKEN:-}" ] && echo "CALLER_TOKEN_SET=yes"

# Wait for forward_host_ports listener to be ready before sending upstream-bound calls.
for i in $(seq 1 50); do (exec 3<>/dev/tcp/127.0.0.1/` + strconv.Itoa(stubPort) + `) 2>/dev/null && break; sleep 0.1; done

# 3. Confirm caller-token enforcement (missing and wrong tokens rejected with 401).
hdr_file=$(mktemp)
unauth_code=$(curl -sS --max-time 30 -D "$hdr_file" -o /dev/null -w '%{http_code}' \
  -X POST "$YOLO_PI_COPILOT_BRIDGE_URL/chat/completions" \
  -H 'content-type: application/json' \
  -d '{"model":"gpt-4o","messages":[{"role":"user","content":"no token"}]}')
echo "UNAUTH_CODE=$unauth_code"
grep -qi '^www-authenticate:.*Bearer realm="wire-bridge"' "$hdr_file" && echo "WWW_AUTH_OK=yes"

wrong_code=$(curl -sS --max-time 30 -o /dev/null -w '%{http_code}' \
  -X POST "$YOLO_PI_COPILOT_BRIDGE_URL/chat/completions" \
  -H 'content-type: application/json' \
  -H 'Authorization: Bearer wrong-caller-token' \
  -d '{"model":"gpt-4o","messages":[{"role":"user","content":"wrong token"}]}')
echo "WRONG_TOKEN_CODE=$wrong_code"

# 4. Confirm stale auth.json is present at ~/.pi/agent/auth.json and yolo-copilot-auth.js
#    defeats it and routes github-copilot through wire-bridge.
node --input-type=module -e '
import assert from "node:assert/strict";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { pathToFileURL } from "node:url";

const home = os.homedir();
const authJsonPath = path.join(home, ".pi", "agent", "auth.json");
const authData = JSON.parse(fs.readFileSync(authJsonPath, "utf8"));
assert.equal(authData["github-copilot"]?.refresh, "ghu_stale_legacy_secret", "stale auth.json must be visible at ~/.pi/agent/auth.json");

const extPath = path.join(home, ".pi", "agent", "extensions", "yolo-copilot-auth.js");
const mod = await import(pathToFileURL(extPath).href);
const registered = [];
await mod.default({ registerProvider: (id, cfg) => registered.push([id, cfg]) });
assert.equal(registered.length, 1, "yolo-copilot-auth.js must register github-copilot");
const [id, cfg] = registered[0];
assert.equal(id, "github-copilot");
assert.equal(cfg.baseUrl, process.env.YOLO_PI_COPILOT_BRIDGE_URL);
assert.equal(cfg.apiKey, process.env.YOLO_SERVICE_WIRE_BRIDGE_TOKEN);
assert.equal(cfg.oauth.getApiKey(authData["github-copilot"]), process.env.YOLO_SERVICE_WIRE_BRIDGE_TOKEN);
const preserved = await cfg.oauth.refreshToken(authData["github-copilot"]);
assert.deepEqual(preserved, authData["github-copilot"], "refreshToken must preserve existing auth.json entry untouched");
const synthesized = await cfg.oauth.refreshToken(undefined);
assert.equal(synthesized.access, process.env.YOLO_SERVICE_WIRE_BRIDGE_TOKEN);
const modified = cfg.oauth.modifyModels([{ id: "gpt-4o", baseUrl: "https://api.stale.invalid" }]);
assert.equal(modified[0].baseUrl, process.env.YOLO_PI_COPILOT_BRIDGE_URL);

const resp = await fetch(cfg.baseUrl + "/chat/completions", {
  method: "POST",
  headers: {
    "Content-Type": "application/json",
    "Authorization": "Bearer " + cfg.apiKey,
  },
  body: JSON.stringify({
    model: "gpt-4o",
    messages: [{ role: "user", content: "hello from yolo-copilot-auth.js" }],
  }),
});
assert.equal(resp.status, 200, "expected HTTP 200 from wire-bridge, got " + resp.status);
const body = await resp.json();
assert.equal(body.choices?.[0]?.message?.content, "copilot wire-bridge e2e ok");
console.log("EXTENSION_E2E=ok");
'
`
	r := runYolo(t, dir, script, withEnv("YOLO_NO_AUTO_IMAGE_REAP=1"))
	if r.rc != 0 {
		t.Fatalf("pi+copilot-auth jail launch failed: rc %d\n%s", r.rc, r.combined())
	}

	if got := kvLine(r.stdout, "STATE_ENTRIES"); got != "unmounted" && got != ".mount-sentinel," {
		t.Errorf("copilot-auth-broker state dir entries = %q, want unmounted or ONLY .mount-sentinel", got)
	}
	if got := kvLine(r.stdout, "HOST_CREDS_ABSENT"); got != "yes" {
		t.Errorf("credentials.json must not exist inside the jail (HOST_CREDS_ABSENT=%q)", got)
	}
	if got := kvLine(r.stdout, "HOST_LOCK_ABSENT"); got != "yes" {
		t.Errorf("refresh.lock must not exist inside the jail (HOST_LOCK_ABSENT=%q)", got)
	}
	bridgeURL := kvLine(r.stdout, "BRIDGE_URL")
	if p := servedURLProblem(bridgeURL, wirebridged.DefaultViaListenAddr, wirebridged.CopilotRoutePrefix, inContainer()); p != "" {
		t.Errorf("YOLO_PI_COPILOT_BRIDGE_URL is %s", p)
	}
	if got := kvLine(r.stdout, "CALLER_TOKEN_SET"); got != "yes" {
		t.Errorf("YOLO_SERVICE_WIRE_BRIDGE_TOKEN not set in jail")
	}
	if got := kvLine(r.stdout, "UNAUTH_CODE"); got != "401" {
		t.Errorf("unauthenticated request returned HTTP %q, want 401", got)
	}
	if got := kvLine(r.stdout, "WWW_AUTH_OK"); got != "yes" {
		t.Errorf("401 response missing WWW-Authenticate: Bearer realm=\"wire-bridge\"")
	}
	if got := kvLine(r.stdout, "WRONG_TOKEN_CODE"); got != "401" {
		t.Errorf("wrong caller token returned HTTP %q, want 401", got)
	}
	if got := kvLine(r.stdout, "EXTENSION_E2E"); got != "ok" {
		t.Errorf("yolo-copilot-auth.js end-to-end check did not succeed:\n%s", r.combined())
	}

	mu.Lock()
	up := record
	mu.Unlock()
	if !up.seen {
		t.Fatalf("host upstream stub was never called")
	}
	if up.method != http.MethodPost || up.path != "/chat/completions" {
		t.Errorf("upstream got %s %q, want POST /chat/completions", up.method, up.path)
	}
	if up.authorization != "Bearer "+forged.copilotToken {
		t.Errorf("upstream Authorization did not carry the brokered Copilot token")
	}
	if strings.Contains(up.authorization, forged.githubToken) || strings.Contains(up.authorization, "ghu_stale_legacy_secret") {
		t.Errorf("a long-lived GitHub OAuth token leaked into upstream Authorization")
	}
	if up.userAgent != copilotauth.CopilotHeaders["User-Agent"] ||
		up.editorVersion != copilotauth.CopilotHeaders["Editor-Version"] ||
		up.pluginVersion != copilotauth.CopilotHeaders["Editor-Plugin-Version"] ||
		up.integrationID != copilotauth.CopilotHeaders["Copilot-Integration-Id"] {
		t.Errorf("upstream COPILOT_HEADERS mismatch: ua=%q editor=%q plugin=%q id=%q",
			up.userAgent, up.editorVersion, up.pluginVersion, up.integrationID)
	}
	if !strings.Contains(up.body, "hello from yolo-copilot-auth.js") {
		t.Errorf("upstream body = %q, want request payload from extension", up.body)
	}
	if strings.Contains(r.combined(), forged.githubToken) || strings.Contains(r.combined(), forged.copilotToken) {
		t.Errorf("forged secret appeared verbatim in launch output")
	}
	stepSummary(t, fmt.Sprintf("### Copilot wire-bridge in-jail e2e: %s -> %s %s", bridgeURL, up.method, up.path))
}

// TestHostPiWithCopilotAuthStartsBrokerAndWireBridgeAndWritesZeroFiles exercises
// `yolo host -- pi` with packs = ["pi", "copilot-auth"] end to end:
//   - starts the per-launch copilot-auth-broker host daemon and wire-bridge host half;
//   - exports YOLO_PI_COPILOT_BRIDGE_URL (ephemeral loopback port) and
//     YOLO_SERVICE_WIRE_BRIDGE_TOKEN to pi;
//   - enforces caller-token auth and proxies /provider/github-copilot/chat/completions
//     upstream with the brokered Copilot token and COPILOT_HEADERS;
//   - writes zero files under the host ~/.pi/agent directory (HS-D31);
//   - stops both daemons cleanly when pi exits.
func TestHostPiWithCopilotAuthStartsBrokerAndWireBridgeAndWritesZeroFiles(t *testing.T) {
	requireJail(t)

	var mu sync.Mutex
	var record copilotUpstreamRecord
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		raw, _ := io.ReadAll(req.Body)
		mu.Lock()
		record = copilotUpstreamRecord{
			seen:          true,
			method:        req.Method,
			path:          req.URL.Path,
			authorization: req.Header.Get("Authorization"),
			userAgent:     req.Header.Get("User-Agent"),
			editorVersion: req.Header.Get("Editor-Version"),
			pluginVersion: req.Header.Get("Editor-Plugin-Version"),
			integrationID: req.Header.Get("Copilot-Integration-Id"),
			body:          string(raw),
		}
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"chatcmpl-host-e2e","choices":[{"message":{"role":"assistant","content":"host copilot bridge ok"}}]}`)
	}))
	t.Cleanup(upstream.Close)

	dir := writeProject(t, `{}`)
	packHome(t, `{
		"packs": ["pi", "copilot-auth"],
		"host_management": "own",
		"host_apply_on_launch": false,
		"host_floor": false
	}`)
	macArchivePrivateState(t)

	forged := seedForgedCopilotCredentials(t, upstream.URL)

	home := os.Getenv("HOME")
	piAgentDir := filepath.Join(home, ".pi", "agent")
	if err := os.MkdirAll(piAgentDir, 0o755); err != nil {
		t.Fatalf("mkdir host ~/.pi/agent: %v", err)
	}

	// Stand-in pi on PATH (no real agent CLI runs in automated tests).
	binDir := filepath.Join(t.TempDir(), "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	piScript := `#!/bin/sh
set -eu
[ "${1:-}" = update ] && exit 0
echo "BRIDGE_URL=${YOLO_PI_COPILOT_BRIDGE_URL:-}"
[ -n "${YOLO_SERVICE_WIRE_BRIDGE_TOKEN:-}" ] && echo "CALLER_TOKEN_SET=yes"
unauth=$(curl -sS --max-time 30 -o /dev/null -w '%{http_code}' \
  -X POST "$YOLO_PI_COPILOT_BRIDGE_URL/chat/completions" \
  -H 'content-type: application/json' \
  -d '{"model":"gpt-4o","messages":[{"role":"user","content":"unauth"}]}')
echo "UNAUTH_CODE=$unauth"
auth=$(curl -sS --max-time 30 -o "$PWD/host-copilot-resp.json" -w '%{http_code}' \
  -X POST "$YOLO_PI_COPILOT_BRIDGE_URL/chat/completions" \
  -H 'content-type: application/json' \
  -H "Authorization: Bearer $YOLO_SERVICE_WIRE_BRIDGE_TOKEN" \
  -d '{"model":"gpt-4o","messages":[{"role":"user","content":"hello host copilot"}]}')
echo "AUTH_CODE=$auth"
`
	if err := os.WriteFile(filepath.Join(binDir, "pi"), []byte(piScript), 0o755); err != nil {
		t.Fatal(err)
	}

	r := runCommand(t, dir, []string{"host", "--", "pi"}, withEnv(
		"YOLO_VERSION=",
		"PI_CODING_AGENT_DIR=",
		"PATH="+binDir+string(os.PathListSeparator)+os.Getenv("PATH"),
		wirebridged.CopilotBridgeURLEnv+"=",
		"YOLO_SERVICE_WIRE_BRIDGE_TOKEN=",
	))
	if r.rc != 0 {
		t.Fatalf("yolo host -- pi failed: rc %d\n%s", r.rc, r.combined())
	}

	bridgeURL := kvLine(r.stdout, "BRIDGE_URL")
	u, err := url.Parse(bridgeURL)
	if err != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" || u.Host == wirebridged.DefaultViaListenAddr || u.Path != wirebridged.CopilotRoutePrefix {
		t.Fatalf("BRIDGE_URL = %q, want http://127.0.0.1:<ephemeral>%s", bridgeURL, wirebridged.CopilotRoutePrefix)
	}
	if got := kvLine(r.stdout, "CALLER_TOKEN_SET"); got != "yes" {
		t.Errorf("YOLO_SERVICE_WIRE_BRIDGE_TOKEN not set for host pi")
	}
	if got := kvLine(r.stdout, "UNAUTH_CODE"); got != "401" {
		t.Errorf("host unauthenticated request returned HTTP %q, want 401", got)
	}
	if got := kvLine(r.stdout, "AUTH_CODE"); got != "200" {
		t.Errorf("host authenticated request returned HTTP %q, want 200\n%s", got, r.combined())
	}

	respRaw, err := os.ReadFile(filepath.Join(dir, "host-copilot-resp.json"))
	if err != nil {
		t.Fatalf("read host-copilot-resp.json: %v", err)
	}
	if !strings.Contains(string(respRaw), "host copilot bridge ok") {
		t.Errorf("host response = %s, want stub message", respRaw)
	}

	mu.Lock()
	up := record
	mu.Unlock()
	if !up.seen {
		t.Fatalf("host upstream stub was never called")
	}
	if up.method != http.MethodPost || up.path != "/chat/completions" {
		t.Errorf("upstream got %s %q, want POST /chat/completions", up.method, up.path)
	}
	if up.authorization != "Bearer "+forged.copilotToken {
		t.Errorf("upstream Authorization did not carry the brokered Copilot token")
	}
	if strings.Contains(up.authorization, forged.githubToken) {
		t.Errorf("long-lived github_token leaked into upstream Authorization")
	}
	if up.userAgent != copilotauth.CopilotHeaders["User-Agent"] ||
		up.editorVersion != copilotauth.CopilotHeaders["Editor-Version"] ||
		up.pluginVersion != copilotauth.CopilotHeaders["Editor-Plugin-Version"] ||
		up.integrationID != copilotauth.CopilotHeaders["Copilot-Integration-Id"] {
		t.Errorf("upstream COPILOT_HEADERS mismatch: ua=%q editor=%q plugin=%q id=%q",
			up.userAgent, up.editorVersion, up.pluginVersion, up.integrationID)
	}

	// HS-D31: zero files written under host ~/.pi/agent. On a real host (not in-jail),
	// prepareHostSessionHomes legitimately creates empty declared shared directories
	// (packs/pi/pack.toml session_homes) so the session home's symlinks resolve, but must
	// never write any file or unexpected directory under ~/.pi/agent.
	allowedSharedDirs := map[string]bool{
		"agents":   true,
		"bin":      true,
		"git":      true,
		"npm":      true,
		"sessions": true,
		"tools":    true,
	}
	if err := filepath.WalkDir(piAgentDir, func(p string, d os.DirEntry, werr error) error {
		if werr != nil {
			return werr
		}
		if p == piAgentDir {
			return nil
		}
		rel, rerr := filepath.Rel(piAgentDir, p)
		if rerr != nil {
			return rerr
		}
		if d.IsDir() && allowedSharedDirs[rel] {
			return nil
		}
		t.Errorf("HS-D31 violation: yolo host -- pi created unexpected entry %q (dir=%v) under %s", rel, d.IsDir(), piAgentDir)
		return nil
	}); err != nil {
		t.Fatalf("walk host ~/.pi/agent: %v", err)
	}

	if strings.Contains(r.combined(), forged.githubToken) || strings.Contains(r.combined(), forged.copilotToken) {
		t.Errorf("forged secret appeared verbatim in yolo host output")
	}

	// wire-bridge listener must be closed after pi exits.
	if c, derr := net.DialTimeout("tcp", u.Host, 100*time.Millisecond); derr == nil {
		_ = c.Close()
		t.Errorf("wire-bridge host listener at %s remained open after yolo host -- pi exited", u.Host)
	}
	if goruntime.GOOS == "linux" {
		if left := awaitHomeHostDaemons(home, homeDaemonBound); len(left) > 0 {
			t.Errorf("host daemons for test HOME outlived yolo host -- pi: %s", strings.Join(left, ", "))
		}
	}
	stepSummary(t, fmt.Sprintf("### Copilot wire-bridge yolo host e2e: %s (0 files under ~/.pi/agent)", bridgeURL))
}
