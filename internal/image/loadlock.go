package image

// loadlock.go COALESCES CONCURRENT LOADS OF ONE IMAGE IDENTITY ON ONE MACHINE
// (docs/design/host-launch-coalescing.md, HLC-D2).
//
// copylock.go serialises the store WRITE, which is too late: N launches that
// start together with the same image identity each ran `image.nix_build` and
// `image.copier_build` before reaching it. This lock is taken on the MISS path
// of AutoLoadImage, keyed by the launch's exact image identity, so the first
// launch builds and delivers and every peer waits, re-checks, and finds the
// image already there. A DIFFERENT identity hashes to a different file and does
// not queue; the image-copy lock still orders their store writes.
//
// Fail-open like every lock here: any error degrades to an unserialised launch,
// which is slow and never wrong. A failed leader releases the lock on return and
// writes no tag or record, so the next waiter retries the build itself.

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"syscall"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// ImageLoadLockPath is the per-identity lock for identityKey, under the same
// machine-wide `locks/` directory as the image-copy lock.
func ImageLoadLockPath(identityKey string) string {
	sum := sha256.Sum256([]byte(identityKey))
	return filepath.Join(paths.GlobalStorage(), "locks", "image-load-"+hex.EncodeToString(sum[:])[:16]+".lock")
}

// loadFlockSyscall is syscall.Flock behind a var so the degraded path is
// reachable from a test.
var loadFlockSyscall = syscall.Flock

// lockImageLoad takes the lock at lockPath, blocking until free, and returns an
// idempotent, never-nil release. `waiting` and `warn` are separate seams for the
// reason copyLockNotices gives: a wait is not a warning.
func lockImageLoad(lockPath string, notices copyLockNotices) func() {
	notify := func(fn func(string), msg string) {
		if fn != nil {
			fn(msg)
		}
	}
	const degraded = "; concurrent launches of this image on this machine are not coalesced"
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
		notify(notices.warn, "could not create the lock directory ("+err.Error()+")"+degraded)
		return func() {}
	}
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		notify(notices.warn, "could not open the image-load lock ("+err.Error()+")"+degraded)
		return func() {}
	}
	fd := int(f.Fd())
	if err := loadFlockSyscall(fd, syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
			notify(notices.waiting, "Waiting for another launch to finish loading this image "+
				"(lock "+filepath.Base(lockPath)+")...")
		}
		if err := loadFlockSyscall(fd, syscall.LOCK_EX); err != nil {
			notify(notices.warn, "could not acquire the image-load lock ("+err.Error()+
				"); this launch may build an image another launch is already building")
			_ = f.Close()
			return func() {}
		}
	}
	var once sync.Once
	return func() { once.Do(func() { _ = f.Close() }) }
}
