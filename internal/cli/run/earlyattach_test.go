package run

import (
	"bytes"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	yoloruntime "github.com/mschulkind-oss/yolo-jail/internal/runtime"
	"github.com/mschulkind-oss/yolo-jail/internal/setup"
)

// earlyAttachExec fakes podman for the early gate: ps answers with running (a CID, or "" for not
// running), info with a rootless host, and inspect with one env line. It counts each verb, since
// the gate's contract is one of each on a hit.
type earlyAttachExec struct {
	mu       sync.Mutex
	name     string
	running  string
	calls    map[string]int
	argvSeen [][]string
}

func (e *earlyAttachExec) exec(argv []string, _ string, _ []string, _ time.Duration) ExecResult {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.argvSeen = append(e.argvSeen, argv)
	verb := ""
	if len(argv) >= 2 {
		verb = argv[1]
	}
	e.calls[verb]++
	switch verb {
	case "ps":
		if slices.Contains(argv, "--format") {
			if e.running == "" {
				return ExecResult{Ran: true, RC: 0}
			}
			return ExecResult{Ran: true, RC: 0, Stdout: e.name + " running\n"}
		}
		return ExecResult{Ran: true, RC: 0, Stdout: e.running}
	case "info":
		return ExecResult{Ran: true, RC: 0, Stdout: `{"host":{"arch":"amd64","security":{"rootless":true}}}`}
	case "inspect":
		return ExecResult{Ran: true, RC: 0, Stdout: podmanInspectFixture("YOLO_VERSION=9.9.9-test\n")}
	}
	return ExecResult{Ran: true, RC: 0}
}

func earlyAttachOptions(t *testing.T, running string) (*Options, *earlyAttachExec) {
	t.Helper()
	fake := &earlyAttachExec{running: running, calls: map[string]int{}}
	o := &Options{
		Workspace: t.TempDir(),
		IsLinux:   true,
		Setup:     setup.Setup{Name: "podman-self", Confinement: setup.ConfinementPodman},
		Exec:      fake.exec,
	}
	fake.name = o.jailName()
	return o, fake
}

func TestEarlyAttachHitSkipsReadinessAndReusesInspect(t *testing.T) {
	o, fake := earlyAttachOptions(t, "abc123\n")
	rt, hit := o.tryEarlyAttach()
	if !hit || rt != "podman" {
		t.Fatalf("tryEarlyAttach = (%q, %v), want (podman, true)", rt, hit)
	}
	if o.readiness != nil {
		t.Fatalf("readiness ran on a hit: %+v", o.readiness)
	}
	if fake.calls["ps"] != 1 || fake.calls["inspect"] != 1 || fake.calls["info"] != 1 {
		t.Fatalf("calls = %v, want one ps (the orphan sweep), one inspect, one info", fake.calls)
	}
	if o.podmanFacts == nil || !o.podmanFacts.parsed || o.podmanFacts.info.Host.Security.Rootless == nil || !*o.podmanFacts.info.Host.Security.Rootless {
		t.Fatalf("podmanFacts not populated from podman info: %+v", o.podmanFacts)
	}
	if o.earlyAttach == nil || o.earlyAttach.cid != o.jailName() {
		t.Fatalf("earlyAttach = %+v, want cid %s", o.earlyAttach, o.jailName())
	}
	before := len(fake.argvSeen)
	envLines, _, _, envKnown := o.attachInspect("podman", o.jailName())
	if !envKnown || len(envLines) == 0 {
		t.Fatalf("attachInspect env = %v (known %v), want the inspected env", envLines, envKnown)
	}
	if len(fake.argvSeen) != before {
		t.Fatalf("attachInspect ran podman again after the early inspect: %v", fake.argvSeen[before:])
	}
	if o.earlyAttach != nil {
		t.Fatalf("attachInspect did not hand the hit on once: %+v", o.earlyAttach)
	}
}

