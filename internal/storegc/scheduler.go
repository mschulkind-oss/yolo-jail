package storegc

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// scheduler.go is the user-level host scheduler lifecycle (GC-D2): a launchd user agent on
// macOS and a systemd user timer/service on Linux that request one maintenance pass an hour,
// with catch-up on startup, login, resume and upgrade.
//
// What it never does: use sudo, enable lingering, fall back to crontab, keep a resident
// daemon, or boot a stopped guest (the registration runs `yolo internal store-gc`, which
// reaches guests only through existing backend access). Every OS touch goes through the
// Scheduler's seams, so tests never reach the real ~/Library/LaunchAgents or
// ~/.config/systemd/user.

// Names the registration is installed under.
const (
	// LaunchdLabel is the launchd agent's label and its plist's basename.
	LaunchdLabel = "com.yolo-jail.store-gc"
	// LaunchdContinueLabel is the one-shot continuation agent's label.
	LaunchdContinueLabel = "com.yolo-jail.store-gc.continue"
	// SystemdUnit is the base name of the systemd service and timer.
	SystemdUnit = "yolo-store-gc"
	// SystemdContinueUnit is the transient continuation unit.
	SystemdContinueUnit = "yolo-store-gc-continue"
)

// Hourly is the recurrence interval (GC-D2).
const Hourly = time.Hour

// File is one file of a registration, its path relative to the user's home.
type File struct {
	Rel     string
	Content string
}

// CommandFunc runs an external command and returns its combined output. It is the only way the
// scheduler reaches launchctl, systemctl or systemd-run.
type CommandFunc func(name string, args ...string) (string, error)

// FS is the filesystem seam.
type FS interface {
	ReadFile(path string) ([]byte, error)
	WriteFile(path string, data []byte) error
	Remove(path string) error
}

// OSFS is the real filesystem: writes are a temporary file renamed into place, so an interrupted
// write never leaves a half-written unit.
type OSFS struct{}

func (OSFS) ReadFile(p string) ([]byte, error) { return os.ReadFile(p) }

func (OSFS) WriteFile(p string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), "."+filepath.Base(p)+".*")
	if err != nil {
		return err
	}
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if werr != nil || cerr != nil {
		_ = os.Remove(tmp.Name())
		return errors.Join(werr, cerr)
	}
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	if err := os.Rename(tmp.Name(), p); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	return nil
}

