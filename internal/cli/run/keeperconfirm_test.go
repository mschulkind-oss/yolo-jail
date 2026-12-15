package run

// keeperconfirm_test.go pins what a keeper reads as its jail's end, and as its own right to the jail's
// name: the runtime client it started the container with ending is not the container ending
// (docs/reference/jail-keeper.md JL-D64:
// JL-P3: "could not ask" is never "gone"), a stop that did not take leaves the jail unkept, and a
// probe's instant on the liveness lock is not another keeper.

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
)

// TestAMainProcessClientThatDiesUnderARunningJailEndsNothing: the main process's client exiting is
// the container's end only once the runtime says no container of the name runs. A client that dies
// while its container runs (killed, or a Mac's remote client losing its podman machine) leaves the
// keeper holding the jail: its host services stay up for the sessions still in it, and the jail
// ends as it always does, when its last session leaves and the keeper stops it.
func TestAMainProcessClientThatDiesUnderARunningJailEndsNothing(t *testing.T) {
	held := heldDir(t)
	die := filepath.Join(held, "die")
	var session *sessionLock
	f := startKeeperFixture(t, true, func(p *keeperPlan) {
		lock, _, err := takeSessionLock(p.Cname)
		if err != nil {
			t.Fatal(err)
		}
		session = lock
		// The client prints the boot, then dies on its own; the fake runtime still says the
		// container runs, since nothing stopped it.
		p.RunCmd = []string{"sh", "-c", recordPID(held) + `echo "` + entrypoint.BootReadyLine + `" >&2; ` +
			holdUntil(die) + `; exit 1`}
	})
	if !f.relay() {
		t.Fatalf("the relay ended before ready:\n%s", f.errOut.String())
	}
	if err := os.WriteFile(die, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond)
	if _, err := os.Stat(f.plan.SocketsDir); err != nil {
		t.Errorf("the keeper took the host services down under a running jail: %v", err)
	}
	if probeKeeper(f.cname) != keeperAlive {
		t.Fatal("the keeper let go of a jail that still runs, with a session in it")
	}

	// The last session leaves: the keeper ends the jail in order, stopping it.
	session.release()
	if rc := f.wait(); rc != 0 {
		t.Errorf("the keeper ended %d", rc)
	}
	if f.jail.stopCount() != 1 {
		t.Errorf("the keeper stopped the jail %d times, want once: a jail its client died under is still its to stop", f.jail.stopCount())
	}
	if rec, _ := readJailStop(f.cname); rec.Reason != lastSessionLeftReason {
		t.Errorf("the stop recorded %q, want %q", rec.Reason, lastSessionLeftReason)
	}
}

// TestAJailItsKeeperCouldNotStopIsLeftUnkept: a keeper whose stop did not end its container (a
// wedged runtime, a stop that timed out) takes down what it runs itself, but not the two records
// that say the jail had a keeper: its owner-PID file and its start record. With them, the jail it
// leaves behind reads as UNKEPT, which every reader already handles: an arrival is refused and
// pointed at `yolo stop` (JL-D13), the last session or `yolo stop` reaps it (JL-D30), and the
// orphan sweep reaps it once no session is in it (JL-D7). Without them the container, whose main
// process is a hold that never ends by itself, would run on with no owner anything can prove dead,
// and a new terminal would enter it with no host services and no word of why.
func TestAJailItsKeeperCouldNotStopIsLeftUnkept(t *testing.T) {
	saved := keeperGoneAttempts
	keeperGoneAttempts = 2
	t.Cleanup(func() { keeperGoneAttempts = saved })
	var session *sessionLock
	f := startKeeperFixture(t, true, func(p *keeperPlan) {
		lock, _, err := takeSessionLock(p.Cname)
		if err != nil {
			t.Fatal(err)
		}
		session = lock
	})
	if !f.relay() {
		t.Fatalf("the relay ended before ready:\n%s", f.errOut.String())
	}
	f.jail.mu.Lock()
	f.jail.stuck = true
	f.jail.mu.Unlock()
	session.release()
	if rc := f.wait(); rc != 0 {
		t.Errorf("the keeper ended %d", rc)
	}
	if f.jail.stopCount() != 1 {
		t.Fatalf("the keeper stopped the jail %d times, want once", f.jail.stopCount())
	}
	if pid, ok := readOwnerPID(f.cname); !ok || pid != os.Getpid() {
		t.Errorf("the owner-PID file of a jail still running names %d (%v), want its keeper", pid, ok)
	}
	if rec, ok := readKeeperRecord(f.cname); !ok || rec.PID != os.Getpid() {
		t.Errorf("the start record of a jail still running is %+v (%v), want its keeper's", rec, ok)
	}
	if probeKeeper(f.cname) != keeperGone {
		t.Error("the keeper's liveness lock is still held after its end")
	}
	// The forced removal of a stopped leftover (JL-D82) removes a running container too, so it must
	// never be run on one.
	if rm := f.jail.removals(); len(rm) != 0 {
		t.Errorf("the keeper ran a removal on a container that still runs: %q", rm)
	}
}

