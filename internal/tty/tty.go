// Package tty is the single terminal-detection helper for every yolo command.
// It reports whether a file descriptor is a real terminal via a TCGETS/TIOCGETA
// ioctl — NOT an os.ModeCharDevice stat check, which false-positives on the
// container `-t` flag and on /dev/null (an observed divergence). Interactive-
// prompt decisions route through here so the ioctl truth is used consistently,
// and so does color: Color (color.go) is the one color gate, combining the
// request, this probe's answer and the NO_COLOR convention.
//
// Architecture and invariants: docs/reference/cli-color.md
package tty

import (
	"io"
	"os"
	"sync"

	"golang.org/x/sys/unix"
)

// IsTerminal reports whether fd is a real terminal (the platform ioctl
// succeeds). The syscall itself is in the platform-split isattyFD.
func IsTerminal(fd uintptr) bool { return isattyFD(int(fd)) }

// IsTerminalFile is IsTerminal for an *os.File (nil → not a terminal).
func IsTerminalFile(f *os.File) bool {
	if f == nil {
		return false
	}
	return IsTerminal(f.Fd())
}

// FileForTTY returns the destination file for a writer that is a file or explicitly
// exposes its terminal destination. It does not probe the file; callers use the
// shared IsTerminalFile probe and color gate after resolving the destination.
func FileForTTY(w io.Writer) *os.File {
	if f, ok := w.(*os.File); ok {
		return f
	}
	if source, ok := w.(interface{ TerminalFile() *os.File }); ok {
		return source.TerminalFile()
	}
	return nil
}

// MakeRaw puts fd into raw terminal mode (no echo, no canonical line buffering, no
// signal-generating keystrokes) and returns a function that restores the prior state.
// Any active SuppressEcho is restored first so the raw snapshot captures the true
// original terminal attributes.
func MakeRaw(fd uintptr) (func(), error) {
	RestoreEcho()
	return makeRawFD(int(fd))
}

// SuppressEcho disables ECHO and ECHONL on fd while keeping ISIG and other
// terminal flags intact, and returns an idempotent function that restores the
// prior terminal state.
func SuppressEcho(fd uintptr) (func(), error) { return suppressEchoFD(int(fd)) }

var echoState struct {
	mu       sync.Mutex
	restores map[int]func()
}

func registerEchoRestore(fd int, restore func()) func() {
	var once sync.Once
	wrapped := func() {
		once.Do(func() {
			echoState.mu.Lock()
			if echoState.restores != nil {
				delete(echoState.restores, fd)
			}
			echoState.mu.Unlock()
			restore()
		})
	}
	echoState.mu.Lock()
	if echoState.restores == nil {
		echoState.restores = map[int]func(){}
	}
	echoState.restores[fd] = wrapped
	echoState.mu.Unlock()
	return wrapped
}

// RestoreEcho restores any terminal whose echo was suppressed by SuppressEcho.
// It is idempotent and safe to call from any goroutine (including signal
// handlers and before interactive prompts).
func RestoreEcho() {
	echoState.mu.Lock()
	var fns []func()
	for _, fn := range echoState.restores {
		fns = append(fns, fn)
	}
	echoState.mu.Unlock()
	for _, fn := range fns {
		fn()
	}
}

// Width reports the column count of the terminal on fd, or 0 when fd is not a
// terminal or the size cannot be read. A live progress line truncates to it,
// because a line that wraps cannot be redrawn in place.
func Width(fd uintptr) int {
	ws, err := unix.IoctlGetWinsize(int(fd), unix.TIOCGWINSZ)
	if err != nil || ws == nil {
		return 0
	}
	return int(ws.Col)
}

// Height reports the row count of the terminal on fd, or 0 when fd is not a
// terminal or the size cannot be read. A live progress panel uses it to budget
// per-build tail lines so the live region never scrolls past the viewport.
func Height(fd uintptr) int {
	ws, err := unix.IoctlGetWinsize(int(fd), unix.TIOCGWINSZ)
	if err != nil || ws == nil {
		return 0
	}
	return int(ws.Row)
}
