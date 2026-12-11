package image

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
)

func TestImageLoadLockPathIsPerIdentityUnderLocks(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	a, b := ImageLoadLockPath("key-a"), ImageLoadLockPath("key-b")
	if a == b {
		t.Fatalf("distinct identities share one lock file: %s", a)
	}
	if a != ImageLoadLockPath("key-a") {
		t.Errorf("the path is not stable for one identity")
	}
	if !regexp.MustCompile(`^image-load-[0-9a-f]{16}\.lock$`).MatchString(filepath.Base(a)) {
		t.Errorf("unexpected lock name %q", filepath.Base(a))
	}
	if filepath.Base(filepath.Dir(a)) != "locks" || filepath.Dir(a) != filepath.Dir(ImageCopyLockPath()) {
		t.Errorf("%s is not beside the image-copy lock", a)
	}
}

func TestImageLoadLockWaitsAndAnnouncesOnContention(t *testing.T) {
	path := filepath.Join(t.TempDir(), "locks", "l.lock")
	first := lockImageLoad(path, copyLockNotices{
		waiting: func(string) { t.Error("an uncontended lock announced a wait") },
		warn:    func(s string) { t.Errorf("unexpected warning: %s", s) },
	})
	waiting := make(chan string, 1)
	acquired := make(chan struct{})
	go func() {
		second := lockImageLoad(path, copyLockNotices{waiting: func(s string) { waiting <- s }})
		close(acquired)
		second()
	}()
	msg := <-waiting
	if !strings.Contains(msg, "Waiting for another launch") {
		t.Errorf("wait notice = %q", msg)
	}
	select {
	case <-acquired:
		t.Fatal("the second launch acquired a lock the first still holds")
	default:
	}
	first()
	first() // idempotent
	<-acquired
}

func TestImageLoadLocksOfDistinctIdentitiesDoNotContend(t *testing.T) {
	dir := t.TempDir()
	hold := lockImageLoad(filepath.Join(dir, "a.lock"), copyLockNotices{})
	defer hold()
	other := lockImageLoad(filepath.Join(dir, "b.lock"), copyLockNotices{
		waiting: func(string) { t.Error("a different identity queued behind this one") },
	})
	other()
}

func TestImageLoadLockDegradesToNoOpOnFlockError(t *testing.T) {
	orig := loadFlockSyscall
	t.Cleanup(func() { loadFlockSyscall = orig })
	loadFlockSyscall = func(int, int) error { return errors.New("flock unsupported") }
	var warned, waited bool
	unlock := lockImageLoad(filepath.Join(t.TempDir(), "l.lock"), copyLockNotices{
		waiting: func(string) { waited = true },
		warn:    func(s string) { warned = strings.Contains(s, "flock unsupported") },
	})
	if unlock == nil {
		t.Fatal("degraded lock returned a nil release")
	}
	unlock()
	if !warned || waited {
		t.Errorf("warned=%v waited=%v; want a warning and no wait notice", warned, waited)
	}

	loadFlockSyscall = func(int, int) error { return syscall.EWOULDBLOCK } // never acquirable
	warned = false
	lockImageLoad(filepath.Join(t.TempDir(), "m.lock"), copyLockNotices{
		waiting: func(string) { waited = true },
		warn:    func(string) { warned = true },
	})()
	if !waited || !warned {
		t.Errorf("contended-then-failing: waited=%v warned=%v", waited, warned)
	}
}

func TestImageLoadLockWarnsWhenDirectoryIsUnusable(t *testing.T) {
	dir := t.TempDir()
	blocker := filepath.Join(dir, "file")
	if err := writeFile(blocker); err != nil {
		t.Fatal(err)
	}
	var warned bool
	unlock := lockImageLoad(filepath.Join(blocker, "locks", "l.lock"), copyLockNotices{warn: func(string) { warned = true }})
	unlock()
	if !warned {
		t.Error("an unusable lock directory was not reported")
	}
}

func writeFile(p string) error { return os.WriteFile(p, []byte("x"), 0o644) }
