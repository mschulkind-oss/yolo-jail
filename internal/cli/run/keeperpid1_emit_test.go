package run

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/perf"
)

// TestRuntimeStartAndPid1ReadySplitEmitRecords drives the keeper's own span methods (endCreateSpan on
// the runtime's first output, endPid1Span on the entrypoint's boot-ready line) against a real perf
// log, and reads back the emitted end events. container.runtime_start must end on first output, and
// container.pid1_ready must stay open until the entrypoint is ready, so the two are not one interval.
func TestRuntimeStartAndPid1ReadySplitEmitRecords(t *testing.T) {
	var events []perf.Event
	log := perf.New(time.Now, func(e perf.Event) { events = append(events, e) })
	k := &keeper{}
	k.createSpan = log.Span("container.create")
	k.runtimeSpan = log.Span("container.runtime_start")
	k.pid1Span = log.Span("container.pid1_ready")

	k.endCreateSpan() // the runtime's first output: runtime and create end; PID 1 stays open.
	ended := func(name string) int {
		n := 0
		for _, e := range events {
			if e.Kind == perf.KindEnd && e.Name == name {
				n++
			}
		}
		return n
	}
	if ended("container.runtime_start") != 1 || ended("container.create") != 1 {
		t.Fatalf("after first output: runtime_start ends=%d create ends=%d, want 1/1",
			ended("container.runtime_start"), ended("container.create"))
	}
	if n := ended("container.pid1_ready"); n != 0 {
		t.Fatalf("pid1_ready ended on first output (%d end events); it must wait for boot-ready", n)
	}

	k.endPid1Span() // the entrypoint's boot-ready line.
	if n := ended("container.pid1_ready"); n != 1 {
		t.Fatalf("pid1_ready ends after boot-ready = %d, want 1", n)
	}
	k.endCreateSpan() // a later exit ends nothing twice.
	k.endPid1Span()
	if n := ended("container.pid1_ready"); n != 1 {
		t.Fatalf("pid1_ready ends after repeat = %d, want still 1", n)
	}
}

// TestKeeperRunEmitsRuntimeStartAndPid1ReadyOnItsRealCallers drives the real keeper (runKeeper, the
// run loop's own span calls) against a fake jail whose entrypoint prints its boot-ready line only
// once the ready gate exists. It reads back the perf events the keeper emitted: container.create and
// container.runtime_start end on the runtime's first output, and container.pid1_ready ends only at
// the boot-ready line. Removing the keeper's span creation, or disconnecting the boot-ready line from
// endPid1Span, fails it.
func TestKeeperRunEmitsRuntimeStartAndPid1ReadyOnItsRealCallers(t *testing.T) {
	cname := "yolo-pid1-emit-real-callers"
	t.Setenv("HOME", t.TempDir())
	emptyLoopholeDirs(t)
	jail := newFakeJail(t, cname)
	readyGate := filepath.Join(jail.dir, "ready-gate")
	launchLock := holdLaunchLockForTest(t, cname)

	cfg, err := encodeConfig(jsonx.NewOrderedMap())
	if err != nil {
		t.Fatal(err)
	}
	plan := &keeperPlan{
		Build:      keeperBuildStamp(),
		Workspace:  t.TempDir(),
		Cname:      cname,
		Runtime:    "podman",
		Config:     cfg,
		SocketsDir: hostServiceSocketsDir(cname, false),
		RunCmd:     gatedBootArgv(jail.dir, readyGate),
		ImageRef:   "the-image",
	}
	progR, progW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	lifeR, lifeW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = progR.Close(); _ = lifeW.Close() })
	var out, errOut, jailOut, jailErr lockedBuffer
	go relayKeeper(progR, &out, &errOut, &jailOut, &jailErr, keeperEvents{})

	var mu sync.Mutex
	ended := map[string]int{}
	seen := map[string]chan struct{}{
		"container.create":        make(chan struct{}),
		"container.runtime_start": make(chan struct{}),
		"container.pid1_ready":    make(chan struct{}),
	}
	var once sync.Map
	log := perf.New(time.Now, func(e perf.Event) {
		if e.Kind != perf.KindEnd {
			return
		}
		mu.Lock()
		ended[e.Name]++
		mu.Unlock()
		if ch, ok := seen[e.Name]; ok {
			if _, loaded := once.LoadOrStore(e.Name, true); !loaded {
				close(ch)
			}
		}
	})
	endedCount := func(name string) int {
		mu.Lock()
		defer mu.Unlock()
		return ended[name]
	}

	// A counted session keeps the keeper up past boot-ready, as a real attach does.
	session := holdAnotherSession(t, cname)
	done := make(chan int, 1)
	go func() {
		rc := runKeeper(plan, KeeperSeams{}, progW, lifeR, launchLock, nil, make(chan os.Signal, 2), func(o *Options) {
			o.Perf = log
			o.Exec = jail.exec
			o.PIDAlive = func(int) bool { return false }
			o.LookPath = func(string) (string, bool) { return "", false }
			o.PathExists = func(string) bool { return false }
			o.StartDetached = func([]string, *os.File) error { return nil }
		})
		_ = progW.Close()
		done <- rc
	}()

	wait := func(ch chan struct{}, what string) {
		t.Helper()
		select {
		case <-ch:
		case <-time.After(15 * time.Second):
			t.Fatalf("keeper never emitted %s", what)
		}
	}
	// The runtime's first output ends container.runtime_start and container.create; PID 1 stays open.
	wait(seen["container.runtime_start"], "container.runtime_start end")
	wait(seen["container.create"], "container.create end")
	if n := endedCount("container.create"); n != 1 {
		t.Fatalf("container.create ends at first output = %d, want 1 (the keeper must create and end it)", n)
	}
	if n := endedCount("container.pid1_ready"); n != 0 {
		t.Fatalf("container.pid1_ready ended before the boot-ready line (%d ends)", n)
	}
	// Boot-ready: the entrypoint prints its ready line once the gate exists; only now may PID 1 end.
	if err := os.WriteFile(readyGate, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	wait(seen["container.pid1_ready"], "container.pid1_ready end at boot-ready")
	if n := endedCount("container.pid1_ready"); n != 1 {
		t.Fatalf("container.pid1_ready ends at boot-ready = %d, want 1", n)
	}

	session.release()
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		t.Fatal("keeper did not finish after its last session left")
	}
}
