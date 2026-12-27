package stores

// leafclaim.go is the one derivation of what a state child, a cache subdir, or the shared mise
// store is reclaimed by (SB-D7). `yolo stores` (Inventory) builds every such row through these
// functions, and the low-headroom probe asks LeafOwnership for the owner and reclaim command of the
// leaves it sizes, so the warning names exactly what the inventory names on the same machine.

import (
	"fmt"
	"path/filepath"

	"github.com/mschulkind-oss/yolo-jail/internal/brokeraudit"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/prune"
)

// cacheCoverage is each cache subdir prune covers and the reclaimer that does it, keyed by the
// subdir's name. The copilot row's command follows the runtime the pass runs for (rt).
func cacheCoverage(o Options, rt string) map[string]Reclaimer {
	covered := map[string]Reclaimer{}
	// The post-launch slot purges this class too, but only on a HOST launch and
	// only once the offered tier has consent (OQ-BF1/BF2) — so the trigger a jail
	// sees and the trigger a host sees are different sentences, and printing the
	// host's inside a jail would promise a sweep that never comes.
	slot := "; post-launch slot once consented"
	if o.InJail() {
		slot = ""
	}
	for _, sub := range prune.CachePurgeDefaultSubdirs {
		covered[sub] = Reclaimer{
			Func:    "PurgeCacheByAge",
			Detail:  fmt.Sprintf("older than %dd; credentials and locks held", prune.NewDefaultOptions().CacheAge),
			Command: pruneApply, Trigger: "yolo prune --apply" + slot,
		}
	}
	for _, sub := range prune.CachePurgeHeavySubdirs {
		covered[sub] = Reclaimer{
			Func:    "PurgeCacheByAge",
			Detail:  fmt.Sprintf("older than %dd, OPT-IN; credentials and locks held", prune.NewDefaultOptions().CacheAge),
			Command: "yolo prune --apply --purge-heavy-caches", Trigger: "yolo prune --apply --purge-heavy-caches",
		}
	}

	// copilot/ is forbidden to the age purge (its files carry 1985 timestamps), and its pkg/
	// self-update store has its own keep-newest reclaimer, automatic on the slot. Its veto reads
	// podman's running jails, so macos-user's own prune and slot judge macos-user's store instead
	// (the state dir's macos-user/ row) and this one is podman's.
	copilotSlot := "; post-launch slot of a podman launch, daily"
	if o.InJail() {
		copilotSlot = ""
	}
	copilotTrigger := "yolo prune --apply" + copilotSlot
	copilotCommand := pruneApply
	if rt == macosUserRuntime {
		copilotTrigger = "`YOLO_SETUP=podman-self yolo prune --apply`" + copilotSlot
		copilotCommand = "YOLO_SETUP=podman-self " + pruneApply
	}
	// `yolo prune` runs this reaper on demand (prune.PruneCopilotPkgStore over cache/copilot/pkg),
	// so the row names that prune command: the same pass the post-launch slot runs (SB-D7).
	covered["copilot"] = Reclaimer{
		Func: "PruneCopilotPkgStore",
		Detail: fmt.Sprintf("pkg/ only: keep the newest %d complete versions per platform; older ones once "+
			"superseded %dd and no running jail predates that (podman; not judged on Apple Container)",
			prune.CopilotPkgKeep, int(prune.CopilotPkgGrace.Hours()/24)),
		Command: copilotCommand,
		Trigger: copilotTrigger,
	}

	return covered
}

// cacheLeafClaim is the reclaimer, verdict, and note the inventory gives the cache subdir name,
// given covered (cacheCoverage). A subdir prune does not cover is the user's, with no command.
func cacheLeafClaim(o Options, rt string, covered map[string]Reclaimer, name string) Store {
	s := Store{Reclaimer: none(), Verdict: VerdictHuman}
	if r, ok := covered[name]; ok {
		s.Reclaimer, s.Verdict = r, VerdictYolo
	}
	if name == "images" {
		// The tar cache is its own reclaimer, and its keep is RUNTIME-RESOLVED
		// since OQ-BF6 — asked here rather than hardcoded, so this row cannot
		// disagree with the sweep that acts on it.
		keep := prune.ResolveImageCacheKeep(prune.ImageCacheKeepUnset, rt)
		s.Reclaimer = Reclaimer{
			Func:    "PruneImageCache",
			Detail:  fmt.Sprintf("keep %d", keep),
			Command: pruneApply, Trigger: "yolo prune --apply",
		}
		s.Verdict = VerdictYolo
		s.Note = "one-shot image load artifacts; a running jail depends on the store closure, never on these"
		if rt == macosUserRuntime {
			// macos-user's prune runs no tar sweep, so there is no keep of its own to
			// resolve: the keeps that apply are the container runtimes' that do run it.
			s.Reclaimer.Detail = fmt.Sprintf("keep %d under the container runtime, %d under podman",
				prune.ResolveImageCacheKeep(prune.ImageCacheKeepUnset, "container"),
				prune.ResolveImageCacheKeep(prune.ImageCacheKeepUnset, "podman"))
			onMacosUserContainerPass(&s, "", "")
		}
	}
	return s
}

