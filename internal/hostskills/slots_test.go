package hostskills

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

func TestComposeHostSkillsReadsExposesAndTo(t *testing.T) {
	tmp := t.TempDir()
	piRoot := filepath.Join(tmp, "pi")
	contentRoot := filepath.Join(tmp, "content")
	if err := os.MkdirAll(piRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(contentRoot, "skills", "hello"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(contentRoot, "skills", "hello", "SKILL.md"), []byte("# hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	piPack := &packload.Pack{
		Name: "pi",
		Root: piRoot,
		Decl: &packdecl.Manifest{
			Agent: "pi",
			Exposes: []packdecl.Slot{
				{Name: "skills", Into: ".pi/agent/skills", Reserved: []string{"synced"}},
			},
		},
	}
	contentPack := &packload.Pack{
		Name: "content",
		Root: contentRoot,
		Decl: &packdecl.Manifest{
			Contributes: []packdecl.Contribution{
				{Kind: packdecl.KindSkills, To: packdecl.SlotTargets{"pi/skills"}},
			},
		},
	}

	resolved, _ := packload.ResolveDestinations([]*packload.Pack{piPack, contentPack})
	dests := ComposeHostSkills(resolved, filepath.Join(tmp, "home"))
	if len(dests) != 1 || dests[0].Agent != "pi" || len(dests[0].Layers) != 2 || !dests[0].IsReserved("synced") {
		t.Fatalf("ComposeHostSkills = %+v, want 1 dest for pi with 2 layers and reserved 'synced'", dests)
	}
}
