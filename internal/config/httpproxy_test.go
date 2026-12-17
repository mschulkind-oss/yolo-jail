package config

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

func evalTempDirHTTPProxy(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("EvalSymlinks: %v", err)
	}
	return dir
}

func TestPackFreeHTTPProxyValidationAndWorkspaceScopeRefusal(t *testing.T) {
	home := evalTempDirHTTPProxy(t)
	t.Setenv("HOME", home)
	ws := filepath.Join(home, "code", "explainers")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	otherWS := filepath.Join(home, "code", "other")
	if err := os.MkdirAll(otherWS, 0o755); err != nil {
		t.Fatal(err)
	}

	// Valid user-scope config with full fields.
	cfg := editReadableMap(t, `{
		"http_proxy": {
			"litellm-tts": {
				"url": "http://127.0.0.1:4000",
				"token_file": "~/.config/litellm/tts-token",
				"listen": "127.0.0.1:8320",
				"env": "LITELLM_TTS_URL",
				"allowed_routes": ["/v1/audio/speech"],
				"allowed_methods": ["post"],
				"caller_token": true,
				"strip_headers": ["X-Custom"],
				"inject_headers": {"X-Actor": "{actor}"},
				"workspaces": ["~/code/explainers"]
			}
		}
	}`)
	errs, warns := ValidateConfig(cfg, ws, nil)
	if len(errs) != 0 || len(warns) != 0 {
		t.Fatalf("valid [http_proxy.litellm-tts] failed: errs=%v warns=%v", errs, warns)
	}

	// Empty [http_proxy] table is a valid no-op.
	if errs, warns := ValidateConfig(editReadableMap(t, `{"http_proxy": {}}`), ws, nil); len(errs) != 0 || len(warns) != 0 {
		t.Fatalf("empty [http_proxy] failed: errs=%v warns=%v", errs, warns)
	}

	// Workspace-scope [http_proxy.<name>] must be refused (PFHP-D1) in both TOML and legacy JSONC.
	wsTOML := evalTempDirHTTPProxy(t)
	write(t, filepath.Join(home, ".config", "yolo-jail", paths.UserConfigTOMLName), "")
	write(t, filepath.Join(wsTOML, paths.WorkspaceConfigTOMLName), "[http_proxy.tts]\nurl = \"http://127.0.0.1:4000\"\ntoken_file = \"~/.tok\"\nlisten = \"127.0.0.1:8320\"\n")
	if _, err := LoadConfig(wsTOML, true, nil); err == nil || !strings.Contains(err.Error(), "http_proxy") || !strings.Contains(err.Error(), "yolo config set") {
		t.Fatalf("expected TOML workspace-scope refusal naming http_proxy and yolo config set, got: %v", err)
	}

	wsCfgDir := evalTempDirHTTPProxy(t)
	write(t, filepath.Join(wsCfgDir, WorkspaceConfigName), `{"http_proxy":{"tts":{"url":"http://127.0.0.1:4000","token_file":"~/.tok","listen":"127.0.0.1:8320"}}}`)
	errs, _ = ValidateConfig(editReadableMap(t, `{}`), wsCfgDir, nil)
	joined := strings.Join(errs, "\n")
	if !strings.Contains(joined, "http_proxy") || !strings.Contains(joined, paths.UserConfigDisplayPath()) || !strings.Contains(joined, "yolo config set") {
		t.Fatalf("expected workspace-scope refusal naming user config and yolo config set, got: %v", errs)
	}
}

func TestPackFreeHTTPProxyStrippedFromInheritedConfig(t *testing.T) {
	if disp, ok := inheritCensus["http_proxy"]; !ok || disp.preflight || disp.nested || disp.reason == "" {
		t.Fatalf("inheritCensus[http_proxy] = %+v, want preflight=false nested=false with reason", disp)
	}
	if !WorkspaceUserScopeOnlyKey("http_proxy") {
		t.Fatal("WorkspaceUserScopeOnlyKey(http_proxy) = false, want true")
	}
}

