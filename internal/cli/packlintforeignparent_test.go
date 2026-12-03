package cli

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

// TestPackLintNotesAForeignParentDelivery pins FS-D8 at `yolo pack lint`
// (docs/design/pack-files-for-agent-state.md §6.2, §10): a pack delivering into a shipped pack's
// state folder gets a note naming that pack's agent slot, and lint exits 0; a delivery into a
// folder no shipped pack claims gets nothing.
func TestPackLintNotesAForeignParentDelivery(t *testing.T) {
	lint := func(into string) (int, string) {
		dir := t.TempDir()
		writeFile(t, filepath.Join(dir, "pack.json"),
			`{"name":"house","description":"h","contributes":[`+
				`{"kind":"files","from":"agents","into":"`+into+`"}]}`)
		writeFile(t, filepath.Join(dir, "agents", "agent.md"), "x\n")
		var out, errw bytes.Buffer
		rc := packMain([]string{"lint", dir}, &out, &errw, false)
		return rc, out.String() + errw.String()
	}

	rc, report := lint(".gemini/config/agents")
	if rc != 0 {
		t.Fatalf("the note must never fail lint: rc=%d\n%s", rc, report)
	}
	for _, want := range []string{
		"files into .gemini/config/agents lands inside .gemini, where the agy pack keeps its state",
		`replace the into line with to = "agy/agents"`,
	} {
		if !strings.Contains(report, want) {
			t.Errorf("missing %q:\n%s", want, report)
		}
	}

	if rc, report := lint(".tmux/plugins/house"); rc != 0 || strings.Contains(report, "keeps its state") {
		t.Errorf("a folder no shipped pack claims must get no note: rc=%d\n%s", rc, report)
	}
}
