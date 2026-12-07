package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
)

func setupCLIImportedEnv(t *testing.T) (home, ws string) {
	t.Helper()
	tmp := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(tmp); err == nil {
		tmp = resolved
	}
	home = filepath.Join(tmp, "home")
	ws = filepath.Join(tmp, "ws")
	if err := os.MkdirAll(filepath.Join(home, ".config", "yolo-jail", "workspaces"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("XDG_DATA_HOME", "")
	t.Chdir(ws)

	impPath := config.ImportedFilePath(ws)
	impBody := `workspace = "` + ws + `"
packs = ["codex"]
workspace_readonly = [".safehouse"]
setup = "podman-self"

[imported]
tool = "safehouse"
version = "1.0.0"
date = "2026-12-07"
[imported.lock_hashes]
".safehouse" = "deadbeef"
`
	if err := os.WriteFile(impPath, []byte(impBody), 0o600); err != nil {
		t.Fatal(err)
	}
	return home, ws
}

func TestYoloConfigDumpIncludesImportedLayerAndSourceLocks(t *testing.T) {
	_, ws := setupCLIImportedEnv(t)
	if err := os.WriteFile(filepath.Join(ws, "yolo-jail.jsonc"), []byte(`{"workspace_readonly": []}`), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errw bytes.Buffer
	rc := configDump(nil, &out, &errw)
	if rc != 0 {
		t.Fatalf("configDump rc=%d stderr=%s", rc, errw.String())
	}
	var parsed map[string]any
	if err := json.Unmarshal(out.Bytes(), &parsed); err != nil {
		t.Fatalf("invalid JSON from configDump: %v\n%s", err, out.String())
	}
	if parsed["setup"] != "podman-self" {
		t.Fatalf("configDump setup = %v, want podman-self", parsed["setup"])
	}
	ro, _ := parsed["workspace_readonly"].([]any)
	if len(ro) != 1 || ro[0] != ".safehouse" {
		t.Fatalf("configDump workspace_readonly = %v, want [.safehouse]", ro)
	}
}

func TestYoloConfigWhyAttributesImportedLayer(t *testing.T) {
	_, ws := setupCLIImportedEnv(t)
	impPath := config.ImportedFilePath(ws)
	var out, errw bytes.Buffer
	rc := configWhy([]string{"setup"}, &out, &errw)
	if rc != 0 {
		t.Fatalf("configWhy rc=%d stderr=%s", rc, errw.String())
	}
	got := out.String()
	if !strings.Contains(got, "podman-self") || !strings.Contains(got, filepath.Base(impPath)) {
		t.Fatalf("configWhy output did not attribute imported setup to %s:\n%s", impPath, got)
	}
}

func TestHostNotchExcludesImportedLayer(t *testing.T) {
	_, _ = setupCLIImportedEnv(t)
	// Host-notch readers (UserScopeConfig / LoadPacks) must NOT consume .imported.toml.
	userCfg := config.UserScopeConfigOrEmpty()
	if v, ok := userCfg.Get("setup"); ok {
		t.Fatalf("UserScopeConfigOrEmpty leaked imported setup: %v", v)
	}
	if v, ok := userCfg.Get("packs"); ok {
		t.Fatalf("UserScopeConfigOrEmpty leaked imported packs: %v", v)
	}
	sel := loadedHostPacks(userCfg, "codex", "")
	for _, p := range sel.packs {
		if p.Name == "codex" {
			t.Fatalf("host pack selection leaked imported codex pack: %+v", sel.packs)
		}
	}
	// `yolo host -- codex` refuses because codex is not configured in user scope,
	// proving `yolo host --` does not consume `.imported.toml`.
	var out, errw bytes.Buffer
	rc := hostMain([]string{"--", "codex"}, &out, &errw, false, strings.NewReader(""))
	if rc == 0 {
		t.Fatalf("yolo host -- codex unexpectedly succeeded; it must not read .imported.toml")
	}
	// `yolo host apply` also must not consume `.imported.toml`.
	out.Reset()
	errw.Reset()
	_ = hostMain([]string{"apply"}, &out, &errw, false, strings.NewReader(""))
	if strings.Contains(out.String()+errw.String(), "codex") {
		t.Fatalf("yolo host apply mentioned imported codex pack:\nstdout=%s\nstderr=%s", out.String(), errw.String())
	}
}
