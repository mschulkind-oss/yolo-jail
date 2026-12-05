package storegc

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// memFS is an in-memory FS so no test reaches a real LaunchAgents or systemd directory.
type memFS struct{ files map[string]string }

func newMemFS() *memFS { return &memFS{files: map[string]string{}} }

func (m *memFS) ReadFile(p string) ([]byte, error) {
	if s, ok := m.files[p]; ok {
		return []byte(s), nil
	}
	return nil, os.ErrNotExist
}
func (m *memFS) WriteFile(p string, b []byte) error { m.files[p] = string(b); return nil }
func (m *memFS) Remove(p string) error              { delete(m.files, p); return nil }

// fakeCmds records every command and answers from a script; it models an OS whose scheduler
// state the commands change.
type fakeCmds struct {
	log     []string
	active  map[string]bool // unit/label -> loaded
	missing map[string]bool // executables that are not on PATH
	fail    map[string]error
}

func newFakeCmds() *fakeCmds {
	return &fakeCmds{active: map[string]bool{}, missing: map[string]bool{}, fail: map[string]error{}}
}

func (f *fakeCmds) run(name string, args ...string) (string, error) {
	line := name + " " + strings.Join(args, " ")
	f.log = append(f.log, line)
	if f.missing[name] {
		return "", errors.Join(os.ErrNotExist, errNotFound)
	}
	for sub, err := range f.fail {
		if strings.Contains(line, sub) {
			return "boom", err
		}
	}
	switch {
	case name == "systemctl" && args[1] == "is-enabled":
		if f.active[args[2]] {
			return "enabled", nil
		}
		return "disabled", errors.New("exit 1")
	case name == "systemctl" && args[1] == "enable":
		f.active[args[3]] = true
	case name == "systemctl" && args[1] == "disable":
		delete(f.active, args[3])
	case name == "launchctl" && args[0] == "print":
		if f.active[args[1]] {
			return "", nil
		}
		return "", errors.New("not loaded")
	case name == "launchctl" && args[0] == "bootstrap":
		f.active["gui/501/"+strings.TrimSuffix(filepath.Base(args[2]), ".plist")] = true
	case name == "launchctl" && args[0] == "bootout":
		delete(f.active, args[1])
	}
	return "", nil
}

var errNotFound = errors.New("executable file not found in $PATH")

func (f *fakeCmds) ran(substr string) bool {
	for _, l := range f.log {
		if strings.Contains(l, substr) {
			return true
		}
	}
	return false
}

const testHome = "/home/u"

func newSched(p Platform, fs *memFS, c *fakeCmds, clock *time.Time) *Scheduler {
	return &Scheduler{
		Platform: p, Home: testHome, Exe: "/opt/yolo dir/yolo", Run: c.run, FS: fs,
		Now: func() time.Time { return *clock }, StatusPath: "/state/scheduler.json",
	}
}

func TestLaunchdPlistIsHourlyWithCatchUpAndNoPrivilege(t *testing.T) {
	plist := RenderLaunchd("/usr/local/bin/yolo")
	for _, want := range []string{
		"<string>" + LaunchdLabel + "</string>",
		"<string>/usr/local/bin/yolo</string>", "<string>internal</string>", "<string>store-gc</string>",
		"<key>StartInterval</key>\n\t<integer>3600</integer>",
		"<key>RunAtLoad</key>\n\t<true/>",
	} {
		if !strings.Contains(plist, want) {
			t.Errorf("plist lacks %q:\n%s", want, plist)
		}
	}
	for _, bad := range []string{"UserName", "sudo", "KeepAlive", "crontab"} {
		if strings.Contains(plist, bad) {
			t.Errorf("plist must not contain %q (no privilege, no resident daemon)", bad)
		}
	}
	if got := RenderLaunchd("/a&b/<yolo>"); !strings.Contains(got, "/a&amp;b/&lt;yolo&gt;") {
		t.Errorf("exe path is not XML-escaped:\n%s", got)
	}
}

