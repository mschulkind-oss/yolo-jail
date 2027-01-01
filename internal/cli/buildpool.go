package cli

// buildpool.go is a JAIL LAUNCH'S BUILD POOL (docs/reference/pi-extension-store-builds.md §5.2, §5.4;
// XB-D10, XB-D56): every key its fork-build slot serves — each plain fork's missing build, each
// patched fork's advance, each patched extension's advance and copy — runs at once, and the launch
// waits for the slowest key rather than the sum. It is run.Options.BuildSlot (runBuildSlot), and
// BuildForks and BuildTrees run their halves through it too.
//
// THE BOUNDS ARE THE POOL'S AND THE KEYS' OWN. Checks, which are network-bound and cheap, run at
// most run.SlotChecks at a time; a key's walk, replay and sealed build at most
// run.SlotBuildJails(rt), one on Apple Container. A key takes a build slot as soon as its own check
// finds something to walk, and never waits for other checks; slots go to the keys waiting for them
// in declaration order (fifoSem), whose lines print first. Each key keeps its own bounds — the
// check's fetch, the replay's, forkBuildWaitBound for its build — and patched-forks.md §6.6's locks,
// in their order: two keys of one repository serialize on its mirror lock and build in parallel
// (PPX-D13).
//
// THE OUTPUT KEEPS THE ORDER THE KEYS ARE DECLARED IN (PPX-D13, PF-D11). Each key's lines are
// buffered (poolItem.buf) and printed once it and every key before it have ended, the forks' before
// the extensions', as the two halves always printed. A build's start line, which carries its
// disclosures, prints at once, because a launch parked in silence reads as a hang; one progress line
// for the whole pool stands for what is running (internal/progress), and each build's result line
// carries its own time.
//
// ONE CTRL-C ENDS EVERY WAIT (PF-D57): the pool runs under one interrupt scope, the act's, whose
// context every key's check, walk, lock wait and build jail runs under. A Ctrl-C cancels them all;
// each key with a good build is handed it, and one with none goes without, said, and the next fresh
// launch builds it — a first advance's included, whose Ctrl-C once ended the whole launch (§7,
// PF-D80). A key that had not begun begins nothing.
//
// EVERY BUILD IS THE fork-build-jail CHILD (forkbuildchild.go). A build jail is a whole launch, and a
// launch run in this process mutates process-wide state — its signal arms (run's armstack.go), its
// pack-record scope — that two at once would share; a child has its own process, and its every
// stream is a pipe this process reads.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/capture"
	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/perf"
	"github.com/mschulkind-oss/yolo-jail/internal/pidlock"
	"github.com/mschulkind-oss/yolo-jail/internal/progress"
	"github.com/mschulkind-oss/yolo-jail/internal/richtext"
)

// buildPool is one fork-build slot's pool.
type buildPool struct {
	w         io.Writer // the launch stream
	cfg       progress.Config
	color     bool
	report    *buildReport
	checks    *fifoSem
	builds    *fifoSem
	act       *run.ActInterrupt
	start     func(context.Context)
	coalescer *packsrc.CheckCoalescer
	pressure  hostPressure // the host CPU pressure behind the panel's contention hint

	// refusing is closed once a key meets a patch series that does not apply and this launch would
	// refuse for it (failFast): no build jail that has not started starts after it.
	refusing     chan struct{}
	refusingOnce sync.Once

	// hostPinLost is closed once a build jail of this launch refuses to pin its host yolo (noteHostPin):
	// the flake-bundle changed under the launch, so no build that has not started starts after it.
	hostPinLost chan struct{}
	hostPinOnce sync.Once

	// settling counts the settler keys (addSettlingFork) whose patch-series applicability is not yet
	// settled; settledCh closes once none is, and every other key waits on it before a build slot
	// (XB-D66). settledOpen says it has closed. Under mu, except settling, which is set before run.
	settling    int
	settledCh   chan struct{}
	settledOpen bool

	mu         sync.Mutex
	ctx        context.Context
	panel      *progress.Panel
	cancelling bool
	items      []*poolItem
	flushed    int // items[:flushed] are printed
	ended      int
}

// poolItem is one key of the pool: its lines, and what it is doing now, which the pool's panel says.
// Every method is safe on a nil *poolItem, an advance outside a pool's, which then runs as an act of
// its own.
type poolItem struct {
	pool        *buildPool
	index       int
	label       string
	fork        packload.Fork
	hasFork     bool
	shortName   string
	preResolved bool
	work        func(it *poolItem)

	settler    bool // a key whose patch series may refuse the launch (XB-D66)
	settleOnce sync.Once

	buf            keyBuffer           // the key's lines (out and errw both), printed in declaration order
	phase          string              // "checking", "building" or "", under pool.mu
	note           string              // what a building key waits for, under pool.mu
	ended          bool                // under pool.mu
	panelItem      *progress.PanelItem // nil outside a pool or when panel is silent
	panelStarted   bool                // under pool.mu: true once build/report.begin ran
	panelCompleted bool                // under pool.mu: true once panelItem.Complete ran
	buildSpan      *perf.Span          // active preparation.build span, under pool.mu
	coalesce       string              // the host coalescer's last outcome for this key's check, under pool.mu
	coalesceLock   time.Duration       // the host check lock wait this key's check reported, under pool.mu
	coalesceLockOK bool                // under pool.mu: true once a host check lock wait was reported
}

// newBuildPool is the pool of a launch whose stream is w, running at most maxChecks checks and
// maxBuilds build jails at once (0: run's own bounds for rt, on poolCPUs), under act's interrupt scope.
func newBuildPool(w io.Writer, cfg progress.Config, color bool, workspace, rt string, maxChecks, maxBuilds int,
	act *run.ActInterrupt) *buildPool {
	if maxChecks <= 0 {
		maxChecks = run.SlotChecks
	}
	if maxBuilds <= 0 {
		maxBuilds = buildSlots(rt)
	}
	p := &buildPool{w: w, cfg: cfg, color: color, checks: newFIFOSem(maxChecks), builds: newFIFOSem(maxBuilds),
		act: act, ctx: context.Background(), refusing: make(chan struct{}), hostPinLost: make(chan struct{}),
		settledCh: make(chan struct{})}
	p.report = newBuildReport(workspace, rt, w, color)
	return p
}

// add appends a key, in declaration order; work runs on a goroutine of its own once the pool runs.
func (p *buildPool) add(label string, work func(it *poolItem)) {
	p.report.order[label] = len(p.items)
	p.items = append(p.items, &poolItem{pool: p, index: len(p.items), label: label, shortName: label, work: work})
}

