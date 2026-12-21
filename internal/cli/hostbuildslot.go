package cli

import (
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/perf"
	"github.com/mschulkind-oss/yolo-jail/internal/pidlock"
	"github.com/mschulkind-oss/yolo-jail/internal/richtext"
)

// The host build slots (FBD-D2): K = run.SlotBuildJails(rt) advisory lock files under the state
// directory's locks/, build-slot-<rt>-<i>.lock, bound the build jails every yolo process that
// shares that directory and runtime runs at once. The kernel drops a flock when its process exits,
// so a crashed yolo frees its slot with no daemon to ask.

// hostBuildSlotWaitText is what a build reports while every host slot is held.
func hostBuildSlotWaitText(k int) string {
	return fmt.Sprintf("waiting for a host build slot (%d/%d busy)", k, k)
}

// errHostBuildSlotCancelled reports a slot wait that its cancel channel ended.
var errHostBuildSlotCancelled = errors.New("the wait for a host build slot was cancelled")

// Seams: tests replace them.
var (
	hostBuildSlotDir = func() string { return filepath.Join(paths.GlobalStorage(), "locks") }
	// hostBuildSlotRetry is the channel that wakes a waiting caller to try every slot again; the
	// kernel offers no wait on "any of K locks".
	hostBuildSlotRetry = func() <-chan time.Time { return time.After(250 * time.Millisecond) }
)

// acquireHostBuildSlot takes one of rt's host build slots. It tries every slot without waiting; when
// all are held it calls onWait(K) once and tries again each time hostBuildSlotRetry fires, until a
// slot frees or cancel closes (errHostBuildSlotCancelled). A lock-directory or lock failure other
// than "held" returns that error with no release: the caller runs without a slot.
func acquireHostBuildSlot(rt string, cancel <-chan struct{}, onWait func(k int)) (release func(), err error) {
	// K is the same bound the build pools run at (poolCPUs), so a test that stands a machine in for
	// the pools stands it in for the slot too; on a runner of fewer CPUs K would be 1 beneath them.
	k := run.SlotBuildJailsOn(rt, poolCPUs())
	dir := hostBuildSlotDir()
	waited := false
	for {
		for i := 0; i < k; i++ {
			l, err := pidlock.Acquire(filepath.Join(dir, fmt.Sprintf("build-slot-%s-%d.lock", rt, i)), pidlock.NoWait, nil)
			if err == nil {
				return l.Release, nil
			}
			if !errors.Is(err, pidlock.ErrHeld) {
				return nil, err
			}
		}
		if !waited {
			waited = true
			if onWait != nil {
				onWait(k)
			}
		}
		select {
		case <-cancel:
			return nil, errHostBuildSlotCancelled
		case <-hostBuildSlotRetry():
		}
	}
}

// buildJailPhase is the phase a build reports while its jail runs.
const buildJailPhase = "in its build jail"

// hostBuildSlotWarned limits the lock-failure warning to once per process.
var hostBuildSlotWarned sync.Once

// holdHostBuildSlot takes the host build slot for mode's runtime around the build jail, reporting a
// wait through mode.run (or a dim line without one) and recording it as a host_build_slot_wait span.
// After a wait it restores the build's own panel state and its buildJailPhase, which the wait text
// replaced. release is never nil; ok is false when cancel ended the wait, so no jail starts. A
// runtime the build does not name, or a lock directory that cannot lock, runs the build with no
// slot, the latter with one warning.
func holdHostBuildSlot(f packload.Fork, mode buildMode, pr richtext.Printer) (release func(), ok bool) {
	none := func() {}
	if mode.runtime == "" {
		return none, true
	}
	var span *perf.Span
	waited := false
	release, err := acquireHostBuildSlot(mode.runtime, mode.lock.Cancel, func(k int) {
		waited = true
		text := hostBuildSlotWaitText(k)
		if mode.run != nil {
			mode.run.phase(text)
		} else if pr.W != nil {
			pr.Printf("[dim]  %s[/dim]", richtext.Escape(text))
		}
		span = advanceSpan(f, "host_build_slot_wait")
	})
	span.End()
	if err == nil {
		if waited {
			mode.run.startingJail()
			mode.run.phase(buildJailPhase)
		}
		return release, true
	}
	if errors.Is(err, errHostBuildSlotCancelled) {
		return none, false
	}
	hostBuildSlotWarned.Do(func() {
		msg := fmt.Sprintf("host build slots are unavailable (%v), so this build runs without one", err)
		if mode.run != nil {
			mode.run.phase("Warning: " + msg)
		} else if pr.W != nil {
			pr.Printf("[dim]  %s[/dim]", richtext.Escape(msg))
		}
	})
	return none, true
}
