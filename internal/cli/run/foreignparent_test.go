package run

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestLaunchWarnsOnAForeignParentDelivery pins FS-D8 at the launch pre-flight
// (docs/design/pack-files-for-agent-state.md §6.2): through stagePacks, a content pack delivering
// path-addressed `files` into ~/.gemini — the shipped agy pack's state folder — with agy
// unselected prints one warning naming agy and its agent slot, and the launch proceeds.
func TestLaunchWarnsOnAForeignParentDelivery(t *testing.T) {
	home := packHome(t)
	house := filepath.Join(t.TempDir(), "house")
	if err := os.MkdirAll(filepath.Join(house, "agents"), 0o755); err != nil {
		t.Fatal(err)
	}
	writePack(t, house, `{"name":"house","contributes":[`+
		`{"kind":"files","from":"agents","into":".gemini/config/agents"}]}`)
	if err := os.WriteFile(filepath.Join(house, "agents", "agent.md"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeUserPacks(t, home, `[{"source":"file://`+house+`","name":"house"}]`)

	stderr := &strings.Builder{}
	o := &Options{Workspace: t.TempDir(), Stdout: &strings.Builder{}, Stderr: stderr}
	if _, _, _, err := o.stagePacks("yolo-test-foreign-parent"); err != nil {
		t.Fatalf("a foreign-parent delivery is advice, never a refusal (FS-D8): %v", err)
	}
	want := "Warning: pack house: files into ~/.gemini/config/agents lands inside ~/.gemini, " +
		"where the agy pack keeps its state, and agy is not selected"
	if n := strings.Count(stderr.String(), want); n != 1 {
		t.Errorf("want the warning exactly once, got %d; stderr:\n%s", n, stderr)
	}
	if !strings.Contains(stderr.String(), `to = "agy/agents"`) {
		t.Errorf("the warning must name agy's agent slot; stderr:\n%s", stderr)
	}
}
