package packoverlay

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/agentcfg"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

// AP-D20: when two active profiles both overlay a shared key and pack order disagrees with
// active-set order, the primary (index 0) lands last and wins in Compose; reordering the
// active set flips the winner and Applied() reflects the winning order.
func TestProfileGatedOverlaySetOrderPrimaryWinsAndReorderFlips(t *testing.T) {
	owner := ownerPack("claude")
	packs := []*packload.Pack{
		owner,
		gatedOverlayPack("zai", "claude/settings", "zai", map[string]any{"shared": "from-zai", "onlyZai": true}),
		gatedOverlayPack("openrouter", "claude/settings", "openrouter", map[string]any{"shared": "from-openrouter", "onlyOR": true}),
	}
	surfaces, _ := owner.SurfacesFor(true)
	surface := surfaces[0]

	// Pack order has openrouter AFTER zai, but active set has zai primary: zai must win.
	setZaiFirst := Collect(packs, true, map[string][]string{"claude": {"zai", "openrouter"}})
	if len(setZaiFirst.Problems) != 0 || len(setZaiFirst.Orphans) != 0 {
		t.Fatalf("clean set reported problems=%v orphans=%+v", setZaiFirst.Problems, setZaiFirst.Orphans)
	}
	gotZaiFirst := setZaiFirst.For("claude", "settings")
	if len(gotZaiFirst) != 2 || gotZaiFirst[0].Pack != "openrouter" || gotZaiFirst[1].Pack != "zai" {
		t.Fatalf("zai primary should place zai last (winner), got %+v", gotZaiFirst)
	}
	applied := setZaiFirst.Applied()
	if len(applied) != 1 || !reflect.DeepEqual(applied[0].Packs, []string{"openrouter", "zai"}) {
		t.Fatalf("Applied() should report fold order with primary last, got %+v", applied)
	}
	resZai, err := agentcfg.Compose(agentcfg.Inputs{Surface: surface, Overlays: gotZaiFirst})
	if err != nil {
		t.Fatalf("Compose(zai primary): %v", err)
	}
	docZai := resZai.ConfigMap()
	if docZai["shared"] != "from-zai" || docZai["onlyZai"] != true || docZai["onlyOR"] != true {
		t.Fatalf("zai primary must win shared key while keeping disjoint keys, got %#v", docZai)
	}

	// Reordering the active set flips the winner without changing pack order.
	setORFirst := Collect(packs, true, map[string][]string{"claude": {"openrouter", "zai"}})
	gotORFirst := setORFirst.For("claude", "settings")
	if len(gotORFirst) != 2 || gotORFirst[0].Pack != "zai" || gotORFirst[1].Pack != "openrouter" {
		t.Fatalf("openrouter primary should place openrouter last (winner), got %+v", gotORFirst)
	}
	resOR, err := agentcfg.Compose(agentcfg.Inputs{Surface: surface, Overlays: gotORFirst})
	if err != nil {
		t.Fatalf("Compose(openrouter primary): %v", err)
	}
	docOR := resOR.ConfigMap()
	if docOR["shared"] != "from-openrouter" {
		t.Fatalf("reordering active set must flip winner to openrouter, got %#v", docOR)
	}
}

// AP-D20 tie-breaker: two packs gating on the SAME profile share the same set index, so
// pack-then-declaration order is preserved (later pack still wins), even when a secondary
// profile sits between them in pack order.
func TestProfileGatedOverlaySameProfileTieBreakerKeepsPackOrder(t *testing.T) {
	packs := []*packload.Pack{
		ownerPack("claude"),
		gatedOverlayPack("zai-base", "claude/settings", "zai", map[string]any{"k": "base"}),
		gatedOverlayPack("openrouter", "claude/settings", "openrouter", map[string]any{"k": "secondary"}),
		gatedOverlayPack("local", "claude/settings", "zai", map[string]any{"k": "local"}),
	}
	set := Collect(packs, true, map[string][]string{"claude": {"zai", "openrouter"}})
	got := set.For("claude", "settings")
	gotPacks := make([]string, len(got))
	for i, ov := range got {
		gotPacks[i] = ov.Pack
	}
	want := []string{"openrouter", "zai-base", "local"}
	if !reflect.DeepEqual(gotPacks, want) {
		t.Fatalf("same-profile tie-breaker order = %v, want %v", gotPacks, want)
	}
}

// AP-D20 slot-preserving invariant: ungated overlays stay in their exact pack-order slots,
// so an ungated overlay in an earlier pack is overridden by profile-gated overlays and an
// ungated overlay in a later pack (such as local) still outranks the primary profile.
func TestProfileGatedOverlayPreservesUngatedSlotPositions(t *testing.T) {
	packs := []*packload.Pack{
		ownerPack("claude"),
		overlayPack("base-defaults", "claude/settings", map[string]any{"k": "base"}),
		gatedOverlayPack("zai", "claude/settings", "zai", map[string]any{"k": "zai"}),
		gatedOverlayPack("openrouter", "claude/settings", "openrouter", map[string]any{"k": "openrouter"}),
		overlayPack("local", "claude/settings", map[string]any{"k": "local"}),
	}
	set := Collect(packs, true, map[string][]string{"claude": {"zai", "openrouter"}})
	got := set.For("claude", "settings")
	gotPacks := make([]string, len(got))
	for i, ov := range got {
		gotPacks[i] = ov.Pack
	}
	want := []string{"base-defaults", "openrouter", "zai", "local"}
	if !reflect.DeepEqual(gotPacks, want) {
		t.Fatalf("ungated slots must stay fixed while gated slots reorder: got %v, want %v", gotPacks, want)
	}
}

// AP-D20 conventional overlays: overlays/<agent>-<surface>@<profile>.<ext> participate in
// the same set-order precedence rule as manifest [[config-overlay]] declarations.
func TestConventionalProfileGatedOverlayFollowsSetOrder(t *testing.T) {
	writePack := func(name, filename, body string) *packload.Pack {
		root := t.TempDir()
		dir := filepath.Join(root, "overlays")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, filename), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		p, problems := packload.LoadDir(root, name)
		if len(problems) != 0 {
			t.Fatalf("LoadDir(%s): %v", name, problems)
		}
		return p
	}

	packs := []*packload.Pack{
		ownerPack("claude"),
		writePack("zai", "claude-settings@zai.jsonc", `{"shared":"from-zai"}`),
		writePack("openrouter", "claude-settings@openrouter.jsonc", `{"shared":"from-openrouter"}`),
	}
	set := Collect(packs, true, map[string][]string{"claude": {"zai", "openrouter"}})
	if len(set.Problems) != 0 || len(set.Orphans) != 0 {
		t.Fatalf("conventional overlays reported problems=%v orphans=%+v", set.Problems, set.Orphans)
	}
	got := set.For("claude", "settings")
	if len(got) != 2 || got[0].Pack != "openrouter" || got[1].Pack != "zai" {
		t.Fatalf("conventional gated overlays must follow set order (primary last), got %+v", got)
	}
}
