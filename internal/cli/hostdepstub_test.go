package cli

// hostdepstub_test.go is the package's TEST-SIDE PROTECTION for the host dependency gate
// (docs/reference/report-tiers.md's dependency rule), and it exists because the gate turned two
// properties of the MACHINE into properties of the suite.
//
//  1. A MISSING DECLARED BINARY NOW REFUSES A WRITING APPLY. Before the gate, whether `claude`
//     was on the PATH of the machine running the tests changed one dim line in a report nobody
//     asserted on. Now it changes the exit code, so every fixture that runs `--assert` over a
//     pack declaring a `program` would pass in this development jail (which has all six agent
//     CLIs) and fail on CI (which has none). stubDeclaredBins makes the answer the fixture's.
//
//  2. AN ACCEPTED PROMPT RUNS A REAL INSTALLER. Measured while building the gate: a fixture
//     answering `y` to the loss confirmation had its answer read by the new prompt, and the
//     suite ran `npm install -g solocli` against the real registry. AGENTS.md's no-agent-tests
//     rule is the same rule one level down — an automated test must never install anything —
//     so TestMain below replaces the runner with one that refuses, and a test that wants to
//     exercise an install overrides the seam itself with something that cannot leave the
//     fixture.

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/internaldaemon"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/testsupport"
	"github.com/mschulkind-oss/yolo-jail/internal/testtmp"
)

