//go:build linux || darwin

package ttyproxy

// pastekey.go holds the pure state transitions of the image-paste arm
// (docs/reference/image-paste.md): matching a stdin chunk
// that is exact Ctrl+V, and tracking the session's bracketed-paste mode from
// the jail's output stream. Clipboard reading, image normalization, and paste
// store writes live in the host callback supplied via Observer.OnImagePaste;
// this package never imports internal/clipimage.

const (
	pasteByte = 0x16 // ^V
	keyV      = 118  // 'v', the unicode code point both escape forms carry

	bracketedPasteMode  = 2004
	bracketedPasteStart = "\x1b[200~"
	bracketedPasteEnd   = "\x1b[201~"

	// bpTailCap bounds the trailing bytes carried across output reads so a
	// split `CSI ? ... 2004 h/l` or `ESC c` is still observed without
	// accumulating unbounded state (docs/reference/image-paste.md#bracketed-paste-tracking-tmux-attach-and-ssh).
	bpTailCap = 16
)

// isExactPasteKey reports whether data is, in its entirety, one Ctrl+V press:
// the raw control byte 0x16, kitty's `CSI 118;<mods>[:<event>]u` (Ctrl only,
// locks masked, press or repeat), or xterm's `CSI 27;<mods>;118~` (Ctrl only).
// A Ctrl+V inside a larger chunk (including a bracketed text paste containing
// 0x16) or a key-release event never matches (docs/reference/image-paste.md#exact-single-key-chunk-matching).
func isExactPasteKey(data []byte) bool {
	if len(data) == 1 && data[0] == pasteByte {
		return true
	}
	if len(data) > 0 && data[0] == esc {
		if n, ok := matchEscapedCtrlKey(data, keyV); ok && n == len(data) {
			return true
		}
	}
	return false
}

// bracketedPasteTracker observes the jail's output stream without altering or
// delaying it and tracks whether bracketed paste (DEC private mode 2004) is
// currently enabled. Initial state is off (docs/reference/image-paste.md#bracketed-paste-tracking-tmux-attach-and-ssh).
type bracketedPasteTracker struct {
	on   bool
	tail []byte
}

func (t *bracketedPasteTracker) enabled() bool {
	return t.on
}

// feed scans data for `CSI ? <params> h` / `CSI ? <params> l` containing
// parameter 2004, and `ESC c` (full terminal reset). Incomplete candidate
// sequences at the end of data (up to bpTailCap bytes) are carried to the next
// call.
func (t *bracketedPasteTracker) feed(data []byte) {
	if len(data) == 0 {
		return
	}
	buf := data
	if len(t.tail) > 0 {
		combined := make([]byte, len(t.tail)+len(data))
		copy(combined, t.tail)
		copy(combined[len(t.tail):], data)
		buf = combined
		t.tail = t.tail[:0]
	}
	for i := 0; i < len(buf); i++ {
		if buf[i] != esc {
			continue
		}
		if i+1 == len(buf) {
			t.saveTail(buf[i:])
			return
		}
		switch buf[i+1] {
		case 'c':
			t.on = false
			i++
		case '[':
			if i+2 == len(buf) {
				t.saveTail(buf[i:])
				return
			}
			if buf[i+2] != '?' {
				continue
			}
			j := i + 3
			for j < len(buf) && ((buf[j] >= '0' && buf[j] <= '9') || buf[j] == ';') {
				j++
			}
			if j == len(buf) {
				t.saveTail(buf[i:])
				return
			}
			if buf[j] == 'h' || buf[j] == 'l' {
				if hasDecimalParam(buf[i+3:j], bracketedPasteMode) {
					t.on = buf[j] == 'h'
				}
				i = j
			}
		}
	}
}

func (t *bracketedPasteTracker) saveTail(s []byte) {
	if len(s) > bpTailCap {
		t.tail = t.tail[:0]
		return
	}
	t.tail = append(t.tail[:0], s...)
}

// hasDecimalParam reports whether want appears as one of the ';'-separated
// decimal parameter fields in params.
func hasDecimalParam(params []byte, want int) bool {
	start := 0
	for i := 0; i <= len(params); i++ {
		if i == len(params) || params[i] == ';' {
			if atoiField(string(params[start:i])) == want {
				return true
			}
			start = i + 1
		}
	}
	return false
}
