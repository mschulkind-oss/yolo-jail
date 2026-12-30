package run

import (
	"errors"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// materializeLockedPackTree is the host launch's repair for a pack the lockfile pins whose checkout
// is missing from the pack store (ErrNotCheckedOut, the read-only resolution's answer). It checks the
// pinned commit out under the mirror lock, which the read-only resolution never writes. It reports
// whether a checkout was written, so the caller loads the config again. Inside a jail, and for any
// other error, it writes nothing and reports false.
func (o *Options) materializeLockedPackTree(err error) bool {
	if err == nil || o.inContainer() || !errors.Is(err, packsrc.ErrNotCheckedOut) {
		return false
	}
	var pack *config.PackResolveError
	if !errors.As(err, &pack) {
		return false
	}
	lock, lerr := packsrc.LoadLock(packsrc.LockPath(paths.UserConfigPath()))
	if lerr != nil {
		return false
	}
	pin, ok := lock.Get(pack.Name)
	if !ok || pin.Commit == "" {
		return false
	}
	addr, perr := packsrc.Parse(pin.Source)
	if perr != nil {
		return false
	}
	store := &packsrc.Store{Dir: paths.PacksDir()}
	if _, merr := store.MaterializeLocked(addr, pin.Commit, func(string) {}); merr != nil {
		return false
	}
	return true
}

// checkHasUncheckedOutPack reports whether a configCheck failed because at least one fetched pack's
// commit is in the mirror or lockfile but not checked out in the pack store.
func checkHasUncheckedOutPack(check configCheck) bool {
	for _, msg := range check.errors {
		if strings.Contains(msg, "is not checked out in the pack store") {
			return true
		}
	}
	return false
}

// materializeMissingPackCheckouts is the host launch's repair for fetched git packs whose read-only
// config validation failed with ErrNotCheckedOut (e.g. a concurrent launch updated the mirror or
// lockfile before finishing checkout). It materializes each missing checkout under the mirror lock
// and reports whether any checkout was written. Inside a jail and on dry-run launches, it writes
// nothing and reports false.
func (o *Options) materializeMissingPackCheckouts() bool {
	if o.inContainer() || o.DryRun {
		return false
	}
	entries, err := config.LoadPacks(func(string) {})
	if err != nil {
		return false
	}
	var lock *packsrc.Lock
	lockLoaded := false
	loadLock := func() *packsrc.Lock {
		if !lockLoaded {
			lockLoaded = true
			if l, lerr := packsrc.LoadLock(packsrc.LockPath(paths.UserConfigPath())); lerr == nil {
				lock = l
			}
		}
		return lock
	}
	store := &packsrc.Store{Dir: paths.PacksDir()}
	repaired := false
	for _, e := range entries {
		if !isFetchedGitPack(e) {
			continue
		}
		_, rerr := config.ResolvePack(e, config.ResolvePackSpec{ReadOnlyStore: true})
		if rerr == nil || !errors.Is(rerr, packsrc.ErrNotCheckedOut) {
			continue
		}
		addr, perr := e.PackAddress()
		if perr != nil || addr.IsLocal() {
			continue
		}
		var commit string
		if addr.Ref != "" {
			if commits, cerr := store.ExistingCommits([]packsrc.Addr{addr}); cerr == nil && len(commits) > 0 {
				commit = commits[0]
			}
		}
		if commit == "" {
			if l := loadLock(); l != nil {
				pin, ok := l.Get(e.Name)
				if !ok {
					pin, ok = l.BySource(e.Source)
				}
				if ok && pin.Commit != "" && pin.Source == e.Source {
					commit = pin.Commit
				}
			}
		}
		if commit == "" {
			continue
		}
		if _, merr := store.MaterializeLocked(addr, commit, func(string) {}); merr == nil {
			repaired = true
		}
	}
	return repaired
}
