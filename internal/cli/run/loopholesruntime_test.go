package run

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/hostservice"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/perf"
)

func TestStopLoopholesStopsHandlesConcurrently(t *testing.T) {
	ws := t.TempDir()
	home := t.TempDir()
	t.Setenv("HOME", home)

	var buf bytes.Buffer
	o := &Options{
		Workspace: ws,
		Stderr:    &buf,
		Timing:    true,
	}
	fillDefaults(o)
	o.initPerf("yolo-ws-conc0000")

	entered := make(chan string, 3)
	release := make(chan struct{})

	handles := []loopholeDaemon{
		{
			name: "alpha",
			stop: func() {
				entered <- "alpha"
				<-release
			},
		},
		{
			name: "beta",
			stop: func() {
				entered <- "beta"
				<-release
			},
		},
		{
			name: "gamma",
			stop: func() {
				entered <- "gamma"
				<-release
			},
		},
	}

	done := make(chan bool, 1)
	go func() {
		done <- o.stopLoopholes(handles, "", "", "")
	}()

	seen := map[string]bool{}
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for len(seen) < len(handles) {
		select {
		case name := <-entered:
			seen[name] = true
		case <-deadline.C:
			t.Fatalf("handles did not enter stop() concurrently; only saw %v", seen)
		}
	}
	close(release)

	select {
	case failed := <-done:
		if failed {
			t.Fatalf("expected stopLoopholes to succeed, got failed=true; stderr=%q", buf.String())
		}
	case <-deadline.C:
		t.Fatal("stopLoopholes did not return after handles were released")
	}

	var report bytes.Buffer
	o.Perf.Report(&report, time.Now())
	got := report.String()
	for _, want := range []string{
		"shutdown.stop_front.alpha",
		"shutdown.stop_front.beta",
		"shutdown.stop_front.gamma",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("perf report missing %q; got:\n%s", want, got)
		}
	}

	// Verify both start and end were recorded in the perf log for every handle.
	fileBytes, err := os.ReadFile(paths.WorkspaceLogPath(ws, HostPerfLogName))
	if err != nil {
		t.Fatal(err)
	}
	logText := string(fileBytes)
	for _, name := range []string{
		"shutdown.stop_front.alpha",
		"shutdown.stop_front.beta",
		"shutdown.stop_front.gamma",
	} {
		if !strings.Contains(logText, "start  "+name) || !strings.Contains(logText, "end    "+name) {
			t.Errorf("perf log missing start/end for %q; got:\n%s", name, logText)
		}
	}
}

