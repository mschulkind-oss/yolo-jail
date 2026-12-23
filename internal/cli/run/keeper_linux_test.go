//go:build linux

package run

import (
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// TestAKeepersChildGetsTheDeathSignal: on Linux the kernel sends a keeper's child SIGTERM when the
// keeper dies, however it dies (JL-D32).
func TestAKeepersChildGetsTheDeathSignal(t *testing.T) {
	attr := &syscall.SysProcAttr{Setsid: true}
	setChildDeathSignal(attr)
	if attr.Pdeathsig != syscall.SIGTERM || !attr.Setsid {
		t.Errorf("attr = %+v, want Pdeathsig SIGTERM and the session kept", attr)
	}
}

// TestAKeepersSelfExecsRunItsOwnInode is JL-D5: a keeper's scratch remover and daemons run the binary
// the keeper was exec'd from, /proc/self/exe, never the path `just install` may have replaced; a
// launch's still resolve its path.
func TestAKeepersSelfExecsRunItsOwnInode(t *testing.T) {
	pin := fixturePin(t, []byte("a yolo"))
	o := &Options{keeperMode: true, helperPin: &pin}
	if got, err := o.selfExecArgv([]string{"yolo", "internal", "scratch-rm"}); err != nil || got[0] != "/proc/self/exe" || got[1] != "internal" {
		t.Errorf("a keeper's self-exec is %q (%v)", got, err)
	}
	launch := &Options{helperPin: &pin}
	if got, err := launch.selfExecArgv([]string{"yolo", "internal"}); err != nil || got[0] != pin.Path {
		t.Errorf("a launch's self-exec is %q (%v), want its pin %s", got, err, pin.Path)
	}
	if got, err := o.selfExecArgv([]string{"/usr/bin/other", "x"}); err != nil || got[0] != "/usr/bin/other" {
		t.Errorf("a non-yolo argv was rewritten: %q (%v)", got, err)
	}
}

// TestASignalledKeeperSkipsPodmanDuringSystemdSessionShutdown verifies that when SIGTERM arrives
// while systemd --user is shutting down (systemctl --user is-system-running == "stopping"), the
// keeper skips podman CLI teardown (avoiding spawning catatonit inside its dying .scope and
// avoiding N-keeper DB contention) and exits 128+SIGTERM without waiting on session locks.
func TestASignalledKeeperSkipsPodmanDuringSystemdSessionShutdown(t *testing.T) {
	t.Run("after ready", func(t *testing.T) {
		var session *sessionLock
		var mu sync.Mutex
		var callsAfterTerm []string
		var termSent atomic.Bool
		var shutdownChecked atomic.Bool
		f := startKeeperFixtureWith(t, true, func(p *keeperPlan) {
			lock, _, err := takeSessionLock(p.Cname)
			if err != nil {
				t.Fatal(err)
			}
			session = lock
		}, func(o *Options) {
			o.LookPath = func(name string) (string, bool) {
				if name == "systemctl" {
					return "/usr/bin/systemctl", true
				}
				return "", false
			}
			baseExec := o.Exec
			o.Exec = func(argv []string, dir string, env []string, timeout time.Duration) ExecResult {
				if len(argv) >= 3 && argv[0] == "/usr/bin/systemctl" && argv[1] == "--user" && argv[2] == "is-system-running" {
					shutdownChecked.Store(true)
					return ExecResult{Ran: true, RC: 1, Stdout: "stopping\n"}
				}
				// Exempt the pre-signal container watcher (`podman wait`) and `awaitRunning`
				// liveness probe (`podman ps`) that may still be in flight when SIGTERM arrives.
				if termSent.Load() && !(len(argv) > 1 && (argv[1] == "wait" || argv[1] == "ps")) {
					mu.Lock()
					callsAfterTerm = append(callsAfterTerm, strings.Join(argv, " "))
					mu.Unlock()
				}
				return baseExec(argv, dir, env, timeout)
			}
		})
		defer session.release()
		if !f.relay() {
			t.Fatalf("the relay ended before ready:\n%s", f.errOut.String())
		}
		termSent.Store(true)
		f.signals <- syscall.SIGTERM
		// Must exit promptly even while session still holds its lock (no 30s keeperSessionsWait).
		if rc := f.wait(); rc != 128+int(syscall.SIGTERM) {
			t.Errorf("the keeper exited %d, want %d", rc, 128+int(syscall.SIGTERM))
		}
		if !shutdownChecked.Load() {
			t.Error("keeper never checked systemctl --user is-system-running on SIGTERM")
		}
		mu.Lock()
		gotCalls := append([]string(nil), callsAfterTerm...)
		mu.Unlock()
		for _, c := range gotCalls {
			if strings.HasPrefix(c, "podman ") {
				t.Errorf("keeper invoked podman during systemd session shutdown: %q", c)
			}
		}
		if probeKeeper(f.cname) != keeperGone {
			t.Error("the signalled keeper left its liveness lock held")
		}
		if _, ok := readKeeperRecord(f.cname); ok {
			t.Error("the signalled keeper left its start record behind")
		}
		if _, ok := readOwnerPID(f.cname); ok {
			t.Error("the signalled keeper left its owner-PID file behind")
		}
	})

	t.Run("before ready", func(t *testing.T) {
		var mu sync.Mutex
		var callsAfterTerm []string
		var termSent atomic.Bool
		f := startKeeperFixtureWith(t, false, nil, func(o *Options) {
			o.LookPath = func(name string) (string, bool) {
				if name == "systemctl" {
					return "/usr/bin/systemctl", true
				}
				return "", false
			}
			baseExec := o.Exec
			o.Exec = func(argv []string, dir string, env []string, timeout time.Duration) ExecResult {
				if len(argv) >= 3 && argv[0] == "/usr/bin/systemctl" && argv[1] == "--user" && argv[2] == "is-system-running" {
					return ExecResult{Ran: true, RC: 1, Stdout: "stopping\n"}
				}
				if termSent.Load() {
					mu.Lock()
					callsAfterTerm = append(callsAfterTerm, strings.Join(argv, " "))
					mu.Unlock()
				}
				return baseExec(argv, dir, env, timeout)
			}
		})
		ready := relayKeeper(f.progR, &f.out, &f.errOut, &f.jailOut, &f.jailErr, keeperEvents{
			running: func() {
				termSent.Store(true)
				f.signals <- syscall.SIGTERM
			},
		})
		if ready {
			t.Error("the relay saw ready from a boot interrupted by SIGTERM")
		}
		if rc := f.wait(); rc != 128+int(syscall.SIGTERM) {
			t.Errorf("the keeper exited %d, want %d", rc, 128+int(syscall.SIGTERM))
		}
		mu.Lock()
		gotCalls := append([]string(nil), callsAfterTerm...)
		mu.Unlock()
		for _, c := range gotCalls {
			if strings.HasPrefix(c, "podman ") {
				t.Errorf("keeper invoked podman during systemd session shutdown: %q", c)
			}
		}
		if probeKeeper(f.cname) != keeperGone {
			t.Error("the signalled keeper left its liveness lock held")
		}
	})
}