// TestAKeeperThatCannotAskWhetherItsContainerRunsRemovesNothing: the forced removal of a stopped
// leftover (JL-D82) is run only once the runtime has said the container does not run. A runtime that
// cannot answer has not said that (JL-P3: "could not ask" is never "gone"), and the container may run,
// so the keeper removes nothing, waits its bound, and leaves the jail unkept.
func TestAKeeperThatCannotAskWhetherItsContainerRunsRemovesNothing(t *testing.T) {
	saved := keeperGoneAttempts
	keeperGoneAttempts = 2
	t.Cleanup(func() { keeperGoneAttempts = saved })
	var session *sessionLock
	f := startKeeperFixture(t, true, func(p *keeperPlan) {
		lock, _, err := takeSessionLock(p.Cname)
		if err != nil {
			t.Fatal(err)
		}
		session = lock
	})
	if !f.relay() {
		t.Fatalf("the relay ended before ready:\n%s", f.errOut.String())
	}
	f.jail.mu.Lock()
	f.jail.pinned, f.jail.runningUnknown = true, true
	f.jail.mu.Unlock()
	session.release()
	if rc := f.wait(); rc != 0 {
		t.Errorf("the keeper ended %d", rc)
	}
	if rm := f.jail.removals(); len(rm) != 0 {
		t.Errorf("the keeper ran a removal on a container its runtime could not say was stopped: %q", rm)
	}
	if _, ok := readKeeperRecord(f.cname); !ok {
		t.Error("the keeper removed its start record, so a jail whose container is still there no longer reads as unkept")
	}
}

// TestAKeeperWaitsOutAProbesHoldOnItsLivenessLock: every probe of a keeper (probeKeeper, which a
// last session's streamed teardown, `yolo stop`, an arrival's wait and the reaper each make) holds
// the liveness lock exclusively for an instant. The fresh launch that spawns a keeper found no keeper
// under the launch lock and handed that lock over, so a hold the new keeper meets is such an instant,
// not a keeper: it waits it out and starts, rather than refusing the launch as though the previous
// jail's keeper were still running. And it leaves the log alone until it holds the lock, since the
// log is truncated at a keeper's start and one it met could be a live keeper's.
func TestAKeeperWaitsOutAProbesHoldOnItsLivenessLock(t *testing.T) {
	var session *sessionLock
	var logBefore string
	seen := make(chan string, 1) // the log as it stood while the probe held the lock
	f := startKeeperFixture(t, true, func(p *keeperPlan) {
		lock, _, err := takeSessionLock(p.Cname)
		if err != nil {
			t.Fatal(err)
		}
		session = lock
		if err := os.MkdirAll(filepath.Dir(keeperLogPath(p.Cname)), 0o755); err != nil {
			t.Fatal(err)
		}
		logBefore = "a line of the keeper that holds the lock\n"
		if err := os.WriteFile(keeperLogPath(p.Cname), []byte(logBefore), 0o600); err != nil {
			t.Fatal(err)
		}
		probe, err := holdLivenessLock(p.Cname)
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			time.Sleep(50 * time.Millisecond)
			b, _ := os.ReadFile(keeperLogPath(p.Cname))
			seen <- string(b)
			time.Sleep(150 * time.Millisecond)
			releaseLock(probe)
		}()
	})
	if !f.relay() {
		t.Fatalf("a probe's instant on the liveness lock refused the launch:\n%s", f.errOut.String())
	}
	if got := <-seen; got != logBefore {
		t.Errorf("a keeper that did not yet hold the liveness lock rewrote the log: %q", got)
	}
	session.release()
	if rc := f.wait(); rc != 0 {
		t.Errorf("the keeper ended %d", rc)
	}
}

