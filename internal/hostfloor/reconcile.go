package hostfloor

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/hostlease"
	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
)

// reconcile.go takes entries back OUT of the prefix: what `yolo host apply` removes because no
// selected pack declares the program any more (§4, "Deselection"), and what `yolo prune` reclaims
// because an install was killed.
//
// Removal is never done at launch: a launch installs what it needs and leaves everything else
// alone, so a launch with a narrowed config can never delete the agent another terminal is
// running. `yolo host apply` is the act that says "this is my selection now".
//
// # Install bytes are retained
//
// Neither an install nor Reconcile deletes a complete install directory (launch-update-preparation.md,
// "Explicit update and launch materialization"): host agent sessions have no process-to-version
// liveness record, so no age, count or deselection proves a version's bytes unused. Reconcile takes
// out the launcher and the record, which stops new launches; the bytes stay until the explicit
// confirmed cleanup, `yolo host apply --revert --assert` (RemoveRetainedVersions), whose dry run
// warns that a running host session may still read them, as host patched-extension trees are
// retained (internal/cli/hosttrees.go).

// StaleCopyStep is the next step for the copies the floor still holds of bins it no longer keeps
// (Reconcile's removals), under the declared host-management mode. `yolo prune` runs Reconcile under
// either mode, and so does automatic store GC, so the prune is the step under "own"; under "none" a
// manual removal of the same paths (the launcher and the record; the install bytes are retained) is
// named as the immediate step.
func (f *Floor) StaleCopyStep(owned bool, bins ...string) string {
	it := "it"
	if len(bins) > 1 {
		it = "them"
	}
	if owned {
		return "`yolo prune --apply` removes " + it + " (automatic store GC does too)"
	}
	args := []string{"rm", "-f"}
	for _, bin := range bins {
		args = append(args, f.Launcher(bin), f.recordPath(bin))
	}
	return "remove " + it + " by hand with `" + shquote.Join(args) + "` (`yolo prune --apply` removes " +
		it + " too)"
}

// Removal is one entry Reconcile takes out, or would: its launcher and record. Its install bytes
// are retained (see the file comment).
type Removal struct {
	Bin string
	// Why is the clause a report prints after the bin.
	Why string
}

// Reconcile removes every provisioned entry whose program is not in keep: no selected pack
// declares it, or the floor can no longer hold it (`host_floor` leaves it out, its vendor stopped
// publishing here). It also drops Node releases no remaining record runs on, except the one the
// floor installs on now. With apply false it only reports.
//
// Contents-only, and by unlinking: a running agent keeps the inode it has open, so an agent a
// terminal is using when its pack is deselected keeps running until it exits.
func (f *Floor) Reconcile(keep []Program, apply bool) []Removal {
	return f.ReconcileSparing(keep, apply, "")
}

// ReconcileSparing is Reconcile that never removes spare, the bin a caller is about to run (a
// launch's cmd0). spare is reported to nothing and touched by nothing, so the launch housekeeping
// can apply without ever naming the program it was asked to start. "" spares nothing.
func (f *Floor) ReconcileSparing(keep []Program, apply bool, spare string) []Removal {
	wanted := map[string]bool{}
	for _, p := range keep {
		if f.noEntryReason(p) == "" {
			wanted[p.Bin()] = true
		}
	}
	var out []Removal
	for _, bin := range f.servedBins() {
		if wanted[bin] || (spare != "" && bin == spare) {
			continue
		}
		why := "no selected pack declares it any more"
		for _, p := range keep {
			if p.Bin() == bin {
				why = f.noEntryReason(p)
			}
		}
		r := Removal{Bin: bin, Why: why}
		if !apply {
			out = append(out, r)
			continue
		}
		lk, err := acquire(f.lockPath(bin), false, nil)
		if err != nil {
			// An install of it is running right now; the next apply removes it. Not reported as removed.
			continue
		}
		// Reported only once both unlinks have actually happened: a failed unlink leaves the entry
		// served, so it is neither a "removed" line nor a receipt.
		if rerr := removeIfPresent(f.Launcher(bin)); rerr == nil {
			if rerr = removeIfPresent(f.recordPath(bin)); rerr == nil {
				f.appendReceipt(receipt{Act: "remove", Bin: bin})
				out = append(out, r)
			}
		}
		lk.release()
	}
	if apply {
		f.dropUnusedNode()
	}
	return out
}