// TestMain disarms the install runner for the WHOLE package, and isolates the package from the
// staged tree of the jail it may be running inside.
//
// A default that refuses is the only safe one: the gate's prompt reads whatever stdin a
// fixture happened to provide, so any test that answers `y` to any confirmation is one
// `program` contribution away from running `npm install -g` or `curl … | sh` on the machine
// running the suite. Overriding the seam per test would protect the tests someone remembered
// to write it into.
//
// The second line is item 1 again, one variable over: a `host` layer's bytes and the label on
// them are facts of the MACHINE unless a fixture claims them, and in this development jail the
// ambient answers are the developer's own dotfiles and "yolo already rendered those"
// (isolateTheStagedTree, confighostlayer_test.go, which carries the measurement).
func TestMain(m *testing.M) {
	// The import fetcher's installed-yolo helper self-execs this test binary. Dispatch only
	// its literal protocol entry point, never re-run tests or use a fake resolver on this path.
	if len(os.Args) > 1 && os.Args[1] == "git-remote" {
		os.Exit(Main(os.Args))
	}

	// A SELF-EXEC'D DAEMON RUNS THE DAEMON, never this package's suite. execx.SelfExecArgv
	// swaps a doctor_cmd's or a spawn's leading "yolo" for os.Executable(), which here is this
	// test binary, so `yolo loopholes status` over the claude pack execs `<test binary>
	// internal daemon claude-oauth-broker --self-check`. Without this line that child ran every
	// test again, reached the same status path, and started self-checks in sessions of their own
	// that outlived the package run (TestLoopholesStatusSelfChecksLeaveNothingRunning). The same
	// dispatch as internal/cli/run's TestMain, through the one table the CLI uses.
	if internaldaemon.IsDaemonArgv(os.Args) {
		os.Exit(internaldaemon.Run(os.Args[3:]))
	}
	// THE TEST BINARY STANDS IN FOR `yolo` when a launch starts a launch-owned service
	// (the pinned yolo, installYoloStandIn): a child spawned with testAsYoloArg is cli.Main, so a host launch
	// under test runs the real host half (`yolo internal daemon wire-bridge`) and never this
	// package's tests again, which is what a bare os.Executable() self-exec would do.
	if len(os.Args) > 1 && os.Args[1] == testAsYoloArg {
		if path := os.Getenv(testFloorFixtureEnv); path != "" {
			loadTestFloorFixture(path)
		}
		os.Exit(Main(append([]string{"yolo"}, os.Args[2:]...)))
	}
	// Generated Claude security shims self-exec this test binary in the fixture. The
	// opt-in marker routes only that subprocess through the real CLI entry point; ordinary
	// test-binary invocations remain under TestMain and cannot accidentally dispatch.
	if os.Getenv("YOLO_TEST_CLAUDE_SECURITY_DISPATCH") == "1" &&
		len(os.Args) > 2 && os.Args[1] == "internal" && os.Args[2] == "claude-security" {
		os.Exit(Main(os.Args))
	}
	if len(os.Args) > 1 && os.Args[1] == testFakeAgentArg {
		os.Exit(fakeAgentMain())
	}
	if len(os.Args) > 1 && os.Args[1] == testFakeAWSAgentArg {
		os.Exit(fakeAWSAgentMain())
	}
	// A CHILD OF THIS BINARY LEAVES NOTHING BEHIND (testtmp.Isolate): a helper re-exec runs this
	// TestMain again and exits, execs away or is killed before its own removals run, so its
	// directories and t.TempDirs go in a private TMPDIR this process removes.
	releaseTmp := testtmp.Isolate()
	// NO TEST RUNS THE MACHINE'S PODMAN (testsupport.StubPodman): a rootless one leaves its pause
	// process behind, which the TMPDIR leak gate fails the run for. A test that wants podman to
	// answer puts a fake of its own first on PATH.
	releasePodman := testsupport.StubPodman()
	// THE PINNED YOLO (hostpin.go) of a host launch under test is a script that runs this test binary
	// as `yolo` (above): the host-side bundle every launch here resolves, in place of the real one.
	removeYoloStandIn := installYoloStandIn()
	hostLazyLauncherYolo = func() (string, error) { return testStandInYolo(), nil }
	depInstallRun = func(cmd string, _ []string, _ io.Writer, _ bool) error {
		return fmt.Errorf("test guard: refusing to run a pack's install hint %q — override "+
			"depInstallRun in your test if the install itself is what you are exercising", cmd)
	}
	disarmTheHostFloor()
	// A CHILD BUILD JAIL RUN IN THIS PROCESS (runForkBuildJail with --jail-streams) never takes fds 3
	// to 5, which are this test binary's own: a test that means them hands its own.
	forkBuildJailStreams = func() (*os.File, *os.File, *os.File, bool) { return nil, nil, nil, false }
	// EVERY BUILD A JAIL LAUNCH RUNS IS THE fork-build-jail CHILD (buildreport.go), and a test binary
	// never self-execs as one (forkBuildChildCommand): the package's builds run in this process,
	// through the fake capture jail a test installs, unless a test stands in a child of its own.
	forkBuildChild = inProcessForkBuildChild
	// A FAKE CAPTURE JAIL STARTS NO CONTAINER, so the original backend answers "absent" for it. The
	// real probe asks the machine's podman, which is absent on the macOS runner (and any host
	// without podman) and answers "unknown", making every fake build wait out forkBuildGoneWait and
	// then refuse its output. A test about ownership installs a probe of its own.
	probeForkBuildContainer = func(context.Context, string, string, time.Duration) (bool, bool) { return false, true }
	// THE TESTS RUN AS ON THE HOST, wherever the package runs. A jail sets YOLO_VERSION, and with
	// it every host apply refuses (hostapplyinjail.go) — so run inside this repo's own jail the
	// package's host-notch tests would test the refusal instead of the apply, and stay green on
	// CI, where it is unset. A test that is about the jail sets it itself (t.Setenv).
	os.Unsetenv("YOLO_VERSION")
	os.Unsetenv("YOLO_CAPTURES_DIR")
	// NOR DOES A JAIL'S SETUP CHOOSE A TEST'S. This repo's jail exports YOLO_RUNTIME (removed: it
	// refuses every host launch) and may export YOLO_SETUP; fixtures that build their environment
	// from os.Environ would select the outer jail's setup instead of a host's
	// (TestThisPackageClearsTheSetupSelectionEnv).
	testsupport.ClearSetupSelectionEnv()
	// THE CALLER'S YOLO_* DIALS ARE NOT THIS SUITE'S (testsupport.ScrubYoloEnv): a shell under
	// `yolo host` or in a jail exports hatches such as YOLO_ALLOW_MISSING_PROGRAMS that turn an
	// expected refusal into a launch. Past every child dispatch above, which reads its mode variables.
	testsupport.ScrubYoloEnv()
	// A fixture's git reads no machine configuration (testsupport.HermeticGitEnv), and the
	// tripwire makes one that does fail here and on CI, not only on a machine that signs.
	testsupport.ArmGitConfigTripwire()
	// THE HOST-RENDER GATE'S STUCK-DETECTOR IS NOT A TEST'S CLOCK. hostApplyGateBudget is a
	// production second, and a gate test asserting what the observe pass FOUND lost it on a
	// loaded machine (TestHostApplyGateRendersNothingOverAMalformedPack, 2026-10-09, during
	// `just check-ci`): the survey overran, the gate took cannot-determine and launched. The
	// package's budget is therefore the test binary's own deadline; a test about the overrun
	// blocks the survey and sets 10 ms itself (blockGateSurvey).
	flag.Parse()
	hostApplyGateBudget = gateTestBudget()
	releaseStagedTree := isolateTheStagedTree()
	// `yolo host-daemon`, `yolo broker` and host launches ensure real host singletons;
	// they get a private directory, not the machine-wide /tmp/yolo-<name>.* (testsupport).
	releaseSingletons := testsupport.IsolateHostSingletons()
	// AN EMPTY HOME OF ITS OWN (testsupport.IsolateHome): paths.UserConfigPath is under $HOME, and a
	// test that writes user config without pointing HOME elsewhere used to overwrite the developer's
	// real ~/.config/yolo-jail/config.jsonc. A test that sets HOME itself still gets its own.
	releaseHome := testsupport.IsolateHome()
	code := m.Run()
	removePatchedTemplate()
	releasePodman()
	removeYoloStandIn()
	releaseHome()
	releaseSingletons()
	releaseStagedTree()
	os.Exit(releaseTmp(code))
}

