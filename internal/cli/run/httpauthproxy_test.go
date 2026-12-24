package run

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
	"github.com/mschulkind-oss/yolo-jail/internal/svcendpoint"
)

func httpProxyTestLoophole(t *testing.T, name, urlStr, tokenFile string) *loopholes.Loophole {
	t.Helper()
	return &loopholes.Loophole{
		Name:      name,
		Pack:      name,
		Source:    loopholes.SourcePack,
		Enabled:   true,
		Transport: loopholedecl.TransportLoopbackTLS,
		Settings: []loopholedecl.Setting{
			{Key: loopholedecl.SettingKeyHTTPProxyURL, Type: loopholedecl.SettingTypeString, Scope: loopholedecl.SettingScopeUser},
			{Key: loopholedecl.SettingKeyHTTPProxyTokenFile, Type: loopholedecl.SettingTypeString, Scope: loopholedecl.SettingScopeUser},
			{Key: loopholedecl.SettingKeyHTTPProxyAllowedRoutes, Type: loopholedecl.SettingTypeStringList, Scope: loopholedecl.SettingScopeUser},
			{Key: loopholedecl.SettingKeyHTTPProxyAllowedMethods, Type: loopholedecl.SettingTypeStringList, Scope: loopholedecl.SettingScopeUser},
		},
		HTTPProxy: &loopholedecl.HTTPProxy{
			Listen:       "127.0.0.1:8311",
			CallerToken:  true,
			StripHeaders: []string{"X-Actor"},
			InjectHeaders: []loopholedecl.HTTPProxyInjectHeader{
				{Name: "X-Actor", Value: "{actor}"},
			},
		},
	}
}

func httpProxyTestConfig(pack, urlStr, tokenFile string, routes, methods []string) *jsonx.OrderedMap {
	cfg := jsonx.NewOrderedMap()
	allow := jsonx.NewOrderedMap()
	packCfg := jsonx.NewOrderedMap()
	packCfg.Set(loopholedecl.SettingKeyHTTPProxyURL, urlStr)
	packCfg.Set(loopholedecl.SettingKeyHTTPProxyTokenFile, tokenFile)
	if routes != nil {
		raw := make([]any, len(routes))
		for i, r := range routes {
			raw[i] = r
		}
		packCfg.Set(loopholedecl.SettingKeyHTTPProxyAllowedRoutes, raw)
	}
	if methods != nil {
		raw := make([]any, len(methods))
		for i, m := range methods {
			raw[i] = m
		}
		packCfg.Set(loopholedecl.SettingKeyHTTPProxyAllowedMethods, raw)
	}
	allow.Set(pack, packCfg)
	cfg.Set("allow", allow)
	return cfg
}

