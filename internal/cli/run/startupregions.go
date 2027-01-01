package run

import (
	"context"
	"errors"
	"io"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/perf"
	"github.com/mschulkind-oss/yolo-jail/internal/progress"
	"github.com/mschulkind-oss/yolo-jail/internal/runtime"
	"github.com/mschulkind-oss/yolo-jail/internal/storage"
)

// startupregions.go holds the helpers the startup DAG's nodes share (the function-level plan in
// docs/design/concurrent-startup-dag.md): a node's view of Options, its exit code, its Stderr, its
// progress rendering, its span, and the read-only check for the macOS default offer; and the store
// probes, the two nodes a fresh launch starts ahead of the rest (startStoreProbes).

// nodeView is the options view of one node: a shallow copy of o that the node's method writes into,
// so its writes never reach the shared o. Its Stderr is the node's buffer, flushed in Order, and its
// progress is the node's line in coord (nodeProgressConfig). The copy drops the launch's live
// progress line and its phase line, so a node never redraws a terminal line into its buffer.
func (o *Options) nodeView(out *nodeBuffer, coord *progressCoordinator, id string, order int, label string) *Options {
	v := *o
	v.Stderr = nodeStderr{out: out, launch: o.Stderr}
	v.dagLane = id
	cfg := o.nodeProgressConfig(coord, id, order, label)
	v.Progress = &cfg
	v.progressStderr = nil
	v.phaseLine = nil
	return &v
}

// nodeProgressHeartbeat is far longer than any launch step: a node's line never redraws into its
// buffer, so the heartbeat has nothing to say.
const nodeProgressHeartbeat = 24 * time.Hour

// nodeProgressConfig is the launch's rendering for a node's line: no live redraw, and the node's row in
// coord started the first time its line is shown. The row's elapsed time and heartbeat are coord's
// (progressCoordinator), so the node's own line heartbeat does not fire. The launch's own OnShown
// still runs first.
func (o *Options) nodeProgressConfig(coord *progressCoordinator, id string, order int, label string) progress.Config {
	cfg := o.progressConfig()
	cfg.Live = false
	cfg.Heartbeat = nodeProgressHeartbeat
	prev := cfg.OnShown
	var started sync.Once
	cfg.OnShown = func() {
		if prev != nil {
			prev()
		}
		started.Do(func() { coord.Start(id, order, label) })
	}
	return cfg
}

// liveStderr returns the launch's unbuffered stderr stream even when o is a DAG nodeView whose
// Stderr is a buffered nodeStderr. Blocking wait notices (such as waiting on a concurrent launch's
// workspace lock) write here so the operator sees why the launch is paused immediately.
func (o *Options) liveStderr() io.Writer {
	if ns, ok := o.Stderr.(nodeStderr); ok && ns.launch != nil {
		return ns.launch
	}
	return o.Stderr
}

// nodeStderr is a node's Stderr: its writes go to the node's buffer, and the launch stream answers
// the questions a writer can be asked about its destination, so colors and the log stay as they are
// on the launch stream.
type nodeStderr struct {
	out    *nodeBuffer
	launch io.Writer
}

// Write appends p to the node's buffer.
func (s nodeStderr) Write(p []byte) (int, error) { return s.out.Write(p) }

// TerminalFile is the launch stream's terminal file, nil when the launch stream has none.
func (s nodeStderr) TerminalFile() *os.File {
	switch w := s.launch.(type) {
	case *os.File:
		return w
	case interface{ TerminalFile() *os.File }:
		return w.TerminalFile()
	}
	return nil
}

// WriteLog writes p to the launch stream's log alone, the way LaunchLogOnly does for the launch
// stream, so output a node marks log-only still reaches launch.log and never the buffer.
func (s nodeStderr) WriteLog(p []byte) (int, error) {
	return LaunchLogOnly(s.launch).Write(p)
}

// nodeExit is the error a node returns after it has printed its refusal through its view: Code is the
// process exit code. Any other error out of runDAG, a panic or a graph error included, exits 1.
type nodeExit struct{ Code int }

func (e nodeExit) Error() string { return "startup node exited with code " + strconv.Itoa(e.Code) }

// startupExitCode is the exit code of a runDAG error: 0 for nil, the Code of a nodeExit, else 1.
func startupExitCode(err error) int {
	if err == nil {
		return 0
	}
	var exit nodeExit
	if errors.As(err, &exit) {
		return exit.Code
	}
	return 1
}

// nodeSpan opens a span for a node's work. A node's span is a Child of the launch's root span, with
// its lane attribute. A launch with no lane (the macos-user arm) opens a flat span, as before.
func (o *Options) nodeSpan(name string) *perf.Span {
	if o.dagLane == "" {
		return o.Perf.Span(name)
	}
	lane := perf.Attr{Key: "lane", Value: o.dagLane}
	if sp := o.launchRootSpan().Child(name, lane); sp != nil {
		return sp
	}
	return o.Perf.SpanWith(name, lane)
}