// addFork appends a fork, pack-tree program, or extension key in declaration order with ShortLabel
// support and pool-local collision disambiguation (BUI-D1).
func (p *buildPool) addFork(f packload.Fork, work func(it *poolItem)) {
	label := f.Label()
	p.report.order[label] = len(p.items)
	p.items = append(p.items, &poolItem{
		pool:      p,
		index:     len(p.items),
		label:     label,
		fork:      f,
		hasFork:   true,
		shortName: f.ShortLabel(),
		work:      work,
	})
}

// addBatchFork appends a multi-program Go build batch in declaration order using batchShortName
// so build and reuse panels show the exact same unit name (e.g. "tillr (+12)").
func (p *buildPool) addBatchFork(forks []packload.Fork, work func(it *poolItem)) {
	label := batchShortName(forks)
	p.report.order[label] = len(p.items)
	p.items = append(p.items, &poolItem{
		pool:      p,
		index:     len(p.items),
		label:     label,
		shortName: label,
		work:      work,
	})
}

// addReusedFork records a pre-resolved cache hit in declaration order (no goroutine, no check/build
// slot). A pool with only pre-resolved items stays silent per BG-D10.
func (p *buildPool) addReusedFork(f packload.Fork) {
	label := f.Label()
	p.report.order[label] = len(p.items)
	p.items = append(p.items, &poolItem{
		pool:        p,
		index:       len(p.items),
		label:       label,
		fork:        f,
		hasFork:     true,
		shortName:   f.ShortLabel(),
		preResolved: true,
		ended:       true,
	})
}

// addReusedBatch records a pre-resolved cache-hit batch in declaration order using batchShortName
// so a warm launch collapses a batched unit to one line just like a build launch.
func (p *buildPool) addReusedBatch(forks []packload.Fork) {
	label := batchShortName(forks)
	p.report.order[label] = len(p.items)
	p.items = append(p.items, &poolItem{
		pool:        p,
		index:       len(p.items),
		label:       label,
		shortName:   label,
		preResolved: true,
		ended:       true,
	})
}

// addSettlingFork appends a patched fork whose patch series may refuse the launch. Until its work
// settles (after its walk, or on any exit), every other key waits before its build slot (XB-D66). With
// a patch-refusal hatch set nothing refuses, so it is an ordinary fork.
func (p *buildPool) addSettlingFork(f packload.Fork, work func(it *poolItem)) {
	if patchRefusalBypassed() {
		p.addFork(f, work)
		return
	}
	p.addFork(f, func(it *poolItem) {
		defer it.settle()
		work(it)
	})
	p.items[len(p.items)-1].settler = true
	p.settling++
}

// openSettledLocked opens the settle barrier once no settler is pending. Call with mu held.
func (p *buildPool) openSettledLocked() {
	if p.settling == 0 && !p.settledOpen {
		p.settledOpen = true
		close(p.settledCh)
	}
}

// settle records that this settler's patch-series applicability is known. Safe on a nil item, a
// non-settler, and any number of calls.
func (it *poolItem) settle() {
	if it == nil || !it.settler {
		return
	}
	it.settleOnce.Do(func() {
		p := it.pool
		p.mu.Lock()
		p.settling--
		p.openSettledLocked()
		p.mu.Unlock()
	})
}

// awaitSettled waits, holding no slot, until every settler has settled, or the pool starts refusing,
// or ctx ends. It reports whether the wait ended with the barrier open.
func (it *poolItem) awaitSettled(ctx context.Context) bool {
	p := it.pool
	p.mu.Lock()
	open, ch := p.settledOpen, p.settledCh
	p.mu.Unlock()
	if open {
		return true
	}
	it.setNote("waits for the other keys' patch series to settle", true)
	defer it.setNote("", false)
	select {
	case <-ch:
		return true
	case <-p.refusing:
		return false
	case <-ctx.Done():
		return false
	}
}

// resolveShortNames disambiguates only colliding ShortLabel() items in the pool (BUI-D1):
// first to SeriesKey() (+ " (upstream)" if set), and if still equal, to Key().
func (p *buildPool) resolveShortNames() {
	counts := make(map[string]int, len(p.items))
	for _, it := range p.items {
		if it.hasFork {
			it.shortName = it.fork.ShortLabel()
			counts[it.shortName]++
		} else if it.shortName == "" {
			it.shortName = it.label
		}
	}
	seriesCounts := make(map[string]int)
	collided := make([]bool, len(p.items))
	for i, it := range p.items {
		if !it.hasFork || counts[it.shortName] <= 1 {
			continue
		}
		collided[i] = true
		name := it.fork.SeriesKey()
		if name == "" {
			name = it.fork.ShortLabel()
		} else if it.fork.Upstream {
			name += " (upstream)"
		}
		it.shortName = name
		seriesCounts[it.shortName]++
	}
	for i, it := range p.items {
		if !collided[i] || seriesCounts[it.shortName] <= 1 {
			continue
		}
		if key := it.fork.Key(); key != "" {
			it.shortName = key
		}
	}
}

// patchRefusalBypassed reports whether a hatch is set that lets a launch go on past a patch series
// that does not apply, so the pool may not assume the launch will refuse.
func patchRefusalBypassed() bool {
	return os.Getenv(paths.AllowPatchFailuresEnv) != "" || os.Getenv(paths.AllowMissingProgramsEnv) != ""
}

// failFast is called by a key that met a patch series that does not apply: the launch will refuse
// (patchfailures.go) unless a hatch is set, so no build that has not started starts, where it would
// have run for tens of seconds to be thrown away. Builds already running end as they would. Safe on
// a nil pool and called any number of times.
func (p *buildPool) failFast() {
	if p == nil || patchRefusalBypassed() {
		return
	}
	p.refusingOnce.Do(func() { close(p.refusing) })
}

func (p *buildPool) isRefusing() bool {
	select {
	case <-p.refusing:
		return true
	default:
		return false
	}
}

// hostPinSkipReason says why a build that host-pin loss kept from starting did not start. It is not
// the patch-series reason: the build was never refused for its patches.
const hostPinSkipReason = "its build jail could not pin the host yolo, so the flake-bundle changed under this launch " +
	"and the launch started no further builds"

