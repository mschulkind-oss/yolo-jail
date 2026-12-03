package run

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

// TestAnAgyAddressedTreeLandsAtBothNotches: a content pack addressing the shipped agy pack's
// `agents` slot (`to = "agy/agents"`, docs/design/pack-files-for-agent-state.md FS-D3, FS-D7)
// lands at `.gemini/config/agents/<pack>` in the jail's mount plan and in the host render, both
// through their real resolvers; and without agy selected it lands nowhere (FS-D6's skip), which
// is the whole point of addressing the agent instead of a path into its state folder.
func TestAnAgyAddressedTreeLandsAtBothNotches(t *testing.T) {
	var agy *packload.Pack
	for _, p := range packload.Embedded() {
		if p.Name == "agy" {
			agy = p
			break
		}
	}
	if agy == nil {
		t.Fatal("shipped agy pack not found")
	}

	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "files", "agy"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "files", "agy", "agent.md"),
		[]byte("---\nname: design-research\nsubagent: true\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "pack.toml"), []byte(
		"name = \"agentwork\"\n\n[[files]]\nfrom = \"files/agy\"\nto = \"agy/agents\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	content, probs := packload.LoadDir(root, "agentwork")
	if len(probs) != 0 {
		t.Fatalf("loading the content fixture: %v", probs)
	}

	const wantDir = ".gemini/config/agents/agentwork"
	set := []*packload.Pack{agy, content}
	if got := jailFilesDests(set); !slices.Contains(got, wantDir) {
		t.Errorf("jail `files` destinations = %v, want one at %s", got, wantDir)
	}
	if got := hostFilesDests(t, set, t.TempDir()); !slices.Contains(got, wantDir+"/agent.md") {
		t.Errorf("host `files` paths = %v, want %s/agent.md", got, wantDir)
	}

	alone := []*packload.Pack{content}
	if got := jailFilesDests(alone); len(got) != 0 {
		t.Errorf("without agy selected the jail delivered %v — addressed content must land nowhere", got)
	}
	if got := hostFilesDests(t, alone, t.TempDir()); len(got) != 0 {
		t.Errorf("without agy selected the host wrote %v — addressed content must land nowhere", got)
	}
}
