package capture

import (
	"bytes"
	"io/fs"
	"os"
	"strings"
	"syscall"
	"testing"
)

// TestCopySinkFlushesOneSummaryForSeveralCopiedCaptures pins the launch's copy disclosure: two
// cross-filesystem materializes into one sink print no per-capture COPIED line and exactly one
// summary line on Flush, and a sink with nothing copied prints nothing.
func TestCopySinkFlushesOneSummaryForSeveralCopiedCaptures(t *testing.T) {
	restore := forceChain(t,
		func(src, dst string, perm fs.FileMode) error { return errCloneUnsupported },
		func(src, dst string) error {
			return &os.LinkError{Op: "link", Old: src, New: dst, Err: syscall.EXDEV}
		})
	defer restore()

	sink := &CopySink{}
	var errw bytes.Buffer
	for range 2 {
		home := t.TempDir()
		_, entry := entryFixture(t, home, Platform(), nil)
		if _, err := Materialize(MaterializeOptions{Entry: entry, Home: home, Stderr: &errw, Sink: sink}); err != nil {
			t.Fatalf("materialize: %v", err)
		}
	}
	if errw.Len() != 0 {
		t.Errorf("a sharing materialize wrote its own line, want none:\n%s", errw.String())
	}

	var out bytes.Buffer
	sink.Flush(&out)
	if n := strings.Count(out.String(), "\n"); n != 1 {
		t.Errorf("flush wrote %d lines, want exactly 1:\n%s", n, out.String())
	}
	if !strings.Contains(out.String(), "2 capture(s) copied across filesystems into 2 home(s)") {
		t.Errorf("summary names the wrong counts:\n%s", out.String())
	}

	var again bytes.Buffer
	sink.Flush(&again)
	if again.Len() != 0 {
		t.Errorf("a second flush wrote %q, want nothing", again.String())
	}
}
