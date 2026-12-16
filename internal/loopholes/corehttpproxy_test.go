package loopholes

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/outfmt"
)

func evalTempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("EvalSymlinks: %v", err)
	}
	return dir
}

func TestCoreHTTPProxyLoopholesZeroFootprintAndDaemonSpecs(t *testing.T) {
	home := evalTempDir(t)
	t.Setenv("HOME", home)
	ws := filepath.Join(home, "code", "explainers")
	other := filepath.Join(home, "code", "other")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(other, 0o755); err != nil {
		t.Fatal(err)
	}

	rawCfg, err := jsonx.Decode([]byte(`{
		"http_proxy": {
			"litellm-tts": {
				"url": "http://127.0.0.1:4000",
				"token_file": "~/.config/litellm/tts-token",
				"listen": "127.0.0.1:8320",
				"env": "LITELLM_TTS_URL",
				"allowed_routes": ["/v1/audio/speech"],
				"allowed_methods": ["POST"],
				"caller_token": true,
				"strip_headers": ["X-Custom"],
				"inject_headers": {"X-Actor": "{actor}"},
				"workspaces": ["~/code/explainers"]
			}
		}
	}`))
	if err != nil {
		t.Fatal(err)
	}

	// Non-granted workspace: zero Loophole records (PFHP-D6).
	cfg := rawCfg.(*jsonx.OrderedMap)
	otherSet := SetOf(nil).WithPackFreeHTTPProxies(cfg, other)
	if len(otherSet.All()) != 0 {
		t.Fatalf("non-granted workspace got %d loopholes, want 0 (PFHP-D6)", len(otherSet.All()))
	}

	// Granted workspace: Loophole synthesized with host & jail daemon specs.
	wsSet := SetOf(nil).WithPackFreeHTTPProxies(cfg, ws)
	all := wsSet.All()
	if len(all) != 1 {
		t.Fatalf("granted workspace got %d loopholes, want 1", len(all))
	}
	lp := all[0]
	if lp.Source != SourceCoreHTTPProxy || lp.FromConfig() {
		t.Fatalf("lp.Source = %q, FromConfig = %v", lp.Source, lp.FromConfig())
	}
	if lp.HTTPProxy == nil || lp.HTTPProxy.Listen != "127.0.0.1:8320" || !lp.HTTPProxy.CallerToken {
		t.Fatalf("lp.HTTPProxy = %+v", lp.HTTPProxy)
	}
	if len(lp.CoreHTTPProxyEnv) != 1 || lp.CoreHTTPProxyEnv[0] != "LITELLM_TTS_URL" {
		t.Fatalf("lp.CoreHTTPProxyEnv = %v", lp.CoreHTTPProxyEnv)
	}

	hostSpecs := ManifestHostDaemonSpecs(all)
	if _, ok := hostSpecs.Get("litellm-tts"); !ok {
		t.Fatalf("ManifestHostDaemonSpecs omitted granted pack-free HTTP proxy: %v", hostSpecs.Keys())
	}
	jailSpecs := wsSet.JailDaemons(all, "podman", nil)
	if len(jailSpecs) != 1 || jailSpecs[0].Name != "litellm-tts" || jailSpecs[0].Listen != "127.0.0.1:8320" {
		t.Fatalf("JailDaemons = %+v", jailSpecs)
	}
}

func TestLoopholesStatusReportsPackFreeHTTPProxiesRedactingTokenBytes(t *testing.T) {
	home := evalTempDir(t)
	t.Setenv("HOME", home)
	ws := filepath.Join(home, "code", "explainers")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	tokFile := filepath.Join(home, "secret-token")
	if err := os.WriteFile(tokFile, []byte("super-secret-bearer-value"), 0o600); err != nil {
		t.Fatal(err)
	}

	rawUserCfg, err := jsonx.Decode([]byte(`{
		"http_proxy": {
			"litellm-tts": {
				"url": "http://127.0.0.1:4000",
				"token_file": "` + filepath.ToSlash(tokFile) + `",
				"listen": "127.0.0.1:8320",
				"env": "LITELLM_TTS_URL",
				"workspaces": ["` + filepath.ToSlash(ws) + `"]
			},
			"dormant-api": {
				"url": "https://api.example.com",
				"token_file": "` + filepath.ToSlash(tokFile) + `",
				"listen": "127.0.0.1:8321"
			}
		}
	}`))
	if err != nil {
		t.Fatal(err)
	}

	var out, errBuf bytes.Buffer
	userCfg := rawUserCfg.(*jsonx.OrderedMap)
	rc := Status(Deps{
		Out:            &out,
		Err:            &errBuf,
		Cwd:            ws,
		LoadUserConfig: func() *jsonx.OrderedMap { return userCfg },
	})
	if rc != 0 {
		t.Fatalf("Status rc = %d, stderr = %s", rc, errBuf.String())
	}
	text := out.String()
	if !strings.Contains(text, "[active]") || !strings.Contains(text, "litellm-tts") {
		t.Errorf("Status output missing active litellm-tts:\n%s", text)
	}
	if !strings.Contains(text, "[dormant]") || !strings.Contains(text, "dormant-api") {
		t.Errorf("Status output missing dormant-api:\n%s", text)
	}
	if !strings.Contains(text, tokFile) {
		t.Errorf("Status output should show host token_file path %q:\n%s", tokFile, text)
	}
	if strings.Contains(text, "super-secret-bearer-value") {
		t.Fatal("Status output leaked token_file bytes!")
	}

	// JSON output check.
	out.Reset()
	rc = Status(Deps{
		Out:            &out,
		Err:            &errBuf,
		Cwd:            ws,
		Format:         outfmt.JSON,
		LoadUserConfig: func() *jsonx.OrderedMap { return userCfg },
	})
	if rc != 0 {
		t.Fatalf("Status JSON rc = %d", rc)
	}
	var parsed struct {
		HTTPProxies []HTTPProxyStatusEntry `json:"http_proxies"`
	}
	if err := json.Unmarshal(out.Bytes(), &parsed); err != nil {
		t.Fatalf("Status JSON unmarshal: %v\n%s", err, out.String())
	}
	if len(parsed.HTTPProxies) != 2 {
		t.Fatalf("http_proxies len = %d, want 2", len(parsed.HTTPProxies))
	}
}
