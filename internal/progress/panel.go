package progress

import (
	"bytes"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/richtext"
)

// DefaultMaxTailPerBuild is the maximum number of rolling tail lines rendered
// beneath each active build in a Panel when Config.TailLines is 0.
const DefaultMaxTailPerBuild = 6

const (
	panelHeightMargin  = 2
	defaultPanelHeight = 24
)

// quietOutputThreshold is how long an active build may print nothing before its header shows how
// long it has been quiet.
const quietOutputThreshold = 15 * time.Second

// PanelItemState is the lifecycle state of one item in a Panel.
type PanelItemState int

const (
	StateWaiting PanelItemState = iota
	StateChecking
	StateActive
	StateBuilt
	StateReused
	StateFailed
	StateCancelled
)

// budgetTailLines computes how many tail rows each active build may display
// within termHeight (minus panelHeightMargin) and whether 1 blank line may be
// inserted between adjacent active sections without reducing perActive.
func budgetTailLines(termHeight, totalItems, activeCount, maxPerBuild int) (perActive int, spacer bool) {
	if termHeight <= 0 {
		termHeight = defaultPanelHeight
	}
	maxRows := max(1, termHeight-panelHeightMargin)
	fixed := 1 + totalItems
	avail := maxRows - fixed
	if activeCount <= 0 || avail <= 0 || maxPerBuild <= 0 {
		return 0, false
	}
	perActive = min(maxPerBuild, avail/activeCount)
	if perActive <= 0 {
		return 0, false
	}
	rem := avail - perActive*activeCount
	spacer = activeCount > 1 && rem >= activeCount-1
	return perActive, spacer
}

type tailEntry struct {
	text string
	warn bool
}

// Panel renders fixed-order per-build sections with height-budgeted rolling
// tails on a TTY, or concise periodic heartbeats on a non-TTY stream. A nil
// *Panel is valid and every method on it is a no-op.
type Panel struct {
	mu           sync.Mutex
	w            io.Writer
	cfg          Config
	start        time.Time
	lastBeat     time.Time
	lastTailDraw time.Time
	shown        bool
	drawn        bool
	finished     bool
	cancelling   bool
	hint         string
	midline      bool
	echoFD       int
	hasEchoFD    bool
	rows         int
	lastFrame    string
	pending      []byte
	items        []*PanelItem
	stop         chan struct{}
	stopped      chan struct{}
}

// PanelItem is one build's fixed-order section inside a Panel. A nil
// *PanelItem is valid and every method on it is a no-op.
type PanelItem struct {
	panel     *Panel
	name      string
	reason    string
	state     PanelItemState
	stage     string
	note      string
	status    string
	result    string
	workStart time.Time
	endTime   time.Time
	// lastOutput is when the item last printed a tail line, or when it became active.
	lastOutput time.Time
	lines      []tailEntry
}

// StartPanel begins a multi-section progress panel writing to w.
func (c Config) StartPanel(w io.Writer) *Panel {
	if w == nil {
		return nil
	}
	if c.Now == nil {
		c.Now = time.Now
	}
	if c.Grace <= 0 {
		c.Grace = DefaultGrace
	}
	if c.Heartbeat <= 0 {
		c.Heartbeat = DefaultHeartbeat
	}
	p := &Panel{
		w:       w,
		cfg:     c,
		start:   c.Now(),
		stop:    make(chan struct{}),
		stopped: make(chan struct{}),
	}
	tick := c.Tick
	var ticker *time.Ticker
	if tick == nil {
		ticker = time.NewTicker(redrawEvery)
		tick = ticker.C
	}
	if c.Immediate {
		p.mu.Lock()
		p.showLocked()
		p.mu.Unlock()
	}
	go func() {
		defer close(p.stopped)
		if ticker != nil {
			defer ticker.Stop()
		}
		for {
			select {
			case <-p.stop:
				return
			case <-tick:
				p.Tick()
			}
		}
	}()
	return p
}

