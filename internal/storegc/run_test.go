package storegc

import (
	"errors"
	"testing"
	"time"
)

type fakeSched struct {
	armed []time.Duration
	clear int
}

func (f *fakeSched) Continue(d time.Duration) error { f.armed = append(f.armed, d); return nil }
func (f *fakeSched) ClearContinue() error           { f.clear++; return nil }

type harness struct {
	now     time.Time
	enabled bool
	locked  bool
	state   RunState
	sched   *fakeSched
	pass    PassFunc
	passes  int
	r       *Runner
}

func newHarness() *harness {
	h := &harness{now: time.Unix(1_700_000_000, 0), enabled: true, sched: &fakeSched{}}
	h.r = &Runner{
		C:       New(func() time.Time { return h.now }),
		Enabled: func() bool { return h.enabled },
		TryLock: func() (func(), bool) {
			if h.locked {
				return nil, false
			}
			h.locked = true
			return func() { h.locked = false }, true
		},
		Pass: func(p *Pass, cancelled func() bool) (PassResult, error) {
			h.passes++
			return h.pass(p, cancelled)
		},
		Load:  func() RunState { return h.state },
		Save:  func(s RunState) error { h.state = s; return nil },
		Sched: h.sched,
	}
	return h
}

func TestBackoffDoublesFromOneMinuteAndCapsAtFifteen(t *testing.T) {
	want := []time.Duration{time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute, 15 * time.Minute, 15 * time.Minute}
	for i, w := range want {
		if got := Backoff(i + 1); got != w {
			t.Errorf("Backoff(%d) = %s, want %s", i+1, got, w)
		}
	}
	if Backoff(0) != time.Minute || Backoff(1000) != MaxBackoff {
		t.Error("out-of-range failure counts must clamp")
	}
}

func TestReclaimableBacklogContinuesAfterOneMinute(t *testing.T) {
	h := newHarness()
	h.pass = func(*Pass, func() bool) (PassResult, error) { return PassResult{Reclaimable: true}, nil }
	out := h.r.Run()
	if !out.Ran || out.Next != time.Minute || out.Reason != "backlog" {
		t.Fatalf("outcome = %+v", out)
	}
	if len(h.sched.armed) != 1 || h.sched.armed[0] != time.Minute {
		t.Fatalf("armed = %v", h.sched.armed)
	}
	if !h.state.NextRun.Equal(h.now.Add(time.Minute)) || h.state.Reason != "backlog" {
		t.Fatalf("state = %+v", h.state)
	}
}

func TestTransientFailuresBackOffToFifteenMinutesThenReset(t *testing.T) {
	h := newHarness()
	fail := errors.New("ENOSPC")
	h.pass = func(*Pass, func() bool) (PassResult, error) { return PassResult{}, fail }
	var got []time.Duration
	for i := 0; i < 6; i++ {
		out := h.r.Run()
		if !errors.Is(out.Err, fail) {
			t.Fatalf("run %d err = %v", i, out.Err)
		}
		got = append(got, out.Next)
		h.now = h.now.Add(out.Next) // the fake clock advances to the armed continuation
	}
	want := []time.Duration{time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute, 15 * time.Minute, 15 * time.Minute}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("delays = %v, want %v", got, want)
		}
	}
	h.pass = func(*Pass, func() bool) (PassResult, error) { return PassResult{}, nil }
	if out := h.r.Run(); out.Next != 0 || h.state.Failures != 0 || h.state.Error != "" {
		t.Fatalf("success must reset backoff: %+v %+v", out, h.state)
	}
}

func TestPersistentUnknownOrProtectedRechecksHourlyNotHot(t *testing.T) {
	h := newHarness()
	h.pass = func(*Pass, func() bool) (PassResult, error) { return PassResult{Unresolved: true}, nil }
	out := h.r.Run()
	if out.Next != time.Hour || out.Reason != "recheck" {
		t.Fatalf("outcome = %+v", out)
	}
	if len(h.sched.armed) != 0 {
		t.Fatalf("an hourly recheck is the recurrence itself; armed %v", h.sched.armed)
	}
	if !h.state.NextRun.Equal(h.now.Add(time.Hour)) {
		t.Fatalf("state = %+v", h.state)
	}
}

