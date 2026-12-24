package run

import (
	"fmt"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// A host launch whose lockfile pins a git pack at a commit whose checkout is gone restores that
// checkout under the mirror lock and loads the config again: the race where the lock advanced before
// trees/<commit> finished. The same error from an in-jail launch is left to fail, because a jail
// writes nothing into the host's pack store.
func TestHostLaunchRestoresTheLockedCheckoutThatIsNotCheckedOut(t *testing.T) {
	packHome(t)
	repo := refreshGitRepo(t)
	source := "git+file://" + repo + "?ref=main"
	addr, err := packsrc.Parse(source)
	if err != nil {
		t.Fatal(err)
	}
	store := &packsrc.Store{Dir: paths.PacksDir()}
	commit, err := store.Sync(addr)
	if err != nil {
		t.Fatal(err)
	}
	lock := &packsrc.Lock{}
	lock.Set(packsrc.LockEntry{Name: "gp", Source: source, Commit: commit, Ref: "main"})
	if err := lock.Save(packsrc.LockPath(paths.UserConfigPath())); err != nil {
		t.Fatal(err)
	}
	notCheckedOut := &config.PackResolveError{Name: "gp",
		Err: fmt.Errorf("%w: commit %s", packsrc.ErrNotCheckedOut, commit[:8])}

	o := &Options{}
	if !o.materializeLockedPackTree(notCheckedOut) {
		t.Fatal("a host launch did not restore a locked checkout that is not checked out")
	}
	if !store.TreeComplete(addr, commit) {
		t.Fatal("the locked checkout is still missing after the host repair")
	}

	inJail := &Options{IsMacOS: false, PathExists: func(string) bool { return true }}
	if inJail.materializeLockedPackTree(notCheckedOut) {
		t.Fatal("an in-jail launch wrote a locked checkout into the host pack store")
	}
}
