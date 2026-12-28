package entrypoint

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

func derivePack(t *testing.T, script string) *packload.Pack {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "derive.lua"), []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	return &packload.Pack{Name: "dp", Root: root, Decl: &packdecl.Manifest{Contributes: []packdecl.Contribution{
		{Kind: packdecl.KindBriefing, Derive: "p", Into: ".claude/CLAUDE.md"}}}}
}

// A producer's output composes into the destination, right-trimmed.
func TestHostBriefingProducerComposesRightTrimmed(t *testing.T) {
	home := t.TempDir()
	p := derivePack(t, `yolo.briefing("p", function(ctx) return "Derived line.  \n\n" end)`)
	req, _ := briefingReq(t, home)
	dests, err := ComposeHostBriefingBatch([]*packload.Pack{p}, home, req)
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	if len(dests) != 1 || !strings.Contains(dests[0].Content, "Derived line.") {
		t.Fatalf("producer output missing from composition: %+v", dests)
	}
	if strings.Contains(dests[0].Content, "Derived line.  ") {
		t.Errorf("producer output must be right-trimmed")
	}
}
