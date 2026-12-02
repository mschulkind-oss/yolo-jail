//go:build linux || darwin

package ttyproxy

import (
	"bytes"
	"os/exec"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestIsExactPasteKey(t *testing.T) {
	cases := []struct {
		name string
		in   []byte
		want bool
	}{
		{"raw ctrl-v", []byte{0x16}, true},
		{"kitty press", []byte("\x1b[118;5u"), true},
		{"kitty explicit press", []byte("\x1b[118;5:1u"), true},
		{"kitty repeat", []byte("\x1b[118;5:2u"), true},
		{"kitty numlock", []byte("\x1b[118;133u"), true},
		{"kitty capslock", []byte("\x1b[118;69u"), true},
		{"kitty release rejected", []byte("\x1b[118;5:3u"), false},
		{"kitty ctrl-shift-v rejected", []byte("\x1b[118;6u"), false},
		{"kitty ctrl-alt-v rejected", []byte("\x1b[118;7u"), false},
		{"kitty bare v rejected", []byte("\x1b[118u"), false},
		{"xterm modifyOtherKeys", []byte("\x1b[27;5;118~"), true},
		{"xterm ctrl-shift-v rejected", []byte("\x1b[27;6;118~"), false},
		{"ctrl-v inside larger chunk", []byte{'a', 0x16}, false},
		{"ctrl-v followed by byte", []byte{0x16, 'b'}, false},
		{"kitty followed by byte", []byte("\x1b[118;5ux"), false},
		{"bracketed text paste holding 0x16", []byte("\x1b[200~\x16\x1b[201~"), false},
		{"ctrl-z not paste", []byte{0x1a}, false},
		{"kitty ctrl-z not paste", []byte("\x1b[122;5u"), false},
		{"empty", nil, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isExactPasteKey(tc.in); got != tc.want {
				t.Errorf("isExactPasteKey(%q) = %v, want %v", tc.in, got, tc.want)
			}
		})
	}
}

func TestBracketedPasteTracker(t *testing.T) {
	t.Run("basic transitions and reset", func(t *testing.T) {
		var tr bracketedPasteTracker
		if tr.enabled() {
			t.Fatal("initial state should be off")
		}
		tr.feed([]byte("hello \x1b[?2004h world"))
		if !tr.enabled() {
			t.Fatal("expected enabled after CSI ? 2004 h")
		}
		tr.feed([]byte("\x1b[?2004l"))
		if tr.enabled() {
			t.Fatal("expected disabled after CSI ? 2004 l")
		}
		tr.feed([]byte("\x1b[?1004;2004;25h"))
		if !tr.enabled() {
			t.Fatal("expected enabled after multi-param CSI ? 1004;2004;25 h")
		}
		tr.feed([]byte("\x1bc"))
		if tr.enabled() {
			t.Fatal("expected disabled after ESC c full reset")
		}
		tr.feed([]byte("\x1b[?2004h"))
		tr.feed([]byte("\x1b[?25l"))
		if !tr.enabled() {
			t.Fatal("unrelated mode 25 l must not clear bracketed paste")
		}
		tr.feed([]byte("\x1b[?25;2004l"))
		if tr.enabled() {
			t.Fatal("expected disabled after multi-param CSI ? 25;2004 l")
		}
	})

	t.Run("split across reads at every byte boundary", func(t *testing.T) {
		seq := []byte("\x1b[?2004h")
		for split := 1; split < len(seq); split++ {
			var tr bracketedPasteTracker
			tr.feed(seq[:split])
			if tr.enabled() {
				t.Fatalf("split %d: enabled before sequence completed", split)
			}
			tr.feed(seq[split:])
			if !tr.enabled() {
				t.Fatalf("split %d: not enabled after sequence completed", split)
			}
		}
		reset := []byte("\x1bc")
		var tr bracketedPasteTracker
		tr.feed([]byte("\x1b[?2004h"))
		tr.feed(reset[:1])
		if !tr.enabled() {
			t.Fatal("ESC alone should not reset")
		}
		tr.feed(reset[1:])
		if tr.enabled() {
			t.Fatal("split ESC c did not reset")
		}
	})
}

// pastePumpHarness drives proxyLoop over socketpairs so tests feed exact
// output and input chunks without pty line-discipline coalescing.
type pastePumpHarness struct {
	t        *testing.T
	stdinW   int
	jailFD   int
	outR     int
	exitedCh chan int
	done     chan struct{}
	rc       int
	err      error
}

func socketpairCLOEXEC() ([2]int, error) {
	fds, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM, 0)
	if err != nil {
		return fds, err
	}
	unix.CloseOnExec(fds[0])
	unix.CloseOnExec(fds[1])
	return fds, nil
}

