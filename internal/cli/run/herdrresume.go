package run

// herdrresume.go implements host-built per-pane resume commands reported to herdr via
// `herdr pane report-agent-session` (docs/reference/herdr-integration.md#host-built-per-pane-resume, HR-D11, HR-D7).
//
// SECURITY BOUNDARY (HR-D7):
//   herdr types whatever resume command it stores straight into a host shell on restart.
//   Therefore the jail NEVER supplies a command or argv: it writes at most a conversation/
//   session id to a per-session file `<workspace>/.yolo/herdr-resume/<sessionKey>`.
//   The host reads that file without following symlinks (`O_NOFOLLOW` on every segment
//   below `<workspace>/.yolo`), validates the id against a strict character set, and
//   assembles `yolo <launch-flags> -- <program> <pack-resume-args>` itself from the
//   installing pack's declared `resume_args` template.
//
//   Missing, unreadable, symlinked, oversized, or invalid session ids report nothing and
//   never fail the launch.
//
// PURE VS. EFFECTFUL SPLIT:
//   - ValidHerdrSessionID, ValidHerdrSessionKey, BuildHerdrResumeArgv, and
//     herdrResumeLaunchFlags are pure functions over strings and Options.
//   - readHerdrSessionIDNoFollow, syncHerdrResume, and the per-pane watcher loop are
//     effectful host steps.

