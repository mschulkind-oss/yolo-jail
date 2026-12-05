package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/selfupdate"
	"github.com/mschulkind-oss/yolo-jail/internal/storegc"
	"time"
)

// storegc.go is the hidden `yolo internal store-gc` entrypoint and the managed-host hooks that
// install, repair, upgrade and remove its user-level scheduler (GC-D2,
// docs/design/automatic-store-gc.md#scheduling-lifecycle-and-availability).

// storeGCPass is the unified maintenance pass the entrypoint runs. The family authority
// adapters (docs/design/automatic-store-gc-plan.md, Task t4) plug in here; until they do the
// pass has nothing to reclaim and reports nothing pending, so the scheduler lifecycle and the
// pacing are real while a pass is a no-op.
var storeGCPass storegc.PassFunc = func(*storegc.Pass, func() bool) (storegc.PassResult, error) {
	return storegc.PassResult{}, nil
}

func storeGCDir() string { return filepath.Join(paths.GlobalStorage(), "store-gc") }

func storeGCStatePath() string  { return filepath.Join(storeGCDir(), "state.json") }
func storeGCStatusPath() string { return filepath.Join(storeGCDir(), "scheduler.json") }

// newStoreGCScheduler builds the scheduler over the real OS for the yolo at exe.
func newStoreGCScheduler(exe string) *storegc.Scheduler {
	return &storegc.Scheduler{
		Platform:   storegc.DefaultPlatform(os.Getuid()),
		Home:       paths.Home(),
		Exe:        exe,
		Run:        storegc.ExecCommand,
		FS:         storegc.OSFS{},
		Now:        time.Now,
		StatusPath: storeGCStatusPath(),
	}
}

// storeGCMain is `yolo internal store-gc [--reconcile|--uninstall]`.
//
//	(no flag)    one bounded pass, then arm or disarm the continuation
//	--reconcile  bring the scheduler registration to the store_maintenance setting
//	--uninstall  remove the registration (just undeploy)
func storeGCMain(args []string, stdout, stderr io.Writer) int {
	if os.Getenv("YOLO_VERSION") != "" {
		fmt.Fprintln(stderr, "yolo internal store-gc: host-only; a jail does not schedule store maintenance.")
		return 1
	}
	exe := selfupdate.Current().Exe
	if len(args) > 0 {
		switch args[0] {
		case "--reconcile", "--uninstall":
			enabled := args[0] == "--reconcile" && config.StoreMaintenanceEnabled()
			st := newStoreGCScheduler(exe).Reconcile(enabled)
			fmt.Fprintf(stdout, "store maintenance scheduler: %s (%s)\n", st.Mode, st.Action)
			if st.Reason != "" {
				fmt.Fprintf(stderr, "⚠ degraded to event/launch-only maintenance: %s\n  It is retried the next time yolo runs on this host.\n", st.Reason)
			}
			return 0
		default:
			fmt.Fprintf(stderr, "yolo internal store-gc: unknown argument %q\n", args[0])
			return 2
		}
	}
	sched := newStoreGCScheduler(exe)
	r := &storegc.Runner{
		C:       storegc.New(time.Now),
		Enabled: config.StoreMaintenanceEnabled,
		TryLock: storeGCTryLock,
		Pass:    storeGCPass,
		Load: func() storegc.RunState {
			b, err := os.ReadFile(storeGCStatePath())
			if err != nil {
				return storegc.RunState{}
			}
			return storegc.DecodeState(b)
		},
		Save: func(s storegc.RunState) error {
			b, err := storegc.EncodeState(s)
			if err != nil {
				return err
			}
			return storegc.OSFS{}.WriteFile(storeGCStatePath(), b)
		},
		Sched: sched,
	}
	out := r.Run()
	if out.Err != nil {
		fmt.Fprintf(stderr, "yolo internal store-gc: %v (next attempt in %s)\n", out.Err, out.Next)
		return 1
	}
	return 0
}

// storeGCTryLock takes the unified nonblocking pass lock, the one launch housekeeping holds
// for its pass, so concurrent requests coalesce into the pass already running.
func storeGCTryLock() (func(), bool) {
	p := run.HousekeepingPassLockPath()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return nil, false
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, false
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, false
	}
	return func() { _ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN); f.Close() }, true
}

// storeGCHookDeps are the seams of the managed-host opportunity hook.
type storeGCHookDeps struct {
	getenv    func(string) string
	enabled   func() bool
	channel   func() selfupdate.Channel
	scheduler func(exe string) *storegc.Scheduler
	stderr    io.Writer
}

func defaultStoreGCHookDeps() storeGCHookDeps {
	return storeGCHookDeps{
		getenv: os.Getenv, enabled: config.StoreMaintenanceEnabled, channel: selfupdate.Current,
		scheduler: newStoreGCScheduler, stderr: os.Stderr,
	}
}

// storeGCHook runs in dispatchNative beside updateHook: every host command is a managed host
// opportunity to install a missing registration, repair an interrupted one, rewrite it for an
// upgraded launcher, retry a degraded one, or remove it after an opt-out. It is silent when
// healthy, and when user scheduling is unavailable it says so once per status change.
var storeGCHook = func(sub string, args []string) {
	if testing.Testing() {
		return // a test binary must never register a scheduler on the machine running it
	}
	maybeReconcileStoreGC(sub, args, defaultStoreGCHookDeps())
}

func maybeReconcileStoreGC(sub string, args []string, d storeGCHookDeps) {
	if d.getenv("YOLO_VERSION") != "" || d.getenv("CI") != "" || sub == "update" || subcommandHelpRequested(sub, args) {
		return
	}
	ch := d.channel()
	// A development bundle's binary is reaped with its bundle, and an unidentified one is not
	// ours to register.
	if ch.Kind == selfupdate.KindDevelopment || ch.Kind == selfupdate.KindUnknown || ch.Exe == "" {
		return
	}
	enabled := d.enabled()
	s := d.scheduler(ch.Exe)
	if _, ok := s.Quick(enabled); ok {
		return
	}
	prev := readStoreGCStatus(s)
	st := s.Reconcile(enabled)
	if st.Mode == storegc.ModeDegraded && (prev.Mode != storegc.ModeDegraded || prev.Reason != st.Reason) {
		fmt.Fprintf(d.stderr, "⚠ automatic store maintenance is degraded to event/launch-only: %s\n"+
			"  yolo retries registering its user scheduler the next time it runs on this host.\n", st.Reason)
	}
}

func readStoreGCStatus(s *storegc.Scheduler) storegc.Status {
	var st storegc.Status
	if b, err := s.FS.ReadFile(s.StatusPath); err == nil {
		_ = json.Unmarshal(b, &st)
	}
	return st
}

// reconcileStoreGCWith asks the yolo installed at exe to bring its own scheduler registration to
// the current setting. The NEW binary renders its own units, so an upgrade rewrites them for it.
// Best effort: a failure leaves the next managed host opportunity to repair it.
func reconcileStoreGCWith(exe string, stderr io.Writer) {
	cmd := exec.Command(exe, "internal", "store-gc", "--reconcile")
	cmd.Stdout, cmd.Stderr = io.Discard, stderr
	_ = cmd.Run()
}
