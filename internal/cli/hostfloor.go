package cli

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"github.com/mschulkind-oss/yolo-jail/internal/orderedpar"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/agentenv"
	"github.com/mschulkind-oss/yolo-jail/internal/capture"
	"github.com/mschulkind-oss/yolo-jail/internal/capturerecords"
	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/darwinpkg"
	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/hostfloor"
	"github.com/mschulkind-oss/yolo-jail/internal/hostpath"
	"github.com/mschulkind-oss/yolo-jail/internal/macosuser"
	"github.com/mschulkind-oss/yolo-jail/internal/notty"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/pidlock"
	"github.com/mschulkind-oss/yolo-jail/internal/progress"
	"github.com/mschulkind-oss/yolo-jail/internal/reporoot"
	"github.com/mschulkind-oss/yolo-jail/internal/richtext"
)

// hostfloor.go wires the HOST AGENT FLOOR (internal/hostfloor,
// docs/reference/host-agent-environment.md) into the host verbs: which programs are in it (the
// user-scope selection's `program` contributions), every policy input it reads (`host_floor`,
// `agent_updates`, the capture store and the capture act), and the one question a launch asks of
// it — which binary runs for a bare name.

// floorPrograms is the floor's candidate set for a selection: one Program per bin across the
// packs' install contributions, the first declaration winning, as a jail's launchers do.
func floorPrograms(packs []*packload.Pack) []hostfloor.Program {
	in := make([]hostfloor.PackPrograms, 0, len(packs))
	for _, p := range packs {
		installs, _ := p.HonoredInstalls()
		in = append(in, hostfloor.PackPrograms{Pack: p.Name, Installs: installs})
	}
	return hostfloor.Programs(in)
}

func init() { hostfloor.DeselectionDefault = deselectionFloor }

// deselectionFloor is the reconcile-only floor at dir and the programs the COMPLETE user-scope
// selection keeps: the seam yolo prune, automatic store GC and quiet launch housekeeping share
// (hostfloor.DeselectionDefault). It resolves packs through UserScopeSelectedPackResolution and
// declines, with an error and no programs, whenever a pack did not resolve (a malformed `packs`
// entry, an unreadable pack, a vanished local source): an incomplete selection must never read as
// "nothing is declared" (automatic-store-gc.md P1).
func deselectionFloor(dir string) (*hostfloor.Floor, []hostfloor.Program, error) {
	sel, problems, err := config.UserScopeSelectedPackResolution()
	if err != nil {
		return nil, nil, fmt.Errorf("yolo could not read your pack selection, so no deselected host floor entry is removed: %w", err)
	}
	if len(problems) > 0 {
		return nil, nil, fmt.Errorf("%d selected pack entr(y/ies) did not load, so no deselected host floor entry is removed: %s; fix them with `yolo pack ls`", len(problems), problems[0])
	}
	if !sel.Complete() {
		return nil, nil, errors.New("a selected pack did not resolve, so no deselected host floor entry is removed; fix it with `yolo pack ls`")
	}
	progs := floorPrograms(sel.Packs())
	return newHostFloorAt(dir, io.Discard, progs), progs, nil
}

// hostFloorCapturePlatform is the capture identity of the host floor; production uses this host's
// native identity, while a test can make a synthetic Linux floor internally consistent.
var hostFloorCapturePlatform = capture.Platform

// newHostFloor is the machine's floor, with every input read from where it lives: the prefix
// under the state dir, this host's platform, the user-scope `host_floor` and `agent_updates`, the
// capture store and the capture act. out receives its progress lines, which are a launch's
// stderr: an agent's stdout is routinely parsed, so nothing here may write to it.
//
// A var so a test can hand a launch a floor whose Node comes from a local server and whose
// captures are a fixture; nothing but a test reassigns it.
var newHostFloor = func(out io.Writer, progs []hostfloor.Program) *hostfloor.Floor {
	return newHostFloorAt(paths.HostFloorDir(), out, progs)
}

// hostCopies is THIS PROCESS's copy-fallback sink for every host floor it builds: a launch
// materializes many programs, and their copy reports are one summary line (Main flushes it, and
// hostExec flushes it before it execs the target, which skips Main's defers).
var hostCopies = &capture.CopySink{}

// newHostFloorAt builds the floor at dir without installing anything: the struct every caller
// reads it through. newHostFloor is this at the machine's prefix; the deselection seam below
// (deselectionFloor) is this at the prefix a caller names, and it never reaches the install-timing
// seam.
func newHostFloorAt(dir string, out io.Writer, progs []hostfloor.Program) *hostfloor.Floor {
	store := &capture.Store{Dir: paths.CapturesDir()}
	floorWire, updatesWire := config.HostFloorWire(), config.AgentUpdatesWire()
	pins := floorForkPins(progs)
	f := &hostfloor.Floor{
		Dir:    dir,
		GOOS:   runtime.GOOS,
		GOARCH: runtime.GOARCH,
		// The identity ResolveCapture and floorForkBuild name, so the materialize checks the same.
		CapturePlatform: hostFloorCapturePlatform(),
		Copies:          hostCopies,
		// The records that selection reads, a host capture's +host one included (capturerecords.FloorRead),
		// so a materialize honors the platform a record names
		// when the same bytes were admitted for another platform first.
		CaptureRecords: capturerecords.FloorRead,
		NodeFloor:      hostfloor.HighestNodeFloor(progs),
		Include:        func(pack string) bool { return entrypoint.PackPolicyAllows(floorWire, pack) },
		// The user's provisioner order (PS-D12, PS-D2): a program it gives to a manager other than
		// nix on the launch PATH has no floor entry; one it gives to nix builds a flake.lock-pinned
		// closure into its floor entry, GC-rooted inside the host prefix. The PATH is resolved only
		// when an order names one.
		Outranked:       hostfloor.Outranker(hostProvisionerOrder, lazyLaunchLookup()),
		NixRecipe:       hostfloor.NixRecipeFor(hostProvisionerOrder, lazyLaunchLookup()),
		BuildNixClosure: buildHostFloorNixClosure(out),
		UpdatesAllowed: func(pack string) bool {
			return entrypoint.PackPolicyAllows(updatesWire, pack)
		},
		AllowPatchFailures: func(p hostfloor.Program) bool { return allowPatchFailures(floorForkBuild(p, "").Fork) },
		// The floor's steps, timed into the running host act's record (hostactperf.go).
		Span: floorSpan,
		// Either origin (resolveFloorCapture): a capture jail's, or this host's own capture (HP-D18),
		// which no jail ever selects.
		ResolveCapture: func(bin string) (*capture.Entry, error) {
			entry, _, err := resolveFloorCapture(store, bin, hostFloorCapturePlatform())
			return entry, err
		},
		// A fork's build boots a jail, so a machine whose runtime is not installed cannot make one —
		// and a fork with no build in the store then has no floor entry here, rather than an install
		// bound to fail. The build act itself finds the runtime on PATH, so this asks the same
		// question it will: the AMBIENT PATH, never `host_path`, since the build boots a jail and a
		// jail launch finds its runtime on the PATH it was started with (host-agent-environment.md,
		// one resolver: exempt by name). An installer's capture asks CaptureActUnavailable instead.
		CaptureUnavailable: func() string {
			rt := captureRuntime()
			for _, native := range paths.NativeRuntimes {
				if rt == native {
					// No program to find on PATH: macos-user is an account, and it boots no container
					// for a build to run in.
					return "the runtime selected here, " + rt + ", boots no container to run a capture jail in"
				}
			}
			if _, err := exec.LookPath(rt); err != nil {
				return "no container runtime (" + rt + ") is on PATH to run `yolo capture` with"
			}
			return ""
		},
		// A FORK's program (docs/reference/forked-programs-as-packs.md FP-D4): the fork lock's pin, read
		// once for this floor, or made by its install (FP-D18, below); the store's build at that pin,
		// by the hit check a jail launch makes;
		// and the build act a jail launch runs on a miss — the sealed capture jail, waiting, bounded,
		// for a build of the same key another launch is running (FP-D1). Never `yolo capture
		// <forked bin>`, which is the explicit REBUILD and refuses on contention.
		ForkPin: func(p hostfloor.Program) (string, string) {
			pin, ok := pins[p.Bin()]
			if !ok {
				return "", "no fork in this selection builds it"
			}
			return pin.Commit, pin.Reason
		},
		// THE LAUNCH'S PIN (FP-D18): a fork the lock does not pin for its declared source is pinned
		// by the install that needs it — `yolo host -- <bin>` or `yolo host apply --assert` — through
		// the one pinner a jail launch uses (run.PinLaunchForks), never by a status.
		ForkPinnable: func(p hostfloor.Program) bool { return pins[p.Bin()].Pinnable },
		PinFork: func(p hostfloor.Program, say func(string)) (string, string) {
			f := floorForkBuild(p, "").Fork
			pin := run.PinLaunchForks([]packload.Fork{f}, func() (func(string), func()) {
				say("fetching " + f.Source + " to pin fork " + f.Key())
				return say, func() {}
			})[0]
			if pin.Pinned {
				say(pin.PinnedLine())
			}
			if pin.Warning != "" {
				say("Warning: " + pin.Warning)
			}
			return pin.Commit, pin.Reason
		},
		// The store's build at that pin and the build act (ResolveBuild, Build) are wired below, by
		// the floor's platform (wireFloorBuild).
		// A PATCHED FORK's program (docs/reference/patched-forks.md §9, PF-D14): no pin, so the floor reads
		// the GOOD BUILD where a plain fork's reads the pin — offline, from this machine's check record
		// and capture store — and its install runs the fork's ADVANCE first, the one a fresh jail launch
		// runs (patchedadvance.go), waiting for it as that launch does (PF-D25).
		Patched: floorPatchedState,
		ResolvePatched: func(ctx context.Context, p hostfloor.Program, installed *hostfloor.Record, allowAdvance bool) hostfloor.PatchedState {
			return floorResolvePatched(ctx, p, out, floorServingCopy(installed), allowAdvance)
		},
		Advance: func(ctx context.Context, p hostfloor.Program, installed *hostfloor.Record) hostfloor.PatchedState {
			result := floorAdvance(ctx, floorForkBuild(p, "").Fork, out, floorServingCopy(installed), actInterruptOf(ctx))
			return floorAdvanceState(p, result)
		},
		Home:   paths.Home(),
		Out:    out,
		Prefix: "yolo host: ",
	}
	wireFloorCapture(f, out)
	wireFloorBuild(f, store, out)
	wireFloorOrdinaryCapture(f, store, out)
	// A PACK-TREE program (hostfloorpacktree.go): its key from its pack staged as a launch stages it,
	// the store's hit under it, and the build act every launch runs — from the user's checkout in
	// place of the pack's tree when a DEV OVERRIDE names it (docs/design/pack-buildable-programs.md §5).
	f.PackTree = floorPackTrees(store, out)
	return f
}

