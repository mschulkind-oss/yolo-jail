package run

import (
	"bytes"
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

func TestMaterializeMissingPackCheckouts(t *testing.T) {
	home := hostRefreshEnv(t)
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
	if store.TreeComplete(addr, commit) {
		t.Fatal("Sync unexpectedly materialized the checkout tree before the test")
	}
	staleGitPackUserConfig(t, home, repo)
	lock := &packsrc.Lock{}
	lock.Set(packsrc.LockEntry{Name: "gp", Source: source, Commit: commit, Ref: "main"})
	if err := lock.Save(packsrc.LockPath(paths.UserConfigPath())); err != nil {
		t.Fatal(err)
	}

	dry := &Options{DryRun: true}
	if dry.materializeMissingPackCheckouts() {
		t.Fatal("a dry-run launch materialized a missing pack checkout")
	}
	if store.TreeComplete(addr, commit) {
		t.Fatal("a dry-run launch wrote a tree into the pack store")
	}

	inJail := &Options{IsMacOS: false, PathExists: func(string) bool { return true }}
	if inJail.materializeMissingPackCheckouts() {
		t.Fatal("an in-jail launch materialized a missing pack checkout")
	}
	if store.TreeComplete(addr, commit) {
		t.Fatal("an in-jail launch wrote a tree into the pack store")
	}

	o := &Options{}
	if !o.materializeMissingPackCheckouts() {
		t.Fatal("a host launch did not repair a missing fetched pack checkout")
	}
	if !store.TreeComplete(addr, commit) {
		t.Fatal("the fetched pack checkout is still missing after materializeMissingPackCheckouts")
	}
}

func TestValidateLoadedConfigRepairsMissingPackCheckoutWhenAlreadyRefreshed(t *testing.T) {
	home := hostRefreshEnv(t)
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
	staleGitPackUserConfig(t, home, repo)
	lock := &packsrc.Lock{}
	lock.Set(packsrc.LockEntry{Name: "gp", Source: source, Commit: commit, Ref: "main"})
	if err := lock.Save(packsrc.LockPath(paths.UserConfigPath())); err != nil {
		t.Fatal(err)
	}

	ws := t.TempDir()
	var stderr bytes.Buffer
	o := hostRunOptions(ws, &stderr)
	o.packsRefreshed = true
	if _, ok := o.loadAndValidateConfig(); !ok {
		t.Fatalf("validateLoadedConfig did not repair missing pack checkout:\n%s", stderr.String())
	}
	if !store.TreeComplete(addr, commit) {
		t.Fatal("the missing pack checkout was not materialized during validateLoadedConfig")
	}
}
