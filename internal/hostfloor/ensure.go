package hostfloor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/capture"
	"github.com/mschulkind-oss/yolo-jail/internal/hostlease"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
)

// viaRetiredOverride is Record.Via of the floor entry an older yolo wrote for a DEV OVERRIDE, when an
// override ran a checkout in place (docs/design/pack-buildable-programs.md, before OQ-BG3's ruling):
// not a manifest word, so such a record is never current, and never a near miss's copy to keep.
const viaRetiredOverride = "override"

// ensure.go puts one program in place: the first install, a reinstall when the pack's
// declaration moved, and the throttled evergreen refresh — the three things a jail's generated
// launcher does at the agent's own invocation (host-agent-environment.md, "The host prefix" and "When the floor installs").
//
// # Why this is Go and not the jail's launcher template
//
// The jail's launchers are bash and lean on what its image bakes (jq, timeout, a yolo on PATH to
// materialize a capture with). A host bakes none of that, so the same template run here would
// behave differently per machine — the dependence on the launcher's environment the floor exists
// to remove. What the jail's launcher DECIDES is kept, and nothing else: install on first use, at
// most one poll per jail start in a jail, per DefaultUpdateInterval on the host, when `agent_updates` allows it, a pinned package never
// polled, a poll that cannot reach upstream keeping the installed version, one writer per install
// prefix — and, by PD-NF1 (nofallback.go), a failed update STOPPING the launch rather than running
// the installed version unless the user's hatch says to. The
// launcher this package writes into bin/ only starts the installed program; the deciding happens
// in yolo, before the exec, on the launch that asked for it.
//
// # Atomicity (§3, "Install atomicity")
//
// A program installs into a FRESH directory under programs/<bin>/, and bin/<bin> is switched only
// once the install exits 0 and its entry file exists. A failed or killed install leaves the
// previous version serving, or no entry at all — never a half-written one — and the next install
// of that program removes the leftover, which it can do because it holds the program's lock.

// Outcome is what one Ensure did.
type Outcome string

const (
	// Current: nothing to do; the provisioned install runs.
	Current Outcome = "current"
	// Installed: this call installed it (first use, a moved declaration, or files gone).
	Installed Outcome = "installed"
	// Updated: the evergreen refresh moved it to a newer version.
	Updated Outcome = "updated"
	// Kept: a reinstall or refresh failed and the previous install still runs — only under the
	// user's patchrecovery.UseInstalledEnv hatch, or after a capture whose upstream could not be
	// reached (PD-NF1, PD-NF3); otherwise the failure is an UpdateRefusal.
	Kept Outcome = "kept"
)

// Ensure makes p runnable from the floor and returns its status afterwards: a Provisioned status
// whose Launcher is what `yolo host` execs. A program the floor cannot hold returns ErrNoEntry
// (wrapped, with the reason); one whose record a newer yolo wrote returns ErrNewerRecord's
// refusal, installing nothing; a first install that fails returns its error.
func (f *Floor) Ensure(ctx context.Context, p Program) (Status, Outcome, error) {
	delete(f.preparedNPM, p.Bin())
	if p.Install.IsPackTree() {
		// A PACK-TREE program's key is resolved by its install, once, before its status is read
		// (packtree.go): never for one the floor leaves out, whose resolution would digest for nothing.
		if f.recipeNoEntryReason(p) == "" {
			f.resolvePackTree(p)
		}
		st, outcome, err := f.ensure(ctx, p)
		if err == nil {
			f.sayPackTreeDisclosure(p)
		}
		return st, outcome, err
	}
	return f.ensure(ctx, p)
}

// ensure is Ensure for a program with no override and its pack-tree key, if any, resolved.
func (f *Floor) ensure(ctx context.Context, p Program) (Status, Outcome, error) {
	if p.Install.IsPatchedFork() {
		// A PATCHED fork's install runs its advance first (patched.go): its own arm, end to end.
		return f.ensurePatched(ctx, p)
	}
	st := f.Status(p)
	switch {
	case st.Disposition == NoEntry:
		return st, "", fmt.Errorf("%w for %s: %s", ErrNoEntry, p.Bin(), st.Reason)
	case st.Newer:
		// REFUSED, never installed over (HP-D8): replacing a newer yolo's launcher and record
		// with this one's would hand that yolo a floor it did not write, while `yolo check`
		// tells the user to run `yolo update`. Reason is that refusal.
		return st, "", newerRecordError{st.Reason}
	case st.Disposition == Provisioned && st.Pending == "":
		return f.refresh(ctx, p, st)
	}
	if err := f.ensureDir("bin", "programs", "records", "locks"); err != nil {
		return st, "", err
	}
	endWait := f.span(p.Bin(), "lock_wait")
	lk, err := acquire(f.lockPath(p.Bin()), true, func(pid int) {
		f.say("waiting for pid %d, which is installing %s for yolo host", pid, p.Bin())
	})
	endWait()
	if err != nil {
		return st, "", err
	}
	defer lk.release()
	// Re-checked UNDER the lock: the holder we waited for may have installed exactly this.
	st = f.Status(p)
	if st.Newer {
		// A newer yolo installed it while this one waited.
		return st, "", newerRecordError{st.Reason}
	}
	if st.Disposition == Provisioned && st.Pending == "" {
		return st, Current, nil
	}
	if f.awaitsPin(p) {
		// THE PIN FIRST, as a launch makes it (forked-programs-as-packs.md FP-D18): a fork the lock
		// does not pin for its declared source is pinned now, once, and the install builds that
		// commit. A pin that cannot be made is no floor entry — nothing names a build to serve — so
		// a launch refuses with the reason (host-agent-environment.md HNR-D2), and an installed older
		// build stays unrun until the next `yolo host apply --assert` removes it (FP-D17).
		f.pinFork(p)
		st = f.Status(p) // reads the pin just made, or why it could not be (forkPin)
		if st.Disposition == NoEntry {
			return st, "", fmt.Errorf("%w for %s: %s", ErrNoEntry, p.Bin(), st.Reason)
		}
		if st.Disposition == Provisioned && st.Pending == "" {
			// The floor already holds the build at the commit the pin names.
			return st, Current, nil
		}
	}
	why := st.Reason
	if st.Pending != "" {
		why = st.Pending
	}
	f.say("installing %s for yolo host (%s): %s", p.Bin(), why, f.describeRecipe(p))
	rec, err := f.install(ctx, p)
	if err != nil {
		if st.Disposition == Provisioned && !f.servesANearMiss(p, st.Record) {
			// A REINSTALL THE PACK NOW ASKS FOR FAILED, and the previous install is intact. It runs
			// only under the user's hatch (PD-NF1): a moved declaration is a known target, so this
			// refuses offline too (PD-NF6), and no `agent_updates` hold reaches it — a declaration
			// that moved is not an update.
			act := "the reinstall the pack now asks for (" + why + ")"
			if f.useInstalled(p) {
				f.sayUsingInstalled(p, st.Record.Version, act, err)
				return st, Kept, nil
			}
			target := ""
			if d := declared(p.Install); d != st.Record.Declared {
				target = d
			}
			return st, "", f.refuseUpdate(p, st.Record.Version, target, act, err)
		}
		if st.Disposition == Provisioned {
			// A FORK'S BUILD IS NEVER KEPT PAST ITS PIN (servesANearMiss): the installed copy is not
			// the build the pack now asks for, which is a near-miss (forked-programs-as-packs.md, "Invariants"),
			// so it does not serve while that build is missing — the jail's source launcher refuses
			// an older build in its home for the same reason. Not serving means its launcher LEAVES
			// bin/, which ends every host agent's PATH (HE-D16): `yolo host` would not exec it, and an
			// agent's own `<bin>` would still have found it there. The record goes with it, so the
			// next Status says missing, and the install directory is retained until the explicit
			// confirmed cleanup (RemoveRetainedVersions): unlinking a launcher stops no agent already
			// running, and that agent may still load files from it.
			f.say("could not install %s (%v); the installed %s is not the build the pack now asks for, "+
				"so yolo host no longer runs it", p.Bin(), err, st.Record.Version)
			_ = os.Remove(f.Launcher(p.Bin()))
			_ = os.Remove(f.recordPath(p.Bin()))
			f.appendReceipt(receipt{Act: "remove", Bin: p.Bin(), Pack: p.Pack, Version: st.Record.Version,
				Dir: st.Record.Dir})
			st.Disposition, st.Record, st.Pending = Missing, nil, ""
			st.Reason = "the install the pack now asks for failed, and the installed copy was not it"
		}
		if why := noEntryReasonOf(err); why != "" {
			// Not a failed install: the install learned the floor cannot hold this program here
			// (a fresh capture that holds no runnable binary). Reported as what it is.
			st.Disposition, st.Reason = NoEntry, why
		}
		return st, "", err
	}
	f.say("installed %s %s → %s", p.Bin(), rec.Version, f.Launcher(p.Bin()))
	return f.Status(p), Installed, nil
}

