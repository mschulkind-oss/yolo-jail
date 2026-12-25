package run

// launchrecord_test.go pins the machine-wide launch line (launchrecord.go, OQ-PR3 of
// docs/reference/podman-readiness.md) THROUGH Run: one line per launch, refused or not,
// written where the launch's fate is decided, keyed by the workspace code and never its name.

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/image"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/macosuser"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	yoloruntime "github.com/mschulkind-oss/yolo-jail/internal/runtime"
)

// launchLines reads the machine-wide launch log under the test's HOME.
func launchLines(t *testing.T) []string {
	t.Helper()
	data, err := os.ReadFile(MachineLaunchLogPath())
	if err != nil {
		t.Fatalf("no machine-wide launch log: %v", err)
	}
	var lines []string
	for _, l := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if l != "" {
			lines = append(lines, l)
		}
	}
	return lines
}

// lineNamesWorkspace reports whether a launch line carries the workspace: its path anywhere, or
// its folder name as a whole field value. A substring test on the folder name alone flaked: a
// test's workspace is a temp dir named like "002", which a hex jail code such as 8002b8d0 can
// contain by chance.
func lineNamesWorkspace(line, ws string) bool {
	if strings.Contains(line, ws) {
		return true
	}
	base := filepath.Base(ws)
	for _, field := range strings.Fields(line) {
		value := field
		if i := strings.IndexByte(field, '='); i >= 0 {
			value = field[i+1:]
		}
		if value == base {
			return true
		}
	}
	return false
}

func TestLineNamesWorkspaceIsNotFooledByAJailCodeThatContainsTheFolderName(t *testing.T) {
	ws := "/tmp/TestSomething123/002"
	for _, tc := range []struct {
		line string
		want bool
	}{
		{"2026-09-30T03:29:17Z launch jail=8002b8d0 runtime=podman outcome=started rc=-", false},
		{"2026-09-30T03:29:17Z launch jail=8002b8d0 workspace=002 outcome=started", true},
		{"2026-09-30T03:29:17Z launch jail=8002b8d0 path=/tmp/TestSomething123/002 outcome=started", true},
		{"2026-09-30T03:29:17Z launch 002 outcome=started", true},
	} {
		if got := lineNamesWorkspace(tc.line, ws); got != tc.want {
			t.Errorf("lineNamesWorkspace(%q) = %v, want %v", tc.line, got, tc.want)
		}
	}
}

// assertOneLaunchLine checks the log holds exactly one line for a launch of ws that got past its
// setup's resolution, with every want field, and nothing that names the workspace. Such a line is
// keyed by the launch's jail name (keyLaunchRecord): podman-self's, the setup dispatchOptions'
// "podman" selects.
func assertOneLaunchLine(t *testing.T, ws string, want ...string) string {
	t.Helper()
	return assertOneLaunchLineFor(t, ws, yoloruntime.JailName(ws, "podman-self"), want...)
}

// assertOneProjectLaunchLine is assertOneLaunchLine for a launch refused before its setup was
// resolved, whose line is keyed by the project key (armLaunchRecord).
func assertOneProjectLaunchLine(t *testing.T, ws string, want ...string) string {
	t.Helper()
	return assertOneLaunchLineFor(t, ws, yoloruntime.FromWorkspace(ws), want...)
}

func assertOneLaunchLineFor(t *testing.T, ws, cname string, want ...string) string {
	t.Helper()
	lines := launchLines(t)
	if len(lines) != 1 {
		t.Fatalf("launch log has %d lines, want one per launch:\n%s", len(lines), strings.Join(lines, "\n"))
	}
	line := lines[0]
	code := paths.JailShortHash(cname)
	for _, w := range append([]string{" launch jail=" + code + " "}, want...) {
		if !strings.Contains(line, w) {
			t.Errorf("launch line lacks %q:\n%s", w, line)
		}
	}
	if lineNamesWorkspace(line, ws) {
		t.Errorf("the launch line names the workspace; it must carry only the code:\n%s", line)
	}
	if _, err := time.Parse(time.RFC3339, strings.Fields(line)[0]); err != nil ||
		!strings.HasSuffix(strings.Fields(line)[0], "Z") {
		t.Errorf("the line does not start with a UTC time: %q", line)
	}
	return line
}

