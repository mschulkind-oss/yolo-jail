package messagegallery

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/mschulkind-oss/yolo-jail/internal/termsafe"
)

// View names one of the five preview views (D-SMG4).
type View string

const (
	ViewStyled     View = "styled"
	ViewEscapes    View = "escapes"
	ViewPlain      View = "plain"
	ViewFinal      View = "final"
	ViewPersistent View = "persistent"
)

// Notes shown on a preview line (D-SMG4, C3, C6, C11).
const (
	NoteApprox      = "column count approximate"
	NoteNotOnScreen = "not on screen"
	NoteOverflow    = "a terminal would wrap or cut here"
)

// Style is the subset of SGR state the preview interprets.
type Style struct {
	Bold  bool   `json:"bold,omitempty"`
	Dim   bool   `json:"dim,omitempty"`
	FG    string `json:"fg,omitempty"`
	Token bool   `json:"token,omitempty"`
}

// Span is a run of same-styled text on one preview line.
type Span struct {
	Text  string `json:"text"`
	Style Style  `json:"style"`
}

// Line is one preview line, boxed at a fixed column width.
type Line struct {
	Stream   string   `json:"stream"`
	Seq      int      `json:"seq"`
	Spans    []Span   `json:"spans"`
	Text     string   `json:"text"`
	Overflow []Span   `json:"overflow,omitempty"`
	Bytes    int      `json:"bytes"`
	Runes    int      `json:"runes"`
	Notes    []string `json:"notes,omitempty"`
}

// Lane is one stream's lines. NotOnScreen lanes are marked in the page (C11).
type Lane struct {
	Stream      string `json:"stream"`
	NotOnScreen bool   `json:"not_on_screen,omitempty"`
	Lines       []Line `json:"lines"`
}

// Rendered is one variant converted for one view.
type Rendered struct {
	View   View   `json:"view"`
	Width  int    `json:"width"`
	Lanes  []Lane `json:"lanes"`
	Merged []Line `json:"merged"`
}

var laneOrder = []string{StreamStderr, StreamStdout, StreamLogOnly, StreamBootLog}

// indexedSegment keeps a segment's recorded position for merged-order output.
type indexedSegment struct {
	seq int
	seg Segment
}

// Render converts a variant's segments for one view, boxed at width columns (C3).
// Only the SGR subset richtext and progress emit is interpreted; every other escape
// or OSC sequence is drawn as a visible token and never interpreted (C7).
func Render(view View, segs []Segment, width int) Rendered {
	if width <= 0 {
		width = 80
	}
	out := Rendered{View: view, Width: width}
	var all []Line
	for _, stream := range laneOrder {
		var sub []indexedSegment
		for i, s := range segs {
			if s.Stream != stream {
				continue
			}
			if view == ViewPersistent && s.Transient {
				continue
			}
			sub = append(sub, indexedSegment{seq: i, seg: s})
		}
		if len(sub) == 0 {
			continue
		}
		lines := renderLane(view, stream, sub)
		for i := range lines {
			lines[i] = box(lines[i], width)
			if stream == StreamLogOnly {
				lines[i].Notes = append(lines[i].Notes, NoteNotOnScreen)
			}
		}
		out.Lanes = append(out.Lanes, Lane{
			Stream:      stream,
			NotOnScreen: stream == StreamLogOnly,
			Lines:       lines,
		})
		all = append(all, lines...)
	}
	// Merged order keeps recorded order: sort by the segment that created each line.
	for i := 1; i < len(all); i++ {
		for j := i; j > 0 && all[j].Seq < all[j-1].Seq; j-- {
			all[j], all[j-1] = all[j-1], all[j]
		}
	}
	out.Merged = all
	return out
}

func renderLane(view View, stream string, segs []indexedSegment) []Line {
	if view == ViewEscapes {
		return escapesLines(stream, segs)
	}
	sc := &screen{stream: stream, sgr: view == ViewStyled, interp: view != ViewPlain}
	for _, is := range segs {
		sc.feed([]byte(is.seg.Text), is.seq)
	}
	return sc.lines()
}

// screen is a small model of the cursor and rows the production writers drive.
type screen struct {
	stream string
	sgr    bool // interpret SGR styling
	interp bool // interpret CR, EL (ESC[K/2K) and CUU (ESC[nA); else draw them as tokens
	rows   []row
	row    int
	col    int
	cur    Style
}

type cell struct {
	r     rune
	style Style
}

type row struct {
	seq   int
	cells []cell
}

func (sc *screen) ensure(seq int) {
	for len(sc.rows) <= sc.row {
		sc.rows = append(sc.rows, row{seq: seq})
	}
}