import (
	"bytes"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

const (
	// herdrResumeDirName is the directory under `<workspace>/.yolo` where a jailed agent's
	// hook may write its per-session conversation id (one regular file per YOLO_SESSION_ID).
	herdrResumeDirName = "herdr-resume"

	// maxHerdrSessionIDFileBytes caps the per-session id file so a corrupt or hostile file
	// cannot exhaust host memory.
	maxHerdrSessionIDFileBytes = 256

	// herdrResumeMaxArgs and herdrResumeMaxBytes match herdr's own `agent_resume.rs` limits
	// (docs/reference/herdr-integration.md#host-built-per-pane-resume).
	herdrResumeMaxArgs  = 64
	herdrResumeMaxBytes = 8192

	// herdrResumePollInterval is how often the host watcher checks for a newly written or
	// updated per-session id while a registered herdr pane session is running.
	herdrResumePollInterval = 500 * time.Millisecond
)

var (
	// herdrSessionIDPattern is the strict character set a jail-supplied conversation/session
	// id must match (HR-D7, HR-D11): ASCII letters, digits, `.`, `_`, `:`, `-`, starting with
	// an alphanumeric, at most 128 bytes. No whitespace, no quotes, no shell metacharacters,
	// no path separators, no leading `-`.
	herdrSessionIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`)

	// herdrSessionKeyPattern validates the per-session filename key (YOLO_SESSION_ID / launchID).
	herdrSessionKeyPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

	// herdrResumeFirstWordPattern matches herdr's `agent_resume.rs` rule for argv[0]: a plain
	// command name of `[A-Za-z0-9_.-]` with no path and no leading `-`.
	herdrResumeFirstWordPattern = regexp.MustCompile(`^[A-Za-z0-9_.][A-Za-z0-9_.-]*$`)
)

// ValidHerdrSessionID reports whether id satisfies the strict character set for a
// jail-supplied conversation/session id (HR-D7, HR-D11).
func ValidHerdrSessionID(id string) bool {
	return herdrSessionIDPattern.MatchString(id)
}

// ValidHerdrSessionKey reports whether key is a safe single filename for the per-session
// id file under `<workspace>/.yolo/herdr-resume/`.
func ValidHerdrSessionKey(key string) bool {
	return herdrSessionKeyPattern.MatchString(key) && key != "." && key != ".."
}

// selectedPacksResumeArgs returns the installing pack's declared `resume_args` template
// for bin, or (nil, false) when no selected pack installs bin with a resume template.
func selectedPacksResumeArgs(packs []*packload.Pack, bin string) ([]string, bool) {
	for _, p := range packs {
		if tmpl, ok := p.ResumeArgsFor(bin); ok {
			return tmpl, true
		}
	}
	return nil, false
}

// herdrResumeLaunchFlags returns the persistent host-side `yolo` flags that a restored
// pane should carry (setup, network, profile, verbose, timing). One-shot flags such as
// `--fresh-home`, `--update`, `--dry-run`, or `--accept-config-changes` are excluded.
func herdrResumeLaunchFlags(o *Options) []string {
	if o == nil {
		return nil
	}
	var flags []string
	if o.SetupName != "" && validHerdrResumeArg(o.SetupName) {
		flags = append(flags, "--setup", o.SetupName)
	}
	if o.Network != "" && validHerdrResumeArg(o.Network) {
		flags = append(flags, "--network", o.Network)
	}
	if o.ProfileName != "" && validHerdrResumeArg(o.ProfileName) {
		flags = append(flags, "--profile", o.ProfileName)
	}
	if o.Verbose {
		flags = append(flags, "--verbose")
	}
	if o.Timing {
		flags = append(flags, "--timing")
	}
	return flags
}

// BuildHerdrResumeArgv assembles the host-built resume argv
// `yolo <launchFlags...> -- <bin> <expanded resumeTemplate...>` and validates it against
// HR-D7 and herdr's `agent_resume.rs` rules. Pure: touches no filesystem or processes.
func BuildHerdrResumeArgv(launchFlags []string, bin string, resumeTemplate []string, sessionID string) ([]string, bool) {
	if !ValidHerdrSessionID(sessionID) {
		return nil, false
	}
	if bin == "" || strings.ContainsAny(bin, "/\\") || strings.HasPrefix(bin, "-") || !validHerdrResumeArg(bin) {
		return nil, false
	}
	if len(resumeTemplate) == 0 {
		return nil, false
	}
	expanded := make([]string, 0, len(resumeTemplate))
	substituted := false
	for _, part := range resumeTemplate {
		if strings.Contains(part, packdecl.ResumeIDPlaceholder) {
			substituted = true
			part = strings.ReplaceAll(part, packdecl.ResumeIDPlaceholder, sessionID)
		}
		if part == "" || !validHerdrResumeArg(part) {
			return nil, false
		}
		expanded = append(expanded, part)
	}
	if !substituted {
		return nil, false
	}

	argv := make([]string, 0, 2+len(launchFlags)+1+len(expanded))
	argv = append(argv, "yolo")
	for _, f := range launchFlags {
		if f == "" || !validHerdrResumeArg(f) {
			return nil, false
		}
		argv = append(argv, f)
	}
	argv = append(argv, "--", bin)
	argv = append(argv, expanded...)

	if !validHerdrResumeArgv(argv) {
		return nil, false
	}
	return argv, true
}

func validHerdrResumeArg(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f || r == '\'' {
			return false
		}
	}
	return true
}

func validHerdrResumeArgv(argv []string) bool {
	if len(argv) == 0 || len(argv) > herdrResumeMaxArgs {
		return false
	}
	if !herdrResumeFirstWordPattern.MatchString(argv[0]) || strings.HasPrefix(argv[0], "-") {
		return false
	}
	total := 0
	for _, a := range argv {
		if a == "" || !validHerdrResumeArg(a) {
			return false
		}
		total += len(a) + 1
	}
	return total <= herdrResumeMaxBytes
}

// readHerdrSessionIDNoFollow reads `<workspace>/.yolo/herdr-resume/<sessionKey>` without
// following symlinks on `.yolo`, `herdr-resume`, or `<sessionKey>`, rejecting non-regular
// or oversized files and invalid session ids.
func readHerdrSessionIDNoFollow(workspace, sessionKey string) (string, bool) {
	if workspace == "" || !ValidHerdrSessionKey(sessionKey) {
		return "", false
	}
	stateDir := paths.WorkspaceStateDir(workspace)
	stateFD, err := unix.Open(stateDir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return "", false
	}
	defer unix.Close(stateFD)

	resumeDirFD, err := unix.Openat(stateFD, herdrResumeDirName, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return "", false
	}
	defer unix.Close(resumeDirFD)

	fileFD, err := unix.Openat(resumeDirFD, sessionKey, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return "", false
	}
	f := os.NewFile(uintptr(fileFD), sessionKey)
	defer f.Close()

	var st unix.Stat_t
	if err := unix.Fstat(fileFD, &st); err != nil {
		return "", false
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG || st.Size <= 0 || st.Size > maxHerdrSessionIDFileBytes {
		return "", false
	}
	data, err := io.ReadAll(io.LimitReader(f, maxHerdrSessionIDFileBytes+1))
	if err != nil || len(data) > maxHerdrSessionIDFileBytes {
		return "", false
	}
	if idx := bytes.IndexByte(data, '\n'); idx >= 0 {
		data = data[:idx]
	}
	id := strings.TrimSpace(string(data))
	if !ValidHerdrSessionID(id) {
		return "", false
	}
	return id, true
}

// removeHerdrSessionIDFile best-effort removes `<workspace>/.yolo/herdr-resume/<sessionKey>`
// when it is a regular file, without following symlinks.
func removeHerdrSessionIDFile(workspace, sessionKey string) {
	if workspace == "" || !ValidHerdrSessionKey(sessionKey) {
		return
	}
	stateFD, err := unix.Open(paths.WorkspaceStateDir(workspace), unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return
	}
	defer unix.Close(stateFD)

	resumeDirFD, err := unix.Openat(stateFD, herdrResumeDirName, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return
	}
	defer unix.Close(resumeDirFD)

	// Unlinkat never follows a symlink at the final component, and only unlinks non-directories.
	_ = unix.Unlinkat(resumeDirFD, sessionKey, 0)
}

// syncHerdrResume checks the per-session id file once and, when a new valid session id is
// present, reports the host-built resume command to herdr via `pane report-agent-session`.
// Returns true if a new resume command was reported. Never fails the launch.
func (o *Options) syncHerdrResume() bool {
	h := o.herdr
	if h == nil || o.Exec == nil {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return o.syncHerdrResumeLocked(h)
}

func (o *Options) syncHerdrResumeLocked(h *herdrPane) bool {
	if h.closed || !h.reported || len(h.resumeTemplate) == 0 || h.sessionKey == "" {
		return false
	}
	id, ok := readHerdrSessionIDNoFollow(o.Workspace, h.sessionKey)
	if !ok || id == h.lastResumeID {
		return false
	}
	resumeArgv, ok := BuildHerdrResumeArgv(herdrResumeLaunchFlags(o), h.bin, h.resumeTemplate, id)
	if !ok {
		return false
	}
	h.resumeSeq++
	extra := make([]string, 0, 3+len(resumeArgv))
	extra = append(extra, "--seq", strconv.Itoa(h.resumeSeq), "--")
	extra = append(extra, resumeArgv...)
	res := o.herdrCall(h, "report-agent-session", extra...)
	if res.Ran && res.RC == 0 && !res.Timeout {
		h.lastResumeID = id
		return true
	}
	return false
}

// startHerdrResumeWatcher starts the background poller that watches for a newly written
// per-session id file while the session runs. Caller holds h.mu.
func (o *Options) startHerdrResumeWatcherLocked(h *herdrPane) {
	if len(h.resumeTemplate) == 0 || h.sessionKey == "" || h.resumeStop != nil {
		return
	}
	interval := o.herdrResumePoll
	if interval <= 0 {
		interval = herdrResumePollInterval
	}
	stop := make(chan struct{})
	done := make(chan struct{})
	h.resumeStop = stop
	h.resumeDone = done
	go func() {
		defer close(done)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				o.syncHerdrResume()
			}
		}
	}()
}