// A launch the readiness gate refuses — before its container, before any loophole, the
// launch the 2026-09-29 investigation could not find — leaves its line.
func TestARefusedLaunchLeavesItsMachineWideLine(t *testing.T) {
	home := packHome(t)
	writeUserPacks(t, home, `[]`)
	ws := t.TempDir()
	var stdout, stderr bytes.Buffer
	o := dispatchOptions(t, ws, "podman", &stdout, &stderr, nil)
	scriptedPodman(o, yoloruntime.Attempt{Exited: true, RC: 125, Stderr: "cannot clone: Operation not permitted"})
	if rc := Run(*o); rc != 1 {
		t.Fatalf("Run = %d", rc)
	}
	assertOneLaunchLine(t, ws, "runtime=podman", "podman_wait=0.0s", "tries=1", "outcome=not-started", "rc=1")
}

// An interrupted wait says so.
func TestAnInterruptedLaunchLeavesItsMachineWideLine(t *testing.T) {
	home := packHome(t)
	writeUserPacks(t, home, `[]`)
	ws := t.TempDir()
	var stdout, stderr bytes.Buffer
	o := dispatchOptions(t, ws, "podman", &stdout, &stderr, nil)
	scriptedPodman(o, yoloruntime.Attempt{Pid: 9, Interrupted: true, Duration: 3 * time.Second})
	if rc := Run(*o); rc != 130 {
		t.Fatalf("Run = %d", rc)
	}
	assertOneLaunchLine(t, ws, "podman_wait=3.0s", "tries=1", "outcome=interrupted", "rc=130")
}

// A launch refused before runtime selection (an invalid config) is a launch too.
func TestALaunchRefusedBeforeTheRuntimeLeavesItsLine(t *testing.T) {
	home := packHome(t)
	writeUserPacks(t, home, `[]`)
	ws := t.TempDir()
	if err := os.WriteFile(filepath.Join(ws, "yolo-jail.jsonc"), []byte(`{"packs": 7}`), 0o644); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	o := dispatchOptions(t, ws, "podman", &stdout, &stderr, nil)
	gate := answeringPodman(o, minimalPodmanInfo)
	if rc := Run(*o); rc != 1 {
		t.Fatalf("Run = %d\n%s", rc, stdout.String())
	}
	if gate.count() != 0 {
		t.Fatalf("the fixture reached runtime selection (%d gate attempts); it must refuse before", gate.count())
	}
	assertOneProjectLaunchLine(t, ws, "runtime=- podman_wait=- tries=- outcome=not-started rc=1")
}

// An attach is recorded as one, when it begins — not when its session ends.
func TestAnAttachLeavesItsMachineWideLine(t *testing.T) {
	home := packHome(t)
	writeUserPacks(t, home, `[]`)
	ws := t.TempDir()
	attachThroughRun(t, ws, nil)
	// An early-attach hit skips the readiness loop, so no attempt ran: tries=- is the truth.
	assertOneLaunchLine(t, ws, "runtime=podman", "tries=-", "outcome=attached", "rc=-")
}