// noteHostPin records that a build jail of this launch could not pin its host yolo. Every build that
// has not started is refused the same way, so none starts after it, and the keys waiting for a build
// slot stop waiting. Safe on a nil pool and any number of calls.
func (p *buildPool) noteHostPin() {
	if p == nil {
		return
	}
	p.hostPinOnce.Do(func() { close(p.hostPinLost) })
}

// isHostPinned reports whether noteHostPin has run.
func (p *buildPool) isHostPinned() bool {
	select {
	case <-p.hostPinLost:
		return true
	default:
		return false
	}
}

// hostPinned reports whether this key's build was kept from starting by noteHostPin.
func (it *poolItem) hostPinned() bool { return it != nil && it.pool.isHostPinned() }

// hostPinWatch is the writer a build jail's stderr goes to: it passes every byte on to the key's
// stream and calls noteHostPin when the host-pin refusal line comes through, which the child prints
// on its stderr when it cannot pin its host yolo.
type hostPinWatch struct {
	it   *poolItem
	mu   sync.Mutex
	tail []byte // the last len(refusal)-1 bytes, so a line split across writes is still found
}

func (w *hostPinWatch) Write(p []byte) (int, error) {
	n, err := w.it.stream().Write(p)
	w.mu.Lock()
	defer w.mu.Unlock()
	w.tail = append(w.tail, p...)
	if bytes.Contains(w.tail, []byte(run.HostPinRefusal)) {
		w.it.pool.noteHostPin()
	}
	if keep := len(run.HostPinRefusal) - 1; len(w.tail) > keep {
		w.tail = w.tail[len(w.tail)-keep:]
	}
	return n, err
}

// errStream is where this key's build jails' stderr goes: its stream, watched for the host-pin refusal.
func (it *poolItem) errStream() io.Writer { return &hostPinWatch{it: it} }

// say prints a line on the launch stream above the pool's line, before or while it runs.
func (p *buildPool) say(markup string) {
	pr := richtext.Printer{W: p.writer(), Color: p.color}
	pr.Print(markup)
}

// writer is where a line the pool prints at once goes: through its progress panel while it runs, so
// the live panel is never torn, and to the stream before.
func (p *buildPool) writer() io.Writer {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.panel != nil {
		return p.panel
	}
	return p.w
}

// run runs every key at once under the act's one interrupt scope and returns once each has ended
// and its lines are printed. A pool with no keys starts nothing.
func (p *buildPool) run() {
	if len(p.items) == 0 {
		return
	}
	scope := func(ctx context.Context) { p.runUnder(ctx) }
	if p.act == nil {
		run.InterruptScopeWithFeedback(scope, p.onFirstInterrupt)
		return
	}
	p.act.ScopeWithFeedback(scope, p.onFirstInterrupt)
}

func (p *buildPool) onFirstInterrupt() {
	p.mu.Lock()
	p.cancelling = true
	panel := p.panel
	p.mu.Unlock()
	if panel != nil {
		panel.SetCancelling(true)
	}
}

// runUnder runs the same bounded pool under a parent act's cancellation context. The scheduler uses
// this to stop a plain-fork build when its subscription is revoked or its worker is stopped.
func (p *buildPool) runUnder(ctx context.Context) {
	hasWork := false
	for _, it := range p.items {
		if !it.preResolved {
			hasWork = true
			break
		}
	}
	if !hasWork {
		return
	}
	p.resolveShortNames()
	p.mu.Lock()
	p.ctx = ctx
	p.openSettledLocked() // a pool with no settler opens the barrier at once
	p.coalescer = packsrc.NewCheckCoalescer(ctx)
	panelCfg := p.cfg
	panelCfg.Hint = p.pressure.hint
	panel := panelCfg.StartPanel(p.w)
	p.panel = panel
	for _, it := range p.items {
		it.panelItem = panel.AddItem(it.shortName, "")
		if it.preResolved {
			it.panelCompleted = true
			p.ended++
			it.panelItem.SetReason("reused")
			it.panelItem.Complete(progress.StateReused, "reused")
		}
	}
	p.mu.Unlock()
	if p.start != nil {
		p.start(ctx)
	}
	var wg sync.WaitGroup
	for _, it := range p.items {
		if it.preResolved {
			continue
		}
		wg.Add(1)
		go func(it *poolItem) {
			defer wg.Done()
			defer it.end()
			it.work(it)
		}(it)
	}
	wg.Wait()
	shown := panel.Shown()
	panel.Done()
	p.mu.Lock()
	p.panel = nil
	p.mu.Unlock()
	if shown {
		for _, it := range p.items {
			if len(it.buf.Bytes()) == 0 && it.panelItem != nil {
				fmt.Fprintln(p.w, it.panelItem.SummaryLine())
			}
		}
		if summary := panel.SummaryLine(); summary != "" {
			fmt.Fprintln(p.w, summary)
		}
	}
}

// setPhase records what it is doing and updates the item's panel section.
func (it *poolItem) setPhase(phase string) {
	p := it.pool
	p.mu.Lock()
	it.phase = phase
	if phase == "" {
		it.note = ""
	}
	pi := it.panelItem
	done := it.panelCompleted
	p.mu.Unlock()
	if pi == nil || done {
		return
	}
	switch phase {
	case "checking":
		pi.SetState(progress.StateChecking, "checking")
	case "building":
		pi.SetState(progress.StateActive, "building")
	case "":
		pi.SetNote("")
	}
}

// setNote records what the key waits for, building or checking, when shown is set, and clears it
// otherwise.
func (it *poolItem) setNote(note string, shown bool) {
	if it == nil {
		return
	}
	if !shown {
		note = ""
	}
	p := it.pool
	p.mu.Lock()
	it.note = note
	pi := it.panelItem
	done := it.panelCompleted
	p.mu.Unlock()
	if pi != nil && !done {
		pi.SetNote(note)
	}
}

func (it *poolItem) beginPanelBuild(reason string) {
	if it == nil || it.pool == nil {
		return
	}
	p := it.pool
	p.mu.Lock()
	it.panelStarted = true
	pi := it.panelItem
	done := it.panelCompleted
	p.mu.Unlock()
	if pi == nil || done {
		return
	}
	if reason != "" {
		pi.SetReason(reason)
	}
	pi.SetStatus("starting sealed build container…")
	pi.SetState(progress.StateActive, "booting build jail")
}

func (it *poolItem) setPanelWaiting(status string) {
	if it == nil || it.pool == nil {
		return
	}
	p := it.pool
	p.mu.Lock()
	pi := it.panelItem
	done := it.panelCompleted
	p.mu.Unlock()
	if pi != nil && !done {
		pi.SetStatus(status)
		pi.SetState(progress.StateWaiting, "waiting")
	}
}

