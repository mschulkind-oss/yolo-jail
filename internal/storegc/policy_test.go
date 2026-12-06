package storegc

import (
	"fmt"
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)

func day(n int) time.Duration { return time.Duration(n) * 24 * time.Hour }

func complete(key string, bytes int64, age time.Duration) Entry {
	return Entry{Key: key, Kind: KindComplete, Size: KnownSize(bytes), Reconstructible: true,
		LastUse: t0.Add(-age), LastUseKnown: true}
}

func retired(p Plan) map[string]Reason {
	m := map[string]Reason{}
	for _, a := range p.Actions {
		if a.Kind == ActionRetire {
			m[a.Key] = a.Reason
		}
	}
	return m
}

func TestDefaultsAreGCD3(t *testing.T) {
	p := DefaultPolicy()
	if p.HighBytes != 24*GiB || p.TargetBytes != 18*GiB || p.HighKeys != 1000 || p.TargetKeys != 750 ||
		p.UnusedWindow != day(30) || p.SupersededWindow != day(7) || p.MetadataTarget != 64*MiB ||
		p.FreeRecoveryMargin != 2*GiB ||
		p.Budget != (Budget{Runtime: 30 * time.Second, FSOps: 1000, RetirementStarts: 16}) {
		t.Fatalf("defaults drifted from GC-D3: %+v", p)
	}
}

func TestFreeThreshold(t *testing.T) {
	p := DefaultPolicy()
	for _, c := range []struct{ capacity, want int64 }{
		{20 * GiB, 2 * GiB},    // 5% = 1 GiB, floor wins
		{100 * GiB, 5 * GiB},   // 5%
		{1000 * GiB, 10 * GiB}, // ceiling
	} {
		if got := p.FreeThreshold(c.capacity); got != c.want {
			t.Errorf("capacity %d: got %d want %d", c.capacity, got, c.want)
		}
	}
}

func TestEmptyStoreIsAQuietNoOp(t *testing.T) {
	plan := PlanPass(Snapshot{}, DefaultPolicy(), t0)
	if !plan.Quiet || len(plan.Actions) != 0 || plan.Overage.Any() || plan.Pressure.Any() {
		t.Fatalf("empty store must be quiet: %+v", plan)
	}
}

func TestAgeWindowsApplyWithoutPressure(t *testing.T) {
	snap := Snapshot{Entries: []Entry{
		complete("fresh", MiB, day(1)),
		complete("old-unused", MiB, day(31)),
		func() Entry { e := complete("old-super", MiB, day(8)); e.Superseded = true; return e }(),
		func() Entry { e := complete("new-super", MiB, day(2)); e.Superseded = true; return e }(),
		complete("mid", MiB, day(20)),
	}}
	got := retired(PlanPass(snap, DefaultPolicy(), t0))
	if len(got) != 2 || got["old-unused"] != ReasonUnused || got["old-super"] != ReasonSuperseded {
		t.Fatalf("got %v", got)
	}
}

func TestPolicyOrdering(t *testing.T) {
	super := complete("super", MiB, day(9))
	super.Superseded = true
	snap := Snapshot{Entries: []Entry{
		complete("winner", MiB, day(60)),
		super,
		{Key: "dead", Kind: KindStaging, Size: KnownSize(MiB), DeadProven: true},
		{Key: "live-staging", Kind: KindStaging, Size: KnownSize(MiB)},
		{Key: "backlog", Kind: KindBacklog, Authorized: true, Size: KnownSize(MiB)},
	}}
	var order []string
	for _, a := range PlanPass(snap, DefaultPolicy(), t0).Actions {
		order = append(order, a.Key)
	}
	want := []string{"backlog", "dead", "super", "winner"}
	if fmt.Sprint(order) != fmt.Sprint(want) {
		t.Fatalf("order %v want %v", order, want)
	}
}

func TestPressureOverridesWindowsButNeverProtection(t *testing.T) {
	p := DefaultPolicy()
	p.HighBytes, p.TargetBytes = 10*MiB, 4*MiB
	pinned := complete("pinned", 3*MiB, day(90))
	pinned.Pinned = true
	prot := complete("protected", 3*MiB, day(90))
	prot.Protected = true
	unknownUse := complete("unknown-use", 3*MiB, 0)
	unknownUse.LastUseKnown = false
	notRegen := complete("not-regen", 3*MiB, day(90))
	notRegen.Reconstructible = false
	snap := Snapshot{Entries: []Entry{
		pinned, prot, unknownUse, notRegen,
		complete("a", 2*MiB, day(3)), complete("b", 2*MiB, day(2)), complete("c", 2*MiB, day(1)),
	}}
	plan := PlanPass(snap, p, t0)
	got := retired(plan)
	for _, k := range []string{"pinned", "protected", "unknown-use", "not-regen"} {
		if _, ok := got[k]; ok {
			t.Errorf("%s retired under pressure", k)
		}
	}
	if !plan.Pressure.Bytes || got["a"] != ReasonPressure || got["b"] != ReasonPressure {
		t.Fatalf("pressure should take least-used young entries first: %v", got)
	}
	// 18 MiB -> stops once at or under the 4 MiB target is impossible (12 MiB retained);
	// it retires everything eligible and reports the overage.
	if got["c"] != ReasonPressure || !plan.Overage.Bytes {
		t.Fatalf("all eligible taken and overage reported: %v %+v", got, plan.Overage)
	}
}

