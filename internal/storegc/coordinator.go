package storegc

import "time"

// Clock is the injected time source; the coordinator never reads the wall clock.
type Clock func() time.Time

// Coordinator plans passes under a policy and an injected clock.
type Coordinator struct {
	Policy Policy
	Now    Clock
}

// New returns a coordinator with the GC-D3 defaults.
func New(now Clock) *Coordinator { return &Coordinator{Policy: DefaultPolicy(), Now: now} }

// Plan plans one bounded pass.
func (c *Coordinator) Plan(snap Snapshot) Plan { return PlanPass(snap, c.Policy, c.Now()) }

// Admit evaluates an admission against the snapshot.
func (c *Coordinator) Admit(snap Snapshot, req Request) Decision {
	return Admit(snap, c.Policy, req)
}

// Pass tracks one pass's spending against its budget as the effectful shell executes a
// plan. It reads the injected clock, never sleeps.
type Pass struct {
	budget   Budget
	now      Clock
	deadline time.Time
	ops      int
	starts   int
}

// NewPass starts a pass at the clock's current time.
func (c *Coordinator) NewPass() *Pass {
	return &Pass{budget: c.Policy.Budget, now: c.Now, deadline: c.Now().Add(c.Policy.Budget.Runtime)}
}

// Spend records filesystem operations; retire marks the start of a retirement.
func (p *Pass) Spend(ops int, retire bool) {
	p.ops += ops
	if retire {
		p.starts++
	}
}

// Done reports whether the pass has used up any of its three limits.
func (p *Pass) Done() bool {
	return !p.now().Before(p.deadline) || p.ops >= p.budget.FSOps || p.starts >= p.budget.RetirementStarts
}

// Deadline is the wall-clock instant the pass's runtime budget ends, for a step that runs its own
// bounded walk and must not outlive the pass.
func (p *Pass) Deadline() time.Time { return p.deadline }