func TestStopLoopholesWaitsForAllHandlesBeforeGuardStack(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	shortHash := sha1Hex8(t.TempDir())
	socketsDir := filepath.Join(t.TempDir(), hostServicesDirPrefix+shortHash)
	if err := os.MkdirAll(socketsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	sock := frontSocketFile(shortHash, "slow-svc")
	if err := os.WriteFile(sock, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	defer os.Remove(sock)

	enteredSlow := make(chan struct{})
	releaseSlow := make(chan struct{})
	fastDone := make(chan struct{})
	probed := make(chan struct{}, 1)
	var stopFinished atomic.Bool

	var buf bytes.Buffer
	o := &Options{
		Stderr: &buf,
		Exec: func([]string, string, []string, time.Duration) ExecResult {
			if !stopFinished.Load() {
				t.Error("probeExistingContainer ran before all handles finished stopping")
			}
			select {
			case probed <- struct{}{}:
			default:
			}
			return ExecResult{Ran: true}
		},
	}
	fillDefaults(o)

	handles := []loopholeDaemon{
		{
			name: "slow-svc",
			stop: func() {
				close(enteredSlow)
				<-releaseSlow
				stopFinished.Store(true)
			},
		},
		{
			name: "fast-svc",
			stop: func() {
				close(fastDone)
			},
		},
	}

	done := make(chan bool, 1)
	go func() {
		done <- o.stopLoopholes(handles, socketsDir, "yolo-ws-guard0000", "podman")
	}()

	guard := time.NewTimer(5 * time.Second)
	defer guard.Stop()
	select {
	case <-enteredSlow:
	case <-guard.C:
		t.Fatal("slow handle never entered stop()")
	}
	select {
	case <-fastDone:
	case <-guard.C:
		t.Fatal("fast handle never finished stop()")
	}

	// While slow-svc is still stopping, the guard stack must not have run.
	select {
	case <-probed:
		t.Fatal("guard stack probed container before slow handle finished")
	default:
	}
	if !fileExists(sock) {
		t.Fatal("front socket was retired before slow handle finished")
	}
	if !fileExists(socketsDir) {
		t.Fatal("socketsDir was removed before slow handle finished")
	}

	close(releaseSlow)

	select {
	case <-done:
	case <-guard.C:
		t.Fatal("stopLoopholes did not finish after releasing slow handle")
	}

	select {
	case <-probed:
	default:
		t.Fatal("guard stack never probed container after handles finished")
	}
	if fileExists(sock) {
		t.Errorf("front socket %q survived stopLoopholes", sock)
	}
	if fileExists(socketsDir) {
		t.Errorf("sockets dir %q survived stopLoopholes", socketsDir)
	}
}

func TestStopLoopholesConcurrentPanicFailureAndFinalStopObserved(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	var buf bytes.Buffer
	o := &Options{Stderr: &buf}
	fillDefaults(o)

	obsFailed := false
	obsSucceeded := false

	// Barrier so all four handles are active concurrently and exercise
	// concurrent writes to o.Stderr under -race.
	ready := make(chan struct{}, 4)
	release := make(chan struct{})

	handles := []loopholeDaemon{
		{
			name: "panicker",
			stop: func() {
				ready <- struct{}{}
				<-release
				panic("boom-concurrent")
			},
			finalFailure: func() error { return nil },
		},
		{
			name: "dirty-exit",
			stop: func() {
				ready <- struct{}{}
				<-release
			},
			finalFailure:      func() error { return errors.New("lingered") },
			finalStopObserved: &obsFailed,
		},
		{
			name: "clean-exit",
			stop: func() {
				ready <- struct{}{}
				<-release
			},
			finalFailure:      func() error { return nil },
			finalStopObserved: &obsSucceeded,
		},
		{
			name: "noisy-front",
			stop: func() {
				ready <- struct{}{}
				<-release
				o.pr(o.Stderr).printf("[yellow]Warning: noisy-front simulated front warning[/yellow]")
			},
		},
	}

	done := make(chan bool, 1)
	go func() {
		done <- o.stopLoopholes(handles, "", "", "")
	}()

	guard := time.NewTimer(5 * time.Second)
	defer guard.Stop()
	for i := 0; i < len(handles); i++ {
		select {
		case <-ready:
		case <-guard.C:
			t.Fatalf("only %d/%d handles reached barrier", i, len(handles))
		}
	}
	close(release)

	var failed bool
	select {
	case failed = <-done:
	case <-guard.C:
		t.Fatal("stopLoopholes did not return")
	}

	if !failed {
		t.Error("expected harvestFailed=true when a handle panicked and another failed finalFailure")
	}
	if obsFailed {
		t.Error("expected finalStopObserved to remain false when finalFailure returned an error")
	}
	if !obsSucceeded {
		t.Error("expected finalStopObserved to be set true when finalFailure returned nil")
	}
	if o.Stderr != &buf {
		t.Error("expected o.Stderr to be restored to original writer after stopLoopholes")
	}

	got := buf.String()
	for _, want := range []string{
		"panicker",
		"boom-concurrent",
		"dirty-exit",
		"lingered",
		"noisy-front simulated front warning",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("stderr output missing %q; got:\n%s", want, got)
		}
	}
}

const concurrentTestHangGuard = 30 * time.Second

func makeTestFIFO(t *testing.T, dir, name string) string {
	t.Helper()
	p := filepath.Join(dir, name+".fifo")
	if err := syscall.Mkfifo(p, 0o600); err != nil {
		t.Fatalf("mkfifo %s: %v", p, err)
	}
	return p
}

func waitForTestFile(t *testing.T, path string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); err == nil {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out after %s waiting for %s", timeout, path)
}

func waitForTestStartedCount(t *testing.T, dir string, names []string, want int, timeout time.Duration) []string {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		var found []string
		for _, name := range names {
			if _, err := os.Stat(filepath.Join(dir, name+".started")); err == nil {
				found = append(found, name)
			}
		}
		if len(found) >= want {
			return found
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out after %s waiting for %d started markers in %s", timeout, want, dir)
	return nil
}

func releaseFIFO(t *testing.T, fifoPath string) {
	t.Helper()
	f, err := os.OpenFile(fifoPath, os.O_WRONLY, 0)
	if err != nil {
		t.Fatalf("open fifo %s for write: %v", fifoPath, err)
	}
	_, _ = f.WriteString("go\n")
	_ = f.Close()
}

// writePyDaemonPack creates a test pack whose loophole runs a python3 script in {loophole_dir}/daemon.py.
func writePyDaemonPack(t *testing.T, packName, loopholeName, manifest, pyScript string) *packload.Pack {
	t.Helper()
	p := writeRealLoopholePack(t, packName, loopholeName, manifest)
	if err := os.WriteFile(filepath.Join(p.Root, "loopholes", loopholeName, "daemon.py"), []byte(pyScript), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// fifoGatedDaemonScript returns a python3 script that records its start marker,
// blocks on its FIFO until released, binds/listens on {socket}, and serves until stopped.
func fifoGatedDaemonScript(startedMarker, fifoPath string) string {
	return fmt.Sprintf(`import os, socket, sys
open(%q, "w").close()
with open(%q, "r") as f:
    f.read(1)
s = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
s.bind(sys.argv[1])
s.listen(4)
while True:
    try:
        c, _ = s.accept()
        c.close()
    except OSError:
        break
`, startedMarker, fifoPath)
}

const simpleSocketDaemonScript = `import socket, sys
s = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
s.bind(sys.argv[1])
s.listen(4)
while True:
    try:
        c, _ = s.accept()
        c.close()
    except OSError:
        break
`

func multiPackHostSet(t *testing.T, names []string, packs []*packload.Pack) loopholes.Set {
	t.Helper()
	cfg := newConfig()
	loopCfg := jsonx.NewOrderedMap()
	for _, lpName := range names {
		entry := jsonx.NewOrderedMap()
		entry.Set("enabled", true)
		loopCfg.Set(lpName, entry)
	}
	cfg.Set("loopholes", loopCfg)
	startingLoopholePacks(packs...)
	t.Cleanup(func() { startingLoopholePacks() })
	return loopholes.NewHostSet(loopholes.LaunchBlock(cfg))
}

func TestStartLoopholesMatchingConcurrentOrder(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("spawns host processes and uses mkfifo")
	}
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 not available")
	}
	redirectState(t)
	coordDir := t.TempDir()
	names := []string{"svc-0", "svc-1", "svc-2", "svc-3"}
	var packs []*packload.Pack
	fifos := map[string]string{}
	for _, name := range names {
		fifo := makeTestFIFO(t, coordDir, name)
		fifos[name] = fifo
		startedMarker := filepath.Join(coordDir, name+".started")
		script := fifoGatedDaemonScript(startedMarker, fifo)
		manifest := fmt.Sprintf(`{
  "name": %q,
  "host_daemon": {
    "cmd": ["python3", "{loophole_dir}/daemon.py", "{socket}"],
    "publishes": "socket"
  }
}`, name)
		packs = append(packs, writePyDaemonPack(t, "pack-"+name, name, manifest, script))
	}
	set := multiPackHostSet(t, names, packs)

	o, output := lifecycleOptions(t, concurrentTestHangGuard)
	cname := "yolo-concurrent-order-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	socketsDir := hostServiceSocketsDir(cname, false)
	t.Cleanup(func() { _ = os.RemoveAll(socketsDir) })

	done := make(chan []loopholeDaemon, 1)
	go func() {
		done <- o.startLoopholesMatching(set, cname, "podman", newConfig(), func(string) bool { return true })
	}()

	// All 4 services must enter start concurrently before any FIFO is released.
	waitForTestStartedCount(t, coordDir, names, 4, concurrentTestHangGuard)

	// Release in reverse order so svc-3 finishes first and svc-0 finishes last.
	for i := len(names) - 1; i >= 0; i-- {
		releaseFIFO(t, fifos[names[i]])
	}

	var handles []loopholeDaemon
	select {
	case handles = <-done:
	case <-time.After(concurrentTestHangGuard):
		t.Fatalf("startLoopholesMatching hung; output:\n%s", output.String())
	}
	t.Cleanup(func() { o.stopLoopholes(handles, socketsDir, cname, "podman") })

	if len(handles) != len(names) {
		t.Fatalf("handles len = %d, want %d; output:\n%s", len(handles), len(names), output.String())
	}
	if len(o.startupOutcomes) != len(names) {
		t.Fatalf("startupOutcomes len = %d, want %d; output:\n%s", len(o.startupOutcomes), len(names), output.String())
	}
	for i, want := range names {
		if handles[i].name != want {
			t.Errorf("handles[%d].name = %q, want %q (deterministic order)", i, handles[i].name, want)
		}
		if o.startupOutcomes[i].Service != want {
			t.Errorf("startupOutcomes[%d].Service = %q, want %q (deterministic order)", i, o.startupOutcomes[i].Service, want)
		}
		if o.startupOutcomes[i].Kind != hostservice.StartupKindReady {
			t.Errorf("startupOutcomes[%d].Kind = %v, want Ready", i, o.startupOutcomes[i].Kind)
		}
	}
}

func TestStartLoopholesMatchingBoundedConcurrency(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("spawns host processes and uses mkfifo")
	}
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 not available")
	}
	redirectState(t)
	coordDir := t.TempDir()
	names := []string{"bnd-0", "bnd-1", "bnd-2", "bnd-3"}
	var packs []*packload.Pack
	fifos := map[string]string{}
	for _, name := range names {
		fifo := makeTestFIFO(t, coordDir, name)
		fifos[name] = fifo
		startedMarker := filepath.Join(coordDir, name+".started")
		script := fifoGatedDaemonScript(startedMarker, fifo)
		manifest := fmt.Sprintf(`{
  "name": %q,
  "host_daemon": {
    "cmd": ["python3", "{loophole_dir}/daemon.py", "{socket}"],
    "publishes": "socket"
  }
}`, name)
		packs = append(packs, writePyDaemonPack(t, "pack-"+name, name, manifest, script))
	}
	set := multiPackHostSet(t, names, packs)

	o, output := lifecycleOptions(t, concurrentTestHangGuard)
	o.loopholeStartConcurrency = 2
	cname := "yolo-bounded-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	socketsDir := hostServiceSocketsDir(cname, false)
	t.Cleanup(func() { _ = os.RemoveAll(socketsDir) })

	done := make(chan []loopholeDaemon, 1)
	go func() {
		done <- o.startLoopholesMatching(set, cname, "podman", newConfig(), func(string) bool { return true })
	}()

	// With concurrency=2, the first two start and hold both worker slots.
	started := waitForTestStartedCount(t, coordDir, names, 2, concurrentTestHangGuard)
	if len(started) != 2 {
		t.Fatalf("started = %v, want exactly 2 active under concurrency=2", started)
	}
	for _, later := range names[2:] {
		if _, err := os.Stat(filepath.Join(coordDir, later+".started")); !os.IsNotExist(err) {
			t.Fatalf("%s started while 2 workers were still blocked", later)
		}
	}

	// Unblocking one allows the 3rd to start, and unblocking the 2nd allows the 4th.
	releaseFIFO(t, fifos[names[0]])
	waitForTestFile(t, filepath.Join(coordDir, names[2]+".started"), concurrentTestHangGuard)
	if _, err := os.Stat(filepath.Join(coordDir, names[3]+".started")); !os.IsNotExist(err) {
		t.Fatalf("%s started while 2 workers were still occupied", names[3])
	}

	releaseFIFO(t, fifos[names[1]])
	waitForTestFile(t, filepath.Join(coordDir, names[3]+".started"), concurrentTestHangGuard)
	releaseFIFO(t, fifos[names[2]])
	releaseFIFO(t, fifos[names[3]])

	var handles []loopholeDaemon
	select {
	case handles = <-done:
	case <-time.After(concurrentTestHangGuard):
		t.Fatalf("startLoopholesMatching hung; output:\n%s", output.String())
	}
	t.Cleanup(func() { o.stopLoopholes(handles, socketsDir, cname, "podman") })

	if len(handles) != len(names) {
		t.Fatalf("handles len = %d, want %d; output:\n%s", len(handles), len(names), output.String())
	}
}

