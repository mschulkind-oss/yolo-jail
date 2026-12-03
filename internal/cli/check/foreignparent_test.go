package check

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
)

// runForeignParentCheck runs the Packs section over a selection of `extra` plus one content pack
// delivering `files` into agy's state folder (~/.gemini), and returns its report.
func runForeignParentCheck(t *testing.T, extra ...string) string {
	t.Helper()
	house := programPackDir(t, "house", `{"kind":"files","from":"agents","into":".gemini/config/agents"}`)
	if err := os.MkdirAll(filepath.Join(house, "agents"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(house, "agents", "agent.md"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	packs := append(append([]string{}, extra...), `"file://`+house+`"`)
	packsFixture(t, `{"packs": [`+strings.Join(packs, ", ")+`]}`)
	var buf bytes.Buffer
	(&Options{}).sectionPacks(&reporter{w: &buf}, jsonx.NewOrderedMap())
	return buf.String()
}

// TestCheckWarnsOnFilesIntoAKnownUnselectedPacksStateDir pins FS-D8 in `yolo check`'s Packs
// section (docs/design/pack-files-for-agent-state.md §6, §10): a path-addressed `files` entry
// into a folder the shipped agy pack keeps its state in warns, naming agy's agent slot as the
// spelling to use, while agy is unselected; selecting agy (the nested case) silences it.
func TestCheckWarnsOnFilesIntoAKnownUnselectedPacksStateDir(t *testing.T) {
	out := runForeignParentCheck(t)
	for _, want := range []string{
		"[WARN] pack house: files into ~/.gemini/config/agents lands inside ~/.gemini, where the agy pack keeps its state, and agy is not selected",
		`replace the into line with to = "agy/agents"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}

	if out := runForeignParentCheck(t, `"agy"`); strings.Contains(out, "where the agy pack keeps its state") {
		t.Errorf("with agy selected the delivery is nested and must not warn:\n%s", out)
	}
}