func (it *poolItem) setPanelStage(stage string) {
	if it == nil || it.pool == nil {
		return
	}
	p := it.pool
	p.mu.Lock()
	pi := it.panelItem
	done := it.panelCompleted
	p.mu.Unlock()
	if pi != nil && !done {
		pi.SetState(progress.StateActive, stage)
	}
}

func (it *poolItem) setPanelStatus(status string) {
	if it == nil || it.pool == nil {
		return
	}
	p := it.pool
	p.mu.Lock()
	pi := it.panelItem
	done := it.panelCompleted
	p.mu.Unlock()
	if pi != nil && !done {
		pi.SetStatus(status)
	}
}

func (it *poolItem) appendPanelTail(line string, warn bool) {
	if it == nil || it.pool == nil {
		return
	}
	p := it.pool
	p.mu.Lock()
	pi := it.panelItem
	done := it.panelCompleted
	p.mu.Unlock()
	if pi != nil && !done {
		pi.AppendTail(line, warn)
	}
}

func (it *poolItem) completePanel(state progress.PanelItemState, result string) {
	if it == nil || it.pool == nil {
		return
	}
	p := it.pool
	p.mu.Lock()
	if it.panelCompleted {
		p.mu.Unlock()
		return
	}
	it.panelCompleted = true
	pi := it.panelItem
	p.mu.Unlock()
	if pi != nil {
		pi.Complete(state, result)
	}
}

// end marks it ended and prints, in declaration order, every key's lines that may print now.
func (it *poolItem) end() {
	p := it.pool
	p.mu.Lock()
	it.ended, it.phase = true, ""
	p.ended++
	var chunks [][]byte
	for p.flushed < len(p.items) && p.items[p.flushed].ended {
		if data := p.items[p.flushed].buf.Bytes(); len(data) > 0 {
			chunks = append(chunks, data)
		}
		p.flushed++
	}
	panel := p.panel
	pi := it.panelItem
	completed := it.panelCompleted
	started := it.panelStarted
	if !completed {
		it.panelCompleted = true
	}
	p.mu.Unlock()

	if !completed && pi != nil {
		switch {
		case it.stopped():
			pi.Complete(progress.StateCancelled, "cancelled")
		case it.refused():
			pi.Complete(progress.StateCancelled, "skipped")
		case started:
			pi.Complete(progress.StateBuilt, "built")
		default:
			pi.Complete(progress.StateReused, "reused")
		}
	}
	if panel != nil {
		for _, data := range chunks {
			_, _ = panel.Write(data)
		}
	}
}

// context is the pool's interrupt scope's context, which a Ctrl-C cancels; Background outside one.
func (it *poolItem) context() context.Context {
	if it == nil {
		return context.Background()
	}
	it.pool.mu.Lock()
	defer it.pool.mu.Unlock()
	return it.pool.ctx
}

// stopped reports whether a Ctrl-C has ended the act's wait: this pool's, or an earlier scope's of
// the same act.
func (it *poolItem) stopped() bool {
	if it == nil {
		return false
	}
	return it.context().Err() != nil || it.pool.act.Interrupted()
}

// refused reports whether this key was kept from building by failFast, not by a Ctrl-C: another key's
// patch series does not apply and the launch will refuse, so the caller must not say a Ctrl-C happened.
func (it *poolItem) refused() bool {
	return it != nil && it.pool.isRefusing() && !it.stopped()
}

// stream is where the key's lines go: its buffer, printed in declaration order.
func (it *poolItem) stream() io.Writer { return &it.buf }

// check runs fn, the key's check, once a check slot is free, and reports whether it ran: false when
// a Ctrl-C ended the wait for the slot first. Outside a pool it runs fn at once.
func (it *poolItem) check(fn func()) bool {
	if it == nil {
		fn()
		return true
	}
	slotSpan := it.phaseSpan("preparation.check_slot")
	if !it.pool.checks.acquire(it.context(), it.index) {
		slotSpan.End()
		return false
	}
	slotSpan.End()
	defer it.pool.checks.release()
	it.setPhase("checking")
	defer it.setPhase("")
	sp := it.phaseSpan("preparation.check")
	defer func() { sp.EndWith(perf.Attr{Key: "coalesce", Value: it.coalesceOutcome()}) }()
	defer it.recordCoalesceLock(sp)
	fn()
	return true
}

// noteCoalesceLock records the time this key's check waited for the host check lock (HLC-D5).
func (it *poolItem) noteCoalesceLock(wait time.Duration) {
	if it == nil {
		return
	}
	it.pool.mu.Lock()
	defer it.pool.mu.Unlock()
	it.coalesceLock, it.coalesceLockOK = wait, true
}

// recordCoalesceLock emits preparation.check_lock under the check span when a host lock wait was reported.
func (it *poolItem) recordCoalesceLock(sp *perf.Span) {
	if it == nil || sp == nil {
		return
	}
	it.pool.mu.Lock()
	wait, ok := it.coalesceLock, it.coalesceLockOK
	it.pool.mu.Unlock()
	if ok {
		sp.RecordChild("preparation.check_lock", wait)
	}
}

// noteCoalesce records the host coalescer's outcome for this key's check (preparation.check's coalesce
// attribute): the last outcome the check reported, or "" when no fetch was coalescable.
func (it *poolItem) noteCoalesce(outcome string) {
	if it == nil {
		return
	}
	it.pool.mu.Lock()
	defer it.pool.mu.Unlock()
	it.coalesce = outcome
}

func (it *poolItem) coalesceOutcome() string {
	if it == nil {
		return ""
	}
	it.pool.mu.Lock()
	defer it.pool.mu.Unlock()
	return it.coalesce
}

// phaseSpan starts the launch's span for one key's check or build once its slot is taken, noting
// the key: the slot's keys run at once, so launch.fork_builds alone could not say which of them,
// or which phase, its time went to.
func (it *poolItem) phaseSpan(name string) *perf.Span {
	sp := it.pool.report.preparationSpanFor(name, it.label)
	if sp != nil {
		it.pool.report.perf.Note(name, it.label)
	}
	return sp
}

func (it *poolItem) setBuildSpan(sp *perf.Span) {
	if it == nil {
		return
	}
	it.pool.mu.Lock()
	defer it.pool.mu.Unlock()
	it.buildSpan = sp
}

func (it *poolItem) currentBuildSpan() *perf.Span {
	if it == nil {
		return nil
	}
	it.pool.mu.Lock()
	defer it.pool.mu.Unlock()
	return it.buildSpan
}

