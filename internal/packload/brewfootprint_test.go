package packload

import (
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
)

func TestBrewProgramFootprintNamesHostExecutionAndTap(t *testing.T) {
	p := &Pack{
		Name: "private-tools",
		Decl: &packdecl.Manifest{
			Contributes: []packdecl.Contribution{
				{Kind: packdecl.KindProgram, Bin: "swarf", Via: packdecl.ViaBrew, Formula: "mschulkind-oss/tap/swarf"},
			},
		},
	}
	rep := FootprintOf(p)
	var found bool
	for _, cl := range rep.Claims {
		if cl.Kind == packdecl.KindProgram && cl.Target == "swarf" {
			found = true
			if !cl.ReviewWorthy || !cl.RunsHostCode {
				t.Errorf("brew claim must be ReviewWorthy and RunsHostCode (host execution crossing, PT-D8): %+v", cl)
			}
			for _, want := range []string{"brew", "host execution", "mschulkind-oss/tap"} {
				if !strings.Contains(cl.Detail, want) {
					t.Errorf("claim detail %q missing %q", cl.Detail, want)
				}
			}
		}
	}
	if !found {
		t.Fatalf("no program claim for swarf in footprint: %+v", rep.Claims)
	}
}
