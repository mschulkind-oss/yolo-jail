package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestApplyHostWarnsOnAForeignParentDelivery pins FS-D8 at `yolo host apply`
// (docs/design/pack-files-for-agent-state.md §6.2): a pack delivering path-addressed `files` into
// ~/.gemini, the shipped agy pack's state folder, with agy unselected, is warned about once with
// agy's agent slot as the advice — and the file is still written, since at the host it is where
// an unmanaged agy reads.
func TestApplyHostWarnsOnAForeignParentDelivery(t *testing.T) {
	home := t.TempDir()
	house := filepath.Join(t.TempDir(), "house")
	writeFile(t, filepath.Join(house, "pack.json"),
		`{"name":"house","description":"h","contributes":[`+
			`{"kind":"files","from":"agents","into":".gemini/config/agents"}]}`)
	writeFile(t, filepath.Join(house, "agents", "agent.md"), "research child\n")
	selectPacks(t, home, `{"source":"file://`+house+`","name":"house"}`)
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))

	rc, report := applyWith(t, true, strings.NewReader("y\n"))
	if rc != 0 {
		t.Fatalf("a foreign-parent delivery is advice, never a refusal: rc=%d\n%s", rc, report)
	}
	want := "pack house: files into ~/.gemini/config/agents lands inside ~/.gemini, where the agy " +
		"pack keeps its state, and agy is not selected"
	if n := strings.Count(report, want); n != 1 {
		t.Errorf("want the warning exactly once, got %d:\n%s", n, report)
	}
	if !strings.Contains(report, `to = "agy/agents"`) {
		t.Errorf("the warning must name agy's agent slot:\n%s", report)
	}
	if _, err := os.Stat(filepath.Join(home, ".gemini", "config", "agents", "agent.md")); err != nil {
		t.Errorf("the file must still be written at the host: %v\n%s", err, report)
	}
}
