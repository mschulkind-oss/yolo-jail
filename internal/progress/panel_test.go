package progress

import (
	"bytes"
	"io"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestBudgetTailLines(t *testing.T) {
	cases := []struct {
		name        string
		termHeight  int
		totalItems  int
		activeCount int
		maxPerBuild int
		wantPer     int
		wantSpacer  bool
	}{
		{
			name:        "tall terminal 4 active gets max 6 with spacer",
			termHeight:  40,
			totalItems:  4,
			activeCount: 4,
			maxPerBuild: DefaultMaxTailPerBuild,
			wantPer:     6,
			wantSpacer:  true,
		},
		{
			name:        "default 24-row terminal 4 active gets 4 without spacer",
			termHeight:  24,
			totalItems:  4,
			activeCount: 4,
			maxPerBuild: DefaultMaxTailPerBuild,
			wantPer:     4,
			wantSpacer:  false,
		},
		{
			name:        "24-row terminal after 2 complete expands to 6 with spacer",
			termHeight:  24,
			totalItems:  4,
			activeCount: 2,
			maxPerBuild: DefaultMaxTailPerBuild,
			wantPer:     6,
			wantSpacer:  true,
		},
		{
			name:        "short 10-row terminal 4 active gets 0",
			termHeight:  10,
			totalItems:  4,
			activeCount: 4,
			maxPerBuild: DefaultMaxTailPerBuild,
			wantPer:     0,
			wantSpacer:  false,
		},
		{
			name:        "tiny 5-row terminal 6 items gets 0",
			termHeight:  5,
			totalItems:  6,
			activeCount: 4,
			maxPerBuild: DefaultMaxTailPerBuild,
			wantPer:     0,
			wantSpacer:  false,
		},
		{
			name:        "zero active builds gets 0",
			termHeight:  24,
			totalItems:  4,
			activeCount: 0,
			maxPerBuild: DefaultMaxTailPerBuild,
			wantPer:     0,
			wantSpacer:  false,
		},
		{
			name:        "zero termHeight defaults to 24",
			termHeight:  0,
			totalItems:  2,
			activeCount: 2,
			maxPerBuild: DefaultMaxTailPerBuild,
			wantPer:     6,
			wantSpacer:  true,
		},
		{
			name:        "disabled tails maxPerBuild 0",
			termHeight:  40,
			totalItems:  2,
			activeCount: 2,
			maxPerBuild: 0,
			wantPer:     0,
			wantSpacer:  false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotPer, gotSpacer := budgetTailLines(tc.termHeight, tc.totalItems, tc.activeCount, tc.maxPerBuild)
			if gotPer != tc.wantPer || gotSpacer != tc.wantSpacer {
				t.Errorf("budgetTailLines(%d, %d, %d, %d) = (%d, %v), want (%d, %v)",
					tc.termHeight, tc.totalItems, tc.activeCount, tc.maxPerBuild,
					gotPer, gotSpacer, tc.wantPer, tc.wantSpacer)
			}
		})
	}
}

func TestTruncateANSI(t *testing.T) {
	colored := "  \x1b[36m●\x1b[0m \x1b[1mpi-fork/pi\x1b[0m  \x1b[2mpatch changed\x1b[0m"
	plain := "  ● pi-fork/pi  patch changed"

	// Fits without truncation.
	if got := truncateANSI(colored, 40); got != colored {
		t.Errorf("truncateANSI(fits) = %q, want unchanged", got)
	}

	// Truncated inside styled span: resets SGR and matches plain stripped bytes.
	gotC := truncateANSI(colored, 10)
	gotP := truncateANSI(plain, 10)
	if !strings.HasSuffix(gotC, "\x1b[0m") {
		t.Errorf("truncateANSI(colored, 10) = %q, want trailing SGR reset", gotC)
	}
	if stripped := tailANSI.ReplaceAllString(gotC, ""); stripped != gotP {
		t.Errorf("stripped %q != plain %q", stripped, gotP)
	}
	if visibleWidth(gotC) != 10 {
		t.Errorf("visibleWidth(%q) = %d, want 10", gotC, visibleWidth(gotC))
	}
}

type splitTee struct {
	persistent bytes.Buffer
	transient  bytes.Buffer
}

func (s *splitTee) Write(p []byte) (int, error) {
	return s.persistent.Write(p)
}

