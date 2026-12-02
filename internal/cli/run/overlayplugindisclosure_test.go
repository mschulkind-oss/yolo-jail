package run

// overlayplugindisclosure_test.go pins MOD-D3
// (docs/research/claude-code-mods-management.md#MOD-D3): any pack whose config-overlay
// enables marketplace plugins via `enabledPlugins` or declares `extraKnownMarketplaces` gets
// an unsuppressible launch disclosure line naming the pack and the plugin ids / marketplaces.

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

func loadOverlayDisclosurePack(t *testing.T, name string, files map[string]string) *packload.Pack {
	t.Helper()
	root := filepath.Join(t.TempDir(), name)
	for rel, body := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	p, probs := packload.LoadDir(root, name)
	if len(probs) != 0 {
		t.Fatalf("LoadDir(%s): %v", name, probs)
	}
	return p
}

func discloseOverlayPack(p *packload.Pack) string {
	var buf bytes.Buffer
	o := Options{Stderr: &buf}
	o.notePackJailCode("podman", []*packload.Pack{p}, nil)
	return buf.String()
}

func TestOverlayPluginDisclosureNamesEnabledPluginsAndMarketplaces(t *testing.T) {
	t.Run("declared config-overlay with enabledPlugins and inline marketplace", func(t *testing.T) {
		p := loadOverlayDisclosurePack(t, "team-mods", map[string]string{
			"pack.toml": `name = "team-mods"

[[config-overlay]]
surface = "claude/settings"
[config-overlay.set.enabledPlugins]
"beta@acme" = true
"alpha@acme" = true
"disabled@acme" = false
[config-overlay.set.extraKnownMarketplaces.acme]
source = { source = "settings", plugins = [] }
`,
		})
		got := discloseOverlayPack(p)
		for _, want := range []string{
			"This launch delivers pack code that runs inside the jail:",
			"team-mods: enables plugins via config-overlay: alpha@acme, beta@acme (declares marketplace: acme)",
		} {
			if !strings.Contains(got, want) {
				t.Errorf("disclosure missing %q:\n%s", want, got)
			}
		}
		if strings.Contains(got, "disabled@acme") {
			t.Errorf("disabled plugin (false) must not be disclosed as enabled:\n%s", got)
		}
	})

	t.Run("declared config-overlay enabling a single plugin with no marketplace", func(t *testing.T) {
		p := loadOverlayDisclosurePack(t, "official-mod", map[string]string{
			"pack.toml": `name = "official-mod"

[[config-overlay]]
surface = "claude/settings"
[config-overlay.set.enabledPlugins]
"status@claude-plugins-official" = true
`,
		})
		got := discloseOverlayPack(p)
		want := "official-mod: enables plugin via config-overlay: status@claude-plugins-official"
		if !strings.Contains(got, want) {
			t.Errorf("disclosure missing %q:\n%s", want, got)
		}
	})

	t.Run("declared config-overlay declaring marketplaces only", func(t *testing.T) {
		p := loadOverlayDisclosurePack(t, "mp-only", map[string]string{
			"pack.toml": `name = "mp-only"

[[config-overlay]]
surface = "claude/settings"
[config-overlay.set.extraKnownMarketplaces.corp]
source = { source = "github", repo = "corp/plugins" }
`,
		})
		got := discloseOverlayPack(p)
		want := "mp-only: declares plugin marketplace via config-overlay: corp"
		if !strings.Contains(got, want) {
			t.Errorf("disclosure missing %q:\n%s", want, got)
		}
	})

	t.Run("conventional overlays/ file enabling a plugin is disclosed", func(t *testing.T) {
		p := loadOverlayDisclosurePack(t, "conv-mod", map[string]string{
			"overlays/settings.json": `{"enabledPlugins":{"conv@acme":true}}`,
		})
		got := discloseOverlayPack(p)
		want := "conv-mod: enables plugin via config-overlay: conv@acme"
		if !strings.Contains(got, want) {
			t.Errorf("disclosure missing %q:\n%s", want, got)
		}
	})

	t.Run("config-overlay with only false or null entries prints nothing", func(t *testing.T) {
		p := loadOverlayDisclosurePack(t, "quiet-overlay", map[string]string{
			"pack.json": `{"name":"quiet-overlay","contributes":[{"kind":"config-overlay","surface":"claude/settings","config":{"managed":{"enabledPlugins":{"off@acme":false,"cleared@acme":null},"extraKnownMarketplaces":{"gone":null},"theme":"dark"}}}]}`,
		})
		if got := discloseOverlayPack(p); got != "" {
			t.Errorf("overlay enabling no plugins and declaring no marketplaces must print nothing:\n%s", got)
		}
	})

	t.Run("unsuppressible under quietest launch environment", func(t *testing.T) {
		t.Setenv("YOLO_NO_BANNER", "1")
		t.Setenv("NO_COLOR", "1")
		p := loadOverlayDisclosurePack(t, "unsuppressible-mod", map[string]string{
			"pack.toml": `name = "unsuppressible-mod"

[[config-overlay]]
surface = "claude/settings"
[config-overlay.set.enabledPlugins]
"watch@acme" = true
`,
		})
		if got := discloseOverlayPack(p); !strings.Contains(got, "watch@acme") {
			t.Errorf("overlay plugin disclosure was suppressed:\n%s", got)
		}
	})
}
