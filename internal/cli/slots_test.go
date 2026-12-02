package cli

import (
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

func TestHostSkillsDirsAndBriefingDestinationPacksReadSlots(t *testing.T) {
	home := t.TempDir()
	piPack := &packload.Pack{
		Name: "pi",
		Decl: &packdecl.Manifest{
			Agent: "pi",
			Exposes: []packdecl.Slot{
				{Name: "briefing", Into: ".pi/agent/AGENTS.md"},
				{Name: "skills", Into: ".pi/agent/skills"},
			},
		},
	}
	dirs := hostSkillsDirs([]*packload.Pack{piPack}, home)
	if len(dirs) != 1 || dirs[0] != home+"/.pi/agent/skills" {
		t.Errorf("hostSkillsDirs = %v, want [%s/.pi/agent/skills]", dirs, home)
	}
	owners := briefingDestinationPacks([]*packload.Pack{piPack}, home, home+"/.pi/agent/AGENTS.md")
	if len(owners) != 1 || owners[0] != "pi" {
		t.Errorf("briefingDestinationPacks = %v, want [pi]", owners)
	}
}