// servesANearMiss reports whether rec, provisioned for p, would serve a fork's build the pack does
// not now ask for, were a failed reinstall to keep it (forked-programs-as-packs.md FP-D17,
// "Invariants" / "never serve a near-miss"): for a fork's program, an installed copy that is not its build at the
// pin and the current recipe — another commit, another recipe, or the base's own upstream program
// from before the fork was selected; and for any other program, an installed fork's build, left
// from when a fork delivered it. A fork's build at the pin that is pending only for a raised
// node_floor is the build the lock names, and keeps serving as an npm program's version does.
func (f *Floor) servesANearMiss(p Program, rec *Record) bool {
	if rec.Via == viaRetiredOverride {
		// A RETIRED DEV OVERRIDE's entry, which an older yolo wrote to run a checkout in place: never
		// the pack's copy, so it never serves in the copy's place (§10: no fallback across a chosen
		// source). A checkout is now built like the pack's tree (packtree.go), with its own record.
		return true
	}
	if p.Install.IsPatchedFork() {
		return f.patchedServesANearMiss(p, rec)
	}
	if p.Install.IsPackTree() {
		// Its install's resolved key, never a fork's pin (packtree.go).
		return f.packTreeServesANearMiss(p, rec)
	}
	if p.Install.Kind != packdecl.InstallKindSource {
		return rec.Via == packdecl.ViaSource || rec.Via == packdecl.ViaPack
	}
	commit, _ := f.forkPin(p)
	return rec.Via != packdecl.ViaSource || rec.Declared != declared(p.Install) || rec.Revision != commit ||
		rec.Recipe != p.Install.SourceRecipe()
}

// describeRecipe says what an install will run, for the line that starts it.
func (f *Floor) describeRecipe(p Program) string {
	if hint := f.nixRecipe(p); hint != "" {
		return "nix closure (flake-pinned) for " + hint
	}
	in := p.Install
	switch in.Kind {
	case "npm":
		return "npm package " + declared(in)
	case "native":
		return "the machine's capture of its installer (" + in.InstallerURL + ")"
	case packdecl.InstallKindSource:
		if in.IsPackTree() {
			return "pack " + p.Pack + "'s build of its own tree (" + in.PackFrom + ")"
		}
		if in.IsPatchedFork() {
			return f.describePatched(p)
		}
		commit, _ := f.forkPin(p)
		return "fork pack " + in.ForkedBy + "'s build of " + in.Source + " at commit " + commit
	}
	return in.Kind
}

// CheckPhase runs one concurrent version check across all evergreen-eligible installed programs
// in programs under a single FloorCheckDeadline-bounded context (respecting an already-tighter
// caller deadline) without holding any program lock, storing verdicts on f for later Ensure calls
// on the same Floor. It prints one progress line only when at least one npm registry poll runs.
func (f *Floor) CheckPhase(ctx context.Context, programs []Program) {
	if f.Nested || f.ManualUpdate || (f.HoldRefresh != nil && f.HoldRefresh()) {
		return
	}
	type candidate struct {
		p   Program
		rec *Record
	}
	var eligible []candidate
	var npmBins []string
	seen := make(map[string]bool, len(programs))
	for _, p := range programs {
		bin := p.Bin()
		if seen[bin] {
			continue
		}
		seen[bin] = true
		if f.OutsideTheFloor(p) {
			continue
		}
		st := f.Status(p)
		if st.Disposition != Provisioned || st.Pending != "" || st.Newer || st.Record == nil {
			continue
		}
		if p.Install.Kind == packdecl.InstallKindSource || st.Record.Via == NixProvisioner {
			continue
		}
		if f.UpdatesAllowed != nil && !f.UpdatesAllowed(p.Pack) {
			continue
		}
		if p.Install.Kind == "npm" {
			_, version := packdecl.SplitNpmSpec(p.Install.Package)
			if packdecl.NpmSpecIsPinned(version) {
				continue
			}
			if f.PrepareNPM == nil {
				npmBins = append(npmBins, bin)
			}
		}
		eligible = append(eligible, candidate{p: p, rec: st.Record})
	}
	if len(eligible) == 0 {
		return
	}
	if len(npmBins) > 0 {
		f.say("checking %s for newer versions (at most 8 s)", strings.Join(npmBins, ", "))
	}
	phaseCtx, cancel := context.WithTimeout(ctx, FloorCheckDeadline)
	defer cancel()
	out := &syncWriter{w: f.out()}
	verdicts := make([]checkVerdict, len(eligible))
	var wg sync.WaitGroup
	for i, item := range eligible {
		wg.Add(1)
		go func(i int, p Program, rec *Record) {
			defer wg.Done()
			newer, err := f.checkVersion(phaseCtx, p, rec, FloorCheckDeadline, false, out)
			verdicts[i] = checkVerdict{newer: newer, err: err}
		}(i, item.p, item.rec)
	}
	wg.Wait()
	if f.checkVerdicts == nil {
		f.checkVerdicts = make(map[string]checkVerdict, len(eligible))
	}
	for i, item := range eligible {
		f.checkVerdicts[item.p.Bin()] = verdicts[i]
	}
}

type syncWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (s *syncWriter) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.w.Write(p)
}

// refresh is the evergreen half: checks at a host start (or consumes a precomputed CheckPhase
// verdict) when `agent_updates` allows the pack to move, and a pinned npm package never polled
// (the declaration IS the answer, and a moved declaration is Pending, handled by Ensure). A poll
// takes no lock; only acting on a newer verdict or native recapture takes the program lock without
// waiting and re-reads the record before installing.
//
// A FORK'S BUILD IS NEVER POLLED: its pin moves it (`yolo pack update`, on the host), which
// Status reports as Pending, and a poll of anything would be the rebuild on a timer
// forked-programs-as-packs.md ("Invariants") forbids. So no lock, no stamp, no store read. A PATCHED fork's
// refresh is its advance, under UpdatesAllowed, which its own arm runs and which never comes here
// (ensurePatched, advances).
func (f *Floor) refresh(ctx context.Context, p Program, st Status) (Status, Outcome, error) {
	if p.Install.Kind == packdecl.InstallKindSource || (st.Record != nil && st.Record.Via == NixProvisioner) {
		return st, Current, nil
	}
	if !f.ManualUpdate && f.HoldRefresh != nil && f.HoldRefresh() {
		return st, Current, nil
	}
	if !f.ManualUpdate && f.Nested {
		return st, Current, nil
	}
	rec := st.Record
	selectedChanged := false
	invalidatedCapture := false
	if p.Install.Kind == "npm" && !f.ManualUpdate && f.PrepareNPM != nil {
		selected, err := f.selectPreparedNPM(ctx, p, f.nodeBin(rec.Node), false, f.installTimeout())
		if err != nil {
			return st, Kept, err
		}
		selectedChanged = selected != nil && (selected.Compatibility != rec.Recipe || selected.EntryKey != rec.Capture)
		// A nil candidate says nothing about a legacy native install. For an install
		// selected from a capture it means its compatibility can no longer be proven.
		invalidatedCapture = selected == nil && rec.Capture != ""
		if invalidatedCapture {
			return f.replaceInvalidatedNPM(ctx, p, st)
		}
	}
	if p.Install.Kind == "npm" {
		if _, version := packdecl.SplitNpmSpec(p.Install.Package); packdecl.NpmSpecIsPinned(version) && !selectedChanged && (!f.ManualUpdate || f.PrepareNPM == nil) {
			return st, Current, nil
		}
	}
	if !f.ManualUpdate && !selectedChanged && f.UpdatesAllowed != nil && !f.UpdatesAllowed(p.Pack) {
		return st, Current, nil
	}
	var newer string
	var err error
	if !f.ManualUpdate && !selectedChanged {
		if v, ok := f.checkVerdicts[p.Bin()]; ok {
			delete(f.checkVerdicts, p.Bin())
			newer, err = v.newer, v.err
		} else {
			newer, err = f.newerThan(ctx, p, rec)
		}
	} else {
		newer, err = f.newerThan(ctx, p, rec)
	}
	if err != nil {
		f.say("%s: could not check for a newer version (%v); running the installed %s. "+
			"It asks again at the next start, or now with: yolo host --update -- %s",
			p.Bin(), err, rec.Version, p.Bin())
		if f.ManualUpdate {
			return st, Kept, fmt.Errorf("could not check %s for an update: %w", p.Bin(), err)
		}
		return st, Current, nil
	}
	needRecapture := false
	if newer == "" && p.Install.Kind == "native" {
		if f.ManualUpdate && (f.Capture == nil || f.ResolveCapture == nil ||
			f.cannotCapture(p.Bin(), "recaptures it") != "") {
			return st, Kept, fmt.Errorf("cannot check %s for a newer installer release on this platform", p.Bin())
		}
		if f.Capture != nil && f.ResolveCapture != nil && f.cannotCapture(p.Bin(), "recaptures it") == "" {
			needRecapture = f.ManualUpdate || f.now().Sub(f.newestCaptureTime(p.Bin(), rec)) >= f.captureRefreshAge()
		}
	}
	if newer == "" && !needRecapture {
		return st, Current, nil
	}
	if err := f.ensureDir("locks"); err != nil {
		return st, "", err
	}
	lk, err := acquire(f.lockPath(p.Bin()), false, nil)
	if err != nil {
		if errors.Is(err, errLockHeld) {
			f.say("%s: another update is in progress; running the installed %s", p.Bin(), rec.Version)
			if f.ManualUpdate {
				return st, Kept, fmt.Errorf("another update of %s is still in progress", p.Bin())
			}
		}
		return st, Current, nil
	}
	defer lk.release()
	// Re-read the record under the lock: another launch may have already installed this version.
	if current := f.Status(p); current.Newer {
		return current, "", newerRecordError{current.Reason}
	} else if current.Disposition == Provisioned && current.Record != nil {
		st, rec = current, current.Record
		if newer != "" && rec.Version == newer {
			return st, Current, nil
		}
	}
	if newer == "" && needRecapture {
		// THE INSTALLER RECIPE'S POLL (HP-D16): nothing newer is in the store, so once the machine's
		// newest capture is a day old, the capture act runs to look for a newer release.
		if newer, err = f.recaptureWhenOld(p, rec, f.ManualUpdate); err != nil {
			if f.ManualUpdate {
				f.say("%s: could not capture a newer release (%v)", p.Bin(), err)
				return st, Kept, fmt.Errorf("could not capture a newer release for %s: %w", p.Bin(), err)
			}
			// ANOTHER CAPTURE HOLDS ITS LOCK (PD-NF5): this launch checked nothing, so the installed
			// version runs, said in one line.
			if errors.Is(err, ErrCaptureBusy) {
				f.say("%s: another `yolo capture %s` is in progress; running the installed %s",
					p.Bin(), p.Bin(), rec.Version)
				return st, Kept, nil
			}
			// UPSTREAM NOT PROBED (OQ-HF2): nothing was captured, so this launch checked nothing; the
			// installed version runs, said once by recaptureWhenOld.
			if errors.Is(err, errUpstreamUnchecked) {
				return st, Kept, nil
			}
			// THE CAPTURE IS THE CHECK (PD-NF3): a capture that failed because the installer's
			// upstream cannot be reached is a check that could not run, so the installed version
			// runs. Any other failure, or one the probe cannot vouch for, is a failed update.
			if url, why := f.firstUnreachable(ctx, p.Install.UpdateProbeURL, p.Install.InstallerURL); why != nil {
				f.say("%s: could not check for a newer release: %s is unreachable (%v), and the capture "+
					"failed (%v); running the installed %s", p.Bin(), url, why, err, rec.Version)
				return st, Kept, nil
			}
			return f.failedUpdate(p, st, "", "capturing a newer release", err)
		}
	}
	if newer == "" {
		return st, Current, nil
	}
	f.say("updating %s %s → %s for yolo host", p.Bin(), rec.Version, newer)
	next, err := f.install(ctx, p)
	if err != nil {
		if f.ManualUpdate {
			f.say("could not update %s (%v)", p.Bin(), err)
			return st, Kept, fmt.Errorf("could not update %s: %w", p.Bin(), err)
		}
		return f.failedUpdate(p, st, newer, "the update", err)
	}
	f.say("updated %s to %s", p.Bin(), next.Version)
	return f.Status(p), Updated, nil
}