// The line is written WHILE the jail runs, when its runtime is spawned — not when the session
// ends hours later, which is too late to read a storm by. The fake runtime here blocks until
// the test has seen the line; a record written only at Run's return would never let it go.
func TestAStartedLaunchWritesItsLineWhileTheJailRuns(t *testing.T) {
	home := packHome(t)
	writeUserPacks(t, home, `[]`)
	ws := t.TempDir()
	bin, rec := heldDir(t), t.TempDir() // bin holds the fake runtime, whose path names it
	release := filepath.Join(rec, "release")
	script := "#!/bin/sh\n" + recordPID(bin) + "\n" + holdUntil(release) + "\n"
	if err := os.WriteFile(filepath.Join(bin, "podman"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":/bin:/usr/bin")
	var stdout, stderr bytes.Buffer
	o := dispatchOptions(t, ws, "podman", &stdout, &stderr, nil)
	repo, _ := o.RepoRoot()
	o.PathExists = func(p string) bool { return p == filepath.Join(prebuiltBinDir(repo.Root), "yolo-entrypoint") }
	o.Exec = func([]string, string, []string, time.Duration) ExecResult { return ExecResult{Ran: true, RC: 0} }
	o.autoLoad = func(image.AutoLoadOptions) image.LoadResult { return image.LoadResult{OK: true, Ref: goldenImageRef} }
	t.Cleanup(func() { _ = os.RemoveAll(hostServiceSocketsDir(yoloruntime.JailName(ws, "podman-self"), false)) })

	done := make(chan int, 1)
	go func() { done <- Run(*o) }()
	deadline := time.Now().Add(8 * time.Second)
	seen := false
	for time.Now().Before(deadline) && !seen {
		if data, err := os.ReadFile(MachineLaunchLogPath()); err == nil && strings.Contains(string(data), "outcome=started") {
			seen = true
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	_ = os.WriteFile(release, nil, 0o644)
	<-done
	if !seen {
		t.Fatalf("no started line while the jail ran\nstdout:\n%s\nstderr:\n%s", stdout.String(), stderr.String())
	}
	assertOneLaunchLine(t, ws, "outcome=started")
}

// On macos-user the line is written when the backend is handed the launch, before it runs.
func TestAMacosUserLaunchWritesItsLineBeforeTheBackendRuns(t *testing.T) {
	o, stderr, _ := overrideNativeLaunch(t, `{"packs": ["claude"]}`, func(string) string { return "" })
	o.ProfileName = ""
	var atDispatch []string
	run := o.MacosUserRun
	o.MacosUserRun = func(cfg *jsonx.OrderedMap, ws string, a, b []string, c, d string, h macosuser.HomeOverlay,
		ctx macosuser.HostContext, dry bool, env *jsonx.OrderedMap, bt []packload.BlockedTool, jd macosuser.JailDaemons) int {
		atDispatch = launchLines(t)
		return run(cfg, ws, a, b, c, d, h, ctx, dry, env, bt, jd)
	}
	if rc := Run(*o); rc != 0 {
		t.Fatalf("Run() = %d\n%s", rc, stderr.String())
	}
	if len(atDispatch) != 1 || !strings.Contains(atDispatch[0], "runtime=macos-user podman_wait=- tries=- outcome=started") {
		t.Errorf("at the backend's dispatch the launch log held %v", atDispatch)
	}
}

// A full log is rotated to one archived generation before the next line.
func TestTheMachineWideLaunchLogRotates(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	path := MachineLaunchLogPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	full := strings.Repeat("x", launchLogMaxBytes) + "\n"
	if err := os.WriteFile(path, []byte(full), 0o600); err != nil {
		t.Fatal(err)
	}
	appendLaunchLine(path, "next\n")
	if got, _ := os.ReadFile(path); string(got) != "next\n" {
		t.Errorf("the fresh log holds %d bytes, want only the new line", len(got))
	}
	if old, err := os.ReadFile(path + ".1"); err != nil || string(old) != full {
		t.Errorf("the archived generation is not the full log (%v)", err)
	}
}

// ROTATION UNDER CONTENTION: launches that reach a full log at the same moment — a restore
// storm, the event this log exists to record — rotate it once, and lose neither the archived
// generation nor any launch's line. Each round fills the log to the brim, then releases a
// crowd of writers at once. A lock taken on the file being rotated let a writer that opened
// the old file rename the NEW one over the archive, deleting the whole previous generation.
func TestConcurrentLaunchesAtTheRotationBoundaryLoseNothing(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	path := MachineLaunchLogPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	full := strings.Repeat("x", launchLogMaxBytes-10) + "\n"
	const writers = 24
	for round := 0; round < 8; round++ {
		_ = os.Remove(path + ".1")
		if err := os.WriteFile(path, []byte(full), 0o600); err != nil {
			t.Fatal(err)
		}
		start := make(chan struct{})
		var wg sync.WaitGroup
		for i := 0; i < writers; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				<-start
				appendLaunchLine(path, fmt.Sprintf("launch %d.%d\n", round, i))
			}(i)
		}
		close(start)
		wg.Wait()
		archived, err := os.ReadFile(path + ".1")
		if err != nil || string(archived) != full {
			t.Fatalf("round %d: the archived generation is %d bytes (%v), want the full log that was "+
				"rotated: concurrent rotation deleted it", round, len(archived), err)
		}
		active, _ := os.ReadFile(path)
		for i := 0; i < writers; i++ {
			if want := fmt.Sprintf("launch %d.%d\n", round, i); strings.Count(string(active), want) != 1 {
				t.Fatalf("round %d: launch %d's line is not in the active log exactly once:\n%s", round, i, active)
			}
		}
	}
}

// THE EARLIEST GUARDS REFUSE LAUNCHES TOO. OQ-PR3 ruled one line per launch, refused or not,
// and the three refusals Run makes before any other work — the live workspace from inside a
// jail, a workspace holding the credential boundary, a linked .yolo — are launches the user
// typed. The line lands in yolo's own log directory, never under the workspace, and names it
// only by its code.
func TestALaunchRefusedByAnEarliestGuardLeavesItsLine(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, home string) (ws string, env map[string]string)
	}{
		{"live workspace from inside a jail", func(*testing.T, string) (string, map[string]string) {
			return "/workspace", map[string]string{"YOLO_VERSION": "0.8.0-test"}
		}},
		{"workspace is the home", func(_ *testing.T, home string) (string, map[string]string) {
			return home, nil
		}},
		{"linked .yolo", func(t *testing.T, _ string) (string, map[string]string) {
			ws := t.TempDir()
			if err := os.Symlink(t.TempDir(), filepath.Join(ws, ".yolo")); err != nil {
				t.Fatal(err)
			}
			return ws, nil
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := scopeGuardHome(t)
			ws, env := tc.setup(t, home)
			var stdout, stderr bytes.Buffer
			o := dispatchOptions(t, ws, "podman", &stdout, &stderr, nil)
			o.Getenv = guardEnv(env)
			if rc := Run(*o); rc != 1 || !strings.Contains(stderr.String(), "Refusing to launch") {
				t.Fatalf("Run = %d, want the guard's refusal\nstderr:\n%s", rc, stderr.String())
			}
			assertOneProjectLaunchLine(t, ws, "runtime=- podman_wait=- tries=- outcome=not-started rc=1")
		})
	}
}