// build takes a build slot for the key's walk, replay and build, waiting for one, and returns its
// release; ok is false when a Ctrl-C ended the wait first, or when the pool is refusing (failFast: see
// refused), so no build starts. Outside a pool it takes nothing.
func (it *poolItem) build() (release func(), ok bool) {
	if it == nil {
		return func() {}, true
	}
	if it.pool.isRefusing() || it.pool.isHostPinned() {
		return func() {}, false
	}
	if !it.settler && !it.awaitSettled(it.context()) {
		return func() {}, false
	}
	// The wait for a slot also ends when the pool starts refusing (failFast), which cancels nothing
	// that already runs.
	ctx, cancel := context.WithCancel(it.context())
	defer cancel()
	go func() {
		select {
		case <-it.pool.refusing:
			cancel()
		case <-it.pool.hostPinLost:
			cancel()
		case <-ctx.Done():
		}
	}()
	if !it.pool.builds.acquire(ctx, it.index) {
		return func() {}, false
	}
	if it.pool.isRefusing() || it.pool.isHostPinned() {
		it.pool.builds.release()
		return func() {}, false
	}
	it.setPhase("building")
	sp := it.phaseSpan("preparation.build")
	it.setBuildSpan(sp)
	return func() {
		it.setBuildSpan(nil)
		if psi, ok := it.pool.pressure.avg10(); ok {
			sp.EndWith(perf.Attr{Key: "host_cpu_psi_avg10", Value: strconv.FormatFloat(psi, 'f', 2, 64)})
		} else {
			sp.End()
		}
		it.setPhase("")
		it.pool.builds.release()
	}, true
}

// keyBuffer is a bytes.Buffer safe for the writers of one key and the pool's flush.
type keyBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *keyBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

// Bytes is a copy of what was written.
func (s *keyBuffer) Bytes() []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]byte(nil), s.b.Bytes()...)
}

func (s *keyBuffer) String() string { return string(s.Bytes()) }

// fifoSem is a counting semaphore whose free slots go to the waiters in the order of their index,
// the keys' declaration order, so with one slot the keys run in turn, as the slot always ran them.
type fifoSem struct {
	mu      sync.Mutex
	free    int
	waiters []*fifoWaiter // by index
}

type fifoWaiter struct {
	index int
	ready chan struct{}
}

func newFIFOSem(n int) *fifoSem { return &fifoSem{free: max(1, n)} }

// acquire takes a slot, waiting for one, and reports false when ctx ended before it did.
func (s *fifoSem) acquire(ctx context.Context, index int) bool {
	s.mu.Lock()
	if ctx.Err() != nil {
		s.mu.Unlock()
		return false
	}
	if s.free > 0 && len(s.waiters) == 0 {
		s.free--
		s.mu.Unlock()
		return true
	}
	w := &fifoWaiter{index: index, ready: make(chan struct{})}
	at, _ := slices.BinarySearchFunc(s.waiters, index, func(w *fifoWaiter, i int) int { return w.index - i })
	s.waiters = slices.Insert(s.waiters, at, w)
	s.mu.Unlock()
	select {
	case <-w.ready:
		return true
	case <-ctx.Done():
	}
	s.mu.Lock()
	if i := slices.Index(s.waiters, w); i >= 0 {
		s.waiters = slices.Delete(s.waiters, i, i+1)
		s.mu.Unlock()
		return false
	}
	s.mu.Unlock()
	s.release() // handed a slot as ctx ended: give it on
	return false
}

// release frees a slot, to the first waiter when there is one.
func (s *fifoSem) release() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.waiters) > 0 {
		w := s.waiters[0]
		s.waiters = s.waiters[1:]
		close(w.ready)
		return
	}
	s.free++
}

