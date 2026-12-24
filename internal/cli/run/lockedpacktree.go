package run

import (
	"errors"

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