func (s *splitTee) WriteTransient(p []byte) (int, error) {
	return s.transient.Write(p)
}

func TestPanelFixedOrderCollapseAndDynamicExpansion(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	tick := make(chan time.Time)
	tee := &splitTee{}

	p := (Config{
		Live:      true,
		Plain:     true,
		Immediate: true,
		Width:     func() int { return 80 },
		Height:    func() int { return 24 },
		Now:       func() time.Time { return now },
		Tick:      tick,
	}).StartPanel(tee)

	a := p.AddItem("pi-fork/pi", "patch changed")
	b := p.AddItem("goldfish", "tree changed")
	c := p.AddItem("pi-subagents", "recipe changed")
	d := p.AddItem("pi-web-access", "reused")
	d.Complete(StateReused, "reused")

	a.SetState(StateActive, "building")
	b.SetState(StateActive, "building")
	c.SetState(StateChecking, "checking")
	c.SetNote("waiting for lock")

	for i := 1; i <= 6; i++ {
		a.AppendTail(strings.Repeat("a", 3)+string(rune('0'+i)), false)
		b.AppendTail("b"+string(rune('0'+i)), false)
	}
	now = now.Add(time.Second)
	p.Tick()

	frame1 := tee.transient.String()
	// Fixed declaration order: a, b, c, d.
	idxA := strings.Index(frame1, "pi-fork/pi")
	idxB := strings.Index(frame1, "goldfish")
	idxC := strings.Index(frame1, "pi-subagents")
	idxD := strings.Index(frame1, "pi-web-access")
	if !(idxA >= 0 && idxA < idxB && idxB < idxC && idxC < idxD) {
		t.Fatalf("items not in declaration order:\n%s", frame1)
	}
	if !strings.Contains(frame1, "waiting for lock") {
		t.Errorf("missing checking note in frame:\n%s", frame1)
	}
	if !strings.Contains(frame1, "    aaa6") || !strings.Contains(frame1, "    b6") {
		t.Errorf("missing unprefixed 4-space tail lines:\n%s", frame1)
	}

	// Complete b: remaining active build a should expand to show all 6 buffered lines.
	tee.transient.Reset()
	b.Complete(StateBuilt, "built")
	now = now.Add(time.Second)
	p.Tick()

	frame2 := tee.transient.String()
	if !strings.Contains(frame2, "✓ goldfish  built (tree changed)") {
		t.Errorf("missing collapsed built line for b:\n%s", frame2)
	}
	// With 1 active build, perActive == 6, so aaa1..aaa6 should all be visible.
	for i := 1; i <= 6; i++ {
		want := "    aaa" + string(rune('0'+i))
		if !strings.Contains(frame2, want) {
			t.Errorf("expected expanded tail line %q after sibling collapsed:\n%s", want, frame2)
		}
	}

	// Persistent half of TransientWriter must have zero redraw bytes.
	if tee.persistent.Len() != 0 {
		t.Errorf("persistent log received %q during live redraws, want empty", tee.persistent.String())
	}

	// Println writes persistently without tearing, and Done erases live region.
	p.Println("build pi-fork/pi: building")
	if !strings.Contains(tee.persistent.String(), "build pi-fork/pi: building\n") {
		t.Errorf("persistent log missing Println output: %q", tee.persistent.String())
	}
	p.Done()
	if strings.Contains(tee.persistent.String(), "\x1b[") {
		t.Errorf("persistent log contains ANSI escapes: %q", tee.persistent.String())
	}
}

func TestPanelPlainVsColorStrippedParity(t *testing.T) {
	runFrame := func(plain bool) string {
		now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
		tick := make(chan time.Time)
		tee := &splitTee{}
		p := (Config{
			Live:      true,
			Plain:     plain,
			Immediate: true,
			Width:     func() int { return 42 }, // triggers truncation on long lines
			Height:    func() int { return 24 },
			Now:       func() time.Time { return now },
			Tick:      tick,
		}).StartPanel(tee)
		a := p.AddItem("pi-fork/pi", "patch + recipe changed")
		a.SetState(StateActive, "booting build jail")
		a.SetStatus("starting sealed build container…")
		a.AppendTail("warning: something exceeded budget and needs attention", true)
		b := p.AddItem("goldfish", "tree changed")
		b.Complete(StateFailed, "failed")
		c := p.AddItem("codex", "first build")
		c.Complete(StateCancelled, "cancelled")
		p.SetCancelling(true)
		now = now.Add(2 * time.Second)
		p.Tick()
		out := tee.transient.String()
		p.Done()
		return out
	}

	plainOut := runFrame(true)
	colorOut := runFrame(false)
	if colorOut == plainOut {
		t.Fatal("expected colored output to contain ANSI SGR escapes")
	}
	sgrRe := regexp.MustCompile(`\x1b\[[0-9;]*m`)
	stripped := sgrRe.ReplaceAllString(colorOut, "")
	if stripped != plainOut {
		t.Errorf("stripped colored frame != plain frame:\n--- stripped ---\n%q\n--- plain ---\n%q", stripped, plainOut)
	}
}