// runBuildSlot is the fork-build slot's act (run.Options.BuildSlot): every key of req's two halves
// in one pool, printed on stream, and each half's answers.
func runBuildSlot(req run.BuildSlotRequest, stream io.Writer, color bool) (map[string]entrypoint.ForkDelivery,
	map[string]run.TreeDelivery) {
	if req.Forks != nil && req.Forks.FreshUpdate {
		fresh := *req.Forks
		fresh.FreshBoundary, fresh.FreshBoundaryErr, fresh.FreshIdentity = map[string]packsrc.CheckStart{}, map[string]error{}, map[string]string{}
		for _, key := range cachedGoodOwnerKeys(fresh.CachedGoodOwner) {
			fresh.FreshBoundaryErr[key] = errors.New("historical cached-good recovery cannot satisfy a fresh update request")
		}
		fresh.CachedGoodOwner = ""
		req.Forks = &fresh
	}
	if req.Trees != nil && req.Trees.FreshUpdate {
		fresh := *req.Trees
		fresh.FreshBoundary, fresh.FreshBoundaryErr, fresh.FreshIdentity = map[string]packsrc.CheckStart{}, map[string]error{}, map[string]string{}
		for _, key := range fresh.CachedGood {
			fresh.FreshBoundaryErr[key] = errors.New("historical cached-good recovery cannot satisfy a fresh update request")
		}
		fresh.CachedGood = nil
		req.Trees = &fresh
	}
	var workspace, rt string
	var cfg progress.Config
	var act *run.ActInterrupt
	switch {
	case req.Forks != nil:
		workspace, rt, cfg, act = req.Forks.Workspace, req.Forks.Runtime, req.Forks.Progress, req.Forks.Interrupt
	case req.Trees != nil:
		workspace, rt, cfg, act = req.Trees.Workspace, req.Trees.Runtime, req.Trees.Progress, req.Trees.Interrupt
	}
	pool := newBuildPool(stream, cfg, color, workspace, rt, req.MaxChecks, req.MaxBuilds, act)
	pool.report.perf = req.Perf
	pool.report.parent = req.Parent
	if req.Forks != nil && req.Forks.FreshUpdate || req.Trees != nil && req.Trees.FreshUpdate {
		pool.start = func(ctx context.Context) {
			local := *patchedAdvanceStore(true)
			local.Ctx = ctx
			store := &local
			if fr := req.Forks; fr != nil && fr.FreshUpdate {
				for _, pin := range fr.Pins {
					f := pin.Fork
					if f.IsPackTree() {
						continue // nothing upstream to re-resolve: its revision is the staged tree's digest
					}
					registerFreshPreparation(ctx, store, f, fr.Platform, fr.FreshIdentity, fr.FreshBoundary, fr.FreshBoundaryErr)
				}
			}
			if tr := req.Trees; tr != nil && tr.FreshUpdate {
				for _, f := range tr.Trees {
					if f.IsTree() {
						registerFreshPreparation(ctx, store, f, tr.Platform, tr.FreshIdentity, tr.FreshBoundary, tr.FreshBoundaryErr)
					}
				}
			}
		}
	}
	var mu sync.Mutex
	forks := map[string]entrypoint.ForkDelivery{}
	trees := map[string]run.TreeDelivery{}
	if fr := req.Forks; fr != nil {
		if fr.CachedGoodOwner != "" {
			// THE OWNER KEYS, comma-separated (run.ForkBuildRequest.CachedGoodOwner): each selected
			// patched fork among them is handed its recorded good build; a key no pin carries any more
			// is answered with why.
			owners := cachedGoodOwnerKeys(fr.CachedGoodOwner)
			filtered := *fr
			filtered.Pins = make([]packload.ForkPin, 0, len(fr.Pins))
			found := map[string]bool{}
			for _, pin := range fr.Pins {
				if key := pin.Fork.Key(); slices.Contains(owners, key) && pin.Fork.Patched() && !found[key] {
					found[key] = true
					forks[pin.Fork.Bin] = runCachedGoodFork(pin.Fork, *fr, stream)
					continue
				}
				filtered.Pins = append(filtered.Pins, pin)
			}
			for _, key := range owners {
				if !found[key] {
					forks[key] = entrypoint.ForkDelivery{Reason: "cached-good selector no longer names a selected patched program — run `yolo pack status` and select the owner key shown there"}
				}
			}
			filtered.CachedGoodOwner = ""
			req.Forks = &filtered
		}
	}
	if fr := req.Forks; fr != nil {
		addForkKeys(pool, *fr, color, func(bin string, d entrypoint.ForkDelivery) {
			mu.Lock()
			defer mu.Unlock()
			forks[bin] = d
		})
	}
	if tr := req.Trees; tr != nil && len(tr.CachedGood) > 0 {
		// CACHED-GOOD EXTENSIONS (docs/reference/patched-forks.md §8.5): the record's older good build,
		// validated, is each one's per-launch copy, with no advance and no next-launch registration.
		filtered := *tr
		filtered.Trees = nil
		for _, f := range tr.Trees {
			if slices.Contains(tr.CachedGood, f.Key()) {
				trees[f.Key()] = runCachedGoodTree(f, *tr, stream, color)
				continue
			}
			filtered.Trees = append(filtered.Trees, f)
		}
		filtered.CachedGood = nil
		req.Trees = &filtered
	}
	if tr := req.Trees; tr != nil {
		for _, f := range tr.Trees {
			pool.addFork(f, func(it *poolItem) {
				d := deliverTree(f, *tr, pool.report, it, color)
				mu.Lock()
				defer mu.Unlock()
				trees[f.Key()] = d
			})
		}
	}
	pool.run()
	if !act.Interrupted() {
		// The persistent scheduler owns background fork pre-warming; do not start a competing one-shot
		// advance from this launch. Registration follows the existing build slot so cold readiness still
		// performs its ordinary foreground pin/build when no artifact exists.
		if req.Forks != nil {
			if err := registerForkPreparation(req.Forks.Pins, *req.Forks, stream, color, req.Perf); err != nil {
				fmt.Fprintf(stream, "⚠ yolo could not record the next-launch update for the background builder (%v). Run yolo pack prepare stop, then yolo pack prepare start\n", err)
			}
		}
	}
	// A cause that held a good build is said once, when every key has printed (buildcauses.go).
	pool.report.flush()
	if !act.Interrupted() {
		if tr := req.Trees; tr != nil && tr.Build {
			span := pool.report.preparationSpan("preparation.registration")
			err := registerTreePreparation(tr.Trees, *tr, stream)
			pool.report.preparationOutcome("preparation.registration", "selected trees", err)
			span.End()
			if err != nil {
				fmt.Fprintf(stream, "⚠ yolo could not record the next-launch update for the background builder (%v). Run yolo pack prepare stop, then yolo pack prepare start\n", err)
			}
		}
	}
	return forks, trees
}

