package darwinpkg

// materialize.go is the IMPURE half of darwin_packages.py — the actual nix
// invocations (the skip-list eval + the streaming buildEnv build). It was the
// last piece left in Python when the pure builders (darwinpkg.go) landed; the
// macos-user run wiring needs it, so it is ported here now.
import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/nixchildren"
	"github.com/mschulkind-oss/yolo-jail/internal/nixstderr"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/perf"
	"github.com/mschulkind-oss/yolo-jail/internal/procgroup"
	"github.com/mschulkind-oss/yolo-jail/internal/reporoot"
)

// MaterializeError nix missing or the build
// failed. The caller aborts with an actionable message rather than launching a
// half-provisioned sandbox.
type MaterializeError struct{ msg string }

func (e *MaterializeError) Error() string { return e.msg }

// Materialize realizes THE WHOLE TOOL CLOSURE for a notch with no baked image —
// the FLOOR plus the declared `packages:` (FloorProfileAttr) — and returns its
// PATH prefix + env + skip list. IMPURE (runs nix). It streams the build's
// stderr (`--print-build-logs` progress) straight to the process stderr so a
// from-source build is VISIBLE, while capturing stdout (the store out-path) and
// a 30-line stderr tail for the error message.
//
// The build is ROOTED: it writes its `--out-link` to ProfileRootLink(home), so
// the closure survives an arbitrary `nix store gc` for as long as this profile is
// the current one (N1; see gcroot.go for the lifetime argument). Unlike
// image.RegisterImageRoot this cannot be best-effort-and-swallowed — the root IS
// the build's out-link, so a failure to create it is a failed build. That is the
// right polarity for a notch with no baked image: an unrooted tool closure the
// agent then executes from is the exact failure the root exists to prevent.
//
// IT IS THE FLOOR PROFILE, NOT THE DECLARED PACKAGES ALONE, and that is the
// difference between this and MaterializeAt below. This function's only caller is
// the macos-user launch, which has no image: mise, node, git and ripgrep reach
// the agent here or nowhere (docs/reference/macos-user-provisioning.md, OQ-P1).
// MaterializeAt's caller is a CONTAINER whose image already bakes the core, so it
// takes ProfileAttr. A macos-user FORK BUILD takes the floor too, rooted elsewhere:
// MaterializeFloorAt.
//
// The skip list is unaffected by the split — `yoloUnavailablePackages` reports on
// the DECLARED packages only, because a floor entry with no build for this system
// is a fatal in the flake rather than a skip.
//
// repoRoot is the nix build cwd (the repo ROOT — parent of src). system ""
// defaults to NativeSystem(). errStderr defaults to os.Stderr (injectable for
// tests). The returned error is always a *MaterializeError on failure.
//
// log is the launch's timing collector (nil records nothing): the build's two halves are spanned
// on it as macos_user.materialize.skip_eval and macos_user.materialize.build
// (docs/reference/perf-logging.md), on every return.
//
// AN UNCHANGED FLOOR RUNS NO NIX (floorcache.go): when the inputs that decide the build hash to
// the key the last successful build recorded, and nix still roots that build's profile, the
// recorded answer is returned, spanned as macos_user.materialize.cached. Anything else builds.
func Materialize(repoRoot string, packages []any, system string, errStderr io.Writer, log *perf.Log) (*DarwinPackages, error) {
	if system == "" {
		system = NativeSystem()
	}
	return materializeHome(paths.Home(), repoRoot, packages, system, errStderr, log)
}

// MaterializeWithObserver is Materialize reporting progress to obs (nil behaves as Materialize).
func MaterializeWithObserver(repoRoot string, packages []any, system string, errStderr io.Writer, log *perf.Log, obs *MaterializeObserver) (*DarwinPackages, error) {
	if system == "" {
		system = NativeSystem()
	}
	return materializeHomeObserved(paths.Home(), repoRoot, packages, system, errStderr, log, obs)
}

// materializeBuild is the nix-running body, a package variable so a test can stand in for nix
// and still observe which out-link the build was handed.
var materializeBuild = materializeWithArgv

// DefaultSkipEvalTimeout bounds the best-effort skip-list eval. It is generous because a cold
// flake eval on a fresh machine legitimately fetches inputs for minutes; a timeout is disclosed,
// never silent (materializeWithArgv).
const DefaultSkipEvalTimeout = 10 * time.Minute

// skipEvalAfter is the skip-eval timer, a seam so a test fires the timeout by closing a channel
// rather than waiting for it.
var skipEvalAfter = time.After

// MaterializeObserver receives a build's progress. Either field may be nil. OnStatus gets
// transient one-line status (replacing the raw nix stderr passthrough), OnNotice a persistent
// disclosure line.
type MaterializeObserver struct {
	OnStatus func(string)
	OnNotice func(string)
}

