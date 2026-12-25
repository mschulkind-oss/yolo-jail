package run

import (
	"os"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// attachTrace is one traced attach: how often each span started and ended, and its end attributes.
type attachTrace struct {
	starts map[string]int
	ends   map[string]int
	attrs  map[string]map[string]any
}

func traceOneAttach(t *testing.T, ws string, configure func(*Options)) attachTrace {
	t.Helper()
	if err := os.RemoveAll(paths.TracesDir()); err != nil {
		t.Fatal(err)
	}
	scope := NewInvocationScope()
	t.Cleanup(scope.Finalize)
	attachThroughRun(t, ws, func(o *Options) {
		recordingOn(o)
		o.InvocationScope = scope
		if configure != nil {
			configure(o)
		}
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

// reusableAttachWork is the work a warm attach repeats, each named by one span.
var reusableAttachWork = []string{
	"launch.probe.config.capabilities",
	"launch.probe.config.cache_key",
	"attach.fast_pack_path.load_booted",
	"attach.fast_pack_path.resolve_configured",
}

func TestAttachNamesReusableWork(t *testing.T) {
	_, ws, _, _ := attachStagingFixture(t)
	got := traceOneAttach(t, ws, nil)
	if got.attrs["attach.fast_pack_path"]["outcome"] != "fast" {
		t.Fatalf("fixture did not take the fast path: %v", got.attrs["attach.fast_pack_path"])
	}
	for _, name := range reusableAttachWork {
		if got.starts[name] != 1 || got.ends[name] != 1 {
			t.Errorf("span %s: starts=%d ends=%d, want 1/1", name, got.starts[name], got.ends[name])
		}
	}
}
