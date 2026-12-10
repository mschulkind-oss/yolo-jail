package run

// trackingcleanup.go drops a jail's TRACKING FILE (its launch record, runtime.WriteLaunchRecord:
// CONTAINER_DIR/<cname>, the container → workspace map `yolo ps` reads) once the launch that
// wrote it has observed the container gone.
//
// WHY IT EXISTS: the per-jail home skeleton's cleanup depends on it. The maintainer's OQ-BH10
// ruling (docs/reference/jail-home.md#why-its-this-way) is that old skeletons go with the
// jail's AGENTS_DIR/<cname> entry through prune.PruneOrphanAgentStaging, and that reaper
// keeps every name that is live OR TRACKED. Every jail runs `--rm`, yet nothing on a normal
// exit removed its tracking file: only a stale-container removal, `yolo ps`, `yolo check`'s
// cleanup and a capture did. So a workspace in use kept its entry, and gained one skeleton
// per fresh launch, for as long as nobody ran `yolo ps`.
//
// THE RULE IS "KNOWN GONE", never "probably gone". The tracking file goes only when all of
// these hold:
//
//   - the workspace lock is free, taken non-blocking. A fresh launch holds it from before it
//     writes its own tracking file until its container is running, so taking it here means
//     no other launch of this workspace is inside that window; failing to take it means one
//     may be, and the file may be ITS, so it stays;
//   - the runtime ANSWERED that no container of this name exists (probeExistingContainer's
//     known=true with no id). A probe that did not run, timed out or failed is "could not
//     ask", and the file stays, the same fail-safe every liveness-gated sweep here uses.
//
// Whatever it declines to remove is left exactly as before this existed: the next `yolo ps`
// or stale-container removal clears it.

import (
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/runtime"
)

// trackingProbeTimeout bounds the one runtime query forgetGoneContainer makes. It runs in
// the teardown chain, where a hung `podman ps` would hold the user's prompt; the same bound
// liveYoloContainers uses.
const trackingProbeTimeout = 10 * time.Second

// forgetGoneContainer removes cname's tracking file when no container of that name exists
// and no other launch of the workspace is in flight (the file header states the rule).
//
// Called from the three places a launch sees its container end: the normal-exit teardown
// (teardownAfterExit), the signal arm (runContainer's onTerminate) and a runtime that never
// started (runContainer's runErr branch). Each calls it AFTER the launch's own workspace lock
// is released, or the non-blocking take below would find this process holding it.
//
// skeleton is the per-jail home skeleton THIS launch built, or "" (an attach, Apple Container,
// or a launch that built none). On the same known-gone evidence it goes too (OQ-BH16,
// docs/reference/jail-home.md#why-the-home-root-is-a-read-only-skeleton-with-symlink-hatches): this launch is the only one that knows its name, and
// the one container that could hold it is gone. That is not the edit of a live skeleton the
// design's rule 2 forbids. A skeleton this declines to remove stays for the reaper, which then
// holds only launches that died with no teardown at all (SIGKILL, OOM).
//
// THE PACK TREE the container booted from goes on the same evidence, and for the same reasons
// (packtree.go, OQ-PK2 (c)): it is this launch's own (Options.packTree), handed to the container
// just before it started (Options.packTreeHeld), and no other launch binds it. The live-tree
// record goes with it only while it still names this tree, since a launch that restarted the
// jail has written its own.
func (o *Options) forgetGoneContainer(cname, rt, skeleton string) {
	o.forgetGoneContainerWithProbe(cname, rt, skeleton, nil, containerProbeResult{})
}

func (o *Options) forgetGoneContainerWithProbe(cname, rt, skeleton string, heldLock *workspaceLock, probe containerProbeResult) {
	tree := ""
	if o.packTreeHeld {
		tree = o.packTree
	}
	o.forgetGoneWithProbe(cname, rt, skeleton, tree, heldLock, probe)
}

// forgetGone is forgetGoneContainer with the pack tree named, "" for none: the launch guard's
// teardown runs it on the arm's goroutine, which must not read packTree or packTreeHeld, the
// launch goroutine's own (launchguard.go).
func (o *Options) forgetGone(cname, rt, skeleton, tree string) {
	o.forgetGoneWithProbe(cname, rt, skeleton, tree, nil, containerProbeResult{})
}

func (o *Options) forgetGoneWithProbe(cname, rt, skeleton, tree string, heldLock *workspaceLock, probe containerProbeResult) {
	if cname == "" {
		if heldLock != nil {
			heldLock.Close()
		}
		return
	}
	lock := heldLock
	if lock == nil {
		var ok bool
		lock, ok = tryWorkspaceLock(cname)
		if !ok {
			return
		}
		// Only reuse a probe taken under the same unbroken workspace lock.
		probe = containerProbeResult{}
	}
	defer lock.Close()
	// Each step below is its own sub-span of shutdown.clear_tracking, so a slow quit names the
	// step that was slow (docs/reference/perf-logging.md#the-shutdown-path).
	sp := o.Perf.Span("shutdown.clear_tracking.probe")
	id, known := probe.id, probe.known
	if !probe.probed {
		id, known = o.probeExistingContainer(cname, rt, trackingProbeTimeout)
	}
	sp.End()
	if !known || id != "" {
		return
	}
	o.releaseGoneMCPCallbacks(cname, rt)
	runtime.CleanupContainerTracking(cname)
	o.removePreparedHTTPGenerations(cname)
	// The skeleton, the pack tree and the tree's per-launch copies are MOVED aside and deleted
	// by a detached remover, never here: the copies alone can be thousands of files, and this
	// is the teardown the user's prompt waits on (discardremoval.go). The path guards are the
	// inline removals' own: a direct child of this cname's roots, never anything else.
	sp = o.Perf.Span("shutdown.clear_tracking.discard")
	o.discardGoneTrees(cname, skeleton, tree)
	sp.End()
	sp = o.Perf.Span("shutdown.clear_tracking.credentials")
	o.forgetGoneCredentials(cname, rt)
	sp.End()
}

// forgetGoneCredentials takes away the credential files a jail's entries left once its container
// is known gone (forgetGone's tri-state, under its workspace lock): the jail's --with-credentials
// grant file, the host copy and the one in its home (removeJailGrantFiles, ES-D37), and every
// per-agent env file (ES-D38). Those files carry provider keys, and a stale one, such as the
// launch-time value of a key rotated since that an attach's agent file names as the value it
// overrides (ES-D36), would otherwise outlive the jail until the workspace's next entry. The next
// entry writes what it composes, so nothing is lost. Only for this workspace's own jail: forgetGone
// is asked about cname, and the files are this Options' workspace's.
func (o *Options) forgetGoneCredentials(cname, rt string) {
	if o.Workspace == "" || o.jailName() != cname {
		return
	}
	wsState := o.homeDir()
	removeJailGrantFiles(cname, rt, wsState)
	clearAgentEnvFiles(wsState, rt)
}

// tryWorkspaceLock takes cname's workspace lock (the file acquireWorkspaceLock blocks on)
// WITHOUT waiting, and reports whether it got it. Any failure, contention or otherwise, is
// "not taken": the caller then leaves alone whatever the lock would have protected.
func tryWorkspaceLock(cname string) (*workspaceLock, bool) {
	lockDir := filepath.Join(paths.GlobalStorage(), "locks")
	if err := os.MkdirAll(lockDir, 0o755); err != nil {
		return nil, false
	}
	f, err := os.OpenFile(filepath.Join(lockDir, cname+".lock"), os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, false
	}
	if err := flockSyscall(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		return nil, false
	}
	return &workspaceLock{f: f}, true
}