// failedUpdate is a failed automatic update of p past a newer version found (newer, "" when the act
// that failed was the one that would have named it): PD-NF1's refusal, unless the user's hatch
// covers p, when the installed version runs with one line saying so.
func (f *Floor) failedUpdate(p Program, st Status, newer, act string, err error) (Status, Outcome, error) {
	rec := st.Record
	if f.useInstalled(p) {
		f.sayUsingInstalled(p, rec.Version, act, err)
		return st, Kept, nil
	}
	return st, "", f.refuseUpdate(p, rec.Version, newer, act, err)
}

// replaceInvalidatedNPM repairs dependencies for the same installed release. It is
// compatibility repair, not an evergreen update, so update policy and fixed selectors
// cannot permit executing the invalidated generation. Existing sessions keep their bytes.
func (f *Floor) replaceInvalidatedNPM(ctx context.Context, p Program, st Status) (Status, Outcome, error) {
	lk, err := acquire(f.lockPath(p.Bin()), false, nil)
	if err != nil {
		return st, Kept, fmt.Errorf("%s capture is incompatible and its replacement lock is unavailable: %w — retry yolo host", p.Bin(), err)
	}
	defer lk.release()
	f.say("%s: yolo's saved copy no longer works with the installed Node; reinstalling %s", p.Bin(), st.Record.Version)
	_, err = f.installSelected(ctx, p, nil, st.Record.Version)
	if err != nil {
		_ = os.Remove(f.Launcher(p.Bin()))
		_ = os.Remove(f.recordPath(p.Bin()))
		return st, Kept, fmt.Errorf("%s incompatible capture could not be replaced: %w — retry yolo host", p.Bin(), err)
	}
	return f.Status(p), Installed, nil
}

// newerThan reports the version an update would install, or "" when the installed one is current.
func (f *Floor) newerThan(ctx context.Context, p Program, rec *Record) (string, error) {
	return f.checkVersion(ctx, p, rec, f.pollTimeout(), true, f.out())
}

func (f *Floor) checkVersion(ctx context.Context, p Program, rec *Record, timeout time.Duration, announce bool, out io.Writer) (string, error) {
	switch p.Install.Kind {
	case "npm":
		nodeBin := f.nodeBin(rec.Node)
		if !f.NodeReady(rec.Node) {
			return "", fmt.Errorf("its Node v%s is no longer installed for yolo host", rec.Node)
		}
		if announce {
			if selected, err := f.selectPreparedNPM(ctx, p, nodeBin, f.ManualUpdate, timeout); err != nil {
				return "", err
			} else if selected != nil {
				if selected.Compatibility == rec.Recipe && selected.EntryKey == rec.Capture {
					return "", nil
				}
				return selected.Version, nil
			}
		} else if f.PrepareNPM != nil {
			checkCtx, cancel := context.WithTimeout(ctx, timeout)
			selected, err := f.PrepareNPM(checkCtx, p, nodeBin, false)
			cancel()
			if err != nil {
				return "", err
			}
			if selected != nil {
				if selected.Compatibility == rec.Recipe && selected.EntryKey == rec.Capture {
					return "", nil
				}
				return selected.Version, nil
			}
		}
		name, version := packdecl.SplitNpmSpec(p.Install.Package)
		if packdecl.NpmSpecIsPinned(version) {
			return "", nil
		}
		if announce {
			// SAID BEFORE THE POLL, because the poll is the network: a slow or unreachable registry
			// holds the launch for up to the poll timeout before the "starting" line — a wait
			// that is yolo's, not the agent's, and a launch has no quiet mode.
			f.say("checking the npm registry for a newer %s than %s (at most %s)", p.Bin(), rec.Version,
				timeout)
		}
		res, err := f.runBoundedTo(ctx, timeout, f.Dir, f.npmEnv(nodeBin, ""),
			[]string{filepath.Join(nodeBin, "npm"), "view", name, "version"}, true, out)
		if err != nil {
			return "", failure("npm view", err, res)
		}
		latest := strings.TrimSpace(res.stdout.String())
		if latest == "" {
			return "", errors.New("the npm registry gave no answer")
		}
		if latest == rec.Version {
			return "", nil
		}
		return latest, nil
	case "native":
		// An installer program moves when the machine's capture store holds a NEWER release than
		// the installed one (newerCapture): a newer `yolo capture <bin>` is the act that updates it
		// (program-delivery.md §6.3), run by a human, a jail launch's auto-capture, or this refresh
		// once the newest capture is old (recaptureWhenOld). The store selects newest-captured
		// first, and a later capture of an OLDER release — a vendor's stable channel behind the
		// latest — is never installed over a newer copy. The floor never runs the vendor's own
		// updater against the user's real home.
		if f.ResolveCapture == nil {
			return "", nil
		}
		entry, err := f.ResolveCapture(p.Bin())
		if err != nil || entry.Key == rec.Capture {
			return "", nil
		}
		return newerCapture(p.Install, rec, entry), nil
	case packdecl.InstallKindSource:
		// Never newer: a fork moves when its pin does, and refresh returns before asking.
		return "", nil
	}
	return "", nil
}

// newerCapture is the version entry would install over rec, "" when it is not newer. Where both
// carry a versions-directory version they are compared as releases (compareReleases), so an older
// release is never installed over a newer one. Two names with the same release number and different
// text (a pre-release suffix) are not ordered by anything the floor reads, and neither is a program
// whose captures carry no versions directory (a lone binary in ~/.local/bin, agy's): the store's own
// order decides, newest capture first, the entry every jail materializes too.
func newerCapture(in packdecl.Install, rec *Record, entry *capture.Entry) string {
	v := manifestVersion(entry, in)
	installedVersioned := rec.Version != "" && rec.Version != unversionedCapture(rec.Capture)
	if v != "" && installedVersioned {
		if c := compareReleases(v, rec.Version); c > 0 || (c == 0 && v != rec.Version) {
			return v
		}
		return ""
	}
	if v == "" {
		return unversionedCapture(entry.Key)
	}
	return v
}

