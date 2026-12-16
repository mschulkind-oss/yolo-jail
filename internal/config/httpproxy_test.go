package config

import (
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