func startPastePump(t *testing.T, onPaste func() (string, bool)) *pastePumpHarness {
	t.Helper()
	stdinPair, err := socketpairCLOEXEC()
	if err != nil {
		t.Fatal(err)
	}
	masterPair, err := socketpairCLOEXEC()
	if err != nil {
		_ = unix.Close(stdinPair[0])
		_ = unix.Close(stdinPair[1])
		t.Fatal(err)
	}
	outPair, err := socketpairCLOEXEC()
	if err != nil {
		_ = unix.Close(stdinPair[0])
		_ = unix.Close(stdinPair[1])
		_ = unix.Close(masterPair[0])
		_ = unix.Close(masterPair[1])
		t.Fatal(err)
	}
	h := &pastePumpHarness{
		t:        t,
		stdinW:   stdinPair[1],
		jailFD:   masterPair[1],
		outR:     outPair[0],
		exitedCh: make(chan int, 1),
		done:     make(chan struct{}),
	}
	obs := Observer{
		outputSink:   &outputSink{fd: outPair[1]},
		OnImagePaste: onPaste,
	}
	go func() {
		defer close(h.done)
		h.rc, h.err = proxyLoop(stdinPair[0], masterPair[0], &exec.Cmd{}, nil, obs, h.exitedCh)
	}()
	t.Cleanup(func() {
		select {
		case h.exitedCh <- 0:
		default:
		}
		_ = unix.Close(h.jailFD)
		_ = unix.Close(h.stdinW)
		<-h.done
		_ = unix.Close(stdinPair[0])
		_ = unix.Close(masterPair[0])
		_ = unix.Close(outPair[0])
		_ = unix.Close(outPair[1])
	})
	return h
}

func (h *pastePumpHarness) writeJailOutput(b []byte) {
	h.t.Helper()
	if _, err := unix.Write(h.jailFD, b); err != nil {
		h.t.Fatalf("write jail output: %v", err)
	}
}

func (h *pastePumpHarness) readHostOutput(want int) []byte {
	h.t.Helper()
	var out []byte
	buf := make([]byte, 4096)
	deadline := time.Now().Add(5 * time.Second)
	for len(out) < want {
		rem := int(time.Until(deadline).Milliseconds())
		if rem <= 0 {
			h.t.Fatalf("timed out waiting for %d host output bytes, got %q", want, out)
		}
		fds := []unix.PollFd{{Fd: int32(h.outR), Events: unix.POLLIN}}
		n, err := unix.Poll(fds, rem)
		if err != nil || n == 0 {
			continue
		}
		r, err := unix.Read(h.outR, buf)
		if err != nil {
			h.t.Fatalf("read host output: %v", err)
		}
		out = append(out, buf[:r]...)
	}
	return out
}

func (h *pastePumpHarness) writeHostInput(b []byte) {
	h.t.Helper()
	if _, err := unix.Write(h.stdinW, b); err != nil {
		h.t.Fatalf("write host input: %v", err)
	}
}

func (h *pastePumpHarness) readJailInput(want int) []byte {
	h.t.Helper()
	var out []byte
	buf := make([]byte, 4096)
	deadline := time.Now().Add(5 * time.Second)
	for len(out) < want {
		rem := int(time.Until(deadline).Milliseconds())
		if rem <= 0 {
			h.t.Fatalf("timed out waiting for %d jail input bytes, got %q", want, out)
		}
		fds := []unix.PollFd{{Fd: int32(h.jailFD), Events: unix.POLLIN}}
		n, err := unix.Poll(fds, rem)
		if err != nil || n == 0 {
			continue
		}
		r, err := unix.Read(h.jailFD, buf)
		if err != nil {
			h.t.Fatalf("read jail input: %v", err)
		}
		out = append(out, buf[:r]...)
	}
	return out
}