// testAsYoloArg makes a child of this test binary run as `yolo` (TestMain).
const testAsYoloArg = "-yolo-cli-test-as-yolo"

// stubBins prepends a temp dir holding an executable stub per name to PATH, and returns it.
//
// PREPENDED, never replacing PATH: depcheck.DetectManager probes for apt/dnf/pacman/brew/nix and
// the install runner needs a shell, so a fixture that owned the whole PATH would be answering
// a different question from the one a run asks. (fakeBinDir, in applyhostdeps_test.go, DOES
// replace PATH — that is its job: pinning exactly one detected manager.)
func stubBins(t *testing.T, names ...string) string {
	t.Helper()
	dir := t.TempDir()
	for _, n := range names {
		if n == "" {
			continue
		}
		if err := os.WriteFile(filepath.Join(dir, n), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return dir
}

// stubDeclaredBins makes every binary the SHIPPED packs declare resolvable — the six agent
// CLIs, today.
//
// ONLY the shipped ones, and the line is where machine-dependence is. A fixture pack declaring
// `program alphacli` is missing on every machine on earth, so its refusal is deterministic and
// the fixture can decide what it wants; `claude` is present in this development jail and absent
// on CI, and that is the difference that decides an exit code. A fixture that needs its OWN
// synthetic binary present calls stubBins with the name, which says so where it is read.
//
// DERIVED from packload.Embedded() rather than a written list of the six: a pack that grows a
// `program` tomorrow would otherwise turn a writing-apply fixture red on a machine lacking that
// tool, which is a fixture failure reported as a product failure.
func stubDeclaredBins(t *testing.T) {
	t.Helper()
	var names []string
	for _, p := range packload.Embedded() {
		for _, d := range p.Decl.DepRequirements() {
			names = append(names, d.Bin)
		}
	}
	stubBins(t, names...)
}

// gateTestBudget is hostApplyGateBudget for this package's tests: testsupport.ReadinessBudget's
// bound, taken from the binary's -timeout flag because TestMain has no t. A gate whose survey
// returns ends at once, so a passing run spends none of it; a survey that never returns fails
// its test on the gate's report before -timeout panics the binary.
func gateTestBudget() time.Duration {
	var timeout time.Duration
	if f := flag.Lookup("test.timeout"); f != nil {
		if g, ok := f.Value.(flag.Getter); ok {
			timeout, _ = g.Get().(time.Duration)
		}
	}
	return testsupport.BudgetWithin(timeout)
}

// TestThisPackageClearsTheSetupSelectionEnv fails if TestMain stops clearing the variables a
// jail exports that select a setup, which would make every launch and listing fixture here
// select the outer jail's setup, or refuse on its removed YOLO_RUNTIME, inside a jail.
func TestThisPackageClearsTheSetupSelectionEnv(t *testing.T) {
	for _, name := range testsupport.SetupSelectionEnv {
		if v, ok := os.LookupEnv(name); ok {
			t.Errorf("%s = %q at a test's start, want TestMain to have cleared it", name, v)
		}
	}
}

// TestThisPackageIsolatesTMPDIR fails if TestMain stops calling testtmp.Isolate, which would
// put every helper child's leftovers back in the machine's TMPDIR.
func TestThisPackageIsolatesTMPDIR(t *testing.T) { testtmp.RequireIsolated(t) }