func TestStartLoopholesMatchingDefaultConcurrencySingleWave(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("spawns host processes and uses mkfifo")
	}
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 not available")
	}
	redirectState(t)
	coordDir := t.TempDir()
	const total = defaultLoopholeStartConcurrency + 1
	names := make([]string, total)
	var packs []*packload.Pack
	fifos := map[string]string{}
	for i := range total {
		name := fmt.Sprintf("wave-%d", i)
		names[i] = name
		fifo := makeTestFIFO(t, coordDir, name)
		fifos[name] = fifo
		startedMarker := filepath.Join(coordDir, name+".started")
		script := fifoGatedDaemonScript(startedMarker, fifo)
		manifest := fmt.Sprintf(`{
  "name": %q,
  "host_daemon": {
    "cmd": ["python3", "{loophole_dir}/daemon.py", "{socket}"],
    "publishes": "socket"
  }
}`, name)
		packs = append(packs, writePyDaemonPack(t, "pack-"+name, name, manifest, script))
	}
	set := multiPackHostSet(t, names, packs)

	o, output := lifecycleOptions(t, concurrentTestHangGuard)
	// Leave o.loopholeStartConcurrency unset so defaultLoopholeStartConcurrency governs.
	cname := "yolo-default-wave-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	socketsDir := hostServiceSocketsDir(cname, false)
	t.Cleanup(func() { _ = os.RemoveAll(socketsDir) })

	done := make(chan []loopholeDaemon, 1)
	go func() {
		done <- o.startLoopholesMatching(set, cname, "podman", newConfig(), func(string) bool { return true })
	}()

	// All defaultLoopholeStartConcurrency (8) services must enter startup in a single wave
	// before any FIFO is released, while the (defaultLoopholeStartConcurrency+1)th waits.
	started := waitForTestStartedCount(t, coordDir, names, defaultLoopholeStartConcurrency, concurrentTestHangGuard)
	if len(started) != defaultLoopholeStartConcurrency {
		t.Fatalf("started = %v, want %d active under default concurrency", started, defaultLoopholeStartConcurrency)
	}
	if defaultLoopholeStartConcurrency < 7 {
		t.Fatalf("defaultLoopholeStartConcurrency = %d, want >= 7 so 7-loophole launches run in one wave", defaultLoopholeStartConcurrency)
	}
	last := names[total-1]
	if _, err := os.Stat(filepath.Join(coordDir, last+".started")); !os.IsNotExist(err) {
		t.Fatalf("%s started while %d default workers were still occupied", last, defaultLoopholeStartConcurrency)
	}

	// Releasing one worker admits the remaining service.
	releaseFIFO(t, fifos[names[0]])
	waitForTestFile(t, filepath.Join(coordDir, last+".started"), concurrentTestHangGuard)
	for i := total - 1; i >= 1; i-- {
		releaseFIFO(t, fifos[names[i]])
	}

	var handles []loopholeDaemon
	select {
	case handles = <-done:
	case <-time.After(concurrentTestHangGuard):
		t.Fatalf("startLoopholesMatching hung; output:\n%s", output.String())
	}
	t.Cleanup(func() { o.stopLoopholes(handles, socketsDir, cname, "podman") })

	if len(handles) != len(names) {
		t.Fatalf("handles len = %d, want %d; output:\n%s", len(handles), len(names), output.String())
	}
	for i, want := range names {
		if handles[i].name != want {
			t.Errorf("handles[%d].name = %q, want %q (deterministic order)", i, handles[i].name, want)
		}
		if o.startupOutcomes[i].Service != want {
			t.Errorf("startupOutcomes[%d].Service = %q, want %q (deterministic order)", i, o.startupOutcomes[i].Service, want)
		}
	}
}

