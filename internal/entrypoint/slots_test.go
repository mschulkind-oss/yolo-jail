package entrypoint

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

func TestComposeHostBriefingsReadsExposesAndTo(t *testing.T) {
	tmp := t.TempDir()
	piRoot := filepath.Join(tmp, "pi")
	contentRoot := filepath.Join(tmp, "content")
	if err := os.MkdirAll(piRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(contentRoot, "briefing"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(contentRoot, "briefing", "rules.md"), []byte("be concise\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	piPack := &packload.Pack{
		Name: "pi",
		Root: piRoot,
		Decl: &packdecl.Manifest{
			Agent: "pi",
			Exposes: []packdecl.Slot{
				{Name: "briefing", Into: ".pi/agent/AGENTS.md"},
			},
		},
	}
	contentPack := &packload.Pack{
		Name: "content",
		Root: contentRoot,
		Decl: &packdecl.Manifest{
			Contributes: []packdecl.Contribution{
				{Kind: packdecl.KindBriefing, From: "briefing/rules.md", To: packdecl.SlotTargets{"pi/briefing"}},
			},
		},
	}

	resolved, _ := packload.ResolveDestinations([]*packload.Pack{piPack, contentPack})
	dests := ComposeHostBriefings(resolved, filepath.Join(tmp, "home"), "base", false)
	if len(dests) != 1 || !strings.Contains(dests[0].Content, "be concise") {
		t.Fatalf("ComposeHostBriefings = %+v, want 1 dest containing 'be concise'", dests)
	}
}