// TestAKeeperRefusesANameAnotherKeeperHolds: a hold that outlasts keeperLivenessWait is another
// keeper, which two launches with no launch lock between them can each spawn: the new one refuses,
// starts nothing, and leaves the holder's log as it was.
func TestAKeeperRefusesANameAnotherKeeperHolds(t *testing.T) {
	saved := keeperLivenessWait
	keeperLivenessWait = 100 * time.Millisecond
	t.Cleanup(func() { keeperLivenessWait = saved })
	const theirs = "the other keeper's line\n"
	f := startKeeperFixture(t, true, func(p *keeperPlan) {
		if err := os.MkdirAll(filepath.Dir(keeperLogPath(p.Cname)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(keeperLogPath(p.Cname), []byte(theirs), 0o600); err != nil {
			t.Fatal(err)
		}
		other, err := holdLivenessLock(p.Cname)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { releaseLock(other) })
	})
	if f.relay() {
		t.Fatal("a keeper started on a name another keeper holds")
	}
	if rc := f.wait(); rc != 1 {
		t.Errorf("the keeper exited %d, want 1", rc)
	}
	if !strings.Contains(f.errOut.String(), "Refusing to start the jail: the previous jail named") {
		t.Errorf("the refusal did not say why:\n%s", f.errOut.String())
	}
	if strings.Contains(strings.Join(f.jail.calls, "\n"), "podman run") {
		t.Error("a refused keeper started the container")
	}
	if b, _ := os.ReadFile(keeperLogPath(f.cname)); string(b) != theirs {
		t.Errorf("a refused keeper rewrote the holder's log: %q", b)
	}
}

// TestAClientThatDiesBeforeReadyUnderARunningContainerHasItStopped is §9.5 item 1's "stops what it
// started": a main process's client that exits before the boot is done is a boot that failed, and
// the launch fails with it, but when the runtime says the container still runs, it is the keeper's
// to stop. The first build stopped nothing on that path, which only a refused boot's own exit had
// ever needed, and left a container whose hold never ends by itself.
func TestAClientThatDiesBeforeReadyUnderARunningContainerHasItStopped(t *testing.T) {
	f := startKeeperFixture(t, false, func(p *keeperPlan) {
		p.RunCmd = []string{"sh", "-c", `echo "a boot line" >&2; exit 1`}
	})
	if f.relay() {
		t.Fatal("a boot that never finished reached ready")
	}
	if rc := f.wait(); rc != 1 {
		t.Errorf("the keeper exited %d, want the client's 1", rc)
	}
	if f.jail.stopCount() != 1 {
		t.Errorf("the keeper stopped the container %d times, want once: it still ran when the client died", f.jail.stopCount())
	}
	if _, ok := readKeeperRecord(f.cname); ok {
		t.Error("the keeper left its start record for a container it stopped")
	}
}

// TestARefusedBootIsNotStoppedAgain: the ordinary way a client exits before ready is a refused boot,
// whose container is gone with it. The keeper asks, finds nothing running, and stops nothing.
func TestARefusedBootIsNotStoppedAgain(t *testing.T) {
	f := startKeeperFixture(t, false, func(p *keeperPlan) {
		p.RunCmd = []string{"sh", "-c", `echo "refused" >&2; exit 3`}
	})
	f.jail.mu.Lock()
	f.jail.stopped = true // the container went with its refused boot
	f.jail.mu.Unlock()
	if f.relay() {
		t.Fatal("a refused boot reached ready")
	}
	if rc := f.wait(); rc != 3 {
		t.Errorf("the keeper exited %d, want the refusal's 3", rc)
	}
	if f.jail.stopCount() != 0 {
		t.Errorf("the keeper stopped a container that had already gone (%d stops)", f.jail.stopCount())
	}
}

// TestAStoppedContainerItsRemovalLeftBehindIsRemovedAtOnce: a stop whose --rm removal failed leaves
// the stopped container behind, and waiting does not change that. Podman was measured doing it in a
// nested jail, on an exec session it still counted as live: one whose client was killed while podman
// was starting it, which a signal in the ready window does. A plain rm fails on the same session,
// and a forced one removes the container and still exits 125. The keeper used to poll the whole
// bound, 75 tries 200 ms apart, which its last session's quit and `yolo stop` stream, and then try a
// plain rm and leave the jail unkept, with a container that held its scratch volumes, so their
// detached remover waited out its own minute too. It removes the leftover at once, by force, and
// judges by whether the container is gone (JL-D82).
func TestAStoppedContainerItsRemovalLeftBehindIsRemovedAtOnce(t *testing.T) {
	// The test compares against the bound at the production interval; TestMain shortens it.
	savedInterval := restartPollInterval
	restartPollInterval = 200 * time.Millisecond
	t.Cleanup(func() { restartPollInterval = savedInterval })
	var session *sessionLock
	f := startKeeperFixture(t, true, func(p *keeperPlan) {
		lock, _, err := takeSessionLock(p.Cname)
		if err != nil {
			t.Fatal(err)
		}
		session = lock
	})
	if !f.relay() {
		t.Fatalf("the relay ended before ready:\n%s", f.errOut.String())
	}
	f.jail.mu.Lock()
	f.jail.pinned = true
	f.jail.mu.Unlock()
	left := time.Now()
	session.release()
	if rc := f.wait(); rc != 0 {
		t.Errorf("the keeper ended %d", rc)
	}
	bound := time.Duration(keeperGoneAttempts) * restartPollInterval
	if took := time.Since(left); took >= bound/4 {
		t.Errorf("the keeper took %s to end the jail after its last session left, waiting on a removal that had "+
			"already failed (its bound is %s)", took.Round(time.Millisecond), bound)
	}
	f.jail.mu.Lock()
	pinned := f.jail.pinned
	calls := strings.Join(f.jail.calls, "\n")
	f.jail.mu.Unlock()
	if pinned {
		t.Errorf("the keeper left the stopped container behind; the runtime saw:\n%s", calls)
	}
	if _, ok := readKeeperRecord(f.cname); ok {
		t.Error("the keeper left its start record, so the jail reads as unkept though its container is gone")
	}
	if _, ok := readOwnerPID(f.cname); ok {
		t.Error("the keeper left the owner-PID file, so the jail reads as unkept though its container is gone")
	}
	if log := f.keeperLog(); !strings.Contains(log, "Removed the stopped container") {
		t.Errorf("the keeper's log does not say it removed the leftover:\n%s", log)
	}
}

// TestAKeeperThatGivesUpOnAJailNamesWhatItSaw: when a stopped jail will not go, the keeper's log
// says what its probes answered (collapsed into counted runs, never one line a probe) and what the
// stop it ran answered, so a flake of this shape names its cause on the next occurrence.
func TestAKeeperThatGivesUpOnAJailNamesWhatItSaw(t *testing.T) {
	saved := keeperGoneAttempts
	keeperGoneAttempts = 3
	t.Cleanup(func() { keeperGoneAttempts = saved })
	var session *sessionLock
	f := startKeeperFixture(t, true, func(p *keeperPlan) {
		lock, _, err := takeSessionLock(p.Cname)
		if err != nil {
			t.Fatal(err)
		}
		session = lock
	})
	if !f.relay() {
		t.Fatalf("the relay ended before ready:\n%s", f.errOut.String())
	}
	f.jail.mu.Lock()
	f.jail.stuck = true // the runtime keeps answering that the container runs
	f.jail.mu.Unlock()
	session.release()
	f.wait()
	log := f.keeperLog()
	for _, want := range []string{
		"What yolo saw of " + f.cname + " over 3 probes: 3x [running]",
		"The commands yolo ran were: stop: rc=0, and rm --force: not run",
	} {
		if !strings.Contains(log, want) {
			t.Errorf("the keeper's log lacks %q:\n%s", want, log)
		}
	}
	if n := strings.Count(log, "running]"); n != 1 {
		t.Errorf("the summary names the probe answer %d times, want once (repeats collapse):\n%s", n, log)
	}
}

// TestGoneObservationsCollapseRepeatsAndBoundTheirRuns pins the summary's size bound.
func TestGoneObservationsCollapseRepeatsAndBoundTheirRuns(t *testing.T) {
	var g goneObservations
	for i := 0; i < 75; i++ {
		g.add("same")
	}
	if got := g.String(); got != "75x [same]" {
		t.Errorf("75 identical probes read %q", got)
	}
	var h goneObservations
	for i := 0; i < 40; i++ {
		h.add(strconv.Itoa(i))
	}
	if got := h.String(); !strings.Contains(got, "... and 34 more changes") || strings.Count(got, "1x") != goneObservationRuns {
		t.Errorf("40 distinct probes read %q", got)
	}
}

// confirmGoneKeeper is a keeper with just what confirmGone reads: its plan, its log and a runtime
// answering through exec.
func confirmGoneKeeper(exec func([]string, string, []string, time.Duration) ExecResult) *keeper {
	return &keeper{
		o:    &Options{Exec: exec},
		plan: &keeperPlan{Cname: "yolo-confirm", Runtime: "podman"},
		sink: &keeperSink{log: &bytes.Buffer{}},
	}
}

// TestConfirmGoneAsksTheRuntimeOnceAnAttemptAndBacksOffFromFiftyMillis (CBT-D6): each look is ONE
// tri-state listing, never the `ps -a -q` plus `ps -q` pair that contended for podman's database
// lock, and the waits between looks start at 50 ms and double up to restartPollInterval, so a fast
// `--rm` removal does not cost a whole poll interval. The proven-absent answer is kept for the
// teardown chain.
func TestConfirmGoneAsksTheRuntimeOnceAnAttemptAndBacksOffFromFiftyMillis(t *testing.T) {
	savedInterval, savedSleep := restartPollInterval, keeperGoneSleep
	restartPollInterval = 200 * time.Millisecond
	var slept []time.Duration
	keeperGoneSleep = func(d time.Duration) { slept = append(slept, d) }
	t.Cleanup(func() { restartPollInterval, keeperGoneSleep = savedInterval, savedSleep })
	var calls []string
	k := confirmGoneKeeper(func(argv []string, _ string, _ []string, _ time.Duration) ExecResult {
		calls = append(calls, strings.Join(argv, " "))
		if len(calls) <= 4 {
			return ExecResult{Ran: true, Stdout: "abc123 running\n"}
		}
		return ExecResult{Ran: true}
	})
	if !k.confirmGone() {
		t.Fatal("confirmGone did not report a container the runtime no longer lists as gone")
	}
	if len(calls) != 5 {
		t.Fatalf("the runtime was asked %d times for 5 looks: %q", len(calls), calls)
	}
	for _, c := range calls {
		if !strings.Contains(c, "ps -a --filter name=^/yolo-confirm$ --format {{.ID}} {{.State}}") {
			t.Errorf("a look was not the one tri-state listing: %q", c)
		}
	}
	want := []time.Duration{50 * time.Millisecond, 100 * time.Millisecond, 200 * time.Millisecond, 200 * time.Millisecond}
	if !slices.Equal(slept, want) {
		t.Errorf("the waits between looks were %v, want %v", slept, want)
	}
	if got := k.goneProbe; !got.probed || !got.known || got.id != "" {
		t.Errorf("the proven-absent answer kept for the teardown is %+v", got)
	}
}

// TestConfirmGoneRemovesAStoppedLeftoverOnceAndNeverARunningOne: a stopped listing is force-removed
// at once (JL-D82), a running or unanswered one never is (JL-P3).
func TestConfirmGoneRemovesAStoppedLeftoverOnceAndNeverARunningOne(t *testing.T) {
	savedSleep := keeperGoneSleep
	keeperGoneSleep = func(time.Duration) {}
	t.Cleanup(func() { keeperGoneSleep = savedSleep })
	for _, tc := range []struct {
		name, listing string
		rc            int
		wantRemovals  int
	}{
		{"stopped", "abc123 exited\n", 0, 1},
		{"running", "abc123 running\n", 0, 0},
		{"could not ask", "", 125, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			saved := keeperGoneAttempts
			keeperGoneAttempts = 3
			t.Cleanup(func() { keeperGoneAttempts = saved })
			removed, removals := false, 0
			k := confirmGoneKeeper(func(argv []string, _ string, _ []string, _ time.Duration) ExecResult {
				if len(argv) > 1 && argv[1] == "rm" {
					removals++
					removed = true
					return ExecResult{Ran: true}
				}
				if removed {
					return ExecResult{Ran: true}
				}
				return ExecResult{Ran: true, RC: tc.rc, Stdout: tc.listing}
			})
			gone := k.confirmGone()
			if gone != (tc.wantRemovals == 1) || removals != tc.wantRemovals {
				t.Errorf("gone=%t after %d removals, want %d removals", gone, removals, tc.wantRemovals)
			}
		})
	}
}