// recaptureWhenOld is the installer recipe's evergreen poll (HP-D16): when the machine's newest
// capture of p is older than the capture-refresh age, and this machine can capture, it says so, runs
// the capture act once, and returns the newer release that capture stored, "" for none (the same
// release, or an older one). The capture runs the vendor's installer as every `yolo capture` on this
// machine does (captureHow: a throwaway jail, the macos-user sandbox account, or Landlock on a Linux
// host with no runtime, HP-D2 and HP-D18): never the vendor's update verb, never against the real
// home (OQ-HP3 ruled that out). A machine that cannot capture (cannotCapture) asks nothing, and
// keeps what it runs.
func (f *Floor) recaptureWhenOld(p Program, rec *Record, manual bool) (string, error) {
	if f.Capture == nil || f.ResolveCapture == nil || f.cannotCapture(p.Bin(), "recaptures it") != "" {
		return "", nil
	}
	age := f.now().Sub(f.newestCaptureTime(p.Bin(), rec))
	if !manual && age < f.captureRefreshAge() {
		return "", nil
	}
	// PROBE BEFORE THE CAPTURE (OQ-HF2 Option B): the capture boots a jail or runs the vendor's
	// installer, so an automatic one runs only when the installer's upstream answers under
	// UpstreamProbeTimeout. Unreachable: said, not run, and the installed version runs.
	if !manual {
		if url, why := f.probeUnderBound(p.Install.UpdateProbeURL, p.Install.InstallerURL); why != nil {
			f.say("%s: could not check for a newer release: %s is unreachable (%v); running the installed %s",
				p.Bin(), url, why, rec.Version)
			return "", errUpstreamUnchecked
		}
	}
	// SAID BEFORE THE CAPTURE, which runs the vendor's installer (in a jail, or confined on the
	// host), so a launch that waits for it says whose wait it is and how the capture runs (HP-D13; a
	// launch has no quiet mode, OQ-RO3).
	f.say("yolo's copy of %s %s was downloaded %s ago. yolo is running `yolo capture %s` to look for "+
		"a newer release (%s).", p.Bin(), rec.Version, roughAge(age), p.Bin(), f.captureHow())
	entry, err := f.recapture(p.Bin())
	if err != nil {
		return "", err
	}
	if entry.Key == rec.Capture {
		return "", nil
	}
	return newerCapture(p.Install, rec, entry), nil
}

// newestCaptureTime is when the machine last recorded a capture of bin: the modification time of
// the receipt log beside the store entry it selects, which every `record` receipt moves — a capture
// of identical bytes appends one to the same entry — read as a file's time rather than parsed, the
// receipt schema having one reader (internal/entrypoint), which this package does not import. With
// no such entry or log, it is when the floor installed rec.
func (f *Floor) newestCaptureTime(bin string, rec *Record) time.Time {
	if entry, err := f.ResolveCapture(bin); err == nil {
		if fi, err := os.Stat(capture.ReceiptsPath(entry.Root)); err == nil {
			return fi.ModTime()
		}
	}
	return rec.Installed
}

// roughAge is a duration as a line says how old something is.
func roughAge(d time.Duration) string {
	switch {
	case d >= 48*time.Hour:
		return strconv.Itoa(int(d/(24*time.Hour))) + " days"
	case d >= 2*time.Hour:
		return strconv.Itoa(int(d/time.Hour)) + " hours"
	case d >= time.Hour:
		return "an hour"
	}
	return "less than an hour"
}

// install puts a fresh copy of p in a new directory, and switches bin/<bin> to it on success.
// The caller holds p's lock.
func (f *Floor) install(ctx context.Context, p Program) (*Record, error) {
	return f.installSelected(ctx, p, nil)
}

// installSelected installs from the patched build selected before the floor lock, never by rereading
// a later good-build pointer. A nil selection keeps ordinary recipes on their existing path.
func (f *Floor) installSelected(ctx context.Context, p Program, patched *PatchedState, npmVersion ...string) (*Record, error) {
	bin := p.Bin()
	defer f.span(bin, "install")()
	prev, err := f.readRecord(bin)
	if errors.Is(err, ErrNewerRecord) {
		// Never written over, whoever calls (Ensure refuses before it gets here).
		return nil, err
	}
	f.removeIncomplete(bin, prev)
	dir := filepath.Join(f.programsDir(bin), installID(f))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	var rec *Record
	if hint := f.nixRecipe(p); hint != "" {
		rec, err = f.installFromNix(ctx, p, dir, hint)
	} else {
		switch p.Install.Kind {
		case "npm":
			rec, err = f.installNpm(ctx, p, dir, npmVersion...)
		case "native":
			rec, err = f.installFromCapture(p, dir)
		case packdecl.InstallKindSource:
			if p.Install.IsPackTree() {
				// Its own arm, never a fork's build (packtree.go).
				rec, err = f.installFromPackTree(ctx, p, dir)
			} else if p.Install.IsPatchedFork() {
				if patched != nil {
					rec, err = f.installFromPatchedState(ctx, p, dir, *patched)
				} else {
					rec, err = f.installFromPatchedBuild(ctx, p, dir)
				}
			} else {
				rec, err = f.installFromBuild(ctx, p, dir)
			}
		default:
			err = fmt.Errorf("no recipe for via %q", p.Install.Kind)
		}
	}
	if err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	// THE PUBLISH, timed apart from the recipe: the loader check and the switch.
	defer f.span(bin, "publish")()
	// THE PROGRAM THE RECIPE LEFT, checked before the switch (HP-D15): whatever the recipe — an npm
	// package's native build, a fork's, a capture the checks above could not see — a program asking
	// for a dynamic loader this machine lacks has no floor entry here, and serving it would only be a
	// launcher that exits 127. Its directory goes, as a failed install's does.
	if len(rec.Exec) > 0 {
		if why := f.programLoaderProblem(rec.Exec[0]); why != "" {
			_ = os.RemoveAll(dir)
			return nil, &noEntryError{reason: "the " + bin + " its install left " + why}
		}
	}
	activeVia, activeDeclared := f.activeViaAndDeclared(p)
	rec.Bin, rec.Pack, rec.Via, rec.Declared, rec.Dir = bin, p.Pack, activeVia, activeDeclared, dir
	rec.Installed = f.now().UTC()
	rec.Checked = rec.Installed
	// THE VERSION'S LEASE (BGC-D2), before the marker so a complete directory always has one: a
	// host session holds it shared, and the lease-gated reclaim keeps a version it is held on. A
	// failure to create it leaves the directory legacy, which no automatic reclaim touches.
	_ = hostlease.Create(dir)
	if err := os.WriteFile(filepath.Join(dir, completeMarker), nil, 0o600); err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	// THE SWITCH: the launcher, then the record that describes it. A reader between the two
	// renames finds the new launcher and the old record, and the old record's files are still
	// there (every older version is retained, below), so it is never shown a broken entry.
	if err := writeAtomic(f.Launcher(bin), []byte(launcherScript(rec)), 0o700); err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	if err := f.writeRecord(rec); err != nil {
		return nil, err
	}
	act := "install"
	if prev != nil {
		act = "update"
	}
	f.appendReceipt(receipt{Act: act, Bin: bin, Pack: p.Pack, Via: rec.Via, Declared: rec.Declared,
		Version: rec.Version, Dir: dir})
	// EVERY OLDER COMPLETE INSTALL IS RETAINED (launch-update-preparation.md, "Explicit update and
	// launch materialization"): a host session started on it may still load its files, and host
	// sessions have no process-to-version liveness record, so no age or count proves one unused.
	// Only the explicit confirmed cleanup deletes them (RemoveRetainedVersions).
	return rec, nil
}