func TestPackFreeHTTPProxyFieldAndNameErrors(t *testing.T) {
	ws := evalTempDirHTTPProxy(t)
	cases := []struct {
		name string
		cfg  string
		want string
	}{
		{"invalid name", `{"http_proxy":{"Bad_Name":{"url":"http://127.0.0.1:4000","token_file":"~/.tok","listen":"127.0.0.1:8320"}}}`, "proxy name must match"},
		{"missing url", `{"http_proxy":{"tts":{"token_file":"~/.tok","listen":"127.0.0.1:8320"}}}`, `missing required key "url"`},
		{"missing token_file", `{"http_proxy":{"tts":{"url":"http://127.0.0.1:4000","listen":"127.0.0.1:8320"}}}`, `missing required key "token_file"`},
		{"missing listen", `{"http_proxy":{"tts":{"url":"http://127.0.0.1:4000","token_file":"~/.tok"}}}`, `missing required key "listen"`},
		{"non-loopback http url", `{"http_proxy":{"tts":{"url":"http://api.example.com","token_file":"~/.tok","listen":"127.0.0.1:8320"}}}`, "https://"},
		{"non-loopback listen", `{"http_proxy":{"tts":{"url":"http://127.0.0.1:4000","token_file":"~/.tok","listen":"0.0.0.0:8320"}}}`, "loopback"},
		{"unknown key", `{"http_proxy":{"tts":{"url":"http://127.0.0.1:4000","token_file":"~/.tok","listen":"127.0.0.1:8320","bogus":true}}}`, "unknown key"},
		{"invalid env YOLO_", `{"http_proxy":{"tts":{"url":"http://127.0.0.1:4000","token_file":"~/.tok","listen":"127.0.0.1:8320","env":"YOLO_FOO"}}}`, "not a valid client environment variable"},
		{"invalid env PATH", `{"http_proxy":{"tts":{"url":"http://127.0.0.1:4000","token_file":"~/.tok","listen":"127.0.0.1:8320","env":["PATH"]}}}`, "not a valid client environment variable"},
		{"strip Proxy- header", `{"http_proxy":{"tts":{"url":"http://127.0.0.1:4000","token_file":"~/.tok","listen":"127.0.0.1:8320","strip_headers":["Proxy-Auth"]}}}`, "not a valid strippable HTTP header"},
		{"inject Authorization", `{"http_proxy":{"tts":{"url":"http://127.0.0.1:4000","token_file":"~/.tok","listen":"127.0.0.1:8320","inject_headers":{"Authorization":"Bearer x"}}}}`, "not a valid injectable HTTP header"},
		{"bare workspace name", `{"http_proxy":{"tts":{"url":"http://127.0.0.1:4000","token_file":"~/.tok","listen":"127.0.0.1:8320","workspaces":["explainers"]}}}`, "relative"},
		{"relative workspace", `{"http_proxy":{"tts":{"url":"http://127.0.0.1:4000","token_file":"~/.tok","listen":"127.0.0.1:8320","workspaces":["./explainers"]}}}`, "relative"},
		{"tilde home only", `{"http_proxy":{"tts":{"url":"http://127.0.0.1:4000","token_file":"~/.tok","listen":"127.0.0.1:8320","workspaces":["~"]}}}`, "project folder"},
		{"tilde user", `{"http_proxy":{"tts":{"url":"http://127.0.0.1:4000","token_file":"~/.tok","listen":"127.0.0.1:8320","workspaces":["~bob/explainers"]}}}`, "~user/"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			errs, _ := ValidateConfig(editReadableMap(t, tc.cfg), ws, nil)
			if !strings.Contains(strings.Join(errs, "\n"), tc.want) {
				t.Fatalf("ValidateConfig errs = %v, want substring %q", errs, tc.want)
			}
		})
	}

	// Collision with selected pack loophole name refused (PFHP-D5).
	resolver := stubHTTPProxyResolver{
		known: map[string]LoopholeInfo{
			"tts": {HTTPProxy: &loopholedecl.HTTPProxy{Listen: "127.0.0.1:8399"}},
		},
	}
	errs, _ := ValidateConfig(editReadableMap(t, `{"http_proxy":{"tts":{"url":"http://127.0.0.1:4000","token_file":"~/.tok","listen":"127.0.0.1:8320"}}}`), ws, resolver)
	if !strings.Contains(strings.Join(errs, "\n"), "collides with selected pack loophole") {
		t.Fatalf("expected collision error, got: %v", errs)
	}

	// Missing workspace path in workspaces emits a warning, not an error.
	missingWS := filepath.Join(ws, "does-not-exist")
	errs, warns := ValidateConfig(editReadableMap(t, `{"http_proxy":{"tts":{"url":"http://127.0.0.1:4000","token_file":"~/.tok","listen":"127.0.0.1:8320","workspaces":[`+jsonString(missingWS)+`]}}}`), ws, nil)
	if len(errs) != 0 {
		t.Fatalf("unexpected errors for missing workspace path: %v", errs)
	}
	if !strings.Contains(strings.Join(warns, "\n"), "does not exist on this host") {
		t.Fatalf("expected missing workspace path warning, got: %v", warns)
	}
}

