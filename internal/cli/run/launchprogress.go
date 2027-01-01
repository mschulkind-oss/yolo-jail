package run

import (
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
	"github.com/mschulkind-oss/yolo-jail/internal/perf"
	"github.com/mschulkind-oss/yolo-jail/internal/progress"
	"github.com/mschulkind-oss/yolo-jail/internal/tty"
)

// launchprogress.go is how the launcher's long host-side steps say they are still
// running (internal/progress): the image build and delivery (through
// image.AutoLoadOptions.Progress), the source build of yolo's own binaries, the
// store-delivered package builds, and a wait on another launch's housekeeping.
//
// Every line goes to the launch stream, o.Stderr, which is teed to launch.log. On
// a terminal the line redraws in place and the tee keeps the redraws out of the
// log (teeLog.WriteTransient); anywhere else it is written as lines. Either way a
// step that ends within progress.DefaultGrace prints nothing, so a warm launch is
// unchanged. This is progress, never a density control: OQ-RO3's no-quiet-mode
// rule is untouched, and nothing here can hide a line anything else prints.

// progressConfig is the rendering for this launch's stream.
func (o *Options) progressConfig() progress.Config {
	if o.Progress != nil {
		return *o.Progress
	}
	live := o.IsTTYStderr != nil && o.IsTTYStderr() &&
		(o.Getenv == nil || o.Getenv("TERM") != "dumb")
	return progress.Config{
		Live:   live,
		Plain:  tty.NoColor(o.Getenv),
		Width:  func() int { return tty.Width(os.Stderr.Fd()) },
		Height: func() int { return tty.Height(os.Stderr.Fd()) },
	}
}

// spansWithProgress is the set of span names whose time a SHOWN progress line already
// reported ("Doing X: done (N.Ns)"). The slow-span notice ("yolo: <span> took N.NNNs",
// slowSpanNoticeSink) withholds itself for an entry, so one piece of work is said
// once. THE RULE: a phase with a progress line that was shown is reported by that line; a
// phase whose line stayed silent (it ended inside its grace period) still gets the notice.
//
// An entry is never removed: the pool's keys run same-named spans side by side, and a launch
// is one process.
var spansWithProgress sync.Map

// forkSlotSpans are the spans the fork-build pool's one line ("Waiting for this launch's
// builds") reports: the slot, and the checks and builds its keys run side by side.
var forkSlotSpans = []string{"launch.fork_builds", "preparation.check", "preparation.build",
	"preparation.copy_install", "preparation.registration", "preparation.admitted_read"}

// imageSpans are the spans the image half's own lines (the nix build, the copier build, the
// copy lock wait, the layer copy) report.
var imageSpans = []string{"launch.auto_load_image", "image.load_lock", "image.nix_build", "image.copier_build",
	"image.copy_lock", "image.layer_copy"}

// ProgressCovering is cfg with a hook that records spans as reported the moment its line is
// first shown, which is before the span can end. Exported for the host notch's launch
// (internal/cli), whose phases share the slow-span notice's sink.
func ProgressCovering(cfg progress.Config, spans ...string) progress.Config {
	prev := cfg.OnShown
	cfg.OnShown = func() {
		if prev != nil {
			prev()
		}
		for _, s := range spans {
			spansWithProgress.Store(s, struct{}{})
		}
	}
	return cfg
}

// progressConfigCovering is the launch's rendering for a line that reports the time of spans.
func (o *Options) progressConfigCovering(spans ...string) progress.Config {
	return ProgressCovering(o.progressConfig(), spans...)
}

// phaseProgressConfig is progressConfigCovering for a phase that gets no line of its own
// elsewhere: shown from perf.SlowSpanThreshold on, so that every phase the slow-span notice
// would have named has a line instead, and the notice has nothing left to add.
func (o *Options) phaseProgressConfig(spans ...string) progress.Config {
	cfg := o.progressConfig()
	if cfg.Grace <= 0 && !cfg.Immediate {
		cfg.Grace = perf.SlowSpanThreshold
	}
	return ProgressCovering(cfg, spans...)
}

// spanHasProgress reports whether a shown progress line covered span.
func spanHasProgress(span string) bool {
	_, ok := spansWithProgress.Load(span)
	return ok
}

