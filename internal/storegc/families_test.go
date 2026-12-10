package storegc

import (
	"testing"
	"time"
)

func lockOf(ok bool, released *bool) PassLock {
	return PassLockFunc(func() (func(), bool) {
		return func() { *released = true }, ok
	})
}

func newTestCoordinator() *Coordinator {
	now := time.Unix(1_000_000, 0)
	return New(func() time.Time { return now })
}

func TestAnUnknownFamilyVetoesOnlyItself(t *testing.T) {
	var ran []Family
	mk := func(f Family, v Verdict) Authority {
		return FuncAuthority{Of: f, Fn: func(*Pass) Result {
			ran = append(ran, f)
			return Result{Verdict: v, Reason: "test"}
		}}
	}
	var released bool
	rep := newTestCoordinator().Maintain(lockOf(true, &released), []Authority{
		mk(FamilyImages, VerdictUnknown), // runtime query failed
		mk(FamilyCaptures, VerdictDone),
		mk(FamilyGenerations, VerdictUnknown), // process table unreadable
		mk(FamilyEmbeddedTrees, VerdictDone),
	})
	if rep.Deferred || !released {
		t.Fatalf("deferred=%v released=%v", rep.Deferred, released)
	}
	if len(ran) != 4 {
		t.Fatalf("an unknown family stopped the others: ran %v", ran)
	}
	got := map[Family]Verdict{}
	for _, r := range rep.Results {
		got[r.Family] = r.Verdict
	}
	if got[FamilyImages] != VerdictUnknown || got[FamilyGenerations] != VerdictUnknown ||
		got[FamilyCaptures] != VerdictDone || got[FamilyEmbeddedTrees] != VerdictDone {
		t.Fatalf("verdicts = %v", got)
	}
}

func TestAPanickingFamilyIsIsolated(t *testing.T) {
	var ran bool
	rep := newTestCoordinator().Maintain(lockOf(true, new(bool)), []Authority{
		FuncAuthority{Of: FamilyImages, Fn: func(*Pass) Result { panic("boom") }},
		FuncAuthority{Of: FamilyCaptures, Fn: func(*Pass) Result { ran = true; return Result{} }},
	})
	if !ran || rep.Results[0].Verdict != VerdictFailed || rep.Results[1].Verdict != VerdictDone {
		t.Fatalf("ran=%v results=%+v", ran, rep.Results)
	}
}

func TestABusyPassLockDefersWithoutRunningAnything(t *testing.T) {
	var ran bool
	var released bool
	rep := newTestCoordinator().Maintain(lockOf(false, &released), []Authority{
		FuncAuthority{Of: FamilyCaptures, Fn: func(*Pass) Result { ran = true; return Result{} }},
	})
	if !rep.Deferred || ran || len(rep.Results) != 0 {
		t.Fatalf("busy lock must defer cleanly: %+v ran=%v", rep, ran)
	}
	if released {
		t.Fatal("a lock that was never taken must not be released")
	}
}

func TestASpentPassBudgetSkipsLaterFamilies(t *testing.T) {
	c := newTestCoordinator()
	c.Policy.Budget.FSOps = 5
	var second bool
	rep := c.Maintain(lockOf(true, new(bool)), []Authority{
		FuncAuthority{Of: FamilyCaptures, Fn: func(p *Pass) Result { p.Spend(5, false); return Result{} }},
		FuncAuthority{Of: FamilyEmbeddedTrees, Fn: func(*Pass) Result { second = true; return Result{} }},
	})
	if second || rep.Results[1].Verdict != VerdictSkipped {
		t.Fatalf("second ran=%v results=%+v", second, rep.Results)
	}
}

func TestASpentRuntimeBudgetSkipsLaterFamilies(t *testing.T) {
	now := time.Unix(1_000_000, 0)
	c := New(func() time.Time { return now })
	c.Policy.Budget.Runtime = time.Second
	var second bool
	rep := c.Maintain(lockOf(true, new(bool)), []Authority{
		FuncAuthority{Of: FamilyCaptures, Fn: func(p *Pass) Result {
			now = now.Add(2 * time.Second)
			return Result{}
		}},
		FuncAuthority{Of: FamilyEmbeddedTrees, Fn: func(*Pass) Result { second = true; return Result{} }},
	})
	if second || rep.Results[1].Verdict != VerdictSkipped {
		t.Fatalf("second ran=%v results=%+v", second, rep.Results)
	}
}

// scheduler captures what the Coalescer asks to run, so tests wait on the event, not a clock.
type scheduler struct {
	delays []time.Duration
	fns    []func()
}

func (s *scheduler) schedule(d time.Duration, f func()) {
	s.delays = append(s.delays, d)
	s.fns = append(s.fns, f)
}

func TestProducerEventsCoalesceIntoOneRequestPerWindow(t *testing.T) {
	s := &scheduler{}
	runs := 0
	c := &Coalescer{Schedule: s.schedule, Run: func() { runs++ }}
	if !c.Notify(EventPublication) {
		t.Fatal("first event must schedule a request")
	}
	if c.Notify(EventReferenceRelease) || c.Notify(EventPublication) {
		t.Fatal("events inside the window must join the pending request")
	}
	if len(s.fns) != 1 || s.delays[0] != time.Minute {
		t.Fatalf("scheduled %v, want one request after 1m", s.delays)
	}
	s.fns[0]()
	if runs != 1 {
		t.Fatalf("runs = %d, want 1", runs)
	}
	if !c.Notify(EventPublication) || len(s.fns) != 2 {
		t.Fatal("a new window must schedule a new request")
	}
}

func TestLaunchExitCountsOnlyWithKnownGoneEvidence(t *testing.T) {
	s := &scheduler{}
	c := &Coalescer{Schedule: s.schedule, Run: func() {}}
	if c.NotifyLaunchExit(false) || len(s.fns) != 0 {
		t.Fatal("a launch exit without known-gone evidence must not request a pass")
	}
	if !c.NotifyLaunchExit(true) || len(s.fns) != 1 {
		t.Fatal("known-gone launch exit must request a pass")
	}
}
