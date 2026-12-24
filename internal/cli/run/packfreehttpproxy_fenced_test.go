package run

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
)

func TestPrepareLoopholeSettingsRefusesUnfencedHTTPProxyTokenFile(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("EvalSymlinks(t.TempDir()): %v", err)
	}
	ws := filepath.Join(dir, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatalf("MkdirAll ws: %v", err)
	}
	const secret = "pfhp-fenced-host-secret-token"

	makeCfg := func(tokenPath string) *jsonx.OrderedMap {
		entry := jsonx.NewOrderedMap()
		entry.Set("url", "http://127.0.0.1:18320")
		entry.Set("token_file", tokenPath)
		entry.Set("listen", "127.0.0.1:18321")
		entry.Set("workspaces", []any{ws})

		proxies := jsonx.NewOrderedMap()
		proxies.Set("litellm-tts", entry)

		cfg := jsonx.NewOrderedMap()
		cfg.Set("http_proxy", proxies)
		return cfg
	}

	okToken := filepath.Join(dir, "ok.token")
	if err := os.WriteFile(okToken, []byte(secret+"\n"), 0o600); err != nil {
		t.Fatalf("WriteFile ok token: %v", err)
	}
	wideToken := filepath.Join(dir, "wide.token")
	if err := os.WriteFile(wideToken, []byte(secret+"\n"), 0o644); err != nil {
		t.Fatalf("WriteFile 0644 token: %v", err)
	}
	linkToken := filepath.Join(dir, "link.token")
	if err := os.Symlink(okToken, linkToken); err != nil {
		t.Fatalf("Symlink token: %v", err)
	}

	t.Run("mode0600_accepted", func(t *testing.T) {
		cfg := makeCfg(okToken)
		var stderr bytes.Buffer
		o := &Options{Workspace: ws, Stderr: &stderr}
		set := loopholes.Set{}.WithPackFreeHTTPProxies(cfg, ws)
		plan := o.prepareLoopholeSettings(set.Enabled(), cfg)
		if plan == nil || o.startupRefusal != nil {
			t.Fatalf("prepareLoopholeSettings(0600) refused: refusal=%v stderr=%s", o.startupRefusal, stderr.String())
		}
	})

	for _, tc := range []struct {
		name      string
		tokenPath string
	}{
		{"mode0644_refused", wideToken},
		{"symlink_refused", linkToken},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := makeCfg(tc.tokenPath)
			var stderr bytes.Buffer
			o := &Options{Workspace: ws, Stderr: &stderr}
			set := loopholes.Set{}.WithPackFreeHTTPProxies(cfg, ws)
			plan := o.prepareLoopholeSettings(set.Enabled(), cfg)
			if plan != nil || o.startupRefusal == nil {
				t.Fatalf("prepareLoopholeSettings(%s) succeeded, want startup refusal", tc.name)
			}
			if strings.Contains(o.startupRefusal.Error(), secret) || strings.Contains(stderr.String(), secret) {
				t.Fatalf("prepareLoopholeSettings(%s) leaked token bytes: refusal=%q stderr=%q", tc.name, o.startupRefusal.Error(), stderr.String())
			}
		})
	}

	t.Run("pack_owned_http_proxy_defers_to_per_request_502", func(t *testing.T) {
		lp := httpProxyTestLoophole(t, "demo-fenced-proxy", "http://127.0.0.1:18320", wideToken)
		cfg := httpProxyTestConfig("demo-fenced-proxy", "http://127.0.0.1:18320", wideToken, nil, nil)
		var stderr bytes.Buffer
		o := &Options{Workspace: ws, Stderr: &stderr, Stdout: &stderr}
		plan := o.prepareLoopholeSettings([]*loopholes.Loophole{lp}, cfg)
		if plan == nil || o.startupRefusal != nil {
			t.Fatalf("pack-owned http_proxy should defer unfenced token_file to per-request 502, got refusal=%v stderr=%s", o.startupRefusal, stderr.String())
		}
	})
}

func TestJailDaemonsForIncludesPackFreeHTTPProxyAndExportsClientEnv(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("EvalSymlinks(t.TempDir()): %v", err)
	}
	ws := filepath.Join(dir, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatalf("MkdirAll ws: %v", err)
	}
	okToken := filepath.Join(dir, "ok.token")
	if err := os.WriteFile(okToken, []byte("secret-token\n"), 0o600); err != nil {
		t.Fatalf("WriteFile ok token: %v", err)
	}

	entry := jsonx.NewOrderedMap()
	entry.Set("url", "http://127.0.0.1:18320")
	entry.Set("token_file", okToken)
	entry.Set("listen", "127.0.0.1:18321")
	entry.Set("env", "LITELLM_TTS_URL")
	entry.Set("workspaces", []any{ws})

	proxies := jsonx.NewOrderedMap()
	proxies.Set("litellm-tts", entry)

	cfg := jsonx.NewOrderedMap()
	cfg.Set("http_proxy", proxies)

	o := &Options{Workspace: ws, runtime: "podman"}
	specs := o.jailDaemonsFor(cfg, "podman", nil)
	found := false
	for _, s := range specs {
		if s.Name == "litellm-tts" && s.Listen == "127.0.0.1:18321" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("jailDaemonsFor omitted pack-free http_proxy litellm-tts: got %+v", specs)
	}

	ch := &packChannel{
		userEnv: config.NewHydratedEnv(),
		served:  o.servedDaemons(specs),
	}
	env, err := o.composeHTTPProxyClientEnv(cfg, nil, ch)
	if err != nil {
		t.Fatalf("composeHTTPProxyClientEnv: %v", err)
	}
	got, ok := env.Values().Get("LITELLM_TTS_URL")
	if !ok || got != "http://127.0.0.1:18321" {
		t.Fatalf("LITELLM_TTS_URL = %v (ok=%v), want http://127.0.0.1:18321", got, ok)
	}
}