func TestPackFreeHTTPProxyRequestsAndDuplicateListen(t *testing.T) {
	ws := evalTempDirHTTPProxy(t)
	other := evalTempDirHTTPProxy(t)

	// Valid [requests.http_proxy.<name>] narrowing routes/methods within ceiling.
	cfg := editReadableMap(t, `{
		"http_proxy": {
			"tts": {
				"url": "http://127.0.0.1:4000",
				"token_file": "~/.tok",
				"listen": "127.0.0.1:8320",
				"allowed_routes": ["/v1/*"],
				"allowed_methods": ["GET", "POST"],
				"on_request": true
			}
		},
		"requests": {
			"http_proxy": {
				"tts": {
					"allowed_routes": ["/v1/audio/speech"],
					"allowed_methods": ["post"]
				}
			}
		}
	}`)
	if errs, _ := ValidateConfig(cfg, ws, nil); len(errs) != 0 {
		t.Fatalf("valid requests.http_proxy failed: %v", errs)
	}

	// Exceeding ceiling in [requests.http_proxy.<name>] refused.
	badCeiling := editReadableMap(t, `{
		"http_proxy": {
			"tts": {
				"url": "http://127.0.0.1:4000",
				"token_file": "~/.tok",
				"listen": "127.0.0.1:8320",
				"allowed_routes": ["/v1/*"],
				"allowed_methods": ["POST"],
				"on_request": true
			}
		},
		"requests": {
			"http_proxy": {
				"tts": {
					"allowed_routes": ["/v2/admin"],
					"allowed_methods": ["DELETE"]
				}
			}
		}
	}`)
	errs, _ := ValidateConfig(badCeiling, ws, nil)
	joined := strings.Join(errs, "\n")
	if !strings.Contains(joined, "allowed_routes") || !strings.Contains(joined, "allowed_methods") {
		t.Fatalf("expected ceiling refusal, got: %v", errs)
	}

	// User-only key in [requests.http_proxy.<name>] refused.
	badUserKey := editReadableMap(t, `{
		"http_proxy": {
			"tts": {"url": "http://127.0.0.1:4000", "token_file": "~/.tok", "listen": "127.0.0.1:8320", "on_request": true}
		},
		"requests": {
			"http_proxy": {
				"tts": {"url": "http://127.0.0.1:9999"}
			}
		}
	}`)
	errs, _ = ValidateConfig(badUserKey, ws, nil)
	if !strings.Contains(strings.Join(errs, "\n"), "only your own config can hold this") {
		t.Fatalf("expected user-only key refusal in requests.http_proxy, got: %v", errs)
	}

	// Duplicate listen address among active proxies in same workspace refused (PFHP-D4).
	dupListen := editReadableMap(t, `{
		"http_proxy": {
			"a": {"url": "http://127.0.0.1:4000", "token_file": "~/.tok", "listen": "127.0.0.1:8320", "workspaces": [`+jsonString(ws)+`]},
			"b": {"url": "http://127.0.0.1:4001", "token_file": "~/.tok", "listen": "127.0.0.1:8320", "workspaces": ["*"]}
		}
	}`)
	errs, _ = ValidateConfig(dupListen, ws, nil)
	if !strings.Contains(strings.Join(errs, "\n"), "duplicate listen address") {
		t.Fatalf("expected duplicate listen error, got: %v", errs)
	}
	// Same config for `other` workspace where `a` is inactive: allowed!
	if errs, _ := ValidateConfig(dupListen, other, nil); len(errs) != 0 {
		t.Fatalf("non-overlapping workspaces should not collide on listen: %v", errs)
	}
}

