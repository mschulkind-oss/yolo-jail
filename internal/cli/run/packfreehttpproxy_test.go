package run

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

func evalTempDirRun(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("EvalSymlinks: %v", err)
	}
	return dir
}

func TestPackFreeHTTPProxyLaunchSettingsSnapshotDisclosureAndEnv(t *testing.T) {
	home := evalTempDirRun(t)
	t.Setenv("HOME", home)
	ws := filepath.Join(home, "code", "explainers")
	other := filepath.Join(home, "code", "other")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(other, 0o755); err != nil {
		t.Fatal(err)
	}
	tokFile := filepath.Join(home, "tts-token")
	if err := os.WriteFile(tokFile, []byte("secret-tts-token"), 0o600); err != nil {
		t.Fatal(err)
	}

	rawCfg, err := jsonx.Decode([]byte(`{
		"http_proxy": {
			"litellm-tts": {
				"url": "http://127.0.0.1:4000",
				"token_file": "` + filepath.ToSlash(tokFile) + `",
				"listen": "127.0.0.1:8320",
				"env": "LITELLM_TTS_URL",
				"allowed_routes": ["/v1/audio/speech"],
				"allowed_methods": ["POST"],
				"workspaces": ["` + filepath.ToSlash(ws) + `"]
			}
		}
	}`))
	if err != nil {
		t.Fatal(err)
	}

	// 1. Granted workspace: settings plan, private 0600 snapshot, non-suppressible disclosure, and env export.
	cfg := rawCfg.(*jsonx.OrderedMap)
	var stderr bytes.Buffer
	o := &Options{
		Workspace: ws,
		Stderr:    &stderr,
		runtime:   "podman",
	}
	set := o.hostLoopholeSet(cfg)
	if lp, ok := set.Lookup("litellm-tts"); !ok || lp == nil {
		t.Fatalf("hostLoopholeSet in granted ws missing litellm-tts: %v", set.All())
	}
	plan := o.prepareLoopholeSettings(set.All(), cfg)
	if plan == nil || o.startupRefusal != nil {
		t.Fatalf("prepareLoopholeSettings failed: refusal=%v", o.startupRefusal)
	}
	o.publishLoopholeSettings(plan, "test-cname")
	defer o.cleanupSettingsSnapshots()

	snap := o.settingsSnapshots["litellm-tts"]
	if snap == nil {
		t.Fatal("expected private settings snapshot for litellm-tts")
	}
	info, err := os.Stat(snap.path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("snapshot mode = %v, err = %v, want 0600", info.Mode().Perm(), err)
	}
	if !strings.Contains(stderr.String(), "http://127.0.0.1:4000") || !strings.Contains(stderr.String(), "LITELLM_TTS_URL") {
		t.Fatalf("expected non-suppressible disclosure with URL and env var, got:\n%s", stderr.String())
	}

	c := &packChannel{
		userEnv: config.NewHydratedEnv(),
		served:  packload.ServedInJail([]string{"litellm-tts"}).WithListen(map[string]string{"litellm-tts": "127.0.0.1:8320"}),
	}
	env, err := o.composeHTTPProxyClientEnv(cfg, []*packload.Pack(nil), c)
	if err != nil {
		t.Fatalf("composeHTTPProxyClientEnv: %v", err)
	}
	gotURL, ok := env.Values().Get("LITELLM_TTS_URL")
	if !ok || gotURL != "http://127.0.0.1:8320" {
		t.Fatalf("LITELLM_TTS_URL = %q (%v), want http://127.0.0.1:8320", gotURL, ok)
	}

	// 2. Non-granted workspace: zero footprint (PFHP-D6).
	oOther := &Options{
		Workspace: other,
		Stderr:    &bytes.Buffer{},
		runtime:   "podman",
	}
	if lp, ok := oOther.hostLoopholeSet(cfg).Lookup("litellm-tts"); ok {
		t.Fatalf("non-granted workspace got litellm-tts loophole %+v, want none (PFHP-D6)", lp)
	}
	envOther, err := oOther.composeHTTPProxyClientEnv(cfg, nil, &packChannel{userEnv: config.NewHydratedEnv()})
	if err != nil {
		t.Fatalf("composeHTTPProxyClientEnv other: %v", err)
	}
	if envOther.Values().Len() != 0 {
		t.Fatalf("non-granted workspace exported env vars: %v", envOther.Values().Keys())
	}
}

