package mcpauthdaemon

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/mcpauth"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

const (
	syncInterval       = 30 * time.Second
	staleShareAge      = 10 * time.Minute
	initialPropBackoff = 1 * time.Second
	maxPropBackoff     = 60 * time.Second
)

type watchTarget struct {
	dir  string
	file string
}

type replicaWatcher interface {
	events() <-chan struct{}
	close() error
}

type noopWatcher struct{}

func (noopWatcher) events() <-chan struct{} { return nil }
func (noopWatcher) close() error            { return nil }

type propRetry struct {
	backoff     time.Duration
	nextAttempt time.Time
	logged      bool
}

func (b *broker) now() time.Time {
	if b.syncNow != nil {
		return b.syncNow()
	}
	return time.Now()
}

func (b *broker) syncTicker() (<-chan time.Time, func()) {
	if b.newSyncTicks != nil {
		return b.newSyncTicks()
	}
	t := time.NewTicker(syncInterval)
	return t.C, t.Stop
}

func (b *broker) retryTimer(d time.Duration) (<-chan time.Time, func()) {
	if b.newRetryTimer != nil {
		return b.newRetryTimer(d)
	}
	t := time.NewTimer(d)
	return t.C, func() { t.Stop() }
}

func (b *broker) effectivePropLockWait() time.Duration {
	if b.propLockWait > 0 {
		return b.propLockWait
	}
	return lockWait
}

func (b *broker) logSync(msg string) {
	if b.syncLog != nil {
		b.syncLog(msg)
		return
	}
	fmt.Fprintln(os.Stderr, "mcp-auth-broker:", msg)
}

func (b *broker) notifySyncPass() {
	if b.afterSyncPass != nil {
		b.afterSyncPass()
	}
}

func (b *broker) replicaStoreDir(replica mcpauth.Replica) (string, string, error) {
	roots, err := b.replicaRoots(replica)
	if err != nil {
		return "", "", err
	}
	defer roots.close()
	base := filepath.Join(paths.WorkspaceStateDir(b.share.Workspace), b.share.HomeRel(), replica.Root[1])
	if roots.unifiedRoot != nil && roots.storeRoot == roots.unifiedRoot {
		unifiedDir := path.Dir(filepath.ToSlash(replica.Decl.Store))
		base = filepath.Join(paths.UnifiedHome(b.share.Workspace), unifiedDir)
	}
	sub := filepath.Dir(filepath.FromSlash(filepath.ToSlash(replica.Store)))
	if sub != "." {
		base = filepath.Join(base, sub)
	}
	return base, filepath.Base(replica.Store), nil
}

func (b *broker) runSync(stop <-chan struct{}) {
	var targets []watchTarget
	for _, replica := range b.share.Replicas {
		if len(replica.Shared) == 0 || replica.Lock.Protocol == "none" {
			continue
		}
		dir, file, err := b.replicaStoreDir(replica)
		if err != nil {
			b.logSync("watch setup skipped for " + replica.Pack + ": " + err.Error())
			continue
		}
		targets = append(targets, watchTarget{dir: dir, file: file})
	}
	if len(targets) == 0 {
		return
	}
	watcher, err := newReplicaWatcher(targets)
	if err != nil {
		b.logSync("directory watch unavailable, using 30s poll floor: " + err.Error())
		watcher = noopWatcher{}
	}
	defer func() { _ = watcher.close() }()
	if b.onWatchReady != nil {
		b.onWatchReady()
	}

	ticks, stopTicks := b.syncTicker()
	defer stopTicks()

	retries := make(map[string]*propRetry)
	var retryCh <-chan time.Time
	var stopRetry func()
	armRetry := func() {
		if stopRetry != nil {
			stopRetry()
			stopRetry = nil
			retryCh = nil
		}
		var earliest time.Time
		for _, r := range retries {
			if earliest.IsZero() || r.nextAttempt.Before(earliest) {
				earliest = r.nextAttempt
			}
		}
		if earliest.IsZero() {
			return
		}
		delay := max(earliest.Sub(b.now()), 0)
		retryCh, stopRetry = b.retryTimer(delay)
	}
	defer func() {
		if stopRetry != nil {
			stopRetry()
		}
	}()

	for {
		select {
		case <-stop:
			return
		case <-watcher.events():
			b.syncOnce(retries, true)
			armRetry()
			b.notifySyncPass()
		case <-ticks:
			b.syncOnce(retries, false)
			armRetry()
			b.notifySyncPass()
		case <-retryCh:
			b.propagate(b.now(), retries, false)
			armRetry()
			b.notifySyncPass()
		}
	}
}

func (b *broker) syncOnce(retries map[string]*propRetry, fromWatch bool) {
	events, err := b.observeEvents(true, false)
	if err != nil {
		b.logSync("observe: " + err.Error())
	}
	changed := false
	for _, e := range events {
		if e.Action == "adopt" || e.Action == "sign-out" {
			changed = true
			break
		}
	}
	if changed {
		b.propagate(b.now(), retries, true)
		return
	}
	if !fromWatch {
		if err := b.syncSeed(); err != nil {
			b.logSync("sync seed: " + err.Error())
		}
		if len(retries) > 0 {
			b.propagate(b.now(), retries, false)
		}
	}
}

func (b *broker) syncSeed() error {
	for _, replica := range b.share.Replicas {
		if len(replica.Shared) == 0 || replica.Lock.Protocol == "none" {
			continue
		}
		if err := b.canonicalFor(replica).WithReadLock(func(file *mcpauth.CanonicalFile) error {
			return b.seedReplicaWithOptions(file, replica, b.effectivePropLockWait(), false, false)
		}); err != nil {
			return err
		}
	}
	return nil
}

