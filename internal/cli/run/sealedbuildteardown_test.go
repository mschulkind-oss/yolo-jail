package run

import (
	"slices"
	"strings"
	"testing"
)

// TestSealedBuildTeardownRemovesTheBuildContainer pins the sealed single-session build jail's
// post-ready teardown: after the hangup it force-removes the container itself.
func TestSealedBuildTeardownRemovesTheBuildContainer(t *testing.T) {
	o, rec, _ := herdrOptions(ExecResult{Ran: true})
	o.Workspace = "/ws"
	o.RestoreTerminal = func() {}
	o.Sealed, o.NeverAttach = true, true
	o.postReadyTeardown("podman", "yolo-ws-1", "abc12345")()
	var hung, removed bool
	for _, c := range *rec {
		if slices.Contains(c, "rm") && slices.Contains(c, "--force") && slices.Contains(c, "yolo-ws-1") {
			removed = true
		}
		if strings.Contains(strings.Join(c, " "), "abc12345") {
			hung = true
		}
	}
	if !hung || !removed {
		t.Fatalf("sealed teardown hangup=%v remove=%v, want both; calls %v", hung, removed, *rec)
	}
}

// TestOrdinaryJailTeardownNeverRemovesTheContainer fences the multi-session attach teardown.
func TestOrdinaryJailTeardownNeverRemovesTheContainer(t *testing.T) {
	o, rec, _ := herdrOptions(ExecResult{Ran: true})
	o.Workspace = "/ws"
	o.RestoreTerminal = func() {}
	o.postReadyTeardown("podman", "yolo-ws-1", "abc12345")()
	for _, c := range *rec {
		if slices.Contains(c, "rm") {
			t.Fatalf("ordinary teardown removed the container: %v", c)
		}
	}
}

// TestRunContainerArmsThePostReadyTeardown fails if run.go reverts to attachTeardown directly.
func TestRunContainerArmsThePostReadyTeardown(t *testing.T) {
	found := false
	for _, d := range []string{"runContainer"} {
		if callsIn(funcDecl(t, "run.go", d))["postReadyTeardown"] {
			found = true
		}
	}
	if !found {
		t.Error("run.go's ready-time arm no longer retargets to postReadyTeardown")
	}
}
