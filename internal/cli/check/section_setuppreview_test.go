package check

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
)

func TestSectionSetupPreviewInertKeysAndDepcheck(t *testing.T) {
	home := t.TempDir()
	ws := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("YOLO_VERSION", "")
	t.Chdir(ws)

	cfgDir := filepath.Join(home, ".config", "yolo-jail")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Configure claude pack so depcheck probes its declared install_hints.
	if err := os.WriteFile(filepath.Join(cfgDir, "config.toml"), []byte("packs = [\"claude\"]\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	merged := jsonx.NewOrderedMap()
	merged.Set("packages", []any{"ripgrep"})
	merged.Set("mounts", []any{"/data:/ctx/data:ro"})
	net := jsonx.NewOrderedMap()
	net.Set("mode", "bridge")
	merged.Set("network", net)

	var out bytes.Buffer
	opts := Options{
		Setup:   "host-self",
		IsMacOS: false,
		Getenv:  func(string) string { return "" },
		LookPath: func(bin string) (string, bool) {
			if bin == "claude" {
				return "/usr/local/bin/claude", true
			}
			return "", false
		},
		Stdout: &out,
	}
	r := newReporter(&out, false)
	opts.sectionSetupPreview(r, merged)

	got := out.String()
	for _, want := range []string{
		"Setup Preview (host-self / host)",
		"packages (1 declared)",
		"mounts — inert at host-self",
		"network.* — inert at host-self",
		"dep claude present (/usr/local/bin/claude)",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("sectionSetupPreview missing %q:\n%s", want, got)
		}
	}

	// Missing claude reports dep missing with remedy.
	out.Reset()
	opts.LookPath = func(bin string) (string, bool) { return "", false }
	r2 := newReporter(&out, false)
	opts.sectionSetupPreview(r2, merged)
	if !strings.Contains(out.String(), "dep claude missing") {
		t.Errorf("expected missing dep warning for claude:\n%s", out.String())
	}
}