// wireFloorBuild gives f its fork builds — the hit check, the build act, and why the act cannot run —
// by the FLOOR'S platform (f.GOOS, read at each call, the one its dispositions are decided for), as
// wireFloorCapture gives it its captures, since the two platforms build differently:
//
//   - LINUX: the build act a jail launch runs on a miss, in the sealed capture jail of the runtime a
//     launch resolves. Its blocker is that runtime's absence (CaptureUnavailable), asked of the
//     ambient PATH.
//   - A MAC: the macos-user fork-build act (forked-programs-as-packs.md FP-D24), named for this one
//     build whatever `runtime` is configured: a container build here is a Linux build, which no floor
//     on a Mac runs. Its blockers are the act's own refusals, asked first (macBuildBlocked).
//
// Either way the build is filed under this host's platform (floorForkBuild), which is the one its act
// makes: a container jail's on Linux, and on a Mac darwin, as the yolo account runs it there.
func wireFloorBuild(f *hostfloor.Floor, store *capture.Store, out io.Writer) {
	f.ResolveBuild = func(p hostfloor.Program, commit string) (*capture.Entry, error) {
		b := floorForkBuild(p, commit)
		entry, _, err := resolveForkBuild(store, b.Fork.Bin, b.Platform, b.Fork.Source, commit, b.recipe())
		return entry, err
	}
	f.Build = func(p hostfloor.Program, commit string) (*capture.Entry, error) {
		mode := buildMode{lock: pidlock.Mode{Wait: true, Bound: forkBuildWaitBound}, jailStdout: hostJailStdout(),
			keepJailOutput: true}
		if f.GOOS == "darwin" {
			mode.runtime = "macos-user"
		}
		return buildFork(floorForkBuild(p, commit), mode, out, out, false)
	}
	f.BuildActUnavailable = func(bin, does string) string {
		if f.GOOS == "darwin" {
			return macBuildBlocked(hostFloorMacProbes(), does)
		}
		if f.CaptureUnavailable != nil {
			if why := f.CaptureUnavailable(); why != "" {
				return why + hostfloor.RuntimeStep(does)
			}
		}
		return ""
	}
}

// wireFloorCapture gives f its installer capture — the act, why it cannot run, and how it runs — by
// the FLOOR'S platform (f.GOOS, read at each call, the one its dispositions are decided for), since
// the two platforms capture differently:
//
//   - LINUX: the same `yolo capture <bin>` a human runs and a jail launch's auto-capture calls, with
//     its report on the launch's stderr too, in a capture jail when a runtime is selected or on PATH,
//     and on a machine with neither, on this host under Landlock (HP-D18), which chooseCaptureArm
//     decides inside the act. Its blockers ask the same question the act will, of the AMBIENT PATH.
//   - A MAC: the macos-user capture act (HP-D2) — Seatbelt, a throwaway HOME, the yolo account —
//     with that runtime handed to the act for this one run (hostFloorCaptureActOn), never through the
//     environment the agent is exec'd with afterwards. A container capture here would record a Linux
//     entry, which no floor on a Mac can run. Its blockers are the act's own refusals, asked first.
func wireFloorCapture(f *hostfloor.Floor, out io.Writer) {
	f.Capture = func(bin string) error {
		var rc int
		if f.GOOS == "darwin" {
			rc = hostFloorCaptureActOn("macos-user", []string{bin}, out, out, false)
		} else {
			rc = hostFloorCaptureAct([]string{bin}, out, out, false)
		}
		if rc == captureBusyStatus {
			return fmt.Errorf("`yolo capture %s` exited %d: %w", bin, rc, hostfloor.ErrCaptureBusy)
		}
		if rc != 0 {
			return fmt.Errorf("`yolo capture %s` exited %d", bin, rc)
		}
		return nil
	}
	f.CaptureActUnavailable = func(bin, does string) string {
		if f.GOOS == "darwin" {
			return macCaptureBlocked(hostFloorMacProbes(), does)
		}
		return linuxCaptureBlocked(f.GOOS, does)
	}
	f.CaptureHow = func() string {
		switch {
		case f.GOOS == "darwin":
			return "the yolo account runs its installer once, in a throwaway home under " +
				"Seatbelt"
		case chooseCaptureArm(f.GOOS, "").host():
			return "with no container runtime here, its installer runs once on this host, confined by " +
				"Landlock to a throwaway home; jails capture their own"
		}
		return ""
	}
}

// linuxCaptureBlocked is a Linux floor's CaptureActUnavailable: "" when chooseCaptureArm finds an arm
// that can run, otherwise why not, with the step — for a runtime the user selected and has not
// installed, that runtime; for one nothing selected, that runtime or a kernel with Landlock.
func linuxCaptureBlocked(goos, does string) string {
	arm := chooseCaptureArm(goos, "")
	switch {
	case arm.blocked == "":
		return ""
	case arm.hostWhy != "":
		return arm.blocked + ", and yolo cannot confine its installer on this host instead (" + arm.hostWhy +
			") — install " + arm.missing + " (`yolo check` names how on this machine), or run a kernel with " +
			"Landlock enabled, and the next `yolo host` launch " + does
	}
	return arm.blocked + hostfloor.RuntimeStep(does)
}

// macCaptureProbes is what the floor's Mac capture predicate reads off the machine: the macos-user
// capture act's own refusals (macosuser.RunCapturePlan's order), and the setup's privilege facts.
type macCaptureProbes struct {
	Geteuid           func() int
	Which             func(name string) bool
	SandboxUserExists func() bool
	// Privilege is the first of the one-time setup's privilege facts — the staging root and the
	// run-as rule the act crosses into the yolo account through — that does not hold, or false
	// when all do (macosuser.PrivilegeUnmet). The rule asks for no password, so whether this launch
	// has a terminal is no part of it.
	Privilege func() (macosuser.Precondition, bool)
	// Mode is who the act runs as (the selected setup's run_as, actMacosUserMode). Run as you, it asks no sandbox account,
	// and its Privilege is the staging root's alone (macosuser.PrivilegeUnmetFor).
	Mode macosuser.Mode
}

// hostFloorMacProbes is the machine's answers. A var so a test can stand a Mac in on any OS.
var hostFloorMacProbes = realHostFloorMacProbes

// realHostFloorMacProbes is hostFloorMacProbes' production answer.
func realHostFloorMacProbes() macCaptureProbes {
	d := macosuser.RealDeps(nil, nil, false)
	// Who the act runs as: the selected setup's run_as, as the capture the floor runs reads it.
	mode := actMacosUserMode()
	return macCaptureProbes{
		Geteuid:           d.Geteuid,
		Which:             d.Which,
		SandboxUserExists: d.SandboxUserExists,
		Privilege: func() (macosuser.Precondition, bool) {
			return macosuser.PrivilegeUnmetFor(mode, macosuser.RealLaunchProbes())
		},
		Mode: mode,
	}
}

// macCaptureBlocked is a Mac floor's CaptureActUnavailable: why the macos-user capture act cannot
// capture here now, with its step, or "" when it can. Each refusal is one RunCapturePlan would
// make after the jail's preparation began, asked here first so the floor says it as no floor entry —
// the launch then runs the PATH copy (OQ-HE11) — rather than failing an install.
func macCaptureBlocked(p macCaptureProbes, does string) string {
	return macActBlocked(p, macActWords{act: "a capture", confines: "a capture's installer",
		runsAs: "a capture on a Mac runs its installer as"}, does)
}

// macBuildBlocked is a Mac floor's BuildActUnavailable: why the macos-user fork-build act
// (macosuser.RunForkBuildAct, FP-D24) cannot build here now, with its step, or "" when it can —
// the capture act's own refusals, since the build is that act running a build line.
func macBuildBlocked(p macCaptureProbes, does string) string {
	return macActBlocked(p, macActWords{act: "a fork's build", confines: "a fork's build",
		runsAs: "a fork's build on a Mac runs as"}, does)
}

// macActWords is how a refusal of macActBlocked names its act: the act ("a capture"), what Seatbelt
// confines in it, and the clause the yolo account's sentence runs on.
type macActWords struct{ act, confines, runsAs string }

// macActBlocked is the macos-user capture act's refusals, asked before it runs, in w's words.
func macActBlocked(p macCaptureProbes, w macActWords, does string) string {
	switch {
	case p.Geteuid() == 0:
		return "yolo is running as root, and " + w.act + " on a Mac runs as your own user and needs no " +
			"root — run `yolo host` without sudo, and it " + does
	case !p.Which("sandbox-exec"):
		return "sandbox-exec (Apple Seatbelt), which confines " + w.confines + " on a Mac, is not on PATH " +
			"— put /usr/bin back on it, and the next `yolo host` launch " + does
	case p.Mode != macosuser.ModeSelf && !p.SandboxUserExists():
		return "the yolo account " + macosuser.SandboxUser + ", which " + w.runsAs + ", does not exist " +
			"— run the one-time setup, `yolo yolo-account create`, and the next `yolo host` launch " + does
	}
	if c, unmet := p.Privilege(); unmet && p.Mode == macosuser.ModeSelf {
		return w.act + " on a Mac runs as you (its setup runs as you) and stages its binary in the staging " +
			"directory, which is not usable (" + c.Unmet("") + ") — " + clauseOf(c.Fix("")) + ", and the next " +
			"`yolo host` launch " + does
	} else if unmet {
		return w.act + " on a Mac runs as the yolo account through the one-time setup's sudo rule, which " +
			"this Mac does not have (" + c.Unmet("") + ") — " + clauseOf(c.Fix("")) + ", and the next `yolo host` " +
			"launch " + does
	}
	return ""
}

// clauseOf makes a precondition's Fix, written as its own sentence, read as a clause inside the
// floor's sentence: its first letter lowercased and its closing period dropped.
func clauseOf(s string) string {
	s = strings.TrimSuffix(strings.TrimSpace(s), ".")
	if s == "" {
		return s
	}
	return strings.ToLower(s[:1]) + s[1:]
}

// floorForkBuild is the build a floor program of a fork asks for: the fork as its pack declares it,
// read back off the base's rewritten program — the selection's rewrite (packload.forkedProgram)
// copies the fork's source, build, produces and platforms into it verbatim, and names the fork pack
// in ForkedBy — at commit, for this host's platform, which is the only one the floor runs a build of.
//
// UNDER YOLO_SKIP_PATCHES it is the fork's UPSTREAM BUILD (skippatches.go) for a patched fork the
// variable covers, so every reader of the floor's program — the pre-write check, the floor's offline
// state, its advance and the receipt it installs from — names the upstream build's own record and
// entries, and the floor installs that build. Only a foreground host act's process carries the
// variable: the detached preparation's environment never does (preparationEnvironment).
func floorForkBuild(p hostfloor.Program, commit string) forkBuild {
	return forkBuild{
		Fork:     upstreamBuildOf(floorFork(p)),
		Commit:   commit,
		Platform: hostFloorCapturePlatform(),
	}
}

