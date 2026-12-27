package cli

// buildreport_test.go pins a jail launch's build report (buildreport.go, docs/reference/patched-forks.md
// PF-D79): a successful build is its start line, its disclosure line and its result line on the
// terminal, and everything its build jail printed is in launch.log and the build's own log; the
// nested launch's warnings stay on the terminal; a failed build prints its last lines and its log
// under its failure line; and a build jail that refused is relayed with what it said.

import (
	"bytes"
	"context"
	"fmt"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/capture"
	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
	"github.com/mschulkind-oss/yolo-jail/internal/perf"
	"github.com/mschulkind-oss/yolo-jail/internal/progress"
)

// inProcessForkBuildChild stands in for the fork-build-jail child in this package's tests (TestMain):
// a test binary never self-execs (forkBuildChildCommand), so a build a launch runs as a child runs
// here, in this process, through the fake capture jail a test installs.
func inProcessForkBuildChild(_ context.Context, _ time.Duration, staging string, b forkBuild, s captureStreams,
	color bool) (int, bool) {
	return forkBuildRunJail(staging, b, s, color), false
}

// launchStream is a launch's stderr as the run pipeline tees it (run's teeLog): the terminal takes
// every write but a log-only one, the log every write but a transient one, with color stripped.
type launchStream struct {
	mu        sync.Mutex
	term, log bytes.Buffer
}

var testANSI = regexp.MustCompile("\x1b\\[[0-9;?]*[ -/]*[@-~]")

func (s *launchStream) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.term.Write(p)
	s.log.Write(testANSI.ReplaceAll(p, nil))
	return len(p), nil
}

func (s *launchStream) WriteLog(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.log.Write(testANSI.ReplaceAll(p, nil))
	return len(p), nil
}

func (s *launchStream) WriteTransient(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.term.Write(p)
}

func (s *launchStream) terminal() string { s.mu.Lock(); defer s.mu.Unlock(); return s.term.String() }
func (s *launchStream) logged() string   { s.mu.Lock(); defer s.mu.Unlock(); return s.log.String() }

// The stand-in's lines: what a real build jail's streams carry.
const (
	jailOutLine     = "added 212 packages in 9s"
	jailErrLine     = "src/index.ts(3,1): compiled"
	jailBootLine    = "cgroup delegate: not available (no host daemon socket)"
	jailBuildError  = "Error: a build line's own error, which is not the nested launch's"
	nestedFlakeLine = "Flake source: /opt/yolo-jail/share/yolo-jail (the bundle beside this binary)"
	nestedJailLine  = "Jail: yolo-fork-0123456789abcdef"
	nestedWarning   = "Warning: a nested launch's warning"
	nestedDetail    = "  its detail, indented"
)

// talkingChild is a child that prints on each of its streams as a build jail does — its launch's own
// lines, its jail's boot, the ready, then the build line's output on the child's own stdout and
// stderr, which the launch's lines shared until the ready — then runs the fake build jail in this
// process; rc, when non-zero, ends it there with the toolchain written, a build line that ran and
// failed, after lines more lines on its stderr.
func talkingChild(t *testing.T, rc, lines int) {
	t.Helper()
	prev := forkBuildChild
	forkBuildChild = func(_ context.Context, _ time.Duration, staging string, b forkBuild, s captureStreams,
		color bool) (int, bool) {
		if s.jailOut == nil || s.jailErr == nil || s.jailReady == nil {
			t.Error("a jail launch's build ran its child with no writers for the jail's own lines")
			return 1, false
		}
		fmt.Fprintln(s.errw, nestedFlakeLine)
		fmt.Fprintln(s.errw, nestedJailLine)
		fmt.Fprintln(s.errw, nestedWarning)
		fmt.Fprintln(s.errw, nestedDetail)
		fmt.Fprintln(s.jailErr, jailBootLine)
		s.jailReady()
		fmt.Fprintln(s.out, jailOutLine)
		fmt.Fprintln(s.errw, jailErrLine)
		fmt.Fprintln(s.errw, jailBuildError)
		if rc != 0 {
			// As the real jail ends: the driver records the line's own status and exits 1.
			writeFile(t, filepath.Join(staging, forkToolchainLeaf), "image-identity\n")
			writeFile(t, filepath.Join(staging, capture.InstallerStatusLeaf), strconv.Itoa(rc)+"\n")
			for i := 1; i <= lines; i++ {
				fmt.Fprintf(s.errw, "build output line %d\n", i)
			}
			return 1, false
		}
		return forkBuildRunJail(staging, b, s, color), false
	}
	t.Cleanup(func() { forkBuildChild = prev })
}

// deliverWithStream runs one launch's tree arm for the fixture's extension, its stream the tee.
func (fx *treeFixture) deliverWithStream(t *testing.T, ws string) (run.TreeDelivery, *launchStream) {
	t.Helper()
	stream := &launchStream{}
	req := run.TreeBuildRequest{Trees: []packload.Fork{fx.tree(t)}, Platform: patchedTestPlatform, Runtime: "podman",
		Workspace: ws, Build: true, CopyRoot: filepath.Join(t.TempDir(), "tree.patched"), Stderr: stream,
		Progress: progress.Config{}}
	got := deliverTreesForLaunch(req, stream, stream, false)
	return got[treeKeyCLI], stream
}

