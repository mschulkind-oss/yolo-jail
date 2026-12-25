package run

import (
	"slices"
	"sync"
	"testing"
	"time"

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
