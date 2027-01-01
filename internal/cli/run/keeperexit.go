package run

import "time"

// keeperExitWatch is the EVENT a wait on a keeper sleeps on instead of a poll (JL-D34): the kernel's
// word that the keeper's process ended. It touches no lock, so it never meets or mimics a probe's
// instant on the liveness lock (holdLivenessLock). It is only a hint: the wait still decides "gone"
// by probeKeeper, through the gate.
//
// exited closes once pid has ended, or is already gone; a nil exited means this platform or kernel
// cannot watch it, and the caller falls back to polling. cancel releases the watch and is safe to
// call more than once, before or after exited fires. A var so a test stands in for the kernel.
var keeperExitWatch = watchProcessExit

// keeperRecheck bounds a watched wait between probes: a safety net against a watch that never
// fires (a pid reused, a record naming a process that is not the lock's holder). Not the latency of
// a teardown, which is the event's. A var so a test need not wait it out.
var keeperRecheck = 5 * time.Second

// keeperWaiter is one wait's view of the keeper's events: its exit (keeperExitWatch) and, for a wait
// that prints the log, the log's growth (keeperLogWatch, CBT-D14).
type keeperWaiter struct {
	exited <-chan struct{}
	cancel func()
	// logged is a repeated hint, never spent: each write may send, and the reader always reads to
	// the end of the log. nil when no log watch is armed.
	logged       <-chan struct{}
	cancelLogged func()
}

// newKeeperWaiter arms the watches on cname's keeper, read from its start record. logPath, when not
// empty, is the keeper's log a printing wait follows: its watch is armed here too, so a write made
// after this call is never missed. With no record, or no watch, the waiter has a nil channel and the
// wait polls.
func newKeeperWaiter(cname, logPath string) *keeperWaiter {
	w := &keeperWaiter{cancel: func() {}, cancelLogged: func() {}}
	if rec, ok := readKeeperRecord(cname); ok {
		if ch, cancel := keeperExitWatch(rec.PID); ch != nil {
			w.exited, w.cancel = ch, cancel
		}
	}
	if logPath != "" {
		if ch, cancel := keeperLogWatch(logPath); ch != nil {
			w.logged, w.cancelLogged = ch, cancel
		}
	}
	return w
}

// pause is one wait's sleep between probes, ended early by stop (returns false) or by an event
// (returns true). The exit event, once fired, is spent: a probe that still finds the lock held falls
// back to polling instead of spinning on a closed channel. Events end the sleep at once and the
// recheck bounds it otherwise, but only when both watches are armed for a printing wait (CBT-D14),
// or the exit watch alone for a quiet one. Any other wait polls at keeperPoll, so appended log lines
// are handed over as they land.
func (w *keeperWaiter) pause(remaining time.Duration, stop <-chan struct{}, streaming bool) (cont bool) {
	// Both events end a printing wait's sleep only with both watches armed (CBT-D14); a quiet wait
	// needs only the exit watch. Anything less polls at keeperPoll.
	events := w.exited != nil && (!streaming || w.logged != nil)
	d := keeperPoll
	var logged <-chan struct{}
	if events {
		d = keeperRecheck
		logged = w.logged
		if !streaming {
			logged = nil
		}
	}
	if d > remaining {
		d = remaining
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-stop:
		return false
	case <-w.exited:
		w.exited = nil
	case <-logged:
	case <-t.C:
	}
	return true
}

func (w *keeperWaiter) close() {
	w.cancel()
	w.cancelLogged()
}
