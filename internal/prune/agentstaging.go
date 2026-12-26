package prune

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/runtime"
)

// PruneOrphanAgentStaging reaps per-jail briefing/skill staging dirs
// (AGENTS_DIR/<cname>, created by jailcontent.PrepareSkills) whose container no
// longer exists (disk-footprint.md "Lifecycle sweeps"). One dir accumulates per distinct
// container name forever — 1000+ on a busy host — because nothing removed them
// at container teardown.
//
// FAIL-SAFE, mirroring every other liveness-gated sweep:
//   - liveKnown==false (runtime unenumerable) → reap NOTHING. An orphan set must
//     never be inferred from a failed probe.
//   - a staging dir whose name is a known container (live OR still tracked) is
//     kept. `known` is the union of live container names and the names with a
//     tracking file under CONTAINER_DIR, so a stopped-but-tracked jail (its
//     briefing may be reused on restart) is spared until its tracking file is
//     pruned.
//   - AGE floor — a dir modified within olderThan is kept, covering a jail
//     mid-startup whose container/tracking record hasn't landed yet.
//
// Returns (bytesRemoved, dirsRemoved); apply=false reports without touching disk.
// Unlike the symlink sweeps this DOES reclaim real bytes (the staged skill
// trees), so its total folds into the reclaimed-bytes summary.
func PruneOrphanAgentStaging(agentsDir string, known map[string]struct{}, liveKnown bool, olderThan time.Duration, apply bool, now time.Time) (bytesRemoved int64, dirsRemoved int, removedNames []string) {
	return PruneOrphanAgentStagingGuarded(agentsDir, known, liveKnown, olderThan, apply, now, nil, "")
}

// PruneOrphanAgentStagingGuarded is PruneOrphanAgentStaging with each removal bracketed by
// guard (guard.go). Its recheck asks again, right before the removal, what a launch can
// change while a pass runs: the dir is still past the age floor — a launch staging into it
// restamps its mtime (run's touchAgentStagingDir) — and no tracking file for the name has
// appeared under containerDir ("" skips that half). The live set is not asked again: a jail
// started since the listing staged into its dir first, which the age floor already sees.
func PruneOrphanAgentStagingGuarded(agentsDir string, known map[string]struct{}, liveKnown bool, olderThan time.Duration,
	apply bool, now time.Time, guard Guard, containerDir string) (bytesRemoved int64, dirsRemoved int, removedNames []string) {
	removedNames = []string{}
	if !liveKnown {
		return 0, 0, removedNames
	}
	entries, err := os.ReadDir(agentsDir)
	if err != nil {
		return 0, 0, removedNames
	}
	for _, e := range entries {
		name := e.Name()
		if _, keep := known[name]; keep {
			continue
		}
		dir := filepath.Join(agentsDir, name)
		st, err := os.Lstat(dir)
		if err != nil {
			continue
		}
		// Only real directories — never follow or remove a stray symlink here.
		if st.Mode()&os.ModeSymlink != 0 || !st.IsDir() {
			continue
		}
		if now.Sub(st.ModTime()) < olderThan {
			continue
		}
		size := dirSizeBytes(dir)
		if apply {
			removed := false
			guard.Do(func() bool {
				again, err := os.Lstat(dir)
				if err != nil || again.Mode()&os.ModeSymlink != 0 || !again.IsDir() ||
					now.Sub(again.ModTime()) < olderThan {
					return false
				}
				if containerDir != "" {
					if _, err := os.Lstat(filepath.Join(containerDir, name)); err == nil {
						return false // tracked since the listing
					}
				}
				return true
			}, func() { removed = packsrc.RemoveSealedSkillTree(agentsDir, dir) == nil })
			if !removed {
				continue
			}
		}
		bytesRemoved += size
		dirsRemoved++
		removedNames = append(removedNames, name)
	}
	sort.Strings(removedNames)
	return bytesRemoved, dirsRemoved, removedNames
}

// TrackedContainerNames returns the set of container names with a tracking file
// under CONTAINER_DIR. Combined with the live-container set it forms the
// "known" set PruneOrphanAgentStaging keeps: a name is an orphan only when it is
// neither live nor tracked. A missing/unreadable dir yields an empty set (every
// staging dir then depends on the live set alone).
func TrackedContainerNames(containerDir string) map[string]struct{} {
	names := map[string]struct{}{}
	entries, err := os.ReadDir(containerDir)
	if err != nil {
		return names
	}
	for _, e := range entries {
		if !e.IsDir() {
			names[e.Name()] = struct{}{}
		}
	}
	return names
}