func TestResolvePackFreeHTTPProxiesScopingAndNarrowing(t *testing.T) {
	home := evalTempDirHTTPProxy(t)
	t.Setenv("HOME", home)
	ws := filepath.Join(home, "code", "explainers")
	other := filepath.Join(home, "code", "other")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(other, 0o755); err != nil {
		t.Fatal(err)
	}

	cfg := editReadableMap(t, `{
		"http_proxy": {
			"dormant": {"url": "http://127.0.0.1:4000", "token_file": "~/.tok", "listen": "127.0.0.1:8320"},
			"targeted": {"url": "http://127.0.0.1:4001", "token_file": "~/.tok", "listen": "127.0.0.1:8321", "workspaces": ["~/code/explainers"], "env": ["TTS_URL"]},
			"wildcard": {"url": "http://127.0.0.1:4002", "token_file": "~/.tok", "listen": "127.0.0.1:8322", "workspaces": ["*"]},
			"optin": {"url": "http://127.0.0.1:4003", "token_file": "~/.tok", "listen": "127.0.0.1:8323", "allowed_routes": ["/v1/*"], "allowed_methods": ["GET", "POST"], "on_request": true}
		},
		"requests": {
			"http_proxy": {
				"optin": {"allowed_routes": ["/v1/audio/speech"], "allowed_methods": ["post"]}
			}
		}
	}`)

	byName := func(list []PackFreeHTTPProxyStanding) map[string]PackFreeHTTPProxyStanding {
		m := map[string]PackFreeHTTPProxyStanding{}
		for _, s := range list {
			m[s.Spec.Name] = s
		}
		return m
	}

	gotWS := byName(ResolvePackFreeHTTPProxies(cfg, ws))
	if gotWS["dormant"].Granted || gotWS["dormant"].Standing != "dormant" {
		t.Fatalf("dormant = %+v, want dormant/not granted", gotWS["dormant"])
	}
	if !gotWS["targeted"].Granted || gotWS["targeted"].Standing != "active" {
		t.Fatalf("targeted in ws = %+v, want active/granted", gotWS["targeted"])
	}
	if !gotWS["wildcard"].Granted || gotWS["wildcard"].Standing != "active" {
		t.Fatalf("wildcard in ws = %+v, want active/granted", gotWS["wildcard"])
	}
	if !gotWS["optin"].Granted || len(gotWS["optin"].EffectiveRoutes) != 1 || gotWS["optin"].EffectiveRoutes[0] != "/v1/audio/speech" {
		t.Fatalf("optin in ws = %+v, want granted with narrowed route", gotWS["optin"])
	}
	if len(gotWS["optin"].EffectiveMethods) != 1 || gotWS["optin"].EffectiveMethods[0] != "POST" {
		t.Fatalf("optin methods = %v, want [POST]", gotWS["optin"].EffectiveMethods)
	}

	// Non-matching workspace: targeted is skipped, optin (if no requests in other) is skipped.
	cfgOther := jsonx.DeepCopyMap(cfg)
	cfgOther.Delete("requests")
	gotOther := byName(ResolvePackFreeHTTPProxies(cfgOther, other))
	if gotOther["targeted"].Granted || gotOther["targeted"].Standing != "skipped" {
		t.Fatalf("targeted in other = %+v, want skipped/not granted", gotOther["targeted"])
	}
	if gotOther["optin"].Granted || gotOther["optin"].Standing != "skipped" {
		t.Fatalf("optin in other without request = %+v, want skipped/not granted", gotOther["optin"])
	}
	if !gotOther["wildcard"].Granted {
		t.Fatalf("wildcard in other = %+v, want granted", gotOther["wildcard"])
	}
}

// PFHP-D7 c3: [allow.http_proxy] is refused unless a selected pack or broker names http_proxy.
func TestPackFreeHTTPProxyAllowWithoutProviderIsRefused(t *testing.T) {
	home := evalTempDirHTTPProxy(t)
	t.Setenv("HOME", home)
	ws := filepath.Join(home, "code", "explainers")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	user := editReadableMap(t, `{"allow": {"http_proxy": {"always": ["read"]}}}`)
	_, err := ResolveReadableAllowance(ReadableAllowanceInput{User: user, Workspace: editReadableMap(t, `{}`)})
	if err == nil || !strings.Contains(err.Error(), "allow.http_proxy") {
		t.Fatalf("[allow.http_proxy] with no pack or broker named http_proxy was not refused: err=%v", err)
	}
}