func (sc *screen) put(r rune, seq int) {
	sc.ensure(seq)
	rw := &sc.rows[sc.row]
	if len(rw.cells) == 0 {
		// A row takes the segment that first wrote into it, which keeps merged order honest.
		rw.seq = seq
	}
	for len(rw.cells) < sc.col {
		rw.cells = append(rw.cells, cell{r: ' '})
	}
	c := cell{r: r, style: sc.cur}
	if sc.col < len(rw.cells) {
		rw.cells[sc.col] = c
	} else {
		rw.cells = append(rw.cells, c)
	}
	sc.col++
}

func (sc *screen) token(raw []byte, seq int) {
	text := "⟦" + termsafe.Visible(string(raw)) + "⟧"
	for _, r := range text {
		sc.put2(r, seq, Style{Token: true})
	}
}

func (sc *screen) put2(r rune, seq int, st Style) {
	saved := sc.cur
	sc.cur = st
	sc.put(r, seq)
	sc.cur = saved
}

func (sc *screen) feed(data []byte, seq int) {
	for i := 0; i < len(data); {
		b := data[i]
		switch {
		case b == '\n':
			// The row this newline ends belongs to the segment that ends it, even when
			// it is blank; a later segment's row keeps its own seq (merged order, C12).
			sc.ensure(seq)
			if len(sc.rows[sc.row].cells) == 0 {
				sc.rows[sc.row].seq = seq
			}
			sc.row++
			sc.col = 0
			sc.ensure(seq)
			i++
		case b == '\r' && sc.interp:
			sc.col = 0
			i++
		case b == '\r':
			sc.token([]byte{b}, seq)
			i++
		case b == 0x1b:
			i += sc.escape(data[i:], seq)
		case b < 0x20 || b == 0x7f:
			sc.token([]byte{b}, seq)
			i++
		default:
			r, size := utf8.DecodeRune(data[i:])
			if r == utf8.RuneError && size == 1 {
				sc.token(data[i:i+1], seq)
				i++
				continue
			}
			sc.put(r, seq)
			i += size
		}
	}
}

// escape consumes one escape sequence from data and returns its length.
func (sc *screen) escape(data []byte, seq int) int {
	if len(data) < 2 {
		sc.token(data, seq)
		return len(data)
	}
	switch data[1] {
	case '[':
		j := 2
		for j < len(data) && data[j] >= 0x30 && data[j] <= 0x3f {
			j++
		}
		paramEnd := j
		for j < len(data) && data[j] >= 0x20 && data[j] <= 0x2f {
			j++
		}
		if j >= len(data) || data[j] < 0x40 || data[j] > 0x7e {
			// Truncated or malformed: show only the bytes read; the next byte is left to feed.
			sc.token(data[:j], seq)
			return j
		}
		params := string(data[2:paramEnd])
		final := data[j]
		raw := data[:j+1]
		if paramEnd != j {
			// Intermediate bytes make it a sequence this model does not interpret.
			sc.token(raw, seq)
			return j + 1
		}
		switch final {
		case 'm':
			if !sc.applySGR(params) {
				sc.token(raw, seq)
			}
		case 'K':
			if !sc.interp || (params != "" && params != "0" && params != "2") {
				sc.token(raw, seq)
			} else if params == "2" {
				if sc.row < len(sc.rows) {
					sc.rows[sc.row].cells = nil
				}
			} else if sc.row < len(sc.rows) && sc.col < len(sc.rows[sc.row].cells) {
				sc.rows[sc.row].cells = sc.rows[sc.row].cells[:sc.col]
			}
		case 'A':
			n, err := strconv.Atoi(params)
			if params == "" {
				n, err = 1, nil
			}
			if !sc.interp || err != nil {
				sc.token(raw, seq)
			} else if sc.row -= n; sc.row < 0 {
				sc.row = 0
			}
		default:
			sc.token(raw, seq)
		}
		return j + 1
	case ']':
		end := len(data)
		for j := 2; j < len(data); j++ {
			if data[j] == 0x07 {
				end = j + 1
				break
			}
			if data[j] == 0x1b && j+1 < len(data) && data[j+1] == '\\' {
				end = j + 2
				break
			}
		}
		sc.token(data[:end], seq)
		return end
	default:
		sc.token(data[:2], seq)
		return 2
	}
}

// applySGR interprets the SGR subset richtext and progress emit. It reports false for
// any other parameter, which the caller draws as a visible token. Known styling is applied
// only in the styled view; every view validates it, so an unknown one stays visible (C7).
func (sc *screen) applySGR(params string) bool {
	if params == "" {
		params = "0"
	}
	next := sc.cur
	for _, p := range strings.Split(params, ";") {
		if p == "" {
			p = "0"
		}
		n, err := strconv.Atoi(p)
		if err != nil {
			return false
		}
		switch {
		case n == 0:
			next = Style{}
		case n == 1:
			next.Bold = true
		case n == 2:
			next.Dim = true
		case n == 22:
			next.Bold, next.Dim = false, false
		case n == 39:
			next.FG = ""
		case (n >= 30 && n <= 37) || (n >= 90 && n <= 97):
			next.FG = strconv.Itoa(n)
		default:
			return false
		}
	}
	if sc.sgr {
		sc.cur = next
	}
	return true
}

