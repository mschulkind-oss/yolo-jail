package packs_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
)

// claudepluginseed_test.go pins the shipped claude pack's plugin seed (MOD-D2,
// docs/research/claude-code-mods-management.md): three optional, same-platform, read-only mounts
// of the host's plugin state into /ctx/claude-plugin-seed, and one jail-only env that names the
// seed directory only when its marker file crossed. It pins the declarations, not the delivery:
// the argv, the env gate and the silent no-op are driven from internal/cli/run
// (claudepluginseed_test.go there), which runs the production assembly over this manifest.

// seedMount is the part of a mount declaration this test pins: where it comes from, where it
// lands, and its two delivery modifiers.
type seedMount struct {
	Host, Into       string
	Optional, SameOS bool
}

// claudeSeedMounts is the exact set of seed mounts the claude pack declares, in declaration order.
var claudeSeedMounts = []seedMount{
	{Host: ".claude/plugins/cache", Into: "claude-plugin-seed/cache", Optional: true, SameOS: true},
	{Host: ".claude/plugins/marketplaces", Into: "claude-plugin-seed/marketplaces", Optional: true, SameOS: true},
	{Host: ".claude/plugins/known_marketplaces.json", Into: "claude-plugin-seed/known_marketplaces.json", Optional: true, SameOS: true},
}

// TestClaudePackDeclaresExactlyTheThreePluginSeedMounts pins c1: the three declarations, their
// modifiers, and no mount of the plugin state's data/ or store/ subtrees (saved state stays
// workspace-local, so it never crosses).
func TestClaudePackDeclaresExactlyTheThreePluginSeedMounts(t *testing.T) {
	m := shippedManifest(t, "claude")
	var got []seedMount
	for _, c := range m.Contributes {
		if c.Kind != packdecl.KindMount {
			continue
		}
		got = append(got, seedMount{Host: c.Host, Into: c.Into, Optional: c.Optional, SameOS: c.SamePlatform})
		if strings.Contains(c.Host, "/data") || strings.Contains(c.Host, "/store") ||
			strings.Contains(c.Into, "data") || strings.Contains(c.Into, "store") {
			t.Errorf("claude mounts %q → %q: the plugin state's data/ or store/ must never cross", c.Host, c.Into)
		}
	}
	if !reflect.DeepEqual(got, claudeSeedMounts) {
		t.Errorf("claude's mount declarations:\n got  %+v\n want %+v", got, claudeSeedMounts)
	}
}

// TestClaudePackSeedEnvIsGatedOnTheMarkerMount pins c2: one jail-only env contribution, waiting
// on exactly the marker file's mount, exporting exactly the seed directory and nothing else.
func TestClaudePackSeedEnvIsGatedOnTheMarkerMount(t *testing.T) {
	m := shippedManifest(t, "claude")
	var seedEnv []packdecl.Contribution
	for _, c := range m.Contributes {
		if c.Kind == packdecl.KindEnv && c.WhenMount != "" {
			seedEnv = append(seedEnv, c)
		}
	}
	if len(seedEnv) != 1 {
		t.Fatalf("claude declares %d when_mount env contributions, want exactly 1", len(seedEnv))
	}
	env := seedEnv[0]
	if !env.JailOnly {
		t.Errorf("the seed env is not jail_only: it would export at yolo host")
	}
	if env.WhenMount != "claude-plugin-seed/known_marketplaces.json" {
		t.Errorf("when_mount = %q, want the marker file's mount", env.WhenMount)
	}
	want := map[string]string{"CLAUDE_CODE_PLUGIN_SEED_DIR": "/ctx/claude-plugin-seed"}
	if !reflect.DeepEqual(env.Vars, want) {
		t.Errorf("seed env vars = %v, want exactly %v", env.Vars, want)
	}
	if env.Profile != "" || env.Platform != "" || env.Bin != "" {
		t.Errorf("seed env is profile/platform/bin-gated (%q/%q/%q): it must be unconditional on the launch", env.Profile, env.Platform, env.Bin)
	}
}
