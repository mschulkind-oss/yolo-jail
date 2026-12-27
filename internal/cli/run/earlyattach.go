package run

import (
	"strings"
	"sync"

	"github.com/mschulkind-oss/yolo-jail/internal/perf"
	"github.com/mschulkind-oss/yolo-jail/internal/runtime"
)

// earlyAttachHit is the early gate's answer for a running jail: the container's ID, and the one
// inspect the attach reads (env and mounts), taken before the attach decision so that attach does
// not inspect it again (attachInspect).
type earlyAttachHit struct {
	cid         string
	envLines    []string
	mountsJSON  string
	mountsKnown bool
	envKnown    bool
}

// tryEarlyAttach is the early attach gate (design warm-and-attach-launch-speed.md, A1). It runs
// right after the setup is chosen, before the runtime readiness probe: when this workspace's
// podman jail is already running, the launch attaches to it, so the readiness loop is skipped and
// the runtime is taken from the setup. It returns ("", false) on a miss, and the caller resolves
// the runtime as it always has. The launch's perf span records early_attach=hit or miss, and on a
// miss the reason.
func (o *Options) tryEarlyAttach() (rt string, hit bool) {
	sp := o.Perf.Span("launch.early_attach")
	miss := func(reason string) (string, bool) {
		sp.EndWith(perf.Attr{Key: "early_attach", Value: "miss"}, perf.Attr{Key: "reason", Value: reason})
		return "", false
	}
	if o.Exec == nil {
		return miss("no-exec")
	}
	rt = o.Setup.Backend()
	if rt != "podman" || !o.usesReadinessGate(rt) { // parity: NotApplicable — early attach skips container and native backends without podman's readiness-gated attach path
		return miss("not-podman")
	}
	if o.NeverAttach || o.FreshHome || o.Update || o.DryRun || o.TrialLayer != nil {
		return miss("mutating-flag")
	}
	cname := o.jailName()
	// The attach decision is made under the workspace launch lock (holdLaunchLock), as the attach
	// arm's probe is everywhere else. The lock stays held on a miss: the launch that follows reads
	// the same staging and container name. The orphan sweep runs here too, once, and its snapshot is
	// handed to the launch loop (earlyReap), which reuses it rather than listing the runtime again.
	// THE LOCK ORDER is the documented one (SUP-D36): wait for a concurrent launch, then the project
	// lock on a setup that shares the workspace home, then the launch lock. Taking the launch lock
	// first would invert it against selectHome, which takes the project lock under the launch lock.
	o.waitForConcurrentLaunch(cname)
	if joinsUnifiedHome(o.Setup) {
		o.holdHomeLock()
	}
	o.holdLaunchLock(cname)
	var snap yoloContainerSnapshot
	o.withPhase("launch.reap_orphaned_jails", "Checking for orphaned jails", func() bool {
		snap = o.reapOrphanedJailsSnapshot(rt)
		return true
	})
	o.earlyReap = &snap
	if !snap.known || snap.reaped[cname] || !strings.HasPrefix(cname, "yolo-") {
		return miss("probe-unknown")
	}
	_, running := snap.live[cname]
	if !running {
		return miss("not-running")
	}
	cid := cname
	// The running jail's facts come from two reads that do not depend on each other: podman's own
	// answer (the podman facts) and the container's inspect (the attach's one read).
	var (
		wg      sync.WaitGroup
		info    ExecResult
		fromIns earlyAttachHit
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		info = o.Exec(runtime.PodmanInfoArgv(rt), "", nil, attachProbeTimeout)
	}()
	go func() {
		defer wg.Done()
		fromIns.envLines, fromIns.mountsJSON, fromIns.mountsKnown, fromIns.envKnown = o.inspectContainerEnvAndMounts(rt, cname)
	}()
	wg.Wait()
	if info.Ran && !info.Timeout && info.RC == 0 {
		o.acceptPodmanFacts(info.Stdout)
	}
	fromIns.cid = cid
	o.earlyAttach = &fromIns
	sp.EndWith(perf.Attr{Key: "early_attach", Value: "hit"})
	return rt, true
}

// takeEarlyAttach hands the early gate's hit to the attach path exactly once, so a restarted
// launch probes and inspects again rather than trusting a jail that has since gone.
func (o *Options) takeEarlyAttach() *earlyAttachHit {
	hit := o.earlyAttach
	o.earlyAttach = nil
	return hit
}

// attachInspect is the attach's one container inspect: the early gate's read when it hit, else a
// fresh one.
func (o *Options) attachInspect(rt, cname string) (envLines []string, mountsJSON string, mountsKnown, envKnown bool) {
	if hit := o.takeEarlyAttach(); hit != nil && hit.cid != "" {
		return hit.envLines, hit.mountsJSON, hit.mountsKnown, hit.envKnown
	}
	return o.inspectContainerEnvAndMounts(rt, cname)
}

// earlyGateCouldHit reports whether tryEarlyAttach could attach to a running jail for this launch:
// the same preconditions it checks first, so RT's early look runs only where the gate could hit.
func (o *Options) earlyGateCouldHit() bool {
	rt := o.Setup.Backend()
	return o.Exec != nil && rt == "podman" && o.usesReadinessGate(rt) && // parity: NotApplicable — the early look runs only where podman's readiness gate could hit; container and native backends have no such gate
		!(o.NeverAttach || o.FreshHome || o.Update || o.DryRun || o.TrialLayer != nil)
}

// earlyRunningJail reports whether the runtime listing names this workspace's jail. It takes no
// lock and sweeps nothing: a wrong answer costs time, because tryEarlyAttach decides under the
// launch lock, and an unknown listing reports false.
func (o *Options) earlyRunningJail() bool {
	live, ok := o.liveYoloContainers(o.Setup.Backend())
	if !ok {
		return false
	}
	_, running := live[o.jailName()]
	return running
}
