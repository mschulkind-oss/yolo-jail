package packload

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// foreignFixture writes a pack tree from path→content and loads it.
func foreignFixture(t *testing.T, name string, files map[string]string) *Pack {
	t.Helper()
	root := t.TempDir()
	for rel, body := range files {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	p, probs := LoadDir(root, name)
	if len(probs) != 0 {
		t.Fatalf("loading fixture %s: %v", name, probs)
	}
	return p
}

// TestForeignParentDeliveriesFollowTheNarrowRule pins FS-D8's rule over both spellings of a
// path-addressed destination (a [[files]] entry and a home/ file): it fires only where a known,
// unselected pack declares the folder as state, names that pack's tree slot when one holds the
// destination, and is silent for the nested case and for a folder no known pack claims.
func TestForeignParentDeliveriesFollowTheNarrowRule(t *testing.T) {
	owner := foreignFixture(t, "probe", map[string]string{"pack.toml": `agent = "probe"
name = "probe"

[[exposes]]
accepts = "tree"
into = ".probe/agents"
name = "agents"

[[state]]
at = ".probe"
`})
	byEntry := foreignFixture(t, "content", map[string]string{
		"pack.toml":         "name = \"content\"\n\n[[files]]\nfrom = \"files/agents\"\ninto = \".probe/agents\"\n",
		"files/agents/a.md": "x\n",
	})
	byHome := foreignFixture(t, "homecontent", map[string]string{"home/.probe/x": "x\n"})
	unclaimed := foreignFixture(t, "tmuxish", map[string]string{"home/.tmux/plugins/p": "x\n"})
	gated := foreignFixture(t, "gated", map[string]string{
		"pack.toml":  "name = \"gated\"\n\n[[files]]\nfrom = \"files/h.sh\"\ninto = \".probe/hooks/h.sh\"\nwhen_pack = \"probe\"\n",
		"files/h.sh": "x\n",
	})

	got := ForeignParentDeliveries([]*Pack{byEntry, byHome, unclaimed, gated}, []*Pack{owner})
	if len(got) != 2 {
		t.Fatalf("findings = %+v, want one for the [[files]] entry and one for the home/ file", got)
	}
	if got[0].Pack != "content" || got[0].Target != "probe/agents" || got[0].StateDir != ".probe" {
		t.Errorf("the [[files]] finding = %+v, want pack content, target probe/agents, state .probe", got[0])
	}
	if !strings.Contains(got[0].NextStep(), `to = "probe/agents"`) {
		t.Errorf("the next step does not name the slot address: %s", got[0].NextStep())
	}
	if got[1].Pack != "homecontent" || got[1].Into != ".probe/x" || got[1].Target != "" {
		t.Errorf("the home/ finding = %+v, want pack homecontent into .probe/x and no slot", got[1])
	}
	if strings.Contains(got[1].NextStep(), "to = ") {
		t.Errorf("with no slot holding the destination the advice must not fabricate an address: %s", got[1].NextStep())
	}

	if got := ForeignParentDeliveries([]*Pack{owner, byEntry, byHome}, []*Pack{owner}); len(got) != 0 {
		t.Errorf("with the owner selected (the nested case) it must be silent, got %+v", got)
	}
	if got := ForeignParentDeliveries([]*Pack{unclaimed}, []*Pack{owner}); len(got) != 0 {
		t.Errorf("a folder no known pack claims must be silent, got %+v", got)
	}
}

// TestNoShippedPackDeliversFilesIntoAnotherShippedPacksState: the shipped set does not adopt the
// foreign-parent shape (FS-D8) — each shipped pack, read alone against the rest, delivers no
// path-addressed `files` into another shipped pack's state folder.
func TestNoShippedPackDeliversFilesIntoAnotherShippedPacksState(t *testing.T) {
	shipped := Embedded()
	if len(shipped) == 0 {
		t.Fatal("no shipped packs loaded — the invariant would pass vacuously")
	}
	for _, p := range shipped {
		if why := shippedForeignParentExceptions[p.Name]; why != "" {
			if len(ForeignParentDeliveries([]*Pack{p}, shipped)) == 0 {
				t.Errorf("pack %s is listed as a foreign-parent exception (%s) but no longer has the "+
					"shape: remove it from shippedForeignParentExceptions", p.Name, why)
			}
			continue
		}
		for _, f := range ForeignParentDeliveries([]*Pack{p}, shipped) {
			t.Errorf("%s — gate the entry with when_pack, or address the agent's slot", f.Line())
		}
	}
}

// shippedForeignParentExceptions are the shipped packs that predate FS-D8 and keep the shape,
// each with why. A new entry is a regression, not a listing.
var shippedForeignParentExceptions = map[string]string{
	// Ships a pi-subagents definition and its wrapper through home/ into ~/.pi/agent, which a
	// home/ file cannot gate with when_pack and no pi slot reaches (pi-subagents reads
	// ~/.pi/agent/agents, not the packages slot).
	"muse-planner": "home/ files into ~/.pi/agent with no pi slot for subagent definitions",
}