// floorFork is the fork a floor program of a fork is, as its pack declares it. Patches and Follow
// too, so a patched fork reads as one to the pinner, which never pins it (packload.PinForks,
// PF-D16); and the fork pack's root, which its series is read from.
func floorFork(p hostfloor.Program) packload.Fork {
	in := p.Install
	return packload.Fork{Pack: in.ForkedBy, Base: p.Pack, Bin: in.Bin, Source: in.Source, Build: in.Build,
		Produces: in.Produces, Platforms: in.Platforms, Patches: in.Patches, Follow: in.Follow, TagPrefix: in.TagPrefix, PatchBranch: in.PatchBranch,
		Root: in.ForkRoot, PatchBranchDir: in.ForkPatchBranchDir,
		PatchBranchRepoIdentity: in.ForkPatchBranchRepoIdentity}
}

// floorPatchedPlatform is the platform a patched fork's floor build is of: this host's, as a plain
// fork's floor build is (floorForkBuild), the only one a materialize on the host takes. On Linux it is
// a capture jail's too, so the floor's lookups and a jail launch's name one build; on a Mac it is
// darwin, the platform the macos-user fork-build act makes (forkBuildPlatform, PF-D97).
func floorPatchedPlatform() string { return hostFloorCapturePlatform() }

// floorPatchedRuntime is the runtime a patched fork's floor advance builds under, read off the
// floor's platform so the two name one build: on a Mac the macos-user fork-build act
// (macosuser.RunForkBuildAct, FP-D24, PF-D97), named for this one build whatever `runtime` is
// configured — a container build here is a Linux build, which no floor on a Mac runs — as a plain
// fork's floor build is (wireFloorBuild); elsewhere "", the advance's capture jail resolving its own.
func floorPatchedRuntime() string {
	if goos, _, _ := strings.Cut(floorPatchedPlatform(), "/"); goos == "darwin" {
		return "macos-user"
	}
	return ""
}

// floorPatchedOptions is what every advance the floor opens of a patched fork starts from: the
// floor's platform and runtime, its lines on out (the launch's stderr), as a launch at the host.
func floorPatchedOptions(out io.Writer) advanceOptions {
	return advanceOptions{platform: floorPatchedPlatform(), runtime: floorPatchedRuntime(), out: out, errw: out,
		launch: true, host: true}
}

// floorNewAdvance and floorAdvancePatchedFork are the floor's advance seams (newAdvance,
// advancePatchedFork), vars so a test can read the options the floor opens an advance with.
var (
	floorNewAdvance         = newAdvance
	floorAdvancePatchedFork = advancePatchedFork
)

func floorAdvanceState(p hostfloor.Program, result advanceResult) hostfloor.PatchedState {
	state := floorPatchedState(p)
	failure := result.patchFailure
	if failure == nil {
		failure = result.delivery.PatchFailure
	}
	if result.good != nil {
		good, err := floorPatchedBuild(p, result.good, result.good.Recipe)
		state.Good = good
		if err != nil {
			state.Good = nil
			state.AuthorityError = fmt.Sprintf("%s: %v", p.Bin(), err)
		} else {
			state.AuthorityError = ""
		}
	} else if failure != nil {
		// Do not substitute a Good build from a fresh readback for the operation's selection.
		state.Good = nil
	}
	if failure != nil {
		state.PatchFailure = failure
		state.PatchFailureSaid = result.patchFailureSaid
		state.Recovery = result.delivery.Recovery
	}
	state.OperationError = result.operationError
	if reason := result.delivery.FreshFailure; reason != "" {
		appendFloorOperationError(&state, reason)
	}
	state.AdvanceBypassed = result.bypassed
	state.ContinuingSaid = result.continuingSaid
	return state
}

// floorResolvePatched consumes detached/opaque local authority before the Floor selects a copy. A
// classified current failure is returned directly; only a clean authority read may continue into a
// requested advance. Preparation never installs the selected build.
func floorResolvePatched(ctx context.Context, p hostfloor.Program, out io.Writer, installed *installedCopy,
	allowAdvance bool) (resolved hostfloor.PatchedState) {
	defer func() {
		if ctx != nil && ctx.Err() != nil {
			appendFloorOperationError(&resolved, ctx.Err().Error())
		}
	}()
	fork := floorForkBuild(p, "").Fork
	o := floorPatchedOptions(out)
	o.installed, o.act, o.operationCtx, o.readOnlyInitialization = installed, actInterruptOf(ctx), ctx, true
	a, early := floorNewAdvance(fork, o)
	if early != nil {
		state := floorPatchedState(p)
		if early.problem != "" {
			state.Reason = early.problem
		}
		return state
	}
	authority := a.deliveryPatchFailure(true)
	state := floorPatchedStateAtAdvance(p, a)
	if authority.Err != nil {
		message := authority.Err.Error()
		if authority.Diagnostic != "" && !strings.Contains(authority.Diagnostic, message) {
			message = authority.Diagnostic + "; " + message
		}
		appendFloorAuthorityError(&state, message)
	}
	authorityBlocked := authority.Err != nil
	switch authority.State {
	case "unavailable":
		message := authority.Diagnostic
		if message == "" {
			message = "the local patch-failure authority is unavailable"
		}
		appendFloorAuthorityError(&state, message)
		authorityBlocked = true
	case "stale":
		message := authority.Diagnostic
		if message == "" {
			message = "the replay authority changed during local classification"
		}
		appendFloorAuthorityError(&state, message)
		authorityBlocked = true
	case "failure":
		if authority.Failure != nil && (walkBackAsked(fork, authority.Failure) ||
			holdPassesOver(fork, a.goodBuild(), authority.Failure)) {
			state.PatchFailure = nil // the walk-back is asked for, or a hold holds: the advance decides
		} else if authority.Failure != nil {
			state.PatchFailure = authority.Failure
			state.Recovery = a.recoveryHatches()
			authorityBlocked = true
		} else {
			appendFloorAuthorityError(&state, "the local patch-failure authority has no classified failure")
			authorityBlocked = true
		}
	case "clean", "not-needed":
	default:
		appendFloorAuthorityError(&state, fmt.Sprintf("unknown local patch-failure authority state %q", authority.State))
		authorityBlocked = true
	}
	if authorityBlocked {
		if _, fresh := ctx.Value(floorFreshRequestKey{}).(floorFreshRequest); fresh {
			appendFloorOperationError(&state, "fresh preparation is blocked by current patch authority; repair the series and retry")
		}
		return state
	}
	if ctx != nil && ctx.Err() != nil {
		appendFloorOperationError(&state, ctx.Err().Error())
		return state
	}
	if !allowAdvance {
		return state
	}
	result := floorAdvance(ctx, fork, out, installed, actInterruptOf(ctx))
	return floorAdvanceState(p, result)
}

func appendFloorOperationError(state *hostfloor.PatchedState, message string) {
	message = strings.TrimSpace(message)
	if message == "" || strings.Contains(state.OperationError, message) {
		return
	}
	if state.OperationError == "" {
		state.OperationError = message
		return
	}
	state.OperationError += "; " + message
}

func appendFloorAuthorityError(state *hostfloor.PatchedState, message string) {
	message = strings.TrimSpace(message)
	if message == "" || strings.Contains(state.AuthorityError, message) {
		return
	}
	if state.AuthorityError == "" {
		state.AuthorityError = message
		return
	}
	state.AuthorityError += "; " + message
}

type floorFreshRequestKey struct{}
type floorFreshRequest struct {
	identity string
	boundary packsrc.CheckStart
}

// floorAdvance is the floor's advance of a patched fork (hostfloor.Floor.Advance): the fresh
// launch's own (advancePatchedFork) as a LAUNCH — the check throttled, a back-off honored, the wait
// interruptible while a good build serves (PF-D25) — at the host (advanceOptions.host), its lines on
// the launch's stderr, as the floor's are. installed is the floor's own copy that serves, nil for
// none (PF-D55). act is the verb's act interrupt (PF-D57), which the floor's Ensure carried in its
// context (withActInterrupt). It hands nothing: the floor installs the good build the record names
// once it returns. A var so a test can count the floor's advances.
var floorAdvance = func(ctx context.Context, f packload.Fork, out io.Writer, installed *installedCopy, act *run.ActInterrupt) advanceResult {
	o := floorPatchedOptions(out)
	o.installed, o.act, o.operationCtx = installed, act, ctx
	if request, ok := ctx.Value(floorFreshRequestKey{}).(floorFreshRequest); ok {
		o.freshCheck, o.freshIdentity, o.freshBoundary, o.ctx = true, request.identity, request.boundary, ctx
	}
	result := floorAdvancePatchedFork(f, o)
	if o.freshCheck {
		result.delivery.FreshFailure = result.freshFailure()
	}
	return result
}

// actInterruptKey is the context key the verb's act interrupt rides under through the floor's Ensure,
// whose Advance it reaches by the context alone (hostfloor.Floor.Advance).
type actInterruptKey struct{}

// withActInterrupt is ctx carrying act to the floor's Advance (PF-D57); ctx itself for a nil act.
func withActInterrupt(ctx context.Context, act *run.ActInterrupt) context.Context {
	if act == nil {
		return ctx
	}
	return context.WithValue(ctx, actInterruptKey{}, act)
}

// actInterruptOf is the act interrupt ctx carries, nil for none.
func actInterruptOf(ctx context.Context) *run.ActInterrupt {
	act, _ := ctx.Value(actInterruptKey{}).(*run.ActInterrupt)
	return act
}

// floorServingCopy is the floor's installed copy the floor hands its advance as serving
// (hostfloor.Floor.Advance), as the advance reads it: the upstream commit and recipe it is a build
// of, and its label. nil for none.
func floorServingCopy(rec *hostfloor.Record) *installedCopy {
	if rec == nil {
		return nil
	}
	return &installedCopy{commit: rec.Revision, recipe: rec.Recipe, label: rec.Version}
}

// floorPatchedState is the floor's offline read of a patched fork's program (hostfloor.Floor.Patched):
// the recipe its series asks for now, and the good build that serves it — the check record's, or,
// with no record, the one the capture store holds for this recipe (recoverGoodBuild, which writes
// nothing) — with its store entry by the exact lookup. File reads only: no git, no network.
func floorPatchedState(p hostfloor.Program) hostfloor.PatchedState {
	return floorPatchedStateRecord(p, nil, false, nil)
}

func floorPatchedStateAtAdvance(p hostfloor.Program, a *advance) hostfloor.PatchedState {
	return floorPatchedStateRecord(p, a.rec, true, a.legacyGood)
}