func TestStartLoopholesMatchingFailureCleanup(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("spawns host processes")
	}
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 not available")
	}
	redirectState(t)
	t.Cleanup(WaitForLaunchInputCleanups)

	stateDir := filepath.Join(t.TempDir(), "launch-input-state")
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	markerDir := t.TempDir()
	failInputSeen := filepath.Join(markerDir, "fail-input.path")

	okManifest := `{
  "name": "ok-svc",
  "host_daemon": {
    "cmd": ["python3", "{loophole_dir}/daemon.py", "{socket}"],
    "publishes": "socket"
  }
}`
	failManifest := fmt.Sprintf(`{
  "name": "fail-svc",
  "settings": {"profile": {"type": "string", "scope": "user", "default": "p1"}},
  "host_daemon": {
    "cmd": ["/bin/sh", "-c", %q, "--", "{launch_input}", "{settings}", "{socket}"],
    "settings_check": ["/bin/sh", "-c", "exit 0", "validator", "{settings}"],
    "launch_input": "test-fail-input",
    "publishes": "socket"
  }
}`, fmt.Sprintf(`exec python3 -c 'import sys; open(%q, "w").write(sys.argv[1]); sys.exit(4)' "$1"`, failInputSeen))
	ok2Manifest := `{
  "name": "ok-svc-2",
  "host_daemon": {
    "cmd": ["python3", "{loophole_dir}/daemon.py", "{socket}"],
    "publishes": "socket"
  }
}`

	packs := []*packload.Pack{
		writePyDaemonPack(t, "pack-ok1", "ok-svc", okManifest, simpleSocketDaemonScript),
		writeRealLoopholePack(t, "pack-fail", "fail-svc", failManifest),
		writePyDaemonPack(t, "pack-ok2", "ok-svc-2", ok2Manifest, simpleSocketDaemonScript),
	}
	set := multiPackHostSet(t, []string{"ok-svc", "fail-svc", "ok-svc-2"}, packs)

	o, output := lifecycleOptions(t, concurrentTestHangGuard)
	o.launchInputMountArgv = []string{"-v", o.Workspace + ":/workspace:rw"}
	o.launchInputProducers = map[string]LaunchInputProducer{
		"test-fail-input": {
			StateDir: func(LaunchInputContext) string { return stateDir },
			Produce:  func(LaunchInputContext) ([]byte, error) { return []byte(`{"ok":true}`), nil },
		},
	}

	cname := "yolo-fail-cleanup-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	socketsDir := hostServiceSocketsDir(cname, false)
	t.Cleanup(func() { _ = os.RemoveAll(socketsDir) })

	handles := o.startLoopholesMatching(set, cname, "podman", settingsConfig("fail-svc", "p2"),
		func(string) bool { return true })
	t.Cleanup(func() { o.stopLoopholes(handles, socketsDir, cname, "podman") })

	WaitForLaunchInputCleanups()

	if len(handles) != 2 || handles[0].name != "ok-svc" || handles[1].name != "ok-svc-2" {
		t.Fatalf("handles = %+v, want [ok-svc, ok-svc-2]; output:\n%s", handles, output.String())
	}
	if len(o.startupOutcomes) != 3 {
		t.Fatalf("startupOutcomes len = %d, want 3; outcomes=%+v\noutput:\n%s", len(o.startupOutcomes), o.startupOutcomes, output.String())
	}
	if o.startupOutcomes[0].Service != "ok-svc" || o.startupOutcomes[0].Kind != hostservice.StartupKindReady {
		t.Errorf("outcome[0] = %+v, want ok-svc Ready", o.startupOutcomes[0])
	}
	if o.startupOutcomes[1].Service != "fail-svc" || o.startupOutcomes[1].Kind != hostservice.StartupKindProcessExited {
		t.Errorf("outcome[1] = %+v, want fail-svc ProcessExited", o.startupOutcomes[1])
	}
	if o.startupOutcomes[2].Service != "ok-svc-2" || o.startupOutcomes[2].Kind != hostservice.StartupKindReady {
		t.Errorf("outcome[2] = %+v, want ok-svc-2 Ready", o.startupOutcomes[2])
	}

	inputPathBytes, err := os.ReadFile(failInputSeen)
	if err != nil || len(inputPathBytes) == 0 {
		t.Fatalf("failing daemon did not record its launch input path: err=%v", err)
	}
	if _, err := os.Stat(string(inputPathBytes)); !os.IsNotExist(err) {
		t.Fatalf("launch input file %q was not cleaned up after failure: err=%v", string(inputPathBytes), err)
	}
	if left := privateSettingsSnapshots(t, "fail-svc"); len(left) != 0 {
		t.Fatalf("private settings snapshot survived failed spawn: %v", left)
	}
}