func (OSFS) Remove(p string) error {
	if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// ExecCommand is the real CommandFunc.
func ExecCommand(name string, args ...string) (string, error) {
	out, err := exec.Command(name, args...).CombinedOutput()
	return string(out), err
}

// Platform is one OS's scheduler: what it renders and the commands that register it.
type Platform interface {
	// Name is "launchd" or "systemd".
	Name() string
	// Files renders the registration for the yolo at exe.
	Files(exe string) []File
	// Available reports why user scheduling is unavailable, or "" when it can be used.
	Available(run CommandFunc) string
	// Active reports whether the registration is loaded.
	Active(run CommandFunc) bool
	// Activate loads (or reloads, after an upgrade) the registration.
	Activate(run CommandFunc, files []File, reload bool, home string) error
	// Deactivate unloads the registration and its continuation.
	Deactivate(run CommandFunc) error
	// Continue arms the one-shot continuation after d.
	Continue(run CommandFunc, fsys FS, home, exe string, d time.Duration) error
	// ClearContinue disarms it.
	ClearContinue(run CommandFunc, fsys FS, home string) error
}

// Mode is where the scheduler stands.
type Mode string

const (
	// ModeScheduled: the registration is installed and loaded.
	ModeScheduled Mode = "scheduled"
	// ModeDisabled: the user opted out; nothing is registered.
	ModeDisabled Mode = "disabled"
	// ModeDegraded: user scheduling is unavailable, so maintenance runs on events and at launch
	// only. Registration is retried at the next managed host opportunity.
	ModeDegraded Mode = "degraded"
)

// Status is the outcome of one Reconcile.
type Status struct {
	Mode Mode `json:"mode"`
	// Action is what this call did: "none", "install", "repair", "upgrade" or "remove".
	Action string `json:"action"`
	// Reason says why a mode is degraded.
	Reason string    `json:"reason,omitempty"`
	At     time.Time `json:"at"`
	// Exe is the yolo the registration ran at the time.
	Exe string `json:"exe,omitempty"`
}

// Scheduler manages the registration through its seams.
type Scheduler struct {
	Platform Platform
	// Home is the user's home directory.
	Home string
	// Exe is the absolute path of the yolo the registration runs.
	Exe string
	Run CommandFunc
	FS  FS
	Now func() time.Time
	// StatusPath records the last status for `yolo check` and `yolo stores`.
	StatusPath string
}

func (s *Scheduler) path(f File) string { return filepath.Join(s.Home, f.Rel) }

// Reconcile brings the registration to what enabled asks for. It is idempotent and cheap when
// nothing differs, so every managed host opportunity (a launch, `yolo update`, `just deploy`)
// may call it: that is how interrupted setup is detected and repaired, how a launcher upgrade
// rewrites the registration for the new binary, and how a degraded installation retries.
func (s *Scheduler) Reconcile(enabled bool) Status {
	st := s.reconcile(enabled)
	st.At, st.Exe = s.Now(), s.Exe
	s.record(st)
	return st
}

// RecheckEvery is how long a recorded healthy status is trusted before the platform is asked
// again; the files themselves are compared on every call.
const RecheckEvery = time.Hour

// Quick reports whether a managed host opportunity can skip Reconcile: the last recorded status
// is healthy for this exe and still fresh, and the registration files are as rendered (or, for
// an opt-out, absent). It reads files only and runs no command.
func (s *Scheduler) Quick(enabled bool) (Status, bool) {
	b, err := s.FS.ReadFile(s.StatusPath)
	if err != nil {
		return Status{}, false
	}
	var last Status
	if json.Unmarshal(b, &last) != nil || last.Exe != s.Exe || s.Now().Sub(last.At) >= RecheckEvery || s.Now().Before(last.At) {
		return Status{}, false
	}
	want := ModeScheduled
	if !enabled {
		want = ModeDisabled
	}
	if last.Mode != want {
		return Status{}, false
	}
	for _, f := range s.Platform.Files(s.Exe) {
		got, err := s.FS.ReadFile(s.path(f))
		switch {
		case enabled && (err != nil || string(got) != f.Content):
			return Status{}, false
		case !enabled && err == nil:
			return Status{}, false
		}
	}
	return last, true
}

func (s *Scheduler) reconcile(enabled bool) Status {
	files := s.Platform.Files(s.Exe)
	if !enabled {
		return s.remove(files)
	}
	if why := s.Platform.Available(s.Run); why != "" {
		return Status{Mode: ModeDegraded, Action: "none", Reason: why}
	}
	present, stale := 0, 0
	for _, f := range files {
		got, err := s.FS.ReadFile(s.path(f))
		switch {
		case err != nil:
		case string(got) == f.Content:
			present++
		default:
			present++
			stale++
		}
	}
	active := s.Platform.Active(s.Run)
	if present == len(files) && stale == 0 && active {
		return Status{Mode: ModeScheduled, Action: "none"}
	}
	action := "install"
	switch {
	case present == len(files) && stale > 0 && active:
		action = "upgrade"
	case present > 0 || active:
		action = "repair"
	}
	for _, f := range files {
		if err := s.FS.WriteFile(s.path(f), []byte(f.Content)); err != nil {
			return Status{Mode: ModeDegraded, Action: action, Reason: "cannot write " + s.path(f) + ": " + err.Error()}
		}
	}
	if err := s.Platform.Activate(s.Run, files, action != "install", s.Home); err != nil {
		return Status{Mode: ModeDegraded, Action: action, Reason: err.Error()}
	}
	return Status{Mode: ModeScheduled, Action: action}
}

func (s *Scheduler) remove(files []File) Status {
	had := s.Platform.Active(s.Run)
	for _, f := range files {
		if _, err := s.FS.ReadFile(s.path(f)); err == nil {
			had = true
		}
	}
	if !had {
		return Status{Mode: ModeDisabled, Action: "none"}
	}
	var errs []error
	if err := s.Platform.Deactivate(s.Run); err != nil {
		errs = append(errs, err)
	}
	if err := s.Platform.ClearContinue(s.Run, s.FS, s.Home); err != nil {
		errs = append(errs, err)
	}
	for _, f := range files {
		if err := s.FS.Remove(s.path(f)); err != nil {
			errs = append(errs, err)
		}
	}
	if len(errs) > 0 {
		return Status{Mode: ModeDegraded, Action: "remove", Reason: errors.Join(errs...).Error()}
	}
	return Status{Mode: ModeDisabled, Action: "remove"}
}

func (s *Scheduler) record(st Status) {
	if s.StatusPath == "" {
		return
	}
	b, err := json.Marshal(st)
	if err == nil {
		_ = s.FS.WriteFile(s.StatusPath, b)
	}
}

// Continue arms a one-shot continuation, replacing any armed one (concurrent requests coalesce).
func (s *Scheduler) Continue(d time.Duration) error {
	return s.Platform.Continue(s.Run, s.FS, s.Home, s.Exe, d)
}

// ClearContinue disarms the continuation.
func (s *Scheduler) ClearContinue() error {
	return s.Platform.ClearContinue(s.Run, s.FS, s.Home)
}

// ---- launchd -------------------------------------------------------------------------

// Launchd is the macOS platform. UID is the user's numeric id (the gui/<uid> domain).
type Launchd struct{ UID int }

func (Launchd) Name() string { return "launchd" }

func (l Launchd) domain() string { return "gui/" + strconv.Itoa(l.UID) }

func launchdRel(label string) string { return filepath.Join("Library", "LaunchAgents", label+".plist") }

// RenderLaunchd renders the hourly agent. RunAtLoad gives catch-up at login and after an
// upgrade's reload; StartInterval fires after a wake for a missed hour.
func RenderLaunchd(exe string) string {
	return launchdPlist(LaunchdLabel, exe, Hourly, true)
}

func launchdPlist(label, exe string, every time.Duration, runAtLoad bool) string {
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>%s</string>
	<key>ProgramArguments</key>
	<array>
		<string>%s</string>
		<string>internal</string>
		<string>store-gc</string>
	</array>
	<key>StartInterval</key>
	<integer>%d</integer>
	<key>RunAtLoad</key>
	<%t/>
	<key>ProcessType</key>
	<string>Background</string>
	<key>LowPriorityIO</key>
	<true/>
</dict>
</plist>
`, label, xmlEscape(exe), int(every.Seconds()), runAtLoad)
}

func xmlEscape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}

func (Launchd) Files(exe string) []File {
	return []File{{Rel: launchdRel(LaunchdLabel), Content: RenderLaunchd(exe)}}
}

func (Launchd) Available(run CommandFunc) string {
	if _, err := run("launchctl", "version"); err != nil {
		return "launchctl is unavailable: " + errText(err)
	}
	return ""
}

func (l Launchd) Active(run CommandFunc) bool {
	_, err := run("launchctl", "print", l.domain()+"/"+LaunchdLabel)
	return err == nil
}

func (l Launchd) Activate(run CommandFunc, files []File, reload bool, home string) error {
	plist := filepath.Join(home, launchdRel(LaunchdLabel))
	if reload {
		_, _ = run("launchctl", "bootout", l.domain()+"/"+LaunchdLabel)
	}
	if out, err := run("launchctl", "bootstrap", l.domain(), plist); err != nil {
		return fmt.Errorf("launchctl bootstrap failed: %s", strings.TrimSpace(out+" "+errText(err)))
	}
	return nil
}

func (l Launchd) Deactivate(run CommandFunc) error {
	if !l.Active(run) {
		return nil
	}
	if out, err := run("launchctl", "bootout", l.domain()+"/"+LaunchdLabel); err != nil {
		return fmt.Errorf("launchctl bootout failed: %s", strings.TrimSpace(out+" "+errText(err)))
	}
	return nil
}

// Continue installs a one-shot agent whose interval is d. It is booted out by the pass that
// next finds nothing left to continue (ClearContinue), never left to repeat.
func (l Launchd) Continue(run CommandFunc, fsys FS, home, exe string, d time.Duration) error {
	plist := filepath.Join(home, launchdRel(LaunchdContinueLabel))
	if err := fsys.WriteFile(plist, []byte(launchdPlist(LaunchdContinueLabel, exe, d, false))); err != nil {
		return err
	}
	_, _ = run("launchctl", "bootout", l.domain()+"/"+LaunchdContinueLabel)
	if out, err := run("launchctl", "bootstrap", l.domain(), plist); err != nil {
		return fmt.Errorf("launchctl bootstrap (continuation) failed: %s", strings.TrimSpace(out+" "+errText(err)))
	}
	return nil
}

func (l Launchd) ClearContinue(run CommandFunc, fsys FS, home string) error {
	plist := filepath.Join(home, launchdRel(LaunchdContinueLabel))
	// Remove the file first: the bootout may end the very process asking, which has by then
	// saved its state.
	if err := fsys.Remove(plist); err != nil {
		return err
	}
	_, _ = run("launchctl", "bootout", l.domain()+"/"+LaunchdContinueLabel)
	return nil
}

// ---- systemd -------------------------------------------------------------------------

// Systemd is the Linux platform, a USER manager only.
type Systemd struct{}

func (Systemd) Name() string { return "systemd" }

func systemdRel(name string) string { return filepath.Join(".config", "systemd", "user", name) }

// RenderSystemdService renders the oneshot service. It has no [Install] section: only the
// timer is enabled.
func RenderSystemdService(exe string) string {
	return fmt.Sprintf(`[Unit]
Description=yolo-jail automatic store maintenance
Documentation=%s

[Service]
Type=oneshot
ExecStart=%s internal store-gc
Nice=15
IOSchedulingClass=idle
`, paths.DocsBaseURL, systemdQuote(exe))
}

// RenderSystemdTimer renders the hourly timer. Persistent=true catches up an hour missed while
// the machine was off or suspended; OnStartupSec runs a pass shortly after the user manager
// starts (login), and the upgrade's restart of the timer runs the catch-up.
func RenderSystemdTimer() string {
	return `[Unit]
Description=yolo-jail automatic store maintenance, hourly

[Timer]
OnCalendar=hourly
OnStartupSec=5min
Persistent=true
RandomizedDelaySec=2min
Unit=` + SystemdUnit + `.service

[Install]
WantedBy=timers.target
`
}

func systemdQuote(s string) string {
	if strings.ContainsAny(s, " \t\"'\\") {
		return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
	}
	return s
}

func (Systemd) Files(exe string) []File {
	return []File{
		{Rel: systemdRel(SystemdUnit + ".service"), Content: RenderSystemdService(exe)},
		{Rel: systemdRel(SystemdUnit + ".timer"), Content: RenderSystemdTimer()},
	}
}

func (Systemd) Available(run CommandFunc) string {
	if out, err := run("systemctl", "--user", "show-environment"); err != nil {
		return "no systemd user session: " + strings.TrimSpace(out+" "+errText(err))
	}
	return ""
}

func (Systemd) Active(run CommandFunc) bool {
	_, err := run("systemctl", "--user", "is-enabled", SystemdUnit+".timer")
	return err == nil
}

func (Systemd) Activate(run CommandFunc, files []File, reload bool, home string) error {
	if out, err := run("systemctl", "--user", "daemon-reload"); err != nil {
		return fmt.Errorf("systemctl --user daemon-reload failed: %s", strings.TrimSpace(out+" "+errText(err)))
	}
	if reload {
		// restart so a changed timer takes effect and the catch-up fires.
		defer func() { _, _ = run("systemctl", "--user", "restart", SystemdUnit+".timer") }()
	}
	if out, err := run("systemctl", "--user", "enable", "--now", SystemdUnit+".timer"); err != nil {
		return fmt.Errorf("systemctl --user enable failed: %s", strings.TrimSpace(out+" "+errText(err)))
	}
	return nil
}

func (Systemd) Deactivate(run CommandFunc) error {
	if _, err := run("systemctl", "--user", "is-enabled", SystemdUnit+".timer"); err == nil {
		if out, err := run("systemctl", "--user", "disable", "--now", SystemdUnit+".timer"); err != nil {
			return fmt.Errorf("systemctl --user disable failed: %s", strings.TrimSpace(out+" "+errText(err)))
		}
	}
	_, _ = run("systemctl", "--user", "daemon-reload")
	return nil
}

// Continue arms a transient timer: replacing any armed one first keeps requests coalesced.
func (Systemd) Continue(run CommandFunc, fsys FS, home, exe string, d time.Duration) error {
	_, _ = run("systemctl", "--user", "stop", SystemdContinueUnit+".timer")
	out, err := run("systemd-run", "--user", "--collect", "--quiet",
		"--unit="+SystemdContinueUnit, "--on-active="+strconv.Itoa(int(d.Seconds()))+"s",
		exe, "internal", "store-gc")
	if err != nil {
		return fmt.Errorf("systemd-run failed: %s", strings.TrimSpace(out+" "+errText(err)))
	}
	return nil
}

func (Systemd) ClearContinue(run CommandFunc, fsys FS, home string) error {
	_, _ = run("systemctl", "--user", "stop", SystemdContinueUnit+".timer")
	return nil
}

func errText(err error) string {
	if errors.Is(err, exec.ErrNotFound) {
		return "not found on PATH"
	}
	return err.Error()
}
