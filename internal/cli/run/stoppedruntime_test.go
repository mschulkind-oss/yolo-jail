package run

import (
	"os"
	"strings"
	"testing"
	"time"
)

// runtimeProbes fakes the runtime's answers for the stopped-runtime tests, keyed by the first two
// words of a probe ("podman machine", "podman ps", "container system", "container image",
// "container ls"). A probe the test does not key is not answered, so it reads unknown.
func runtimeProbes(f *unifyFixture, rt string, answers map[string]ExecResult) {
	look := f.o.LookPath
	f.o.LookPath = func(name string) (string, bool) {
		if name == rt {
			return "/usr/bin/" + name, true
		}
		return look(name)
	}
	f.o.Exec = func(argv []string, _ string, _ []string, _ time.Duration) ExecResult {
		return answers[strings.Join(argv[:2], " ")]
	}
}

const stoppedPodmanMachine = `[{"Name":"podman-machine-default","Running":false,"Starting":false}]`

// TestAStoppedPodmanMachineMergesOtherHomes: a provably stopped Podman machine runs no jail, so
// another setup's home merges on this launch.
func TestAStoppedPodmanMachineMergesOtherHomes(t *testing.T) {
	f := newUnifyFixture(t, "podman-self")
	putUnify(t, f.home("apple-container-self"), ".claude/projects/c.jsonl", "c")
	runtimeProbes(f, "podman", map[string]ExecResult{
		"podman machine": {Ran: true, Stdout: stoppedPodmanMachine},
		"podman ps":      {Ran: true, RC: 125, Stderr: "Cannot connect to Podman"},
	})
	f.unify(t, "podman")

	if got := readFileT(t, f.unified(".claude/projects/c.jsonl")); got != "c" {
		t.Errorf("a stopped machine declined the merge: unified session %q\n%s", got, f.stderr.String())
	}
	if strings.Contains(f.stderr.String(), "waits to merge") {
		t.Errorf("a stopped machine still reports a wait:\n%s", f.stderr.String())
	}
}

// TestAStoppedAppleContainerSystemMergesOtherHomes: a stopped Apple Container system service
// (status says not running, and the API does not answer) runs no jail, so the merge proceeds.
func TestAStoppedAppleContainerSystemMergesOtherHomes(t *testing.T) {
	f := newUnifyFixture(t, "apple-container-self")
	putUnify(t, f.home("podman-self"), "claude/projects/b.jsonl", "b")
	runtimeProbes(f, "container", map[string]ExecResult{
		"container system": {Ran: true, RC: 1, Stderr: "apiserver is not running and not registered with launchd"},
		"container image":  {Ran: true, RC: 1, Stderr: "apiserver is not running"},
		"container ls":     {Ran: true, RC: 1, Stderr: "apiserver is not running"},
	})
	f.unify(t, "container")

	if got := readFileT(t, f.unified(".claude/projects/b.jsonl")); got != "b" {
		t.Errorf("a stopped system declined the merge: unified session %q\n%s", got, f.stderr.String())
	}
}

// TestAnUnreachableRuntimeDeclinesWithAStartNotYoloStop: when the runtime cannot say whether it
// runs, the merge still waits, and the line names checking or starting the runtime, not `yolo stop`.
func TestAnUnreachableRuntimeDeclinesWithAStartNotYoloStop(t *testing.T) {
	for _, tc := range []struct {
		name    string
		answers map[string]ExecResult
	}{
		{"a running machine whose ps fails", map[string]ExecResult{
			"podman machine": {Ran: true, Stdout: `[{"Name":"podman-machine-default","Running":true}]`},
			"podman ps":      {Ran: true, RC: 125, Stderr: "Cannot connect to Podman"},
		}},
		{"a machine list that cannot be asked", map[string]ExecResult{
			"podman ps": {Ran: true, RC: 125, Stderr: "Cannot connect to Podman"},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newUnifyFixture(t, "podman-self")
			putUnify(t, f.home("apple-container-self"), ".claude/projects/c.jsonl", "c")
			runtimeProbes(f, "podman", tc.answers)
			f.unify(t, "podman")

			if _, err := os.Lstat(f.unified(".claude/projects/c.jsonl")); err == nil {
				t.Errorf("an unreachable runtime merged another home")
			}
			out := f.stderr.String()
			if !strings.Contains(out, "could not ask the container runtime") || !strings.Contains(out, "launch again") {
				t.Errorf("the wait does not say the runtime could not be asked:\n%s", out)
			}
			if strings.Contains(out, "yolo stop") {
				t.Errorf("an unknown runtime is told to run `yolo stop`:\n%s", out)
			}
		})
	}
}

// TestARunningPodmanJailStillDeclinesWithYoloStop: a container of the workspace that podman ps
// lists keeps the merge waiting, and the line names `yolo stop`.
func TestARunningPodmanJailStillDeclinesWithYoloStop(t *testing.T) {
	f := newUnifyFixture(t, "podman-self")
	putUnify(t, f.home("apple-container-self"), ".claude/projects/c.jsonl", "c")
	runtimeProbes(f, "podman", map[string]ExecResult{
		"podman machine": {Ran: true, Stdout: stoppedPodmanMachine},
		"podman ps":      {Ran: true, Stdout: "c0ffee\n"},
	})
	f.unify(t, "podman")

	if _, err := os.Lstat(f.unified(".claude/projects/c.jsonl")); err == nil {
		t.Errorf("a running jail let another home merge")
	}
	if !strings.Contains(f.stderr.String(), "`yolo stop`") {
		t.Errorf("a running jail does not name `yolo stop`:\n%s", f.stderr.String())
	}
}