// launchLogAtExit reads the launch log from an arm's exit, which runs on the arm's goroutine and
// so may not fail the test itself: "" when there is no log.
func launchLogAtExit() string {
	data, _ := os.ReadFile(MachineLaunchLogPath())
	return strings.TrimSpace(string(data))
}

// A SIGNAL AFTER PACK STAGING ENDS THE LAUNCH THROUGH ITS GUARD (launchguard.go), whose exit is
// os.Exit: Run's deferred record never runs there, so the guard's exit writes the line itself,
// before the process ends. The line must be in the log AT the exit, since a real exit runs
// nothing after it; the test's fake exit returns, and Run's own return then adds no second one.
func TestALaunchASignalEndsAfterItsPackStagingLeavesItsLine(t *testing.T) {
	home := packHome(t)
	writeUserPacks(t, home, `[]`)
	ws := t.TempDir()
	cname := yoloruntime.JailName(ws, "podman-self")
	t.Setenv("PATH", t.TempDir())
	var atExit string
	exits := seeArmExitsWith(t, cname, func() { atExit = launchLogAtExit() })
	catchSignal(t, syscall.SIGINT)

	var stdout, stderr bytes.Buffer
	o := dispatchOptions(t, ws, "podman", &stdout, &stderr, nil)
	repo, _ := o.RepoRoot()
	o.PathExists = func(p string) bool { return p == filepath.Join(prebuiltBinDir(repo.Root), "yolo-entrypoint") }
	o.Exec = func([]string, string, []string, time.Duration) ExecResult { return ExecResult{Ran: true, RC: 0} }
	var exited *armExit
	o.autoLoad = func(image.AutoLoadOptions) image.LoadResult {
		if err := syscall.Kill(os.Getpid(), syscall.SIGINT); err != nil {
			t.Error(err)
		}
		select {
		case e := <-exits:
			exited = &e
		case <-time.After(5 * time.Second):
		}
		return image.LoadResult{OK: false}
	}
	Run(*o)
	if exited == nil {
		t.Fatalf("no arm ended the launch on its SIGINT, so this test says nothing about its line\n"+
			"stdout:\n%s\nstderr:\n%s", stdout.String(), stderr.String())
	}
	if !strings.Contains(atExit, "outcome=interrupted rc=130") || strings.Count(atExit, "\n") != 0 {
		t.Errorf("at the guard's exit the launch log held %q, want this launch's one line, "+
			"outcome=interrupted rc=130: a real exit writes nothing after it", atExit)
	}
	assertOneLaunchLine(t, ws, "runtime=podman", "outcome=interrupted", "rc=130")
}

