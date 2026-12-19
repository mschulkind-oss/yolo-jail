package main

import (
	"bytes"
	"os"
	"testing"
)

func TestLeakGateDropsInheritedGOTMPDIR(t *testing.T) {
	t.Setenv("GOTMPDIR", "/var/tmp")
	var out, errb bytes.Buffer
	rc := runLeakGateCmd([]string{"sh", "-c", `
		test "${GOTMPDIR+set}" != set &&
		test -n "$TMPDIR" &&
		test "$TMPDIR" = "$TMP_LEAK_GATE_DIR"
	`}, &out, &errb)
	if rc != 0 {
		t.Fatalf("gated child must drop GOTMPDIR and retain private TMPDIR: exit %d (%s)", rc, errb.String())
	}
	if got := os.Getenv("GOTMPDIR"); got != "/var/tmp" {
		t.Errorf("parent GOTMPDIR = %q, want /var/tmp", got)
	}
}
