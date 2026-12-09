package cli

import (
	"bytes"
	"strings"
	"testing"
)

// TestConfigRefDocumentsResourcesCPUPriority: `machine.resources.cpu_priority` is a key the
// validator accepts, so `yolo config-ref`, the authority for every config key, must document it
// inside the `machine.resources` block with its default, allowed values, user-scope restriction,
// and non-limit nature.
func TestConfigRefDocumentsResourcesCPUPriority(t *testing.T) {
	var buf bytes.Buffer
	configRefRun(&buf, false)
	text := buf.String()
	at := strings.Index(text, "machine.resources (table)")
	if at < 0 {
		t.Fatal("config-ref has no resources block — this test has lost its subject")
	}
	block := text[at:]
	if end := strings.Index(block, "In-jail sub-process limits"); end >= 0 {
		block = block[:end]
	}
	if !strings.Contains(block, "• cpu_priority (string, user-scope only)") {
		t.Fatalf("config-ref's resources block does not document cpu_priority:\n%s", block)
	}
	for _, want := range []string{
		`"idle"`,
		`"normal"`,
		"yolo-jails.slice",
		"yolo config set machine.resources.cpu_priority normal --user",
		"resource_groups",
		"macOS",
	} {
		if !strings.Contains(block, want) {
			t.Errorf("config-ref's cpu_priority entry does not mention %s:\n%s", want, block)
		}
	}
}
