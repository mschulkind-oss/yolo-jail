//go:build linux || darwin

package run

import (
	"io"
	"os"
	"syscall"

	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/perf"
	"github.com/mschulkind-oss/yolo-jail/internal/sigyield"
	"github.com/mschulkind-oss/yolo-jail/internal/tty"
	"github.com/mschulkind-oss/yolo-jail/internal/ttyproxy"
)

const hasPasteProxy = true

// runWithProxy wraps ttyproxy.RunWithProxy (the in-process TTY proxy) so a
// host-side ^Z suspends the proxy instead of wedging the agent, SIGWINCH
// propagates, and Ctrl-C/window-close/SIGTERM tear the jail down via onTerminate.
// onStarted releases the workspace lock once the container is visible.
//
// The stage hook turns the proxy's own transitions into `child.*` marks on
// the timing collector — the pair child.exited/child.drain_done is what
// bounds the proxy-drain hypothesis (design H2), and a nil collector's Mark
// is a no-op, so the hook is unconditional at this altitude.
//
// THE SIGNAL ARM RELEASES THE EMBEDDED PACK TREE, for EVERY caller — the fresh launch, the
// attach arm and the macos-user seam alike, two of which pass no onTerminate at all. ttyproxy
// os.Exit(128+n)s straight after onTerminate, so cli.Main's deferred release never fires on
// that arm, and a per-process FALLBACK tree (packload's, the one shape that is the process's
// to delete) leaked on every Ctrl-C / window close / SIGTERM. The release runs AFTER the
// caller's onTerminate because that teardown can still read an embedded Pack.Root (the
// loophole resolver's fallback reads one).
//
// THE OBSERVER'S OTHER TWO HALVES feed the Window A probe (lingerprobe.go): every
// forwarded stdin chunk's SIZE (never its content) so the log can say whether a
// lingering client exits right after a keystroke, and the pty's line-discipline
// mode, read through the master, so it can say whether a forwarded ^C reached
// podman as data or as a signal.
//
// The proxy catches INT/HUP/TERM itself here, so the run holds them (internal/sigyield) for the
// front door's terminal arm, and the proxy's teardown ends with that arm's last words.
func runWithProxy(cmd []string, onStarted func(*os.Process), onTerminate func(), o *Options) (int, error) {
	defer sigyield.Hold(syscall.SIGINT, syscall.SIGHUP, syscall.SIGTERM)()
	terminate := func() {
		if onTerminate != nil {
			onTerminate()
		}
		sigyield.LastWords()
	}
	return ttyproxy.RunWithProxyObserved(cmd, onStarted, withEmbeddedRelease(terminate), proxyObserver(o))
}

// proxyObserver is the Observer every proxied run of a launch shares: the `child.*` marks, the
// forwarded-input sizes and the pty mode.
func proxyObserver(o *Options) ttyproxy.Observer {
	return ttyproxy.Observer{
		Stage: func(stage string) { o.Perf.Mark("child." + stage) },
		Input: o.noteForwardedInput,
		Pty:   o.linger.setPtyMode,
	}
}

// runArmedSession runs one session's exec under the TTY proxy with NO ARM OF THE PROXY'S OWN:
// the caller's arm (launchSignalArm) is the one arm for the run, and the proxy hands it the
// Handle it needs to put the terminal back and end the exec client (launchSignalArm.attach).
// Two arms handing a signal between them each lost one in the gap. A fresh launch's first
// session runs under the launch's arm, installed before the main process started and kept until
// its client has exited; an attach's session under an arm of its own, whose teardown hangs up
// that session's processes in the jail (sessionhangup.go).
func runArmedSession(cmd []string, arm *launchSignalArm, o *Options) (int, error) {
	obs := proxyObserver(o)
	obs.Arm = func(h ttyproxy.Handle) { arm.attach(h) }
	obs.Env = o.runtimeClientEnv
	obs.OnImagePaste = o.onImagePaste
	// A session stdout the caller named takes the session's stdout, off the proxy
	// (Options.SessionStdout).
	obs.Stdout = o.SessionStdout
	if o.SessionStderr != nil {
		obs.Stderr = o.sessionStderr()
	}
	return ttyproxy.RunWithProxyObserved(cmd, nil, nil, obs)
}

// runMacosUserProxy runs a macos-user session command under the TTY proxy on Linux
// and Darwin so ^Z suspends the proxy, SIGWINCH propagates, and Ctrl+V triggers the
// host image paste arm (docs/reference/image-paste.md#per-backend, PA-D10). The caller's
// MacosUserArm owns signal delivery (Observer.Arm), so the proxy installs no
// INT/HUP/TERM handler of its own; onProcess receives the running child's *os.Process
// synchronously inside Observer.Arm.
func runMacosUserProxy(argv []string, log *perf.Log, onImagePaste func() (string, bool), onProcess func(*os.Process)) (int, error) {
	obs := ttyproxy.Observer{
		Stage:        func(stage string) { log.Mark("child." + stage) },
		Arm:          func(h ttyproxy.Handle) { onProcess(h.Process()) },
		OnImagePaste: onImagePaste,
	}
	in, out, errw := macosUserStdio()
	relayInheritedStreams(&obs, in, out, errw)
	return ttyproxy.RunWithProxyObserved(argv, nil, nil, obs)
}

// macosUserStdio names the streams the session inherits. A variable only so a test can hand
// runMacosUserProxy redirected files and prove the relay is wired into it.
var macosUserStdio = func() (in, out, errw *os.File) { return os.Stdin, os.Stdout, os.Stderr }

// hostWriter hides the *os.File under w, so os/exec gives the child a pipe and this process
// copies the bytes, instead of handing the child the file descriptor itself.
type hostWriter struct{ io.Writer }

// relayInheritedStreams makes the host yolo process, not the sandboxed child, write a redirected
// stdout/stderr. Under Seatbelt a write to an inherited fd backed by a file outside the workspace is
// a file-write-data check against the sandbox's profile and fails with EPERM, so the child gets a
// pipe and the host (unsandboxed) copies it to the file. It acts only where the proxy would pass the
// fds through, which is stdin not a terminal: on a terminal the pty already relays through the host.
// A stream that is a terminal is left alone, and nothing here touches the Seatbelt profile.
func relayInheritedStreams(obs *ttyproxy.Observer, in, out, errw *os.File) {
	if tty.IsTerminalFile(in) {
		return
	}
	if !tty.IsTerminalFile(out) {
		obs.Stdout = hostWriter{out}
	}
	if !tty.IsTerminalFile(errw) {
		obs.Stderr = hostWriter{errw}
	}
}

// terminateRelease is what the signal arm calls last. A variable only so the control half of
// TestSignalArmReleasesTheFallbackTree can prove the release is what removes the tree.
var terminateRelease = packload.ReleaseEmbedded

// withEmbeddedRelease is onTerminate followed by the embedded-tree release. Never nil, so the
// release runs on the arms whose caller had no teardown of its own.
func withEmbeddedRelease(onTerminate func()) func() {
	return func() {
		if onTerminate != nil {
			onTerminate()
		}
		terminateRelease()
	}
}