// launchRootSpan is the span a node's span is a child of: the ParentSpan of a launch inside another
// launch's collector, else the invocation root. Nil when the launch has neither.
func (o *Options) launchRootSpan() *perf.Span {
	if o.ParentSpan != nil {
		return o.ParentSpan
	}
	s := o.InvocationScope
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.root
}

// macOSOfferCouldAct is whether offerMacOSDefaultSetup could prompt or record for this launch. It is
// read-only: it makes the setup selection resolveSetup makes, before offerMacOSDefaultSetup runs,
// and a selection error means the offer cannot act (resolveSetup refuses before the offer). The
// inputs match resolveSetup's SetupInputs.
func (o *Options) macOSOfferCouldAct() bool {
	if o.setupGOOS() != "darwin" || o.inJail() {
		return false
	}
	choice, err := config.SelectSetup(config.SetupInputs{
		Verb:      config.SetupForLaunch,
		Flag:      o.SetupName,
		Getenv:    o.Getenv,
		GOOS:      o.setupGOOS(),
		InSession: o.inJail(),
	})
	if err != nil {
		return false
	}
	return choice.Setup.Name == "seatbelt-self" && !macOSDefaultSeatbeltSelfAcked()
}

// interruptOrDone returns a channel that closes when interrupt closes or ctx ends, so a node's
// readiness wait stops on a Ctrl-C or a sibling's failure. The returned func releases the watcher.
func interruptOrDone(ctx context.Context, interrupt <-chan struct{}) (<-chan struct{}, func()) {
	out, stop := make(chan struct{}), make(chan struct{})
	go func() {
		select {
		case <-interrupt:
		case <-ctx.Done():
		case <-stop:
			return
		}
		close(out)
	}()
	return out, func() { close(stop) }
}

// storeProbes is the PRUNE and MISE nodes of a fresh launch, running beside the launch's own
// goroutine: which jails run, and the mise store resolved against them. Its fields other than done
// are read only after join.
type storeProbes struct {
	done chan struct{}
	// out holds what the nodes printed, for the caller to flush where their Order puts it.
	out nodeBuffer
	// err is a node that panicked. A mise-store refusal is miseErr, never err.
	err error

	pruneRan  bool
	live      map[string]struct{}
	liveKnown bool

	miseRan bool
	miseRes storage.MiseStoreResolution
	miseErr error
}

// join waits for both nodes to end. Idempotent.
func (p *storeProbes) join() { <-p.done }

// startStoreProbes starts PRUNE and MISE and returns at once. They depend on nothing but the runtime
// and the stale container being gone, so a fresh launch starts them before its installer captures, tap
// programs and fork plan rather than after. Both are disabled in a jail, which cannot see its siblings,
// and under the seal, whose /mise is its own.
//
// snap is the orphan sweep's listing of the runtime. PRUNE reads the running jails from it, and hands
// them to MISE, rather than listing the containers again. An unknown snap has PRUNE list them itself.
//
// The nodes read a copy of o taken here, on the caller's goroutine, because the launch goes on writing
// o while they run.
func (o *Options) startStoreProbes(rt string, coord *progressCoordinator, snap yoloContainerSnapshot) *storeProbes {
	p := &storeProbes{done: make(chan struct{})}
	base := *o
	enabled := !o.inJail() && !o.Sealed
	dag := startupDAG{Nodes: []startupNode{
		{ID: "PRUNE", Order: 4, Enabled: enabled, Run: func(_ context.Context, out *nodeBuffer) error {
			v := base.nodeView(out, coord, "PRUNE", 4, "Checking running jails")
			defer coord.Done("PRUNE", abandonLine)
			sp := v.nodeSpan("launch.probe_store_prune")
			// The launch's one container listing, the orphan sweep's (reapSnap), when it answered. Only an
			// unanswered sweep asks again, so an unknown listing is never read as "nothing live".
			if live, known := snap.liveNames(); known {
				p.live, p.liveKnown = live, true
			} else {
				p.live, p.liveKnown = v.liveYoloContainers(rt)
			}
			sp.End()
			p.pruneRan = true
			return nil
		}},
		{ID: "MISE", Order: 5, Enabled: enabled, Deps: []string{"PRUNE"}, Run: func(_ context.Context, out *nodeBuffer) error {
			v := base.nodeView(out, coord, "MISE", 5, "Resolving mise store")
			defer coord.Done("MISE", abandonLine)
			sp := v.nodeSpan("launch.resolve_mise_store")
			// A refusal is stored, not returned: the launch reports it once the startup region has
			// succeeded, so an image failure always wins over it.
			p.miseRes, p.miseErr = v.resolveLaunchMiseStoreWithLive(rt, v.pr(v.Stderr), runtime.LiveSet{
				Names: p.live,
				Known: p.liveKnown,
			}, true)
			sp.End()
			p.miseRan = true
			return nil
		}},
	}}
	go func() {
		defer close(p.done)
		p.err = runDAG(context.Background(), dag, &p.out)
	}()
	return p
}