func floorPatchedStateRecord(p hostfloor.Program, recorded *packsrc.CheckRecord, fixed bool,
	legacyReceipt *packsrc.GoodBuild) hostfloor.PatchedState {
	f := floorForkBuild(p, "").Fork
	series, err := f.ReadSeries()
	if err != nil {
		return hostfloor.PatchedState{Reason: fmt.Sprintf("%v — correct it, and the next `yolo host -- %s` builds it",
			err, f.Bin), Rebase: f.RebaseRecipe()}
	}
	recipe := forkBuild{Fork: f, Series: series}.recipe()
	ps := hostfloor.PatchedState{Recipe: recipe, Rebase: f.RebaseRecipe()}
	platform := floorPatchedPlatform()
	store := &capture.Store{Dir: paths.CapturesDir()}
	var g *packsrc.GoodBuild
	var patchFailure *packsrc.PatchFailure
	lookup := recipe // the recipe the store entry's receipt names, for the exact lookup below
	in, _, _, _ := f.CheckWant(series).Inputs()
	if fixed {
		g = nil
		patchFailure = nil
		if recorded != nil {
			patchFailure = recorded.CurrentPatchFailure(in, series.Digest)
			g = recorded.Good
			if receipt := floorLegacyReceiptRecipe(f, series, recipe, g, legacyReceipt); receipt != "" {
				lookup = receipt
			}
		}
	} else if rec, err := (&packsrc.Store{Dir: paths.PacksDir()}).LoadCheckRecord(f.Key()); err == nil {
		g = rec.Good
		if g != nil && series.LegacyDigest != "" && series.LegacyDigest != series.Digest &&
			g.Series == series.LegacyDigest && g.Recipe == run.PatchedRecipe(f, series.LegacyDigest) {
			legacy := *g
			rec.RekeySeries(series.LegacyDigest, legacy.Recipe, series.Digest, recipe)
			g = rec.Good
			if receipt := floorLegacyReceiptRecipe(f, series, recipe, g, &legacy); receipt != "" {
				lookup = receipt
			}
		}
		patchFailure = rec.CurrentPatchFailure(in, series.Digest)
	}
	if !fixed && g == nil {
		g = recoverGoodBuild(store, f.Key(), platform, recipe, series.Len())
		if g == nil && series.LegacyDigest != "" && series.LegacyDigest != series.Digest {
			legacy := run.PatchedRecipe(f, series.LegacyDigest)
			if g = recoverGoodBuild(store, f.Key(), platform, legacy, series.Len()); g != nil {
				g.Series, g.Recipe, lookup = series.Digest, recipe, legacy
			}
		}
	}
	// With the walk-back asked for, the advance decides (walkBackAsked); under a hold, a failure at
	// another version than the good build's has no bearing (holdPassesOver).
	if !walkBackAsked(f, patchFailure) && !holdPassesOver(f, g, patchFailure) {
		ps.PatchFailure = patchFailure
	}
	switch {
	case g == nil:
		ps.Reason = f.Label() + " has no build on this machine yet"
		return ps
	case g.Recipe != recipe:
		// THE USER'S EDIT (PF-D23): nothing serves until the edited series or recipe builds.
		ps.Reason = f.Label() + "'s patch series or build recipe changed since its good build " +
			run.GoodBuildLabel(g) + " — reverting the edit brings that build back"
		return ps
	}
	ps.Good, err = floorPatchedBuild(p, g, lookup)
	if err != nil {
		ps.Good = nil
		ps.AuthorityError = fmt.Sprintf("%s: %v", p.Bin(), err)
		return ps
	}
	if g.Entry == "" {
		if e, _, err := resolvePatchedBuild(store, f.Key(), f.Bin, platform, patchedBuildSource(f.Source), g.Commit,
			lookup); err == nil {
			ps.Good.Entry = e
		}
	}
	return ps
}

// floorLegacyReceiptRecipe returns the original receipt recipe only when read-only initialization
// re-keyed the exact Good identity in memory from this series' legacy digest to its current digest.
// The legacy copy is private advance evidence; this conversion never accepts a recipe discovered by
// scanning or writes a migration.
func floorLegacyReceiptRecipe(f packload.Fork, series *packsrc.Series, recipe string,
	current, legacy *packsrc.GoodBuild) string {
	if current == nil || legacy == nil || series == nil || series.LegacyDigest == "" ||
		series.LegacyDigest == series.Digest || current.Series != series.Digest || current.Recipe != recipe ||
		legacy.Series != series.LegacyDigest || legacy.Recipe != run.PatchedRecipe(f, series.LegacyDigest) {
		return ""
	}
	original := *current
	original.Series, original.Recipe = legacy.Series, legacy.Recipe
	if !reflect.DeepEqual(original, *legacy) {
		return ""
	}
	return legacy.Recipe
}

func floorPatchedBuild(p hostfloor.Program, g *packsrc.GoodBuild, receiptRecipe string) (*hostfloor.PatchedBuild, error) {
	if g == nil {
		return nil, nil
	}
	patched := &hostfloor.PatchedBuild{Commit: g.Commit, Recipe: g.Recipe,
		Label: run.WithGood(run.GoodBuildLabel(g), g)}
	if g.Entry == "" {
		return patched, nil
	}
	store := &capture.Store{Dir: paths.CapturesDir()}
	entry, err := store.Resolve(g.Entry)
	if err != nil {
		if errors.Is(err, capture.ErrNotCaptured) {
			// The selected content may have been pruned after the floor installed it. Keep the
			// Good identity so an intact compatible floor copy can still serve; do not substitute
			// a different entry found by scanning the store.
			return patched, nil
		}
		return nil, fmt.Errorf("selected Good entry %s is not complete: %w", g.Entry, err)
	}
	fork := floorForkBuild(p, "").Fork
	records, err := capturerecords.Read(entry.Root)
	if err != nil {
		return nil, fmt.Errorf("read selected Good entry %s build records: %w", g.Entry, err)
	}
	for _, receipt := range records {
		if receipt.Fork == fork.Key() && receipt.Bin == p.Bin() && receipt.Platform == floorPatchedPlatform() &&
			receipt.Source == patchedBuildSource(fork.Source) && receipt.Revision == g.Commit && receipt.Recipe == receiptRecipe {
			_ = store.RecordVerifiedUse(context.Background(), entry.Key)
			patched.Entry = entry
			return patched, nil
		}
	}
	return nil, fmt.Errorf("selected Good entry %s has no build record matching fork %s, bin %s, platform %s, source %s, revision %s and recipe %s",
		g.Entry, fork.Key(), p.Bin(), floorPatchedPlatform(), patchedBuildSource(fork.Source), g.Commit, receiptRecipe)
}

// floorForkPins reads the fork lock once for every source-built program among progs, keyed by bin,
// through the reader every caller that must not fetch uses (packload.LoadForkPins), so the host and
// a jail ask for one commit and a lock that cannot be read pins nothing for either. A pin the
// floor's install makes goes through the jail launch's own pinner (PinFork, run.PinLaunchForks).
func floorForkPins(progs []hostfloor.Program) map[string]packload.ForkPin {
	var forks []packload.Fork
	for _, p := range progs {
		if p.Install.IsForkBuild() { // a pack-tree program has no fork pin
			forks = append(forks, floorForkBuild(p, "").Fork)
		}
	}
	pins := packload.LoadForkPins(forks, forkLockPath())
	out := make(map[string]packload.ForkPin, len(pins))
	for _, pin := range pins {
		out[pin.Fork.Bin] = pin
	}
	return out
}

// hostFloorCaptureAct is the capture act the production floor runs on Linux: `yolo capture <bin>`
// itself, its capture jail's own stdout on this process's stderr (hostJailStdout). A var only so a
// test can stand in for the jail it boots and still drive the floor's own Capture wiring; nothing
// but a test reassigns it.
var hostFloorCaptureAct = func(args []string, out, errw io.Writer, color bool) int {
	return captureHostWith(args, out, errw, color, captureAct{jailStdout: hostJailStdout(), jailStderr: hostJailStdout(), sessionStderr: hostJailStdout()})
}

// hostFloorCaptureActOn is the capture act under a runtime its caller names for this act alone
// (captureAct.runtime): the Mac floor's, on macos-user (HP-D2), its jail's stdout on this process's
// stderr as hostFloorCaptureAct's is. A var for hostFloorCaptureAct's reason.
var hostFloorCaptureActOn = func(rt string, args []string, out, errw io.Writer, color bool) int {
	return captureHostWith(args, out, errw, color, captureAct{runtime: rt, jailStdout: hostJailStdout(), jailStderr: hostJailStdout(), sessionStderr: hostJailStdout()})
}

// hostJailStdout is where a jail a host verb boots writes its OWN stdout (captureAct.jailStdout):
// the host floor's capture jail and build jail, and the host's advances' build jails. It is this
// process's stderr, where that jail's stderr already goes: the verb serves a `yolo host` launch that
// execs an agent whose stdout is routinely parsed (newHostFloor), and the run pipeline would
// otherwise relay the jail's stdout to the process's own, ahead of the agent's output. The raw
// stream, never the launch's teed errw: the jail's output is not yolo's own lines, and the host
// launch log takes only those (startHostLaunchTrace). It goes THROUGH progress.Guard: the readiness
// phase's live line is on the same terminal, and a jail's lines written straight to it landed on
// the spinner's row ("Checking the programs packs declare… (6m00s)<the jail's line>").
func hostJailStdout() io.Writer { return progress.Guard(os.Stderr) }

// captureRuntime is the backend a `yolo capture` would boot its jail with: that of the setup a
// launch selects from YOLO_SETUP and the user config (selectedSetupBackend).
func captureRuntime() string {
	return selectedSetupBackend(config.UserScopeConfigOrEmpty())
}

// hostFloorBinDir is the floor's bin/, the directory a host launch appends last to its child's
// PATH (HE-D16).
func hostFloorBinDir() string { return (&hostfloor.Floor{Dir: paths.HostFloorDir()}).BinDir() }

// floorDeliveredBins is every program of packs the floor answers for on this machine — the
// programs those packs DELIVER (host-agent-environment.md's launch PATH terms) — with its status,
// keyed by bin. A dependency probe answers these from the floor rather than from any PATH
// (host-agent-environment.md, one resolver). That includes a program with no floor entry here
// that is still the floor's to hold: `yolo host` refuses it rather than look it up on a PATH
// (host-agent-environment.md HNR-D2), so a PATH copy says nothing about it. Only a program outside
// the floor (Floor.OutsideTheFloor, HNR-D4) is left to the PATH probe. It reads the prefix and nothing else, and it is empty in a jail,
// whose own launchers answer for its programs.
func floorDeliveredBins(packs []*packload.Pack) map[string]hostfloor.Status {
	out := map[string]hostfloor.Status{}
	if config.InJail() {
		return out
	}
	progs := floorPrograms(packs)
	if len(progs) == 0 {
		return out
	}
	floor := newHostFloor(io.Discard, progs)
	for i, st := range floorStatuses(floor, progs) {
		if p := progs[i]; st.Disposition != hostfloor.NoEntry || !floor.OutsideTheFloor(p) {
			out[p.Bin()] = st
		}
	}
	return out
}