// materializeHome is Materialize for an explicit home. The build is rooted at a CONTENT-KEYED
// link (ContentRootLink), not the home's one fixed leaf: several seatbelt-self workspaces with
// different `packages:` lists are live at once, and a shared leaf let one launch unroot the
// profile another session executes from (lab report 2026-12-10). The fixed ProfileRootLink is
// kept as the CURRENT pointer that describe, check and host apply read; it roots nothing the
// keyed link does not, so retargeting it is harmless. Old keyed roots are reaped by age
// (ReapContentRoots).
func materializeHome(home, repoRoot string, packages []any, system string, errStderr io.Writer, log *perf.Log) (*DarwinPackages, error) {
	return materializeHomeObserved(home, repoRoot, packages, system, errStderr, log, nil)
}

func materializeHomeObserved(home, repoRoot string, packages []any, system string, errStderr io.Writer, log *perf.Log, obs *MaterializeObserver) (*DarwinPackages, error) {
	inputs, keyed := "", false
	if repoRoot != "" {
		inputs, keyed = floorKey(repoRoot, packages, system, BuildFloorProfileArgv(system, ""))
	}
	link := ContentRootLink(home, inputs, packages, system)
	argv := materializeArgv(system, link)
	key := ""
	if keyed {
		// The recorded key hashes the real argv, so a record never answers for another link.
		key, keyed = floorKey(repoRoot, packages, system, argv)
	}
	if keyed {
		sp := log.Span("macos_user.materialize.cached")
		pkgs, ok := cachedFloor(link, key)
		sp.End()
		if ok {
			touchFloor(link)
			holdRoot(link)
			pointCurrent(home, pkgs.ProfilePath)
			ReapContentRoots(home, link, time.Now(), ContentRootMaxAge)
			return pkgs, nil
		}
	}
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		return nil, &MaterializeError{msg: fmt.Sprintf("could not create the GC-root directory: %v", err)}
	}
	pkgs, err := materializeBuild(repoRoot, packages, system, argv, errStderr, log, obs)
	if err != nil {
		return pkgs, err
	}
	// A nil skip list is an eval that failed (ParseSkippedNames answers [] with an empty list):
	// recording it would freeze a best-effort miss into every later launch's answer.
	if keyed && pkgs.Skipped != nil {
		recordFloor(link, key, pkgs)
	}
	holdRoot(link)
	pointCurrent(home, pkgs.ProfilePath)
	ReapContentRoots(home, link, time.Now(), ContentRootMaxAge)
	return pkgs, nil
}

// MaterializeAt is Materialize with the GC-root out-link named by the CALLER, and it exists
// because gcroot.go's lifetime argument is true of a non-container NOTCH and false of a
// JAIL host.
//
// ProfileRootLink's leaf is FIXED, which is right when at most one profile is current per
// home: a changed `packages:` retargets the one link and the old closure becomes
// collectable, which is what you want. A machine running jails is the other case — several
// workspaces with different `packages:` lists are legitimately live at once, exactly as
// several images are — so a fixed leaf would let jail B's launch unroot the closure jail A
// is still executing from. C4's caller therefore passes a CONTENT-KEYED link, the way
// image.ImageRootsDir keys per image.
//
// outLink "" keeps `--no-link`: the UNROOTED build, which is what a caller with nothing to
// protect should ask for, stated rather than defaulted (see BuildProfileArgv).
func MaterializeAt(repoRoot string, packages []any, system, outLink string, errStderr io.Writer) (*DarwinPackages, error) {
	if system == "" {
		system = NativeSystem()
	}
	return materializeWithArgv(repoRoot, packages, system,
		BuildProfileArgv(system, outLink), errStderr, nil, nil)
}

// MaterializeFloorAt is Materialize — the floor PLUS the declared `packages:` — with its GC-root
// out-link named by the caller, for a build that runs on the floor but is not the launch whose
// closure ProfileRootLink roots.
//
// Its caller is a macos-user FORK BUILD (docs/reference/forked-programs-as-packs.md FP-D24), whose
// package list is the sealed build's own (the user scope's alone) rather than a launch's merged
// one. Rooted at the home's fixed link, a build would retarget the link a RUNNING macos-user
// session's closure hangs from, which a `nix store gc` could then collect under it, and
// `describe`, `check` and `yolo host apply`, which read that link as the closure a launch uses,
// would report the build's instead. So the build roots its toolchain at a link of its own,
// removed with its staging tree.
//
// outLink "" is REFUSED rather than turned into `--no-link`: the floor is what the build
// executes from, and an unrooted closure under a running build is the N1 defect.
func MaterializeFloorAt(repoRoot string, packages []any, system, outLink string, errStderr io.Writer) (*DarwinPackages, error) {
	return MaterializeFloorAtWithObserver(repoRoot, packages, system, outLink, errStderr, nil)
}

