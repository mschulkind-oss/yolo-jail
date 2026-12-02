package basehome

import (
	"slices"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

func TestDeclsFromPacksIncludesExposesContentDests(t *testing.T) {
	piPack := &packload.Pack{
		Name: "pi",
		Decl: &packdecl.Manifest{
			Agent: "pi",
			Exposes: []packdecl.Slot{
				{Name: "briefing", Into: ".pi/agent/AGENTS.md"},
				{Name: "skills", Into: ".pi/agent/skills"},
				{Name: "extensions", Into: ".pi/agent/extensions", Accepts: packdecl.AcceptsTree},
			},
			Contributes: []packdecl.Contribution{
				{Kind: packdecl.KindState, At: ".pi"},
			},
		},
	}
	d := DeclsFromPacks([]*packload.Pack{piPack})
	for _, want := range []string{".pi/agent/AGENTS.md", ".pi/agent/extensions", ".pi/agent/skills"} {
		if !slices.Contains(d.ContentDests, want) {
			t.Errorf("ContentDests = %v, missing %q", d.ContentDests, want)
		}
	}
}
