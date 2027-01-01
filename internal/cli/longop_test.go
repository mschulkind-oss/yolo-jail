package cli

import (
	"bytes"
	"io"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeLongOpClock is the clock a longOp line reads in a test. It is guarded, because a tick
// handler may read it while the test advances it.
type fakeLongOpClock struct {
	mu  sync.Mutex
	cur time.Time
}

func (c *fakeLongOpClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cur
}

func (c *fakeLongOpClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cur = c.cur.Add(d)
}

// injectLongOp replaces longOp's clock and ticker for one test and returns the clock and the tick
// channel. A send on tick completes once the line has received it, so the test sends a tick to
// drive each event.
func injectLongOp(t *testing.T) (*fakeLongOpClock, chan time.Time) {
	t.Helper()
	clock := &fakeLongOpClock{cur: time.Unix(1_000_000, 0)}
	tick := make(chan time.Time)
	oldNow, oldTick := longOpNow, longOpTick
	longOpNow, longOpTick = clock.now, tick
	t.Cleanup(func() { longOpNow, longOpTick = oldNow, oldTick })
	return clock, tick
}

// A longOp line off a terminal prints its start line once the grace period has passed, a heartbeat
// once progress.DefaultHeartbeat has passed, and a result line. The cursor never moves.
func TestLongOpStartHeartbeatAndResultOffTerminal(t *testing.T) {
	clock, tick := injectLongOp(t)
	var buf bytes.Buffer
	ok := longOp(&buf, "Fetching pack", func(w io.Writer) bool {
		clock.advance(3 * time.Second)
		tick <- time.Time{} // past the grace period: the start line shows
		tick <- time.Time{} // barrier: the first tick has been handled
		clock.advance(16 * time.Second)
		tick <- time.Time{} // heartbeat: 16s since the start line
		tick <- time.Time{} // barrier: the heartbeat has been handled
		return true
	})
	if !ok {
		t.Fatal("longOp reported failure for a successful step")
	}
	out := buf.String()
	if !strings.Contains(out, "Fetching pack…") {
		t.Fatalf("no start line:\n%s", out)
	}
	if strings.Count(out, "Fetching pack") < 3 {
		t.Fatalf("want start, heartbeat and result lines naming the operation:\n%s", out)
	}
	if !strings.Contains(out, "done") {
		t.Fatalf("no result line:\n%s", out)
	}
	if strings.Contains(out, "\r") {
		t.Fatalf("off a terminal the line must not move the cursor:\n%q", out)
	}
}

// A failed longOp says "failed" on its result line, and the log path the step printed stays in the
// output above it.
func TestLongOpFailedNamesFailureAndKeepsLogPath(t *testing.T) {
	clock, tick := injectLongOp(t)
	var buf bytes.Buffer
	const logPath = "/tmp/yolo-test/build.log"
	ok := longOp(&buf, "Building image", func(w io.Writer) bool {
		clock.advance(5 * time.Second)
		tick <- time.Time{}
		tick <- time.Time{}
		_, _ = io.WriteString(w, "see log: "+logPath+"\n")
		return false
	})
	if ok {
		t.Fatal("longOp reported success for a failed step")
	}
	out := buf.String()
	if !strings.Contains(out, "failed") {
		t.Fatalf("failed step's result line lacks \"failed\":\n%s", out)
	}
	if !strings.Contains(out, logPath) {
		t.Fatalf("the log path a failed step printed is missing:\n%s", out)
	}
}