// MaterializeFloorAtWithObserver is MaterializeFloorAt reporting progress to obs (nil behaves
// as MaterializeFloorAt).
func MaterializeFloorAtWithObserver(repoRoot string, packages []any, system, outLink string, errStderr io.Writer, obs *MaterializeObserver) (*DarwinPackages, error) {
	if outLink == "" {
		return nil, &MaterializeError{msg: "no GC-root link for the floor build: the closure a build " +
			"runs from must be rooted while it runs"}
	}
	if system == "" {
		system = NativeSystem()
	}
	return materializeWithArgv(repoRoot, packages, system,
		BuildFloorProfileArgv(system, outLink), errStderr, nil, obs)
}

// materializeWithArgv is the shared impure body: refuse an empty repoRoot, read the skip
// list, run the given build argv while streaming its stderr, and derive the profile paths.
// The argv is a parameter so the ROOTING decision belongs to the caller that has the
// lifetime argument for it — see Materialize and MaterializeAt.
func materializeWithArgv(repoRoot string, packages []any, system string, argv []string, errStderr io.Writer, log *perf.Log, obs *MaterializeObserver) (*DarwinPackages, error) {
	// AN EMPTY repoRoot IS REFUSED, not defaulted. Every nix invocation here sets
	// cmd.Dir = repoRoot, and an empty Dir does not mean "no directory" — it means
	// INHERIT THE CALLER'S, so nix would resolve `.#` against whatever the user
	// happened to be standing in. Measured 2026-09-03 on the macos-user arm: the
	// launch reported `path "<workspace>" is not part of a flake`, naming the
	// user's project and never the repo root that was actually missing; had that
	// workspace been a flake, nix would have evaluated it instead. run.Run gates
	// this with an actionable message before we get here — this is the floor that
	// makes the gate's absence unrepresentable rather than merely unlikely, since
	// the failure mode is silent-wrong-input and not a crash.
	if repoRoot == "" {
		return nil, &MaterializeError{msg: "no yolo-jail repo root: native `packages:` are built " +
			"from the yolo-jail flake, and nix would otherwise evaluate whatever flake is in the " +
			"current directory. Build a matched development bundle with `just build-dev-bundle` and invoke its printed launcher path, " +
			"or install the launcher and flake bundle together with `just install`"}
	}
	if errStderr == nil {
		errStderr = os.Stderr
	}
	baseEnv, err := BuildEnv(os.Environ(), packages)
	if err != nil {
		return nil, &MaterializeError{msg: fmt.Sprintf("could not build nix env: %v", err)}
	}

	evalSpan := log.Span("macos_user.materialize.skip_eval")
	if obs != nil && obs.OnStatus != nil {
		obs.OnStatus("checking package availability")
	}
	skipped, timedOut := skippedNames(repoRoot, baseEnv, system)
	evalSpan.End()
	if timedOut {
		// skipped stays nil, so the floor record is withheld; the lost list is disclosed here.
		note := fmt.Sprintf("the package availability check timed out after %s, so packages with no %s build "+
			"will not be skipped and a build may fail on them; re-run to retry the check, or remove "+
			"any package with no %s build from `packages:`", DefaultSkipEvalTimeout, system, system)
		if obs != nil && obs.OnNotice != nil {
			obs.OnNotice(note)
		} else {
			fmt.Fprintln(errStderr, note)
		}
	}

	// Stream stderr live while capturing stdout (the store out-path) and a
	// bounded stderr tail for the error message.
	argv = reporoot.FlakeArgv(repoRoot, argv)
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = repoRoot
	cmd.Env = baseEnv
	var stdout strings.Builder
	cmd.Stdout = &stdout

	buildSpan := log.Span("macos_user.materialize.build")
	tailLines, exitCode, err := streamStderrTail(cmd, errStderr, 30, obs)
	buildSpan.End()
	if err != nil {
		// FileNotFoundError → "nix command not found on PATH"; other start
		// failures → "nix build failed to run: …" (matches the Python split).
		if errors.Is(err, exec.ErrNotFound) {
			return nil, &MaterializeError{msg: "nix command not found on PATH"}
		}
		return nil, &MaterializeError{msg: fmt.Sprintf("nix build failed to run: %v", err)}
	}

	if exitCode != 0 {
		msg := strings.TrimSpace(strings.Join(tailLines, "\n"))
		if msg == "" {
			msg = "nix build of darwin packages failed"
		}
		return nil, &MaterializeError{msg: msg}
	}

	pkgs := ProfilePathsFromStdout(stdout.String(), skipped, nil)
	if pkgs == nil {
		return nil, &MaterializeError{msg: "nix build produced no store path"}
	}
	return pkgs, nil
}

