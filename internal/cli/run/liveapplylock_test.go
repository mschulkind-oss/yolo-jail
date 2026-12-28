package run

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/hostfloor/floortest"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/macosuser"
)

// liveapplylock_test.go pins the workspace launch lock across the apply's y/N prompt
// (docs/reference/live-config-apply.md LA-D3 and LA-D9): the prompt runs with the lock released,
// the post-approval probe and TOCTOU re-check run under it, and a fresh launch re-checks the jail
// once it has the lock back.

// promptReader answers the y/N question with `answer` and runs onPrompt first, the way a person
// at the terminal does: the question is on screen while the lock state is observed.
type promptReader struct {
	answer   string
	onPrompt func()
	done     bool
}

func (r *promptReader) Read(p []byte) (int, error) {
	if r.done {
		return 0, io.EOF
	}
	r.done = true
	if r.onPrompt != nil {
		r.onPrompt()
	}
	return copy(p, r.answer+"\n"), nil
}

// lockFreeDuringPrompt reports whether another handle could take cname's launch lock while the
// prompt is up. flock is per open file description, so a second handle in this process conflicts.
func lockFreeDuringPrompt(t *testing.T, cname string, seen *bool) func() {
	return func() {
		release, ok := TryWorkspaceLaunchLockFor(cname)
		if ok {
			release()
		}
		*seen = ok
	}
}

// Nothing holds the launch lock while the apply's question is on screen.
func TestConfigApplyTakesNoLockWhileAskingTheQuestion(t *testing.T) {
	o, buf := applyFixture(t, `{}`, `{"packages":["jq"]}`, applyJail{running: true})
	cname := o.jailName()
	var free bool
	o.IsTTYStdin = func() bool { return true }
	o.IsTTYStderr = func() bool { return true }
	o.Stdin = &promptReader{answer: "y", onPrompt: lockFreeDuringPrompt(t, cname, &free)}
	o.configApply(false)
	if !strings.Contains(buf.String(), "[y/N]") {
		t.Fatalf("the apply did not ask:\n%s", buf.String())
	}
	if !free {
		t.Errorf("the launch lock was held while the y/N question was on screen:\n%s", buf.String())
	}
}

// An attach gives its lock up for the question and holds it again once the answer is in, whether
// the answer is y or n (LA-D9, LA-D14: a decline never fails the attach).
func TestAttachReleasesTheLockWhileAskingAndTakesItBack(t *testing.T) {
	for _, answer := range []string{"y", "n"} {
		t.Run(answer, func(t *testing.T) {
			o, buf := applyFixture(t, `{}`, `{"packages":["jq"]}`, applyJail{running: true})
			cname := o.jailName()
			o.holdLaunchLock(cname)
			t.Cleanup(o.releaseLaunchLock)
			var free bool
			o.IsTTYStdin = func() bool { return true }
			o.IsTTYStderr = func() bool { return true }
			o.Stdin = &promptReader{answer: answer, onPrompt: lockFreeDuringPrompt(t, cname, &free)}
			o.applyAtAttach(cname, "podman", mustMerged(t, o), nil)
			if !free {
				t.Errorf("the attach held the launch lock while asking:\n%s", buf.String())
			}
			if o.launchLock == nil || o.launchLock.isClosed() {
				t.Fatalf("the attach did not take its launch lock back after the %s answer", answer)
			}
			if _, ok := TryWorkspaceLaunchLockFor(cname); ok {
				t.Errorf("the lock is not held again after the %s answer", answer)
			}
		})
	}
}

// THE TOCTOU RE-CHECK: a workspace config rewritten while the question is up applies nothing, even
// though the approval was given for the config the gate read.
func TestApplyAfterAPromptThatMovedTheConfigAppliesNothing(t *testing.T) {
	o, buf := applyFixture(t, `{}`, `{"packages":["jq"]}`, applyJail{running: true})
	o.IsTTYStdin = func() bool { return true }
	o.IsTTYStderr = func() bool { return true }
	o.Stdin = &promptReader{answer: "y", onPrompt: func() {
		writeWorkspaceConfig(t, o.Workspace, `{"packages":["jq","git"]}`)
	}}
	if rc := o.configApply(false); rc != 1 {
		t.Errorf("rc = %d, want 1 when the config moved during the prompt:\n%s", rc, buf.String())
	}
	if !strings.Contains(buf.String(), "Nothing was applied: the workspace config changed") {
		t.Errorf("the moved config was not named:\n%s", buf.String())
	}
}