// isBuildProgressLine reports whether a terminal line is one a successful build may print: its
// start, disclosure, result, its build jail's warning, the summary, or the launch's copy warning
// for this build (copied). The summary is colored when the terminal allows color, so the prefix
// check reads the line with its escapes removed.
func isBuildProgressLine(line, copied string) bool {
	line = testANSI.ReplaceAllString(line, "")
	return strings.HasPrefix(line, "build extension ") || strings.HasPrefix(line, "  isolated: ") ||
		strings.HasPrefix(line, "built extension ") || strings.HasPrefix(line, "  its build jail: ") ||
		strings.HasPrefix(line, "Builds:") || strings.HasPrefix(line, "  Builds:") ||
		strings.HasPrefix(line, copied)
}

// A colored summary line is still the build's progress: the check must accept it. Red first: the
// check reads the raw line, so the escape at the start hides the summary's prefix.
func TestBuildProgressLineAcceptsAColoredSummary(t *testing.T) {
	colored := "\x1b[1mBuilds:\x1b[0m 1 built  \x1b[2m(2.2s)\x1b[0m"
	if !isBuildProgressLine(colored, "copied: ") {
		t.Fatalf("a colored summary line is rejected as not progress: %q", colored)
	}
	if isBuildProgressLine("\x1b[1mwarning:\x1b[0m stray", "copied: ") {
		t.Fatal("a colored non-progress line is accepted")
	}
}

// A SUCCESSFUL BUILD IS ITS START, ITS DISCLOSURE AND ITS RESULT ON THE TERMINAL, and the nested
// launch's warning under it: no line its build jail printed, of its launch, its boot or its build,
// reaches the terminal, and every one of them is in launch.log, marked with the build's key, and in
// the build's own log. Red when the build act's streams stop being the report's (buildForkUnderLock)
// or the tree arm stops making a report (deliverTreesForLaunch).
func TestASuccessfulBuildsTerminalCarriesOnlyItsProgressLines(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx := newTreeFixture(t, `"f.txt"`)
	stubAtLaunchTiming(t)
	talkingChild(t, 0, 0)
	ws := t.TempDir()
	d, stream := fx.deliverWithStream(t, ws)
	term, logged := stream.terminal(), stream.logged()
	if d.Dir == "" {
		t.Fatalf("nothing was delivered: %+v\n%s", d, term)
	}
	logName := filepath.Join(".yolo", "logs", buildLogName(treeKeyCLI))
	label := "v1.0.0 (" + shortSHA(fx.base) + ")"
	wantLines := []string{
		// The start line: what is built and why, which a line of its own said before, and its log.
		"build extension " + treeKeyCLI + ": " + label + " + 2 patches (series ",
		"), the first build of it on this machine; log: " + logName,
		// The disclosure: the seal and the build line, whole.
		"  " + sealDisclosure("podman") + "; it runs, then copies the checkout: true",
		// The result: the move line, with the store's clause.
		"built extension " + treeKeyCLI + ": " + label + " + 2 patches; this jail runs it",
		" — store key " + d.Entry + ", ",
		// The nested launch's warning, and its detail.
		"  its build jail: " + nestedWarning,
		"  its build jail: " + nestedDetail,
	}
	for _, w := range wantLines {
		if !strings.Contains(term, w) {
			t.Errorf("the terminal lacks %q:\n%s", w, term)
		}
	}
	// The per-launch copy's own warning is the launch's, not the build jail's: where the filesystem
	// cannot reflink (tmpfs, ext4: CI's), capture.reportCopy says the copy cost this workspace its
	// own bytes, a warning a launch prints unchanged (report-tiers.md, the launch stream). Only that
	// line, of this build's entry, and only where the platform copies.
	copied := "yolo: capture " + d.Entry + " was COPIED into " + d.Dir + ": "
	for _, l := range strings.Split(strings.TrimSpace(term), "\n") {
		if !isBuildProgressLine(l, copied) {
			t.Errorf("the terminal carries a line that is not the build's progress: %q\n%s", l, term)
		}
	}
	for _, line := range []string{jailOutLine, jailErrLine, jailBuildError, jailBootLine, nestedFlakeLine, nestedJailLine} {
		if strings.Contains(term, line) {
			t.Errorf("the build jail's line %q reached the terminal:\n%s", line, term)
		}
		if !strings.Contains(logged, "  ["+treeKeyCLI+"] "+line+"\n") {
			t.Errorf("launch.log lacks the build jail's line %q:\n%s", line, logged)
		}
	}
	own, err := os.ReadFile(filepath.Join(ws, logName))
	if err != nil {
		t.Fatalf("the build's own log: %v", err)
	}
	for _, line := range []string{jailOutLine, jailErrLine, nestedFlakeLine, nestedWarning, "it runs, then copies the checkout: true"} {
		if !strings.Contains(string(own), line) {
			t.Errorf("the build's own log lacks %q:\n%s", line, own)
		}
	}
}