// PFHP-D7 c3: workspaces and on_request combine as OR: either one grants, and a workspace
// matched by neither stays skipped.
func TestPackFreeHTTPProxyWorkspacesAndOnRequestCombineAsOR(t *testing.T) {
	home := evalTempDirHTTPProxy(t)
	t.Setenv("HOME", home)
	ws := filepath.Join(home, "code", "explainers")
	other := filepath.Join(home, "code", "other")
	for _, d := range []string{ws, other} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	cfg := editReadableMap(t, `{
		"http_proxy": {"tts": {"url": "http://127.0.0.1:4000", "token_file": "~/.tok", "listen": "127.0.0.1:8320",
			"workspaces": ["~/code/explainers"], "on_request": true}},
		"requests": {"http_proxy": {"tts": {}}}
	}`)
	st := func(c *jsonx.OrderedMap, dir string) PackFreeHTTPProxyStanding {
		t.Helper()
		list := ResolvePackFreeHTTPProxies(c, dir)
		if len(list) != 1 {
			t.Fatalf("resolved %d standings, want 1", len(list))
		}
		return list[0]
	}
	if s := st(cfg, ws); !s.Granted || s.Standing != "active" {
		t.Fatalf("targeted workspace (no request needed) = %+v, want granted", s)
	}
	if s := st(cfg, other); !s.Granted || s.Standing != "active" {
		t.Fatalf("on_request with a request in another workspace = %+v, want granted", s)
	}
	noReq := jsonx.DeepCopyMap(cfg)
	noReq.Delete("requests")
	if s := st(noReq, other); s.Granted || s.Standing != "skipped" {
		t.Fatalf("neither targeted nor requested = %+v, want skipped", s)
	}
}

// PFHP-D7 c3: a request may only narrow a directly targeted workspace's routes and methods; a
// widening request is ignored and the ceiling stands.
func TestPackFreeHTTPProxyRequestNarrowsDirectlyTargetedWorkspaceMonotonically(t *testing.T) {
	home := evalTempDirHTTPProxy(t)
	t.Setenv("HOME", home)
	ws := filepath.Join(home, "code", "explainers")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	base := `"http_proxy": {"tts": {"url": "http://127.0.0.1:4000", "token_file": "~/.tok", "listen": "127.0.0.1:8320",
		"workspaces": ["~/code/explainers"], "allowed_routes": ["/v1/*"], "allowed_methods": ["GET", "POST"]}}`
	narrow := editReadableMap(t, `{`+base+`, "requests": {"http_proxy": {"tts": {"allowed_routes": ["/v1/audio/speech"], "allowed_methods": ["POST"]}}}}`)
	s := ResolvePackFreeHTTPProxies(narrow, ws)[0]
	if len(s.EffectiveRoutes) != 1 || s.EffectiveRoutes[0] != "/v1/audio/speech" || len(s.EffectiveMethods) != 1 || s.EffectiveMethods[0] != "POST" {
		t.Fatalf("narrowing request not applied: routes=%v methods=%v", s.EffectiveRoutes, s.EffectiveMethods)
	}
	widen := editReadableMap(t, `{`+base+`, "requests": {"http_proxy": {"tts": {"allowed_routes": ["/admin/*"], "allowed_methods": ["DELETE"]}}}}`)
	w := ResolvePackFreeHTTPProxies(widen, ws)[0]
	if len(w.EffectiveRoutes) != 1 || w.EffectiveRoutes[0] != "/v1/*" || len(w.EffectiveMethods) != 2 {
		t.Fatalf("widening request escaped the ceiling: routes=%v methods=%v", w.EffectiveRoutes, w.EffectiveMethods)
	}
}