// A jail that stops during the question keeps the approval and says the changes apply at the next
// launch. While the lock is held for the live steps, the holder says what it is doing.
func TestApplyAfterAPromptThatStoppedTheJailKeepsTheApproval(t *testing.T) {
	o, buf := applyFixture(t, `{}`, `{"packages":["jq"]}`, applyJail{running: true})
	cname := o.jailName()
	stopped := false
	var phase string
	exec := o.Exec
	o.Exec = func(argv []string, dir string, env []string, timeout time.Duration) ExecResult {
		if stopped && len(argv) > 1 && argv[0] == "podman" && argv[1] == "ps" {
			if h, ok := readLockHolder(launchLockPath(cname)); ok {
				phase = h.Phase
			}
			return ExecResult{Ran: true}
		}
		return exec(argv, dir, env, timeout)
	}
	o.IsTTYStdin = func() bool { return true }
	o.IsTTYStderr = func() bool { return true }
	o.Stdin = &promptReader{answer: "y", onPrompt: func() { stopped = true }}
	if rc := o.configApply(false); rc != 3 {
		t.Errorf("rc = %d, want 3: approved, applies at next launch:\n%s", rc, buf.String())
	}
	if !strings.Contains(buf.String(), "jail stopped; applies at next launch") {
		t.Errorf("the stopped jail was not named:\n%s", buf.String())
	}
	if phase != "applying config changes" {
		t.Errorf("holder phase while the lock was held = %q, want %q", phase, "applying config changes")
	}
	if now, _ := os.ReadFile(config.ApprovalSnapshotPath(o.Workspace)); len(now) == 0 {
		t.Error("the approval was not kept")
	}
}

// A fresh launch that finds a jail started while it waited for approval refuses, and says the
// approval is recorded. A quiet workspace passes.
func TestFreshLaunchRechecksTheJailAfterThePrompt(t *testing.T) {
	o, buf := applyFixture(t, `{}`, `{"packages":["jq"]}`, applyJail{})
	merged := mustMerged(t, o)
	if !o.freshLaunchAfterPrompt(merged, "podman", o.jailName()) {
		t.Fatalf("a quiet workspace was refused:\n%s", buf.String())
	}

	o2, buf2 := applyFixture(t, `{}`, `{"packages":["jq"]}`, applyJail{running: true})
	if o2.freshLaunchAfterPrompt(mustMerged(t, o2), "podman", o2.jailName()) {
		t.Fatalf("a launch passed although a jail started during the prompt:\n%s", buf2.String())
	}
	if !strings.Contains(buf2.String(), "started while yolo was waiting for approval") {
		t.Errorf("the refusal does not say why:\n%s", buf2.String())
	}
}

func mustMerged(t *testing.T, o *Options) *jsonx.OrderedMap {
	t.Helper()
	merged, ok := o.loadAndValidateConfig()
	if !ok {
		t.Fatal("the fixture config did not load")
	}
	return merged
}

// A fresh launch's approval question runs with the launch lock released, and the lock is held
// again once the answer is in. This drives the production guard (freshLaunchPromptGuard) through
// the launch's own gate.
func TestFreshLaunchGivesTheLockUpForItsQuestion(t *testing.T) {
	o, buf := applyFixture(t, `{}`, `{"packages":["jq"]}`, applyJail{})
	cname := o.jailName()
	o.holdLaunchLock(cname)
	var free bool
	o.IsTTYStdin = func() bool { return true }
	o.IsTTYStderr = func() bool { return true }
	o.Stdin = &promptReader{answer: "y", onPrompt: lockFreeDuringPrompt(t, cname, &free)}
	o.promptGuard = o.freshLaunchPromptGuard(cname)
	o.approvalAsked = false
	merged := mustMerged(t, o)
	if !o.checkConfigChanges(merged, "podman") {
		t.Fatalf("the launch's gate did not pass:\n%s", buf.String())
	}
	o.promptGuard = nil
	if !o.approvalAsked {
		t.Fatalf("the gate did not ask:\n%s", buf.String())
	}
	if !free {
		t.Errorf("the launch lock was held while the question was on screen:\n%s", buf.String())
	}
	if _, ok := TryWorkspaceLaunchLockFor(cname); ok {
		t.Error("the launch lock is not held again after the answer")
	}
	o.releaseLaunchLock()
}