func checkReplicaLiveness(replicasRoot *os.Root, lockName string) (bool, error) {
	lockFile, err := paths.OpenRegularFileBeneath(replicasRoot, lockName)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer lockFile.Close()
	err = syscall.Flock(int(lockFile.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if err == nil {
		_ = syscall.Flock(int(lockFile.Fd()), syscall.LOCK_UN)
		return false, nil
	}
	if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
		return true, nil
	}
	return false, err
}

// removeStaleShare deletes a free-lock share older than staleShareAge. It holds the replica's
// liveness lock across the written_at re-read and the removal, so a daemon starting in between
// either keeps its share (fresh on re-read) or waits on the lock. The .lock file stays in place:
// unlinking it would let two daemons lock different inodes of the same name.
func removeStaleShare(replicasRoot *os.Root, shareName, lockName string, now time.Time) {
	// Open as the daemon does (creating it when absent): a free lock is a missing or unlocked file.
	lockFile, err := paths.OpenLockFileBeneath(replicasRoot, lockName)
	if err != nil {
		return
	}
	defer lockFile.Close()
	if err := syscall.Flock(int(lockFile.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return
	}
	defer func() { _ = syscall.Flock(int(lockFile.Fd()), syscall.LOCK_UN) }()
	data, err := paths.ReadRegularFileBeneath(replicasRoot, shareName)
	if err != nil {
		return
	}
	share, err := mcpauth.DecodeShare(data)
	if err != nil || now.Sub(share.WrittenAt) <= staleShareAge {
		return
	}
	_ = replicasRoot.Remove(shareName)
}

// replicaLockAttempts bounds how often a starting daemon retries its liveness lock while a
// sibling's instantaneous probe (checkReplicaLiveness) holds it. A genuinely live owner still
// refuses after the bound, so the wait is short and counted, not timed.
const replicaLockAttempts = 50

var (
	replicaLockStep  = 20 * time.Millisecond
	replicaLockSleep = time.Sleep
)

// acquireLiveOwnerLock takes the replica's liveness lock exclusively, retrying on EWOULDBLOCK
// for at most replicaLockAttempts tries so a sibling's brief probe does not refuse a launch.
func acquireLiveOwnerLock(fd uintptr) error {
	for attempt := 1; ; attempt++ {
		err := syscall.Flock(int(fd), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EAGAIN) {
			return err
		}
		if attempt >= replicaLockAttempts {
			return err
		}
		replicaLockSleep(replicaLockStep)
	}
}

func (b *broker) propagate(now time.Time, retries map[string]*propRetry, forceAll bool) {
	replicasDir := filepath.Join(b.canonical.Dir, "replicas")
	replicasRoot, err := paths.OpenStateDirRoot(replicasDir)
	if err != nil {
		return
	}
	defer replicasRoot.Close()

	entries, err := os.ReadDir(replicasDir)
	if err != nil {
		return
	}

	seenTargets := make(map[string]bool)
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		if b.share.Jail != "" && entry.Name() == b.share.Jail+".json" {
			continue
		}
		jail := strings.TrimSuffix(entry.Name(), ".json")
		lockName := jail + ".lock"
		live, lockErr := checkReplicaLiveness(replicasRoot, lockName)
		if lockErr != nil {
			continue
		}

		data, readErr := paths.ReadRegularFileBeneath(replicasRoot, entry.Name())
		if readErr != nil {
			continue
		}
		otherShare, decErr := mcpauth.DecodeShare(data)
		if decErr != nil {
			continue
		}
		if otherShare.Jail == b.share.Jail {
			continue
		}

		if !live {
			if now.Sub(otherShare.WrittenAt) > staleShareAge {
				removeStaleShare(replicasRoot, entry.Name(), lockName, now)
			}
			continue
		}

		for _, replica := range otherShare.Replicas {
			if len(replica.Shared) == 0 || replica.Lock.Protocol == "none" {
				continue
			}
			targetKey := otherShare.Jail + "|" + replica.Pack
			seenTargets[targetKey] = true
			if !forceAll {
				if r := retries[targetKey]; r != nil && now.Before(r.nextAttempt) {
					continue
				}
			}
			scripts := make(map[string]string, len(b.scripts)+1)
			for k, v := range b.scripts {
				scripts[k] = v
			}
			if scripts[replica.Pack] == "" {
				if scriptBytes, readScriptErr := os.ReadFile(replica.DeriveFile); readScriptErr == nil {
					scripts[replica.Pack] = string(scriptBytes)
				}
			}
			sibling := broker{
				share:     otherShare,
				canonical: b.canonical,
				audit:     b.audit,
				scripts:   scripts,
				warn:      b.warn,
			}
			wait := b.effectivePropLockWait()
			propErr := b.canonicalFor(replica).WithReadLock(func(file *mcpauth.CanonicalFile) error {
				return sibling.seedReplicaWithOptions(file, replica, wait, false, false)
			})
			if propErr == nil {
				delete(retries, targetKey)
				continue
			}
			if errors.Is(propErr, mcpauth.ErrStoreBusy) {
				r := retries[targetKey]
				if r == nil {
					r = &propRetry{backoff: initialPropBackoff}
					retries[targetKey] = r
				} else {
					r.backoff = min(r.backoff*2, maxPropBackoff)
				}
				r.nextAttempt = b.now().Add(r.backoff)
				if !r.logged {
					r.logged = true
					b.logSync(fmt.Sprintf("%s (%s): replica store lock busy; retrying in %s", otherShare.Jail, replica.Pack, r.backoff))
				}
				continue
			}
			b.logSync(fmt.Sprintf("%s (%s): propagation failed: %v", otherShare.Jail, replica.Pack, propErr))
		}
	}

	for key := range retries {
		if !seenTargets[key] {
			delete(retries, key)
		}
	}
}
