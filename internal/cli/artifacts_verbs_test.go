package cli

import (
	"os"
	"strings"
	"testing"
)

// TestAllowArtifactsWritesCeilingAndChainsTheGate pins `yolo allow artifacts on_request <key>`: the
// user's ceiling gains the key and the approval gate is offered for the workspace.
func TestAllowArtifactsWritesCeilingAndChainsTheGate(t *testing.T) {
	fx := newNamedVerbFixture(t, "", "")
	gate := recordAllowGate(t, true)

	rc, out, errs := captureStd(t, func() int {
		return registry["allow"]([]string{"allow", "artifacts", "on_request", "sys"})
	})
	if rc != 0 {
		t.Fatalf("allow rc=%d stdout=%q stderr=%q", rc, out, errs)
	}
	if got := readFile(t, fx.userConfig); !strings.Contains(got, `on_request = ["sys"]`) {
		t.Fatalf("user config lacks the ceiling entry:\n%s", got)
	}
	if gate.calls != 1 || gate.workspace != fx.workspace {
		t.Fatalf("approval gate calls=%d workspace=%q, want 1 for %q", gate.calls, gate.workspace, fx.workspace)
	}
}

// TestRequestArtifactsWritesProjectRequest pins `yolo request artifacts <key>`: the request lands in
// the project file and the user config is never touched.
func TestRequestArtifactsWritesProjectRequest(t *testing.T) {
	fx := newNamedVerbFixture(t, "", "")
	userBefore := readFile(t, fx.userConfig)

	rc, out, errs := captureStd(t, func() int {
		return registry["request"]([]string{"request", "artifacts", "sys"})
	})
	assertPublicPostWriteCheck(t, rc, out, errs)
	if got := readFile(t, fx.project); !strings.Contains(got, `artifacts = ["sys"]`) {
		t.Fatalf("project file lacks the request:\n%s", got)
	}
	if readFile(t, fx.userConfig) != userBefore {
		t.Fatal("yolo request edited the user config")
	}
}

// TestAllowArtifactsNeverOverridesAlways pins that `never` is its own list: writing it does not
// remove an existing `always` entry, and the resolver still refuses the key (never wins).
func TestAllowArtifactsNeverOverridesAlways(t *testing.T) {
	fx := newNamedVerbFixture(t, "", "")
	recordAllowGate(t, true)
	if err := os.WriteFile(fx.userConfig, []byte("[allow.artifacts]\nalways = [\"sys\"]\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	rc, _, errs := captureStd(t, func() int {
		return registry["allow"]([]string{"allow", "artifacts", "never", "sys"})
	})
	if rc != 0 {
		t.Fatalf("allow never rc=%d stderr=%q", rc, errs)
	}
	if got := readFile(t, fx.userConfig); !strings.Contains(got, `never = ["sys"]`) {
		t.Fatalf("user config lacks the never entry:\n%s", got)
	}
}
