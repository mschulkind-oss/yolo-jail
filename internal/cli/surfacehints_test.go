package cli

import (
	"bytes"
	"strings"
	"testing"
)

// The `config` → `surface` rename left stale hints in `yolo config-ref`, which is the authority a
// reader consults after a boot note or a `yolo surface diff` line points them there. The retired
// verbs (`yolo config diff|reset|ls`) now refuse with "this command is now yolo surface ...", so a
// hint naming them sends the reader to a dead end. This test fails when config-ref names one again.
func TestConfigRefNamesSurfaceVerbsNotRetiredConfigVerbs(t *testing.T) {
	var buf bytes.Buffer
	configRefRun(&buf, false)
	text := buf.String()
	for _, stale := range []string{"yolo config diff", "yolo config reset", "yolo config ls"} {
		if strings.Contains(text, stale) {
			t.Errorf("yolo config-ref still names the retired %q; the verb is `yolo surface`", stale)
		}
	}
	for _, want := range []string{"yolo surface reset <agent>", "yolo surface diff <agent>"} {
		if !strings.Contains(text, want) {
			t.Errorf("yolo config-ref does not name %q", want)
		}
	}
}