// installFromNix realizes a flake.lock-pinned nix closure for p into dir, GC-rooted via
// `--out-link` inside the host prefix (PS-D2).
func (f *Floor) installFromNix(ctx context.Context, p Program, dir, hint string) (*Record, error) {
	if f.BuildNixClosure == nil {
		return nil, errors.New("nix closure builds are not configured for yolo host")
	}
	pkgs := ParseNixPackages(hint)
	if len(pkgs) == 0 {
		return nil, fmt.Errorf("empty nix recipe %q for %s", hint, p.Bin())
	}
	outLink := filepath.Join(dir, "nix-result")
	storePath, err := f.BuildNixClosure(ctx, pkgs, outLink)
	if err != nil {
		return nil, err
	}
	entry := filepath.Join(storePath, "bin", p.Bin())
	fi, err := os.Stat(entry)
	if err != nil || fi.IsDir() {
		return nil, fmt.Errorf("nix closure %s does not provide bin/%s", storePath, p.Bin())
	}
	return &Record{
		Version: "nix " + filepath.Base(storePath),
		Entry:   entry,
		Exec:    []string{entry},
	}, nil
}

// installID names one install directory: time-ordered, unique per process.
func installID(f *Floor) string {
	return f.now().UTC().Format("20060102T150405.000000000Z") + "-" + strconv.Itoa(os.Getpid())
}

// removeIncomplete removes every install directory of bin without a completion marker — the
// leftover of an install that was killed. The caller holds bin's lock, so no writer is alive.
func (f *Floor) removeIncomplete(bin string, keep *Record) {
	entries, err := os.ReadDir(f.programsDir(bin))
	if err != nil {
		return
	}
	for _, e := range entries {
		dir := filepath.Join(f.programsDir(bin), e.Name())
		if keep != nil && dir == keep.Dir {
			continue
		}
		if _, err := os.Stat(filepath.Join(dir, completeMarker)); err != nil {
			_ = os.RemoveAll(dir)
		}
	}
}

// npmEnv is the environment npm runs with in the floor: installerEnv plus npm's own settings,
// the prefix among them when there is one.
func (f *Floor) npmEnv(nodeBin, prefix string) []string {
	set := []string{
		"NPM_CONFIG_CACHE=" + f.npmCache(),
		"NPM_CONFIG_UPDATE_NOTIFIER=false",
		"NPM_CONFIG_FUND=false",
		"NPM_CONFIG_AUDIT=false",
		// The environment's own shims must not intercept npm's children (the jail launcher's
		// YOLO_BYPASS_SHIMS=1, for the same reason).
		"YOLO_BYPASS_SHIMS=1",
	}
	if prefix != "" {
		set = append(set, "NPM_CONFIG_PREFIX="+prefix)
	}
	return f.installerEnv(nodeBin, set...)
}

// selectPreparedNPM is the one exact PrepareNPM decision this floor operation holds for p, made
// the first time it is asked with the Node in nodeBin. Asked again with ANOTHER Node — the install
// running on the shipped Node while the decision was made on the installed record's — it never
// re-decides: a selection is kept only when its Matches proves the new Node matches every producer
// fact, and is otherwise nil, so the install falls back to the bounded installer.
func (f *Floor) selectPreparedNPM(ctx context.Context, p Program, nodeBin string, fresh bool, bound time.Duration) (*PreparedNPM, error) {
	if f.PrepareNPM == nil {
		return nil, nil
	}
	checkCtx, cancel := context.WithTimeout(ctx, bound)
	defer cancel()
	if held, ok := f.preparedNPM[p.Bin()]; ok {
		if held.nodeBin == nodeBin || held.selected == nil {
			return held.selected, nil
		}
		matches := false
		var err error
		if held.selected.Matches != nil {
			matches, err = held.selected.Matches(checkCtx, nodeBin)
		}
		if err != nil {
			return nil, err
		}
		if checkCtx.Err() != nil {
			return nil, checkCtx.Err()
		}
		if !matches {
			f.say("%s: yolo has not checked its saved copy against the Node it installs on (%s); installing it anyway", p.Bin(), filepath.Join(nodeBin, "node"))
			return nil, nil
		}
		return held.selected, nil
	}
	selected, err := f.PrepareNPM(checkCtx, p, nodeBin, fresh)
	if err != nil {
		return nil, err
	}
	if checkCtx.Err() != nil {
		return nil, checkCtx.Err()
	}
	if f.preparedNPM == nil {
		f.preparedNPM = map[string]preparedDecision{}
	}
	f.preparedNPM[p.Bin()] = preparedDecision{selected: selected, nodeBin: nodeBin}
	return selected, nil
}