// SessionStagingNames returns the AGENTS_DIR entries a host-services SESSION may be using. A
// session is one macos-user invocation of yolo, or one `yolo host` launch that opens a doorway:
// one command and the host services started for it, from launch to teardown, each in a dir of its
// own whose lock it holds throughout (runtime.ListSessions reads them). The names returned are the
// staging dirs whose name hashes (paths.JailShortHash) to the workspace key of a session under
// sessionsBase that is live, or whose liveness cannot be read. It is the term of the known set
// that keeps a macos-user session's staging: that backend has no container, so nothing a
// container runtime lists or a tracking file records names it, and a session uses its staging
// for as long as its sandbox runs, past the age floor.
//
// EVERY SWEEP, UNDER EVERY RUNTIME. A Mac running macos-user beside Apple Container or podman
// runs the container runtime's sweeps too, in `yolo prune` and in a container launch's
// housekeeping slot, and without this term both would read a live macos-user session's staging
// as an orphan once it was an hour old (INFERRED from the code, not measured on a Mac). A
// `yolo host` session protects its workspace's names the same way, and only while it runs.
//
// ok is false when the sessions could not be listed at all; a caller then declines its sweep, as
// it does when the container runtime cannot be asked.
func SessionStagingNames(agentsDir, sessionsBase string) (names map[string]struct{}, ok bool) {
	sessions, ok := runtime.ListSessions(sessionsBase)
	if !ok {
		return nil, false
	}
	keys := map[string]bool{}
	for _, s := range sessions {
		if s.Liveness != runtime.SessionGone && s.Key != "" {
			keys[s.Key] = true
		}
	}
	names = map[string]struct{}{}
	if len(keys) == 0 {
		return names, true
	}
	entries, err := os.ReadDir(agentsDir)
	if err != nil {
		return names, true
	}
	for _, e := range entries {
		if keys[paths.JailShortHash(e.Name())] {
			names[e.Name()] = struct{}{}
		}
	}
	return names, true
}

// StaleAgentSubdirGrace is the floor under which PruneStaleAgentSubdirsGuarded keeps an entry: a
// launch staging into its <cname>/ dir restamps what it writes, and one hour covers a launch whose
// container has not started yet (BGC-D3).
const StaleAgentSubdirGrace = time.Hour

// LiveMountSourceSet returns every host path a live container binds into itself, and whether that
// could be determined. known is false when the runtime was not enumerable (live.Known false) or one
// live container could not be inspected: a caller then sweeps nothing, because the mount it cannot
// see might be the one that would be removed (P1).
func LiveMountSourceSet(rt string, live runtime.LiveSet, run RunFunc) (map[string]bool, bool) {
	if !live.Known {
		return nil, false
	}
	names := make([]string, 0, len(live.Names))
	for name := range live.Names {
		names = append(names, name)
	}
	sort.Strings(names)
	sources := map[string]bool{}
	for _, name := range names {
		if rt == "container" {
			res := run([]string{"container", "inspect", name}, inspectTimeout)
			if !res.Ran || res.RC != 0 {
				return nil, false
			}
			mounts, ok := runtime.MountsFromContainerInspectJSON(res.Stdout)
			if !ok {
				return nil, false
			}
			for _, m := range mounts {
				if m.Source != "" {
					sources[m.Source] = true
				}
			}
			continue
		}
		res := run([]string{rt, "inspect", "--format", "{{json .Mounts}}", name}, inspectTimeout)
		if !res.Ran || res.RC != 0 {
			return nil, false
		}
		mounts, ok := mountsArrayFrom(res.Stdout)
		if !ok {
			return nil, false
		}
		for _, m := range mounts {
			if src, _ := m["Source"].(string); src != "" {
				sources[src] = true
			}
		}
	}
	return sources, true
}