// floorStatusProbes bounds how many programs' Status reads run at once.
const floorStatusProbes = 4

// floorStatuses is floor.Status of every program, read side by side and returned in progs' order
// so what is printed from them does not depend on which read finished first. Status reads the
// prefix and nothing else, so the reads are independent.
func floorStatuses(floor *hostfloor.Floor, progs []hostfloor.Program) []hostfloor.Status {
	sp := hostActSpan("floor.status")
	defer sp.End()
	return orderedpar.Map(floorStatusProbes, progs, floor.Status)
}

// floorDepClause is what a dependency line says about a program the floor answers for.
func floorDepClause(st hostfloor.Status) string {
	if st.Disposition == hostfloor.Provisioned {
		return "yolo's copy " + st.Record.Version + " at " + homeTilde(st.Launcher)
	}
	if st.Newer {
		// No install of this yolo's replaces a newer yolo's record (Ensure refuses), so the
		// clause is that refusal, whose next step is `yolo update`.
		return "yolo will not install it: " + richtext.Escape(st.Reason)
	}
	if st.Disposition == hostfloor.NoEntry {
		// HNR-D2: no PATH copy stands in for it, so every `yolo host` launch refuses until the
		// floor can hold it or `host_floor` leaves its pack out.
		return "yolo cannot install it here (" + richtext.Escape(st.Reason) + "), so `yolo host` " +
			"refuses to launch; to run your own copy, leave pack " + st.Program.Pack + " out with " +
			"`" + config.HostFloorLeaveOutCommand(st.Program.Pack) + "`"
	}
	// Every launch's readiness act installs it at every host-management mode (HNR-D1); the apply
	// only under "own" (hostApplyStep).
	if config.HostManagementMode() == config.HostManagementOwn {
		return "yolo installs it (`yolo host apply --assert`, or the next `yolo host` launch)"
	}
	return "yolo installs it (the next `yolo host` launch)"
}

// floorDepMark is the mark a dependency line gives a program the floor answers for: a pass,
// except for a newer yolo's record, which nothing here installs, and a program the floor cannot
// hold here, which `yolo host` refuses (floorDepClause says why of each).
func floorDepMark(st hostfloor.Status) string {
	if st.Disposition == hostfloor.NoEntry {
		return "[red]✗[/red]"
	}
	if st.Newer {
		return "[yellow]![/yellow]"
	}
	return "[green]✓[/green]"
}

// applyHostFloor is `yolo host apply`'s floor stage: every program the selected packs declare,
// by disposition, and — under --assert — the same provisioning a launch does (Ensure: install what
// is missing, reinstall what moved, the throttled refresh), then the removal of every entry no
// selected pack delivers any more (§4, "Deselection"). The dry run says what an --assert would do
// and changes nothing.
//
// complete is whether this run resolved every configured pack: a pack that did not resolve would
// otherwise look deselected, and its agent would be deleted over a network blip, so removal waits
// for a run that can see the whole selection.
//
// Never reached from the launch gate's apply (hostApplySurvey.floorStage): a launch's readiness
// act installs what the selected packs declare (HNR-D1), and removes nothing.
func applyHostFloor(pr richtext.Printer, out io.Writer, packs []*packload.Pack, write, complete bool,
	survey *hostApplySurvey) int {
	if config.InJail() {
		return 0
	}
	progs := floorPrograms(packs)
	floor := newHostFloor(out, progs)
	floor.Prefix = "    "
	floor.PatchBypassCommand = "yolo host apply --assert"
	if survey != nil && survey.advanceDeferred != "" {
		// THE ACT BUILDS NONE (PF-D12, PF-D56): the floor installs a good build already admitted, and a
		// patched fork with none says which act builds it.
		floor.Advance, floor.NoAdvance = nil, survey.advanceDeferred
	}
	// THE JIT CHECK PHASE OF A WRITE (HF-D10): one concurrent version check over every program the
	// selection declares, so the write loop's Ensure calls consume its verdicts instead of polling.
	if write {
		floor.CheckPhase(context.Background(), progs)
	}
	rc := 0
	// note records a row for the machine document (hostApplyDoc.HostFloor), which only the dry
	// run emits, so the dry run's rows are the ones it carries.
	note := func(row hostApplyDocFloorEntry) {
		if survey != nil && !write {
			survey.floor = append(survey.floor, row)
		}
	}
	// The dry run reads every status up front, side by side; a write run reads each one just
	// before its Ensure, which may change what a later program's status sees.
	var probed []hostfloor.Status
	if !write {
		probed = floorStatuses(floor, progs)
	}
	for i, p := range progs {
		var st hostfloor.Status
		if write {
			st = floor.Status(p)
		} else {
			st = probed[i]
		}
		row := hostApplyDocFloorEntry{Bin: p.Bin(), Pack: p.Pack, Disposition: string(st.Disposition),
			Action: "none", Reason: st.Reason, Launcher: st.Launcher}
		switch {
		case st.Disposition == hostfloor.NoEntry && floor.NoAdvance != "" && strings.Contains(st.Reason, floor.NoAdvance):
			// A patched fork this act builds none of (PF-D56): not the floor's NoEntry, which a launch
			// refuses (HNR-D2), since a `yolo host` launch of it builds it.
			pr.Printf("  [cyan]%-20s[/cyan] %s: not installed yet — %s", "host_floor", p.Bin(), st.Reason)
			note(row)
			continue
		case st.Disposition == hostfloor.NoEntry && floor.OutsideTheFloor(p):
			// Not the floor's to hold (HNR-D4): the launch looks it up on its PATH.
			pr.Printf("  [cyan]%-20s[/cyan] %s: yolo has no copy — %s; `yolo host -- %s` runs the one on "+
				"your PATH", "host_floor", p.Bin(), st.Reason, p.Bin())
			note(row)
			continue
		case st.Disposition == hostfloor.NoEntry:
			// HNR-D2: no PATH copy stands in for it, and every launch's readiness act stops on it.
			pr.Printf("  [cyan]%-20s[/cyan] %s: yolo has no copy — %s; `yolo host` refuses to launch until "+
				"yolo can install it. To run your own copy instead, run: %s", "host_floor", p.Bin(),
				st.Reason, config.HostFloorLeaveOutCommand(p.Pack))
			note(row)
			continue
		case !write && st.Newer:
			// A newer yolo's record, which the --assert refuses to install over (Ensure): said
			// as that, with the refusal's own next step, never as an install.
			pr.Printf("  [cyan]%-20s[/cyan] %s: will not install it: %s", "host_floor", p.Bin(),
				richtext.Escape(st.Reason))
			row.Action = "would refuse"
			note(row)
			survey.noteFloorRefused(p.Bin()) // the verdict names it (hostApplyOutcome)
			continue
		case !write && st.Disposition == hostfloor.Provisioned && st.Pending == "":
			detail(pr, "  [cyan]%-20s[/cyan] %s %s  [dim]%s[/dim]", "host_floor", p.Bin(),
				st.Record.Version, homeTilde(st.Launcher))
			row.Version = st.Record.Version
			note(row)
			continue
		case !write:
			why := st.Reason
			if st.Pending != "" {
				why = st.Pending
			}
			pr.Printf("  [cyan]%-20s[/cyan] %s: would install (%s)  [dim]%s[/dim]", "host_floor",
				p.Bin(), why, homeTilde(st.Launcher))
			row.Action, row.Reason = "would install", why
			if st.Record != nil {
				row.Version = st.Record.Version
			}
			note(row)
			continue
		}
		ensureSp := hostActSpan("floor.ensure")
		after, outcome, err := floor.Ensure(withActInterrupt(context.Background(), survey.actInterrupt()), p)
		if errors.Is(err, hostfloor.ErrNewerRecord) {
			// Refused, not failed, in the dry run's words: a newer yolo's record, which Ensure
			// does not install over. The run still does not complete, so it exits 1.
			pr.Printf("  [red]%-20s %s: will not install it: %s[/red]", "host_floor", p.Bin(),
				richtext.Escape(err.Error()))
			ensureSp.End()
			survey.noteFloorRefused(p.Bin()) // the verdict names it (hostApplyOutcome)
			rc = 1
			continue
		}
		ensureSp.End()
		if err != nil {
			pr.Printf("  [red]%-20s %s: could not install it: %v[/red]", "host_floor", p.Bin(), err)
			survey.noteFloorFailed(p.Bin()) // the verdict names it (hostApplyOutcome)
			rc = 1
			continue
		}
		line := fmt.Sprintf("  [cyan]%-20s[/cyan] %s %s, %s  [dim]%s[/dim]", "host_floor", p.Bin(),
			after.Record.Version, outcome, homeTilde(after.Launcher))
		if outcome == hostfloor.Current {
			detail(pr, "%s", line)
		} else {
			pr.Printf("%s", line)
		}
		if fork := floorFork(p); skipsPatches(fork) {
			// YOLO_SKIP_PATCHES: the disclosure line, whatever the outcome.
			sayUpstreamBuild(pr.W, pr.Color, "  ", "running", fork, nil)
		}
	}
	if !complete {
		return rc
	}
	reconcileSp := hostActSpan("floor.reconcile")
	removed := floor.Reconcile(progs, write)
	reconcileSp.End()
	for _, r := range removed {
		verb := "would remove"
		if write {
			verb = "removed"
		}
		pr.Printf("  [cyan]%-20s[/cyan] %s: %s (%s)", "host_floor", r.Bin, verb, r.Why)
		note(hostApplyDocFloorEntry{Bin: r.Bin, Disposition: "deselected", Action: verb, Reason: r.Why})
	}
	// Older program versions are retained (internal/hostfloor/reconcile.go), as patched-extension
	// generations are (noteRetainedHostTreeVersions), and the line names their one cleanup.
	if n := len(floor.RetainedVersions()); write && n > 0 {
		pr.Printf("[dim]kept %d older version(s) of programs yolo installed on the host: a running host session may still read "+
			"these bytes; automatic lease-gated reclaim removes superseded versions no host session holds a lease on, and `yolo prune --apply` can reclaim more of them, never one a host session holds a lease on[/dim]", n)
	}
	return rc
}

// floorProgram finds bin among progs.
func floorProgram(progs []hostfloor.Program, bin string) (hostfloor.Program, bool) {
	for _, p := range progs {
		if p.Bin() == bin {
			return p, true
		}
	}
	return hostfloor.Program{}, false
}

// hostTargetOrigin is where the binary a host launch execs came from — the fact the launch's
// "starting" line names, so a slow startup is visibly the agent's and not yolo's.
type hostTargetOrigin int

const (
	// originFloor: yolo's floor copy of a program a selected pack delivers (HP-DIR4).
	originFloor hostTargetOrigin = iota
	// originPath: looked up on this launch's PATH — a program no selected pack delivers, or one
	// the user's own config keeps out of the floor (`host_floor`, `provisioners`: HNR-D4).
	originPath
	// originGiven: the target was given as a path and is exec'd as given.
	originGiven
)