// coveredByBootLine is whether a span is one of the jail's boot steps, recorded on the host
// from the jail's perf block: the entrypoint says each step that ran a second or more itself
// (bootsteps.go, runSteps), on the terminal this launch holds.
func coveredByBootLine(span string) bool { return strings.HasPrefix(span, "container.boot.") }

// abandonLine is the result a step returns to end its line with no result line: the step failed and
// said why itself, and that message stays the last thing printed.
const abandonLine = "\x00abandon"

// withPhase runs step as the launch's phase span, under a progress line "<label>: done (N.Ns)"
// shown once the phase runs a second, with o.Stderr routed through the line as
// withStderrProgress does. step reports success.
func (o *Options) withPhase(span, label string, step func() bool) bool {
	return o.withPhaseSpan(span, label, func(*perf.Span) bool { return step() })
}

func (o *Options) withPhaseSpan(span, label string, step func(*perf.Span) bool) bool {
	sp := o.Perf.Span(span)
	defer sp.End()
	return o.withProgressLineCfg(o.phaseProgressConfig(span), label, func(line *progress.Line) (bool, string) {
		prev := o.phaseLine
		o.phaseLine = line
		defer func() { o.phaseLine = prev }()
		if step(sp) {
			return true, "done"
		}
		return false, abandonLine
	})
}

// withStderrProgress runs step under a progress line on the launch stream, with
// o.Stderr routed THROUGH the line for the step's duration: whatever the step
// prints there (nix's "Building …" summaries) then lands above the live line
// instead of across it. step reports success, which closes the line.
func (o *Options) withStderrProgress(label string, step func() bool) bool {
	return o.withProgressLine(label, func(*progress.Line) (bool, string) {
		if step() {
			return true, "done"
		}
		return false, "failed"
	})
}

func (o *Options) launchStderr() io.Writer {
	if o.progressStderr != nil {
		return o.progressStderr
	}
	return o.Stderr
}

// withProgressLine is withStderrProgress for a step that needs the line itself: to keep its
// detail current (Line.Set) and to print a line above it (Line.Println), as the podman
// readiness gate does (podmanready.go). step returns its success and the result the line
// closes with ("done after 3 attempts"). The line is nil only when o.Stderr is, and every
// method on a nil line is a no-op, so step may use it unconditionally.
func (o *Options) withProgressLine(label string, step func(line *progress.Line) (bool, string)) bool {
	return o.withProgressLineCfg(o.progressConfig(), label, step)
}

// withProgressLineCfg is withProgressLine under a rendering the caller chose.
func (o *Options) withProgressLineCfg(cfg progress.Config, label string, step func(line *progress.Line) (bool, string)) bool {
	line := cfg.Start(o.Stderr, label)
	if line == nil {
		ok, _ := step(nil)
		return ok
	}
	prev := o.Stderr
	prevProgressStderr := o.progressStderr
	if prevProgressStderr == nil {
		o.progressStderr = prev
	}
	o.Stderr = line
	ok, result := step(line)
	o.Stderr = prev
	o.progressStderr = prevProgressStderr
	if result == abandonLine {
		line.Abandon()
	} else {
		line.Done(result)
	}
	return ok
}

// tailOpener is how a step of the phase running now shows the latest lines of what it is doing
// under the phase's progress line (progress.Line.Tail, shared by every stream the phase opens): the
// opener a pack store's git runs and a staging copy are handed (packsrc.TailOpener). nil when no
// phase line is running (an attach's comparison staging, a test), which shows nothing.
func (o *Options) tailOpener() packsrc.TailOpener { return lineTailOpener(o.phaseLine) }

// lineTailOpener is line's tail as a packsrc.TailOpener; nil for a nil line.
func lineTailOpener(line *progress.Line) packsrc.TailOpener {
	if line == nil {
		return nil
	}
	return func(name string) io.WriteCloser { return line.Tail(name) }
}

type progressRow struct {
	id       string
	order    int
	seq      int
	label    string
	detail   string
	active   bool
	started  time.Time // when the step began, for its elapsed time
	lastBeat time.Time // when its last heartbeat line was written (off a terminal)
}

