package run

import (
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/richtext"
)

// herdragent.go tells herdr (https://herdr.dev) which agent a jailed pane is running.
// See docs/reference/herdr-integration.md#host-side-pane-registration-and-labeling.
//
// WHY IT IS NEEDED. herdr finds an agent by the processes in the foreground group of its
// pane, and for a jailed agent those are this `yolo` and the runtime client, never `claude`.
// Without help the pane reads as a plain shell and herdr never applies the agent's screen
// rules, so its sidebar cannot say working, blocked or done for any jailed agent.
//
// WHAT IT DOES, three things, all from the host:
//   - THE HINT: HERDR_AGENT=<agent> on each session's runtime client (runtimeClientEnv),
//     herdr's own documented fix for a sandbox that hides the agent (HR-D3). Never on the
//     launcher, never passed with -e. It reaches no process on macos-user, whose launcher
//     starts no runtime client.
//   - THE REPORT: `herdr pane report-agent --state unknown`, identity only, so the pane reads
//     as the agent from the session's start, macos-user included. Screen rules decide the state.
//   - THE LABEL: `herdr pane report-metadata --title "🔒 JAIL <project>"`, guarded by --agent
//     and by --applies-to-source, so herdr shows it only while the pane's agent matches and
//     this launch's report still holds the pane (HR-D8). Cleared at the session's end.
//
// WHEN. Each arm registers only once a signal arm covers it, just before its session starts
// (the fresh launch's armLaunchSignalsWith, an attach's attachSignalArm), and releases when the
// session returns, before that arm is disarmed; each arm's teardown releases too, and Run's
// defer covers every other return. herdr keeps a report from a source it does not know
// until it is released or replaced, or the pane closes, and the `--agent` guard alone does not
// retire the label: the report is what makes the pane's agent match it. A registration made
// above the dispatch outlived a Ctrl-C at the config prompt or during the image build, where
// no arm runs, and left a host shell reading as the jailed agent under "🔒 JAIL". macos-user
// registers just before its sandbox starts, under its own arm (macosuserarm.go), which ends a
// signaled launch through Run's defers, the release included.
//
// WHICH LAUNCHES. Only one whose argv[0] is a program a SELECTED pack installs
// (Pack.InstallBins, the one authority for that namespace), so core names no agent. A bare
// `yolo` and `yolo -- bash` register nothing: yolo cannot see what is started inside them.
// An attach matches the packs the running jail booted from.
//
// WHICH HERDR. The one named `herdr` on PATH, as the tmux and kitty arms find theirs. The
// ambient HERDR_BIN_PATH is never run: that is the narrower variant of §4.3.
//
// NOTHING OF HERDR'S CROSSES INTO THE JAIL (HR-D2): no socket, no HERDR_* variable.
//
// It is HOST-SIDE and cannot be verified in a nested jail, which runs in no herdr pane.

// herdrSource is the --source every report carries. It is the spelling the hand-written
// `herdr-yolo-agent` wrapper used, so a machine still running that wrapper converges on one
// registration instead of holding two.
const herdrSource = "yolo-jail"

// herdrOptOutEnv turns off the hint, the report and the label. The kitty indicator's
// stand-down in a herdr pane (terminal.go) is not this switch's: that arm would retitle the
// kitty tab holding all of herdr whether or not yolo talks to herdr.
const herdrOptOutEnv = "YOLO_NO_HERDR"

// herdrBin is the program every call runs, resolved on PATH.
const herdrBin = "herdr"

// herdrTimeout bounds each herdr call. The report sits on the launch path and the release
// on the exit path, and a wedged herdr server must cost neither more than this, plus realExec's
// execDrainGrace. That holds for a herdr that leaves a child holding its output too: realExec
// stops waiting for that output at the deadline, though its kill reaches herdr alone.
const herdrTimeout = 2 * time.Second