// A FAILED BUILD PRINTS ITS LAST LINES AND ITS LOG under its failure line, which the terminal
// otherwise never shows, and the nested launch's warnings under its result line, however long
// before its last lines they came (report-tiers.md's tier 3); one that leaves nothing serving leaves
// its cause to the launch's refusal, which says it once, so its own warning is not printed. Red with
// buildFailed's printRunFailure call deleted, or buildRun.fail's warnings.
func TestAFailedBuildPrintsItsTailAndItsLog(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx := newTreeFixture(t, `"f.txt"`)
	talkingChild(t, 3, 30)
	ws := t.TempDir()
	d, stream := fx.deliverWithStream(t, ws)
	term := stream.terminal()
	if d.Dir != "" {
		t.Fatalf("a failed build delivered %+v", d)
	}
	own := filepath.Join(ws, ".yolo", "logs", buildLogName(treeKeyCLI))
	for _, w := range []string{
		"Building extension " + treeKeyCLI + ": failed (",
		"  its last 20 lines:",
		"    build output line 30",
		"    build output line 11",
		"  its whole output: " + own + ", and in " + filepath.Join(ws, ".yolo", "logs", run.LaunchLogName),
		// The nested launch's warning, which came before the last 20 lines, under the result line.
		"  its build jail: " + nestedWarning,
		"  its build jail: " + nestedDetail,
	} {
		if !strings.Contains(term, w) {
			t.Errorf("the failure lacks %q:\n%s", w, term)
		}
	}
	if !d.Unsaid || !strings.Contains(d.Reason, "failed on the host") || strings.Contains(term, ": the build of ") {
		t.Errorf("the failed build's cause is said by the act, or not left to the launch (%+v):\n%s", d, term)
	}
	if r, w := strings.Index(term, "Building extension "+treeKeyCLI+": failed ("), strings.Index(term, nestedWarning); w < r {
		t.Errorf("the nested launch's warning is not under the build's result line:\n%s", term)
	}
	if strings.Contains(term, "build output line 10\n") || strings.Contains(term, "its output is above") {
		t.Errorf("the failure printed more than the last 20 lines, or pointed above:\n%s", term)
	}
	if data, err := os.ReadFile(own); err != nil || !strings.Contains(string(data), "build output line 1\n") {
		t.Errorf("the build's own log does not hold its whole output (%v):\n%s", err, data)
	}
}

// A BUILD LINE THAT RAN AND FAILED IS SAID AS ONE, NEVER AS A JAIL THAT REFUSED TO START (PPX-D47),
// and with the build line's OWN exit status, never the driver's: the capture driver exits 1 for every
// failure, so the jail's exit said neither the line's status nor whether the line or the driver
// after it failed. A line that succeeded and a driver that failed after it is said as that; with no
// record of the line's status, neither is claimed. Red with buildFork's read of the driver's record
// deleted, or forkBuildLineFailed's three cases collapsed.
func TestAFailedBuildLinesReasonSaysWhichFailedAndTheLinesStatus(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	for _, tc := range []struct {
		name   string
		status string // the driver's record of the line's status; "" for none
		want   string
	}{
		{"the build line failed", "3", "the build line ran and failed with exit status 3"},
		{"the driver failed after the build line", "0",
			"the build line succeeded, then capturing its output failed; its build jail exited 1"},
		{"no record of the line's status", "", "the build line started, and its build jail exited 1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx := newTreeFixture(t, `"f.txt"`)
			prev := forkBuildChild
			forkBuildChild = func(_ context.Context, _ time.Duration, staging string, _ forkBuild, _ captureStreams,
				_ bool) (int, bool) {
				writeFile(t, filepath.Join(staging, forkToolchainLeaf), "image-identity\n")
				if tc.status != "" {
					writeFile(t, filepath.Join(staging, capture.InstallerStatusLeaf), tc.status+"\n")
				}
				return 1, false
			}
			t.Cleanup(func() { forkBuildChild = prev })
			d, stream := fx.deliverWithStream(t, t.TempDir())
			if d.Dir != "" || d.Cause != nil {
				t.Fatalf("a failed build delivered %+v, or was handed over as a jail that did not start", d)
			}
			if !strings.Contains(d.Reason, tc.want) {
				t.Errorf("the reason does not say %q:\n%s\n%s", tc.want, d.Reason, stream.terminal())
			}
			for _, not := range []string{"refused to start", "before its build line"} {
				if strings.Contains(d.Reason+stream.terminal(), not) {
					t.Errorf("a build line that ran is said as %q:\n%s\n%s", not, d.Reason, stream.terminal())
				}
			}
			if tc.status != "3" && strings.Contains(d.Reason, "ran and failed") {
				t.Errorf("a failure the build line did not have is said as the line's:\n%s", d.Reason)
			}
		})
	}
}

// EVERY FAILED BUILD'S REASON KEEPS ITS LOG IN THE HEADLINE A LAUNCH OR A LAUNCHER SAYS: the
// reason carries the build's error and its own log's path in parentheses, and the headline is cut
// at the dash before the act that tries again (entrypoint.CutReason). Most of the build's errors
// say " — " themselves (an empty result, every admission check), and a cut at the FIRST dash ended
// each of those headlines inside the error, so the launch named no log for any of them. The
// class, through the real build path: a failed build line, a driver that failed after one, and each
// refusal of the build's result. Red with CutReason's parenthesis rule deleted.
func TestEveryFailedBuildsHeadlineKeepsItsLog(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	for _, tc := range []struct {
		name  string
		set   func(*treeFixture)
		child func(t *testing.T, staging string) int
	}{
		{"a build line that failed", nil, func(t *testing.T, staging string) int {
			writeFile(t, filepath.Join(staging, forkToolchainLeaf), "x\n")
			writeFile(t, filepath.Join(staging, capture.InstallerStatusLeaf), "2\n")
			return 1
		}},
		{"a driver that failed after the build line", nil, func(t *testing.T, staging string) int {
			writeFile(t, filepath.Join(staging, forkToolchainLeaf), "x\n")
			writeFile(t, filepath.Join(staging, capture.InstallerStatusLeaf), "0\n")
			return 1
		}},
		{"an empty result", func(fx *treeFixture) { fx.empty = true }, nil},
		{"a path outside the tree", func(fx *treeFixture) { fx.stray = true }, nil},
		{"a reference to the build's home", func(fx *treeFixture) { fx.homeRef = true }, nil},
		{"a declared path the build left out", func(fx *treeFixture) { fx.noFile = true }, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx := newTreeFixture(t, `"f.txt"`)
			if tc.set != nil {
				tc.set(fx)
			}
			if tc.child != nil {
				prev := forkBuildChild
				forkBuildChild = func(_ context.Context, _ time.Duration, staging string, _ forkBuild, _ captureStreams,
					_ bool) (int, bool) {
					return tc.child(t, staging), false
				}
				t.Cleanup(func() { forkBuildChild = prev })
			}
			ws := t.TempDir()
			d, stream := fx.deliverWithStream(t, ws)
			if d.Dir != "" {
				t.Fatalf("a failed build delivered %+v\n%s", d, stream.terminal())
			}
			own := "its log: " + filepath.Join(ws, ".yolo", "logs", buildLogName(treeKeyCLI))
			head, next, cut := entrypoint.CutReason(d.Reason)
			if !strings.Contains(head, own) {
				t.Errorf("the headline lacks %q:\n%s", own, head)
			}
			if !cut || strings.Contains(next, own) || next == "" {
				t.Errorf("the act that tries again is not cut off the headline (%v): %q", cut, next)
			}
		})
	}
}