// AddItem appends a build section in declaration order (starting in StateWaiting).
func (p *Panel) AddItem(name, reason string) *PanelItem {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	it := &PanelItem{
		panel:  p,
		name:   name,
		reason: reason,
		state:  StateWaiting,
	}
	p.items = append(p.items, it)
	if p.shown && p.cfg.Live && !p.finished {
		p.drawLocked()
	}
	return it
}

// SetCancelling switches the panel header into or out of cancellation mode.
func (p *Panel) SetCancelling(cancelling bool) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.finished || p.cancelling == cancelling {
		return
	}
	p.cancelling = cancelling
	if p.shown && p.cfg.Live {
		p.drawLocked()
	}
}

// Shown reports whether the panel has become visible (after Grace or Immediate).
func (p *Panel) Shown() bool {
	if p == nil {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.shown
}

// Println writes one persistent line above the live panel without tearing it.
func (p *Panel) Println(s string) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.eraseLocked()
	fmt.Fprintln(p.w, s)
	if p.shown && p.cfg.Live && !p.finished {
		p.drawLocked()
	}
}

// Write makes Panel an io.Writer for persistent lines written above the live
// panel without tearing it.
func (p *Panel) Write(b []byte) (int, error) {
	if p == nil {
		return len(b), nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.pending = append(p.pending, b...)
	wrote := false
	for {
		i := bytes.IndexByte(p.pending, '\n')
		if i < 0 {
			break
		}
		if !wrote {
			p.eraseLocked()
			wrote = true
		}
		_, _ = p.w.Write(p.pending[:i+1])
		p.pending = p.pending[i+1:]
	}
	if wrote && p.shown && p.cfg.Live && !p.finished {
		p.drawLocked()
	}
	return len(b), nil
}

// Tick advances the panel clock: shows after Grace, redraws live panels, or
// emits non-TTY heartbeats every Heartbeat.
func (p *Panel) Tick() {
	if p == nil {
		return
	}
	if p.cfg.Hint != nil {
		p.SetHint(p.cfg.Hint(p.cfg.Now().Sub(p.start)))
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.finished {
		return
	}
	now := p.cfg.Now()
	if !p.shown {
		if now.Sub(p.start) < p.cfg.Grace {
			return
		}
		p.showLocked()
		return
	}
	if p.cfg.Live {
		p.drawLocked()
		return
	}
	if now.Sub(p.lastBeat) >= p.cfg.Heartbeat {
		p.lastBeat = now
		fmt.Fprintln(p.w, p.heartbeatLineLocked(now))
	}
}

// SetHint sets the panel-level hint, a short note on why the builds are slow that the live panel
// shows on its header and the non-TTY heartbeat appends. An empty hint shows nothing.
func (p *Panel) SetHint(hint string) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.hint = hint
	p.mu.Unlock()
}

// Done stops the panel ticker, flushes any pending partial line, and erases
// the transient live region.
func (p *Panel) Done() { p.finish() }

// Abandon stops the panel ticker and erases the transient live region.
func (p *Panel) Abandon() { p.finish() }

func (p *Panel) finish() {
	if p == nil {
		return
	}
	p.mu.Lock()
	if p.finished {
		p.mu.Unlock()
		return
	}
	p.finished = true
	close(p.stop)
	if len(p.pending) > 0 {
		p.eraseLocked()
		_, _ = p.w.Write(append(p.pending, '\n'))
		p.pending = nil
	}
	if p.shown {
		p.eraseLocked()
	}
	unregisterLive(p)
	p.mu.Unlock()
	<-p.stopped
}

// SummaryLine returns the compact final summary line for the panel's items.
func (p *Panel) SummaryLine() string {
	if p == nil {
		return ""
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	var built, reused, failed, cancelled int
	for _, it := range p.items {
		switch it.state {
		case StateBuilt:
			built++
		case StateReused:
			reused++
		case StateFailed:
			failed++
		case StateCancelled:
			cancelled++
		}
	}
	var parts []string
	if built > 0 || (failed == 0 && cancelled == 0 && reused == 0) {
		parts = append(parts, fmt.Sprintf("%d built", built))
	}
	if reused > 0 {
		parts = append(parts, fmt.Sprintf("%d reused", reused))
	}
	if failed > 0 {
		parts = append(parts, fmt.Sprintf("%d failed", failed))
	}
	if cancelled > 0 {
		parts = append(parts, fmt.Sprintf("%d cancelled", cancelled))
	}
	elapsed := formatElapsed(p.cfg.Now().Sub(p.start), true)
	markup := fmt.Sprintf("[bold]Builds:[/bold] %s  [dim](%s)[/dim]", strings.Join(parts, ", "), elapsed)
	return richtext.Render(markup, !p.cfg.Plain)
}

// HeartbeatLine returns the compact single-line non-TTY heartbeat at now.
func (p *Panel) HeartbeatLine(now time.Time) string {
	if p == nil {
		return ""
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.heartbeatLineLocked(now)
}

func (p *Panel) heartbeatLineLocked(now time.Time) string {
	doneCount := 0
	var active []string
	for _, it := range p.items {
		if it.isDone() {
			doneCount++
			continue
		}
		switch it.state {
		case StateChecking:
			active = append(active, it.name+" (checking)")
		case StateActive:
			stage := it.stage
			if stage == "" {
				stage = "building"
			}
			active = append(active, fmt.Sprintf("%s (%s)", it.name, stage))
		}
	}
	elapsed := formatElapsed(now.Sub(p.start), false)
	hint := ""
	if p.hint != "" {
		hint = " — " + p.hint
	}
	if len(active) == 0 {
		return fmt.Sprintf("  Builds: %d/%d done (%s)%s", doneCount, len(p.items), elapsed, hint)
	}
	return fmt.Sprintf("  Builds: %d/%d done — %s (%s)%s", doneCount, len(p.items), strings.Join(active, ", "), elapsed, hint)
}

func (p *Panel) showLocked() {
	p.shown = true
	if p.cfg.Live {
		registerLive(p)
	}
	if p.cfg.OnShown != nil {
		p.cfg.OnShown()
	}
	now := p.cfg.Now()
	p.lastBeat = now
	if p.cfg.Live {
		p.drawLocked()
		return
	}
	fmt.Fprintln(p.w, p.heartbeatLineLocked(now))
}

func (p *Panel) drawLocked() {
	if p.midline {
		return
	}
	now := p.cfg.Now()
	rows := p.renderRows(now)
	f := strings.Join(rows, "\n")
	if p.drawn && f == p.lastFrame {
		return
	}
	old := p.rows
	wasDrawn := p.drawn
	p.lastFrame = f
	p.drawn = true
	drawLiveFrame(p.w, wasDrawn, old, rows)
	p.rows = len(rows)
}

func (p *Panel) redrawTailLocked() {
	if !p.shown || !p.cfg.Live || p.finished {
		return
	}
	now := p.cfg.Now()
	if !p.lastTailDraw.IsZero() && now.Sub(p.lastTailDraw) < tailRedrawEvery {
		return
	}
	p.lastTailDraw = now
	p.drawLocked()
}

func (p *Panel) eraseLocked() {
	if !p.drawn {
		return
	}
	rows := p.rows
	p.drawn = false
	p.lastFrame = ""
	p.rows = 0
	eraseLiveFrame(p.w, rows)
}

func (p *Panel) ttyWriter() io.Writer    { return p.w }
func (p *Panel) echoSlot() (*int, *bool) { return &p.echoFD, &p.hasEchoFD }
func (p *Panel) guardLock()              { p.mu.Lock() }
func (p *Panel) guardUnlock()            { p.mu.Unlock() }
func (p *Panel) guardClear() {
	if !p.finished {
		p.eraseLocked()
	}
}
func (p *Panel) guardRedraw(endsLine bool) {
	p.midline = !endsLine
	if endsLine && !p.finished && p.shown && p.cfg.Live {
		p.drawLocked()
	}
}

func (p *Panel) width() int {
	if p.cfg.Width != nil {
		if w := p.cfg.Width(); w > 0 {
			return w
		}
	}
	return 100
}

func (p *Panel) height() int {
	if p.cfg.Height != nil {
		if h := p.cfg.Height(); h > 0 {
			return h
		}
	}
	return defaultPanelHeight
}

func (p *Panel) maxTailPerBuild() int {
	if p.cfg.TailLines < 0 {
		return 0
	}
	if p.cfg.TailLines > 0 {
		return p.cfg.TailLines
	}
	return DefaultMaxTailPerBuild
}

func (p *Panel) renderRows(now time.Time) []string {
	w := p.width() - 1
	doneCount := 0
	activeCount := 0
	waitingCount := 0
	for _, it := range p.items {
		if it.isDone() {
			doneCount++
		} else if it.state == StateActive {
			activeCount++
		} else if it.state == StateWaiting {
			waitingCount++
		}
	}
	elapsed := formatElapsed(now.Sub(p.start), false)
	waitingPart := ""
	if waitingCount > 0 {
		waitingPart = fmt.Sprintf(", [yellow]%d waiting[/yellow]", waitingCount)
	}
	var headerMarkup string
	if p.cancelling {
		headerMarkup = fmt.Sprintf("[yellow]Builds[/yellow]  Cancelling in-flight builds…  %d/%d done%s  [dim](%s)[/dim]",
			doneCount, len(p.items), waitingPart, elapsed)
	} else {
		headerMarkup = fmt.Sprintf("[bold]Builds[/bold]  %d/%d done%s  [dim](%s)[/dim]",
			doneCount, len(p.items), waitingPart, elapsed)
	}
	if p.hint != "" {
		headerMarkup += "  [yellow]" + richtext.Escape(p.hint) + "[/yellow]"
	}
	header := truncateANSI(richtext.Render(headerMarkup, !p.cfg.Plain), w)

	termHeight := p.height()
	maxRows := max(1, termHeight-panelHeightMargin)
	if 1+len(p.items) > maxRows {
		rows := []string{header}
		if maxRows == 1 {
			return rows
		}
		itemBudget := maxRows - 2
		selected := make([]bool, len(p.items))
		picked := 0
		for i, it := range p.items {
			if picked >= itemBudget {
				break
			}
			if it.state == StateActive {
				selected[i] = true
				picked++
			}
		}
		for i := range p.items {
			if picked >= itemBudget {
				break
			}
			if !selected[i] {
				selected[i] = true
				picked++
			}
		}
		for i, it := range p.items {
			if !selected[i] {
				continue
			}
			rows = append(rows, truncateANSI(richtext.Render(it.headerMarkup(now), !p.cfg.Plain), w))
		}
		moreMarkup := fmt.Sprintf("  [dim]… and %d more[/dim]", len(p.items)-picked)
		rows = append(rows, truncateANSI(richtext.Render(moreMarkup, !p.cfg.Plain), w))
		return rows
	}

	perActive, spacer := budgetTailLines(termHeight, len(p.items), activeCount, p.maxTailPerBuild())
	rows := []string{header}
	seenActive := false
	for _, it := range p.items {
		if spacer && it.state == StateActive {
			if seenActive {
				rows = append(rows, "")
			}
			seenActive = true
		}
		rows = append(rows, truncateANSI(richtext.Render(it.headerMarkup(now), !p.cfg.Plain), w))
		if it.state != StateActive || perActive <= 0 {
			continue
		}
		// A status is shown before any output, and after output only when it is a phase
		// other than the stage the header already names: a transition must not be hidden.
		statusShown := it.status != "" && (len(it.lines) == 0 || it.status != it.stage)
		lineBudget := perActive
		if statusShown {
			m := fmt.Sprintf("    [dim]%s[/dim]", richtext.Escape(it.status))
			rows = append(rows, truncateANSI(richtext.Render(m, !p.cfg.Plain), w))
			lineBudget--
		}
		ls := it.lines
		if len(ls) > lineBudget {
			ls = ls[len(ls)-lineBudget:]
		}
		for _, e := range ls {
			tag := "dim"
			if e.warn {
				tag = "yellow"
			}
			m := fmt.Sprintf("    [%s]%s[/%s]", tag, richtext.Escape(e.text), tag)
			rows = append(rows, truncateANSI(richtext.Render(m, !p.cfg.Plain), w))
		}
	}
	return rows
}

// SetState updates the item's lifecycle state and stage label.
func (it *PanelItem) SetState(state PanelItemState, stage string) {
	if it == nil {
		return
	}
	p := it.panel
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.finished {
		return
	}
	if it.workStart.IsZero() && (state == StateChecking || state == StateActive) {
		it.workStart = p.cfg.Now()
	}
	if state == StateActive && it.state != StateActive {
		it.lastOutput = p.cfg.Now()
	}
	it.state = state
	it.stage = stage
	if p.shown && p.cfg.Live {
		p.drawLocked()
	}
}

// SetReason updates the item's short reason.
func (it *PanelItem) SetReason(reason string) {
	if it == nil {
		return
	}
	p := it.panel
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.finished {
		return
	}
	it.reason = reason
	if p.shown && p.cfg.Live {
		p.drawLocked()
	}
}

// SetNote updates the item's lock/wait note.
func (it *PanelItem) SetNote(note string) {
	if it == nil {
		return
	}
	p := it.panel
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.finished {
		return
	}
	if it.note == note {
		return
	}
	it.note = note
	if p.shown && p.cfg.Live {
		p.drawLocked()
	}
}

// SetStatus sets or clears the single subdued pre-boot status line shown when
// the item has no tail lines.
func (it *PanelItem) SetStatus(status string) {
	if it == nil {
		return
	}
	p := it.panel
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.finished || it.status == status {
		return
	}
	it.status = status
	if p.shown && p.cfg.Live {
		p.redrawTailLocked()
	}
}

// AppendTail appends a cleaned line to the item's rolling tail buffer.
func (it *PanelItem) AppendTail(line string, warn bool) {
	if it == nil {
		return
	}
	text := cleanTailText(line)
	if text == "" {
		return
	}
	p := it.panel
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.finished || !p.cfg.Live || p.cfg.TailLines < 0 {
		return
	}
	keep := p.maxTailPerBuild()
	if keep <= 0 {
		return
	}
	it.lastOutput = p.cfg.Now()
	it.lines = append(it.lines, tailEntry{text: text, warn: warn})
	if len(it.lines) > keep {
		it.lines = it.lines[len(it.lines)-keep:]
	}
	p.redrawTailLocked()
}

// ClearTail clears the item's rolling tail lines and pre-boot status.
func (it *PanelItem) ClearTail() {
	if it == nil {
		return
	}
	p := it.panel
	p.mu.Lock()
	defer p.mu.Unlock()
	it.lines = nil
	it.status = ""
	if p.shown && p.cfg.Live && !p.finished {
		p.drawLocked()
	}
}

// Complete collapses the item immediately to a single terminal summary row.
func (it *PanelItem) Complete(state PanelItemState, result string) {
	if it == nil {
		return
	}
	p := it.panel
	p.mu.Lock()
	defer p.mu.Unlock()
	it.state = state
	it.result = result
	it.note = ""
	it.status = ""
	it.lines = nil
	it.endTime = p.cfg.Now()
	if p.shown && p.cfg.Live && !p.finished {
		p.drawLocked()
	}
}

// SummaryLine renders the item's single-line completion summary.
func (it *PanelItem) SummaryLine() string {
	if it == nil {
		return ""
	}
	p := it.panel
	p.mu.Lock()
	defer p.mu.Unlock()
	return richtext.Render(it.headerMarkup(p.cfg.Now()), !p.cfg.Plain)
}

func (it *PanelItem) isDone() bool {
	return it.state >= StateBuilt
}

func (it *PanelItem) headerMarkup(now time.Time) string {
	name := richtext.Escape(it.name)
	switch it.state {
	case StateWaiting:
		notePart := ""
		if it.note != "" {
			notePart = fmt.Sprintf(" (%s)", richtext.Escape(it.note))
		}
		return fmt.Sprintf("  [yellow]◌[/yellow] [bold]%s[/bold]  [yellow]waiting[/yellow][dim]%s[/dim]", name, notePart)
	case StateChecking:
		elapsed := formatElapsed(now.Sub(it.workStart), false)
		notePart := ""
		if it.note != "" {
			notePart = fmt.Sprintf(" (%s)", richtext.Escape(it.note))
		}
		return fmt.Sprintf("  [cyan]◐[/cyan] [bold]%s[/bold]  [cyan]checking[/cyan][dim]  (%s)%s[/dim]", name, elapsed, notePart)
	case StateActive:
		elapsed := formatElapsed(now.Sub(it.workStart), false)
		stage := it.stage
		if stage == "" {
			stage = "building"
		}
		reasonPart := ""
		if it.reason != "" {
			reasonPart = fmt.Sprintf("  [dim]%s[/dim]", richtext.Escape(it.reason))
		}
		notePart := ""
		if it.note != "" {
			notePart = fmt.Sprintf(" (%s)", richtext.Escape(it.note))
		}
		quietPart := ""
		if !it.lastOutput.IsZero() {
			if quiet := now.Sub(it.lastOutput); quiet >= quietOutputThreshold {
				quietPart = ", quiet " + formatElapsed(quiet, false)
			}
		}
		return fmt.Sprintf("  [cyan]●[/cyan] [bold]%s[/bold]%s  [cyan]%s[/cyan]  [dim](%s%s)%s[/dim]",
			name, reasonPart, richtext.Escape(stage), elapsed, quietPart, notePart)
	case StateBuilt:
		res := it.result
		if res == "" {
			res = "built"
		}
		reasonPart := ""
		if it.reason != "" {
			reasonPart = fmt.Sprintf(" (%s)", richtext.Escape(it.reason))
		}
		elapsedPart := ""
		if !it.workStart.IsZero() {
			elapsedPart = fmt.Sprintf("  (%s)", formatElapsed(it.endTime.Sub(it.workStart), true))
		}
		return fmt.Sprintf("  [green]✓[/green] [bold]%s[/bold]  [green]%s[/green][dim]%s%s[/dim]",
			name, richtext.Escape(res), reasonPart, elapsedPart)
	case StateReused:
		res := it.result
		if res == "" {
			res = "reused"
		}
		elapsedPart := ""
		if !it.workStart.IsZero() && it.endTime.Sub(it.workStart) >= time.Second {
			elapsedPart = fmt.Sprintf("  (%s)", formatElapsed(it.endTime.Sub(it.workStart), true))
		}
		return fmt.Sprintf("  [green]✓[/green] [bold]%s[/bold]  [dim]%s%s[/dim]", name, richtext.Escape(res), elapsedPart)
	case StateFailed:
		res := it.result
		if res == "" {
			res = "failed"
		}
		elapsedPart := ""
		if !it.workStart.IsZero() {
			elapsedPart = fmt.Sprintf("  (%s)", formatElapsed(it.endTime.Sub(it.workStart), true))
		}
		return fmt.Sprintf("  [red]✗[/red] [bold]%s[/bold]  [red]%s[/red][dim]%s[/dim]",
			name, richtext.Escape(res), elapsedPart)
	case StateCancelled:
		res := it.result
		if res == "" {
			res = "cancelled"
		}
		elapsedPart := ""
		if !it.workStart.IsZero() {
			elapsedPart = fmt.Sprintf("  (%s)", formatElapsed(it.endTime.Sub(it.workStart), true))
		}
		return fmt.Sprintf("  [yellow]![/yellow] [bold]%s[/bold]  [yellow]%s[/yellow][dim]%s[/dim]",
			name, richtext.Escape(res), elapsedPart)
	default:
		return fmt.Sprintf("  [bold]%s[/bold]", name)
	}
}