// herdrPane is one launch's registration with the herdr pane it runs in. Run makes it before
// any arm is installed, so an arm's goroutine reads a pointer written before it started, and
// everything the two goroutines share is under mu. The registration holds mu while it talks to
// herdr, so a teardown that starts meanwhile waits for it and releases what it reported.
// herdrPackHintLine is printed once on stderr when HERDR_ENV=1, YOLO_NO_HERDR!=1, the `herdr`
// pack is not selected, and at least one selected pack is covered by `herdr` (HAI-D10).
const herdrPackHintLine = "herdr detected: add the integration with yolo pack add herdr"

// herdrCoveredPacks lists the agent pack names covered by the shipped `herdr` pack.
// Pinned against packs/herdr/pack.toml's `when_pack` targets by TestHerdrCoveredPacksMatchesManifest.
var herdrCoveredPacks = map[string]bool{
	"agy":      true,
	"claude":   true,
	"codex":    true,
	"copilot":  true,
	"omp":      true,
	"opencode": true,
	"pi":       true,
}

type herdrPane struct {
	mu             sync.Mutex
	pane, agent    string
	bin            string
	resumeTemplate []string
	sessionKey     string
	resumeSeq      int
	lastResumeID   string
	resumeStop     chan struct{}
	resumeDone     chan struct{}
	reported       bool // herdr took the report: the release owes it a clear and a release
	closed         bool // released, or a teardown ran first: nothing more is said to herdr
	hinted         bool // activation hint printed once for this launch (HAI-D10)
}

// registerHerdrAgent sets the agent hint for the runtime client, reports the launching agent
// to the herdr pane this launch runs in and labels the pane. A caller registers only under its
// arm (herdragent.go's WHEN); releaseHerdrAgent undoes it, once.
//
// NEVER FATAL. herdr is an observer of the launch, so a failed report prints one line and
// the launch proceeds with the hint alone.
func (o *Options) registerHerdrAgent(packs []*packload.Pack, argv []string) {
	h := o.herdr
	if h == nil || o.DryRun || len(argv) == 0 || o.Exec == nil {
		return
	}
	if o.Getenv("HERDR_ENV") != "1" || o.Getenv(herdrOptOutEnv) == "1" {
		return
	}
	pane := o.Getenv("HERDR_PANE_ID")
	if pane == "" {
		return
	}
	bin := filepath.Base(argv[0])
	agent, ok := selectedPacksHerdrAgent(packs, bin)
	if !ok {
		return
	}
	o.maybeHintHerdrPack(packs)
	resumeTmpl, _ := selectedPacksResumeArgs(packs, bin)
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed || h.pane != "" {
		return
	}
	h.pane, h.agent, h.bin = pane, agent, bin
	h.resumeTemplate = resumeTmpl
	if ValidHerdrSessionKey(o.herdrSessionKey) {
		h.sessionKey = o.herdrSessionKey
	}
	o.runtimeClientEnv = append(o.runtimeClientEnv, "HERDR_AGENT="+agent)

	res := o.herdrCall(h, "report-agent", "--state", "unknown")
	if !res.Ran || res.RC != 0 || res.Timeout {
		o.pr(o.Stderr).print("[yellow]herdr: could not register this pane as " + richtext.Escape(agent) +
			" (" + richtext.Escape(herdrFailure(res)) + "); herdr may still find it from the jail's runtime. " +
			herdrOptOutEnv + "=1 turns this off.[/yellow]")
		return
	}
	h.reported = true
	// The label and pane tokens are display/matching metadata only, so their failure is not
	// worth a line of its own. yolo_jail carries the request's jail id byte for byte (HA-D1).
	project := o.herdrProject()
	o.herdrCall(h, "report-metadata",
		"--applies-to-source", herdrSource,
		"--title", "🔒 JAIL "+project,
		"--token", "yolo_jail="+o.herdrJailID(),
		"--token", "yolo_project="+project)
	o.pr(o.Stderr).print("[dim]herdr: pane " + richtext.Escape(pane) + " registered as " + richtext.Escape(agent) +
		" (jailed, source " + herdrSource + ")[/dim]")
	// Option 3 (HR-D11): watch for a per-session conversation id written by the jail so the
	// host can report a host-built resume command while the session is live.
	o.startHerdrResumeWatcherLocked(h)
}

