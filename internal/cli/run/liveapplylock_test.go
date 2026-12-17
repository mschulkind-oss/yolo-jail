package run

import (
	"context"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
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
	swapSeam(t, &replaceScopeReposSeam, func(_ context.Context, _ string, _ brokerscope.File, _ []string, _ []brokerscope.Grant) error {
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