func TestPanelTinyTerminalOverflowGuard(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	tick := make(chan time.Time)
	tee := &splitTee{}
	// maxRows = 5 - 2 = 3 -> header + 1 item + "… and 3 more"
	p := (Config{
		Live:      true,
		Plain:     true,
		Immediate: true,
		Width:     func() int { return 80 },
		Height:    func() int { return 5 },
		Now:       func() time.Time { return now },
		Tick:      tick,
	}).StartPanel(tee)

	p.AddItem("item1", "first build")
	it2 := p.AddItem("item2", "tree changed")
	it2.SetState(StateActive, "building")
	p.AddItem("item3", "first build")
	p.AddItem("item4", "first build")
	now = now.Add(time.Second)
	p.Tick()

	rows := p.renderRows(now)
	if len(rows) > 3 {
		t.Fatalf("tiny terminal rendered %d rows, want <= 3 (maxRows):\n%s", len(rows), strings.Join(rows, "\n"))
	}
	joined := strings.Join(rows, "\n")
	// Active item2 should be prioritized over waiting item1.
	if !strings.Contains(joined, "item2") {
		t.Errorf("expected active item2 to be prioritized:\n%s", joined)
	}
	if !strings.Contains(joined, "… and 3 more") {
		t.Errorf("expected overflow line '… and 3 more':\n%s", joined)
	}
	p.Done()
}

func TestPanelNonTTYHeartbeats(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	tick := make(chan time.Time)
	var buf bytes.Buffer
	p := (Config{
		Live:      false,
		Plain:     true,
		Grace:     2 * time.Second,
		Heartbeat: 15 * time.Second,
		Now:       func() time.Time { return now },
		Tick:      tick,
	}).StartPanel(&buf)

	a := p.AddItem("pi-fork/pi", "patch changed")
	b := p.AddItem("goldfish", "tree changed")
	a.SetState(StateActive, "building")
	b.SetState(StateChecking, "checking")
	a.AppendTail("noisy build line", false)

	// Before grace: silent.
	now = now.Add(time.Second)
	p.Tick()
	if buf.Len() != 0 {
		t.Fatalf("expected silence before grace, got %q", buf.String())
	}

	// At grace: initial compact heartbeat, no tail lines, no ANSI.
	now = now.Add(time.Second)
	p.Tick()
	if !strings.Contains(buf.String(), "Builds: 0/2 done — pi-fork/pi (building), goldfish (checking) (2s)") {
		t.Errorf("unexpected initial non-TTY heartbeat: %q", buf.String())
	}
	if strings.Contains(buf.String(), "noisy build line") {
		t.Errorf("non-TTY output must not include tail lines: %q", buf.String())
	}
	if strings.Contains(buf.String(), "\x1b[") {
		t.Errorf("non-TTY output must not include ANSI escapes: %q", buf.String())
	}

	// Next heartbeat at +15s.
	buf.Reset()
	a.Complete(StateBuilt, "built")
	now = now.Add(15 * time.Second)
	p.Tick()
	if !strings.Contains(buf.String(), "Builds: 1/2 done — goldfish (checking) (17s)") {
		t.Errorf("unexpected subsequent non-TTY heartbeat: %q", buf.String())
	}
	p.Done()
}

