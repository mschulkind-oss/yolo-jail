package cli

import (
	"io"
	"sync"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/perf"
	"github.com/mschulkind-oss/yolo-jail/internal/progress"
)

// TestAddForkKeysEmitsPlanBatchSpan pins that the real fork-plan caller (addForkKeys) emits
// launch.fork_builds.plan_batch, the span around its batch planning, and that it closes.
func TestAddForkKeysEmitsPlanBatchSpan(t *testing.T) {
	tr := perf.MintTrace()
	var mu sync.Mutex
	var events []perf.Event
	log := perf.NewTraced(time.Now, tr, func(e perf.Event) {
		mu.Lock()
		events = append(events, e)
		mu.Unlock()
	})
	parent := log.Span("launch.fork_builds")
	pool := newBuildPool(io.Discard, progress.Config{}, false, t.TempDir(), "podman", 1, 1, &run.ActInterrupt{})
	pool.report.perf = log
	pool.report.parent = parent

	addForkKeys(pool, run.ForkBuildRequest{}, false, func(string, entrypoint.ForkDelivery) {})
	pool.run()
	parent.End()

	mu.Lock()
	defer mu.Unlock()
	starts, ends := 0, 0
	for _, e := range events {
		if e.Name != "launch.fork_builds.plan_batch" {
			continue
		}
		switch e.Kind {
		case perf.KindStart:
			starts++
		case perf.KindEnd:
			ends++
		}
	}
	if starts != 1 || ends != 1 {
		t.Fatalf("launch.fork_builds.plan_batch: starts=%d ends=%d, want 1/1", starts, ends)
	}
}
