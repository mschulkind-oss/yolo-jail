package cli

import (
	"bytes"
	"strings"
	"testing"
)

// TestConfigRefDocumentsAgentUpdatesBooleanOnly: `agent_updates` is a boolean or a per-pack
// boolean map (LUP-D1), and `yolo config-ref` is the authority for every config key, so its
// entry must say so, and must not offer a string mode or a background refresh.
func TestConfigRefDocumentsAgentUpdatesBooleanOnly(t *testing.T) {
	var buf bytes.Buffer
	configRefRun(&buf, false)
	text := buf.String()
	at := strings.Index(text, "agent_updates (boolean")
	if at < 0 {
		t.Fatal("config-ref has no agent_updates entry — this test has lost its subject")
	}
	block := text[at:]
	if end := strings.Index(block, "host_floor (boolean"); end >= 0 {
		block = block[:end]
	}
	for _, want := range []string{
		"agent_updates (boolean, or object of pack name -> boolean)",
		`agent_updates = { pi = false }`,
	} {
		if !strings.Contains(block, want) {
			t.Errorf("config-ref's agent_updates entry does not say %q:\n%s", want, block)
		}
	}
	if strings.Contains(block, "next-launch") {
		t.Errorf("config-ref's agent_updates entry still offers a retired string mode:\n%s", block)
	}
}
