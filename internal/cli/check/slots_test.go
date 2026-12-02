package check

import (
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

func TestCheckReportsSlotTargetSeverities(t *testing.T) {
	piPack := &packload.Pack{
		Name: "pi",
		Decl: &packdecl.Manifest{
			Agent: "pi",
			Exposes: []packdecl.Slot{
				{Name: "briefing", Into: ".pi/agent/AGENTS.md"},
				{Name: "extensions", Into: ".pi/agent/extensions", Accepts: packdecl.AcceptsTree},
			},
		},
	}
	badPack := &packload.Pack{
		Name: "bad",
		Decl: &packdecl.Manifest{
			Contributes: []packdecl.Contribution{
				{Kind: packdecl.KindBriefing, From: "b.md", To: packdecl.SlotTargets{"pi/extensions"}},
			},
		},
	}

	findings := selectedPackCollisionFindings([]*packload.Pack{piPack, badPack})
	if len(findings) != 1 || !strings.Contains(findings[0].note, "pi/extensions") {
		t.Fatalf("selectedPackCollisionFindings = %+v, want incompatible slot target finding", findings)
	}

	missingPack := &packload.Pack{
		Name: "missing",
		Decl: &packdecl.Manifest{
			Contributes: []packdecl.Contribution{
				{Kind: packdecl.KindFiles, From: "themes", To: packdecl.SlotTargets{"pi/themes"}},
			},
		},
	}
	if !addressesAnAudience([]*packload.Pack{piPack, missingPack}) {
		t.Error("addressesAnAudience returned false for `to` contribution")
	}

	var out strings.Builder
	r := newReporter(&out, true)
	opts := &Options{selectedPacks: []*packload.Pack{piPack, missingPack}, selectedPacksKnown: true}
	opts.sectionPackAudiences(r)
	if !strings.Contains(out.String(), "pi/themes") || !strings.Contains(out.String(), "briefing, extensions") {
		t.Errorf("sectionPackAudiences output = %q, want missing slot warning", out.String())
	}
}