// PFHP-D7 c3: a non-matching workspace with on_request=false stays skipped even when a
// [requests.http_proxy.<name>] entry names it.
func TestPackFreeHTTPProxyRequestDoesNotGrantWithoutOnRequest(t *testing.T) {
	home := evalTempDirHTTPProxy(t)
	t.Setenv("HOME", home)
	other := filepath.Join(home, "code", "other")
	if err := os.MkdirAll(other, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := editReadableMap(t, `{
		"http_proxy": {"tts": {"url": "http://127.0.0.1:4000", "token_file": "~/.tok", "listen": "127.0.0.1:8320",
			"workspaces": ["~/code/explainers"], "on_request": false}},
		"requests": {"http_proxy": {"tts": {"allowed_routes": ["/v1/*"]}}}
	}`)
	s := ResolvePackFreeHTTPProxies(cfg, other)[0]
	if s.Granted || s.Standing != "skipped" {
		t.Fatalf("request granted a non-matching workspace with on_request=false: %+v", s)
	}
	if want := "workspace not in [http_proxy.tts].workspaces"; s.Reason != want {
		t.Fatalf("skip reason = %q, want %q", s.Reason, want)
	}
}

// PFHP-D7 c1 and c2: a workspace-scope [requests.http_proxy.<name>] changes the approval snapshot
// and asks, while a user-scope [http_proxy.<name>] (targeted or wildcard) moves nothing the gate reads.

// approvedBaseline records a workspace whose config is body as approved, so the next gate read
// has a prior snapshot to compare against.
func approvedBaseline(t *testing.T, h mountsHost, body string) {
	t.Helper()
	h.workspaceFile(t, paths.WorkspaceConfigTOMLName, body)
	if ok, _ := approveRead(t, h.ws, &reportPrompter{accept: true}, true, false); !ok {
		t.Fatal("baseline approval refused")
	}
}

func snapshotBytes(t *testing.T, ws string) []byte {
	t.Helper()
	b, err := os.ReadFile(ApprovalSnapshotPath(ws))
	if err != nil {
		t.Fatalf("read approval snapshot: %v", err)
	}
	return b
}

// c1: a workspace-scope [requests.http_proxy.<name>] changes the snapshot and needs approval.
func TestPackFreeHTTPProxyWorkspaceRequestChangesSnapshotAndAsks(t *testing.T) {
	h := newMountsHost(t)
	h.userTOML(t, "[http_proxy.tts]\nurl = \"http://127.0.0.1:4000\"\ntoken_file = \"~/.tok\"\nlisten = \"127.0.0.1:8320\"\nworkspaces = [\"*\"]\n")
	approvedBaseline(t, h, "# baseline\n")
	before := snapshotBytes(t, h.ws)

	h.workspaceFile(t, paths.WorkspaceConfigTOMLName, "# baseline\n[requests.http_proxy.tts]\nallowed_routes = [\"/v1/audio/speech\"]\n")
	read, err := ReadWorkspaceForGate(h.ws)
	if err != nil {
		t.Fatal(err)
	}
	p := &reportPrompter{accept: false}
	ok, _, _, err := ApproveWorkspaceRead(h.ws, read, nil, true, false, p)
	if err != nil {
		t.Fatal(err)
	}
	if ok || p.got == nil {
		t.Fatalf("a new workspace [requests.http_proxy.tts] passed the gate without approval: ok=%v prompted=%v", ok, p.got != nil)
	}
	if after := snapshotBytes(t, h.ws); !bytes.Equal(before, after) {
		t.Fatal("refused gate rewrote the approval snapshot")
	}
}

// c2: a user-scope [http_proxy.<name>] targeting this workspace, or every workspace, leaves the
// workspace snapshot and the gate untouched: no prompt, no approval needed.
func TestPackFreeHTTPProxyUserScopeNeverMovesWorkspaceApproval(t *testing.T) {
	for _, ws := range []string{`["~/code/explainers"]`, `["*"]`} {
		t.Run(ws, func(t *testing.T) {
			h := newMountsHost(t)
			if ws == `["~/code/explainers"]` {
				// The targeted workspace is the one the gate reads, so the user-scope
				// entry is aimed at the very directory whose snapshot must not move.
				h.ws = filepath.Join(h.home, "code", "explainers")
				if err := os.MkdirAll(h.ws, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			approvedBaseline(t, h, "# baseline\n")
			before := snapshotBytes(t, h.ws)

			h.userTOML(t, "[http_proxy.tts]\nurl = \"http://127.0.0.1:4000\"\ntoken_file = \"~/.tok\"\nlisten = \"127.0.0.1:8320\"\nworkspaces = "+ws+"\n")
			read, err := ReadWorkspaceForGate(h.ws)
			if err != nil {
				t.Fatal(err)
			}
			p := &reportPrompter{accept: false}
			ok, _, _, err := ApproveWorkspaceRead(h.ws, read, nil, false, false, p)
			if err != nil || !ok || p.got != nil {
				t.Fatalf("user-scope http_proxy asked the workspace gate: ok=%v err=%v prompted=%v", ok, err, p.got != nil)
			}
			if after := snapshotBytes(t, h.ws); !bytes.Equal(before, after) {
				t.Fatal("user-scope http_proxy moved the workspace approval snapshot")
			}
		})
	}
}
