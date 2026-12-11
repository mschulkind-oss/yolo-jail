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

// keeperWaiter is one wait's view of the keeper's exit event.
type keeperWaiter struct {
	exited <-chan struct{}
	cancel func()
}

// newKeeperWaiter arms a watch on cname's keeper, read from its start record. With no record, or no
// watch, the waiter has a nil channel and the wait polls.
func newKeeperWaiter(cname string) *keeperWaiter {
	w := &keeperWaiter{cancel: func() {}}
	if rec, ok := readKeeperRecord(cname); ok {
		if ch, cancel := keeperExitWatch(rec.PID); ch != nil {
			w.exited, w.cancel = ch, cancel
		}
	}
	return w
}

// pause is one wait's sleep between probes, ended early by stop (returns false) or by the exit
// event (returns true once, with the event spent: a probe that still finds the lock held falls
// back to polling instead of spinning on a closed channel). A streaming wait (streaming true) keeps
// the keeperPoll cadence even while the watch is armed, so appended log lines are handed over as
// they land; the event still wakes it at once.
func (w *keeperWaiter) pause(remaining time.Duration, stop <-chan struct{}, streaming bool) (cont bool) {
	d := keeperPoll
	if w.exited != nil && !streaming {
		d = keeperRecheck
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
	case <-t.C:
	}
	return true
}

func (w *keeperWaiter) close() { w.cancel() }