// TestAKeeperTeardownAsksTheRuntimeOnceAboutTheContainer (CBT-D6): from the stop on, a keeper that
// ends its jail runs ONE teardown `ps` (confirmGone's), not that one plus the teardown chain's own
// existence probe. The independent client-exit watcher still checks whether the container runs.
// The jail it cannot end keeps its sockets dir and its two records (HSD-1, JL-D65).
func TestAKeeperTeardownAsksTheRuntimeOnceAboutTheContainer(t *testing.T) {
	psAfterStop := func(f *keeperFixture) []string {
		f.jail.mu.Lock()
		defer f.jail.mu.Unlock()
		var ps []string
		stopped := false
		for _, c := range f.jail.calls {
			if strings.Contains(c, " stop ") {
				stopped = true
			}
			if stopped && strings.Contains(c, " ps ") {
				ps = append(ps, c)
			}
		}
		return ps
	}
	endWith := func(t *testing.T, stuck bool) (*keeperFixture, func()) {
		var session *sessionLock
		var stopped atomic.Bool
		clientProbeStarted, clientProbeDone := make(chan struct{}), make(chan struct{})
		allowClientProbe := make(chan struct{})
		var releaseOnce sync.Once
		releaseClientProbe := func() { releaseOnce.Do(func() { close(allowClientProbe) }) }
		t.Cleanup(releaseClientProbe)
		f := startKeeperFixtureWith(t, true, func(p *keeperPlan) {
			lock, _, err := takeSessionLock(p.Cname)
			if err != nil {
				t.Fatal(err)
			}
			session = lock
		}, func(o *Options) {
			base := o.Exec
			o.Exec = func(argv []string, dir string, env []string, timeout time.Duration) ExecResult {
				if len(argv) > 1 && argv[1] == "stop" {
					stopped.Store(true)
				}
				// fakeJail's shell client exits on stop, or finish kills it if stuck.
				// watchContainer independently confirms that exit with ps -q, which can
				// race confirmGone's listing.
				// Hold that check before recording it so the teardown assertions see only
				// teardown's probes, then release and verify the client's check as well.
				if stopped.Load() && len(argv) > 2 && argv[1] == "ps" && argv[2] == "-q" {
					close(clientProbeStarted)
					<-allowClientProbe
					result := base(argv, dir, env, timeout)
					close(clientProbeDone)
					return result
				}
				return base(argv, dir, env, timeout)
			}
		})
		if !f.relay() {
			t.Fatalf("the relay ended before ready:\n%s", f.errOut.String())
		}
		f.jail.mu.Lock()
		f.jail.stuck = stuck
		f.jail.mu.Unlock()
		session.release()
		if rc := f.wait(); rc != 0 {
			t.Errorf("the keeper ended %d", rc)
		}
		select {
		case <-clientProbeStarted:
		case <-time.After(30 * time.Second):
			t.Fatal("the client-exit watcher never asked whether the container still runs")
		}
		return f, func() {
			before := psAfterStop(f)
			releaseClientProbe()
			select {
			case <-clientProbeDone:
			case <-time.After(30 * time.Second):
				t.Fatal("the client-exit watcher did not finish its running-container check")
			}
			after := psAfterStop(f)
			if len(after) != len(before)+1 || !slices.Equal(after[:len(before)], before) ||
				!strings.Contains(after[len(before)], "ps -q --filter name=^/"+f.cname+"$") {
				t.Errorf("the client-exit watcher must add exactly its independent running-container check: before=%q, after=%q", before, after)
			}
		}
	}
	t.Run("ended", func(t *testing.T) {
		f, confirmClientExit := endWith(t, false)
		defer confirmClientExit()
		if ps := psAfterStop(f); len(ps) != 1 {
			t.Errorf("the keeper's teardown ran %d `ps` after the stop, want confirmGone's one: %q", len(ps), ps)
		} else if !strings.Contains(ps[0], "ps -a --filter name=^/"+f.cname+"$ --format {{.ID}} {{.State}}") {
			t.Errorf("the teardown's probe was not confirmGone's one tri-state listing: %q", ps[0])
		}
		if _, err := os.Stat(f.plan.SocketsDir); !os.IsNotExist(err) {
			t.Errorf("the host services dir of a jail confirmed gone is still there (%v)", err)
		}
	})
	t.Run("unkept", func(t *testing.T) {
		saved := keeperGoneAttempts
		keeperGoneAttempts = 3
		t.Cleanup(func() { keeperGoneAttempts = saved })
		f, confirmClientExit := endWith(t, true)
		defer confirmClientExit()
		// Three confirmGone looks, each the one tri-state listing, then the chain's OWN existence
		// probe: with no proven-absent answer to reuse it must ask before it touches the sockets
		// dir (HSD-1).
		ps := psAfterStop(f)
		if len(ps) != 4 {
			t.Fatalf("the keeper asked %d times (3 looks and the chain's probe): %q", len(ps), ps)
		}
		for _, c := range ps[:3] {
			if !strings.Contains(c, "{{.ID}} {{.State}}") {
				t.Errorf("a look was not the one tri-state listing: %q", c)
			}
		}
		if !strings.Contains(ps[3], "ps -a -q") {
			t.Errorf("the chain's probe of a jail it could not prove gone was %q", ps[3])
		}
		if _, err := os.Stat(f.plan.SocketsDir); err != nil {
			t.Errorf("the host services dir of a jail still running was removed (%v)", err)
		}
		if _, ok := readKeeperRecord(f.cname); !ok {
			t.Error("the start record of a jail still running was removed")
		}
	})
}