// removeIfPresent unlinks path; an entry already gone is success.
func removeIfPresent(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// DeselectionDefault is the reconcile-only floor at dir and the programs the complete user-scope
// selection keeps, for the callers that reconcile outside `yolo host apply` (yolo prune, automatic
// store GC, quiet launch housekeeping). internal/cli sets it. It declines with an error whenever the
// pack set did not resolve completely, and then nothing may be removed.
var DeselectionDefault func(dir string) (*Floor, []Program, error)

// HoldsEntries reports whether the prefix holds anything Reconcile can take out: a served launcher
// or record, or a Node release. An absent or empty prefix is false, so a caller can report "none"
// without resolving packs.
func (f *Floor) HoldsEntries() bool {
	if len(f.servedBins()) > 0 {
		return true
	}
	entries, _ := os.ReadDir(f.nodeRoot())
	return len(entries) > 0
}

// floorBins is every bin the prefix holds anything for: a launcher, a record or an install dir.
func (f *Floor) floorBins() []string { return f.binsIn("bin", "records", "programs") }

// servedBins is every bin the prefix serves or describes: a launcher or a record. A bin with only
// retained install directories is not one (RetainedVersions).
func (f *Floor) servedBins() []string { return f.binsIn("bin", "records") }

// binsIn is every bin named in the prefix's subdirectories subs.
func (f *Floor) binsIn(subs ...string) []string {
	set := map[string]bool{}
	for _, sub := range subs {
		entries, err := os.ReadDir(filepath.Join(f.Dir, sub))
		if err != nil {
			continue
		}
		for _, e := range entries {
			name := e.Name()
			if strings.HasPrefix(name, ".") {
				continue
			}
			if sub == "records" {
				var ok bool
				if name, ok = strings.CutSuffix(name, ".json"); !ok {
					continue
				}
			}
			set[name] = true
		}
	}
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// dropUnusedNode removes every Node release no record runs on, keeping the one the floor installs
// on now: re-downloading it for the next npm program would cost what keeping it saves.
//
// NOTHING, while a record a newer yolo wrote is in the prefix: this yolo cannot read which Node
// that yolo's program runs on, and Records leaves the record out, so its Node read as unused and
// an --assert deleted it right after refusing to install over the program (HP-D8).
func (f *Floor) dropUnusedNode() {
	for _, bin := range f.floorBins() {
		if _, err := f.readRecord(bin); errors.Is(err, ErrNewerRecord) {
			return
		}
	}
	// NOR while a retained install directory is in the prefix: a host session started on it may
	// still run its Node (an npm program's children start it by path), and a retained directory has
	// no record saying which Node that is. The explicit cleanup drops them after deleting those.
	if len(f.RetainedVersions()) > 0 {
		return
	}
	inUse := map[string]bool{f.NodeVersion(): true}
	for _, rec := range f.Records() {
		if rec.Node != "" {
			inUse[rec.Node] = true
		}
	}
	entries, err := os.ReadDir(f.nodeRoot())
	if err != nil {
		return
	}
	lk, err := acquire(f.lockPath("node"), false, nil)
	if err != nil {
		return
	}
	defer lk.release()
	for _, e := range entries {
		if v, ok := nodeVersionOf(e.Name()); ok && !inUse[v] {
			_ = os.RemoveAll(filepath.Join(f.nodeRoot(), e.Name()))
		}
	}
}

// RetainedVersion is one complete install directory no record serves: an older version an install
// replaced, or the install of a program Reconcile took out. A host session started on it may still
// read its bytes.
type RetainedVersion struct {
	Bin, Path string
}

// RetainedVersions lists every retained install directory. A bin whose install lock is held (an
// install is writing) or whose record cannot be read (a newer yolo's, or a damaged one: which
// directory it serves is unknown) contributes none. Incomplete directories are Leftovers', never
// these.
func (f *Floor) RetainedVersions() []RetainedVersion {
	var out []RetainedVersion
	for _, bin := range f.binsIn("programs") {
		if f.Lock(bin).Held {
			continue
		}
		out = append(out, f.retainedOf(bin)...)
	}
	return out
}

// retainedOf is bin's retained install directories, nil when its record cannot be read.
func (f *Floor) retainedOf(bin string) []RetainedVersion {
	rec, err := f.readRecord(bin)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	var out []RetainedVersion
	dirs, _ := os.ReadDir(f.programsDir(bin))
	for _, d := range dirs {
		dir := filepath.Join(f.programsDir(bin), d.Name())
		if rec != nil && filepath.Clean(rec.Dir) == dir {
			continue
		}
		if _, err := os.Stat(filepath.Join(dir, completeMarker)); err != nil {
			continue
		}
		out = append(out, RetainedVersion{Bin: bin, Path: dir})
	}
	return out
}

// RemoveRetainedVersions deletes every retained install directory, each bin's under its install
// lock and re-read under it, and returns what it deleted. It is the explicit confirmed cleanup's
// (`yolo host apply --revert --assert`) and no other act's: its caller has warned that a running
// host session may still read these bytes. A bin whose lock is held is skipped; the next cleanup
// takes it.
func (f *Floor) RemoveRetainedVersions() ([]RetainedVersion, error) {
	var removed []RetainedVersion
	for _, bin := range f.binsIn("programs") {
		lk, err := acquire(f.lockPath(bin), false, nil)
		if err != nil {
			continue
		}
		for _, v := range f.retainedOf(bin) {
			// A version a host session holds a lease on is in use whatever the caller confirmed.
			if busy, _ := hostlease.Busy(v.Path); busy {
				continue
			}
			if err := os.RemoveAll(v.Path); err != nil {
				lk.release()
				return removed, err
			}
			removed = append(removed, v)
		}
		// The emptied directory of a program the floor no longer serves goes too.
		_ = os.Remove(f.programsDir(bin))
		lk.release()
	}
	// The Node releases only those versions ran on are no longer held back (dropUnusedNode).
	f.dropUnusedNode()
	return removed, nil
}

// Leftover is one interrupted install Sweep reclaims.
type Leftover struct {
	Path  string
	Bytes int64
}

// Leftovers lists the install directories and Node scratch trees a killed install left: no
// completion marker, and no process holding the lock that would be writing them. It never waits
// on a lock and never touches anything a running install owns.
func (f *Floor) Leftovers() []Leftover {
	var out []Leftover
	programs, _ := os.ReadDir(filepath.Join(f.Dir, "programs"))
	for _, pe := range programs {
		bin := pe.Name()
		if f.Lock(bin).Held {
			continue
		}
		dirs, _ := os.ReadDir(f.programsDir(bin))
		for _, d := range dirs {
			dir := filepath.Join(f.programsDir(bin), d.Name())
			if _, err := os.Stat(filepath.Join(dir, completeMarker)); err != nil {
				out = append(out, Leftover{Path: dir, Bytes: treeBytes(dir)})
			}
		}
	}
	if !f.Lock("node").Held {
		for _, sub := range []string{f.nodeRoot(), f.downloads()} {
			entries, _ := os.ReadDir(sub)
			for _, e := range entries {
				name := e.Name()
				if strings.HasSuffix(name, ".tmp") || strings.HasSuffix(name, ".part") {
					p := filepath.Join(sub, name)
					out = append(out, Leftover{Path: p, Bytes: treeBytes(p)})
				}
			}
		}
	}
	return out
}

// Sweep removes what Leftovers lists, when apply is set, and reports it either way. It is
// `yolo prune`'s whole reach into the prefix: an interrupted install, never a provisioned entry
// (Reconcile's, at `yolo host apply`).
func (f *Floor) Sweep(apply bool) (bytes int64, n int) {
	for _, l := range f.Leftovers() {
		if apply {
			if err := os.RemoveAll(l.Path); err != nil {
				continue
			}
		}
		bytes += l.Bytes
		n++
	}
	return bytes, n
}

// treeBytes is the regular-file bytes under root; an unreadable entry counts as zero.
func treeBytes(root string) int64 {
	var total int64
	_ = filepath.WalkDir(root, func(_ string, d os.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return nil
		}
		if info, err := d.Info(); err == nil {
			total += info.Size()
		}
		return nil
	})
	return total
}

// ServedLauncherVersionDir is the install directory the record behind target serves, when target is
// this floor's launcher for a program: the version a host launch of target runs on, which that
// launch leases (hostlease). ok is false for any other target or an unreadable record.
func (f *Floor) ServedLauncherVersionDir(target string) (dir string, ok bool) {
	if filepath.Dir(target) != filepath.Clean(f.BinDir()) {
		return "", false
	}
	rec, err := f.readRecord(filepath.Base(target))
	if err != nil || rec == nil || rec.Dir == "" {
		return "", false
	}
	return filepath.Clean(rec.Dir), true
}

// ReclaimSuperseded is the AUTOMATIC reclaim of superseded install directories (BGC-D2): per
// program it keeps the served version (never listed), the newest keepSuperseded retained versions
// by completion-marker time, and any version a host session holds a lease on (hostlease.Busy). A
// version with no lease file predates the lease and is kept: nothing proves no session reads it.
// That is the difference from RemoveRetainedVersions, the explicit cleanup, which removes them.
//
// FAIL-CLOSED: when any program's record exists but cannot be read, the whole reclaim declines and
// returns that error with nothing removed. A program whose install lock is held is skipped.
// apply=false lists what it would remove.
func (f *Floor) ReclaimSuperseded(keepSuperseded int, apply bool) ([]RetainedVersion, error) {
	bins := f.binsIn("programs")
	for _, bin := range bins {
		if _, err := f.readRecord(bin); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
	}
	var removed []RetainedVersion
	for _, bin := range bins {
		lk, err := acquire(f.lockPath(bin), false, nil)
		if err != nil {
			continue
		}
		cands, err := f.supersededCandidates(bin, keepSuperseded)
		if err == nil {
			for _, v := range cands {
				if apply {
					if rerr := os.RemoveAll(v.Path); rerr != nil {
						err = rerr
						break
					}
				}
				removed = append(removed, v)
			}
		}
		lk.release()
		if err != nil {
			return removed, err
		}
	}
	return removed, nil
}

func (f *Floor) supersededCandidates(bin string, keep int) ([]RetainedVersion, error) {
	rec, err := f.readRecord(bin)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	type ranked struct {
		v RetainedVersion
		t time.Time
	}
	var all []ranked
	for _, v := range f.retainedOf(bin) {
		if rec != nil && filepath.Clean(rec.Dir) == v.Path {
			continue
		}
		var t time.Time
		if st, serr := os.Stat(filepath.Join(v.Path, completeMarker)); serr == nil {
			t = st.ModTime()
		}
		all = append(all, ranked{v, t})
	}
	sort.Slice(all, func(i, j int) bool { return all[i].t.After(all[j].t) })
	var out []RetainedVersion
	for i, r := range all {
		if i < keep || !hostlease.Has(r.v.Path) {
			continue
		}
		if busy, known := hostlease.Busy(r.v.Path); busy || !known {
			continue
		}
		out = append(out, r.v)
	}
	return out, nil
}