// installNpm installs an npm program into dir/npm with the floor's Node.
func (f *Floor) installNpm(ctx context.Context, p Program, dir string, exactVersion ...string) (*Record, error) {
	v := f.NodeVersion()
	if !packdecl.SatisfiesNodeFloor(v, p.Install.NodeFloor) {
		return nil, fmt.Errorf("yolo's copy of Node v%s is older than the pack's node_floor %s", v, p.Install.NodeFloor)
	}
	nodeBin, err := f.ensureNode(ctx, v)
	if err != nil {
		return nil, err
	}
	if selected, err := f.selectPreparedNPM(ctx, p, nodeBin, f.ManualUpdate, f.installTimeout()); err != nil {
		return nil, err
	} else if selected != nil {
		home := filepath.Join(dir, "home")
		if err := os.MkdirAll(home, 0700); err != nil {
			return nil, err
		}
		if err := selected.Materialize(ctx, home); err != nil {
			return nil, err
		}
		entry := filepath.Join(home, ".npm-global", "bin", p.Bin())
		if _, err := os.Stat(entry); err != nil {
			return nil, err
		}
		rec := &Record{Node: v, Entry: entry, Version: selected.Version, Capture: selected.EntryKey, Recipe: selected.Compatibility, Exec: []string{entry}}
		if isNodeScript(entry) {
			rec.Exec = []string{filepath.Join(nodeBin, "node"), entry}
		}
		return rec, nil
	}
	if err := os.MkdirAll(f.npmCache(), 0o700); err != nil {
		return nil, err
	}
	prefix := npmPrefix(dir)
	name, version := packdecl.SplitNpmSpec(p.Install.Package)
	if len(exactVersion) != 0 {
		version = exactVersion[0]
	}
	argv := []string{filepath.Join(nodeBin, "npm"), "install", "-g", "--prefer-online"}
	argv = append(argv, p.Install.Flags...)
	argv = append(argv, packdecl.NpmInstallSpec(name, version))
	res, err := f.runBounded(ctx, f.installTimeout(), dir, f.npmEnv(nodeBin, prefix), argv, false)
	if err != nil {
		return nil, failure("npm install "+packdecl.NpmInstallSpec(name, version), err, res)
	}
	entry := filepath.Join(prefix, "bin", p.Bin())
	if _, err := os.Stat(entry); err != nil {
		return nil, fmt.Errorf("npm installed %s but it provides no %s (%s is absent)", name, p.Bin(), entry)
	}
	rec := &Record{Node: v, Entry: entry, Version: npmPackageVersion(prefix, name)}
	if isNodeScript(entry) {
		rec.Exec = []string{filepath.Join(nodeBin, "node"), entry}
	} else {
		// A native build shipped through npm (opencode-ai's is an ELF): started directly, never
		// wrapped in an interpreter.
		rec.Exec = []string{entry}
	}
	return rec, nil
}

// npmPrefix is the npm prefix an npm program's install directory holds: `npm install -g` runs
// with it (installNpm), and Record.NpmPackageDir reads the installed package under it.
func npmPrefix(dir string) string { return filepath.Join(dir, "npm") }

// NpmPackageDir is where the npm package pkg (a spec, its version selector ignored) sits inside
// this record's install, "" for a record npm did not install. `yolo check` reads a program's
// declared model catalog there (packdecl.Contribution.ModelCatalog).
func (r *Record) NpmPackageDir(pkg string) string {
	if r == nil || r.Via != "npm" || r.Dir == "" {
		return ""
	}
	name, _ := packdecl.SplitNpmSpec(pkg)
	if name == "" {
		return ""
	}
	if r.Capture != "" {
		return filepath.Join(r.Dir, "home", ".npm-global", "lib", "node_modules", filepath.FromSlash(name))
	}
	return filepath.Join(npmPrefix(r.Dir), "lib", "node_modules", filepath.FromSlash(name))
}

// npmPackageVersion reads what npm put on disk, "" when it cannot tell — never a sentinel a
// report could mistake for a version.
func npmPackageVersion(prefix, name string) string {
	b, err := os.ReadFile(filepath.Join(prefix, "lib", "node_modules", filepath.FromSlash(name), "package.json"))
	if err != nil {
		return ""
	}
	var pkg struct {
		Version string `json:"version"`
	}
	if json.Unmarshal(b, &pkg) != nil {
		return ""
	}
	return pkg.Version
}

// isNodeScript reports whether an npm bin is a script Node runs: a `#!` line naming node, or a
// .js/.cjs/.mjs file with none. Anything else — an ELF, a Mach-O, a shell script — is started as
// itself.
func isNodeScript(path string) bool {
	fh, err := os.Open(path)
	if err != nil {
		return false
	}
	defer fh.Close()
	head := make([]byte, 256)
	n, _ := fh.Read(head)
	head = head[:n]
	if len(head) >= 2 && head[0] == '#' && head[1] == '!' {
		line := string(head)
		if i := strings.IndexByte(line, '\n'); i >= 0 {
			line = line[:i]
		}
		return strings.Contains(line, "node")
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		real = path
	}
	switch filepath.Ext(real) {
	case ".js", ".cjs", ".mjs":
		return true
	}
	return false
}

// installFromCapture materializes the machine's capture of p's installer into dir/home — the
// same store entry a jail materializes, "one package inside and outside" (OQ-HP3) — capturing it
// first when the store has none this host can use.
func (f *Floor) installFromCapture(p Program, dir string) (*Record, error) {
	if f.ResolveCapture == nil {
		return nil, errors.New("this machine has no capture store")
	}
	bin := p.Bin()
	home := filepath.Join(dir, "home")
	entry, err := f.ResolveCapture(bin)
	recaptured := false
	if err != nil {
		if f.Capture == nil {
			return nil, fmt.Errorf("no capture of %s on this machine (%v), and this machine cannot run "+
				"`yolo capture`", bin, err)
		}
		f.say("no capture of %s on this machine yet; running `yolo capture %s` (%s)", bin, bin,
			f.captureHow())
		if entry, err = f.recapture(bin); err != nil {
			return nil, err
		}
		recaptured = true
	}
	// THE RECAPTURE COMES BEFORE THE PROGRAM CHECK (HP-D17): an entry recorded for the
	// jail's home only may also predate a capture surface — codex's did, recorded before
	// ~/.codex/packages/standalone was one, so its ~/.local/bin/codex named nothing it held — and
	// judging its program first gave a machine that can capture no floor entry for good. A new
	// capture records the full scan and every current surface, and newest wins for every jail too,
	// so this is the machine's one recapture of it.
	if stale := recaptureReason(entry, bin); !recaptured && f.Capture != nil && stale != "" {
		f.say("yolo's saved copy of %s %s, so yolo is downloading it again.", bin, stale)
		if entry, err = f.recapture(bin); err != nil {
			return nil, err
		}
		recaptured = true
	}
	final, why := capturedProgram(entry, bin)
	if why != "" {
		return nil, &noEntryError{reason: "the capture of " + bin + " on this machine cannot run " +
			"outside a jail: " + why}
	}
	// ITS LOADER, before the materialize (HP-D15): a fresh capture is judged here, where Status
	// judged the store's entry, and a program this machine cannot start costs no copy.
	if why := f.programLoaderProblem(filepath.Join(entry.Tree, filepath.FromSlash(final))); why != "" {
		return nil, &noEntryError{reason: "the capture of " + bin + " on this machine " + why}
	}
	// CONFINED: the manifest is the capture jail's account of itself, and this materialize runs on
	// the host, so nothing it names may land outside home or be written through a link beneath it.
	materialize := func(e *capture.Entry) (*capture.MaterializeResult, error) {
		return capture.Materialize(capture.MaterializeOptions{Entry: e, Home: home, Stderr: f.out(),
			Confined: true, Platform: f.CapturePlatform, PlatformRecords: f.CaptureRecords})
	}
	_, err = materialize(entry)
	if errors.Is(err, capture.ErrNotRelocatable) && !recaptured && f.Capture != nil {
		// A manifest that says it may move, and a reference it lists that a rewrite cannot honor
		// (recaptureReason reads the claim, Materialize checks it): a new capture records the scan
		// again, as for an entry recorded before the scan.
		f.say("yolo's saved copy of %s was made for the jail and cannot be moved out of it, so yolo is "+
			"downloading it again.", bin)
		_ = os.RemoveAll(home)
		if entry, err = f.recapture(bin); err != nil {
			return nil, err
		}
		_, err = materialize(entry)
	}
	if err != nil {
		return nil, fmt.Errorf("could not copy the saved copy of %s: %w", bin, err)
	}
	entryPath := filepath.Join(home, ".local", "bin", bin)
	st, err := os.Stat(entryPath)
	if err != nil || st.IsDir() || st.Mode().Perm()&0o111 == 0 {
		return nil, fmt.Errorf("the capture of %s (%s) holds no runnable ~/.local/bin/%s", bin, entry.Key, bin)
	}
	f.say("installed %s from yolo's saved copy %s", bin, entry.Key)
	return &Record{Entry: entryPath, Exec: []string{entryPath}, Capture: entry.Key,
		Version: capturedVersion(home, p.Install, entry.Key)}, nil
}