func TestPressureStopsAtTarget(t *testing.T) {
	p := DefaultPolicy()
	p.HighBytes, p.TargetBytes = 10*MiB, 6*MiB
	var es []Entry
	for i := 0; i < 6; i++ {
		es = append(es, complete(fmt.Sprintf("k%d", i), 2*MiB, day(i+1)))
	}
	got := retired(PlanPass(Snapshot{Entries: es}, p, t0))
	// 12 MiB total, target 6: exactly three go, the least recently used.
	if len(got) != 3 || got["k5"] == "" || got["k4"] == "" || got["k3"] == "" {
		t.Fatalf("got %v", got)
	}
}

func TestFreeSpacePressureTargetsBestEffortMargin(t *testing.T) {
	p := DefaultPolicy()
	snap := Snapshot{Free: FreeSpace{Known: true, Capacity: 100 * GiB, Available: 4 * GiB}}
	for i := 0; i < 6; i++ {
		snap.Entries = append(snap.Entries, complete(fmt.Sprintf("k%d", i), GiB, day(i+1)))
	}
	plan := PlanPass(snap, p, t0)
	// threshold 5 GiB, +2 GiB margin => want 3 GiB freed.
	if !plan.Pressure.FreeSpace || len(retired(plan)) != 3 {
		t.Fatalf("got %v pressure %+v", retired(plan), plan.Pressure)
	}
}

func TestKeyCountPressureCountsSharedKeysOnce(t *testing.T) {
	p := DefaultPolicy()
	p.HighKeys, p.TargetKeys = 4, 2
	var es []Entry
	for i := 0; i < 4; i++ {
		es = append(es, complete(fmt.Sprintf("k%d", i), 1, day(i+1)))
	}
	// A second identity naming k0 must not push 4 keys over HIGH.
	es = append(es, complete("k0", 1, day(1)))
	if plan := PlanPass(Snapshot{Entries: es}, p, t0); plan.Pressure.Keys || len(plan.Actions) != 0 {
		t.Fatalf("shared key counted twice: %+v", plan)
	}
	es = append(es, complete("k4", 1, day(5)))
	if got := retired(PlanPass(Snapshot{Entries: es}, p, t0)); len(got) != 3 {
		t.Fatalf("5 keys > high 4, target 2 => 3 retired, got %v", got)
	}
}

func TestSharedKeyStaysProtectedIfAnyIdentityNeedsIt(t *testing.T) {
	a := complete("k", MiB, day(90))
	b := complete("k", MiB, day(90))
	b.Protected = true
	if got := retired(PlanPass(Snapshot{Entries: []Entry{a, b}}, DefaultPolicy(), t0)); len(got) != 0 {
		t.Fatalf("protected by one identity, retired: %v", got)
	}
}

func TestThousandsOfChangingCompatibilityIdentitiesConverge(t *testing.T) {
	// Each identity's computed winner is a distinct key. Without durable pins none is a
	// perpetual pin: repeated passes drive the store under the key cap.
	p := DefaultPolicy()
	var es []Entry
	for i := 0; i < 5000; i++ {
		es = append(es, complete(fmt.Sprintf("w%04d", i), MiB, time.Duration(5000-i)*time.Hour))
	}
	es = append(es, func() Entry { e := complete("pinned", MiB, day(500)); e.Pinned = true; return e }())
	live := map[string]Entry{}
	for _, e := range es {
		live[e.Key] = e
	}
	for pass := 0; pass < 400 && len(live) > p.TargetKeys+1; pass++ {
		var snap Snapshot
		for _, e := range live {
			snap.Entries = append(snap.Entries, e)
		}
		plan := PlanPass(snap, p, t0)
		if len(plan.Actions) > p.Budget.RetirementStarts {
			t.Fatalf("pass exceeded retirement starts: %d", len(plan.Actions))
		}
		for _, a := range plan.Actions {
			delete(live, a.Key)
		}
	}
	if len(live) > p.TargetKeys+1 {
		t.Fatalf("store did not converge: %d keys", len(live))
	}
	if _, ok := live["pinned"]; !ok {
		t.Fatal("durable pin was retired")
	}
	// The 750 survivors are the most recently used ones.
	if _, ok := live["w4999"]; !ok {
		t.Fatal("most recently used capture was retired")
	}
}