// materializeArgv is the exact argv Materialize runs: the profile build ROOTED at this
// content-keyed link. Extracted as a pure function purely so the rooting is TESTABLE —
// a mutation replacing the out-link with "" (the unrooted `--no-link` build, i.e. the N1
// defect restored) survived every test while this was an inline expression, because
// Materialize itself cannot be unit-tested without running nix.
//
// That is the whole value here: the argv is the contract, and one line of indirection makes
// the contract assertable instead of merely written down.
func materializeArgv(system, link string) []string {
	return BuildFloorProfileArgv(system, link)
}

// ProfilePathsFromStdout is the PURE tail of materialize: pick the last
// non-blank line of `--print-out-paths` stdout (the profile) and derive the
// PATH prefix + env, attaching the skip list and the profile store path itself.
// Returns nil when stdout has no store path (the DarwinPackagesError("no store
// path") branch). checkPkgConfig is forwarded to ProfilePaths (nil → real
// filesystem).
func ProfilePathsFromStdout(stdout string, skipped []string, checkPkgConfig func(string) bool) *DarwinPackages {
	var outLines []string
	for _, ln := range strings.Split(stdout, "\n") {
		if strings.TrimSpace(ln) != "" {
			outLines = append(outLines, ln)
		}
	}
	if len(outLines) == 0 {
		return nil
	}
	profile := strings.TrimSpace(outLines[len(outLines)-1])
	pathPrefix, extra := ProfilePaths(profile, checkPkgConfig)
	return &DarwinPackages{
		PathPrefix:  pathPrefix,
		Env:         extra,
		Skipped:     skipped,
		ProfilePath: profile,
	}
}

// skippedNames is the best-effort read of the no-build-for-this-system skip list
// (a nix eval bounded by DefaultSkipEvalTimeout). Non-fatal on any failure; timedOut is true only
// when the bound fired, so the caller can disclose the lost list (a fast failure or a signal stop
// is not a timeout).
func skippedNames(repoRoot string, env []string, system string) (names []string, timedOut bool) {
	argv := reporoot.FlakeArgv(repoRoot, UnavailableEvalArgv(system))
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = repoRoot
	cmd.Env = env
	procgroup.LeadGroup(cmd)
	var stdout strings.Builder
	cmd.Stdout = &stdout
	// Tracked while it runs, so a signal that ends the launch stops this eval too
	// (internal/nixchildren). A stop also keeps the build after it from starting.
	release, err := nixchildren.Start(cmd)
	if err != nil {
		return nil, false
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-skipEvalAfter(DefaultSkipEvalTimeout):
		procgroup.KillTree(cmd)
		<-done
		release()
		return nil, true
	case err := <-done:
		release()
		if err != nil {
			return nil, false
		}
	}
	return ParseSkippedNames(stdout.String()), false
}

// streamStderrTail starts cmd, streams each non-blank line of its stderr live to
// errStderr (so a from-source build stays VISIBLE), and returns the last `max`
// of them plus the child's exit code. It reads through nixstderr.Read, so a line
// of any length is read past rather than ending the read and leaving the Wait
// below waiting on a child blocked on its full pipe
// (TestStreamStderrTailReadsPastALongLine). The stderr pipe is drained SYNCHRONOUSLY before
// cmd.Wait() — the idiom os/exec documents for StderrPipe — so the tail is
// always complete and there is no concurrent access to the buffer. (The prior
// code called cmd.Wait() while a pump goroutine was still draining, which could
// truncate the tail and raced on the buffer after a 5s join timeout.)
//
// cmd.Stdout must already be set by the caller; err is non-nil only when the
// process could not be started (exec.ErrNotFound / other start failure, or
// nixchildren.ErrStopped once a signal is ending the launch). A non-zero exit is
// reported via the returned code, not err.
func streamStderrTail(cmd *exec.Cmd, errStderr io.Writer, max int, obs *MaterializeObserver) (tail []string, exitCode int, err error) {
	stderrPipe, perr := cmd.StderrPipe()
	if perr != nil {
		return nil, 0, perr
	}
	// Tracked while it runs, so a signal that ends the launch stops this build rather than
	// leaving it running with no parent (internal/nixchildren).
	release, serr := nixchildren.Start(cmd)
	if serr != nil {
		return nil, 0, serr
	}
	defer release()
	tail = nixstderr.Read(stderrPipe, max, func(clean string) {
		if obs != nil && obs.OnStatus != nil {
			// Summarized status replaces the raw passthrough; the raw tail is still kept for errors.
			if sum := nixstderr.Summarize(clean); sum != "" {
				obs.OnStatus(sum)
			}
			return
		}
		fmt.Fprintln(errStderr, clean)
	})
	waitErr := cmd.Wait()
	code := 0
	if cmd.ProcessState != nil {
		code = cmd.ProcessState.ExitCode()
	} else if waitErr != nil {
		code = 1
	}
	return tail, code, nil
}