// PruneStaleAgentSubdirsGuarded sweeps the crashed-launch leftovers INSIDE each active
// <agentsDir>/<cname>/ (BGC-D3): the whole-dir sweep (PruneOrphanAgentStagingGuarded) spares a
// <cname>/ whose container is live or tracked, so a jail killed hard and restarted under the same
// name strands its old staging there. Three places, the dir name being `known` (live, tracked or a
// session's) — an unknown name is the orphan sweep's whole-dir case:
//
//   - pack-trees/<old> and its `<old>.forks.json` / `<old>.digests.json` sidecars: kept when the
//     tree is the one `.live` names, when a live container mounts the tree (or anything inside it),
//     or when modified within grace. `.live` and `.live-launch` are never removed. A `.live` that
//     exists and cannot be read declines the whole <cname>/ pack-trees.
//   - home/<old>: kept when a live container mounts it (or inside it) or within grace.
//   - .discard/<old>: removed once past grace (a crashed `yolo internal discard-rm`'s batch).
//
// FAIL-CLOSED (P1): liveKnown or sessionsKnown false, or mountsKnown false, removes nothing.
// mountSources is LiveMountSourceSet's answer. Each removal runs under guard, which rechecks the
// entry is still past grace and, for a pack tree, still not named by `.live`.
// Returns (bytesRemoved, entriesRemoved, removed as "<cname>/<subdir>/<entry>").
func PruneStaleAgentSubdirsGuarded(agentsDir string, known map[string]struct{}, mountSources map[string]bool,
	liveKnown, sessionsKnown, mountsKnown bool, grace time.Duration, apply bool, now time.Time, guard Guard,
) (bytesRemoved int64, removed int, removedNames []string) {
	removedNames = []string{}
	if !liveKnown || !sessionsKnown || !mountsKnown {
		return 0, 0, removedNames
	}
	cnames, err := os.ReadDir(agentsDir)
	if err != nil {
		return 0, 0, removedNames
	}
	for _, c := range cnames {
		if _, active := known[c.Name()]; !active {
			continue
		}
		cdir := filepath.Join(agentsDir, c.Name())
		if st, err := os.Lstat(cdir); err != nil || !st.IsDir() {
			continue
		}
		for _, sub := range []string{"pack-trees", "home", ".discard", "tree-copies"} {
			subDir := filepath.Join(cdir, sub)
			if st, err := os.Lstat(subDir); err != nil || !st.IsDir() {
				continue
			}
			liveTree := ""
			if sub == "pack-trees" {
				raw, rerr := os.ReadFile(filepath.Join(subDir, ".live"))
				if rerr != nil && !os.IsNotExist(rerr) {
					continue // a .live that cannot be read proves nothing is unused
				}
				liveTree = strings.TrimSpace(string(raw))
			}
			entries, err := os.ReadDir(subDir)
			if err != nil {
				continue
			}
			for _, e := range entries {
				name := e.Name()
				if sub == "pack-trees" && strings.HasPrefix(name, ".live") {
					continue
				}
				entry := filepath.Join(subDir, name)
				// The .live-programs and .live-files sidecars name their tree's teardown
				// association, so they are kept with the tree (LPU-D4, OQ-LPU1).
				treeName := strings.TrimSuffix(strings.TrimSuffix(name, ".forks.json"), ".digests.json")
				treeName = strings.TrimSuffix(strings.TrimSuffix(treeName, ".live-programs"), ".live-files")
				stale := func() bool {
					st, err := os.Lstat(entry)
					if err != nil || now.Sub(st.ModTime()) < grace {
						return false
					}
					if sub == "pack-trees" {
						cur := liveTree
						if raw, rerr := os.ReadFile(filepath.Join(subDir, ".live")); rerr == nil {
							cur = strings.TrimSpace(string(raw))
						} else if !os.IsNotExist(rerr) {
							return false
						}
						if cur != "" && cur == treeName {
							return false
						}
					}
					return true
				}
				if !stale() || (sub != ".discard" && mountedUnder(entry, mountSources)) {
					continue
				}
				size := dirSizeBytes(entry)
				if apply {
					gone := false
					guard.Do(stale, func() { gone = packsrc.RemoveSealedSkillTree(agentsDir, entry) == nil })
					if !gone {
						continue
					}
				}
				bytesRemoved += size
				removed++
				removedNames = append(removedNames, filepath.Join(c.Name(), sub, name))
			}
		}
	}
	sort.Strings(removedNames)
	return bytesRemoved, removed, removedNames
}

// mountedUnder reports whether a live container mounts path or anything inside it. Both the path
// and its symlink-resolved spelling are compared.
func mountedUnder(path string, sources map[string]bool) bool {
	spellings := []string{filepath.Clean(path)}
	if r, err := filepath.EvalSymlinks(path); err == nil && r != spellings[0] {
		spellings = append(spellings, r)
	}
	for src := range sources {
		src = filepath.Clean(src)
		for _, p := range spellings {
			if src == p || strings.HasPrefix(src, p+string(filepath.Separator)) {
				return true
			}
		}
	}
	return false
}