// endJailKeeper is a keeper ready to endJail with a stop, a live host service whose stop func is
// stopFn, and a runtime answering through exec.
func endJailKeeper(t *testing.T, socketsDir string, stopFn func(), exec func([]string, string, []string, time.Duration) ExecResult) (*keeper, *Options) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	emptyLoopholeDirs(t)
	o := goldenOptions(t.TempDir(), t.TempDir())
	o.Exec = exec
	o.initPerf("yolo-end-jail")
	closed := make(chan struct{})
	close(closed)
	k := &keeper{
		o:       o,
		plan:    &keeperPlan{Cname: "yolo-end-jail", Runtime: "podman", SocketsDir: socketsDir},
		sink:    &keeperSink{log: &bytes.Buffer{}},
		jm:      &jailMain{exited: closed},
		handles: []loopholeDaemon{{name: "test-service", stop: stopFn}},
	}
	return k, o
}

// TestEndJailStopsProcessesBesideTheContainerStopAndGatesTheRestOnItsEnd (CBT-D7): the host
// services' processes go down while the runtime's stop and the existence looks are still in flight
// (the stop below does not return until a service's stop() is running), and nothing that needs the
// container gone (sockets dir, config capture) happens until confirmGone has answered. A jail
// confirmGone cannot end keeps its sockets dir and keeps its dir, with its processes down and its owner-PID file back (JL-D65).
func TestEndJailStopsProcessesBesideTheContainerStopAndGatesTheRestOnItsEnd(t *testing.T) {
	savedAttempts, savedSleep := keeperGoneAttempts, keeperGoneSleep
	keeperGoneAttempts = 2
	keeperGoneSleep = func(time.Duration) {}
	t.Cleanup(func() { keeperGoneAttempts, keeperGoneSleep = savedAttempts, savedSleep })
	for _, gone := range []bool{true, false} {
		t.Run(fmt.Sprintf("gone=%t", gone), func(t *testing.T) {
			socketsDir := t.TempDir()
			entered, release := make(chan struct{}), make(chan struct{})
			var enteredOnce sync.Once
			var stopArgv string
			var psCalls int
			var psBeforeGone atomic.Bool
			var captured atomic.Bool
			var socketsAtFirstPS, capturedAtFirstPS atomic.Bool
			var k *keeper
			k, o := endJailKeeper(t, socketsDir,
				func() {
					enteredOnce.Do(func() { close(entered) })
					<-release
				},
				func(argv []string, _ string, _ []string, _ time.Duration) ExecResult {
					switch {
					case len(argv) > 1 && argv[1] == "stop":
						stopArgv = strings.Join(argv, " ")
						select {
						case <-entered: // the service's stop() is already running beside this stop
						case <-time.After(10 * time.Second):
							t.Error("the container stop ran before the host services' processes began stopping")
						}
					case len(argv) > 1 && argv[1] == "ps":
						psCalls++
						if psCalls == 1 {
							_, err := os.Stat(socketsDir)
							socketsAtFirstPS.Store(err == nil)
							capturedAtFirstPS.Store(captured.Load())
							close(release) // the service finishes its stop while the looks go on
						}
						if gone && psCalls >= 2 {
							return ExecResult{Ran: true}
						}
						psBeforeGone.Store(true)
						return ExecResult{Ran: true, Stdout: "abc123 running\n"}
					}
					return ExecResult{Ran: true}
				})
			o.CaptureOnTerminate = func(_, _, _ string) { captured.Store(true) }
			k.endJail("test", true)
			if !strings.Contains(stopArgv, "stop -t 2 yolo-end-jail") {
				t.Errorf("the container stop was %q, want podman's 2 s grace", stopArgv)
			}
			if !socketsAtFirstPS.Load() || capturedAtFirstPS.Load() {
				t.Errorf("before confirmGone answered: sockets dir present=%t, capture ran=%t; want present and not run",
					socketsAtFirstPS.Load(), capturedAtFirstPS.Load())
			}
			_, statErr := os.Stat(socketsDir)
			if gone {
				if !os.IsNotExist(statErr) || !captured.Load() || k.jailLeft {
					t.Errorf("a jail confirmed gone: sockets dir err=%v, captured=%t, jailLeft=%t", statErr, captured.Load(), k.jailLeft)
				}
				if psCalls != 2 {
					t.Errorf("the runtime was asked %d times about the container, want only confirmGone's 2 looks", psCalls)
				}
				if o.windowAEventsBound != keeperWindowAEventsTimeout {
					t.Errorf("the keeper's Window A bound is %s, want %s", o.windowAEventsBound, keeperWindowAEventsTimeout)
				}
				return
			}
			if statErr != nil || !k.jailLeft {
				t.Errorf("a jail still running: sockets dir err=%v, jailLeft=%t; want the dir kept and the jail unkept",
					statErr, k.jailLeft)
			}
			if _, ok := readOwnerPID("yolo-end-jail"); !ok {
				t.Error("the unkept jail has no owner-PID file")
			}
		})
	}
}
