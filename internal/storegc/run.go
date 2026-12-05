package storegc

import (
	"encoding/json"
	"time"
)

// run.go is `yolo internal store-gc`'s body: one bounded pass, then the pacing of the next one
// (GC-D2 lifecycle, steps 2 and 4). Time is the injected clock and nothing here sleeps: the
// next pass is a continuation the host scheduler fires, not a wait inside this process.

// Pacing constants.
const (
	// ContinueDelay is the wait before continuing reclaimable backlog.
	ContinueDelay = time.Minute
	// MaxBackoff caps the wait after repeated transient failures.
	MaxBackoff = 15 * time.Minute
	// RecheckDelay is the wait before rechecking a persistent unknown/protected condition: the
	// hourly recurrence, never a hot loop.
	RecheckDelay = time.Hour
)

// Backoff is the wait after the nth consecutive transient failure: 1m, 2m, 4m, 8m, then 15m.
func Backoff(failures int) time.Duration {
	if failures < 1 {
		failures = 1
	}
	d := ContinueDelay
	for i := 1; i < failures; i++ {
		d *= 2
		if d >= MaxBackoff {
			return MaxBackoff
		}
	}
	if d > MaxBackoff {
		return MaxBackoff
	}
	return d
}

// PassResult is what one pass reports.
type PassResult struct {
	// Reclaimable: work remains that a later pass can do now (budget ran out, or a retirement
	// is mid-way).
	Reclaimable bool
	// Unresolved: only unknown or protected candidates remain, which time alone may resolve.
	Unresolved bool
}

// PassFunc executes one pass, spending against p. cancelled is polled at every safe boundary
// (between retirement steps, never inside one): when it reports true the pass stops there,
// leaving every pending retirement exactly as recorded so a later pass resumes it.
type PassFunc func(p *Pass, cancelled func() bool) (PassResult, error)

// RunState is what survives between passes.
type RunState struct {
	// Failures is the consecutive transient failures so far.
	Failures int       `json:"failures"`
	LastRun  time.Time `json:"last_run"`
	// NextRun is when the next continuation is armed for, zero when only the hourly
	// recurrence remains.
	NextRun time.Time `json:"next_run,omitempty"`
	// Reason is "backlog", "retry", "recheck" or "" (nothing pending).
	Reason string `json:"reason,omitempty"`
	Error  string `json:"error,omitempty"`
}

// Continuer arms and disarms the one-shot continuation (Scheduler implements it).
type Continuer interface {
	Continue(d time.Duration) error
	ClearContinue() error
}

// Runner is one store-gc invocation's dependencies.
type Runner struct {
	C *Coordinator
	// Enabled reports the store_maintenance opt-out, read fresh each time.
	Enabled func() bool
	// TryLock takes the unified nonblocking pass lock; ok=false means another pass runs and
	// this request coalesces into it.
	TryLock func() (release func(), ok bool)
	Pass    PassFunc
	Load    func() RunState
	Save    func(RunState) error
	Sched   Continuer
}

// Outcome is the invocation's result.
type Outcome struct {
	// Ran: a pass executed.
	Ran bool
	// Coalesced: another pass held the lock, so this request did nothing.
	Coalesced bool
	// Disabled: the opt-out is on (at the start, or reached at a safe boundary mid-pass).
	Disabled bool
	// Cancelled: the pass stopped early at a safe boundary on opt-out.
	Cancelled bool
	// Next is the delay until the next armed continuation, 0 when none is armed.
	Next   time.Duration
	Reason string
	Err    error
}

// Run executes one invocation.
func (r *Runner) Run() Outcome {
	if !r.Enabled() {
		// Opt-out: stop future requests. Pending retirement state is another module's and is
		// left exactly as it is, so re-enabling resumes it.
		_ = r.Sched.ClearContinue()
		return Outcome{Disabled: true}
	}
	release, ok := r.TryLock()
	if !ok {
		return Outcome{Coalesced: true}
	}
	defer release()

	pass := r.C.NewPass()
	cancelled := func() bool { return !r.Enabled() }
	res, err := r.Pass(pass, cancelled)
	now := r.C.Now()
	st := r.Load()
	st.LastRun = now
	out := Outcome{Ran: true}

	if cancelled() {
		// Opt-out reached mid-pass: no continuation, state untouched beyond the stamp.
		_ = r.Sched.ClearContinue()
		st.NextRun, st.Reason = time.Time{}, ""
		_ = r.Save(st)
		out.Disabled, out.Cancelled = true, true
		return out
	}

	switch {
	case err != nil:
		st.Failures++
		out.Next, out.Reason, out.Err = Backoff(st.Failures), "retry", err
		st.Error = err.Error()
	case res.Reclaimable:
		st.Failures, st.Error = 0, ""
		out.Next, out.Reason = ContinueDelay, "backlog"
	case res.Unresolved:
		st.Failures, st.Error = 0, ""
		out.Next, out.Reason = RecheckDelay, "recheck"
	default:
		st.Failures, st.Error = 0, ""
	}
	if out.Next > 0 {
		st.NextRun, st.Reason = now.Add(out.Next), out.Reason
	} else {
		st.NextRun, st.Reason = time.Time{}, ""
	}
	_ = r.Save(st)

	switch {
	case out.Reason == "recheck":
		// The hourly recurrence already covers it; an extra one-shot would only duplicate it.
		_ = r.Sched.ClearContinue()
	case out.Next > 0:
		if cerr := r.Sched.Continue(out.Next); cerr != nil && out.Err == nil {
			out.Err = cerr
		}
	default:
		_ = r.Sched.ClearContinue()
	}
	return out
}

// EncodeState and DecodeState are the on-disk spelling of RunState.
func EncodeState(s RunState) ([]byte, error) { return json.Marshal(s) }

// DecodeState reads a state, returning the zero value for anything unreadable.
func DecodeState(b []byte) RunState {
	var s RunState
	if json.Unmarshal(b, &s) != nil {
		return RunState{}
	}
	return s
}