func TestBudgetLimits(t *testing.T) {
	p := DefaultPolicy()
	var es []Entry
	for i := 0; i < 40; i++ {
		es = append(es, complete(fmt.Sprintf("k%02d", i), MiB, day(60+i)))
	}
	plan := PlanPass(Snapshot{Entries: es}, p, t0)
	if len(plan.Actions) != 16 || plan.Deferred != 24 {
		t.Fatalf("starts: %d deferred %d", len(plan.Actions), plan.Deferred)
	}
	if !plan.Deadline.Equal(t0.Add(30 * time.Second)) {
		t.Fatalf("deadline %v", plan.Deadline)
	}
	p.Budget.FSOps = 25
	for i := range es {
		es[i].FSOps = 10
	}
	if plan := PlanPass(Snapshot{Entries: es}, p, t0); len(plan.Actions) != 2 {
		t.Fatalf("fs ops bound: %d", len(plan.Actions))
	}
	// An object costlier than the whole op budget still runs first, so it is never skipped forever.
	es[0].FSOps = 5000
	if plan := PlanPass(Snapshot{Entries: es[:1]}, p, t0); len(plan.Actions) != 1 {
		t.Fatalf("oversized object skipped: %d", len(plan.Actions))
	}
}

func TestPassTracksInjectedClock(t *testing.T) {
	now := t0
	c := New(func() time.Time { return now })
	pass := c.NewPass()
	if pass.Done() {
		t.Fatal("fresh pass is done")
	}
	now = now.Add(30 * time.Second)
	if !pass.Done() {
		t.Fatal("deadline not honored")
	}
	pass = c.NewPass()
	pass.Spend(1000, false)
	if !pass.Done() {
		t.Fatal("fs op limit not honored")
	}
	pass = c.NewPass()
	for i := 0; i < 16; i++ {
		pass.Spend(1, true)
	}
	if !pass.Done() {
		t.Fatal("retirement start limit not honored")
	}
}

func TestUnknownSizeRetireIsNotCountedAsFreed(t *testing.T) {
	p := DefaultPolicy()
	p.HighBytes, p.TargetBytes = 5*MiB, 1*MiB
	unknown := complete("unknown", 0, day(3))
	unknown.Size = UnknownSize()
	snap := Snapshot{Entries: []Entry{unknown, complete("known", 6*MiB, day(2))}}
	plan := PlanPass(snap, p, t0)
	got := retired(plan)
	if got["known"] == "" || got["unknown"] == "" {
		t.Fatalf("got %v", got)
	}
	for _, a := range plan.Actions {
		if a.Key == "unknown" && a.Bytes != 0 {
			t.Fatal("unknown size reported as freed bytes")
		}
	}
}

func TestOverageBreakdownCountsEachCategoryWithoutOverlap(t *testing.T) {
	p := DefaultPolicy()
	p.HighBytes = 10 * MiB

	pinned := complete("pinned", 3*MiB, day(1))
	pinned.Pinned = true
	pinned.Protected = true // also protected; must count once under pinned

	obl := complete("obl", 4*MiB, day(1))
	obl.Protected = true
	obl.LastUseKnown = false // also unknown-use; must count once under obligations

	unknownUse := complete("unknown-use", 5*MiB, 0)
	unknownUse.LastUseKnown = false

	legacy := Entry{Key: "legacy", Kind: KindLegacy, Size: KnownSize(2 * MiB)}
	staging := Entry{Key: "staging", Kind: KindStaging, Size: KnownSize(MiB)}
	eligible := complete("eligible", 10*MiB, day(1))

	o := overage([]Entry{pinned, obl, unknownUse, legacy, staging, eligible}, p)
	if !o.Bytes || o.Keys {
		t.Fatalf("expected byte overage only: %+v", o)
	}
	if o.RetainedBytes != 15*MiB || o.RetainedKeys != 3 {
		t.Fatalf("retained = %d bytes / %d keys, want %d / 3: %+v", o.RetainedBytes, o.RetainedKeys, 15*MiB, o)
	}
	if o.PinnedBytes != 3*MiB || o.PinnedKeys != 1 {
		t.Fatalf("pinned = %d / %d: %+v", o.PinnedBytes, o.PinnedKeys, o)
	}
	if o.ObligationBytes != 5*MiB || o.ObligationKeys != 1 {
		t.Fatalf("obligations = %d / %d: %+v", o.ObligationBytes, o.ObligationKeys, o)
	}
	if o.LegacyBytes != 2*MiB || o.LegacyKeys != 1 {
		t.Fatalf("legacy = %d / %d: %+v", o.LegacyBytes, o.LegacyKeys, o)
	}
	if o.UnknownUseBytes != 5*MiB || o.UnknownUseKeys != 1 {
		t.Fatalf("unknown-use = %d / %d: %+v", o.UnknownUseBytes, o.UnknownUseKeys, o)
	}
}
