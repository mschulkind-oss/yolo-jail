package run

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// traceOneFreshLaunch drives a fresh podman launch through Run (freshLaunchWith) with the launch
// trace recorded, and reads back how often each span started and ended. The fake podman exits 0
// on every call, so the launch runs to its runtime start and keeper handoff.
func traceOneFreshLaunch(t *testing.T) attachTrace {
	t.Helper()
	if err := os.RemoveAll(paths.TracesDir()); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "podman"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	scope := NewInvocationScope()
	t.Cleanup(scope.Finalize)
	freshLaunchWith(t, bin+":/bin:/usr/bin", filepath.Join(t.TempDir(), "started"), "abc123", func(o *Options) {
		recordingOn(o)
		o.InvocationScope = scope
	})
	got := attachTrace{starts: map[string]int{}, ends: map[string]int{}, attrs: map[string]map[string]any{}}
	for _, m := range readLaunchTrace(t).lane {
		name, _ := m["name"].(string)
		switch m["k"] {
		case "start":
			got.starts[name]++
		case "end":
			got.ends[name]++
			got.attrs[name], _ = m["attrs"].(map[string]any)
		}
	}
	return got
}

// TestFreshLaunchEmitsPlanAndHandoffSpans pins that a real fresh launch, driven through Run, emits
// each planning, commit and handoff span its real caller owns, and that each one closes.
func TestFreshLaunchEmitsPlanAndHandoffSpans(t *testing.T) {
	got := traceOneFreshLaunch(t)
	for _, name := range []string{
		"process.dispatch",
		"launch.prepare_tap_programs",
		"launch.prepare_live_files",
		"launch.record_current_image",
		"launch.commit_home",
		"launch.build_keeper_plan",
		"launch.prepare_keeper_handoff",
	} {
		if got.starts[name] != 1 || got.ends[name] != 1 {
			t.Errorf("span %s: starts=%d ends=%d, want 1/1", name, got.starts[name], got.ends[name])
		}
	}
	// The fork plan is opened around each planner of the nil-BuildSlot path, so it is at least once.
	if n := got.starts["launch.prepare_fork_plan"]; n < 1 || got.ends["launch.prepare_fork_plan"] != n {
		t.Errorf("span launch.prepare_fork_plan: starts=%d ends=%d, want matched and at least 1",
			n, got.ends["launch.prepare_fork_plan"])
	}
}
