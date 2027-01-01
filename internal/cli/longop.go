package cli

import (
	"io"
	"os"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/progress"
	"github.com/mschulkind-oss/yolo-jail/internal/tty"
)

// longOp runs step as a progress line labelled label on errw, for a foreground operation that can
// wait longer than progress.DefaultGrace (the network, a build, a lock). On a terminal the line shows
// its elapsed time and redraws; anywhere else it prints a start line, a heartbeat every
// progress.DefaultHeartbeat and a result line with the elapsed time. step gets the line as its
// writer, so anything it prints lands above the live line. It reports step's success, and a failed
// step's result line says "failed".
// longOpNow and longOpTick are the clock and ticker a longOp line runs on; tests replace them to
// inject time. A nil longOpTick is the real one-second ticker.
var (
	longOpNow  = time.Now
	longOpTick <-chan time.Time
)

func longOp(errw io.Writer, label string, step func(w io.Writer) bool) bool {
	return longOpRedraw(errw, label, true, step)
}

// longOpNoRedraw is longOp for a step that may ask the user something on the terminal, such as an
// installer that keeps the terminal for a password: its line only appends lines, so it never moves
// the cursor over a prompt.
func longOpNoRedraw(errw io.Writer, label string, step func(w io.Writer) bool) bool {
	return longOpRedraw(errw, label, false, step)
}

func longOpRedraw(errw io.Writer, label string, redraw bool, step func(w io.Writer) bool) bool {
	cfg := progress.Config{Grace: progress.DefaultGrace, Now: longOpNow, Tick: longOpTick}
	if f, ok := errw.(*os.File); ok && redraw && tty.IsTerminalFile(f) && os.Getenv("TERM") != "dumb" {
		cfg.Live = true
		cfg.Width = func() int { return tty.Width(f.Fd()) }
	}
	line := cfg.Start(errw, label)
	if line == nil {
		return step(errw)
	}
	ok := step(line)
	if ok {
		line.Done("done")
	} else {
		line.Done("failed")
	}
	return ok
}
