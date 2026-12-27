package run

// headroom.go is the low-headroom warning's two halves (docs/design/stores-budget-headroom-warning.md
// §3.3, plan sb4). The housekeeping slot MEASURES: it reads each filesystem's free space, and on a
// filesystem under its floor it names the largest stores there, writing <state>/build/headroom-
// warning.json and one line in housekeeping.log. The next launch WARNS: before attach it prints that
// file to stderr, rate-limited, and records what it printed in headroom-warning-shown.json. The slot
// never writes to the terminal (OQ-BF5), and only `yolo stores` writes <state>/stores/ (SB-D4).

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/capturegc"
	"github.com/mschulkind-oss/yolo-jail/internal/cli/stores"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/hostcas"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/prune"
	"github.com/mschulkind-oss/yolo-jail/internal/storegc"
)

const (
	// headroomProbeBudget bounds the on-trigger leaf-store probe (SB-D8), further capped by the
	// slot's own deadline through capBudgetToSlot.
	headroomProbeBudget = 1500 * time.Millisecond
	// headroomLeafSlice is the most time one store may take in that probe.
	headroomLeafSlice = 250 * time.Millisecond
	// headroomSnapshotMaxAge is how old <state>/stores/latest.json may be and still stand in for a walk.
	headroomSnapshotMaxAge = 7 * 24 * time.Hour
	// headroomRewarnInterval is the least time between two pre-attach warnings for one filesystem.
	headroomRewarnInterval = 24 * time.Hour
)

// headroomWarningPath is the slot's file: the sole writer is the housekeeping slot (SB-D4).
func headroomWarningPath() string { return filepath.Join(paths.BuildDir(), "headroom-warning.json") }

// headroomShownPath records what the pre-attach warning printed: the sole writer is maybeWarnLowHeadroom.
func headroomShownPath() string {
	return filepath.Join(paths.BuildDir(), "headroom-warning-shown.json")
}

// headroomWalk sizes one leaf store for the probe. It is a variable so a test can observe the budget
// each walk is given, and the real bounded walk is the default.
var headroomWalk = stores.MeasureBounded

// headroomRelocations reads the user's cache_relocations, the cache subdirs that live on another
// filesystem. A variable so a test can name a relocated cache without a user config.
var headroomRelocations = func() []config.CacheRelocation {
	rels, err := config.LoadCacheRelocations(func(string) {})
	if err != nil {
		return nil
	}
	return rels
}

// headroomAuthority is the slot's FIRST authority (plan sb4 c2). It runs through slotStep so that
// its bounded probe is capped to the pass's remaining budget, and it does nothing inside a jail,
// whose state dir is not the host's. rt is the runtime the pass runs for, which decides a copilot
// cache row's setup prefix exactly as `yolo stores` does.
func (o *Options) headroomAuthority(rt string) storegc.Authority {
	return passFamily(storegc.FamilyClasses, func(p *storegc.Pass) {
		if o.inJail() {
			return
		}
		step := o.slotStep(p)
		step(func() { o.probeLowHeadroom(rt) })
	})
}

// probeLowHeadroom is the slot's body: free space first, and only on a low filesystem, the stores.
func (o *Options) probeLowHeadroom(rt string) {
	cfg, err := config.LoadStoresConfig()
	if err != nil {
		o.housekeepingNote("headroom: [stores] config unreadable, using defaults: %v", err)
	}
	var floor *int64
	if cfg.HeadroomFloorSet {
		f := cfg.HeadroomFloor
		floor = &f
	}
	now := o.Now()

	// Step 1: the cheap probe. With every filesystem above its floor, the warning is removed and
	// nothing is walked.
	obs := o.headroomObservations()
	low := stores.PlanHeadroomWarning(obs, nil, nil, floor, now)
	if !low.Active {
		if err := os.Remove(headroomWarningPath()); err != nil && !errors.Is(err, fs.ErrNotExist) {
			o.housekeepingNote("headroom: could not clear the stale warning: %v", err)
		}
		return
	}
	lowDevs := map[uint64]bool{}
	for _, f := range low.Filesystems {
		lowDevs[f.DeviceID] = true
	}

	// Step 2: sizes. A fresh snapshot is the ranking; otherwise the bounded probe measures it.
	entries, truncated, fromSnapshot := o.freshSnapshotEntries(now)
	if !fromSnapshot {
		entries, truncated = o.probeLeafStores(lowDevs, rt)
	}
	plan := stores.PlanHeadroomWarning(obs, entries, cfg.Budgets, floor, now)
	if !fromSnapshot {
		// The probe never sizes container images or Nix outputs (they have no device to bound a
		// walk on), so a warning it wrote always says they are left out (design §3.3).
		plan.ExcludedUnattributed = true
		plan.Disclosure = stores.NoteUnattributed
	}
	if truncated {
		for i := range plan.Filesystems {
			plan.Filesystems[i].Notes = appendOnce(plan.Filesystems[i].Notes, stores.NotePartialProbe)
		}
	}
	if err := writeJSONAtomic(headroomWarningPath(), plan); err != nil {
		o.housekeepingNote("headroom: could not record the warning: %v", err)
		return
	}
	for _, f := range plan.Filesystems {
		o.housekeepingNote("headroom: %s free on %s, under its %s floor; %d store(s) named",
			prune.FmtBytes(f.AvailableBytes), f.Path, prune.FmtBytes(f.FloorBytes), len(f.Stores))
	}
}