// While an approved apply runs its live steps, the launch lock's holder record says so (LA-D3:
// the holder reports what it is doing), so a launch that finds the lock taken can name the cause.
func TestApplyHoldingTheLockNamesItsPhase(t *testing.T) {
	o, buf, _ := brokeredFixture(t)
	if _, err := config.WriteWorkspaceBootBaseline(o.Workspace, "podman-self", jsonx.NewOrderedMap()); err != nil {
		t.Fatal(err)
	}
	writeUserConfigOf(t, gbOn())
	answer(o, "y")
	f := liveScopeFile{Path: "/scope/1", LiveScope: true,
		File: brokerscope.File{Source: "gbsrc", Repos: []string{"o/old"}}}
	swapSeam(t, &liveScopeFilesSeam, func(_ context.Context, source, _, _ string) ([]liveScopeFile, error) {
		if source != "gbsrc" {
			return nil, nil
		}
		return []liveScopeFile{f}, nil
	})
	var phase string
	var seen bool
	swapSeam(t, &replaceScopeAccessSeam, func(_ context.Context, _ string, _ brokerscope.File, _ []string, _ []brokerscope.Grant, _ []brokerscope.ApprovedRemote) error {
		h, ok := readLockHolder(launchLockPath("yolo-ws"))
		phase, seen = h.Phase, ok
		return nil
	})
	if rc := o.liveApply(withUserReadGrant(gbOn()), "podman", "yolo-ws", nil, applyMode{running: true}); rc != 0 {
		t.Fatalf("rc = %d, want 0\n%s", rc, buf.String())
	}
	if !seen || phase != "applying config changes" {
		t.Errorf("the holder record during the live step says phase %q (readable=%v), want %q",
			phase, seen, "applying config changes")
	}
	if _, ok := TryWorkspaceLaunchLockFor("yolo-ws"); !ok {
		t.Errorf("the launch lock is still held after the apply returned")
	}
}

// noJailRun observes a configApply whose initial probe saw no jail. Every podman call after the
// question is up is recorded with the verb, whether this process holds the launch lock, and the
// holder's phase; the jail can be made to start, or the runtime made to fail, during the question.
type noJailRun struct {
	started  bool // a jail is running from the moment the question is up
	psFail   bool // the runtime cannot be asked from the moment the question is up
	prompted bool
	verbs    []string // podman verbs after the question
	allHeld  []bool   // for every ps, whether the launch lock was held by this process
	phases   []string // the holder phase seen by each ps after the question
}

// wrapNoJailExec makes o's podman answer what r says and records what it is asked.
func wrapNoJailExec(o *Options, cname string, r *noJailRun) {
	exec := o.Exec
	o.Exec = func(argv []string, dir string, env []string, timeout time.Duration) ExecResult {
		if len(argv) > 1 && argv[0] == "podman" {
			if r.prompted {
				r.verbs = append(r.verbs, argv[1])
			}
			if argv[1] == "ps" {
				r.allHeld = append(r.allHeld, heldLaunchLocks.lookup(launchLockPath(cname)) != nil)
				if r.prompted {
					if h, ok := readLockHolder(launchLockPath(cname)); ok {
						r.phases = append(r.phases, h.Phase)
					}
				}
				if r.prompted && r.psFail {
					return ExecResult{Ran: true, RC: 125, Stderr: "cannot connect to the podman socket"}
				}
				if r.started {
					return ExecResult{Ran: true, Stdout: "abc123\n"}
				}
			}
		}
		return exec(argv, dir, env, timeout)
	}
}