func TestEarlyAttachMissNotRunning(t *testing.T) {
	o, fake := earlyAttachOptions(t, "")
	if rt, hit := o.tryEarlyAttach(); hit || rt != "" {
		t.Fatalf("tryEarlyAttach = (%q, %v), want a miss", rt, hit)
	}
	if fake.calls["inspect"] != 0 || fake.calls["info"] != 0 {
		t.Fatalf("a miss read the container or podman facts: %v", fake.calls)
	}
	if o.earlyAttach != nil {
		t.Fatalf("a miss left a hit behind: %+v", o.earlyAttach)
	}
}

func TestEarlyAttachMissOnMutatingFlag(t *testing.T) {
	for name, set := range map[string]func(*Options){
		"never-attach": func(o *Options) { o.NeverAttach = true },
		"fresh-home":   func(o *Options) { o.FreshHome = true },
		"update":       func(o *Options) { o.Update = true },
		"dry-run":      func(o *Options) { o.DryRun = true },
	} {
		t.Run(name, func(t *testing.T) {
			o, fake := earlyAttachOptions(t, "abc123\n")
			set(o)
			if _, hit := o.tryEarlyAttach(); hit {
				t.Fatal("a mutating flag must not attach early")
			}
			if len(fake.argvSeen) != 0 {
				t.Fatalf("a mutating flag ran podman before refusing the gate: %v", fake.argvSeen)
			}
		})
	}
}

// TestTheEarlyAttachGateTakesTheProjectLockFirst pins the documented lock order (SUP-D36) on the
// early gate: on a setup that shares the workspace home, every runtime listing the gate makes under
// the launch lock runs with the project lock already held, since the project lock is taken first.
func TestTheEarlyAttachGateTakesTheProjectLockFirst(t *testing.T) {
	_, ws, _, _ := attachStagingFixture(t)
	cname := yoloruntime.JailName(ws, "podman-self")
	free := func(name string) bool {
		l, ok := tryWorkspaceLock(name)
		if ok {
			l.Close()
		}
		return ok
	}
	probes := 0
	attachThroughRun(t, ws, func(o *Options) {
		inner := o.Exec
		o.Exec = func(argv []string, dir string, env []string, d time.Duration) ExecResult {
			if slices.Contains(argv, "ps") && !free(cname) {
				probes++
				if free(yoloruntime.FromWorkspace(ws)) {
					t.Errorf("%s ran under the launch lock without the project lock", strings.Join(argv, " "))
				}
			}
			return inner(argv, dir, env, d)
		}
	})
	if probes == 0 {
		t.Fatal("no runtime listing ran under the launch lock, so this test says nothing")
	}
}

// TestReleasingTheLaunchLockDropsTheEarlyAnswers pins that a released launch lock takes the early
// gate's answers with it: the sweep and the attach answer were read under that lock.
func TestReleasingTheLaunchLockDropsTheEarlyAnswers(t *testing.T) {
	for name, running := range map[string]string{"hit": "abc123\n", "miss": ""} {
		t.Run(name, func(t *testing.T) {
			o, _ := earlyAttachOptions(t, running)
			o.tryEarlyAttach()
			if o.earlyReap == nil {
				t.Fatal("the gate left no sweep to hand over")
			}
			o.releaseLaunchLock()
			if o.earlyReap != nil || o.earlyAttach != nil {
				t.Fatalf("a released launch lock kept answers read under it: reap=%v attach=%v", o.earlyReap, o.earlyAttach)
			}
		})
	}
}

// TestAnEarlyAttachSkipsTheEarlyConfigApproval pins that an attach the early gate decided does not
// run the early config approval again: the attach path's own config check is the one that runs.
func TestAnEarlyAttachSkipsTheEarlyConfigApproval(t *testing.T) {
	_, ws, _, _ := attachStagingFixture(t)
	scope := NewInvocationScope()
	t.Cleanup(scope.Finalize)
	attachThroughRun(t, ws, func(o *Options) {
		recordingOn(o)
		o.InvocationScope = scope
	})
	for _, m := range readLaunchTrace(t).lane {
		if name, _ := m["name"].(string); m["k"] == "start" && (name == "launch.early_config_approval" || name == "launch.probe.runtime") {
			t.Errorf("an attach the early gate decided still ran %s", name)
		}
	}
}