// A BUILD JAIL THAT REFUSED before its build line ran is relayed with what it said (PPX-D39), from
// the stream it was printed on, each line its own (PPX-D42), in the cause the launch is handed, which
// says it once (run's missingbuilds.go); the build's result line says the jail stopped. Red with the
// relay's tail on the launch's streams (jailTail.tee) or the cause's hand in notStarted deleted.
func TestABuildJailsRefusalIsHandedToTheLaunch(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx := newTreeFixture(t, `"f.txt"`)
	prev := forkBuildChild
	forkBuildChild = func(_ context.Context, _ time.Duration, _ string, _ forkBuild, s captureStreams, _ bool) (int, bool) {
		fmt.Fprintln(s.errw, nestedFlakeLine)
		fmt.Fprintln(s.out, "Refusing to launch: the config changed and was not approved")
		fmt.Fprintln(s.out, "  key: packs")
		return 1, false
	}
	t.Cleanup(func() { forkBuildChild = prev })
	d, stream := fx.deliverWithStream(t, t.TempDir())
	term := stream.terminal()
	if !strings.Contains(term, "Building extension "+treeKeyCLI+": its build jail exited 1 before its build line ran (") {
		t.Errorf("the build's result does not say its jail stopped:\n%s", term)
	}
	if want := []string{"Refusing to launch: the config changed and was not approved", "key: packs"}; d.Cause == nil ||
		!slices.Equal(d.Cause.Lines, want) {
		t.Errorf("the launch is handed the cause %+v, want the refusal's lines %q", d.Cause, want)
	}
	if strings.Contains(term, " / ") || strings.Contains(term, "Refusing to launch") {
		t.Errorf("the act said the cause the launch says once, or joined its lines:\n%s", term)
	}
}

// A PLAIN FORK'S LAUNCH BUILD is one progress line as well: its start line with the build line,
// its result with the store's clause, and its build jail's output in launch.log alone. Red with
// buildPlainForkForLaunch's report deleted.
func TestAPlainForksLaunchBuildIsOneProgressLine(t *testing.T) {
	f := forkBuildHome(t)
	var jailSeen run.Options
	withFakeCaptureJail(t, fakeBuildJail(t, &jailSeen, probetoolBuilt))
	talkingChild(t, 0, 0)
	stream := &launchStream{}
	got := buildForksForLaunch(run.ForkBuildRequest{Pins: []packload.ForkPin{{Fork: f, Commit: forkTestCommit}},
		Platform: "linux/arm64", Workspace: t.TempDir(), Stderr: stream}, stream, stream, false)
	term := stream.terminal()
	if got["probetool"].Key == "" {
		t.Fatalf("no build was delivered: %+v\n%s", got, term)
	}
	for _, w := range []string{"fork builds  1 fork never built at its pin on this machine",
		"build fork " + f.Key() + ": " + f.Source + " at " + shortSHA(forkTestCommit),
		"  " + sealDisclosure("podman") + "; it runs: " + f.Build,
		"built fork " + f.Key() + " at " + shortSHA(forkTestCommit) + "; this jail runs it — store key " + got["probetool"].Key,
	} {
		if !strings.Contains(term, w) {
			t.Errorf("the terminal lacks %q:\n%s", w, term)
		}
	}
	if strings.Contains(term, jailOutLine) || !strings.Contains(stream.logged(), jailOutLine) {
		t.Errorf("the build jail's output is on the terminal or missing from the log:\n%s", term)
	}
}

// launchReported runs one jail launch's advance as its slot's pool runs it (addForkKeys), on one
// stream.
func (fx *patchedAdvanceFixture) launchReported(t *testing.T) (advanceResult, string) {
	t.Helper()
	stream := &launchStream{}
	pool := newBuildPool(stream, progress.Config{}, false, "", "podman", 0, 0, &run.ActInterrupt{})
	var r advanceResult
	pool.add("fork forkpack/tool", func(it *poolItem) {
		r = advancePatchedFork(fx.fork(t), advanceOptions{platform: patchedTestPlatform, runtime: "podman",
			out: it.stream(), errw: it.stream(), launch: true, report: pool.report, slot: it})
	})
	pool.run()
	return r, stream.terminal()
}