func TestSystemdUnitsAreHourlyWithCatchUpAndNoLinger(t *testing.T) {
	timer, svc := RenderSystemdTimer(), RenderSystemdService("/opt/yolo dir/yolo")
	for _, want := range []string{"OnCalendar=hourly", "Persistent=true", "OnStartupSec=", "WantedBy=timers.target", "Unit=" + SystemdUnit + ".service"} {
		if !strings.Contains(timer, want) {
			t.Errorf("timer lacks %q:\n%s", want, timer)
		}
	}
	if !strings.Contains(svc, `ExecStart="/opt/yolo dir/yolo" internal store-gc`) || !strings.Contains(svc, "Type=oneshot") {
		t.Errorf("service is not a quoted oneshot:\n%s", svc)
	}
	if strings.Contains(svc, "[Install]") {
		t.Error("the service is started by the timer; only the timer is enabled")
	}
	files := Systemd{}.Files("/x/yolo")
	if files[0].Rel != ".config/systemd/user/yolo-store-gc.service" || files[1].Rel != ".config/systemd/user/yolo-store-gc.timer" {
		t.Errorf("unit paths = %q, %q", files[0].Rel, files[1].Rel)
	}
	if got := (Launchd{UID: 1}).Files("/x/yolo")[0].Rel; got != "Library/LaunchAgents/com.yolo-jail.store-gc.plist" {
		t.Errorf("plist path = %q", got)
	}
}

func platforms() map[string]Platform {
	return map[string]Platform{"systemd": Systemd{}, "launchd": Launchd{UID: 501}}
}

func TestInstallRepairUpgradeOptOutUninstallTransitions(t *testing.T) {
	for name, p := range platforms() {
		t.Run(name, func(t *testing.T) {
			fs, c, now := newMemFS(), newFakeCmds(), time.Unix(1_000_000, 0)
			s := newSched(p, fs, c, &now)

			if st := s.Reconcile(true); st.Mode != ModeScheduled || st.Action != "install" {
				t.Fatalf("first reconcile = %+v, want install", st)
			}
			for _, f := range p.Files(s.Exe) {
				if fs.files[filepath.Join(testHome, f.Rel)] != f.Content {
					t.Errorf("%s not written", f.Rel)
				}
			}
			if st := s.Reconcile(true); st.Action != "none" || st.Mode != ModeScheduled {
				t.Fatalf("idempotent reconcile = %+v", st)
			}

			// interrupted setup: a file lost (or never loaded) is repaired on the next opportunity.
			first := filepath.Join(testHome, p.Files(s.Exe)[0].Rel)
			delete(fs.files, first)
			if st := s.Reconcile(true); st.Action != "repair" || st.Mode != ModeScheduled {
				t.Fatalf("after losing a file = %+v, want repair", st)
			}
			if fs.files[first] == "" {
				t.Error("repair did not rewrite the lost file")
			}
			c.active = map[string]bool{} // loaded state lost
			if st := s.Reconcile(true); st.Action != "repair" {
				t.Fatalf("after unloading = %+v, want repair", st)
			}

			// launcher upgrade: the binary moved, so the registration is rewritten for it.
			s.Exe = "/new/yolo"
			if st := s.Reconcile(true); st.Action != "upgrade" || st.Mode != ModeScheduled {
				t.Fatalf("after exe change = %+v, want upgrade", st)
			}
			if !strings.Contains(fs.files[first]+fs.files[filepath.Join(testHome, p.Files(s.Exe)[len(p.Files(s.Exe))-1].Rel)], "/new/yolo") {
				t.Error("registration still names the old binary")
			}

			// opt-out removes the registration and its continuation.
			if st := s.Reconcile(false); st.Mode != ModeDisabled || st.Action != "remove" {
				t.Fatalf("opt-out = %+v", st)
			}
			for _, f := range p.Files(s.Exe) {
				if _, ok := fs.files[filepath.Join(testHome, f.Rel)]; ok {
					t.Errorf("%s survived opt-out", f.Rel)
				}
			}
			if len(c.active) != 0 {
				t.Errorf("still loaded after opt-out: %v", c.active)
			}
			if st := s.Reconcile(false); st.Action != "none" || st.Mode != ModeDisabled {
				t.Fatalf("second opt-out reconcile = %+v", st)
			}
			// re-enable installs again.
			if st := s.Reconcile(true); st.Action != "install" {
				t.Fatalf("re-enable = %+v", st)
			}
		})
	}
}

func TestNoPrivilegeLingeringOrCrontabEverRuns(t *testing.T) {
	for name, p := range platforms() {
		t.Run(name, func(t *testing.T) {
			fs, c, now := newMemFS(), newFakeCmds(), time.Unix(1, 0)
			s := newSched(p, fs, c, &now)
			s.Reconcile(true)
			_ = s.Continue(time.Minute)
			s.Exe = "/other"
			s.Reconcile(true)
			s.Reconcile(false)
			for _, l := range c.log {
				for _, bad := range []string{"sudo", "loginctl", "enable-linger", "crontab", "machine", "container", "podman", "--system"} {
					if strings.Contains(l, bad) {
						t.Errorf("command %q uses %q", l, bad)
					}
				}
				if strings.HasPrefix(l, "systemctl ") && !strings.HasPrefix(l, "systemctl --user ") {
					t.Errorf("systemctl without --user: %q", l)
				}
			}
		})
	}
}