// lines converts the screen rows to Lines, dropping trailing empty rows never written.
func (sc *screen) lines() []Line {
	last := len(sc.rows) - 1
	for last >= 0 && len(sc.rows[last].cells) == 0 {
		last--
	}
	var out []Line
	for i := 0; i <= last; i++ {
		out = append(out, lineFromCells(sc.stream, sc.rows[i].seq, sc.rows[i].cells))
	}
	return out
}

func lineFromCells(stream string, seq int, cells []cell) Line {
	l := Line{Stream: stream, Seq: seq}
	var cur Span
	started := false
	var plain strings.Builder
	for _, c := range cells {
		plain.WriteRune(c.r)
		if started && c.style == cur.Style {
			cur.Text += string(c.r)
			continue
		}
		if started {
			l.Spans = append(l.Spans, cur)
		}
		cur = Span{Text: string(c.r), Style: c.style}
		started = true
	}
	if started {
		l.Spans = append(l.Spans, cur)
	}
	l.Text = plain.String()
	l.Bytes = len(l.Text)
	l.Runes = utf8.RuneCountInString(l.Text)
	return l
}

// escapesLines shows every byte as written, with control bytes as visible tokens (D-SMG4).
func escapesLines(stream string, segs []indexedSegment) []Line {
	var lines []Line
	cur := Line{Stream: stream}
	started := false
	flush := func() {
		cur.Text = joinSpans(cur.Spans)
		cur.Bytes = len(cur.Text)
		cur.Runes = utf8.RuneCountInString(cur.Text)
		lines = append(lines, cur)
		cur = Line{Stream: stream}
		started = false
	}
	for _, is := range segs {
		data := []byte(is.seg.Text)
		for i := 0; i < len(data); {
			if !started {
				cur.Seq = is.seq
				started = true
			}
			b := data[i]
			if b == '\n' {
				flush()
				i++
				continue
			}
			text := ""
			size := 1
			switch {
			case b < 0x20 || b == 0x7f:
				text = "⟦" + controlName(b) + "⟧"
				cur.Spans = append(cur.Spans, Span{Text: text, Style: Style{Token: true}})
				i++
				continue
			default:
				r, n := utf8.DecodeRune(data[i:])
				if r == utf8.RuneError && n == 1 {
					text = fmt.Sprintf("⟦0x%02X⟧", b)
					cur.Spans = append(cur.Spans, Span{Text: text, Style: Style{Token: true}})
					i++
					continue
				}
				text = string(r)
				size = n
			}
			cur.Spans = append(cur.Spans, Span{Text: text})
			i += size
		}
	}
	if started && (len(cur.Spans) > 0) {
		flush()
	}
	return lines
}

func controlName(b byte) string {
	switch b {
	case 0x1b:
		return "ESC"
	case '\r':
		return "CR"
	case '\t':
		return "TAB"
	case 0x07:
		return "BEL"
	}
	return fmt.Sprintf("0x%02X", b)
}

func joinSpans(spans []Span) string {
	var b strings.Builder
	for _, s := range spans {
		b.WriteString(s.Text)
	}
	return b.String()
}

// box cuts a line at width runes. The rest is kept as an overflow zone, never rewrapped (C3).
func box(l Line, width int) Line {
	head, tail := splitSpans(l.Spans, width)
	l.Spans = head
	l.Overflow = tail
	if len(tail) > 0 {
		l.Notes = append(l.Notes, NoteOverflow)
	}
	if l.Runes != l.Bytes {
		l.Notes = append(l.Notes, NoteApprox)
	}
	return l
}

// splitSpans returns the first n runes of spans and the rest.
func splitSpans(spans []Span, n int) (head, tail []Span) {
	count := 0
	for _, s := range spans {
		runes := []rune(s.Text)
		switch {
		case count+len(runes) <= n:
			head = append(head, s)
			count += len(runes)
		case count >= n:
			tail = append(tail, s)
		default:
			k := n - count
			head = append(head, Span{Text: string(runes[:k]), Style: s.Style})
			tail = append(tail, Span{Text: string(runes[k:]), Style: s.Style})
			count = n
		}
	}
	return head, tail
}

// PlainText joins the merged lines of a rendering, one line per row, for wording matches.
func PlainText(r Rendered) string {
	var parts []string
	for _, l := range r.Merged {
		parts = append(parts, l.Text)
	}
	return strings.Join(parts, "\n")
}