// miseClaim is the reclaimer, verdict, and note of the mise tool store. A jail and a Mac's shared
// store are the user's (none), since yolo does not reclaim them there; otherwise yolo's
// unused-version reclaimer owns it. It asks nothing of the disk: miseRowAt adds the judgement.
func miseClaim(o Options, runAsYou bool) (Reclaimer, Verdict, string) {
	if o.InJail() {
		return none(), VerdictHuman, "this jail's tools, and those of every jail it launches, come from /mise, the " +
			"host's store, which `yolo stores` on the host reports, not from this copy"
	}
	if o.IsMacOS() && !runAsYou {
		return none(), VerdictHuman, "a Mac's jails keep their tools in a volume inside the container VM (or in the " +
			"sandbox account, on macos-user), not here, and yolo does not reclaim that store yet"
	}
	trigger := "yolo prune --apply; post-launch slot once consented"
	if runAsYou {
		// The launch-time offer and post-launch slot skip a Mac and never sweep this store.
		trigger = "yolo prune --apply"
	}
	return Reclaimer{
		Func:    "PruneUnusedMiseVersions",
		Detail:  fmt.Sprintf("versions no jail used for %d d", int(prune.MiseVersionsWindow.Hours()/24)),
		Command: pruneApply,
		Trigger: trigger,
	}, VerdictYolo, ""
}

// stateLeafClaim is the reclaimer, verdict, and note of a direct child of the state dir, named
// name, before anything is sized. The cache child is an aggregate and is not claimed here.
func stateLeafClaim(o Options, rt, name string) Store {
	s := Store{Reclaimer: none(), Verdict: VerdictHuman}
	path := filepath.Join(o.GlobalStorage(), name)
	switch {
	case name == filepath.Base(paths.BrokerDir()):
		// The brokers' directory (docs/design/boundary-broker.md §7, §8): the audit log is BOUNDED,
		// NOT PRUNED — its writer rotates it — and a launch's scope file and a broker's run dir go
		// with their owner, so no reclaimer runs here, by design.
		s.Reclaimer = Reclaimer{Detail: fmt.Sprintf("self-bounded: the audit log rotates at %d MiB "+
			"and keeps %d archives; a launch's scope file and a broker's run dir go with their owner, "+
			"or at the next start once that owner is gone",
			brokeraudit.RotateBytes>>20, brokeraudit.Archives)}
		s.Verdict = VerdictYolo
		s.Note = "the brokers' audit log and each launch's repository scope; `yolo prune` never touches the audit log"
	case name == filepath.Base(paths.GlobalMise()):
		if o.MiseStoreExternal {
			s.Reclaimer, s.Verdict = none(), VerdictHuman
			return s
		}
		s.Reclaimer, s.Verdict, s.Note = miseClaim(o, false)
	case filepath.Clean(path) == filepath.Clean(o.SamplesDir()):
		s.Reclaimer = Reclaimer{Detail: fmt.Sprintf("self-bounded: %d samples per store", MaxSamples)}
		s.Verdict = VerdictYolo
		s.Note = "this command's own sample ledger — bounded by the writer, so nothing has to reclaim it"
	default:
		if r, ok := stateReclaimers[name]; ok {
			s.Reclaimer, s.Verdict = r, VerdictYolo
		}
	}
	if c, containerOnly := macosUserContainerOnlyState[name]; containerOnly && rt == macosUserRuntime {
		onMacosUserContainerPass(&s, c.pass, c.also)
	}
	return s
}

// LeafOwnership is the owner and reclaim command `yolo stores` gives one leaf under o: a direct
// child of the state dir (section "state"), a cache subdir ("cache"), or the shared mise store
// ("mise", name ignored). It is the derivation Inventory's own rows use (finishOwnership), so the
// low-headroom warning names what the inventory names (SB-D7).
func LeafOwnership(o Options, section, name string) (owner, reclaim string) {
	fillDefaults(&o)
	rt := o.SelectedRuntime()
	var s Store
	switch section {
	case "state":
		s = stateLeafClaim(o, rt, name)
	case "cache":
		s = cacheLeafClaim(o, rt, cacheCoverage(o, rt), name)
	case "mise":
		// The configured mise_store row (externalMiseStores) is claimed the same way as the default.
		s.Reclaimer, s.Verdict, s.Note = miseClaim(o, false)
	}
	finishOwnership(&s)
	return s.Owner, s.ReclaimCommand
}
