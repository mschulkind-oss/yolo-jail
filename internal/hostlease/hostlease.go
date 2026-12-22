// Package hostlease is the per-version liveness lease of the host snapshot stores
// (docs/reference/bounded-pack-and-snapshot-gc/host-snapshots-and-staging.md#host-snapshot-leases-host-floorprograms-and-host-trees;
// decision docs/reference/bounded-pack-and-snapshot-gc/README.md#BGC-D2): a `.lease` file inside each version
// directory of host-floor/programs/<bin>/ and host-trees/<slug>/, on which `yolo host -- <cmd>`
// holds a shared flock for the program's life.
//
// The lock rides a file descriptor the exec inherits (KeepAcrossExec clears close-on-exec), so the
// kernel holds it until the last process holding the descriptor exits, and a SIGKILL releases it.
// A reclaimer asks Busy: a non-blocking exclusive attempt that fails with EWOULDBLOCK exactly when a
// host session is running on the version. A version directory with no `.lease` file predates the
// lease; nothing can be said about its liveness, so Busy reports it as unleased and an automatic
// reclaimer keeps it (Has).
package hostlease

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/unix"
)

// FileName is the lease file inside a version directory.
const FileName = ".lease"

// Lease is a held shared lock on one version directory.
type Lease struct{ f *os.File }

// Create makes the version directory's lease file, so the version counts as leased from the day it
// is materialized. Idempotent.
func Create(versionDir string) error {
	f, err := os.OpenFile(filepath.Join(versionDir, FileName), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	return f.Close()
}

// Has reports whether versionDir carries a lease file (a post-lease materialization).
func Has(versionDir string) bool {
	_, err := os.Stat(filepath.Join(versionDir, FileName))
	return err == nil
}

// Acquire takes a shared lock on versionDir's lease file, creating the file when a version from
// before the lease lacks one. The lock is the caller's until Close, or, after KeepAcrossExec and an
// exec, the program's.
func Acquire(versionDir string) (*Lease, error) {
	f, err := os.OpenFile(filepath.Join(versionDir, FileName), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_SH); err != nil {
		_ = f.Close()
		return nil, err
	}
	return &Lease{f: f}, nil
}

// KeepAcrossExec clears close-on-exec on the lease's descriptor so a program this process execs
// holds the lock for its life. Go opens every file close-on-exec, so without this the lock would
// end at the exec. nil-safe.
func (l *Lease) KeepAcrossExec() error {
	if l == nil || l.f == nil {
		return nil
	}
	_, err := unix.FcntlInt(l.f.Fd(), unix.F_SETFD, 0)
	return err
}

// Close releases the lease. nil-safe and idempotent.
func (l *Lease) Close() error {
	if l == nil || l.f == nil {
		return nil
	}
	err := l.f.Close()
	l.f = nil
	return err
}

// Leases is the set a launch holds: the floor's version and each linked tree version.
type Leases []*Lease

// KeepAcrossExec hands every lease to the exec'd program.
func (ls Leases) KeepAcrossExec() error {
	var first error
	for _, l := range ls {
		if err := l.KeepAcrossExec(); err != nil && first == nil {
			first = err
		}
	}
	return first
}

// Close releases every lease.
func (ls Leases) Close() {
	for _, l := range ls {
		_ = l.Close()
	}
}

// Busy reports whether a live holder has versionDir leased: a non-blocking exclusive attempt that
// finds the shared lock taken (EWOULDBLOCK). known is false when the answer could not be had (the
// file is unreadable for a reason other than absence); a caller keeps the version then. A missing
// lease file is not busy and is known: the caller learns it is legacy from Has.
func Busy(versionDir string) (busy, known bool) {
	f, err := os.OpenFile(filepath.Join(versionDir, FileName), os.O_RDWR, 0)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return false, true
		}
		return false, false
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return true, true
		}
		return false, false
	}
	_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	return false, true
}
