package storegc

import (
	"fmt"
	"sync"
	"time"
)

// Family names one store family whose authority owns the effectful half of
// maintenance (docs/design/automatic-store-gc.md "Coordinator and family authority").
// Managed in-jail Nix roots, host Nix, non-owned tool caches, credentials, agent state,
// workspace worktrees and adoption archives are deliberately NOT families here: they keep
// their separate authority or are excluded from automatic deletion.
type Family string

const (
	FamilyCaptures      Family = "captures"
	FamilyImages        Family = "runtime-images"
	FamilyImageRoots    Family = "image-gc-roots"
	FamilyGenerations   Family = "flake-generations"
	FamilyEmbeddedTrees Family = "embedded-pack-trees"
	FamilyPackTrees     Family = "pack-trees"
	FamilyStagedPacks   Family = "staged-packs"
	FamilyHostFloor     Family = "host-floor"
	FamilyHostTrees     Family = "host-trees"
	FamilySkillImports  Family = "skill-imports"
	// FamilyClasses is the legacy debounced housekeeping classes (caches, logs, pastes,
	// per-jail state) the slot ran before the coordinator existed. They keep their own
	// per-class guards and debounce stamps.
	FamilyClasses Family = "housekeeping-classes"
)

// Verdict is one family's outcome in a pass.
type Verdict int

const (
	// VerdictDone means the family ran to the end of its work.
	VerdictDone Verdict = iota
	// VerdictUnknown means the family could not prove safety (a failed runtime or process
	// query, an unreadable record) and retained everything (P1). It vetoes only itself.
	VerdictUnknown
	// VerdictSkipped means the family had nothing due, or the pass budget ran out first.
	VerdictSkipped
	// VerdictFailed means the family's own backend failed.
	VerdictFailed
)

func (v Verdict) String() string {
	switch v {
	case VerdictDone:
		return "done"
	case VerdictUnknown:
		return "unknown"
	case VerdictSkipped:
		return "skipped"
	case VerdictFailed:
		return "failed"
	}
	return "invalid"
}

// Result is what one authority reports.
type Result struct {
	Family  Family
	Verdict Verdict
	// Reason says why a family was not Done; it is for the log, never the terminal.
	Reason string
	// Released counts image GC roots the family released in this pass; it feeds the
	// health record's root-release count and is 0 when the family releases none.
	Released int
}

// Authority is the effectful shell of one family. It proves ownership and reader safety
// itself, under its own retirement fence, and executes deletion through its own backend.
// There is no universal liveness oracle: nothing here answers "is this in use" for a
// family other than its own.
type Authority interface {
	Family() Family
	// Run does the family's work for one pass. It must treat a failed query as
	// VerdictUnknown and retain.
	Run(p *Pass) Result
}

// FuncAuthority adapts a function to an Authority.
type FuncAuthority struct {
	Of Family
	Fn func(p *Pass) Result
}

// Family implements Authority.
func (f FuncAuthority) Family() Family { return f.Of }

// Run implements Authority.
func (f FuncAuthority) Run(p *Pass) Result {
	r := f.Fn(p)
	r.Family = f.Of
	return r
}

// PassLock is the one nonblocking pass lock of a store. TryLock returns the release func
// and true, or false when another pass holds it (P5).
//
// LOCK ORDER, stable: the pass lock first, then — inside an authority — the deletion guard
// over the shared housekeeping lock, then the family's own retirement fence (innermost).
// Nothing takes them in another order, and the pass lock is never waited on.
type PassLock interface {
	TryLock() (release func(), ok bool)
}

// PassLockFunc adapts a function to PassLock.
type PassLockFunc func() (func(), bool)

// TryLock implements PassLock.
func (f PassLockFunc) TryLock() (func(), bool) { return f() }

// Report is the outcome of Maintain.
type Report struct {
	// Deferred is true when the pass lock was busy: nothing ran, and that is not an error.
	Deferred bool
	Results  []Result
}

// Maintain runs one maintenance pass: it takes the pass lock without blocking, then runs
// the authorities in the order given, each isolated from the others. A family that
// returns Unknown, fails or panics blocks only itself; the rest still run until the pass
// budget is spent. It writes nothing to any terminal.
func (c *Coordinator) Maintain(lock PassLock, auths []Authority) Report {
	release, ok := lock.TryLock()
	if !ok {
		return Report{Deferred: true}
	}
	defer release()
	pass := c.NewPass()
	var rep Report
	for _, a := range auths {
		if pass.Done() {
			rep.Results = append(rep.Results, Result{Family: a.Family(), Verdict: VerdictSkipped, Reason: "pass budget spent"})
			continue
		}
		rep.Results = append(rep.Results, runIsolated(a, pass))
	}
	return rep
}

func runIsolated(a Authority, pass *Pass) (res Result) {
	defer func() {
		if r := recover(); r != nil {
			res = Result{Family: a.Family(), Verdict: VerdictFailed, Reason: fmt.Sprintf("panic: %v", r)}
		}
	}()
	res = a.Run(pass)
	res.Family = a.Family()
	return res
}

// Event is a producer-side reason to run a pass soon.
type Event int

const (
	// EventPublication is a capture or generation being published.
	EventPublication Event = iota
	// EventReferenceRelease is a consumer reference being released.
	EventReferenceRelease
	// EventLaunchExit is a launch ending. It counts only with known-gone consumer evidence.
	EventLaunchExit
)

// CoalesceWindow is the design's producer-event window (GC-D2).
const CoalesceWindow = time.Minute

// Coalescer collapses producer events into at most one pass request per window. The
// first event in a quiet period schedules Run after Window; further events inside the
// window join it. It is event-driven: the schedule is injected, nothing sleeps here.
type Coalescer struct {
	// Window defaults to CoalesceWindow.
	Window time.Duration
	// Schedule runs f after d. It defaults to time.AfterFunc.
	Schedule func(d time.Duration, f func())
	// Run requests the pass. It is never called with the Coalescer's lock held.
	Run func()

	mu      sync.Mutex
	pending bool
}

// Notify records ev. It returns whether this call scheduled a new request (false when it
// joined one already pending).
func (c *Coalescer) Notify(ev Event) bool {
	return c.notify(ev, true)
}

// NotifyLaunchExit records a launch exit. Without knownGone evidence it does nothing: a
// launch exit is an extra opportunity, never the sole release witness.
func (c *Coalescer) NotifyLaunchExit(knownGone bool) bool {
	return c.notify(EventLaunchExit, knownGone)
}

func (c *Coalescer) notify(ev Event, eligible bool) bool {
	if !eligible {
		return false
	}
	c.mu.Lock()
	if c.pending {
		c.mu.Unlock()
		return false
	}
	c.pending = true
	window, schedule := c.Window, c.Schedule
	c.mu.Unlock()
	if window <= 0 {
		window = CoalesceWindow
	}
	if schedule == nil {
		schedule = func(d time.Duration, f func()) { time.AfterFunc(d, f) }
	}
	schedule(window, c.fire)
	return true
}

func (c *Coalescer) fire() {
	c.mu.Lock()
	c.pending = false
	run := c.Run
	c.mu.Unlock()
	if run != nil {
		run()
	}
}