func TestStartLoopholesMatchingStartupRefusal(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("spawns host processes and uses python3/mkfifo")
	}
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 not available")
	}
	redirectState(t)
	coordDir := t.TempDir()

	refuseScript := `import json, os, socket, struct, sys
record = {"version": 1, "service": "ref-0", "attempt": os.environ["YOLO_HOST_SERVICE_ATTEMPT"], "class": "configuration", "reason": "Bad configuration in fixture.", "remedy": "Fix fixture config."}
data = json.dumps(record, separators=(",", ":")).encode()
s = socket.socket(fileno=3)
s.sendall(struct.pack(">I", len(data)) + data)
sys.exit(2)
`

	// ref-0 refuses immediately with configuration class; ref-1 starts concurrently;
	// ref-2 is queued behind them (concurrency=2) and must be skipped once ref-0 refuses.
	ref0Pack := writeRealLoopholePack(t, "pack-ref0", "ref-0", `{
  "name": "ref-0",
  "host_daemon": {
    "cmd": ["python3", "{loophole_dir}/refuse.py", "--socket", "{socket}"],
    "publishes": "socket",
    "startup_reason": true
  }
}`)
	if err := os.WriteFile(filepath.Join(ref0Pack.Root, "loopholes", "ref-0", "refuse.py"), []byte(refuseScript), 0o600); err != nil {
		t.Fatal(err)
	}

	ref1Fifo := makeTestFIFO(t, coordDir, "ref-1")
	ref1Started := filepath.Join(coordDir, "ref-1.started")
	ref1Pack := writePyDaemonPack(t, "pack-ref1", "ref-1", `{
  "name": "ref-1",
  "host_daemon": {
    "cmd": ["python3", "{loophole_dir}/daemon.py", "{socket}"],
    "publishes": "socket"
  }
}`, fifoGatedDaemonScript(ref1Started, ref1Fifo))

	ref2Started := filepath.Join(coordDir, "ref-2.started")
	ref2Pack := writePyDaemonPack(t, "pack-ref2", "ref-2", `{
  "name": "ref-2",
  "host_daemon": {
    "cmd": ["python3", "{loophole_dir}/daemon.py", "{socket}"],
    "publishes": "socket"
  }
}`, fmt.Sprintf("open(%q, 'w').close()\n", ref2Started)+simpleSocketDaemonScript)

	set := multiPackHostSet(t, []string{"ref-0", "ref-1", "ref-2"}, []*packload.Pack{ref0Pack, ref1Pack, ref2Pack})

	var output bytes.Buffer
	o := &Options{Workspace: t.TempDir(), loopholeStartConcurrency: 2}
	fillDefaults(o)
	o.Stdout, o.Stderr = &output, &output
	o.PathExists = func(string) bool { return false }
	o.ServiceReadyTimeout = concurrentTestHangGuard

	cname := "yolo-refusal-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	socketsDir := hostServiceSocketsDir(cname, false)
	t.Cleanup(func() { _ = os.RemoveAll(socketsDir) })

	done := make(chan []loopholeDaemon, 1)
	go func() {
		done <- o.startLoopholesMatching(set, cname, "podman", newConfig(), func(string) bool { return true })
	}()

	// Wait for ref-1 to be in-flight while ref-0 refuses, then release ref-1.
	waitForTestFile(t, ref1Started, concurrentTestHangGuard)
	// Wait until ref-0's refusal is recorded before releasing ref-1 so ref-2 is guaranteed to see it.
	deadline := time.Now().Add(concurrentTestHangGuard)
	for time.Now().Before(deadline) {
		if o.hasStartupRefusal() {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !o.hasStartupRefusal() {
		releaseFIFO(t, ref1Fifo)
		t.Fatalf("ref-0 did not record startupRefusal within %s; output:\n%s", concurrentTestHangGuard, output.String())
	}
	releaseFIFO(t, ref1Fifo)

	var handles []loopholeDaemon
	select {
	case handles = <-done:
	case <-time.After(concurrentTestHangGuard):
		t.Fatalf("startLoopholesMatching hung; output:\n%s", output.String())
	}

	if o.startupRefusal == nil || o.startupRefusal.name != "ref-0" {
		t.Fatalf("startupRefusal = %+v, want ref-0", o.startupRefusal)
	}
	if _, err := os.Stat(ref2Started); !os.IsNotExist(err) {
		t.Fatalf("ref-2 started despite ref-0 having already recorded startupRefusal")
	}
	// Caller unwinds any concurrently-started handles on refusal.
	if !strings.Contains(output.String(), "") {
		_ = handles
	}
	if o.stopLoopholes(handles, socketsDir, cname, "podman") {
		t.Fatalf("stopLoopholes reported failure unwinding started handles on refusal")
	}
	if len(handles) != 1 || handles[0].name != "ref-1" {
		t.Fatalf("handles = %+v, want [ref-1] (the one concurrently started service)", handles)
	}
}

// TestStartupRefusalKeepsLowestCanonicalIndex pins the refusal the parallel spawn reports: whichever
// worker records first, the loophole earliest in canonical order wins, as a serial walk would report.
func TestStartupRefusalKeepsLowestCanonicalIndex(t *testing.T) {
	rank := map[string]int{"ref-0": 0, "ref-1": 1}
	cases := []struct {
		name  string
		first string
		then  string
	}{
		{name: "higher index recorded first", first: "ref-1", then: "ref-0"},
		{name: "lower index recorded first", first: "ref-0", then: "ref-1"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			o := &Options{}
			o.setLoopholeStartRank(rank)
			o.recordStartupRefusal(&hostStartupRefusal{name: tc.first, class: "configuration"})
			o.recordStartupRefusal(&hostStartupRefusal{name: tc.then, class: "configuration"})
			if o.startupRefusal == nil || o.startupRefusal.name != "ref-0" {
				t.Fatalf("startupRefusal = %+v, want ref-0", o.startupRefusal)
			}
		})
	}
}

