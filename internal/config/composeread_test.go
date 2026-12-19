package config

import (
	"fmt"
	"path/filepath"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
)

// ComposeWithWorkspaceRead over the gate's own read is LoadConfig: the user scope under it and
// the workspace config over it, so a caller comparing the two learns only whether the workspace
// files changed between its reads.
func TestComposeWithWorkspaceReadIsLoadConfig(t *testing.T) {
	ws := t.TempDir()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("YOLO_VERSION", "")
	mustWrite(t, filepath.Join(home, ".config", "yolo-jail", "config.jsonc"),
		`{ "packages": ["jq"], "network": { "mode": "bridge" } }`)
	mustWrite(t, filepath.Join(ws, "yolo-jail.jsonc"), `{ "packages": ["ripgrep"], "network": { "ports": ["8000:8000"] } }`)
	mustWrite(t, filepath.Join(ws, "yolo-jail.local.jsonc"), `{ "env": { "A": "1" } }`)

	loaded, err := LoadConfig(ws, true, func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	read, err := ReadWorkspaceForGate(ws)
	if err != nil {
		t.Fatal(err)
	}
	composed, err := ComposeWithWorkspaceRead(ws, read.Config)
	if err != nil {
		t.Fatal(err)
	}
	a, _ := jsonx.DumpsSnapshot(loaded)
	b, _ := jsonx.DumpsSnapshot(composed)
	if a != b {
		t.Errorf("composed over the gate's read:\n%s\nwant LoadConfig's:\n%s", b, a)
	}

	// A different workspace read composes to a different config.
	other := jsonx.NewOrderedMap()
	other.Set("packages", []any{"htop"})
	c, err := ComposeWithWorkspaceRead(ws, other)
	if err != nil {
		t.Fatal(err)
	}
	if s, _ := jsonx.DumpsSnapshot(c); s == a {
		t.Error("a different workspace read composed to the same config")
	}
}

func TestComposeWithWorkspaceReadPreservesTrialAndImportedLayers(t *testing.T) {
	for _, trialMode := range []bool{false, true} {
		t.Run(map[bool]string{false: "imported", true: "trial"}[trialMode], func(t *testing.T) {
			ws := t.TempDir()
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("XDG_CONFIG_HOME", "")
			t.Setenv("YOLO_USER_LAYER", "")
			mustWrite(t, filepath.Join(home, ".config", "yolo-jail", "config.toml"), "packs = []\n")
			mustWrite(t, filepath.Join(ws, "yolo-jail.toml"), "install.nix = ['jq']\n")
			body := []byte(fmt.Sprintf("workspace = %q\npacks = ['codex']\n[imported]\ntool = 'test'\nversion = '1'\ndate = '2026-12-18'\n", ws))
			var trial *TrialLayer
			if trialMode {
				trial = &TrialLayer{Workspace: ws, TOML: body, Tool: "test"}
			} else {
				mustWrite(t, ImportedFilePath(ws), string(body))
			}
			loaded, _, err := LoadConfigWithSourcesAndTrial(ws, true, func(string) {}, trial)
			if err != nil {
				t.Fatal(err)
			}
			read, err := ReadWorkspaceForGate(ws)
			if err != nil {
				t.Fatal(err)
			}
			composed, err := ComposeWithWorkspaceReadAndTrial(ws, read.Config, trial)
			if err != nil {
				t.Fatal(err)
			}
			a, _ := jsonx.DumpsSnapshot(loaded)
			b, _ := jsonx.DumpsSnapshot(composed)
			if a != b {
				t.Fatalf("recomposed %s want %s", b, a)
			}
		})
	}
}
