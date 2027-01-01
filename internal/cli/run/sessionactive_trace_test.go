package run

import "testing"

// TestAttachEmitsSessionActiveAndDispatch pins that a real attach, driven through the run entry,
// records the session's lifetime span (session.active) and the dispatch span, and that each closes.
func TestAttachEmitsSessionActiveAndDispatch(t *testing.T) {
	got := traceOneAttach(t, t.TempDir(), nil)
	for _, name := range []string{"session.active", "process.dispatch"} {
		if got.starts[name] != got.ends[name] || got.starts[name] == 0 {
			t.Errorf("%s: starts=%d ends=%d, want a closed span", name, got.starts[name], got.ends[name])
		}
	}
}