// progressCoordinator is a mutex-guarded single-writer coordinator for live
// status updates from concurrent startup DAG nodes. On TTYs (cfg.Live), active
// rows redraw in place in canonical order via TransientWriter; on non-TTY
// streams, concise start/done milestones emit as plain lines without ANSI
// escape sequences.
type progressCoordinator struct {
	mu          sync.Mutex
	w           io.Writer
	cfg         progress.Config
	rows        map[string]*progressRow
	nextSeq     int
	drawnRows   int
	panelActive bool
	// stop ends the timer goroutine that redraws live rows once a second and writes a
	// heartbeat for each active row off a terminal. Close closes it once.
	stop     chan struct{}
	stopped  chan struct{}
	stopOnce sync.Once
}

// now is the coordinator's clock: cfg.Now when a test injects one, else time.Now.
func (c *progressCoordinator) now() time.Time {
	if c.cfg.Now != nil {
		return c.cfg.Now()
	}
	return time.Now()
}

func (c *progressCoordinator) heartbeat() time.Duration {
	if c.cfg.Heartbeat > 0 {
		return c.cfg.Heartbeat
	}
	return progress.DefaultHeartbeat
}

func newProgressCoordinator(w io.Writer, cfg progress.Config) *progressCoordinator {
	c := &progressCoordinator{
		w:       w,
		cfg:     cfg,
		rows:    make(map[string]*progressRow),
		stop:    make(chan struct{}),
		stopped: make(chan struct{}),
	}
	if w == nil {
		close(c.stopped)
		return c
	}
	tick := cfg.Tick
	var ticker *time.Ticker
	if tick == nil {
		ticker = time.NewTicker(time.Second)
		tick = ticker.C
	}
	go func() {
		defer close(c.stopped)
		if ticker != nil {
			defer ticker.Stop()
		}
		for {
			select {
			case <-c.stop:
				return
			case <-tick:
				c.tick()
			}
		}
	}()
	return c
}

// tick redraws the live rows with their elapsed time, or writes a heartbeat line for each active
// row that has been quiet for the heartbeat interval off a terminal.
func (c *progressCoordinator) tick() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cfg.Live {
		if !c.panelActive {
			c.redrawLocked()
		}
		return
	}
	now := c.now()
	for _, r := range c.sortedActiveLocked() {
		if now.Sub(r.lastBeat) >= c.heartbeat() {
			r.lastBeat = now
			_, _ = fmt.Fprintf(c.w, "  %s… (%s)\n", r.label, progress.Elapsed(now.Sub(r.started)))
		}
	}
}

// sortedActiveLocked is the active rows in canonical order. Callers hold mu.
func (c *progressCoordinator) sortedActiveLocked() []*progressRow {
	active := make([]*progressRow, 0, len(c.rows))
	for _, r := range c.rows {
		if r.active {
			active = append(active, r)
		}
	}
	sort.Slice(active, func(i, j int) bool {
		if active[i].order != active[j].order {
			return active[i].order < active[j].order
		}
		return active[i].seq < active[j].seq
	})
	return active
}

// Start registers or activates a node's progress row in canonical order.
func (c *progressCoordinator) Start(id string, order int, label string) {
	if c == nil || c.w == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	row, ok := c.rows[id]
	if !ok {
		c.nextSeq++
		row = &progressRow{
			id:      id,
			order:   order,
			seq:     c.nextSeq,
			label:   label,
			active:  true,
			started: now,
		}
		c.rows[id] = row
	} else {
		row.order = order
		row.label = label
		row.active = true
		row.started = now
	}
	row.lastBeat = now
	if c.cfg.Live {
		if !c.panelActive {
			c.redrawLocked()
		}
		return
	}
	_, _ = fmt.Fprintf(c.w, "%s…\n", label)
}

// Update changes the transient detail text for an active node row.
func (c *progressCoordinator) Update(id string, detail string) {
	if c == nil || c.w == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	row, ok := c.rows[id]
	if !ok || !row.active {
		return
	}
	row.detail = detail
	if c.cfg.Live && !c.panelActive {
		c.redrawLocked()
	}
}

// Done marks a node row finished and emits its persistent result line.
func (c *progressCoordinator) Done(id string, result string) {
	if c == nil || c.w == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	row, ok := c.rows[id]
	if !ok {
		return
	}
	row.active = false
	if c.cfg.Live && !c.panelActive {
		c.clearLocked()
	}
	if result != abandonLine {
		if result == "" {
			result = "done"
		}
		_, _ = fmt.Fprintf(c.w, "%s: %s (%s)\n", row.label, result, progress.Elapsed(c.now().Sub(row.started)))
	}
	if c.cfg.Live && !c.panelActive {
		c.redrawLocked()
	}
}