// TestRefusalBlocksOnlyLaterStarts pins which canonical indices a recorded refusal stops: the ones
// after the refusing loophole. Earlier and equal indices were already due to start in a serial walk.
func TestRefusalBlocksOnlyLaterStarts(t *testing.T) {
	o := &Options{}
	o.setLoopholeStartRank(map[string]int{"a": 0, "b": 1, "c": 2})
	for idx := range 3 {
		if o.refusalBlocksStart(idx) {
			t.Fatalf("index %d blocked with no refusal recorded", idx)
		}
	}
	o.recordStartupRefusal(&hostStartupRefusal{name: "b", class: "configuration"})
	for idx, want := range []bool{false, false, true} {
		if got := o.refusalBlocksStart(idx); got != want {
			t.Fatalf("refusalBlocksStart(%d) = %v, want %v after b refused", idx, got, want)
		}
	}
	o.setLoopholeStartRank(nil)
	if !o.refusalBlocksStart(2) {
		t.Fatalf("an unranked refusal must block every start")
	}
}

// TestServiceTermGraceDefaultAndKillServiceGroupEscalation verifies that
// serviceTermGraceDefault is <= 1s, Options.ServiceTermGrace remains
// injectable, and killServiceGroup escalates to SIGKILL once the grace expires.
func TestServiceTermGraceDefaultAndKillServiceGroupEscalation(t *testing.T) {
	if serviceTermGraceDefault > time.Second {
		t.Fatalf("serviceTermGraceDefault = %s, want <= 1s", serviceTermGraceDefault)
	}
	if got := (&Options{}).serviceTermGrace(); got != serviceTermGraceDefault {
		t.Fatalf("default serviceTermGrace() = %s, want %s", got, serviceTermGraceDefault)
	}

	var stderr bytes.Buffer
	o := &Options{
		Stderr:           &stderr,
		ServiceTermGrace: 25 * time.Millisecond,
	}
	fillDefaults(o)
	if got := o.serviceTermGrace(); got != 25*time.Millisecond {
		t.Fatalf("injected serviceTermGrace() = %s, want 25ms", got)
	}

	cmd := exec.Command("sh", "-c", `trap "" TERM; printf "ready\n"; sleep 60`)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	pr, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("StdoutPipe: %v", err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	exited := make(chan struct{})
	go func() {
		defer close(exited)
		_ = cmd.Wait()
	}()
	t.Cleanup(func() {
		if cmd.Process != nil {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
		select {
		case <-exited:
		case <-time.After(5 * time.Second):
		}
	})

	line, err := bufio.NewReader(pr).ReadString('\n')
	if err != nil || !strings.Contains(line, "ready") {
		t.Fatalf("child readiness: line=%q err=%v", line, err)
	}

	killServiceGroup(o.pr(&stderr), "stubborn-svc", o.serviceTermGrace(), cmd, exited)

	select {
	case <-exited:
	case <-time.After(5 * time.Second):
		t.Fatal("killServiceGroup did not SIGKILL the stubborn process group")
	}
	got := stderr.String()
	for _, want := range []string{"Warning:", "stubborn-svc", "ignored SIGTERM", "killing its process group"} {
		if !strings.Contains(got, want) {
			t.Errorf("killServiceGroup output %q missing %q", got, want)
		}
	}
}

func collectPerfEvents(o *Options) func() []perf.Event {
	var mu sync.Mutex
	var events []perf.Event
	o.Perf = perf.NewTraced(time.Now, perf.MintTrace(), func(e perf.Event) {
		mu.Lock()
		events = append(events, e)
		mu.Unlock()
	})
	return func() []perf.Event {
		mu.Lock()
		defer mu.Unlock()
		return append([]perf.Event(nil), events...)
	}
}

func assertServiceSubSpans(t *testing.T, events []perf.Event, service string, wantSubs []string) {
	t.Helper()
	var parentID perf.SpanID
	parentEnded := false
	var startedSubs []string
	endedSubs := map[string]bool{}
	for _, e := range events {
		if e.Name == "launch.start_loophole" {
			if e.Kind == perf.KindStart {
				parentID = e.Span
			} else if e.Kind == perf.KindEnd {
				parentEnded = true
			}
			continue
		}
		if !strings.HasPrefix(e.Name, "launch.start_loophole.") {
			continue
		}
		if e.Kind == perf.KindStart {
			if e.Parent != parentID {
				t.Errorf("sub-span %s parent = %v, want %v", e.Name, e.Parent, parentID)
			}
			hasSvc := false
			for _, a := range e.Attrs {
				if a.Key == "service" && a.Value == service {
					hasSvc = true
				}
			}
			if !hasSvc {
				t.Errorf("sub-span %s attrs = %+v, want service=%q", e.Name, e.Attrs, service)
			}
			startedSubs = append(startedSubs, e.Name)
		} else if e.Kind == perf.KindEnd {
			endedSubs[e.Name] = true
		}
	}
	if parentID.IsZero() || !parentEnded {
		t.Fatalf("parent launch.start_loophole span missing or unended (id=%v ended=%v)", parentID, parentEnded)
	}
	if len(startedSubs) != len(wantSubs) {
		t.Fatalf("started sub-spans = %v, want %v", startedSubs, wantSubs)
	}
	for i, want := range wantSubs {
		if startedSubs[i] != want {
			t.Errorf("started sub-span[%d] = %q, want %q (all=%v)", i, startedSubs[i], want, startedSubs)
		}
		if !endedSubs[want] {
			t.Errorf("sub-span %q started without matching End", want)
		}
	}
}

func TestStartExternalServiceSubSpansFronted(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("spawns python3 unix socket daemon")
	}
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 not available")
	}
	redirectState(t)
	scriptDir := t.TempDir()
	scriptPath := filepath.Join(scriptDir, "daemon.py")
	if err := os.WriteFile(scriptPath, []byte(simpleSocketDaemonScript), 0o600); err != nil {
		t.Fatal(err)
	}
	socketsDir := t.TempDir()
	if err := os.Chmod(socketsDir, 0o700); err != nil {
		t.Fatal(err)
	}

	o, output := lifecycleOptions(t, concurrentTestHangGuard)
	getEvents := collectPerfEvents(o)

	spec := jsonx.NewOrderedMap()
	spec.Set("command", []any{"python3", scriptPath, "{socket}"})
	hd := &loopholes.HostDaemon{Publishes: loopholes.PublishesSocket}

	h, ok := o.startExternalService("fronted-svc", spec, socketsDir, loopholes.TransportLoopbackTLS, "127.0.0.1", hd)
	if !ok {
		t.Fatalf("startExternalService failed: %+v; output:\n%s", h.startupOutcome, output.String())
	}
	t.Cleanup(func() {
		if h.stop != nil {
			h.stop()
		}
	})

	assertServiceSubSpans(t, getEvents(), "fronted-svc", []string{
		"launch.start_loophole.resolve_argv",
		"launch.start_loophole.spawn",
		"launch.start_loophole.wait_ready",
		"launch.start_loophole.front_publish",
	})
}