// recapture runs the capture act and resolves what it stored.
func (f *Floor) recapture(bin string) (*capture.Entry, error) {
	if err := f.Capture(bin); err != nil {
		return nil, fmt.Errorf("capturing %s: %w", bin, err)
	}
	entry, err := f.ResolveCapture(bin)
	if err != nil {
		return nil, fmt.Errorf("the capture of %s ran but the store has no usable entry: %w", bin, err)
	}
	return entry, nil
}

// capturedVersion is the human version an installer capture carries: the newest entry of the
// program's versions directory (claude's `.local/share/claude/versions/2.1.267`), else the
// capture key.
func capturedVersion(home string, in packdecl.Install, key string) string {
	entries, err := os.ReadDir(filepath.Join(home, filepath.FromSlash(in.VersionsDirOrDefault())))
	names := make([]string, 0, len(entries))
	if err == nil {
		for _, e := range entries {
			names = append(names, e.Name())
		}
	}
	if v := newestVersion(names); v != "" {
		return v
	}
	return unversionedCapture(key)
}

// unversionedCapture is the version an installer capture with no versions directory carries: its
// capture key, which says which capture and nothing about order.
func unversionedCapture(key string) string { return "capture " + key }

// manifestVersion is the version capturedVersion would read from entry once materialized — the
// newest name its manifest records directly under the program's versions directory — from the
// manifest alone, "" when it records none.
func manifestVersion(entry *capture.Entry, in packdecl.Install) string {
	m, err := capture.ReadManifest(entry.Root)
	if err != nil {
		return ""
	}
	dir := path.Clean(in.VersionsDirOrDefault())
	var names []string
	for _, e := range m.Entries {
		if path.Dir(e.Path) == dir {
			names = append(names, path.Base(e.Path))
		}
	}
	return newestVersion(names)
}

// newestVersion is the newest of names by compareReleases, "" for none. Two names with one release
// number are ordered by their text, so the answer never depends on the order a directory listed them.
func newestVersion(names []string) string {
	if len(names) == 0 {
		return ""
	}
	sorted := append([]string(nil), names...)
	sort.Slice(sorted, func(i, j int) bool {
		if c := compareReleases(sorted[i], sorted[j]); c != 0 {
			return c < 0
		}
		return sorted[i] < sorted[j]
	})
	return sorted[len(sorted)-1]
}

// compareReleases returns -1, 0 or 1 comparing two versions-directory names as releases: by the
// dotted number each starts with (releaseNumber), through packdecl.CompareVersions. A whole name is
// not a version to CompareVersions, which reads a part that is not a plain integer as 0: codex names
// a release directory `<version>-<target>` (`0.159.1-x86_64-unknown-linux-musl`), and compared whole,
// 0.159.0 and 0.159.1 are equal, so a patch release would never be installed.
func compareReleases(a, b string) int {
	return packdecl.CompareVersions(releaseNumber(a), releaseNumber(b))
}

// releaseNumber is the dotted number a versions-directory name starts with, a leading "v" dropped:
// "0.159.1" of "0.159.1-x86_64-unknown-linux-musl", "2.1.267" of itself, "" of a name that starts
// with none (which orders below every release).
func releaseNumber(name string) string {
	s := strings.TrimPrefix(name, "v")
	end := 0
	for end < len(s) && (s[end] == '.' || s[end] >= '0' && s[end] <= '9') {
		end++
	}
	return strings.Trim(s[:end], ".")
}

// launcherScript is bin/<bin>: it starts the recorded argv by absolute path and nothing else.
//
// This is the SET ENVIRONMENT of HP-DIR2 item 2, as far as it reaches: the program is started by
// its absolute path, and an npm program by the floor's own Node's absolute path, so nothing on
// PATH — a mise shim, an activated install dir — chooses what starts or what interpreter it runs
// on. Nothing else is changed: the commands the program runs see the environment it was handed,
// the user's PATH first (OQ-HP7).
//
// The comment line names the record's bin, version and pack, and each goes through commentField:
// the version is what the package's own package.json says, or the name of a directory the
// capture's installer made, so it is text a vendor chose, and a newline in it would end the
// comment and make the rest a line of this file — which the host runs with the user's full
// authority on every `yolo host -- <bin>`. The exec line is the only line that runs.
func launcherScript(rec *Record) string {
	return "#!/bin/sh\n" +
		"# Installed by yolo host: " + commentField(rec.Bin) + " " + commentField(rec.Version) +
		", from pack " + commentField(rec.Pack) + ".\n" +
		"# Generated by yolo; `yolo host` and\n" +
		"# `yolo host apply` rewrite or remove it. It starts the program by absolute path.\n" +
		"exec " + shquote.Join(rec.Exec) + " \"$@\"\n"
}

// commentField is s for a shell comment: every character outside a conservative set — letters,
// digits and ._+-@/:~ — becomes '?', so no value can carry a line break, a control character or
// anything a reader of the file could mistake for more than a label.
func commentField(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9',
			strings.ContainsRune("._+-@/:~", r):
			return r
		}
		return '?'
	}, s)
}