func TestPackFreeHTTPProxyRefusesDuplicateListenAtLaunch(t *testing.T) {
	home := evalTempDirRun(t)
	t.Setenv("HOME", home)
	ws := filepath.Join(home, "code", "explainers")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	tokFile := filepath.Join(home, "tok")
	if err := os.WriteFile(tokFile, []byte("tok"), 0o600); err != nil {
		t.Fatal(err)
	}

	rawCfg, err := jsonx.Decode([]byte(`{
		"http_proxy": {
			"a": {"url": "http://127.0.0.1:4000", "token_file": "` + filepath.ToSlash(tokFile) + `", "listen": "127.0.0.1:8320", "workspaces": ["*"]},
			"b": {"url": "http://127.0.0.1:4001", "token_file": "` + filepath.ToSlash(tokFile) + `", "listen": "127.0.0.1:8320", "workspaces": ["*"]}
		}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	cfg := rawCfg.(*jsonx.OrderedMap)
	o := &Options{Workspace: ws, Stderr: &bytes.Buffer{}, runtime: "podman"}
	set := o.hostLoopholeSet(cfg)
	plan := o.prepareLoopholeSettings(set.All(), cfg)
	if plan != nil || o.startupRefusal == nil || !strings.Contains(o.startupRefusal.Error(), "Duplicate HTTP proxy listen address") {
		t.Fatalf("expected duplicate listen startup refusal, got plan=%v refusal=%v", plan, o.startupRefusal)
	}
}

// TestPackFreeHTTPProxyAppleContainerDeclinedNotice pins PFHP-D8 at the production call site
// (discloseLoopholes): on runtime "container" a granted pack-free proxy names itself and the next
// step, and a workspace it is not granted to prints nothing (PFHP-D6).
func TestPackFreeHTTPProxyAppleContainerDeclinedNotice(t *testing.T) {
	home := evalTempDirRun(t)
	t.Setenv("HOME", home)
	ws := filepath.Join(home, "code", "explainers")
	other := filepath.Join(home, "code", "other")
	for _, d := range []string{ws, other} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	tokFile := filepath.Join(home, "tts-token")
	if err := os.WriteFile(tokFile, []byte("secret-tts-token"), 0o600); err != nil {
		t.Fatal(err)
	}
	rawCfg, err := jsonx.Decode([]byte(`{
		"http_proxy": {
			"litellm-tts": {
				"url": "http://127.0.0.1:4000",
				"token_file": "` + filepath.ToSlash(tokFile) + `",
				"listen": "127.0.0.1:8320",
				"env": "LITELLM_TTS_URL",
				"allowed_routes": ["/v1/audio/speech"],
				"allowed_methods": ["POST"],
				"workspaces": ["` + filepath.ToSlash(ws) + `"]
			}
		}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	cfg := rawCfg.(*jsonx.OrderedMap)

	var granted bytes.Buffer
	og := &Options{Workspace: ws, Stderr: &granted, runtime: "container"}
	og.discloseLoopholes("container", cfg, nil, og.hostServiceNames("container", cfg), nil)
	if !strings.Contains(granted.String(), "litellm-tts") ||
		!strings.Contains(granted.String(), "--setup podman-self") ||
		!strings.Contains(granted.String(), "--setup seatbelt-self") {
		t.Fatalf("granted proxy on container: want notice naming litellm-tts and both setups, got:\n%s", granted.String())
	}

	var ungranted bytes.Buffer
	oo := &Options{Workspace: other, Stderr: &ungranted, runtime: "container"}
	oo.discloseLoopholes("container", cfg, nil, oo.hostServiceNames("container", cfg), nil)
	if strings.Contains(ungranted.String(), "litellm-tts") || strings.Contains(ungranted.String(), "--setup") {
		t.Fatalf("non-granted workspace on container printed a proxy notice (PFHP-D6/D8): %q", ungranted.String())
	}
}
