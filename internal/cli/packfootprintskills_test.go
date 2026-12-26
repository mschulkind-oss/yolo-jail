package cli

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/richtext"
)

// THE FOOTPRINT PRINTS WHAT THE WRITERS DELIVER (OQ-S4): a pack whose skills name no `into` is
// shown at the destination its audience borrows, as a borrowed claim, next to the agent pack that
// declares it. reportFootprint is the call site, so this runs it rather than the helper it calls.
func TestReportFootprintPrintsTheBorrowedSkillDestination(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	base := t.TempDir()

	content := filepath.Join(base, "content")
	writeFile(t, filepath.Join(content, "pack.json"),
		`{"name":"content","contributes":[{"kind":"skills","from":"s","agents":["beta"]}]}`)
	writeFile(t, filepath.Join(content, "s", "s", "SKILL.md"), "---\nname: s\ndescription: d\n---\nbody\n")

	beta := filepath.Join(base, "beta")
	writeFile(t, filepath.Join(beta, "pack.json"),
		`{"name":"beta","contributes":[{"kind":"skills","into":".beta/skills","agent":"beta"}]}`)

	c, problems := packload.LoadDir(content, "content")
	if c == nil || len(problems) != 0 {
		t.Fatalf("loading content: pack=%v problems=%v", c, problems)
	}
	b, problems := packload.LoadDir(beta, "beta")
	if b == nil || len(problems) != 0 {
		t.Fatalf("loading beta: pack=%v problems=%v", b, problems)
	}

	var out bytes.Buffer
	reportFootprint([]*packload.Pack{c, b}, richtext.Printer{W: &out})
	text := out.String()
	if !strings.Contains(text, ".beta/skills") {
		t.Fatalf("footprint does not name the borrowed destination .beta/skills:\n%s", text)
	}
	if !strings.Contains(text, "borrowed") {
		t.Errorf("footprint does not label the borrowed destination as borrowed:\n%s", text)
	}
}
