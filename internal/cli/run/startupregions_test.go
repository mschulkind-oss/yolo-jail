package run

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/perf"
	"github.com/mschulkind-oss/yolo-jail/internal/progress"
)

func TestStartupDAGNodeViewWritesStayOnTheView(t *testing.T) {
	var launch bytes.Buffer
	o := &Options{Stderr: &launch, Workspace: "ws"}
	out := &nodeBuffer{}
	v := o.nodeView(out, newProgressCoordinator(io.Discard, progress.Config{}), "n", 1, "node")
	if v == o {
		t.Fatal("nodeView returned the shared Options, not a copy")
	}
	fmt.Fprintf(v.Stderr, "refusal\n")
	if launch.Len() != 0 {
		t.Errorf("view write reached the launch stream: %q", launch.String())
	}
	if got := out.String(); got != "refusal\n" {
		t.Errorf("node buffer = %q, want the view's write", got)
	}
	if v.Workspace != "ws" {
		t.Errorf("view did not copy Workspace: %q", v.Workspace)
	}
}

func TestStartupDAGNodeStderrTerminalFileAndLogOnly(t *testing.T) {
	out := &nodeBuffer{}
	s := nodeStderr{out: out, launch: &bytes.Buffer{}}
	if s.TerminalFile() != nil {
		t.Error("a non-file launch stream reported a terminal file")
	}
	f, err := os.CreateTemp(t.TempDir(), "stderr")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	s = nodeStderr{out: out, launch: f}
	if s.TerminalFile() != f {
		t.Error("TerminalFile did not expose the launch stream's file")
	}
	// A launch stream with no log writes nothing for WriteLog.
	if n, err := (nodeStderr{out: out, launch: &bytes.Buffer{}}).WriteLog([]byte("x")); err != nil || n != 1 {
		t.Errorf("WriteLog = %d, %v; want 1, nil", n, err)
	}
	if out.Len() != 0 {
		t.Errorf("WriteLog reached the node buffer: %q", out.String())
	}
}

func TestStartupDAGExitCodeFromError(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want int
	}{
		{"nil", nil, 0},
		{"refusal keeps its code", nodeExit{Code: 2}, 2},
		{"wrapped refusal keeps its code", fmt.Errorf("wrap: %w", nodeExit{Code: 2}), 2},
		{"other error is 1", errors.New("boom"), 1},
	}
	for _, c := range cases {
		if got := startupExitCode(c.err); got != c.want {
			t.Errorf("%s: startupExitCode = %d, want %d", c.name, got, c.want)
		}
	}
}

func TestStartupDAGNodePanicExitsOne(t *testing.T) {
	dag := startupDAG{Nodes: []startupNode{
		{ID: "ok", Order: 0, Enabled: true, Run: func(context.Context, *nodeBuffer) error { return nil }},
		{ID: "boom", Order: 1, Enabled: true, Run: func(context.Context, *nodeBuffer) error { panic("kaboom") }},
	}}
	var out bytes.Buffer
	err := runDAG(context.Background(), dag, &out)
	if err == nil {
		t.Fatal("panicking node returned no error")
	}
	if !strings.Contains(err.Error(), "panicked") {
		t.Errorf("error does not name the panic: %v", err)
	}
	if got := startupExitCode(err); got != 1 {
		t.Errorf("panic exit code = %d, want 1", got)
	}
}

func TestStartupDAGNodeProgressConfigRegistersRow(t *testing.T) {
	var shownBefore int
	o := &Options{Progress: &progress.Config{OnShown: func() { shownBefore++ }}}
	coord := newProgressCoordinator(io.Discard, progress.Config{})
	cfg := o.nodeProgressConfig(coord, "setup", 3, "Setting up")
	if cfg.Live {
		t.Error("node progress is live; a node's line must never redraw into its buffer")
	}
	if cfg.Heartbeat != nodeProgressHeartbeat {
		t.Errorf("heartbeat = %v, want %v", cfg.Heartbeat, nodeProgressHeartbeat)
	}
	if cfg.OnShown == nil {
		t.Fatal("OnShown is nil")
	}
	cfg.OnShown()
	cfg.OnShown()
	if shownBefore != 2 {
		t.Errorf("launch OnShown ran %d times, want 2 (chained on every call)", shownBefore)
	}
	if _, ok := coord.rows["setup"]; !ok {
		t.Error("OnShown did not start the node's row in the coordinator")
	}
}

func TestStartupDAGNodeSpanIsLaunchSpan(t *testing.T) {
	o := &Options{}
	if sp := o.nodeSpan("startup.node"); sp != nil {
		t.Errorf("nodeSpan with no collector = %v, want nil span", sp)
	}
}