// promptWith runs act (if any) while the question is on screen, after marking the run as prompted.
func promptWith(r *noJailRun, act func()) func() {
	return func() {
		r.prompted = true
		if act != nil {
			act()
		}
	}
}

// The jail is not running at the initial probe, so the question runs unlocked (LA-D3), and an
// approval then takes the launch lock, names its phase, and re-probes under it.
func TestNoJailApplyPromptsUnlockedThenRechecksUnderTheLock(t *testing.T) {
	o, buf := applyFixture(t, `{}`, `{"packages":["jq"]}`, applyJail{})
	cname := o.jailName()
	r := &noJailRun{}
	wrapNoJailExec(o, cname, r)
	var free bool
	lockCheck := lockFreeDuringPrompt(t, cname, &free)
	o.IsTTYStdin = func() bool { return true }
	o.IsTTYStderr = func() bool { return true }
	o.Stdin = &promptReader{answer: "y", onPrompt: promptWith(r, lockCheck)}
	o.configApply(false)
	if !strings.Contains(buf.String(), "[y/N]") {
		t.Fatalf("the apply did not ask:\n%s", buf.String())
	}
	if !free {
		t.Errorf("the launch lock was held while the y/N question was on screen:\n%s", buf.String())
	}
	if len(r.allHeld) == 0 || !r.allHeld[len(r.allHeld)-1] {
		t.Errorf("the post-approval probe did not run under the launch lock (held = %v)", r.allHeld)
	}
	if len(r.phases) == 0 || r.phases[0] != "applying config changes" {
		t.Errorf("holder phase under the lock = %v, want %q", r.phases, "applying config changes")
	}
	if !strings.Contains(buf.String(), "Config apply result:") {
		t.Errorf("a quiet jail after approval should proceed to the result:\n%s", buf.String())
	}
}

// A jail that starts during the question is detected under the lock. Nothing live runs, the
// approval is kept, the Happy-Path next step is named, and the exit is 3 (LA-P2, LA-P3).
func TestNoJailApplyJailStartingDuringPromptIsDetectedUnderTheLock(t *testing.T) {
	o, buf := applyFixture(t, `{}`, `{"packages":["jq"]}`, applyJail{})
	cname := o.jailName()
	r := &noJailRun{}
	wrapNoJailExec(o, cname, r)
	o.IsTTYStdin = func() bool { return true }
	o.IsTTYStderr = func() bool { return true }
	o.Stdin = &promptReader{answer: "y", onPrompt: promptWith(r, func() { r.started = true })}
	if rc := o.configApply(false); rc != 3 {
		t.Fatalf("rc = %d, want 3 when a jail started during the prompt:\n%s", rc, buf.String())
	}
	out := buf.String()
	// The gate's preview says "at your next yolo launch" before the question; only what is printed
	// after the answer is the apply's own report.
	after := out
	if i := strings.Index(out, "[y/N]"); i >= 0 {
		after = out[i:]
	}
	for _, want := range []string{"started while yolo was waiting for approval", cname, "Run `yolo config apply` again"} {
		if !strings.Contains(after, want) {
			t.Errorf("the output after the answer does not contain %q:\n%s", want, out)
		}
	}
	for _, bad := range []string{"at your next yolo launch", "jail stopped; applies at next launch", "Config apply result:"} {
		if strings.Contains(after, bad) {
			t.Errorf("the output after the answer says %q, which is false or runs live steps:\n%s", bad, out)
		}
	}
	if len(r.allHeld) == 0 || !r.allHeld[len(r.allHeld)-1] {
		t.Errorf("the re-probe that found the jail did not run under the lock (held = %v)", r.allHeld)
	}
	for _, v := range r.verbs {
		if v != "ps" {
			t.Errorf("podman %q ran after the approval, but nothing may run live once a jail started", v)
		}
	}
	if now, _ := os.ReadFile(config.ApprovalSnapshotPath(o.Workspace)); !strings.Contains(string(now), "jq") {
		t.Errorf("the approval was not kept:\n%s", now)
	}
}