// hostTarget is what a host launch execs.
type hostTarget struct {
	Path   string
	Origin hostTargetOrigin
	// Part is which part of the child's launch PATH an originPath target was found on — the PATH
	// yolo was started with, a `host_path` folder, or the stand-in for a launch started with none —
	// so the starting line names the real source rather than calling every hit "your PATH".
	Part hostpath.Part
}

// resolveHostLaunchTarget decides which binary `yolo host -- <cmd0>` runs, by the three exec rules
// of host-agent-environment.md, which copy runs (HP-DIR4, OQ-HE10):
//
//   - a BARE NAME of a program a selected pack delivers runs the FLOOR's copy, by path, whatever
//     the caller's PATH holds — installed first when missing (a launch installs what it needs,
//     HP-D3, with progress lines: a launch has no quiet mode);
//   - a target GIVEN AS A PATH is exec'd as given;
//   - anything else is looked up on the child's PATH, as the user's shell would find it — and so
//     is a selected pack's program that is not the floor's to hold (Floor.OutsideTheFloor: the
//     user's `host_floor` leaves its pack out, the `provisioners` order gives it to a manager, or
//     its vendor publishes no build here), with one line saying so (HNR-D4);
//   - a selected pack's program the floor cannot hold on THIS MACHINE is refused, naming the
//     floor's reason: a PATH copy is never its substitute (host-agent-environment.md HNR-D2, which
//     reversed OQ-HE11 (a)).
//
// That lookup is the launch PATH's (lp, host-agent-environment.md, the launch PATH: the PATH yolo was started
// with, then `host_path`'s folders not already on it) through its one lookup (HE-D5), as the
// child searches it (hostChildLaunch) — the child's PATH less the floor's bin/, which it ends with
// (HE-D16). Every name in bin/ is a floor entry, and one a selected pack delivers never reaches the
// lookup (it runs by path), so a hit there could only be a DESELECTED ENTRY: one a deselected pack
// — or one `host_floor` now leaves out — left behind until the next `yolo host apply --assert`
// removes it (§4, "Deselection"). yolo host runs its floor copy of what a selected pack delivers
// and of nothing else (HP-DIR4), so a deselected entry is never run, in either case, and a launch
// that finds nothing else says what it is and what removes it.
//
// A bare name the lookup misses prints the MISS LINE (HE-D17) in place of the lookup's own
// error: the whole PATH searched, `host_path`'s part marked, and the `host_path` fix.
//
// The second return is the exit code of a launch this refuses (127: the program is not
// available), 0 otherwise. In a jail there is no floor: the jail's own launchers are on PATH.
func resolveHostLaunchTarget(packs []*packload.Pack, cmd0 string, lp *hostpath.Launch, errw io.Writer,
	act *run.ActInterrupt, ready hostReadiness) (hostTarget, int) {
	floorBin := hostFloorBinDir()
	child := hostChildLaunch(lp)
	// ranked is set when the user's provisioner order gives cmd0 to a manager (PS-D12): the lookup
	// is then for that manager's copy, and a miss is its install not run yet rather than a program
	// missing from the PATH.
	var ranked *orderedCopy
	onPath := func() (hostTarget, int) {
		target, err := child.LookPathSkipping(cmd0, floorBin)
		if err != nil && ranked != nil {
			fmt.Fprintf(errw, "yolo host: %s\n", ranked.missLine(cmd0))
			return hostTarget{}, 127
		}
		if err != nil {
			line := ""
			if !strings.ContainsRune(cmd0, os.PathSeparator) {
				miss := declarersOf(packs)[cmd0].miss(cmd0, true)
				miss.Skipping = []string{floorBin}
				line = child.MissLine(miss)
			}
			if line == "" {
				line = err.Error()
			}
			fmt.Fprintf(errw, "yolo host: %s\n", line)
			if !config.InJail() && !strings.ContainsRune(cmd0, os.PathSeparator) {
				if _, lerr := os.Lstat(filepath.Join(floorBin, cmd0)); lerr == nil {
					floor := &hostfloor.Floor{Dir: filepath.Dir(floorBin)}
					fmt.Fprintf(errw, "yolo host: yolo still has a copy of %s that it no longer "+
						"keeps (no selected pack delivers it here); yolo host does not run it: %s\n", cmd0,
						floor.StaleCopyStep(config.HostManagementMode() == config.HostManagementOwn, cmd0))
				}
			}
			return hostTarget{}, 127
		}
		if strings.ContainsRune(cmd0, os.PathSeparator) {
			return hostTarget{Path: target, Origin: originGiven}, 0
		}
		return hostTarget{Path: target, Origin: originPath, Part: child.PartOf(filepath.Dir(target))}, 0
	}
	if config.InJail() || strings.ContainsRune(cmd0, os.PathSeparator) || !selectedPackInstalls(packs, cmd0) {
		return onPath()
	}
	progs := floorPrograms(packs)
	prog, ok := floorProgram(progs, cmd0)
	if !ok {
		return onPath()
	}
	floor := ready.launchFloor(errw, progs)
	sp := hostActSpan("resolve_target.floor")
	st, _, err := floor.Ensure(withActInterrupt(context.Background(), act), prog)
	sp.End()
	var patchFailure *packsrc.PatchFailure
	if errors.As(err, &patchFailure) {
		return hostTarget{}, 1
	}
	if err == nil || (errors.Is(err, hostfloor.ErrNoEntry) && floor.OutsideTheFloor(prog)) {
		// The agent starts: so do the MCP servers its config names (HC-D28). A no-entry agent the
		// floor answers for is refused below (HNR-D2), so nothing is installed for it.
		sp := hostActSpan("resolve_target.mcp_programs")
		ensureMCPPrograms(packs, progs, floor, cmd0, errw, act, ready)
		sp.End()
	}
	if errors.Is(err, hostfloor.ErrNoEntry) && st.Reason != "" {
		if via, remedy := hostOutranking()(prog); via != "" && st.Reason == hostfloor.OutrankedReason(via, cmd0) {
			// The user's order gives cmd0 to a manager: run that manager's copy, which the PATH
			// lookup finds — or, right after the order is written, does not yet.
			ranked = &orderedCopy{via: via, remedy: remedy}
			fmt.Fprintf(errw, "yolo host: %s; looking for it on your PATH\n", st.Reason)
			return onPath()
		}
	}
	switch {
	case errors.Is(err, hostfloor.ErrNoEntry) && floor.OutsideTheFloor(prog):
		// NOT THE FLOOR'S TO HOLD (HNR-D4): the user left the pack out (`host_floor`), or its vendor
		// publishes no build here, so the launch's PATH — and one line saying the copy is not yolo's.
		fmt.Fprintf(errw, "yolo host: yolo has no copy of %s %s (%s); looking for it on your PATH\n",
			cmd0, noCopyWhere(floor.GOOS, prog), st.Reason)
		// The same lookup as any other name's, the floor's own bin/ skipped: an entry left there
		// from before `host_floor` left the pack out is a deselected entry, not what "no copy" may
		// run.
		return onPath()
	case errors.Is(err, hostfloor.ErrNoEntry):
		// HNR-D2: a program a selected pack declares runs from the floor or not at all. The floor's
		// reason carries its own fix; the line adds the two ways out that are always there.
		fmt.Fprintf(errw, "yolo host: yolo has no copy of %s %s (%s). yolo host runs a program a selected "+
			"pack declares only from the copy yolo installs, never a copy on your PATH. Fix what yolo's install needs "+
			"(`yolo host apply` shows every program), or, to run your own copy of pack %s's program, run: `%s`\n",
			cmd0, noCopyWhere(floor.GOOS, prog), st.Reason, prog.Pack, config.HostFloorLeaveOutCommand(prog.Pack))
		return hostTarget{}, 127
	case errors.Is(err, hostfloor.ErrNewerRecord):
		// Refused, not failed: the floor holds a newer yolo's copy, and the refusal names the
		// update that runs it.
		fmt.Fprintf(errw, "yolo host: yolo will not install %s over a copy a newer yolo installed: %v\n",
			cmd0, err)
		return hostTarget{}, 127
	case err != nil:
		fmt.Fprintf(errw, "yolo host: could not install %s: %v\n", cmd0, err)
		return hostTarget{}, 127
	}
	if fork := floorFork(prog); skipsPatches(fork) && st.Record != nil {
		// YOLO_SKIP_PATCHES: the disclosure line of the upstream build the floor runs.
		sayUpstreamBuild(errw, false, "yolo host: ", "running", fork, nil)
	} else if prog.Install.IsPatchedFork() && st.Record != nil {
		// A PATCHED FORK'S LINE (docs/reference/patched-forks.md §7, PF-D11, PF-D53), the one a jail
		// launch's fork block prints, of the build the FLOOR runs: the series, that build, and the held
		// suffix while something holds the newest upstream back — or, when the floor runs another build
		// than the good build, both. A disclosure, so on every launch (OQ-RO3).
		line, _ := run.PatchedForkLine(floorForkBuild(prog, "").Fork, run.FloorCopy{Commit: st.Record.Revision,
			Recipe: st.Record.Recipe, Label: st.Record.Version}, "the next `yolo host -- "+cmd0+"`")
		fmt.Fprintf(errw, "yolo host: %s\n", line)
	}
	return hostTarget{Path: st.Launcher, Origin: originFloor}, 0
}

// orderedCopy is the copy of a program the user's provisioner order gives to a manager rather than
// to yolo's floor (docs/reference/provisioner-sets.md PS-D12): the manager, and its command for the
// program.
type orderedCopy struct{ via, remedy string }

// missLine is the stop for a launch whose ordered copy is not on the PATH: the usual state right
// after the user writes the order, the floor's own copy (if any) still in place. It names the
// manager's install, the command `yolo check-deps` prints for it, and the way back to yolo's copy
// — never the `host_path` fix or the deselected-entry removal, since the program is neither
// uninstallable here nor deselected.
func (o *orderedCopy) missLine(bin string) string {
	install := "install it with " + o.via
	if o.remedy != "" {
		install = "install it with `" + o.remedy + "`"
	}
	return fmt.Sprintf("%s's copy of %s is not installed yet: %s, then run `yolo host -- %s` again; "+
		"or put \"pack\" ahead of %s in the user config's `provisioners` to run yolo's own copy",
		o.via, bin, install, bin, o.via)
}

