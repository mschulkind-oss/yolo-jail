package packload

import (
	"slices"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
)

// TestAgyDeclaresAFilesSlotForAgentDefinitions pins packs/agy's agent-definition slot
// (docs/design/pack-files-for-agent-state.md FS-D3, FS-D7): a content pack addresses an
// Antigravity subagent with `to = "agy/agents"` instead of a path into agy's state folder, and
// that only works while the shipped pack declares the slot, as a tree slot, at the folder agy reads.
func TestAgyDeclaresAFilesSlotForAgentDefinitions(t *testing.T) {
	var agy *Pack
	for _, p := range Embedded() {
		if p.Name == "agy" {
			agy = p
			break
		}
	}
	if agy == nil {
		t.Fatal("shipped agy pack not found")
	}
	var got []packdecl.Slot
	for _, s := range agy.Decl.Exposes {
		if s.Name == "agents" {
			got = append(got, s)
		}
	}
	if len(got) != 1 {
		t.Fatalf("agy declares %d `agents` slots, want 1: %+v", len(got), agy.Decl.Exposes)
	}
	s := got[0]
	if s.Into != ".gemini/config/agents" {
		t.Errorf("agy `agents` slot into = %q, want .gemini/config/agents", s.Into)
	}
	if s.Accepts != packdecl.AcceptsTree {
		t.Errorf("agy `agents` slot accepts = %q, want %q", s.Accepts, packdecl.AcceptsTree)
	}
	if !slices.Equal(s.Expects, []string{"agent.md"}) {
		t.Errorf("agy `agents` slot expects = %v, want [agent.md]", s.Expects)
	}
}