// A JAIL LAUNCH'S FIRST ADVANCE BUILDS IN THE CHILD, under the pool's interrupt scope — so its
// output is kept off the terminal, and a Ctrl-C ends its wait and not the launch (PF-D80) — and a fit
// that fails sends the advance to the series' base under the same start line, carrying the base's
// clause (PF-D23, PF-D79). Red with the advance's report-mode child runner or its start line deleted.
func TestAJailLaunchsFirstAdvanceBuildsInTheChildAndItsBaseGetsTheStartLine(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx := newPatchedAdvanceFixture(t, "")
	v11 := fx.commit(t, "v1.1.0", map[int]string{14: "fourteen"})
	fx.failBuildsOf(t, "fourteen")
	r, term := fx.launchReported(t)
	if r.delivery.Key == "" || fx.child != 2 || !slices.Equal(fx.scoped, []bool{true, true}) {
		t.Fatalf("handed %+v after %d child builds (scoped %v), want the fit's and then the base's, under the pool's scope\n%s",
			r.delivery, fx.child, fx.scoped, term)
	}
	fit, base := "v1.1.0 ("+shortSHA(v11)+") + 2 patches (series ", "v1.0.0 ("+shortSHA(fx.base)+") + 2 patches (series "
	held := "held at the series' base, since the newest version the series takes did not build"
	for _, w := range []string{
		"build fork forkpack/tool: " + fit,
		"), the first build of it on this machine",
		"  " + sealDisclosure("podman") + "; it runs: sh build.sh",
		"Building fork forkpack/tool: failed (",
		"so the series is built at its base v1.0.0 (" + shortSHA(fx.base) + ") instead",
		"build fork forkpack/tool: " + base,
		") — " + held,
		"built fork forkpack/tool: v1.0.0 (" + shortSHA(fx.base) + ") + 2 patches; this jail runs it — " + held + " — store key ",
	} {
		if !strings.Contains(term, w) {
			t.Errorf("the launch lacks %q:\n%s", w, term)
		}
	}
	for _, gone := range []string{"takes the series; building it", "in a sealed jail", "checking fork", "no build of it on this machine yet; replaying",
		"so it is built at its base"} {
		if strings.Contains(term, gone) {
			t.Errorf("the launch still prints %q, which the start line carries:\n%s", gone, term)
		}
	}
}

// A SERVING ADVANCE'S START LINE carries the wait and what a Ctrl-C starts the jail on, and its
// build runs under the interrupt scope (PF-D25).
func TestAServingAdvancesStartLineCarriesItsWait(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx, v11, _, _, _, _ := firstAdvance(t)
	v13 := fx.commit(t, "v1.3.0", map[int]string{14: "fourteen", 16: "sixteen"})
	fx.later(2 * time.Hour)
	fx.child, fx.scoped = 0, nil
	r, term := fx.launchReported(t)
	if !r.built || fx.child != 1 || !slices.Equal(fx.scoped, []bool{true}) {
		t.Fatalf("built %v in %d child builds (scoped %v), want one scoped build\n%s", r.built, fx.child, fx.scoped, term)
	}
	for _, w := range []string{
		"build fork forkpack/tool: v1.3.0 (" + shortSHA(v13) + ") + 2 patches (series ",
		"), upstream moved past the good build v1.1.0 (" + shortSHA(v11) + ") — this launch waits for it, at most " +
			forkBuildWaitBound.String() + ", and a Ctrl-C starts this jail on the good build v1.1.0 (" + shortSHA(v11) + ") instead",
		"updated fork forkpack/tool: v1.1.0 (" + shortSHA(v11) + ") → v1.3.0 (" + shortSHA(v13) + "), 2 patches; " +
			"this jail runs the new build — store key ",
	} {
		if !strings.Contains(term, w) {
			t.Errorf("the launch lacks %q:\n%s", w, term)
		}
	}
	if strings.Contains(term, "upstream moved — ") {
		t.Errorf("the launch still prints the line the start line carries:\n%s", term)
	}
}

// A BUILD LAUNCHED FROM INSIDE A JAIL SAYS IT SHARES THAT JAIL'S NETWORK: a nested podman is forced
// onto its launcher's namespace whatever the seal asks, so the start line and the build's own log
// say so rather than claiming a bridge (FP-D13). Red with the disclosure's network clause fixed.
func TestABuildsSealDisclosureNamesTheNetworkItsLaunchApplies(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	for _, shared := range []bool{false, true} {
		prev := sealSharesNetwork
		var asked []string
		sealSharesNetwork = func(rt string) bool { asked = append(asked, rt); return shared }
		fx := newTreeFixture(t, `"f.txt"`)
		talkingChild(t, 0, 0)
		ws := t.TempDir()
		_, stream := fx.deliverWithStream(t, ws)
		sealSharesNetwork = prev
		term := stream.terminal()
		own, _ := os.ReadFile(filepath.Join(ws, ".yolo", "logs", buildLogName(treeKeyCLI)))
		bridged, nested := "and a bridged network, never the host's", "the network of the jail it is launched from"
		want, gone := bridged, nested
		if shared {
			want, gone = nested, bridged
		}
		if !strings.Contains(term, want) || strings.Contains(term, gone) || !strings.Contains(string(own), want) {
			t.Errorf("shared %v: the start line or the build's log does not say %q:\n%s\n%s", shared, want, term, own)
		}
		if !slices.Contains(asked, "podman") {
			t.Errorf("shared %v: the disclosure was not asked about the launch's runtime, but %q", shared, asked)
		}
	}
}