func TestStartupDAGMacOSOfferCouldAct(t *testing.T) {
	o, _ := newMacOSDefaultOfferTestOptions(t, "", false, nil)
	if !o.macOSOfferCouldAct() {
		t.Error("fresh Mac default selection: offer could not act, want true")
	}

	acked, _ := newMacOSDefaultOfferTestOptions(t, "", false, nil)
	if err := recordMacOSDefaultSeatbeltSelfAck(); err != nil {
		t.Fatal(err)
	}
	if acked.macOSOfferCouldAct() {
		t.Error("acknowledged Mac still offers, want false")
	}

	bad, _ := newMacOSDefaultOfferTestOptions(t, "", false, nil)
	bad.SetupName = "no-such-setup"
	if bad.macOSOfferCouldAct() {
		t.Error("selection error still offers, want false")
	}

	linux := &Options{setupOS: "linux"}
	if linux.macOSOfferCouldAct() {
		t.Error("linux launch offers, want false")
	}
}

// TestStartupSetupRefusalForUnknownSetupExitsTwo pins the SETUP node's refusal code: a `--setup`
// name this launch cannot run is misuse, so resolveSetup refuses with rc 2, and the node carries
// that code out through nodeExit for startupExitCode.
func TestStartupSetupRefusalForUnknownSetupExitsTwo(t *testing.T) {
	var stderr bytes.Buffer
	o := &Options{Stderr: &stderr, Workspace: t.TempDir(), SetupName: "no-such-setup-for-test"}
	rc, refused := o.resolveSetup(nil)
	if !refused {
		t.Fatalf("resolveSetup accepted an unknown --setup name; stderr=%q", stderr.String())
	}
	if rc != 2 {
		t.Errorf("resolveSetup rc = %d, want 2 for a bad --setup name", rc)
	}
	if got := startupExitCode(nodeExit{Code: rc}); got != 2 {
		t.Errorf("startupExitCode(nodeExit{%d}) = %d, want 2", rc, got)
	}
}

// TestStartupDAGSpanAttribution reads the launch trace after a DAG run and checks that each node's
// span carries the node's lane and has the launch's root span as its parent. A launch with no lane
// opens a flat span with no lane and no parent.
func TestStartupDAGSpanAttribution(t *testing.T) {
	var mu sync.Mutex
	var events []perf.Event
	log := perf.NewTraced(time.Now, perf.MintTrace(), func(e perf.Event) {
		mu.Lock()
		events = append(events, e)
		mu.Unlock()
	})
	root := log.Span("launch.root")
	o := &Options{Perf: log, Stderr: io.Discard, InvocationScope: &InvocationScope{root: root}}
	coord := newProgressCoordinator(io.Discard, progress.Config{})
	ids := []string{"CFG", "RG", "EXCL"}
	var dag startupDAG
	for i, id := range ids {
		order, span := i, "launch.trace."+strings.ToLower(id)
		dag.Nodes = append(dag.Nodes, startupNode{ID: id, Order: order, Enabled: true, Run: func(_ context.Context, out *nodeBuffer) error {
			o.nodeView(out, coord, id, order, id).nodeSpan(span).End()
			return nil
		}})
	}
	if err := runDAG(context.Background(), dag, io.Discard); err != nil {
		t.Fatalf("runDAG: %v", err)
	}
	(&Options{Perf: log, dagLane: "LONE"}).nodeSpan("launch.trace.no_root").End()
	(&Options{Perf: log}).nodeSpan("launch.trace.flat").End()
	root.End()

	mu.Lock()
	defer mu.Unlock()
	var rootID perf.SpanID
	for _, e := range events {
		if e.Kind == perf.KindStart && e.Name == "launch.root" {
			rootID = e.Span
		}
	}
	if rootID.IsZero() {
		t.Fatal("trace has no launch.root start")
	}
	laneOf := func(e perf.Event) string {
		for _, a := range e.Attrs {
			if a.Key == "lane" {
				return a.Value
			}
		}
		return ""
	}
	starts := map[string]perf.Event{}
	for _, e := range events {
		if e.Kind == perf.KindStart {
			starts[e.Name] = e
		}
	}
	for _, id := range ids {
		e, ok := starts["launch.trace."+strings.ToLower(id)]
		if !ok {
			t.Errorf("node %s has no span in the trace", id)
			continue
		}
		if got := laneOf(e); got != id {
			t.Errorf("node %s span lane = %q, want %q", id, got, id)
		}
		if e.Parent != rootID {
			t.Errorf("node %s span parent = %v, want the launch root %v", id, e.Parent, rootID)
		}
	}
	if e := starts["launch.trace.no_root"]; laneOf(e) != "LONE" || !e.Parent.IsZero() {
		t.Errorf("span with no root: lane = %q, parent = %v; want lane LONE and no parent", laneOf(e), e.Parent)
	}
	if e := starts["launch.trace.flat"]; laneOf(e) != "" || !e.Parent.IsZero() {
		t.Errorf("span with no lane: lane = %q, parent = %v; want a flat span", laneOf(e), e.Parent)
	}
}