// A launch run inside another in this process (a capture jail's) ends the outer launch too when a
// signal ends it: the inner launch's arm exits, the outer launch's guard runs its abandon, and
// that launch's line is written there, with the code the process exits with.
func TestALaunchEndedByTheLaunchInsideItLeavesItsLine(t *testing.T) {
	var atExit string
	f := newGuardFixture(t, "yolo-guard-abandoned")
	f.o.armLaunchRecord()
	innerExit := make(chan int, 1)
	inner := armLaunchSignalsWith(func() {}, func(code int) { atExit = launchLogAtExit(); innerExit <- code })
	t.Cleanup(func() { popLaunchArm(inner) })
	catchSignal(t, syscall.SIGHUP)
	if err := syscall.Kill(os.Getpid(), syscall.SIGHUP); err != nil {
		t.Fatal(err)
	}
	select {
	case code := <-innerExit:
		if code != 128+int(syscall.SIGHUP) {
			t.Fatalf("the inner arm exited %d, want %d", code, 128+int(syscall.SIGHUP))
		}
	case e := <-f.exits:
		t.Fatalf("the outer launch's guard acted (%d) on a signal its inner launch's arm was installed for", e.code)
	case <-time.After(10 * time.Second):
		t.Fatal("no arm acted")
	}
	code := paths.JailShortHash(yoloruntime.FromWorkspace(f.o.Workspace))
	if !strings.Contains(atExit, " launch jail="+code+" ") || !strings.Contains(atExit, "outcome=interrupted rc=129") {
		t.Errorf("at the inner launch's exit the log held %q, want the outer launch's line, "+
			"outcome=interrupted rc=129", atExit)
	}
}