// The runtime cannot be asked after approval: the approval is kept, the runtime error and the
// list command are named, and the exit is 3, as for an initial "could not ask".
func TestNoJailApplyRuntimeProbeFailureAfterApprovalKeepsTheApproval(t *testing.T) {
	o, buf := applyFixture(t, `{}`, `{"packages":["jq"]}`, applyJail{})
	cname := o.jailName()
	r := &noJailRun{}
	wrapNoJailExec(o, cname, r)
	o.IsTTYStdin = func() bool { return true }
	o.IsTTYStderr = func() bool { return true }
	o.Stdin = &promptReader{answer: "y", onPrompt: promptWith(r, func() { r.psFail = true })}
	if rc := o.configApply(false); rc != 3 {
		t.Fatalf("rc = %d, want 3 when the runtime cannot be asked after approval:\n%s", rc, buf.String())
	}
	out := buf.String()
	for _, want := range []string{"Could not ask podman", "cannot connect to the podman socket", runningListCommand("podman")} {
		if !strings.Contains(out, want) {
			t.Errorf("the output does not contain %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "Config apply result:") {
		t.Errorf("live steps or results ran after the runtime could not be asked:\n%s", out)
	}
	if now, _ := os.ReadFile(config.ApprovalSnapshotPath(o.Workspace)); !strings.Contains(string(now), "jq") {
		t.Errorf("the approval was not kept:\n%s", now)
	}
}

// Config rewritten during the question, with no jail: the TOCTOU re-check under the lock applies
// nothing and exits 1, exactly as it does with a running jail.
func TestNoJailApplyAfterAPromptThatMovedTheConfigAppliesNothing(t *testing.T) {
	o, buf := applyFixture(t, `{}`, `{"packages":["jq"]}`, applyJail{})
	cname := o.jailName()
	r := &noJailRun{}
	wrapNoJailExec(o, cname, r)
	o.IsTTYStdin = func() bool { return true }
	o.IsTTYStderr = func() bool { return true }
	o.Stdin = &promptReader{answer: "y", onPrompt: promptWith(r, func() {
		writeWorkspaceConfig(t, o.Workspace, `{"packages":["jq","git"]}`)
	})}
	if rc := o.configApply(false); rc != 1 {
		t.Errorf("rc = %d, want 1 when the config moved during the prompt:\n%s", rc, buf.String())
	}
	if !strings.Contains(buf.String(), "Nothing was applied: the workspace config changed") {
		t.Errorf("the moved config was not named:\n%s", buf.String())
	}
	for _, v := range r.verbs {
		if v != "ps" {
			t.Errorf("podman %q ran after a config move, but no step may run", v)
		}
	}
}

// Neither a decline nor --record-only takes the launch lock on the no-jail path.
func TestNoJailDeclineAndRecordOnlyTakeNoLock(t *testing.T) {
	t.Run("decline", func(t *testing.T) {
		o, buf := applyFixture(t, `{}`, `{"packages":["jq"]}`, applyJail{})
		cname := o.jailName()
		r := &noJailRun{}
		wrapNoJailExec(o, cname, r)
		o.IsTTYStdin = func() bool { return true }
		o.IsTTYStderr = func() bool { return true }
		o.Stdin = &promptReader{answer: "n", onPrompt: promptWith(r, nil)}
		if rc := o.configApply(false); rc != 1 {
			t.Errorf("rc = %d, want 1 for a decline:\n%s", rc, buf.String())
		}
		if len(r.verbs) != 0 {
			t.Errorf("podman %v ran after a decline; the lock path must not run", r.verbs)
		}
		for _, held := range r.allHeld {
			if held {
				t.Errorf("the launch lock was held on a decline")
			}
		}
	})
	t.Run("record-only", func(t *testing.T) {
		o, buf := applyFixture(t, `{}`, `{"packages":["jq"]}`, applyJail{})
		cname := o.jailName()
		r := &noJailRun{}
		wrapNoJailExec(o, cname, r)
		o.configApply(true)
		if strings.Contains(buf.String(), "[y/N]") {
			t.Errorf("--record-only asked a question:\n%s", buf.String())
		}
		for _, held := range r.allHeld {
			if held {
				t.Errorf("the launch lock was held under --record-only")
			}
		}
	})
}

// arrivalFreeDuringPrompt reports whether another handle could take key's arrival lock. A macos-user
// launch's arrival lock is its place at the key (keeperspawn.go); a second open file description in
// this process conflicts with it, as with the launch lock.
func arrivalFreeDuringPrompt(t *testing.T, key string) bool {
	t.Helper()
	path := arrivalLockPath(key)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := flockSyscall(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return false
	}
	_ = flockSyscall(int(f.Fd()), syscall.LOCK_UN)
	return true
}

// writeMacosUserTOMLConfig writes the workspace's config as TOML: a JSONC file makes the launch stop
// on its format-migration question first, which would take the answer meant for the config change.
func writeMacosUserTOMLConfig(t *testing.T, ws, briefing string) {
	t.Helper()
	body := "agents_md_extra = \"" + briefing + "\"\n"
	if err := os.WriteFile(filepath.Join(ws, "yolo-jail.toml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// macosUserStartupPromptFixture is a workspace whose approved config has since changed, so a
// macos-user launch asks the config-diff question. It is approved by a first launch that accepts
// the config, then the workspace config moves.
func macosUserStartupPromptFixture(t *testing.T) (ws string, cname string) {
	t.Helper()
	ws = filepath.Join(floortest.ResolvedTemp(t), "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	writeMacosUserTOMLConfig(t, ws, "old")
	first := macosUserLaunchWithOptions(t, ws, nil, func(o *Options) { o.AcceptConfigChanges = true })
	if first.rc != 0 {
		t.Fatalf("seeding the approval: rc=%d\n%s", first.rc, first.out)
	}
	writeMacosUserTOMLConfig(t, ws, "new")
	return ws, macosUserJailName(ws, macosuser.ModeAccount)
}

// A macos-user launch's config-diff question runs with every workspace lock it holds released: the
// launch lock, the project lock and the arrival lock (JL-D91). This drives the production launch
// through Run(*o); the question is the one Run's arm asks before it starts the sandbox.
func TestMacosUserStartupPromptReleasesEveryWorkspaceLock(t *testing.T) {
	ws, cname := macosUserStartupPromptFixture(t)
	var (
		o             *Options
		launchFree    bool
		arrivalFree   bool
		projectFree   bool
		questionAsked bool
	)
	res := macosUserLaunchWithOptions(t, ws, nil, func(opts *Options) {
		o = opts
		opts.IsTTYStdin = func() bool { return true }
		opts.IsTTYStderr = func() bool { return true }
		opts.Stdin = &promptReader{answer: "y", onPrompt: func() {
			questionAsked = true
			release, ok := TryWorkspaceLaunchLockFor(cname)
			if ok {
				release()
			}
			launchFree = ok
			projectFree = o.homeLock == nil || o.homeLock.isClosed()
			arrivalFree = arrivalFreeDuringPrompt(t, keeperKey(cname, o.macosUserKeeperNotch()))
		}}
	})
	if !questionAsked {
		t.Fatalf("the launch did not ask the config question:\n%s", res.out)
	}
	if !launchFree || !projectFree || !arrivalFree {
		t.Errorf("workspace locks held during the question: launch free=%v project free=%v arrival free=%v:\n%s",
			launchFree, projectFree, arrivalFree, res.out)
	}
	if res.rc != 0 {
		t.Errorf("an approved launch did not start: rc=%d\n%s", res.rc, res.out)
	}
}

// A declined question refuses the macos-user launch before the sandbox starts, and it still gives
// the locks up for the question (a decline never leaves them held by mistake).
func TestMacosUserStartupPromptDeclineStartsNothing(t *testing.T) {
	ws, _ := macosUserStartupPromptFixture(t)
	res := macosUserLaunchWithOptions(t, ws, nil, func(opts *Options) {
		opts.IsTTYStdin = func() bool { return true }
		opts.IsTTYStderr = func() bool { return true }
		opts.Stdin = strings.NewReader("n\n")
	})
	if res.rc == 0 {
		t.Errorf("a declined config change launched:\n%s", res.out)
	}
	if res.guestPackRoot != "" {
		t.Errorf("the sandbox was reached after a decline:\n%s", res.out)
	}
}