func TestUnavailableUserSchedulingDegradesAndRetries(t *testing.T) {
	cases := map[string]struct {
		p       Platform
		missing string
		fail    string
	}{
		"systemctl missing":   {Systemd{}, "systemctl", ""},
		"no user session":     {Systemd{}, "", "show-environment"},
		"launchctl missing":   {Launchd{UID: 501}, "launchctl", ""},
		"bootstrap refused":   {Launchd{UID: 501}, "", "bootstrap"},
		"enable refused":      {Systemd{}, "", "enable --now"},
		"daemon-reload fails": {Systemd{}, "", "daemon-reload"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			fs, c, now := newMemFS(), newFakeCmds(), time.Unix(5, 0)
			if tc.missing != "" {
				c.missing[tc.missing] = true
			}
			if tc.fail != "" {
				c.fail[tc.fail] = errors.New("exit 1")
			}
			s := newSched(tc.p, fs, c, &now)
			st := s.Reconcile(true)
			if st.Mode != ModeDegraded || st.Reason == "" {
				t.Fatalf("status = %+v, want degraded with a reason", st)
			}
			if recorded, ok := fs.files[s.StatusPath]; !ok || !strings.Contains(recorded, `"degraded"`) {
				t.Fatalf("degraded mode not recorded: %q", recorded)
			}
			if _, ok := s.Quick(true); ok {
				t.Fatal("a degraded status must never short-circuit the retry")
			}
			// the next managed host opportunity retries once scheduling is available.
			delete(c.missing, tc.missing)
			delete(c.fail, tc.fail)
			now = now.Add(time.Minute)
			if st := s.Reconcile(true); st.Mode != ModeScheduled {
				t.Fatalf("retry = %+v, want scheduled", st)
			}
		})
	}
}

func TestQuickSkipsOnlyAHealthyFreshMatchingRegistration(t *testing.T) {
	fs, c, now := newMemFS(), newFakeCmds(), time.Unix(10_000, 0)
	s := newSched(Systemd{}, fs, c, &now)
	if _, ok := s.Quick(true); ok {
		t.Fatal("nothing recorded yet")
	}
	s.Reconcile(true)
	n := len(c.log)
	if _, ok := s.Quick(true); !ok {
		t.Fatal("healthy fresh registration should skip")
	}
	if len(c.log) != n {
		t.Fatal("Quick must run no command")
	}
	if _, ok := s.Quick(false); ok {
		t.Fatal("an opt-out must not be skipped while units exist")
	}
	fs.files[filepath.Join(testHome, Systemd{}.Files(s.Exe)[1].Rel)] = "tampered"
	if _, ok := s.Quick(true); ok {
		t.Fatal("a changed unit must not skip")
	}
	s.Reconcile(true)
	now = now.Add(RecheckEvery)
	if _, ok := s.Quick(true); ok {
		t.Fatal("a stale status must be rechecked against the platform")
	}
}

func TestContinuationIsArmedReplacedAndCleared(t *testing.T) {
	fs, c, now := newMemFS(), newFakeCmds(), time.Unix(1, 0)
	sd := newSched(Systemd{}, fs, c, &now)
	if err := sd.Continue(90 * time.Second); err != nil {
		t.Fatal(err)
	}
	if !c.ran("systemd-run --user --collect --quiet --unit=yolo-store-gc-continue --on-active=90s /opt/yolo dir/yolo internal store-gc") {
		t.Errorf("log = %v", c.log)
	}
	if !c.ran("systemctl --user stop yolo-store-gc-continue.timer") {
		t.Error("an armed continuation must be replaced, not duplicated")
	}
	_ = sd.ClearContinue()

	fs2, c2 := newMemFS(), newFakeCmds()
	ld := newSched(Launchd{UID: 501}, fs2, c2, &now)
	if err := ld.Continue(time.Minute); err != nil {
		t.Fatal(err)
	}
	plist := fs2.files[testHome+"/Library/LaunchAgents/"+LaunchdContinueLabel+".plist"]
	if !strings.Contains(plist, "<integer>60</integer>") || !strings.Contains(plist, "<false/>") {
		t.Errorf("continuation plist = %s", plist)
	}
	_ = ld.ClearContinue()
	if _, ok := fs2.files[testHome+"/Library/LaunchAgents/"+LaunchdContinueLabel+".plist"]; ok {
		t.Error("continuation plist survived ClearContinue")
	}
}