// ensureMCPPrograms is decision HC-D28 (docs/reference/host-agent-environment.md): a `yolo host --
// <agent>` launch also makes sure yolo's floor holds every program a selected pack's MCP server
// runs (the `mcp` contribution's `bin`), since the agent starts that server whenever it starts
// and the host has no lazy launcher to install it on first use, as a jail does. Only a server the
// host's table carries counts (hostMCPPacks: a fetched pack's is not written there), and never
// cmd0, which the caller has just ensured. Nothing here refuses the launch: a program the floor
// cannot hold, or an install that fails, is one line naming what then happens and the next step,
// and the agent starts without that server rather than not at all — a missing MCP server is no
// reason to refuse an agent (docs/reference/mcp-configuration.md MP-D3).
func ensureMCPPrograms(packs []*packload.Pack, progs []hostfloor.Program, floor *hostfloor.Floor,
	cmd0 string, errw io.Writer, act *run.ActInterrupt, ready hostReadiness) {
	composed, _ := hostMCPPacks(packs)
	seen := map[string]bool{cmd0: true}
	for _, held := range packload.HeldMCPServers(composed) {
		bin, server := held.Server.Bin, held.Server.Name
		if bin == "" || seen[bin] {
			continue
		}
		seen[bin] = true
		if ready.done(bin) {
			// The launch's readiness act already installed it, or already reported why not.
			continue
		}
		prog, ok := floorProgram(progs, bin)
		if !ok {
			fmt.Fprintf(errw, "yolo host: MCP server %s runs %s, which no selected pack installs; it "+
				"starts only if %s is on the agent's PATH — select the pack that ships it in `packs`\n",
				server, bin, bin)
			continue
		}
		st, _, err := floor.Ensure(withActInterrupt(context.Background(), act), prog)
		switch {
		case errors.Is(err, hostfloor.ErrNoEntry):
			fmt.Fprintf(errw, "yolo host: yolo has no copy of %s %s (%s), which MCP server %s runs; "+
				"the server looks for it on the agent's PATH\n", bin, noCopyWhere(floor.GOOS, prog),
				st.Reason, server)
		case err != nil:
			fmt.Fprintf(errw, "yolo host: could not install %s, which MCP server %s runs "+
				"(%v). The agent starts without that server, and the next `yolo host` launch "+
				"tries the install again.\n", bin, server, err)
		}
	}
}

// noCopyWhere names the machine the no-copy line is about. goos is the floor's own platform
// (Floor.GOOS), the one its disposition was decided for. The reason after it says why this machine
// holds no copy and, where something ends that, what does: none is only a matter of time.
func noCopyWhere(goos string, _ hostfloor.Program) string {
	if goos == "darwin" {
		return "on this Mac"
	}
	return "on this machine"
}

// hostStartingLine is the one line `yolo host` prints just before it hands over to the command:
// what it starts and where that binary came from. It exists so a slow agent startup is visibly
// the agent's and not yolo's — and it names the copy, so running the floor's rather than your own
// (HP-DIR4) is never a surprise. A launch has no quiet mode (OQ-RO3), so it is unconditional.
func hostStartingLine(cmd0 string, t hostTarget) string {
	var where string
	switch t.Origin {
	case originFloor:
		where = "yolo's copy"
	case originGiven:
		where = "as given"
	case originPath:
		switch t.Part {
		case hostpath.PartHostPath:
			where = "from host_path"
		case hostpath.PartStandIn:
			where = "from " + hostpath.StandInPhrase
		default:
			where = "from your PATH"
		}
	}
	return fmt.Sprintf("yolo host: starting %s (%s, %s)", cmd0, where, homeTilde(t.Path))
}

// homeTilde writes a path under the home as ~/…, for a line a person reads.
func homeTilde(p string) string {
	home := paths.Home()
	if home != "" && home != "/" && strings.HasPrefix(p, home+string(os.PathSeparator)) {
		return "~" + strings.TrimPrefix(p, home)
	}
	return p
}

// hostChildPath is the PATH a host launch hands its child (OQ-HE10, ruled (c), and HE-D16): the
// launch PATH — the caller's own PATH, then each `host_path` folder not already on it (HE-D3) —
// then the first-use launcher dir (hostlazy.go, OQ-JHL1), then the floor's bin/, duplicates removed
// with the first kept. The launchers come before the floor's bin/ so an unprovisioned or stale
// selected command is reached through its launcher, which installs or updates it on first use. The caller's PATH comes first
// because the commands a host agent runs see the user's own environment, mise included (OQ-HP7);
// `host_path`'s folders follow it, so they fill in for a launcher that lacks them and never shadow
// what the caller's PATH finds; the floor's bin/ comes last because it holds agent names only, so
// it supplies one only where nothing of the user's has it.
//
// A caller that passed NO PATH (`env -i`) gets the system baseline (hostfloor.BaselinePath) in
// its place, ahead of `host_path`'s folders and the floor's bin/ (hostChildLaunch, HP-D12).
// Handing that child the floor's bin/ alone would leave every command the agent runs by name —
// git, sh — unfound, where before the floor a child with no PATH at least had libc's default
// search path (/bin:/usr/bin).
func hostChildPath(lp *hostpath.Launch, floorBin string) string {
	var out []string
	seen := map[string]bool{}
	for _, d := range append(hostChildLaunch(lp).Entries(), paths.HostLazyBinDir(), floorBin) {
		if d == "" || seen[d] {
			continue
		}
		seen[d] = true
		out = append(out, d)
	}
	return strings.Join(out, string(os.PathListSeparator))
}

// hostRefreshProgram is the program whose PRE-LAUNCH REFRESH (packdecl.Refresh, a coined term) a
// `yolo host -- <cmd0>` runs before its exec, and the selection's floor programs it was found among:
// the selected packs' declaration of cmd0's base name, the first one winning as the floor's and the
// jail launcher generator's do, when that declaration has a refresh. Whichever copy the launch
// execs, so a target given as a path or found on the launch PATH is refreshed too
// (docs/reference/host-agent-environment.md HP-D19). Never in a jail, whose own launcher on PATH runs
// the refresh (internal/entrypoint's prelaunchrefresh.go) and whose state this would not be.
func hostRefreshProgram(packs []*packload.Pack, cmd0 string) (hostfloor.Program, []hostfloor.Program, bool) {
	if config.InJail() {
		return hostfloor.Program{}, nil, false
	}
	progs := floorPrograms(packs)
	prog, ok := floorProgram(progs, filepath.Base(cmd0))
	if !ok || prog.Install.Refresh == nil {
		return hostfloor.Program{}, nil, false
	}
	return prog, progs, true
}

// hostPrelaunchRefresh runs prog's pre-launch refresh against target, the binary the launch is about
// to exec, through the machine's floor (Floor.PrelaunchRefresh: its stamp, its lock and the
// `agent_updates` policy), in the environment refreshEnviron builds, its lines and its output on
// errw. It returns 0 to go on: a refresh that ran, was not due, found its lock held, was
// interrupted with Ctrl-C (PD-NF4), or failed or timed out while its npm registry could not be
// reached (could not check, PD-NF3), or one YOLO_USE_INSTALLED runs past. A refresh that failed or
// timed out with its registry answering REFUSES (PD-NF1): the floor has printed the refusal block
// and this returns 1. A SIGTERM or SIGHUP that stopped the refresh returns the status to end the
// launch with, as the jail's launcher ends.
func hostPrelaunchRefresh(launch *hostComposition, prog hostfloor.Program, progs []hostfloor.Program,
	ready hostReadiness, target, childPath string, errw io.Writer) int {
	return hostPrelaunchRefreshMode(launch, prog, progs, ready, target, childPath, errw, false)
}

func hostPrelaunchRefreshFresh(launch *hostComposition, prog hostfloor.Program, progs []hostfloor.Program,
	ready hostReadiness, target, childPath string, errw io.Writer) int {
	return hostPrelaunchRefreshMode(launch, prog, progs, ready, target, childPath, errw, true)
}

func hostPrelaunchRefreshMode(launch *hostComposition, prog hostfloor.Program, progs []hostfloor.Program,
	ready hostReadiness, target, childPath string, errw io.Writer, fresh bool) int {
	floor := ready.launchFloor(errw, progs)
	var res hostfloor.RefreshResult
	if fresh {
		res = floor.PrelaunchRefreshManual(prog, target, launch.refreshEnviron(childPath))
	} else {
		res = floor.PrelaunchRefresh(prog, target, launch.refreshEnviron(childPath))
	}
	if !fresh {
		// A FAILED REFRESH STOPS THE LAUNCH (PD-NF1): the block names the repair and the hatch.
		if rc := refreshRefusalExit(res, prog.Bin(), errw); rc != 0 {
			return rc
		}
		if res.Outcome != hostfloor.RefreshStopped {
			return 0
		}
	} else {
		switch res.Outcome {
		case hostfloor.RefreshNone, hostfloor.RefreshRan:
			return 0
		case hostfloor.RefreshInterrupted:
			fmt.Fprintf(errw, "yolo host --update: the declared pre-launch refresh of %s was interrupted by Ctrl-C; it did not finish, so the command was not started\n", prog.Bin())
			return 130
		case hostfloor.RefreshStopped:
			fmt.Fprintf(errw, "yolo host --update: the declared pre-launch refresh of %s was stopped by %s; the command was not started\n", prog.Bin(), res.Signal)
			return 128 + int(res.Signal)
		default:
			fmt.Fprintf(errw, "yolo host --update: the declared pre-launch refresh of %s did not finish successfully (outcome %d, status %d); fix the named refresh problem, then retry\n", prog.Bin(), res.Outcome, res.Status)
			return 1
		}
	}
	name := res.Signal.String()
	switch res.Signal {
	case syscall.SIGTERM:
		name = "SIGTERM"
	case syscall.SIGHUP:
		name = "SIGHUP"
	}
	fmt.Fprintf(errw, "yolo host: %s: the pre-launch refresh was stopped by %s, so the launch ends here "+
		"without starting %s; run it again to start %s\n", prog.Bin(), name, prog.Bin(), prog.Bin())
	return 128 + int(res.Signal)
}

// refreshEnviron is the environment a launch's pre-launch refresh runs in: the one this process
// inherited, with the part of the program's own composition that EVERY process of the launch
// receives applied over it, then the child's PATH. That part is each entry whose winner is the
// credential gate's shared composition's too (packload.CredentialScope.SharedEnv): the ungated pack
// env, such as pi's PI_TELEMETRY=0, the env_sources values no provider claims, such as a proxy, a
// CA bundle or a registry, and the env_sources removals. It is what a jail's refresh holds. The
// jail's shared file reaches every process there, the launcher's refresh included; an entry whose
// winner for the agent differs from the shared one (its provider's claimed credentials, its
// profile-gated pack env, its env derive's shape vars and their tombstones) is in the agent's own
// file instead (internal/cli/run's agentEnvFileContent, by the same comparison), which the launcher
// sources after the refresh, because the refresh needs no credential and should run holding none
// (internal/entrypoint's agentenv.go). So a credential the composition scopes to the program
// reaches the program alone, and the refresh holds no value of yolo's the program does not: what the
// program's environment keeps out (a service-only doorway pointer, a wire table under a composed
// name) is not in its vars to begin with. The PATH is the child's before the blocked tools join it:
// the jail runs its refresh with the blockers bypassed (YOLO_BYPASS_SHIMS=1), as it does every
// installer.
func (c *hostComposition) refreshEnviron(childPath string) []string {
	shared := c.scope.SharedEnv()
	var everyProcess []agentenv.Var
	for _, v := range c.vars {
		if s, ok := shared.Lookup(v.Key); ok && s.Unset == v.Unset && s.Value == v.Value {
			everyProcess = append(everyProcess, v)
		}
	}
	env := agentenv.Apply(os.Environ(), everyProcess)
	out := make([]string, 0, len(env)+1)
	for _, kv := range env {
		if !strings.HasPrefix(kv, "PATH=") {
			out = append(out, kv)
		}
	}
	return append(out, "PATH="+childPath)
}