// A SIGNAL AFTER THE KEEPER'S SPAWN AND BEFORE IT SPAWNS THE RUNTIME ends the launch through the
// arm the launch installs once its keeper is spawned (keeperPreReadyTeardown, keeperspawn.go),
// before its line is written: the relay records started only at the keeper's spawned event, and
// that arm's exit, like the guard's, is os.Exit, which Run's deferred record never follows. So
// that arm's exit writes the line too. The keeper here says it started, which the relay reads only
// once that arm is installed and the guard retired, and never that it spawned the runtime; it
// unwinds once the lifeline closes, as keeper.go's does before ready. Run does not return here: its
// arm owns the exit, so Run waits for the process to end (run.go's select {}), and its goroutine
// is left there. None of Run's defers runs either, so the process state they would put back is put
// back here: the pack records (packRecordScope) and the macos-user backend's launch writer
// (attachLaunchLog). Left as this launch set them, a later test read this launch's empty pack
// records, and TestOnlyAWorkspaceSwitchedOnStartsTheBroker failed after it.
func TestALaunchASignalEndsBeforeItsRuntimeIsSpawnedLeavesItsLine(t *testing.T) {
	home := packHome(t)
	writeUserPacks(t, home, `[]`)
	ws := t.TempDir()
	cname := yoloruntime.JailName(ws, "podman-self")
	t.Setenv("PATH", t.TempDir())
	t.Cleanup(func() { _ = os.RemoveAll(hostServiceSocketsDir(cname, false)) })
	t.Cleanup(packRecordScope())
	t.Cleanup(macosuser.SetLaunchWriter(nil))
	var atExit string
	exits := seeArmExitsWith(t, cname, func() { atExit = launchLogAtExit() })
	catchSignal(t, syscall.SIGINT)
	before := installedLaunchArms()
	// The arm that fired never disarms (its exit would have ended the process): it goes here, so
	// a later signal to the test binary reaches no dead arm.
	t.Cleanup(func() {
		for _, a := range installedLaunchArms() {
			if !slices.Contains(before, a) {
				popLaunchArm(a)
			}
		}
	})

	saved := defaultKeeperSpawner
	t.Cleanup(func() { defaultKeeperSpawner = saved })
	defaultKeeperSpawner = func(_ *Options, planPath string, progress, lifeline, _ *os.File, _ []*os.File) (func() int, error) {
		removeKeeperPlan(planPath)
		prog, err := dupCloseOnExec(progress)
		if err != nil {
			return nil, err
		}
		life, err := dupCloseOnExec(lifeline)
		if err != nil {
			_ = prog.Close()
			return nil, err
		}
		if err := writeFrame(prog, frameStarted, []byte("4242")); err != nil {
			_ = prog.Close()
			_ = life.Close()
			return nil, err
		}
		return func() int {
			_, _ = io.Copy(io.Discard, life)
			_ = life.Close()
			_ = prog.Close()
			return 1
		}, nil
	}

	var stdout bytes.Buffer
	o := dispatchOptions(t, ws, "podman", &stdout, &bytes.Buffer{}, nil)
	started := make(chan struct{})
	stderr := &markWriter{mark: "Started the background yolo process (pid 4242)", seen: started}
	o.Stderr = stderr
	repo, _ := o.RepoRoot()
	o.PathExists = func(p string) bool { return p == filepath.Join(prebuiltBinDir(repo.Root), "yolo-entrypoint") }
	o.Exec = func([]string, string, []string, time.Duration) ExecResult { return ExecResult{Ran: true, RC: 0} }
	o.autoLoad = func(image.AutoLoadOptions) image.LoadResult { return image.LoadResult{OK: true, Ref: goldenImageRef} }
	o.RestoreTerminal = func() {}
	go Run(*o)

	select {
	case <-started:
	case <-time.After(20 * time.Second):
		t.Fatalf("the launch never relayed its keeper's start, so this test says nothing about its line\n"+
			"stderr:\n%s", stderr.String())
	}
	if err := syscall.Kill(os.Getpid(), syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
	select {
	case e := <-exits:
		if e.code != 128+int(syscall.SIGINT) {
			t.Errorf("the launch exited %d, want %d", e.code, 128+int(syscall.SIGINT))
		}
	case <-time.After(30 * time.Second):
		t.Fatalf("no arm ended the launch on its SIGINT\nstderr:\n%s", stderr.String())
	}
	if !strings.Contains(atExit, "outcome=interrupted rc=130") || strings.Count(atExit, "\n") != 0 {
		t.Errorf("at the exit of the launch's arm the launch log held %q, want this launch's one "+
			"line, outcome=interrupted rc=130: a real exit writes nothing after it", atExit)
	}
	assertOneLaunchLine(t, ws, "runtime=podman", "outcome=interrupted", "rc=130")
}

// installedLaunchArms is the process's launch arms now, innermost last (armstack.go).
func installedLaunchArms() []*launchSignalArm {
	launchArms.mu.Lock()
	defer launchArms.mu.Unlock()
	return slices.Clone(launchArms.arms)
}

// dupCloseOnExec duplicates f as a spawned keeper's copy, close-on-exec under syscall.ForkLock as
// inProcessKeeper's are, so no process started meanwhile inherits it.
func dupCloseOnExec(f *os.File) (*os.File, error) {
	syscall.ForkLock.RLock()
	fd, err := syscall.Dup(int(f.Fd()))
	if err == nil {
		syscall.CloseOnExec(fd)
	}
	syscall.ForkLock.RUnlock()
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), f.Name()), nil
}

// markWriter is a lockedBuffer that closes seen the first time what it holds contains mark.
type markWriter struct {
	lockedBuffer
	mark string
	seen chan struct{}
	once sync.Once
}

func (m *markWriter) Write(p []byte) (int, error) {
	n, err := m.lockedBuffer.Write(p)
	if strings.Contains(m.lockedBuffer.String(), m.mark) {
		m.once.Do(func() { close(m.seen) })
	}
	return n, err
}