// headroomObservations reads each distinct filesystem once: the state dir, the shared cache, the
// mise store, and each host cache the hostcas table names. A statfs that cannot answer is one log
// line and an unknown reading, never a failed or delayed launch.
func (o *Options) headroomObservations() []stores.FSObservation {
	free := o.captureFreeSpace
	if free == nil {
		free = capturegc.ObservedFreeSpace
	}
	var obs []stores.FSObservation
	seen := map[uint64]bool{}
	for _, root := range o.headroomRoots() {
		dev := stores.DeviceIDOf(root)
		if dev != 0 {
			if seen[dev] {
				continue
			}
			seen[dev] = true
		}
		f := free(root)
		if !f.Known {
			o.housekeepingNote("headroom: could not read free space on %s", root)
		}
		obs = append(obs, stores.StatFilesystem(root, f, dev))
	}
	return obs
}

// headroomRoots are the paths whose filesystems the warning covers: the state and cache dirs, the
// mise store, each relocated cache's target, and each host cache that resolves on this host.
func (o *Options) headroomRoots() []string {
	roots := []string{paths.GlobalStorage(), paths.GlobalCache(), o.activeMiseStore()}
	for _, r := range headroomRelocations() {
		roots = append(roots, r.Target)
	}
	for _, s := range hostcas.Stores {
		if p := o.hostCASPath(s); p != "" {
			roots = append(roots, p)
		}
	}
	return roots
}

// hostCASPath is a host cache's own absolute path on this host, or "" when it does not resolve.
// A relative or empty answer names no directory, so it is never probed.
func (o *Options) hostCASPath(s hostcas.Store) string {
	fn := s.Host
	if o.IsMacOS && s.DarwinHost != nil {
		fn = s.DarwinHost
	}
	if fn == nil {
		return ""
	}
	p := fn(hostcas.HostEnv{CacheRoot: hostcas.CacheRoot(o.Getenv), Getenv: o.Getenv})
	if !filepath.IsAbs(p) {
		return ""
	}
	return filepath.Clean(p)
}

// freshSnapshotEntries reads <state>/stores/latest.json when it is no older than a week. Its sizes
// are labeled cached by their date (SizingCached), so no walk runs for them.
func (o *Options) freshSnapshotEntries(now time.Time) (entries []stores.SnapshotEntry, truncated, ok bool) {
	snap, err := stores.ReadSnapshot(stores.SnapshotPath(paths.StoreSamplesDir()))
	if err != nil {
		return nil, false, false
	}
	if age := now.Sub(snap.MeasuredAt); age < 0 || age > headroomSnapshotMaxAge {
		return nil, false, false
	}
	entries = make([]stores.SnapshotEntry, len(snap.Entries))
	for i, e := range snap.Entries {
		// Only a measured size becomes "cached <date>". Unknown and absent stay what they were, so
		// the planner's exclusions hold, and a partial size stays a lower bound (SB-D3).
		if e.Sizing == stores.SizingMeasured {
			e.Sizing = stores.SizingCached
			e.MeasuredAt = snap.MeasuredAt
		}
		entries[i] = e
	}
	return entries, false, true
}

// leafCandidate is one store the on-trigger probe may size.
type leafCandidate struct {
	key, name, section, path, owner, reclaim string
}

