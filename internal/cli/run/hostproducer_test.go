package run

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/hostskills"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

// A failing producer on the host refuses the whole batch: nothing is written to the destination,
// and the error names the pack. This is the fail-closed half of the host composition.
func TestRenderHostBriefingsRejectsProducerBeforeAnyWrite(t *testing.T) {
	home := t.TempDir()
	dest := filepath.Join(home, ".claude", "CLAUDE.md")
	p := jailPack(t, "dp", map[string]string{
		"derive.lua": `yolo.briefing("p", function(ctx) error("boom") end)`,
	}, packdecl.Contribution{Kind: packdecl.KindBriefing, Derive: "p", Into: ".claude/CLAUDE.md"})
	req := entrypoint.HostBriefingRequest{
		Manifest:        &hostskills.Manifest{Entries: map[string]string{}},
		ArchiveRoot:     hostskills.ArchiveRoot(filepath.Join(home, "archive")),
		Stamp:           "20260804-000000",
		PackSetComplete: true,
	}
	if _, err := entrypoint.RenderHostBriefings([]*packload.Pack{p}, home, req, false); err == nil {
		t.Fatal("a failing producer must refuse the render, not compose a partial briefing")
	}
	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Fatalf("destination must not be written on producer failure; stat err = %v", err)
	}
}