// A BUILD'S OWN LOG KEEPS EVERY BUILD OF ITS KEY THIS LAUNCH RAN: a fit that fails sends the advance
// to the series' base, whose build would otherwise rewrite the log the fit's failure names, so "its
// whole output" would hold the base's output alone. Red with every begin truncating the log.
func TestABuildLogKeepsEveryBuildOfItsKeyThisLaunch(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx := newPatchedAdvanceFixture(t, "")
	fx.commit(t, "v1.1.0", map[int]string{14: "fourteen"})
	fx.failBuildsOf(t, "fourteen")
	attempts := 0
	prev := forkBuildChild
	forkBuildChild = func(ctx context.Context, d time.Duration, staging string, b forkBuild, s captureStreams, color bool) (int, bool) {
		attempts++
		fmt.Fprintf(s.jailOut, "build attempt %d output\n", attempts)
		return prev(ctx, d, staging, b, s, color)
	}
	t.Cleanup(func() { forkBuildChild = prev })
	ws := t.TempDir()
	stream := &launchStream{}
	pool := newBuildPool(stream, progress.Config{}, false, ws, "podman", 0, 0, &run.ActInterrupt{})
	var r advanceResult
	pool.add("fork forkpack/tool", func(it *poolItem) {
		r = advancePatchedFork(fx.fork(t), advanceOptions{platform: patchedTestPlatform, runtime: "podman", workspace: ws,
			out: it.stream(), errw: it.stream(), launch: true, report: pool.report, slot: it})
	})
	pool.run()
	term := stream.terminal()
	own := filepath.Join(ws, ".yolo", "logs", buildLogName("forkpack/tool"))
	if r.delivery.Key == "" || attempts != 2 || !strings.Contains(term, "  its whole output: "+own) {
		t.Fatalf("handed %+v after %d builds; want the base's after the fit's failure named %s\n%s", r.delivery, attempts, own, term)
	}
	data, _ := os.ReadFile(own)
	for _, w := range []string{"build attempt 1 output", "build attempt 2 output"} {
		if !strings.Contains(string(data), w) {
			t.Errorf("the build's own log lacks %q:\n%s", w, data)
		}
	}
	if strings.Count(string(data), "=== yolo build of ") != 2 {
		t.Errorf("the build's own log does not head each build:\n%s", data)
	}
}

// A CRLF-TERMINATED LINE IS A LINE: a carriage return that only ends a line clears nothing, so the
// build jail's line reaches launch.log and a nested warning ending in one stays on the terminal; a
// carriage return that redraws a line still keeps only what a terminal shows. Red with '\r' clearing
// the line in progress at once.
func TestACRLFLineFromABuildJailIsKept(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx := newTreeFixture(t, `"f.txt"`)
	prev := forkBuildChild
	forkBuildChild = func(_ context.Context, _ time.Duration, staging string, b forkBuild, s captureStreams, color bool) (int, bool) {
		fmt.Fprint(s.jailOut, "crlf line from the build\r")
		fmt.Fprint(s.jailOut, "\n")
		fmt.Fprint(s.jailOut, "50%\r100% redrawn\n")
		fmt.Fprint(s.errw, "Warning: crlf warning\r\n")
		return forkBuildRunJail(staging, b, s, color), false
	}
	t.Cleanup(func() { forkBuildChild = prev })
	d, stream := fx.deliverWithStream(t, t.TempDir())
	term, logged := stream.terminal(), stream.logged()
	if d.Dir == "" {
		t.Fatalf("nothing was delivered: %+v\n%s", d, term)
	}
	for _, w := range []string{"  [" + treeKeyCLI + "] crlf line from the build\n", "  [" + treeKeyCLI + "] 100% redrawn\n"} {
		if !strings.Contains(logged, w) {
			t.Errorf("launch.log lacks %q:\n%s", w, logged)
		}
	}
	if strings.Contains(logged, "50%") {
		t.Errorf("launch.log kept a redrawn line's first draw:\n%s", logged)
	}
	if !strings.Contains(term, "  its build jail: Warning: crlf warning") {
		t.Errorf("the CRLF-terminated nested warning is not on the terminal:\n%s", term)
	}
}

// IN A POOL A CHECK'S WAIT FOR A LOCK IS RECORDED: the key's line on the pool's progress line says
// what it waits for, and launch.log keeps the notice, marked with the key. Red with the pool's
// Begin discarding the notice.
func TestAPoolChecksLockWaitIsShownAndLogged(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	t.Setenv(paths.VerboseEnv, "1")
	fx := newPatchedAdvanceFixture(t, "")
	f := fx.fork(t)
	held, release := make(chan struct{}), make(chan struct{})
	go func() {
		_ = patchedAdvanceStore(true).WithCheckRecord(f.Key(), nil, func(*packsrc.CheckRecord, error, func() error) (bool, error) {
			close(held)
			<-release
			return false, nil
		})
	}()
	<-held
	stream := &launchStream{}
	pool := newBuildPool(stream, progress.Config{Live: true, Immediate: true, Plain: true, Width: func() int { return 140 }},
		false, t.TempDir(), "podman", 0, 0, &run.ActInterrupt{})
	var line string
	pool.add("fork forkpack/tool", func(it *poolItem) {
		go func() {
			defer close(release)
			deadline := time.Now().Add(eventGuard)
			for time.Now().Before(deadline) {
				line = stream.terminal()
				if strings.Contains(line, "to release the check record of") {
					return
				}
				time.Sleep(10 * time.Millisecond)
			}
		}()
		advancePatchedFork(f, advanceOptions{platform: patchedTestPlatform, runtime: "podman", out: it.stream(),
			errw: it.stream(), launch: true, report: pool.report, slot: it})
	})
	pool.run()
	want := "waiting for other work in this same yolo process to release the check record of " + f.Key()
	if !strings.Contains(line, want) {
		t.Errorf("the pool's line never said the check's wait; it read %q", line)
	}
	if !strings.Contains(stream.logged(), "  ["+f.Key()+"] "+want) {
		t.Errorf("launch.log lacks the check's wait:\n%s", stream.logged())
	}
}