func TestConcurrentRequestsCoalesce(t *testing.T) {
	h := newHarness()
	var inner Outcome
	h.pass = func(*Pass, func() bool) (PassResult, error) {
		inner = h.r.Run() // a second request arrives while the pass runs
		return PassResult{}, nil
	}
	h.r.Run()
	if !inner.Coalesced || inner.Ran || h.passes != 1 {
		t.Fatalf("inner = %+v, passes = %d", inner, h.passes)
	}
	if h.locked {
		t.Fatal("the pass lock was not released")
	}
}

func TestOptOutAtStartRunsNoPassAndKeepsState(t *testing.T) {
	h := newHarness()
	h.enabled = false
	h.state = RunState{Failures: 3, Reason: "retry"}
	h.pass = func(*Pass, func() bool) (PassResult, error) {
		t.Fatal("a pass ran while opted out")
		return PassResult{}, nil
	}
	out := h.r.Run()
	if !out.Disabled || h.sched.clear != 1 {
		t.Fatalf("outcome = %+v, clear = %d", out, h.sched.clear)
	}
	if h.state.Failures != 3 || h.state.Reason != "retry" {
		t.Fatalf("opt-out erased pending state: %+v", h.state)
	}
}

func TestOptOutMidPassCancelsAtASafeBoundaryAndKeepsRetirementState(t *testing.T) {
	h := newHarness()
	// the pass has two retirements; opt-out lands between them.
	completed := 0
	h.pass = func(p *Pass, cancelled func() bool) (PassResult, error) {
		for i := 0; i < 2; i++ {
			if cancelled() {
				return PassResult{Reclaimable: true}, nil // stops at the boundary; step i is untouched
			}
			completed++
			if i == 0 {
				h.enabled = false
			}
		}
		return PassResult{}, nil
	}
	out := h.r.Run()
	if !out.Cancelled || !out.Disabled || completed != 1 {
		t.Fatalf("outcome = %+v, completed = %d", out, completed)
	}
	if len(h.sched.armed) != 0 || h.sched.clear == 0 {
		t.Fatalf("no continuation may be armed after opt-out: armed %v clear %d", h.sched.armed, h.sched.clear)
	}
	// re-enabling resumes: the next pass runs and its continuation is armed.
	h.enabled = true
	h.pass = func(*Pass, func() bool) (PassResult, error) { return PassResult{Reclaimable: true}, nil }
	if out := h.r.Run(); out.Next != time.Minute {
		t.Fatalf("resume outcome = %+v", out)
	}
}

func TestPassSpendsAgainstTheBudgetOnTheInjectedClock(t *testing.T) {
	h := newHarness()
	var done []bool
	h.pass = func(p *Pass, _ func() bool) (PassResult, error) {
		done = append(done, p.Done())
		h.now = h.now.Add(h.r.C.Policy.Budget.Runtime) // the deadline passes with no sleep
		done = append(done, p.Done())
		return PassResult{}, nil
	}
	h.r.Run()
	if len(done) != 2 || done[0] || !done[1] {
		t.Fatalf("Done() sequence = %v, want [false true]", done)
	}
}

func TestStateRoundTripAndGarbage(t *testing.T) {
	s := RunState{Failures: 2, Reason: "retry", NextRun: time.Unix(5, 0).UTC()}
	b, _ := EncodeState(s)
	if got := DecodeState(b); got.Failures != 2 || got.Reason != "retry" || !got.NextRun.Equal(s.NextRun) {
		t.Fatalf("round trip = %+v", got)
	}
	if got := DecodeState([]byte("{not json")); got != (RunState{}) {
		t.Fatalf("garbage = %+v", got)
	}
}
