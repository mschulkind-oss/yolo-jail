package cli

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/selfupdate"
	"github.com/mschulkind-oss/yolo-jail/internal/storegc"
)

type gcMemFS struct{ files map[string]string }

func (m *gcMemFS) ReadFile(p string) ([]byte, error) {
	if s, ok := m.files[p]; ok {
		return []byte(s), nil
	}
	return nil, os.ErrNotExist
}
func (m *gcMemFS) WriteFile(p string, b []byte) error { m.files[p] = string(b); return nil }
func (m *gcMemFS) Remove(p string) error              { delete(m.files, p); return nil }

// gcHarness is the managed-host hook over an in-memory OS: no real unit is ever written.
type gcHarness struct {
	fs      *gcMemFS
	cmds    []string
	loaded  bool
	noUser  bool
	env     map[string]string
	enabled bool
	ch      selfupdate.Channel
	stderr  bytes.Buffer
	now     time.Time
}

func newGCHarness() *gcHarness {
	return &gcHarness{
		fs: &gcMemFS{files: map[string]string{}}, env: map[string]string{}, enabled: true,
		ch: selfupdate.Channel{Kind: selfupdate.KindSnapshot, Exe: "/home/u/go/bin/yolo"}, now: time.Unix(1_000_000, 0),
	}
}

func (h *gcHarness) deps() storeGCHookDeps {
	return storeGCHookDeps{
		getenv:  func(k string) string { return h.env[k] },
		enabled: func() bool { return h.enabled },
		channel: func() selfupdate.Channel { return h.ch },
		scheduler: func(exe string) *storegc.Scheduler {
			return &storegc.Scheduler{
				Platform: storegc.Systemd{}, Home: "/home/u", Exe: exe, FS: h.fs, StatusPath: "/state/scheduler.json",
				Now: func() time.Time { return h.now },
				Run: func(name string, args ...string) (string, error) {
					line := name + " " + strings.Join(args, " ")
					h.cmds = append(h.cmds, line)
					switch {
					case h.noUser && args[1] == "show-environment":
						return "Failed to connect to bus", errors.New("exit 1")
					case args[1] == "is-enabled":
						if h.loaded {
							return "", nil
						}
						return "", errors.New("disabled")
					case args[1] == "enable":
						h.loaded = true
					case args[1] == "disable":
						h.loaded = false
					}
					return "", nil
				},
			}
		},
		stderr: &h.stderr,
	}
}

func (h *gcHarness) opportunity(sub string, args ...string) {
	maybeReconcileStoreGC(sub, append([]string{sub}, args...), h.deps())
}

const gcTimer = "/home/u/.config/systemd/user/yolo-store-gc.timer"

func TestManagedHostOpportunityInstallsRepairsAndRemovesTheScheduler(t *testing.T) {
	h := newGCHarness()
	h.opportunity("check")
	if _, ok := h.fs.files[gcTimer]; !ok || !h.loaded {
		t.Fatalf("a managed host opportunity must install and enable the timer: files=%v loaded=%v", h.fs.files, h.loaded)
	}
	if !strings.Contains(h.fs.files["/home/u/.config/systemd/user/yolo-store-gc.service"], "/home/u/go/bin/yolo internal store-gc") {
		t.Error("the service does not run this yolo's `internal store-gc`")
	}
	if h.stderr.Len() != 0 {
		t.Errorf("a healthy install is quiet: %q", h.stderr.String())
	}

	n := len(h.cmds)
	h.opportunity("check")
	if len(h.cmds) != n {
		t.Errorf("a healthy, fresh registration must cost no command, ran %v", h.cmds[n:])
	}

	delete(h.fs.files, gcTimer) // interrupted setup
	h.opportunity("check")
	if _, ok := h.fs.files[gcTimer]; !ok {
		t.Error("interrupted setup was not repaired on the next opportunity")
	}

	h.enabled = false // store_maintenance = false
	h.opportunity("check")
	if _, ok := h.fs.files[gcTimer]; ok || h.loaded {
		t.Errorf("opt-out must remove the registration: files=%v loaded=%v", h.fs.files, h.loaded)
	}
}

func TestUnavailableUserSchedulingIsReportedOncePerChangeAndRetried(t *testing.T) {
	h := newGCHarness()
	h.noUser = true
	h.opportunity("check")
	if !strings.Contains(h.stderr.String(), "degraded to event/launch-only") || !strings.Contains(h.stderr.String(), "retries") {
		t.Fatalf("degraded mode must be disclosed with its next step: %q", h.stderr.String())
	}
	h.stderr.Reset()
	h.opportunity("check")
	if h.stderr.Len() != 0 {
		t.Errorf("an unchanged degraded state is not repeated: %q", h.stderr.String())
	}
	h.noUser = false
	h.opportunity("check")
	if !h.loaded {
		t.Error("registration was not retried at the next opportunity")
	}
}

