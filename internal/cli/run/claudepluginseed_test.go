package run

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/packs"
)

// claudepluginseed_test.go drives the SHIPPED claude pack (packs/claude/pack.toml, MOD-D2) through
// the production assembly: the argv that binds the host's plugin seed read-only, the env that
// names it only when its marker crossed, and the silent no-op when the host has no plugin state.
// The declarations themselves are pinned in packs/claudepluginseed_test.go.

// shippedClaudePack loads packs/claude as a launch loads it: a directory named for the pack,
// read by packload.LoadDir.
func shippedClaudePack(t *testing.T) *packload.Pack {
	t.Helper()
	raw, err := packs.FS.ReadFile("claude/pack.toml")
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(t.TempDir(), "claude")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "pack.toml"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	p, probs := packload.LoadDir(root, "claude")
	if len(probs) > 0 {
		t.Fatalf("load shipped claude pack: %v", probs)
	}
	// Guard the fixture itself: a pack that reads as empty would make every "absent" case pass
	// for the wrong reason.
	if len(p.Decl.Contributes) == 0 {
		t.Fatal("the shipped claude pack loaded with no contributions: the fixture reads nothing")
	}
	return p
}

// hostPluginState writes the host paths the seed names, under home/.claude/plugins.
func hostPluginState(t *testing.T, home string, dirs []string, marker bool) {
	t.Helper()
	plugins := filepath.Join(home, ".claude", "plugins")
	for _, d := range dirs {
		if err := os.MkdirAll(filepath.Join(plugins, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if marker {
		if err := os.WriteFile(filepath.Join(plugins, "known_marketplaces.json"), []byte("{}"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// TestClaudeSeedBindsEveryAvailablePathReadOnlyAndNamesItsDirectory: with the whole host state
// present, each seed path is a read-only bind under /ctx/claude-plugin-seed, and the env names
// the seed directory.
func TestClaudeSeedBindsEveryAvailablePathReadOnlyAndNamesItsDirectory(t *testing.T) {
	home := t.TempDir()
	hostPluginState(t, home, []string{"cache", "marketplaces"}, true)
	argv, _, env, _ := launchWithPacksIn(t, home, []*packload.Pack{shippedClaudePack(t)})

	joined := strings.Join(argv, " ")
	for _, dest := range []string{
		"/ctx/claude-plugin-seed/cache:ro",
		"/ctx/claude-plugin-seed/marketplaces:ro",
		"/ctx/claude-plugin-seed/known_marketplaces.json:ro",
	} {
		if !strings.Contains(joined, dest) {
			t.Errorf("argv does not bind %s read-only:\n%s", dest, joined)
		}
	}
	if strings.Contains(joined, "/data") || strings.Contains(joined, "/store") {
		t.Errorf("argv carries the plugin state's data/ or store/ subtree:\n%s", joined)
	}
	if got := env["CLAUDE_CODE_PLUGIN_SEED_DIR"]; got != "/ctx/claude-plugin-seed" {
		t.Errorf("CLAUDE_CODE_PLUGIN_SEED_DIR = %q, want /ctx/claude-plugin-seed", got)
	}
}

// TestClaudeSeedNamesItsDirectoryOnlyWithTheMarkerFile: the marker file alone decides the env.
// Without it the seed directories may still bind, but no variable is exported.
func TestClaudeSeedNamesItsDirectoryOnlyWithTheMarkerFile(t *testing.T) {
	home := t.TempDir()
	hostPluginState(t, home, []string{"cache"}, false)
	argv, _, env, _ := launchWithPacksIn(t, home, []*packload.Pack{shippedClaudePack(t)})

	if !strings.Contains(strings.Join(argv, " "), "/ctx/claude-plugin-seed/cache:ro") {
		t.Errorf("the present cache directory is not bound read-only:\n%s", strings.Join(argv, " "))
	}
	if _, ok := env["CLAUDE_CODE_PLUGIN_SEED_DIR"]; ok {
		t.Errorf("CLAUDE_CODE_PLUGIN_SEED_DIR exported without known_marketplaces.json")
	}
}

// TestClaudeSeedIsASilentNoOpWithNoHostPluginDirectory: a host with no ~/.claude/plugins at all
// gets no seed mount, no seed env, no seed disclosure and no warning. The launch goes on as it
// does for any optional mount.
func TestClaudeSeedIsASilentNoOpWithNoHostPluginDirectory(t *testing.T) {
	home := t.TempDir()
	argv, _, env, disclosure := launchWithPacksIn(t, home, []*packload.Pack{shippedClaudePack(t)})

	if joined := strings.Join(argv, " "); strings.Contains(joined, "claude-plugin-seed") {
		t.Errorf("argv binds a seed path the host does not have:\n%s", joined)
	}
	if _, ok := env["CLAUDE_CODE_PLUGIN_SEED_DIR"]; ok {
		t.Errorf("CLAUDE_CODE_PLUGIN_SEED_DIR exported with no host plugin directory")
	}
	if strings.Contains(disclosure, "claude-plugin-seed") || strings.Contains(disclosure, "CLAUDE_CODE_PLUGIN_SEED_DIR") {
		t.Errorf("a seed the launch did not deliver is disclosed:\n%s", disclosure)
	}
	if strings.Contains(strings.ToLower(disclosure), "warn") {
		t.Errorf("an absent optional seed produced a warning:\n%s", disclosure)
	}
}
