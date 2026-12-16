package messagegallery

import (
	"fmt"
	"strings"
	"testing"
)

func segs(parts ...Segment) []Segment { return parts }

func out(s string) Segment { return Segment{Stream: StreamStdout, Text: s, Attribution: "test"} }

func texts(lines []Line) []string {
	var t []string
	for _, l := range lines {
		t = append(t, l.Text)
	}
	return t
}

func laneLines(t *testing.T, r Rendered, stream string) []Line {
	t.Helper()
	for _, l := range r.Lanes {
		if l.Stream == stream {
			return l.Lines
		}
	}
	t.Fatalf("no lane %q in %+v", stream, r.Lanes)
	return nil
}

func hasNote(l Line, note string) bool {
	for _, n := range l.Notes {
		if n == note {
			return true
		}
	}
	return false
}

func TestStyledInterpretsRichtextSGR(t *testing.T) {
	r := Render(ViewStyled, segs(out("\x1b[1mBold\x1b[0m plain\n")), 80)
	ls := laneLines(t, r, StreamStdout)
	if len(ls) != 1 || ls[0].Text != "Bold plain" {
		t.Fatalf("lines = %q", texts(ls))
	}
	if !ls[0].Spans[0].Style.Bold || ls[0].Spans[0].Text != "Bold" {
		t.Fatalf("first span = %+v", ls[0].Spans[0])
	}
}

func TestPlainDropsKnownSGRSilently(t *testing.T) {
	r := Render(ViewPlain, segs(out("\x1b[1mBold\x1b[0m\n")), 80)
	ls := laneLines(t, r, StreamStdout)
	if ls[0].Text != "Bold" || ls[0].Spans[0].Style.Bold {
		t.Fatalf("plain = %+v", ls[0])
	}
}

func TestEscapesViewShowsEveryByte(t *testing.T) {
	r := Render(ViewEscapes, segs(out("\x1b[1mB\x1b[0m\r\n")), 80)
	ls := laneLines(t, r, StreamStdout)
	if want := "⟦ESC⟧[1mB⟦ESC⟧[0m⟦CR⟧"; ls[0].Text != want {
		t.Fatalf("escapes = %q, want %q", ls[0].Text, want)
	}
}

func TestCarriageReturnAndEraseInterpretedInStyledFinalPersistent(t *testing.T) {
	cases := map[View]string{
		ViewStyled:     "new",
		ViewFinal:      "new",
		ViewPersistent: "new",
	}
	for view, want := range cases {
		r := Render(view, segs(out("old text\r\x1b[2Knew\n")), 80)
		ls := laneLines(t, r, StreamStdout)
		if len(ls) != 1 || ls[0].Text != want {
			t.Errorf("%s: lines = %q, want %q", view, texts(ls), want)
		}
	}
	r := Render(ViewFinal, segs(out("abc\rX\n")), 80)
	if got := laneLines(t, r, StreamStdout)[0].Text; got != "Xbc" {
		t.Errorf("CR overwrite = %q, want Xbc", got)
	}
	r = Render(ViewFinal, segs(out("abcdef\x1b[K\n")), 80)
	if got := laneLines(t, r, StreamStdout)[0].Text; got != "abcdef" {
		t.Errorf("EL 0 at end of line = %q, want abcdef", got)
	}
	r = Render(ViewFinal, segs(out("\x1b[3D\n")), 80)
	if got := laneLines(t, r, StreamStdout)[0].Text; !strings.Contains(got, "⟦") {
		t.Errorf("unsupported CUB not a visible token: %q", got)
	}
}

func TestCursorUpRewritesMultiLineTail(t *testing.T) {
	r := Render(ViewFinal, segs(out("line1\nline2\n\x1b[1A\x1b[2Knew2\n")), 80)
	got := texts(laneLines(t, r, StreamStdout))
	if len(got) != 2 || got[0] != "line1" || got[1] != "new2" {
		t.Fatalf("tail = %q", got)
	}
}