// headroomStoresOptions is the inventory's view of this run: the roots, the selected runtime, and
// the mise store the owner and reclaim command of each leaf are derived from (stores.LeafOwnership).
func (o *Options) headroomStoresOptions(rt string) stores.Options {
	_, explicit, _ := config.HasExplicitMiseStore()
	return stores.Options{
		Now:               o.Now,
		InJail:            o.inJail,
		IsMacOS:           func() bool { return o.IsMacOS },
		SelectedRuntime:   func() string { return rt },
		GlobalStorage:     paths.GlobalStorage,
		GlobalCache:       paths.GlobalCache,
		MiseStore:         o.activeMiseStore,
		MiseStoreExternal: explicit,
	}
}

// headroomCandidates lists the stores the probe may size, each under the key `yolo stores` gives it
// and with the owner and reclaim command that inventory gives it (SB-D7): each state/* directory
// except the cache (an aggregate row) and the mise store, each cache/<name> (and each relocated
// cache on its own device), the mise store as mise_store, and each host cache that resolves on
// this host. Never /nix/store, never podman images.
func (o *Options) headroomCandidates(rt string) []leafCandidate {
	var out []leafCandidate
	so := o.headroomStoresOptions(rt)
	storage := paths.GlobalStorage()
	mise := filepath.Clean(o.activeMiseStore())
	if ents, err := os.ReadDir(storage); err == nil {
		for _, e := range ents {
			if !e.IsDir() || e.Name() == "cache" {
				continue
			}
			p := filepath.Join(storage, e.Name())
			if filepath.Clean(p) == mise {
				continue
			}
			owner, reclaim := stores.LeafOwnership(so, "state", e.Name())
			out = append(out, leafCandidate{key: "state." + e.Name(), name: e.Name(), section: "state",
				path: p, owner: owner, reclaim: reclaim})
		}
	}
	cache := paths.GlobalCache()
	if ents, err := os.ReadDir(cache); err == nil {
		for _, e := range ents {
			if !e.IsDir() {
				continue
			}
			p := filepath.Join(cache, e.Name())
			owner, reclaim := stores.LeafOwnership(so, "cache", e.Name())
			out = append(out, leafCandidate{key: "cache." + e.Name(), name: "cache/" + e.Name(), section: "cache",
				path: p, owner: owner, reclaim: reclaim})
		}
	}
	for _, r := range headroomRelocations() {
		owner, reclaim := stores.LeafOwnership(so, "cache", r.Subdir)
		out = append(out, leafCandidate{key: "cache." + r.Subdir, name: "cache/" + r.Subdir, section: "cache",
			path: r.Target, owner: owner, reclaim: reclaim})
	}
	if filepath.IsAbs(mise) {
		owner, reclaim := stores.LeafOwnership(so, "mise", "")
		out = append(out, leafCandidate{key: "mise_store", name: "mise store", section: "mise", path: mise,
			owner: owner, reclaim: reclaim})
	}
	for _, s := range hostcas.Stores {
		p := o.hostCASPath(s)
		if p == "" {
			continue
		}
		out = append(out, leafCandidate{key: "alias." + s.Name, name: s.Name, section: "alias", path: p,
			owner:   "host (" + s.Tool + ")",
			reclaim: strings.ReplaceAll(s.ReclaimCommand, "<path>", p)})
	}
	return out
}

// probeLeafStores sizes the candidates that sit on a low filesystem, within one budget shared by
// all of them: each gets a fair slice (what is left divided by those still to come, at most
// headroomLeafSlice). It reports truncated when the budget ran out or a walk stopped at its slice.
func (o *Options) probeLeafStores(lowDevs map[uint64]bool, rt string) (entries []stores.SnapshotEntry, truncated bool) {
	var cands []leafCandidate
	for _, c := range o.headroomCandidates(rt) {
		if dev := stores.DeviceIDOf(c.path); dev != 0 && lowDevs[dev] {
			cands = append(cands, c)
		}
	}
	start := o.Now()
	total := o.capBudgetToSlot(headroomProbeBudget)
	for i, c := range cands {
		left := total - o.Now().Sub(start)
		if left <= 0 {
			return entries, true // the slot is spent: the rest are not named
		}
		slice := left / time.Duration(len(cands)-i)
		if slice > headroomLeafSlice {
			slice = headroomLeafSlice
		}
		res, err := headroomWalk(c.path, slice, o.Now)
		if errors.Is(err, fs.ErrNotExist) {
			continue // absent: no bytes, nothing to name
		}
		if err != nil {
			continue // unreadable: unknown is never ranked
		}
		sizing := stores.SizingMeasured
		// A walk that ran out of its slice, or skipped a subtree it could not read, is a lower
		// bound and says so: it is never a complete "measured" size (SB-D3).
		if res.Partial || res.Unreadable > 0 {
			sizing = stores.SizingPartial
			truncated = true
		}
		entries = append(entries, stores.SnapshotEntry{Key: c.key, Name: c.name, Section: c.section,
			Path: c.path, DeviceID: stores.DeviceIDOf(c.path), Sizing: sizing, Bytes: res.Bytes,
			MeasuredAt: o.Now(), Owner: c.owner, ReclaimCommand: c.reclaim})
	}
	return entries, truncated
}

