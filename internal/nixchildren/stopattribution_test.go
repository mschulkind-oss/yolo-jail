package nixchildren

import "testing"

func TestStopDoesNotCaptureAStackWithoutTestMainOptIn(t *testing.T) {
	s := newSet()
	s.stop(0, nil)
	if !s.stopping {
		t.Fatal("stop did not retain its usual effect")
	}
	if s.traceStop || len(s.firstStop) != 0 {
		t.Fatal("a set captured stop attribution without explicit opt-in")
	}
}