func TestSchedulerHookSkipsJailsCIDevelopmentUpdateAndHelp(t *testing.T) {
	cases := map[string]func(h *gcHarness){
		"jail":        func(h *gcHarness) { h.env["YOLO_VERSION"] = "1" },
		"ci":          func(h *gcHarness) { h.env["CI"] = "true" },
		"development": func(h *gcHarness) { h.ch.Kind = selfupdate.KindDevelopment },
		"unknown":     func(h *gcHarness) { h.ch.Kind = selfupdate.KindUnknown },
	}
	for name, set := range cases {
		h := newGCHarness()
		set(h)
		h.opportunity("check")
		if len(h.cmds) != 0 || len(h.fs.files) != 0 {
			t.Errorf("%s: scheduler touched (cmds %v, files %v)", name, h.cmds, h.fs.files)
		}
	}
	h := newGCHarness()
	h.opportunity("update")
	h.opportunity("check", "--help")
	if len(h.cmds) != 0 {
		t.Errorf("update/help must not reconcile: %v", h.cmds)
	}
}

func TestDispatchRunsTheSchedulerHookAfterTheUpdateHook(t *testing.T) {
	oldU, oldG := updateHook, storeGCHook
	t.Cleanup(func() { updateHook, storeGCHook = oldU, oldG })
	var order []string
	updateHook = func(string, []string) (int, bool) { order = append(order, "update"); return 0, false }
	storeGCHook = func(string, []string) { order = append(order, "store-gc") }
	dispatchNative("no-such-command-xyz", nil)
	if strings.Join(order, ",") != "update,store-gc" {
		t.Fatalf("hook order = %v", order)
	}
}

func TestUpdateAndDeployHaveTheNewBinaryRewriteTheScheduler(t *testing.T) {
	h := newUpdateHarness(t, testChannel)
	h.seed(t, testChannel, nil)
	var got []string
	h.d.reconcileScheduler = func(p string) { got = append(got, p) }
	if rc := updateMain([]string{"update", "--force"}, h.d); rc != 0 {
		t.Fatalf("update rc = %d: %s", rc, h.stderr.String())
	}
	if len(got) != 1 || got[0] != "/opt/homebrew/bin/yolo" {
		t.Fatalf("after `yolo update` the installed yolo on PATH must reconcile, got %v", got)
	}

	// a refused update does not touch the scheduler.
	h2 := newUpdateHarness(t, testChannel)
	h2.seed(t, testChannel, nil)
	h2.applyErr = errors.New("brew failed")
	called := false
	h2.d.reconcileScheduler = func(string) { called = true }
	if rc := updateMain([]string{"update", "--force"}, h2.d); rc == 0 || called {
		t.Fatalf("a failed update must not reconcile (rc %d, called %v)", rc, called)
	}
}

func TestStoreGCEntrypointRefusesInAJail(t *testing.T) {
	t.Setenv("YOLO_VERSION", "1")
	var out, errb bytes.Buffer
	if rc := storeGCMain(nil, &out, &errb); rc != 1 || !strings.Contains(errb.String(), "host-only") {
		t.Fatalf("rc=%d stderr=%q", rc, errb.String())
	}
	if rc := runInternal([]string{"store-gc"}); rc != 1 {
		t.Fatalf("`yolo internal store-gc` is not dispatched (rc %d)", rc)
	}
}

func TestStoreGCEntrypointRejectsUnknownArguments(t *testing.T) {
	t.Setenv("YOLO_VERSION", "")
	var out, errb bytes.Buffer
	if rc := storeGCMain([]string{"--bogus"}, &out, &errb); rc != 2 {
		t.Fatalf("rc = %d", rc)
	}
}

func TestStoreGCPassRunsUnifiedCoordinator(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("YOLO_VERSION", "")

	// Seed a stamped host archive bucket set so we can verify storeGCPass is not a no-op.
	archiveDir := filepath.Join(paths.GlobalStorage(), "archive", "briefing")
	for _, st := range []string{"20260101-000000", "20260102-000000", "20260103-000000", "20260104-000000"} {
		p := filepath.Join(archiveDir, st, "file")
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("b"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	c := storegc.New(time.Now)
	pass := c.NewPass()
	res, err := storeGCPass(pass, func() bool { return false })
	if err != nil {
		t.Fatalf("storeGCPass: %v", err)
	}
	if _, err := os.Stat(filepath.Join(archiveDir, "20260101-000000")); !os.IsNotExist(err) {
		entries, _ := os.ReadDir(archiveDir)
		t.Fatalf("expected storeGCPass to prune oldest stamped archive bucket, stat err=%v, res=%+v, entries=%d, gs=%s", err, res, len(entries), paths.GlobalStorage())
	}
}