// headroomShown is one filesystem's last pre-attach warning: when, and the free bytes it named.
type headroomShown struct {
	At        time.Time `json:"at"`
	Available int64     `json:"available_bytes"`
}

// maybeWarnLowHeadroom is the pre-attach half (plan sb4 c3). It prints the slot's warning to stderr
// before the agent attaches, once per filesystem per 24 hours, and again within that window only
// when free space has fallen by a quarter since the last print. It is called at both launch sites
// beside maybeOfferReclaim, never from the slot.
func (o *Options) maybeWarnLowHeadroom() {
	if o.inJail() || o.Stderr == nil {
		return
	}
	plan, ok := readHeadroomPlan(headroomWarningPath())
	if !ok || !plan.Active {
		return
	}
	shown := map[string]headroomShown{}
	if data, err := os.ReadFile(headroomShownPath()); err == nil {
		_ = json.Unmarshal(data, &shown)
	}
	now := o.Now()
	changed := false
	for _, f := range plan.Filesystems {
		prev, seen := shown[f.Path]
		if seen && now.Sub(prev.At) < headroomRewarnInterval && !fellAQuarter(prev.Available, f.AvailableBytes) {
			continue
		}
		_, _ = fmt.Fprint(o.Stderr, renderHeadroomWarning(f, plan))
		shown[f.Path] = headroomShown{At: now, Available: f.AvailableBytes}
		changed = true
	}
	if changed {
		if err := writeJSONAtomic(headroomShownPath(), shown); err != nil {
			o.housekeepingNote("headroom: could not record the shown warning: %v", err)
		}
	}
}

// fellAQuarter is true when free space is at most three quarters of the last warned figure.
func fellAQuarter(was, now int64) bool { return was > 0 && now*4 <= was*3 }

// renderHeadroomWarning is the text a launch prints for one filesystem: its free space against its
// floor, then each named store with its honest sizing, owner, and reclaim command (or none).
func renderHeadroomWarning(f stores.HeadroomFilesystem, plan stores.HeadroomWarningPlan) string {
	var b strings.Builder
	fmt.Fprintf(&b, "yolo: low disk headroom on %s: %s free of %s (floor %s).\n", f.Path,
		prune.FmtBytes(f.AvailableBytes), prune.FmtBytes(f.CapacityBytes), prune.FmtBytes(f.FloorBytes))
	for _, s := range f.Stores {
		reclaim := s.ReclaimCommand
		if reclaim == "" {
			reclaim = "none"
		}
		over := ""
		if s.Budget != nil && s.Budget.Status == stores.BudgetOver {
			over = ", over budget"
		}
		fmt.Fprintf(&b, "  %s  %s  [%s%s]  owner: %s  reclaim: %s\n",
			prune.FmtBytes(s.Bytes), s.Name, s.Sizing, over, s.Owner, reclaim)
	}
	for _, n := range f.Notes {
		fmt.Fprintf(&b, "  %s\n", n)
	}
	if plan.ExcludedUnattributed && plan.Disclosure != "" {
		fmt.Fprintf(&b, "  %s\n", plan.Disclosure)
	}
	return b.String()
}

// readHeadroomPlan decodes the slot's file; ok is false when it is absent or unreadable.
func readHeadroomPlan(path string) (stores.HeadroomWarningPlan, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return stores.HeadroomWarningPlan{}, false
	}
	var plan stores.HeadroomWarningPlan
	if err := json.Unmarshal(data, &plan); err != nil {
		return stores.HeadroomWarningPlan{}, false
	}
	return plan, true
}

// writeJSONAtomic replaces path with v's JSON through a temp file and a rename, so a concurrent
// reader sees the old file or the new one, never a torn one.
func writeJSONAtomic(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		_ = tmp.Close()
		_ = os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := os.Rename(name, path); err != nil {
		_ = os.Remove(name)
		return err
	}
	return nil
}
