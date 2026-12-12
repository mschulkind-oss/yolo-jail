package hostlease

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

// TestBusyReportsAHeldSharedLeaseAndReleasesWithIt pins the EWOULDBLOCK contract: a held shared
// lease makes the non-blocking exclusive probe fail, and closing it frees the version.
func TestBusyReportsAHeldSharedLeaseAndReleasesWithIt(t *testing.T) {
	dir := t.TempDir()
	if busy, known := Busy(dir); busy || !known || Has(dir) {
		t.Fatalf("a legacy dir: busy=%v known=%v has=%v; want free, known, no lease file", busy, known, Has(dir))
	}
	l, err := Acquire(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !Has(dir) {
		t.Fatal("Acquire left no lease file")
	}
	if busy, known := Busy(dir); !busy || !known {
		t.Fatalf("held lease: busy=%v known=%v; want busy", busy, known)
	}
	// A second shared holder keeps it busy after the first lets go.
	l2, err := Acquire(dir)
	if err != nil {
		t.Fatal(err)
	}
	_ = l.Close()
	if busy, _ := Busy(dir); !busy {
		t.Fatal("one holder closed but another still holds the lease: want busy")
	}
	_ = l2.Close()
	if busy, known := Busy(dir); busy || !known {
		t.Fatalf("released: busy=%v known=%v; want free", busy, known)
	}
}

// TestKeepAcrossExecClearsCloseOnExec pins what makes the lease outlive the exec: the descriptor
// is inheritable only after KeepAcrossExec.
func TestKeepAcrossExecClearsCloseOnExec(t *testing.T) {
	dir := t.TempDir()
	if err := Create(dir); err != nil {
		t.Fatal(err)
	}
	l, err := Acquire(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	flags := func() int {
		v, err := unix.FcntlInt(l.f.Fd(), unix.F_GETFD, 0)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	if flags()&unix.FD_CLOEXEC == 0 {
		t.Fatal("a fresh lease must be close-on-exec")
	}
	if err := (Leases{l}).KeepAcrossExec(); err != nil {
		t.Fatal(err)
	}
	if flags()&unix.FD_CLOEXEC != 0 {
		t.Fatal("KeepAcrossExec left close-on-exec set; the exec'd program would drop the lease")
	}
}

// TestBusyDeclinesWhenTheLeaseCannotBeRead pins fail-closed: an unreadable lease is "unknown".
func TestBusyDeclinesWhenTheLeaseCannotBeRead(t *testing.T) {
	dir := t.TempDir()
	// A directory where the lease file belongs cannot be flocked read-write.
	if err := os.Mkdir(filepath.Join(dir, FileName), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, known := Busy(dir); known {
		t.Fatal("an unopenable lease must be reported unknown")
	}
}
