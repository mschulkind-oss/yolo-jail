package main

import (
	"bytes"
	"os"
	"strings"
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

// A sharded run's test binary (`go test -c`) keeps its embedded packs in the shared TMPDIR base
// packload names; the gate must not report that base as a leak, since the gate's private TMPDIR
// is removed whole. Anything else left behind is still a leak.
func TestLeakGateAllowsTheSharedTestPackCacheBase(t *testing.T) {
	var out, errb bytes.Buffer
	rc := runLeakGateCmd([]string{"sh", "-c", `mkdir -p "$TMPDIR/yolo-test-embedded-packs-0/abc"`}, &out, &errb)
	if rc != 0 || strings.Contains(errb.String(), "TMPDIR LEAK") {
		t.Fatalf("shared test pack cache base reported as a leak: exit %d (%s)", rc, errb.String())
	}
	rc = runLeakGateCmd([]string{"sh", "-c", `mkdir -p "$TMPDIR/other_leak"`}, &out, &errb)
	if rc == 0 || !strings.Contains(errb.String(), "other_leak") {
		t.Fatalf("unrelated leftover must still be a leak: exit %d (%s)", rc, errb.String())
	}
}