// TestHTTPAuthProxyDisclosureCallSitePinned fails if the disclosure call site in
// prepareLoopholeSettings / discloseLoopholeSettingsResolved is removed, and verifies
// non-suppressible launch output discloses target URL and broad coarse-ceiling access
// without leaking token_file or token bytes.
func TestHTTPAuthProxyDisclosureCallSitePinned(t *testing.T) {
	prepareBody := sourceFunction(t, "loopholesettings.go", "prepareLoopholeSettings")
	if !strings.Contains(prepareBody, "discloseLoopholeSettingsResolved") {
		t.Fatal("prepareLoopholeSettings no longer calls discloseLoopholeSettingsResolved")
	}
	resolvedBody := sourceFunction(t, "loopholesettings.go", "discloseLoopholeSettingsResolved")
	if !strings.Contains(resolvedBody, "discloseHTTPProxySettings") {
		t.Fatal("discloseLoopholeSettingsResolved no longer calls discloseHTTPProxySettings")
	}

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))

	tokenDir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("EvalSymlinks(t.TempDir()): %v", err)
	}
	tokenPath := filepath.Join(tokenDir, "secret-token-file")
	if err := os.WriteFile(tokenPath, []byte("super-secret-token-bytes"), 0o600); err != nil {
		t.Fatal(err)
	}

	lp := httpProxyTestLoophole(t, "flapboard", "http://127.0.0.1:8310", tokenPath)

	// 1. Coarse ceiling (no allowed_routes / allowed_methods)
	var stderr bytes.Buffer
	o := &Options{Stderr: &stderr, Stdout: &stderr}
	cfg := httpProxyTestConfig("flapboard", "http://127.0.0.1:8310", tokenPath, nil, nil)
	plan := o.prepareLoopholeSettings([]*loopholes.Loophole{lp}, cfg)
	if plan == nil {
		t.Fatalf("prepareLoopholeSettings failed: %s", stderr.String())
	}
	out := stderr.String()
	if !strings.Contains(out, "http://127.0.0.1:8310") {
		t.Fatalf("launch disclosure missing proxy target URL:\n%s", out)
	}
	if !strings.Contains(out, "broad coarse-ceiling access") {
		t.Fatalf("launch disclosure missing broad coarse-ceiling access warning:\n%s", out)
	}
	if strings.Contains(out, tokenPath) || strings.Contains(out, "super-secret-token-bytes") {
		t.Fatalf("launch disclosure leaked token_file or token bytes:\n%s", out)
	}

	// Publish settings: must use private 0600 snapshot, never SettingsFileFor.
	o.publishLoopholeSettings(plan, "yolo-test-flapboard")
	t.Cleanup(o.cleanupSettingsSnapshots)
	if o.startupRefusal != nil {
		t.Fatalf("publishLoopholeSettings refused: %+v", o.startupRefusal)
	}
	if snap := o.settingsSnapshots["flapboard"]; snap == nil || snap.path == "" {
		t.Fatal("expected private settings snapshot for http_proxy loophole")
	}
	if _, err := os.Stat(loopholes.SettingsFileFor("flapboard")); !os.IsNotExist(err) {
		t.Fatalf("http_proxy settings must not be written to shared SettingsFileFor")
	}

	// 2. Narrowed ceiling (specific routes & methods)
	stderr.Reset()
	cfgNarrow := httpProxyTestConfig("flapboard", "https://api.linear.app", tokenPath, []string{"/graphql"}, []string{"POST"})
	if planNarrow := o.prepareLoopholeSettings([]*loopholes.Loophole{lp}, cfgNarrow); planNarrow == nil {
		t.Fatalf("prepareLoopholeSettings (narrow) failed: %s", stderr.String())
	}
	narrowOut := stderr.String()
	if !strings.Contains(narrowOut, "https://api.linear.app") || !strings.Contains(narrowOut, "/graphql") || !strings.Contains(narrowOut, "POST") {
		t.Fatalf("narrowed disclosure missing URL/routes/methods:\n%s", narrowOut)
	}
	if strings.Contains(narrowOut, "broad coarse-ceiling access") {
		t.Fatalf("narrowed ceiling unexpectedly reported as broad coarse-ceiling:\n%s", narrowOut)
	}
}

// TestHTTPAuthProxyRuntimeWiringCallSitePinned fails if startLoopholesMatching drops
// CoreHTTPAuthProxyHostDaemon() or if loopholes.Set drops http_proxy host/jail specs.
func TestHTTPAuthProxyRuntimeWiringCallSitePinned(t *testing.T) {
	startBody := sourceFunction(t, "loopholesruntime.go", "startLoopholesMatching")
	if !strings.Contains(startBody, "CoreHTTPAuthProxyHostDaemon") {
		t.Fatal("startLoopholesMatching no longer wires CoreHTTPAuthProxyHostDaemon for lp.HTTPProxy")
	}
	publishBody := sourceFunction(t, "loopholesettings.go", "publishLoopholeSettings")
	if !strings.Contains(publishBody, "lp.HTTPProxy") {
		t.Fatal("publishLoopholeSettings no longer enforces private snapshot for lp.HTTPProxy")
	}

	emptyLoopholeDirs(t)
	isolatePackModules(t)
	p := writeRealLoopholePack(t, "flapboard", "flapboard", `{
		"name": "flapboard",
		"transport": "loopback-tls",
		"settings": {
			"url": {"type": "string", "scope": "user"},
			"token_file": {"type": "string", "scope": "user"},
			"allowed_routes": {"type": "string_list", "scope": "user"},
			"allowed_methods": {"type": "string_list", "scope": "user"}
		},
		"http_proxy": {
			"listen": "127.0.0.1:8311",
			"caller_token": true,
			"strip_headers": ["X-Actor"],
			"inject_headers": {"X-Actor": "{actor}"}
		}
	}`)
	startingLoopholePacks(p)

	set := loopholes.NewHostSet(loopholes.LaunchBlock(newConfig()))
	lp, ok := set.Lookup("flapboard")
	if !ok {
		t.Fatal("discovered set missing flapboard loophole")
	}
	hostSpecs := set.ManifestHostDaemonSpecs([]*loopholes.Loophole{lp})
	rawSpec, ok := hostSpecs.Get("flapboard")
	if !ok {
		t.Fatal("ManifestHostDaemonSpecs omitted http_proxy loophole")
	}
	spec := rawSpec.(*jsonx.OrderedMap)
	rawCmd, _ := spec.Get("command")
	cmdSlice, _ := rawCmd.([]any)
	var cmdStrs []string
	for _, v := range cmdSlice {
		cmdStrs = append(cmdStrs, v.(string))
	}
	joined := strings.Join(cmdStrs, " ")
	if !strings.Contains(joined, "yolo internal daemon http-auth-proxy") ||
		!strings.Contains(joined, "--strip-header X-Actor") ||
		!strings.Contains(joined, "--inject-header X-Actor={actor}") {
		t.Fatalf("ManifestHostDaemonSpecs command = %q", joined)
	}

	jailSpecs := set.JailDaemons([]*loopholes.Loophole{lp}, "podman", nil)
	if len(jailSpecs) != 1 {
		t.Fatalf("JailDaemons len = %d, want 1", len(jailSpecs))
	}
	js := jailSpecs[0]
	if got := strings.Join(js.Cmd, " "); got != "yolo-jaild http-auth-proxy --listen {listen} --loophole flapboard --caller-token" {
		t.Fatalf("JailDaemonSpec.Cmd = %q", got)
	}
	if got := strings.Join(js.HostCmd, " "); got != "yolo internal daemon http-auth-proxy-adapter --listen {listen} --loophole flapboard --caller-token" {
		t.Fatalf("JailDaemonSpec.HostCmd = %q", got)
	}
	if !js.CallerToken || js.Listen != "127.0.0.1:8311" {
		t.Fatalf("JailDaemonSpec = %+v", js)
	}
}