func TestPlainShowsControlsAsTokens(t *testing.T) {
	r := Render(ViewPlain, segs(out("abc\rX\x1b[2K\n")), 80)
	got := laneLines(t, r, StreamStdout)[0].Text
	if !strings.Contains(got, `⟦\r⟧`) || !strings.Contains(got, `⟦\x1b[2K⟧`) {
		t.Fatalf("plain controls = %q", got)
	}
}

func TestUnknownSGRIsVisibleTokenInEveryView(t *testing.T) {
	for _, view := range []View{ViewStyled, ViewPlain, ViewFinal, ViewPersistent} {
		r := Render(view, segs(out("\x1b[38;5;196mred\x1b[41m\n")), 80)
		ls := laneLines(t, r, StreamStdout)
		if !strings.Contains(ls[0].Text, "⟦") || !strings.Contains(ls[0].Text, "38;5;196m") {
			t.Errorf("%s: unknown SGR not visible: %q", view, ls[0].Text)
		}
		if !strings.Contains(ls[0].Text, "red") {
			t.Errorf("%s: text lost: %q", view, ls[0].Text)
		}
		for _, sp := range ls[0].Spans {
			if sp.Style.Bold || sp.Style.FG != "" {
				t.Errorf("%s: unknown SGR interpreted into %+v", view, sp)
			}
		}
	}
}

func TestOSCIsVisibleTokenNotLink(t *testing.T) {
	osc := "\x1b]52;c;aGk=\x07"
	for _, view := range []View{ViewStyled, ViewPlain, ViewFinal, ViewPersistent} {
		r := Render(view, segs(out(osc+"after\n")), 200)
		ls := laneLines(t, r, StreamStdout)
		if !strings.Contains(ls[0].Text, "]52;c;aGk=") || !strings.HasSuffix(ls[0].Text, "after") {
			t.Errorf("%s: OSC not a visible token: %q", view, ls[0].Text)
		}
		if !strings.Contains(ls[0].Text, "⟦") {
			t.Errorf("%s: OSC token missing brackets: %q", view, ls[0].Text)
		}
	}
}

func TestFixedWidthOverflowIsMarkedNotRewrapped(t *testing.T) {
	r := Render(ViewStyled, segs(out("abcdefgh\n")), 5)
	l := laneLines(t, r, StreamStdout)[0]
	if got := joinSpans(l.Spans); got != "abcde" {
		t.Errorf("head = %q, want abcde", got)
	}
	if got := joinSpans(l.Overflow); got != "fgh" {
		t.Errorf("overflow = %q, want fgh", got)
	}
	if !hasNote(l, NoteOverflow) {
		t.Errorf("missing overflow note: %v", l.Notes)
	}
	if l.Bytes != 8 || l.Runes != 8 {
		t.Errorf("bytes/runes = %d/%d, want 8/8", l.Bytes, l.Runes)
	}
}

func TestNonASCIIFlaggedApproximate(t *testing.T) {
	r := Render(ViewPlain, segs(out("café\nascii\n")), 80)
	ls := laneLines(t, r, StreamStdout)
	if ls[0].Bytes != 5 || ls[0].Runes != 4 {
		t.Errorf("café bytes/runes = %d/%d, want 5/4", ls[0].Bytes, ls[0].Runes)
	}
	if !hasNote(ls[0], NoteApprox) {
		t.Errorf("café not flagged: %v", ls[0].Notes)
	}
	if hasNote(ls[1], NoteApprox) {
		t.Errorf("ascii wrongly flagged: %v", ls[1].Notes)
	}
}

func TestPersistentDropsTransient(t *testing.T) {
	r := Render(ViewPersistent, segs(
		Segment{Stream: StreamStderr, Transient: true, Text: "tick\r"},
		Segment{Stream: StreamStderr, Text: "done\n"},
	), 80)
	ls := laneLines(t, r, StreamStderr)
	if len(ls) != 1 || ls[0].Text != "done" {
		t.Fatalf("persistent = %q", texts(ls))
	}
}