// releaseHerdrAgent clears the label and releases the agent this launch reported, at most once
// for the launch, and closes the registration, so one that has not happened yet never will.
// Safe from a signal arm's goroutine; a no-op where nothing was reported.
func (o *Options) releaseHerdrAgent() {
	h := o.herdr
	if h == nil {
		return
	}
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	stop := h.resumeStop
	done := h.resumeDone
	h.resumeStop = nil
	h.resumeDone = nil
	sessionKey := h.sessionKey
	if h.reported {
		o.syncHerdrResumeLocked(h)
	}
	h.closed = true
	if h.reported {
		o.herdrCall(h, "report-metadata", "--clear-title", "--clear-token", "yolo_jail", "--clear-token", "yolo_project")
		o.herdrCall(h, "release-agent")
	}
	h.mu.Unlock()
	if stop != nil {
		close(stop)
		<-done
	}
	if sessionKey != "" {
		removeHerdrSessionIDFile(o.Workspace, sessionKey)
	}
}

// herdrCall runs one `herdr pane <verb>` for the registered pane, bounded by herdrTimeout.
func (o *Options) herdrCall(h *herdrPane, verb string, extra ...string) ExecResult {
	argv := []string{herdrBin, "pane", verb, h.pane, "--source", herdrSource, "--agent", h.agent}
	return o.Exec(append(argv, extra...), "", nil, herdrTimeout)
}

// herdrFailure words why herdr refused or never answered: the first line of what it said, or,
// when it said nothing, what the launcher saw instead.
func herdrFailure(res ExecResult) string {
	switch {
	case !res.Ran:
		return "herdr could not be run from PATH"
	case res.Timeout:
		return "herdr did not answer within " + herdrTimeout.String()
	}
	for _, line := range strings.Split(res.Stderr, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			return line
		}
	}
	return "herdr exited " + strconv.Itoa(res.RC)
}

// herdrJailID is the 8-hex jail id carried by broker approval requests for this launch
// (paths.JailShortHash of the container name the scope file carries, HA-D1).
func (o *Options) herdrJailID() string {
	return paths.JailShortHash(o.jailName())
}

// herdrProject is the label's project name, spelled as the tmux and kitty arms spell theirs:
// $SM_PROJECT, else the workspace's base name.
func (o *Options) herdrProject() string {
	if p := o.Getenv("SM_PROJECT"); p != "" {
		return p
	}
	return filepath.Base(o.Workspace)
}

// selectedPacksHerdrAgent reports whether any of packs installs bin, and the name herdr knows
// it by: the installing pack's declared `herdr_agent`, else bin (Pack.HerdrAgentFor). herdr
// recognizes `omp`, not yolo's `oh-omp`, so the pack says so; core names no agent.
func selectedPacksHerdrAgent(packs []*packload.Pack, bin string) (string, bool) {
	for _, p := range packs {
		if name, ok := p.HerdrAgentFor(bin); ok {
			return name, true
		}
	}
	return "", false
}

// maybeHintHerdrPack prints a one-line activation hint on stderr when HERDR_ENV=1,
// YOLO_NO_HERDR!=1, the `herdr` pack is not selected, and at least one selected pack is
// covered by `herdr` (docs/reference/herdr-agent-integration.md#opt-in-activation-and-launcher-hint, HAI-D10). Prints at most once
// per launch and writes no state file.
func (o *Options) maybeHintHerdrPack(packs []*packload.Pack) {
	h := o.herdr
	if h == nil {
		return
	}
	covered := false
	for _, p := range packs {
		if p == nil {
			continue
		}
		if p.Name == "herdr" {
			return
		}
		if herdrCoveredPacks[p.Name] {
			covered = true
		}
	}
	if !covered {
		return
	}
	h.mu.Lock()
	if h.hinted {
		h.mu.Unlock()
		return
	}
	h.hinted = true
	h.mu.Unlock()
	o.pr(o.Stderr).print("[dim]" + herdrPackHintLine + "[/dim]")
}