// A KEY STOPPED WAITING FOR A CHECK SLOT SAYS SO ONCE: a Ctrl-C that lands while a key waits for
// the pool's only check slot ends the key with one line. Red with the pool branch of
// advancePatchedFork repeating what actStopped said.
func TestAKeyStoppedWaitingForACheckSlotSaysSoOnce(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx := newTreesFixture(t, 1)
	act := &run.ActInterrupt{}
	stream := &launchStream{}
	ws := t.TempDir()
	pool := newBuildPool(stream, progress.Config{}, false, ws, "podman", 1, 0, act)
	if !pool.checks.acquire(context.Background(), 1000) {
		t.Fatal("the only check slot could not be held")
	}
	req := run.TreeBuildRequest{Trees: fx.trees, Platform: patchedTestPlatform, Runtime: "podman", Workspace: ws,
		Build: true, CopyRoot: filepath.Join(t.TempDir(), "trees.patched"), Stderr: stream, Interrupt: act}
	f := fx.trees[0]
	pool.add(f.Label(), func(it *poolItem) { deliverTree(f, req, pool.report, it, false) })
	go func() {
		time.Sleep(500 * time.Millisecond)
		_ = syscall.Kill(os.Getpid(), syscall.SIGINT)
	}()
	pool.run()
	term := stream.terminal()
	if n := strings.Count(term, "a Ctrl-C ended this launch's wait for its patched builds"); n != 1 {
		t.Errorf("the stopped key said its Ctrl-C %d times, want once:\n%s", n, term)
	}
}

// A FAILED BUILD'S TAIL IS ITS OWN OUTPUT: a nested launch that printed more lines before its jail
// booted than the tail holds, and a build line that printed two, shows the build's two — its error
// — and none of the launch's, which are in the logs. Red with failureLines keeping every stream's
// last lines alike, which then shows the launch's lines and loses the error.
func TestAFailedBuildsTailIsItsOwnOutput(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx := newTreeFixture(t, `"f.txt"`)
	prev := forkBuildChild
	forkBuildChild = func(_ context.Context, _ time.Duration, staging string, b forkBuild, s captureStreams,
		color bool) (int, bool) {
		for i := 1; i <= 30; i++ {
			fmt.Fprintf(s.errw, "nested launch line %d\n", i)
		}
		s.jailReady()
		fmt.Fprintln(s.jailOut, "compiling the extension")
		fmt.Fprintln(s.jailErr, "error: the extension does not compile")
		writeFile(t, filepath.Join(staging, forkToolchainLeaf), "image-identity\n")
		return 3, false
	}
	t.Cleanup(func() { forkBuildChild = prev })
	d, stream := fx.deliverWithStream(t, t.TempDir())
	term := stream.terminal()
	if d.Dir != "" {
		t.Fatalf("a failed build delivered %+v", d)
	}
	for _, w := range []string{"  its last 2 lines:", "    compiling the extension", "    error: the extension does not compile"} {
		if !strings.Contains(term, w) {
			t.Errorf("the failure lacks %q:\n%s", w, term)
		}
	}
	if strings.Contains(term, "nested launch line") {
		t.Errorf("the failure's tail shows the nested launch's lines, not the build's:\n%s", term)
	}
	if !strings.Contains(stream.logged(), "nested launch line 1") {
		t.Errorf("launch.log lacks the nested launch's lines:\n%s", stream.logged())
	}
}

func TestPreparationSpanForIncludesExtraAttrs(t *testing.T) {
	var events []perf.Event
	log := perf.NewTraced(nil, perf.MintTrace(), func(e perf.Event) { events = append(events, e) })
	report := newBuildReport("", "podman", bytes.NewBuffer(nil), false)
	report.perf = log

	sp := report.preparationSpanFor("preparation.copy_install", "pack/ext",
		perf.Attr{Key: "target", Value: ".pi/agent/extensions/ext"},
		perf.Attr{Key: "reuse", Value: "false"},
	)
	sp.EndWith(perf.Attr{Key: "mode", Value: "reflink"})

	if len(events) != 2 {
		t.Fatalf("expected 2 events, got %d: %+v", len(events), events)
	}
	start := events[0]
	if start.Kind != perf.KindStart || len(start.Attrs) != 3 ||
		start.Attrs[0].Key != "key" || start.Attrs[0].Value != "pack/ext" ||
		start.Attrs[1].Key != "target" || start.Attrs[1].Value != ".pi/agent/extensions/ext" ||
		start.Attrs[2].Key != "reuse" || start.Attrs[2].Value != "false" {
		t.Fatalf("unexpected start attrs: %+v", start.Attrs)
	}
	end := events[1]
	if end.Kind != perf.KindEnd || len(end.Attrs) != 1 || end.Attrs[0].Key != "mode" || end.Attrs[0].Value != "reflink" {
		t.Fatalf("unexpected end attrs: %+v", end.Attrs)
	}
}