// addForkKeys adds the fork builds' keys to pool, in the order the request names them: each patched
// fork's advance, and each plain fork the store holds no build of at its pin, whose cost the launch
// states once, as auto-capture states its (a source build fetches its dependencies and compiles, once
// per commit per machine). A plain fork the store holds a build of is answered at once.
//
// Patched next-launch forks are served without a foreground advance when a good build exists; their
// selected subscription is recorded by runBuildSlot after the pool completes.
func addForkKeys(pool *buildPool, req run.ForkBuildRequest, color bool, answer func(string, entrypoint.ForkDelivery)) {
	store := &capture.Store{Dir: paths.CapturesDir()}
	planSp := pool.report.perf.Span("launch.fork_builds.plan_batch")
	missing, packTrees := 0, 0
	type poolAction struct {
		index int
		add   func()
	}
	var actions []poolAction
	freshAnswer := func(f packload.Fork, d entrypoint.ForkDelivery) {
		if req.FreshUpdate && d.Key == "" && d.FreshFailure == "" {
			d.FreshFailure = d.Reason
			if d.FreshFailure == "" {
				d.FreshFailure = "no build was delivered"
			}
		}
		answer(f.Bin, d)
	}

	var planItems []forkBuildPlanItem
	byIndex := make(map[int]forkBuild, len(req.Pins))
	for index, pin := range req.Pins {
		p, f := pin, pin.Fork
		if f.Patched() {
			actions = append(actions, poolAction{index, func() {
				pool.addSettlingFork(f, func(it *poolItem) {
					if req.FreshUpdate {
						noteSkipPatchesFresh(it.stream(), color, f)
						after := req.FreshBoundary[f.Key()]
						boundaryErr := req.FreshBoundaryErr[f.Key()]
						result := advancePatchedFork(f, advanceOptions{platform: req.Platform, runtime: req.Runtime,
							workspace: req.Workspace, imagePackages: req.ImagePackages, parentLaunch: req.ParentLaunch, out: it.stream(), errw: it.stream(), color: color, launch: true,
							freshCheck: true, freshBoundary: after, freshBoundaryErr: boundaryErr,
							freshIdentity: req.FreshIdentity[f.Key()], hand: req.Hand, act: req.Interrupt, report: pool.report, slot: it})
						delivery := result.forkDelivery()
						delivery.FreshFailure = result.freshFailure()
						if result.pending != nil {
							delivery.FreshError = result.pending
						}
						answer(f.Bin, delivery)
						return
					}
					answer(f.Bin, deliverPatchedFork(f, req, pool.report, it, color))
				})
			}})
			continue
		}
		if req.FreshUpdate && !f.IsPackTree() {
			actions = append(actions, poolAction{index, func() {
				pool.addFork(f, func(it *poolItem) {
					answer(f.Bin, freshPlainPreparationForLaunch(it.pool.ctx, f, req, it.stream()))
				})
			}})
			continue
		}

		b := forkBuild{Fork: f, Commit: p.Commit, Platform: req.Platform, parentImagePackages: req.ImagePackages, parentLaunch: req.ParentLaunch}.withInputTreeSHA()
		byIndex[index] = b
		planItems = append(planItems, forkBuildPlanItem{Index: index, Build: b, Eligible: true})
	}

	var scanCache forkBuildScanCache
	units := planForkBuildUnits(planItems, req.Runtime)
	for _, unit := range units {
		type hitItem struct {
			index int
			b     forkBuild
			entry *capture.Entry
		}
		type missItem struct {
			index   int
			cand    goBuildCandidate
			b       forkBuild
			missErr error
		}
		var hits []hitItem
		var misses []missItem
		for _, cand := range unit.Members {
			b := byIndex[cand.Index]
			lookup := pool.report.perf.Span("launch.fork_builds.exact_lookup")
			entry, _, cached, missErr := b.resolveMarkedWithCache(store, &scanCache)
			lookup.EndWith(perf.Attr{Key: "outcome", Value: exactLookupOutcome(cached, missErr)})
			if missErr == nil {
				hits = append(hits, hitItem{index: cand.Index, b: b, entry: entry})
			} else {
				misses = append(misses, missItem{index: cand.Index, cand: cand, b: b, missErr: missErr})
			}
		}
		if len(hits) > 0 {
			hits := hits
			hitForks := make([]packload.Fork, len(hits))
			for i, h := range hits {
				hitForks[i] = h.b.Fork
			}
			actions = append(actions, poolAction{hits[0].index, func() {
				if len(hits) >= 2 {
					pool.addReusedBatch(hitForks)
				} else {
					pool.addReusedFork(hitForks[0])
				}
				for _, h := range hits {
					answer(h.b.Fork.Bin, entrypoint.ForkDelivery{Key: h.entry.Key, Reused: true})
				}
			}})
		}
		if len(misses) == 0 {
			continue
		}
		if len(misses) >= 2 {
			members := make([]goBatchMember, len(misses))
			missForks := make([]packload.Fork, len(misses))
			for i, m := range misses {
				if m.b.Fork.IsPackTree() {
					packTrees++
				} else {
					missing++
				}
				missForks[i] = m.b.Fork
				members[i] = goBatchMember{
					Build: m.b, Spec: m.cand.Spec, MissWhy: buildMissWhy(m.b, m.missErr),
				}
			}
			actions = append(actions, poolAction{misses[0].index, func() {
				pool.addBatchFork(missForks, func(it *poolItem) {
					deliveries := buildGoBatchForLaunch(members, req.Runtime, store, pool.report, it, color)
					for _, result := range deliveries {
						freshAnswer(result.Member.Build.Fork, result.Delivery)
					}
				})
			}})
			continue
		}
		m := misses[0]
		f := m.b.Fork
		if f.IsPrebuilt() {
			actions = append(actions, poolAction{m.index, func() {
				pool.addFork(f, func(it *poolItem) { freshAnswer(f, fetchPrebuiltForLaunch(m.b, req.Runtime, it, color)) })
			}})
			continue
		}
		if f.IsPackTree() {
			packTrees++
			if strings.TrimSpace(f.Build) == "" {
				actions = append(actions, poolAction{m.index, func() {
					pool.addFork(f, func(it *poolItem) { freshAnswer(f, copyPackTreeForLaunch(m.b, req.Runtime, it, color, m.missErr)) })
				}})
				continue
			}
		} else {
			missing++
		}
		actions = append(actions, poolAction{m.index, func() {
			pool.addFork(f, func(it *poolItem) {
				freshAnswer(f, buildPlainForkForLaunch(m.b, req.Runtime, pool.report, it, color, m.missErr))
			})
		}})
	}

	slices.SortFunc(actions, func(a, b poolAction) int { return a.index - b.index })
	planSp.End()
	for _, action := range actions {
		action.add()
	}
	if missing > 0 && !req.Interrupt.Interrupted() {
		pool.say(fmt.Sprintf("[bold]fork builds[/bold]  %d %s never built at %s on this machine[dim] — each is built "+
			"once now, from its pinned commit, and every later launch uses that build[/dim]", missing,
			plural(missing, "fork", "forks"), plural(missing, "its pin", "their pins")))
	}
	if packTrees > 0 && !req.Interrupt.Interrupted() {
		pool.say(fmt.Sprintf("[bold]program builds[/bold]  %d %s from a pack's own tree, never built from this "+
			"content on this machine[dim] — each is built once now, and every later launch with the same "+
			"tree uses that build[/dim]", packTrees, plural(packTrees, "program", "programs")))
	}
}

// goBuildCandidateFor is the planner input for a resolved launch or pack-build pin.
func goBuildCandidateFor(index int, b forkBuild, rt string) goBuildCandidate {
	spec, parsed := parseGoBuildCommand(b.Fork.Build)
	kind, source, srcDir := goBuildKindPlainSource, packsrc.BuildSource(b.Fork.Source), ""
	if b.Fork.IsPackTree() {
		kind, source, srcDir = goBuildKindPackTree, b.Fork.BuildSource(), b.Fork.SourceDir()
	}
	packs := sealPacks(b.Fork)
	slices.Sort(packs)
	return goBuildCandidate{
		Index: index, Kind: kind, Pack: b.Fork.Pack, Source: source, Revision: b.Commit,
		Platform: b.Platform, Runtime: rt, SealPacks: strings.Join(packs, "\x1f"), NodeFloor: b.Fork.NodeFloor,
		BuildCaches: len(b.Fork.BuildCaches), PackCommit: b.Fork.PackCommit, SrcDir: srcDir, LockPath: b.lockPath(),
		Produces: slices.Clone(b.Fork.Produces), Spec: spec, Parsed: parsed,
	}
}

type launchGoBatchDelivery struct {
	Member   goBatchMember
	Delivery entrypoint.ForkDelivery
}