// Fail marks a node row failed and optionally emits a persistent failure line.
func (c *progressCoordinator) Fail(id string, reason string) {
	if c == nil || c.w == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	row, ok := c.rows[id]
	if !ok {
		return
	}
	row.active = false
	if c.cfg.Live && !c.panelActive {
		c.clearLocked()
	}
	if reason != abandonLine {
		elapsed := progress.Elapsed(c.now().Sub(row.started))
		if reason == "" {
			_, _ = fmt.Fprintf(c.w, "%s: failed (%s)\n", row.label, elapsed)
		} else {
			_, _ = fmt.Fprintf(c.w, "%s: failed (%s, %s)\n", row.label, reason, elapsed)
		}
	}
	if c.cfg.Live && !c.panelActive {
		c.redrawLocked()
	}
}

// WritePersistent writes persistent output through the coordinator's mutex,
// clearing any live transient rows first and redrawing remaining active rows.
func (c *progressCoordinator) WritePersistent(p []byte) (int, error) {
	if c == nil || c.w == nil {
		return len(p), nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cfg.Live && !c.panelActive {
		c.clearLocked()
	}
	n, err := c.w.Write(p)
	if c.cfg.Live && !c.panelActive {
		c.redrawLocked()
	}
	return n, err
}

// Writer returns an io.Writer synchronized by the coordinator.
func (c *progressCoordinator) Writer() io.Writer {
	return coordinatorWriter{c: c}
}

type coordinatorWriter struct {
	c *progressCoordinator
}

func (w coordinatorWriter) Write(p []byte) (int, error) {
	return w.c.WritePersistent(p)
}

// SetPanelActive pauses or resumes the coordinator's live multi-line redraws
// while a progress.Panel owns the terminal viewport.
func (c *progressCoordinator) SetPanelActive(active bool) {
	if c == nil || c.w == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.panelActive == active {
		return
	}
	c.panelActive = active
	if !c.cfg.Live {
		return
	}
	if active {
		c.clearLocked()
	} else {
		c.redrawLocked()
	}
}

// Close clears any remaining transient rows from a live terminal.
func (c *progressCoordinator) Close() {
	if c == nil || c.w == nil {
		return
	}
	c.stopOnce.Do(func() { close(c.stop) })
	<-c.stopped
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cfg.Live {
		c.clearLocked()
	}
}

func (c *progressCoordinator) clearLocked() {
	if !c.cfg.Live || c.drawnRows == 0 || c.w == nil {
		return
	}
	var b strings.Builder
	b.WriteString("\r\x1b[K")
	for i := 1; i < c.drawnRows; i++ {
		b.WriteString("\x1b[1A\r\x1b[K")
	}
	c.writeTransientLocked(b.String())
	c.drawnRows = 0
}

func (c *progressCoordinator) redrawLocked() {
	if !c.cfg.Live || c.w == nil {
		return
	}
	c.clearLocked()
	active := c.sortedActiveLocked()
	if len(active) == 0 {
		return
	}
	now := c.now()
	maxWidth := 0
	if c.cfg.Width != nil {
		maxWidth = c.cfg.Width()
	}
	var b strings.Builder
	for i, r := range active {
		if i > 0 {
			b.WriteByte('\n')
		}
		line := r.label + "…"
		if r.detail != "" {
			line = r.label + "… " + r.detail
		}
		line += " (" + progress.Elapsed(now.Sub(r.started)) + ")"
		if maxWidth > 0 {
			if runes := []rune(line); len(runes) > maxWidth {
				if maxWidth > 1 {
					line = string(runes[:maxWidth-1]) + "…"
				} else {
					line = string(runes[:maxWidth])
				}
			}
		}
		b.WriteString(line)
	}
	c.writeTransientLocked(b.String())
	c.drawnRows = len(active)
}

func (c *progressCoordinator) writeTransientLocked(s string) {
	if tw, ok := c.w.(progress.TransientWriter); ok {
		_, _ = tw.WriteTransient([]byte(s))
		return
	}
	_, _ = io.WriteString(c.w, s)
}
