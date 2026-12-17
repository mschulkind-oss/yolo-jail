package progress

import (
	"io"
	"os"
	"sync"

	"github.com/mschulkind-oss/yolo-jail/internal/tty"
)

// guard.go lets a writer that is NOT the line share a terminal with a live line. A Line keeps
// its status row on the terminal with "\r" and erase-line, so anything else written to the same
// terminal lands after it on the same row ("Checking the programs packs declare… (6m00s)yolo
// adds ..."): the slow-span notices and a capture jail's own output, which write straight to
// stderr, did exactly that. Guard is the way through: the guarded write clears every live row
// first, writes, and the rows are redrawn below what was written.
//
// A line-oriented rendering (no terminal) registers nothing, so Guard is then the writer itself,
// byte for byte.

type echoGuard struct {
	refs    int
	restore func()
}

// liveSurface is a live progress surface (Line or Panel) currently drawing on a terminal.
type liveSurface interface {
	ttyWriter() io.Writer
	echoSlot() (*int, *bool)
	guardLock()
	guardUnlock()
	guardClear()
	guardRedraw(endsLine bool)
}

// live is the surfaces whose status rows are on a terminal now, in the order they were shown.
var live struct {
	mu       sync.Mutex
	surfaces []liveSurface
	echo     map[int]*echoGuard
}

func registerLive(s liveSurface) {
	live.mu.Lock()
	defer live.mu.Unlock()
	live.surfaces = append(live.surfaces, s)
	f := tty.FileForTTY(s.ttyWriter())
	if !tty.IsTerminalFile(f) {
		return
	}
	fd := int(f.Fd())
	if live.echo == nil {
		live.echo = map[int]*echoGuard{}
	}
	echoFD, hasEchoFD := s.echoSlot()
	if g := live.echo[fd]; g != nil {
		g.refs++
		*echoFD = fd
		*hasEchoFD = true
		return
	}
	if restore, err := tty.SuppressEcho(f.Fd()); err == nil {
		live.echo[fd] = &echoGuard{refs: 1, restore: restore}
		*echoFD = fd
		*hasEchoFD = true
	}
}

func unregisterLive(s liveSurface) {
	var restore func()
	live.mu.Lock()
	for i, x := range live.surfaces {
		if x == s {
			live.surfaces = append(live.surfaces[:i:i], live.surfaces[i+1:]...)
			break
		}
	}
	echoFD, hasEchoFD := s.echoSlot()
	if *hasEchoFD {
		*hasEchoFD = false
		if g := live.echo[*echoFD]; g != nil {
			g.refs--
			if g.refs <= 0 {
				delete(live.echo, *echoFD)
				restore = g.restore
			}
		}
	}
	live.mu.Unlock()
	if restore != nil {
		restore()
	}
}

// RestoreEcho restores terminal ECHO/ECHONL for any live progress surface whose
// output is a TTY. Safe to call from signal handlers or before prompts.
func RestoreEcho() { tty.RestoreEcho() }

// Guard returns a writer to w, a terminal a live Line or Panel may be drawing on. Each Write clears
// the live rows, writes p, and redraws them when p ended a line; after a partial line the rows stay
// clear until a later write ends it, so the spinner never overdraws text a program has half
// written. Output is never held back or reordered.
//
// If w is already a live progress surface (*Line or *Panel) or already guarded, Guard returns w
// directly so writing through it never re-locks the surface's mutex.
func Guard(w io.Writer) io.Writer {
	if _, ok := w.(liveSurface); ok {
		return w
	}
	if _, ok := w.(guarded); ok {
		return w
	}
	return guarded{w}
}

type guarded struct{ w io.Writer }

func (g guarded) TerminalFile() *os.File { return tty.FileForTTY(g.w) }

func (g guarded) Write(p []byte) (n int, err error) {
	if len(p) == 0 {
		return 0, nil
	}
	around(p[len(p)-1] == '\n', func() { n, err = g.w.Write(p) })
	return n, err
}

// Around runs write, which prints to a terminal a live Line may be drawing on, with the live
// rows cleared, and redraws them after. write must print whole lines and must not call into a Line.
func Around(write func()) { around(true, write) }

// around is Around for output that ended a line (endsLine) or left one open.
func around(endsLine bool, write func()) {
	live.mu.Lock()
	surfaces := append([]liveSurface(nil), live.surfaces...)
	live.mu.Unlock()
	if len(surfaces) == 0 {
		write()
		return
	}
	for _, s := range surfaces {
		s.guardLock()
		s.guardClear()
	}
	write()
	for i := len(surfaces) - 1; i >= 0; i-- {
		s := surfaces[i]
		s.guardRedraw(endsLine)
		s.guardUnlock()
	}
}