// childEnviron is environ() with the child's PATH overlaid LAST — after every pack env, profile
// and removal, so none of them can replace it (host-agent-environment.md, which copy runs). In a jail there is
// no floor, and the environment is left as it is.
func (c *hostComposition) childEnviron(childPath string) []string {
	env := c.environ()
	if config.InJail() {
		return env
	}
	out := make([]string, 0, len(env)+2)
	for _, kv := range env {
		if !strings.HasPrefix(kv, "PATH=") {
			out = append(out, kv)
		}
	}
	out = append(out, "PATH="+childPath)
	// THE START TOKEN (hoststarttoken.go): the child inherits this host start's token, so a launch
	// nested under it knows it is nested. A token this start could not mint is not forwarded.
	token, _ := hostStartToken(os.Environ())
	return withHostStartToken(out, token)
}

// hostFloorNixMaterialize is darwinpkg.MaterializeAt, a package var so CLI tests can inject a
// nix builder without a real nix daemon (PS-D2).
var hostFloorNixMaterialize = darwinpkg.MaterializeAt

// resolveHostFloorBundle is reporoot.Resolve, a package var so CLI tests can supply a bundle root.
var resolveHostFloorBundle = func() (reporoot.Resolution, bool) {
	return reporoot.Resolve(os.Getenv)
}

// buildHostFloorNixClosure builds a flake.lock-pinned nix closure for packages into outLink
// inside the host prefix (PS-D2).
func buildHostFloorNixClosure(out io.Writer) func(context.Context, []string, string) (string, error) {
	return func(_ context.Context, packages []string, outLink string) (string, error) {
		repoRes, ok := resolveHostFloorBundle()
		if !ok {
			return "", fmt.Errorf("no yolo-jail bundle was found for this yolo. %s", reporoot.ReinstallSteps)
		}
		pkgAny := make([]any, len(packages))
		for i, pkg := range packages {
			pkgAny[i] = pkg
		}
		res, err := hostFloorNixMaterialize(repoRes.Root, pkgAny, "", outLink, out)
		if err != nil {
			return "", err
		}
		if len(res.Skipped) > 0 {
			return "", fmt.Errorf("yolo's flake-locked nixpkgs could not build %s on this platform",
				strings.Join(res.Skipped, ", "))
		}
		return res.ProfilePath, nil
	}
}

// hostSharedRefreshMayCapture reports whether a jail launch may refresh the host's shared
// programs at all: not when the user turned auto-capture off (NoAutoCaptureEnv).
func hostSharedRefreshMayCapture() bool {
	return os.Getenv(NoAutoCaptureEnv) == ""
}

// hostSharedRefreshWorkers bounds how many host-shared programs refresh at once.
const hostSharedRefreshWorkers = 4

// refreshHostSharedProgramsForLaunch refreshes host-staged binaries in host-floor for
// user-selected pack programs marked shared-without-shim whenever a jail launch builds or
// refreshes them. Replacement is atomic (same-fs temp file + os.Rename in hostfloor.Ensure),
// and a failed build or failed refresh leaves the previous host binary untouched.
func refreshHostSharedProgramsForLaunch(packs []*packload.Pack, delivered map[string]entrypoint.ForkDelivery, stderr io.Writer) {
	// YOLO_NO_AUTO_CAPTURE means no capture or installer runs on demand: this refresh would
	// otherwise capture a missing host copy (running its installer) for a launch that asked for none.
	if !hostSharedRefreshMayCapture() {
		return
	}
	userPacks := selectConfiguredHostPacks().packs
	if len(userPacks) == 0 {
		return
	}
	userNames := make(map[string]bool, len(userPacks))
	for _, p := range userPacks {
		if p != nil && p.Name != "" {
			userNames[p.Name] = true
		}
	}
	var allowedPacks []*packload.Pack
	for _, p := range packs {
		if p != nil && userNames[p.Name] {
			allowedPacks = append(allowedPacks, p)
		}
	}
	progs := floorPrograms(allowedPacks)
	if len(progs) == 0 {
		return
	}
	var toRefresh []hostfloor.Program
	for _, p := range progs {
		if config.ExplainHostShareMode(p.Pack, p.Bin(), p.Install.HostWrapper).Mode == config.HostShareWithoutShim {
			toRefresh = append(toRefresh, p)
		}
	}
	if len(toRefresh) == 0 {
		return
	}
	if stderr == nil {
		stderr = io.Discard
	}
	// Each program gets its own floor: a Floor's preparedNPM and checkVerdicts maps are written by
	// Ensure, so one floor cannot serve programs at once. Each program's progress lines go to its own
	// buffer and reach stderr in program order, so the output does not depend on which refresh finished first.
	var todo []hostfloor.Program
	for _, p := range toRefresh {
		if delivered != nil {
			if d, inSlot := delivered[p.Bin()]; inSlot && d.Key == "" {
				// The build failed or produced no delivery on this launch; keep the previous
				// host binary untouched without retrying the failed build.
				continue
			}
		}
		todo = append(todo, p)
	}
	type hostRefresh struct {
		log bytes.Buffer
		err error
	}
	refreshes := orderedpar.Map(hostSharedRefreshWorkers, todo, func(p hostfloor.Program) *hostRefresh {
		r := &hostRefresh{}
		_, _, r.err = newHostFloor(&r.log, progs).Ensure(context.Background(), p)
		return r
	})
	for i, p := range todo {
		r := refreshes[i]
		_, _ = r.log.WriteTo(stderr)
		if r.err != nil {
			fmt.Fprintf(stderr, "yolo: host refresh for %s skipped (keeping previous binary if present): %v\n", p.Bin(), r.err)
		}
	}
}

// hostFloorHousekeepingStamp is the file whose mtime says when the launch housekeeping last ran.
var hostFloorHousekeepingStamp = func() string { return filepath.Join(paths.GlobalStorage(), "host-floor-housekeeping.stamp") }

// launchHousekeeping starts the quiet housekeeping as a DETACHED child process, never a goroutine:
// a successful exec replaces this process, and a goroutine would die with it, so the pass would
// be skipped or cut between unlinks. A var so a test can see the launch name its cmd0. The stamp
// is checked here first so a debounced launch spawns nothing.
var launchHousekeeping = func(cmd0 string) {
	if hostFloorHousekeepingDue() {
		_ = startHostFloorHousekeepingChild(cmd0)
	}
}

// hostFloorHousekeepingFlag is the hidden `yolo host` flag the detached child runs under. It is
// routed by runHost (host.go), so the child needs no new top-level verb.
const hostFloorHousekeepingFlag = "--housekeep-deselected-floor"

// startHostFloorHousekeepingChild starts `yolo host --housekeep-deselected-floor <base>`,
// detached (own session, no stdio), and releases it: the child outlives the exec of this launch.
// A test binary never self-execs.
func startHostFloorHousekeepingChild(cmd0 string) error {
	if flag.Lookup("test.v") != nil {
		return nil
	}
	c := exec.Command(run.SelfExecPath(), "host", hostFloorHousekeepingFlag, filepath.Base(cmd0))
	c.Env = os.Environ()
	return notty.StartDetached(c)
}

// runHostFloorHousekeeping is the detached child's whole body: the debounced pass for --cmd0,
// run to completion in its own process, so nothing it does depends on the launch that started it.
func runHostFloorHousekeeping(args []string) int {
	// The program name is positional, not a --flag: a "--" literal reached from runHost would be
	// a flag the help must document, and this one is internal.
	if len(args) == 0 || args[0] == "" {
		fmt.Fprintln(os.Stderr, "usage: yolo host "+hostFloorHousekeepingFlag+" <program>")
		return 64
	}
	cmd0 := args[0]
	housekeepHostFloor(cmd0)
	return 0
}

// hostFloorHousekeepingDue reports whether the launch housekeeping's debounce window has passed.
func hostFloorHousekeepingDue() bool {
	fi, err := os.Stat(hostFloorHousekeepingStamp())
	return err != nil || time.Since(fi.ModTime()) >= hostFloorHousekeepingEvery
}

// hostFloorHousekeepingEvery is how often a launch reconciles the floor's deselected entries.
const hostFloorHousekeepingEvery = time.Hour

// housekeepHostFloor is the quiet, debounced reconcile a host launch runs before it execs: it
// removes deselected floor entries and drops unused Node, never the bin this launch names (cmd0 is
// the program the user is running, and its copy is the one it resolves to). It prints nothing and
// never fails the launch: a declined selection or an unreadable stamp just means no housekeeping.
// It runs after the target resolved, so it never delays that resolution.
func housekeepHostFloor(cmd0 string) {
	if config.InJail() {
		return
	}
	stamp := hostFloorHousekeepingStamp()
	if fi, err := os.Stat(stamp); err == nil && time.Since(fi.ModTime()) < hostFloorHousekeepingEvery {
		return
	}
	// An absent or empty floor has nothing to reconcile: no pack resolution either, but the pass still
	// stamps, so the debounce window starts.
	if !(&hostfloor.Floor{Dir: paths.HostFloorDir()}).HoldsEntries() {
		stampHostFloorHousekeeping(stamp)
		return
	}
	f, progs, err := deselectionFloorFor()
	if err != nil {
		return
	}
	// Only the entries that would go are applied: the apply itself spares cmd0's bin.
	f.ReconcileSparing(progs, true, filepath.Base(cmd0))
	stampHostFloorHousekeeping(stamp)
}

// stampHostFloorHousekeeping records that the launch housekeeping ran now. A failure is silent: the
// next launch just runs the pass again.
func stampHostFloorHousekeeping(stamp string) {
	if err := os.MkdirAll(filepath.Dir(stamp), 0o700); err == nil {
		_ = os.WriteFile(stamp, nil, 0o600)
	}
}

// deselectionFloorFor is the launch's reconcile-only floor: the deselection seam at the machine's
// prefix, on which no install runs.
func deselectionFloorFor() (*hostfloor.Floor, []hostfloor.Program, error) {
	if hostfloor.DeselectionDefault == nil {
		return nil, nil, errors.New("no host floor selection is wired")
	}
	return hostfloor.DeselectionDefault(paths.HostFloorDir())
}