func TestPasteArmPumpBehavior(t *testing.T) {
	var calls atomic.Int32
	var mu sync.Mutex
	nextPath := "/workspace/.yolo/paste/20261202T120000Z-deadbeef.png"
	nextOK := true

	h := startPastePump(t, func() (string, bool) {
		calls.Add(1)
		mu.Lock()
		defer mu.Unlock()
		return nextPath, nextOK
	})

	// 1. Bracketed paste is initially off: lone Ctrl+V is forwarded and callback is NOT called.
	h.writeHostInput([]byte{0x16})
	if got := h.readJailInput(1); !bytes.Equal(got, []byte{0x16}) {
		t.Fatalf("bp off: jail got %q, want 0x16", got)
	}
	if calls.Load() != 0 {
		t.Fatalf("bp off: callback called %d times, want 0", calls.Load())
	}

	// 2. Split CSI ? 2004 h across two output reads enables bracketed paste.
	h.writeJailOutput([]byte("\x1b[?20"))
	h.readHostOutput(len("\x1b[?20"))
	h.writeJailOutput([]byte("04h"))
	h.readHostOutput(len("04h"))

	// 3. Lone Ctrl+V with bracketed paste on invokes callback and injects bracketed path.
	h.writeHostInput([]byte{0x16})
	wantPaste := "\x1b[200~/workspace/.yolo/paste/20261202T120000Z-deadbeef.png\x1b[201~"
	if got := h.readJailInput(len(wantPaste)); string(got) != wantPaste {
		t.Fatalf("bp on: jail got %q, want %q", got, wantPaste)
	}
	if calls.Load() != 1 {
		t.Fatalf("bp on: callback called %d times, want 1", calls.Load())
	}

	// 4. Ctrl+V inside a larger chunk, bracketed text paste holding 0x16, and release event
	// are all forwarded verbatim without calling the callback.
	for _, raw := range [][]byte{
		{'a', 0x16},
		[]byte("\x1b[200~\x16\x1b[201~"),
		[]byte("\x1b[118;5:3u"),
	} {
		h.writeHostInput(raw)
		if got := h.readJailInput(len(raw)); !bytes.Equal(got, raw) {
			t.Fatalf("non-exact %q: jail got %q", raw, got)
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("non-exact chunks triggered callback: calls = %d, want 1", calls.Load())
	}

	// 5. Callback returning ok=false forwards the original kitty Ctrl+V unchanged.
	mu.Lock()
	nextPath, nextOK = "", false
	mu.Unlock()
	kittyCtrlV := []byte("\x1b[118;5u")
	h.writeHostInput(kittyCtrlV)
	if got := h.readJailInput(len(kittyCtrlV)); !bytes.Equal(got, kittyCtrlV) {
		t.Fatalf("fallback: jail got %q, want %q", got, kittyCtrlV)
	}
	if calls.Load() != 2 {
		t.Fatalf("fallback: calls = %d, want 2", calls.Load())
	}

	// 6. Disabling bracketed paste stops interception again.
	h.writeJailOutput([]byte("\x1b[?2004l"))
	h.readHostOutput(len("\x1b[?2004l"))
	h.writeHostInput([]byte{0x16})
	if got := h.readJailInput(1); !bytes.Equal(got, []byte{0x16}) {
		t.Fatalf("after bp off: jail got %q, want 0x16", got)
	}
	if calls.Load() != 2 {
		t.Fatalf("after bp off: calls = %d, want 2", calls.Load())
	}
}

// TestPasteArmKeepsOutputFlowingAndOrdersQueuedInput verifies §3 step 3 and §8.4:
// while a paste callback is running, jail output still flows to the host, and
// subsequent input (including a second Ctrl+V) is held and delivered in order.
func TestPasteArmKeepsOutputFlowingAndOrdersQueuedInput(t *testing.T) {
	started := make(chan int, 2)
	releaseFirst := make(chan struct{})
	var count atomic.Int32

	h := startPastePump(t, func() (string, bool) {
		n := int(count.Add(1))
		started <- n
		if n == 1 {
			<-releaseFirst
			return "/workspace/.yolo/paste/first.png", true
		}
		return "/workspace/.yolo/paste/second.png", true
	})

	h.writeJailOutput([]byte("\x1b[?2004h"))
	h.readHostOutput(len("\x1b[?2004h"))

	// Trigger first paste and wait for callback to start.
	h.writeHostInput([]byte{0x16})
	select {
	case n := <-started:
		if n != 1 {
			t.Fatalf("first paste n = %d", n)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("first paste callback did not start")
	}

	// While first paste is blocked, jail output MUST keep flowing.
	h.writeJailOutput([]byte("still-alive"))
	if got := h.readHostOutput(len("still-alive")); string(got) != "still-alive" {
		t.Fatalf("host output while paste in flight = %q, want still-alive", got)
	}

	// Type 'x' and then a second Ctrl+V while the first paste is still in flight.
	h.writeHostInput([]byte("x"))
	// Release first paste; 'x' must arrive AFTER first.png and BEFORE second.png.
	close(releaseFirst)

	wantFirst := "\x1b[200~/workspace/.yolo/paste/first.png\x1b[201~x"
	if got := h.readJailInput(len(wantFirst)); string(got) != wantFirst {
		t.Fatalf("ordered delivery = %q, want %q", got, wantFirst)
	}

	// Now send a second Ctrl+V to verify the arm is ready again.
	h.writeHostInput([]byte{0x16})
	wantSecond := "\x1b[200~/workspace/.yolo/paste/second.png\x1b[201~"
	if got := h.readJailInput(len(wantSecond)); string(got) != wantSecond {
		t.Fatalf("second paste = %q, want %q", got, wantSecond)
	}
}