func TestLanesAreSeparatedAndLogOnlyMarked(t *testing.T) {
	r := Render(ViewFinal, segs(
		Segment{Stream: StreamStderr, Text: "err\n"},
		Segment{Stream: StreamStdout, Text: "out\n"},
		Segment{Stream: StreamLogOnly, Text: "logged\n"},
		Segment{Stream: StreamBootLog, Text: "boot\n"},
	), 80)
	if len(r.Lanes) != 4 {
		t.Fatalf("lanes = %d, want 4", len(r.Lanes))
	}
	for _, l := range r.Lanes {
		if (l.Stream == StreamLogOnly) != l.NotOnScreen {
			t.Errorf("lane %s NotOnScreen = %v", l.Stream, l.NotOnScreen)
		}
	}
	logLines := laneLines(t, r, StreamLogOnly)
	if !hasNote(logLines[0], NoteNotOnScreen) {
		t.Errorf("log-only line lacks note: %v", logLines[0].Notes)
	}
	if hasNote(laneLines(t, r, StreamStderr)[0], NoteNotOnScreen) {
		t.Errorf("stderr line wrongly marked")
	}
}

func TestMergedKeepsRecordedOrderAndLogOnlyNotes(t *testing.T) {
	r := Render(ViewFinal, segs(
		Segment{Stream: StreamStdout, Text: "first\n"},
		Segment{Stream: StreamLogOnly, Text: "second\n"},
		Segment{Stream: StreamStderr, Text: "third\n"},
	), 80)
	if len(r.Merged) != 3 {
		t.Fatalf("merged = %q", texts(r.Merged))
	}
	want := []string{"first", "second", "third"}
	for i, w := range want {
		if r.Merged[i].Text != w {
			t.Errorf("merged[%d] = %q, want %q", i, r.Merged[i].Text, w)
		}
	}
	if !hasNote(r.Merged[1], NoteNotOnScreen) {
		t.Errorf("merged log-only line lacks note: %v", r.Merged[1].Notes)
	}
	if hasNote(r.Merged[0], NoteNotOnScreen) || hasNote(r.Merged[2], NoteNotOnScreen) {
		t.Errorf("on-screen merged lines wrongly marked")
	}
}

func TestPlainTextJoinsMergedLines(t *testing.T) {
	r := Render(ViewFinal, segs(
		Segment{Stream: StreamStdout, Text: "alpha\n"},
		Segment{Stream: StreamStderr, Text: "beta\n"},
	), 80)
	if got := PlainText(r); got != "alpha\nbeta" {
		t.Fatalf("PlainText = %q", got)
	}
}

func TestBlankLineKeepsItsEndingSegmentInMergedOrder(t *testing.T) {
	segs := []Segment{
		{Stream: StreamStderr, Text: "first\n"},
		{Stream: StreamStdout, Text: "middle\n"},
		{Stream: StreamStderr, Text: "\nlast\n"},
	}
	out := Render(ViewPlain, segs, 80)
	var seqs []int
	for _, l := range out.Merged {
		seqs = append(seqs, l.Seq)
	}
	if fmt.Sprint(seqs) != "[0 1 2 2]" {
		t.Fatalf("merged seqs = %v, want [0 1 2 2]", seqs)
	}
}

func TestMalformedCSIDoesNotSwallowTheRestOfTheSegment(t *testing.T) {
	for _, in := range []string{"a\x1b[2 qb\nnext\n", "a\x1b[1\nnext\n", "a\x1b[!pb\nnext\n"} {
		out := Render(ViewStyled, []Segment{{Stream: StreamStdout, Text: in}}, 80)
		if len(out.Merged) < 2 {
			t.Fatalf("%q: escape swallowed the following lines: %+v", in, out.Merged)
		}
		if !strings.Contains(out.Merged[1].Text, "next") {
			t.Fatalf("%q: line 2 = %q, want the text after the newline", in, out.Merged[1].Text)
		}
	}
}
