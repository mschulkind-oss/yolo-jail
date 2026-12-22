package packload

import (
	"strings"
	"testing"
)

// modifierprojection_test.go pins what the m1 modifiers carry past the manifest: the honored
// mount view (Pack.HonoredMounts) keeps from/into and both modifiers, and the static footprint
// still claims every declared conditional mount and env var, annotated with its condition.

func TestHonoredMountsKeepModifiers(t *testing.T) {
	p := &Pack{Name: "claude", Decl: declFrom(t, `{"name":"claude","contributes":[
		{"kind":"mount","host":".claude/plugins/cache","into":"claude-plugin-seed/cache","optional":true,"same_platform":true},
		{"kind":"mount","host":".claude/plugins/known_marketplaces.json","into":"claude-plugin-seed/known_marketplaces.json","optional":true},
		{"kind":"mount","host":".plain","into":"plain"}]}`)}
	granted, refused := p.HonoredMounts()
	if len(refused) != 0 {
		t.Fatalf("nothing is refused, got %v", refused)
	}
	if len(granted) != 3 {
		t.Fatalf("got %d granted mounts, want 3: %+v", len(granted), granted)
	}
	cache, file, plain := granted[0], granted[1], granted[2]
	if cache.From != ".claude/plugins/cache" || cache.To != "claude-plugin-seed/cache" || !cache.Optional || !cache.SamePlatform {
		t.Errorf("cache mount lost from/into/modifiers: %+v", cache)
	}
	if file.From != ".claude/plugins/known_marketplaces.json" || !file.Optional || file.SamePlatform {
		t.Errorf("file mount modifiers wrong: %+v", file)
	}
	if plain.Optional || plain.SamePlatform {
		t.Errorf("plain mount must carry no modifiers: %+v", plain)
	}
}

func TestFootprintAnnotatesConditionalMountsAndEnv(t *testing.T) {
	p := &Pack{Name: "claude", Decl: declFrom(t, `{"name":"claude","contributes":[
		{"kind":"mount","host":".claude/plugins/cache","into":"claude-plugin-seed/cache","optional":true,"same_platform":true},
		{"kind":"env","jail_only":true,"when_mount":"claude-plugin-seed/cache","vars":{"SEED_UNGATED":"/ctx/seed"}},
		{"kind":"env","profile":"bedrock","when_mount":"claude-plugin-seed/cache","vars":{"SEED_GATED":"/ctx/seed"}},
		{"kind":"env","profile":"bedrock","vars":{"PLAIN_GATED":"1"}},
		{"kind":"env","vars":{"PLAIN":"1"}}]}`)}
	claims := claimSet(FootprintOf(p))

	mount, ok := claims["mount .claude/plugins/cache"]
	if !ok {
		t.Fatalf("conditional mount dropped from the static footprint: %v", claims)
	}
	for _, want := range []string{"optional", "same_platform"} {
		if !strings.Contains(mount.Detail, want) {
			t.Errorf("mount Detail %q does not annotate %q", mount.Detail, want)
		}
	}

	ungated, ok := claims["env SEED_UNGATED"]
	if !ok {
		t.Fatalf("ungated when_mount env dropped from the static footprint: %v", claims)
	}
	if !strings.Contains(ungated.Detail, `mount into "claude-plugin-seed/cache"`) {
		t.Errorf("ungated when_mount env Detail %q does not name its mount", ungated.Detail)
	}

	gated, ok := claims["env SEED_GATED"]
	if !ok {
		t.Fatalf("gated when_mount env dropped from the static footprint: %v", claims)
	}
	if !strings.Contains(gated.Detail, `mount into "claude-plugin-seed/cache"`) || !strings.Contains(gated.Detail, `"bedrock"`) {
		t.Errorf("gated when_mount env Detail %q must name both its gate and its mount", gated.Detail)
	}

	// A gated env with no when_mount is claimed exactly as before, once, with its gate.
	if c, ok := claims["env PLAIN_GATED"]; !ok || strings.Contains(c.Detail, "mount into") {
		t.Errorf("plain gated env claim changed: %+v", c)
	}
	if _, ok := claims["env PLAIN"]; !ok {
		t.Errorf("plain ungated env claim missing")
	}
}

// TestGatedWhenMountEnvCountedOnce: the gated when_mount var is claimed once, not by both the
// gated loop and the ungated loop.
func TestGatedWhenMountEnvCountedOnce(t *testing.T) {
	p := &Pack{Name: "claude", Decl: declFrom(t, `{"name":"claude","contributes":[
		{"kind":"env","profile":"bedrock","when_mount":"x/y","vars":{"ONCE":"1"}}]}`)}
	n := 0
	for _, c := range FootprintOf(p).Claims {
		if c.Target == "ONCE" {
			n++
		}
	}
	if n != 1 {
		t.Errorf("gated when_mount env claimed %d times, want 1", n)
	}
}