// TestAFreshLaunchIgnoresAStoppedJailsLiveTree pins that a sweep showing no running jail for this
// workspace falls through the fast pack path, even with a live pack tree left on disk.
func TestAFreshLaunchIgnoresAStoppedJailsLiveTree(t *testing.T) {
	_, ws, _, _ := attachStagingFixture(t)
	t.Setenv("PATH", t.TempDir())
	var out, errOut bytes.Buffer
	o := dispatchOptions(t, ws, "podman", &out, &errOut, nil)
	recordingOn(o)
	scope := NewInvocationScope()
	t.Cleanup(scope.Finalize)
	o.InvocationScope = scope
	o.Exec = func([]string, string, []string, time.Duration) ExecResult {
		return ExecResult{Ran: true, RC: 0} // the listing answers: no container
	}
	_ = Run(*o)

	outcome := ""
	for _, m := range readLaunchTrace(t).lane {
		if m["name"] == "attach.fast_pack_path" && m["k"] == "end" {
			attrs, _ := m["attrs"].(map[string]any)
			outcome, _ = attrs["outcome"].(string)
		}
	}
	if outcome != "fallthrough" {
		t.Errorf("attach.fast_pack_path outcome = %q, want fallthrough: no jail is running\n%s", outcome, errOut.String())
	}
}

// TestRTSkipsTheReadinessProbeWhenTheJailIsListed pins the early look through Run: RT lists this
// workspace's jail as running, so it does not resolve the runtime, and the early attach takes the
// hit with no readiness probe.
func TestRTSkipsTheReadinessProbeWhenTheJailIsListed(t *testing.T) {
	_, ws, _, _ := attachStagingFixture(t)
	var probes atomic.Int32
	attachThroughRun(t, ws, func(o *Options) {
		o.PodmanReadiness = yoloruntime.ReadySeams{Attempt: func([]string, time.Time, <-chan struct{}) yoloruntime.Attempt {
			probes.Add(1)
			return yoloruntime.Attempt{Exited: true, RC: 125}
		}}
	})
	if n := probes.Load(); n != 0 {
		t.Fatalf("the readiness probe ran %d times on an attach to a listed jail", n)
	}
}

// TestRTFallsBackToTheRuntimeWhenTheJailStopsBeforeTheDecision pins the miss fallback through Run:
// RT runs tryEarlyAttach once under the workspace launch lock; when that locked listing finds no
// running jail for this workspace, the early attach misses and RT resolves the runtime, running
// the readiness probe.
func TestRTFallsBackToTheRuntimeWhenTheJailStopsBeforeTheDecision(t *testing.T) {
	_, ws, _, _ := attachStagingFixture(t)
	var probes, listings atomic.Int32
	attachThroughRunOr(t, ws, func(o *Options) {
		answering := o.Exec
		o.Exec = func(argv []string, dir string, env []string, d time.Duration) ExecResult {
			// The single locked listing in RT's tryEarlyAttach finds the jail stopped.
			if len(argv) >= 2 && argv[1] == "ps" && strings.Contains(strings.Join(argv, " "), "--format") && listings.Add(1) == 1 {
				return ExecResult{Ran: true, RC: 0}
			}
			return answering(argv, dir, env, d)
		}
		o.PodmanReadiness = yoloruntime.ReadySeams{Attempt: func([]string, time.Time, <-chan struct{}) yoloruntime.Attempt {
			probes.Add(1)
			return yoloruntime.Attempt{Exited: true, RC: 125}
		}, Sleep: func(time.Duration, <-chan struct{}) bool { return true }}
	}, true)
	if n := probes.Load(); n == 0 {
		t.Fatal("the runtime was never resolved after RT's locked early-attach listing found the jail stopped")
	}
}