// buildGoBatchForLaunch adapts one planned batch to the launch pool's one-slot/report lifecycle.
func buildGoBatchForLaunch(members []goBatchMember, rt string, store *capture.Store, report *buildReport,
	it *poolItem, color bool) []launchGoBatchDelivery {
	deliveries := make([]launchGoBatchDelivery, len(members))
	for i := range members {
		deliveries[i].Member = members[i]
	}
	stopped := func(member goBatchMember, what string) entrypoint.ForkDelivery {
		b := member.Build
		epr := richtext.Printer{W: it.stream(), Color: color}
		if b.Fork.IsPackTree() {
			epr.Printf("[yellow]%s[/yellow]", richtext.Escape(fmt.Sprintf("Warning: %s was not built from %s — a Ctrl-C ended this launch's wait for its builds. The next launch builds it, or %s now.",
				b.Fork.Bin, packTreeWhat(b), packTreeRetry(b.Fork))))
			return entrypoint.ForkDelivery{Reason: buildOf(b) + " was " + what + ": a Ctrl-C ended the launch's " +
				"wait for its builds — the next launch builds it, or " + packTreeRetry(b.Fork) + " on the host"}
		}
		epr.Printf("[yellow]%s[/yellow]", richtext.Escape(fmt.Sprintf("Warning: %s was not built at %s — a Ctrl-C ended this launch's wait for its fork builds, and this launch continues without %s. The next launch builds it.",
			b.Fork.Key(), shortSHA(b.Commit), b.Fork.Bin)))
		return entrypoint.ForkDelivery{Reason: buildOf(b) + " was " + what + ": a Ctrl-C ended the launch's " +
			"wait for its fork builds — the next launch builds it"}
	}
	if it.stopped() {
		for i := range members {
			deliveries[i].Delivery = stopped(members[i], "not started")
		}
		return deliveries
	}
	release, ok := it.build()
	if !ok {
		for i := range members {
			if it.hostPinned() {
				deliveries[i].Delivery = entrypoint.ForkDelivery{Reason: buildOf(members[i].Build) +
					" was not started: " + hostPinSkipReason + " — the next launch builds it"}
			} else if it.refused() {
				deliveries[i].Delivery = entrypoint.ForkDelivery{Reason: buildOf(members[i].Build) +
					" was not started: another fork's patch series does not apply and the launch started no further builds"}
			} else {
				deliveries[i].Delivery = stopped(members[i], "not started")
			}
		}
		return deliveries
	}
	defer release()
	if refused := report.refusedSeal(members[0].Build.Fork); refused != nil {
		for i, member := range members {
			report.skipLine(member.Build.Fork, refused, it.stream())
			deliveries[i].Delivery = entrypoint.ForkDelivery{Reason: buildOf(member.Build) +
				" was not started: its build jail would refuse to start on the host — the next launch builds it" +
				member.Build.Fork.PrebuiltOptInClause(member.Build.Platform), Cause: refused.cause}
		}
		return deliveries
	}

	labels := make([]string, len(members))
	for i := range members {
		labels[i] = members[i].Build.Fork.Label()
	}
	first := members[0].Build
	memberIndexes := make([]int, len(members))
	for i := range memberIndexes {
		memberIndexes[i] = i
	}
	line := renderBatchGoBuildScript(members[0].Spec.ModuleRoot, members[0].Spec.Env,
		members[0].Spec.Flags, batchPackages(members, memberIndexes), first.Fork.PackCommit)
	r := report.begin(buildStart{
		fork: first.Fork, label: "Go build batch: " + strings.Join(labels, ", "),
		what:        "one sealed build of " + strings.Join(labels, ", ") + " at " + shortSHA(first.Commit),
		why:         ", " + plural(len(members), "compatible program", "compatible programs") + " share one Go module build",
		shortReason: "first build", line: line, runs: "it runs once: " + line,
	}, it)
	ctx := it.context()
	bound := false
	results := buildGoBatch(members, buildMode{
		lock: pidlock.Mode{Wait: true, Bound: forkBuildWaitBound, Cancel: ctx.Done()}, run: r,
		runJail: childJail(ctx, color, &bound), runtime: rt, admitCtx: ctx, sourceCheckoutCtx: ctx,
	}, store, richtext.Printer{W: it.stream(), Color: color}, it.stream(), it.errStream(), color)
	allReused, anyFailure := true, false
	for i, result := range results {
		b := result.Member.Build
		if result.Err == nil {
			allReused = allReused && result.Reused
			if result.Entry != nil {
				deliveries[i].Delivery = entrypoint.ForkDelivery{Key: result.Entry.Key, Reused: result.Reused}
				continue
			}
			result.Err = errors.New("no capture entry was produced")
		}
		allReused, anyFailure = false, true
		if bound {
			result.Err = fmt.Errorf("it ran past the %s bound and was stopped: %w", forkBuildWaitBound, result.Err)
		}
		if ctx.Err() != nil {
			r.fail("interrupted")
			deliveries[i].Delivery = stopped(result.Member, "stopped")
			continue
		}
		var ns forkBuildNotStarted
		if errors.As(result.Err, &ns) && !bound {
			cause := ns.buildCause(sealPacks(b.Fork))
			cause.Log = r.logPath
			if ns.configRefused(b.Fork) {
				report.noteRefused(b.Fork, cause)
			}
			deliveries[i].Delivery = entrypoint.ForkDelivery{Reason: buildOf(b) + " was not started: " + result.Err.Error() +
				" on the host — the next launch builds it" + b.Fork.PrebuiltOptInClause(b.Platform), Cause: cause}
			continue
		}
		deliveries[i].Delivery = entrypoint.ForkDelivery{Reason: buildOf(b) + " failed on the host (" + result.Err.Error() +
			withBuildLog(r.logPath) + ")"}
	}
	if anyFailure {
		r.fail("failed")
		epr := richtext.Printer{W: it.stream(), Color: color}
		for i := range results {
			if results[i].Err != nil {
				epr.Printf("[yellow]%s[/yellow]", richtext.Escape(fmt.Sprintf("Warning: could not build %s in the shared Go build (%v)",
					results[i].Member.Build.Fork.Label(), results[i].Err)))
			}
		}
		for _, line := range r.failureLines() {
			epr.Print(line)
		}
	} else {
		if allReused {
			r.markReused()
		}
		r.done("[green]built[/green] " + richtext.Escape(strings.Join(labels, ", ")+"; this jail runs them"))
	}
	return deliveries
}