func TestPanelWaitingCountAndRow(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	tick := make(chan time.Time)
	p := (Config{
		Live:   true,
		Plain:  true,
		Width:  func() int { return 120 },
		Height: func() int { return 24 },
		Now:    func() time.Time { return now },
		Tick:   tick,
	}).StartPanel(io.Discard)
	t.Cleanup(p.Done)

	built := p.AddItem("pi-fork/pi", "patch changed")
	built.Complete(StateBuilt, "built")
	p.AddItem("goldfish", "tree changed").SetState(StateWaiting, "waiting")
	now = now.Add(time.Minute)

	rows := p.renderRows(now)
	if !strings.Contains(rows[0], "1/2 done, 1 waiting") {
		t.Errorf("header does not count the waiting row: %q", rows[0])
	}
	joined := strings.Join(rows, "\n")
	if !strings.Contains(joined, "◌ goldfish") || !strings.Contains(joined, "waiting") {
		t.Errorf("waiting row lacks its distinct indicator:\n%s", joined)
	}
	if strings.Contains(joined, "○") {
		t.Errorf("waiting row still uses the dim static glyph:\n%s", joined)
	}
}

func TestPanelHeaderOmitsWaitingWhenNoneWait(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	p := (Config{
		Live:   true,
		Plain:  true,
		Width:  func() int { return 120 },
		Height: func() int { return 24 },
		Now:    func() time.Time { return now },
		Tick:   make(chan time.Time),
	}).StartPanel(io.Discard)
	t.Cleanup(p.Done)

	p.AddItem("goldfish", "tree changed").SetState(StateChecking, "checking")
	if rows := p.renderRows(now); strings.Contains(rows[0], "waiting") {
		t.Errorf("header mentions waiting with no waiting row: %q", rows[0])
	}
}

func TestPanelNilSafety(t *testing.T) {
	var p *Panel
	var it *PanelItem
	if got := p.AddItem("a", "b"); got != nil {
		t.Errorf("nil Panel.AddItem = %v, want nil", got)
	}
	p.SetCancelling(true)
	p.Println("x")
	_, _ = p.Write([]byte("y\n"))
	p.Tick()
	p.Done()
	p.Abandon()
	if p.Shown() {
		t.Error("nil Panel.Shown = true")
	}
	it.SetState(StateActive, "building")
	it.SetReason("r")
	it.SetNote("n")
	it.SetStatus("s")
	it.AppendTail("line", false)
	it.ClearTail()
	it.Complete(StateBuilt, "built")
}

func TestPanelQuietOutputIndicatorTracksLastTailLine(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	tee := &splitTee{}
	p := (Config{
		Live:      true,
		Plain:     true,
		Immediate: true,
		Width:     func() int { return 80 },
		Height:    func() int { return 24 },
		Now:       func() time.Time { return now },
		Tick:      make(chan time.Time),
	}).StartPanel(tee)

	a := p.AddItem("pi-fork/pi", "patch changed")
	a.SetState(StateActive, "building")
	a.AppendTail("npm http fetch", false)

	now = now.Add(quietOutputThreshold - time.Second)
	if h := a.headerMarkup(now); strings.Contains(h, "quiet") {
		t.Fatalf("quiet indicator shown before the threshold: %q", h)
	}

	now = now.Add(time.Second)
	if h := a.headerMarkup(now); !strings.Contains(h, "(15s, quiet 15s)") {
		t.Fatalf("quiet indicator missing at the threshold: %q", h)
	}

	a.AppendTail("added 812 packages", false)
	if h := a.headerMarkup(now); strings.Contains(h, "quiet") {
		t.Fatalf("quiet indicator survived a new output line: %q", h)
	}
	p.Done()
}

func TestPanelPostOutputStatusIsVisible(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	tee := &splitTee{}
	p := (Config{
		Live:      true,
		Plain:     true,
		Immediate: true,
		Width:     func() int { return 80 },
		Height:    func() int { return 24 },
		Now:       func() time.Time { return now },
		Tick:      make(chan time.Time),
	}).StartPanel(tee)

	a := p.AddItem("pi-fork/pi", "patch changed")
	a.SetState(StateActive, "building")
	a.AppendTail("npm http fetch", false)
	a.SetStatus("reclaiming")
	now = now.Add(time.Second)
	p.Tick()

	frame := tee.transient.String()
	if !strings.Contains(frame, "    reclaiming") {
		t.Errorf("post-output status hidden behind tail lines:\n%s", frame)
	}
	if !strings.Contains(frame, "    npm http fetch") {
		t.Errorf("tail line lost when status is shown:\n%s", frame)
	}
	p.Done()
}