func TestBuildReportShortReasonVocabulary(t *testing.T) {
	fork := packload.Fork{Pack: "pi-fork", Bin: "pi"}
	tree := packload.Fork{Pack: "goldfish", Bin: "goldfish", Run: "./goldfish"}

	if got := buildMissShortReason(forkBuild{Fork: fork}, &forkBuildMissError{kind: forkBuildMissNoPrior}); got != "first build" {
		t.Errorf("no-prior shortReason = %q, want %q", got, "first build")
	}
	if got := buildMissShortReason(forkBuild{Fork: fork}, &forkBuildMissError{kind: forkBuildMissRevision}); got != "commit changed" {
		t.Errorf("fork revision shortReason = %q, want %q", got, "commit changed")
	}
	if got := buildMissShortReason(forkBuild{Fork: tree}, &forkBuildMissError{kind: forkBuildMissRevision}); got != "tree changed" {
		t.Errorf("tree revision shortReason = %q, want %q", got, "tree changed")
	}
	if got := buildMissShortReason(forkBuild{Fork: fork}, &forkBuildMissError{kind: forkBuildMissRecipe}); got != "recipe changed" {
		t.Errorf("recipe shortReason = %q, want %q", got, "recipe changed")
	}

	cases := []struct {
		why  string
		want string
	}{
		{", upstream moved past the good build v1.0.0", "upstream updated"},
		{", its patch series digest (a -> b) and build recipe (c -> d) changed since the good build v1.0.0", "patch + recipe changed"},
		{", its patch series digest changed (a -> b) since the good build v1.0.0", "patch changed"},
		{", its patch branch commit changed (a -> b) since the good build v1.0.0", "patch changed"},
		{", its build recipe changed (a -> b) since the good build v1.0.0", "recipe changed"},
		{", the good build v1.0.0 being gone from the capture store", "cache missing"},
		{", the first build of it on this machine", "first build"},
		{" — held at the series' base, which no version of the branch takes the series past", "base build"},
	}
	for _, tc := range cases {
		if got := shortReasonFromWhy(tc.why); got != tc.want {
			t.Errorf("shortReasonFromWhy(%q) = %q, want %q", tc.why, got, tc.want)
		}
	}
}

func TestBuildReportBootBoilerplateFilteredFromLivePanel(t *testing.T) {
	sink := &transientSink{}
	ws := t.TempDir()
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	advanceClock := func() {
		mu.Lock()
		now = now.Add(time.Second)
		mu.Unlock()
	}
	cfg := progress.Config{
		Live:      true,
		Immediate: true,
		Plain:     true,
		Width:     func() int { return 100 },
		Height:    func() int { return 24 },
		Now:       func() time.Time { mu.Lock(); defer mu.Unlock(); return now },
	}
	pool := newBuildPool(sink, cfg, false, ws, "podman", 0, 0, &run.ActInterrupt{})
	f := packload.Fork{Pack: "pi-fork", Bin: "pi"}
	var preBootTerm, postBootTerm, buildLogPath string
	pool.addFork(f, func(it *poolItem) {
		release, _ := it.build()
		defer release()
		r := pool.report.begin(buildStart{
			fork: f,
			what: "v1.0.0",
			why:  ", the first build of it on this machine",
			line: "npm run build",
		}, it)
		buildLogPath = r.logPath
		s := r.streams()
		fmt.Fprintln(s.errw, nestedFlakeLine)
		fmt.Fprintln(s.errw, nestedJailLine)
		advanceClock()
		fmt.Fprintln(s.errw, nestedWarning)
		preBootTerm, _ = sink.halves()

		s.jailReady()
		fmt.Fprintln(s.out, "⚡ Executing pi")
		advanceClock()
		fmt.Fprintln(s.out, jailOutLine)
		advanceClock()
		fmt.Fprintln(s.errw, jailErrLine)
		postBootTerm, _ = sink.halves()
		r.done("[green]built[/green] " + f.Label())
	})
	pool.run()

	// Pre-boot: boilerplate is filtered from live panel, subdued status is shown, tier3 warning passes through.
	if strings.Contains(preBootTerm, nestedFlakeLine) || strings.Contains(preBootTerm, nestedJailLine) {
		t.Errorf("pre-boot boilerplate leaked into live panel:\n%s", preBootTerm)
	}
	if !strings.Contains(preBootTerm, "booting build jail") {
		t.Errorf("pre-boot stage missing from live panel:\n%s", preBootTerm)
	}
	if !strings.Contains(preBootTerm, nestedWarning) {
		t.Errorf("tier3 warning was filtered from live panel:\n%s", preBootTerm)
	}

	// Post-boot: real build output appears unprefixed under header; entrypoint hand-over is skipped.
	if !strings.Contains(postBootTerm, "    "+jailOutLine) || !strings.Contains(postBootTerm, "    "+jailErrLine) {
		t.Errorf("post-boot build output missing from live panel:\n%s", postBootTerm)
	}
	if strings.Contains(postBootTerm, "⚡ Executing pi") {
		t.Errorf("entrypoint hand-over noise leaked into live panel:\n%s", postBootTerm)
	}

	// Logs and disclosures remain verbatim and intact.
	_, log := sink.halves()
	if !strings.Contains(log, "build "+f.Label()+": v1.0.0") {
		t.Errorf("start disclosure missing from log:\n%s", log)
	}
	if !strings.Contains(log, "isolated:") {
		t.Errorf("seal disclosure missing from log:\n%s", log)
	}
	buildLog := mustRead(t, buildLogPath)
	for _, want := range []string{nestedFlakeLine, nestedJailLine, nestedWarning, "⚡ Executing pi", jailOutLine, jailErrLine} {
		if !strings.Contains(buildLog, want) {
			t.Errorf("build log missing %q:\n%s", want, buildLog)
		}
	}
}