func TestStartExternalServiceSubSpansNonFronted(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("spawns shell daemon")
	}
	redirectState(t)
	socketsDir := t.TempDir()

	o, _ := lifecycleOptions(t, concurrentTestHangGuard)
	getEvents := collectPerfEvents(o)

	spec := jsonx.NewOrderedMap()
	spec.Set("command", []any{"sh", "-c", `touch "$1"; exec sleep 30`, "_", "{socket}"})

	h, ok := o.startExternalService("plain-svc", spec, socketsDir, "", "127.0.0.1", nil)
	if !ok {
		t.Fatalf("startExternalService failed: %+v", h.startupOutcome)
	}
	t.Cleanup(func() {
		if h.stop != nil {
			h.stop()
		}
	})

	assertServiceSubSpans(t, getEvents(), "plain-svc", []string{
		"launch.start_loophole.resolve_argv",
		"launch.start_loophole.spawn",
		"launch.start_loophole.wait_ready",
	})
}

func TestStartExternalServiceSubSpansNoFabricatedPhasesOnEarlyFailure(t *testing.T) {
	redirectState(t)

	t.Run("resolve_argv_failure", func(t *testing.T) {
		o, _ := lifecycleOptions(t, time.Second)
		getEvents := collectPerfEvents(o)
		spec := jsonx.NewOrderedMap()
		spec.Set("command", []any{})

		if _, ok := o.startExternalService("bad-argv", spec, t.TempDir(), loopholes.TransportLoopbackTLS, "127.0.0.1",
			&loopholes.HostDaemon{Publishes: loopholes.PublishesSocket}); ok {
			t.Fatal("expected startExternalService to fail on empty command")
		}
		assertServiceSubSpans(t, getEvents(), "bad-argv", []string{
			"launch.start_loophole.resolve_argv",
		})
	})

	t.Run("spawn_failure", func(t *testing.T) {
		o, _ := lifecycleOptions(t, time.Second)
		getEvents := collectPerfEvents(o)
		spec := jsonx.NewOrderedMap()
		spec.Set("command", []any{filepath.Join(t.TempDir(), "does-not-exist-binary"), "{socket}"})

		if _, ok := o.startExternalService("bad-spawn", spec, t.TempDir(), loopholes.TransportLoopbackTLS, "127.0.0.1",
			&loopholes.HostDaemon{Publishes: loopholes.PublishesSocket}); ok {
			t.Fatal("expected startExternalService to fail on missing binary")
		}
		assertServiceSubSpans(t, getEvents(), "bad-spawn", []string{
			"launch.start_loophole.resolve_argv",
			"launch.start_loophole.spawn",
		})
	})
}

func TestStartLoopholesMatchingFillDefaultsInitializesMutexes(t *testing.T) {
	o := &Options{Workspace: t.TempDir()}
	fillDefaults(o)
	if o.loopholeMu == nil {
		t.Fatal("fillDefaults left Options.loopholeMu nil")
	}
	if o.stderrMu == nil {
		t.Fatal("fillDefaults left Options.stderrMu nil")
	}
}