// TestHTTPAuthProxyStartAndStopLifecycle starts the real http-auth-proxy host daemon
// through startLoopholesMatching, verifies a request flows through svcendpoint with
// host-injected Bearer token, and verifies stopLoopholes tears it down.
func TestHTTPAuthProxyStartAndStopLifecycle(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer lifecycle-secret" {
			http.Error(w, "bad auth: "+got, http.StatusUnauthorized)
			return
		}
		if got := r.Header.Get("X-Actor"); got == "spoofed" {
			http.Error(w, "spoofed header not stripped", http.StatusBadRequest)
			return
		}
		_, _ = io.WriteString(w, "ok-from-upstream")
	}))
	defer upstream.Close()

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))

	tokenDir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	tokenPath := filepath.Join(tokenDir, "tok")
	if err := os.WriteFile(tokenPath, []byte("lifecycle-secret"), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg := httpProxyTestConfig("flapboard", upstream.URL, tokenPath, nil, nil)
	emptyLoopholeDirs(t)
	isolatePackModules(t)
	p := writeRealLoopholePack(t, "flapboard", "flapboard", `{
		"name": "flapboard",
		"transport": "loopback-tls",
		"settings": {
			"url": {"type": "string", "scope": "user"},
			"token_file": {"type": "string", "scope": "user"},
			"allowed_routes": {"type": "string_list", "scope": "user"},
			"allowed_methods": {"type": "string_list", "scope": "user"}
		},
		"http_proxy": {
			"listen": "127.0.0.1:8311",
			"caller_token": true,
			"strip_headers": ["X-Actor"],
			"inject_headers": {"X-Actor": "{actor}"}
		}
	}`)
	startingLoopholePacks(p)

	set := loopholes.NewHostSet(loopholes.LaunchBlock(cfg))
	lp, ok := set.Lookup("flapboard")
	if !ok {
		t.Fatal("discovered set missing flapboard loophole")
	}

	var stderr bytes.Buffer
	o := &Options{Stderr: &stderr, Stdout: &stderr}
	fillDefaults(o)
	o.helperPin = testPin()
	o.Workspace = t.TempDir()

	plan := o.prepareLoopholeSettings([]*loopholes.Loophole{lp}, cfg)
	if plan == nil {
		t.Fatalf("prepareLoopholeSettings failed: %s", stderr.String())
	}
	cname := "yolo-httpauthproxy-lifecycle"
	o.publishLoopholeSettings(plan, cname)
	t.Cleanup(o.cleanupSettingsSnapshots)

	socketsDir := hostServiceSocketsDir(cname, false)
	t.Cleanup(func() { _ = os.RemoveAll(socketsDir) })

	handles := o.startLoopholesMatching(set, cname, "podman", cfg, func(string) bool { return true })
	if len(handles) != 1 {
		t.Fatalf("startLoopholesMatching started %d handles, want 1; stderr:\n%s", len(handles), stderr.String())
	}
	defer o.stopLoopholes(handles, socketsDir, "", "")

	endpointPath := handles[0].hostPath
	client := &http.Client{
		Transport: &http.Transport{
			DialContext: func(_ context.Context, _, _ string) (net.Conn, error) {
				return svcendpoint.DialLocal(endpointPath, 5*time.Second)
			},
		},
	}
	req, err := http.NewRequest(http.MethodGet, "http://http-auth-proxy.local/v1/ping", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Actor", "spoofed")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("request through started http-auth-proxy failed: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != "ok-from-upstream" {
		t.Fatalf("status=%d body=%q, want 200 ok-from-upstream", resp.StatusCode, body)
	}
}
