package prune

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// tcNow is the fixed clock every shared-tree-copy test uses.
var tcNow = time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)

// tcCopy makes <root>/<slug>/<name>/ with a tree/ and a lease, stamped as a valid tree-copy/3
// when valid is true, and dates its stamp (or, unstamped, the directory) to age before now.
func tcCopy(t *testing.T, root, slug, name string, valid bool, age time.Duration) string {
	t.Helper()
	dir := filepath.Join(root, slug, name)
	mustMkdir(t, filepath.Join(dir, "tree"))
	mustWrite(t, filepath.Join(dir, "tree", "f"), []byte("payload"))
	mustWrite(t, filepath.Join(dir, "lease"), nil)
	when := tcNow.Add(-age)
	if valid {
		raw, _ := json.Marshal(map[string]string{"format": "tree-copy/3", "key": slug})
		stamp := filepath.Join(dir, "stamp")
		mustWrite(t, stamp, raw)
		backdate(t, stamp, when)
	}
	backdate(t, dir, when)
	return dir
}

// tcTmp makes an unfinished <root>/<slug>/.tmp-<name>/ with a tree/, stamped or not.
func tcTmp(t *testing.T, root, slug, name string, stamped bool, age time.Duration) string {
	t.Helper()
	dir := filepath.Join(root, slug, ".tmp-"+name)
	mustMkdir(t, filepath.Join(dir, "tree"))
	mustWrite(t, filepath.Join(dir, "tree", "f"), []byte("payload"))
	if stamped {
		raw, _ := json.Marshal(map[string]string{"format": "tree-copy/3"})
		mustWrite(t, filepath.Join(dir, "stamp"), raw)
	}
	backdate(t, dir, tcNow.Add(-age))
	return dir
}

// tcHoldLease holds a lease the way a live launch does (a shared flock) for the test's duration.
func tcHoldLease(t *testing.T, dir string) {
	t.Helper()
	f, err := os.OpenFile(filepath.Join(dir, "lease"), os.O_RDONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_SH); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
}

const tcOld = 48 * time.Hour

// TestSharedTreeLeaseHolderHelper is the child process of TestSharedTreeCopiesKeepsLeaseHeldByChild.
// It is not a test on its own: it runs only when the parent sets STC_LEASE_HELPER.
func TestSharedTreeLeaseHolderHelper(t *testing.T) {
	if os.Getenv("STC_LEASE_HELPER") == "" {
		t.Skip("helper process only")
	}
	f, err := os.OpenFile(os.Getenv("STC_LEASE_HELPER"), os.O_RDONLY, 0)
	if err != nil {
		os.Exit(2)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_SH); err != nil {
		os.Exit(3)
	}
	os.Stdout.WriteString("ready\n")
	_, _ = io.Copy(io.Discard, os.Stdin) // hold the lease until the parent closes stdin
}

// TestSharedTreeCopiesKeepsLeaseHeldByChild: a lease held by a separate process, the way a launch
// child holds it, keeps an otherwise reclaimable copy. The child is told ready before the sweep.
func TestSharedTreeCopiesKeepsLeaseHeldByChild(t *testing.T) {
	root := t.TempDir()
	leased := tcCopy(t, root, "slug", "leased", true, tcOld)
	tcCopy(t, root, "slug", "newest", true, time.Hour)

	cmd := exec.Command(os.Args[0], "-test.run=^TestSharedTreeLeaseHolderHelper$")
	cmd.Env = append(os.Environ(), "STC_LEASE_HELPER="+filepath.Join(leased, "lease"))
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stdin.Close(); _ = cmd.Wait() })
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil || strings.TrimSpace(line) != "ready" {
		t.Fatalf("helper did not take the lease: %q %v", line, err)
	}

	got := PruneSharedTreeCopies(root, map[string]bool{}, true, true, tcNow, nil)
	if !exists(leased) {
		t.Fatalf("copy leased by a child process was removed: %+v", got)
	}
	if got.Kept["leased"] != 1 {
		t.Fatalf("Kept = %v, want leased=1", got.Kept)
	}
}

// TestSharedTreeCopiesDeclinesWithoutMountEvidence pins the fail-closed gate: when the live
// mount sources are unknown, nothing is read or deleted.
func TestSharedTreeCopiesDeclinesWithoutMountEvidence(t *testing.T) {
	root := t.TempDir()
	older := tcCopy(t, root, "slug", "old", true, tcOld)
	newest := tcCopy(t, root, "slug", "new", true, time.Hour)
	got := PruneSharedTreeCopies(root, nil, false, true, tcNow, nil)
	if !got.Declined {
		t.Fatal("mountsKnown=false did not decline")
	}
	if got.Removed != 0 || got.Bytes != 0 || len(got.Names) != 0 {
		t.Fatalf("declined sweep reported work: %+v", got)
	}
	if !exists(older) || !exists(newest) {
		t.Fatal("declined sweep deleted a copy")
	}
}

// TestSharedTreeCopiesMissingRootIsEmptyNotDeclined: a machine with no shared root has nothing to
// sweep, and that is an answer, not a decline.
func TestSharedTreeCopiesMissingRootIsEmptyNotDeclined(t *testing.T) {
	got := PruneSharedTreeCopies(filepath.Join(t.TempDir(), "absent"), map[string]bool{}, true, true, tcNow, nil)
	if got.Declined || got.Removed != 0 || got.Bytes != 0 {
		t.Fatalf("missing root = %+v, want empty and not declined", got)
	}
}

// TestSharedTreeCopiesKeepsLiveMountRawAndResolved: a copy a running podman container mounts
// stays, whether the mount source is spelled through a symlink or resolved.
func TestSharedTreeCopiesKeepsLiveMountRawAndResolved(t *testing.T) {
	real, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	// The raw spelling is the symlink; the resolved spelling is the real directory behind it.
	for i, rootSpelling := range []string{link, real} {
		root := filepath.Join(rootSpelling, "tree-copies"+string(rune('a'+i)))
		mounted := tcCopy(t, root, "slug", "mounted", true, tcOld)
		newest := tcCopy(t, root, "slug", "newest", true, time.Hour)
		resolvedRoot := filepath.Join(real, "tree-copies"+string(rune('a'+i)))
		sources := map[string]bool{filepath.Join(resolvedRoot, "slug", "mounted", "tree"): true}
		got := PruneSharedTreeCopies(root, sources, true, true, tcNow, nil)
		if !exists(mounted) {
			t.Fatalf("root %s: mounted copy was removed; got %+v", rootSpelling, got)
		}
		if !exists(newest) {
			t.Fatalf("root %s: newest copy was removed", rootSpelling)
		}
	}
}

// TestSharedTreeCopiesKeepsLeasedCopy: a copy whose lease a live launch holds is kept even when
// it is old, unmounted and superseded.
func TestSharedTreeCopiesKeepsLeasedCopy(t *testing.T) {
	root := t.TempDir()
	leased := tcCopy(t, root, "slug", "leased", true, tcOld)
	tcHoldLease(t, leased)
	tcCopy(t, root, "slug", "newest", true, time.Hour)
	got := PruneSharedTreeCopies(root, map[string]bool{}, true, true, tcNow, nil)
	if !exists(leased) {
		t.Fatalf("leased copy was removed: %+v", got)
	}
	if got.Kept["leased"] != 1 {
		t.Fatalf("Kept = %v, want leased=1", got.Kept)
	}
}

// TestSharedTreeCopiesReclaimsSupersededKeepsNewestValid: per slug the newest valid copy stays
// even when idle; older valid copies go, and the reclaimed copy's name is reported.
func TestSharedTreeCopiesReclaimsSupersededKeepsNewestValid(t *testing.T) {
	root := t.TempDir()
	older := tcCopy(t, root, "slug", "v1", true, 3*time.Hour)
	newest := tcCopy(t, root, "slug", "v2", true, 2*time.Hour)
	got := PruneSharedTreeCopies(root, map[string]bool{}, true, true, tcNow, nil)
	if exists(older) {
		t.Fatal("superseded copy survived")
	}
	if !exists(newest) {
		t.Fatal("newest valid copy was removed while idle")
	}
	if got.Removed != 1 || len(got.Names) != 1 || got.Names[0] != "slug/v1" {
		t.Fatalf("result = %+v, want exactly slug/v1 removed", got)
	}
	if got.Kept["newest"] != 1 {
		t.Fatalf("Kept = %v, want newest=1", got.Kept)
	}
}

// TestSharedTreeCopiesStampedTmpNeverDisplacesPublished pins the election: a stamped .tmp- that is
// newer than the only published copy is a fallback, not a candidate. The published copy stays.
func TestSharedTreeCopiesStampedTmpNeverDisplacesPublished(t *testing.T) {
	root := t.TempDir()
	published := tcCopy(t, root, "slug", "good", true, 3*time.Hour)
	fallback := tcTmp(t, root, "slug", "fallback", true, 2*time.Hour)
	got := PruneSharedTreeCopies(root, map[string]bool{}, true, true, tcNow, nil)
	if !exists(published) {
		t.Fatalf("the only published copy was displaced by a .tmp-: %+v", got)
	}
	if exists(fallback) {
		t.Fatal("old stamped .tmp- survived; it is reclaimable once past grace")
	}
}

// TestSharedTreeCopiesReclaimsCorruptAndStampedTmpAndOldUnstamped pins the reclaim classes: a
// tampered or stamp-less copy, an unmounted stamped .tmp- fallback newer than the published copy,
// an old unstamped .tmp-, and a .reap- leftover all go; a young unstamped .tmp- stays.
func TestSharedTreeCopiesReclaimsCorruptAndStampedTmpAndOldUnstamped(t *testing.T) {
	root := t.TempDir()
	good := tcCopy(t, root, "slug", "good", true, 3*time.Hour)
	corrupt := tcCopy(t, root, "slug", "tampered", false, tcOld)
	badFormat := tcCopy(t, root, "slug", "badformat", true, tcOld)
	mustWrite(t, filepath.Join(badFormat, "stamp"), []byte(`{"format":"tree-copy/2"}`))
	stampedTmp := tcTmp(t, root, "slug", "fallback", true, 2*time.Hour)
	oldTmp := tcTmp(t, root, "slug", "crash", false, tcOld)
	youngTmp := tcTmp(t, root, "slug", "inflight", false, time.Minute)
	reap := filepath.Join(root, "slug", ".reap-leftover")
	mustMkdir(t, filepath.Join(reap, "x"))
	backdate(t, reap, tcNow.Add(-tcOld))

	got := PruneSharedTreeCopies(root, map[string]bool{}, true, true, tcNow, nil)
	for _, gone := range []string{corrupt, badFormat, stampedTmp, oldTmp, reap} {
		if exists(gone) {
			t.Errorf("%s survived", gone)
		}
	}
	if !exists(good) {
		t.Error("the published copy was removed")
	}
	if !exists(youngTmp) {
		t.Error("a young unstamped .tmp- inside grace was removed")
	}
	if got.Removed != 5 {
		t.Fatalf("Removed = %d (%v), want 5", got.Removed, got.Names)
	}
	// Every reclaimed copy went through .reap-*/x and the .reap- directories are gone afterwards.
	entries, _ := os.ReadDir(filepath.Join(root, "slug"))
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".reap-") {
			t.Errorf("a .reap- directory survived the apply: %s", e.Name())
		}
	}
}

// TestSharedTreeCopiesReclaimsReadOnlyTree: a copy the verified tree left read-only still goes,
// and its bytes are counted only because it was actually removed.
func TestSharedTreeCopiesReclaimsReadOnlyTree(t *testing.T) {
	root := t.TempDir()
	tcCopy(t, root, "slug", "newest", true, time.Hour)
	older := tcCopy(t, root, "slug", "v1", true, 3*time.Hour)
	if err := os.Chmod(filepath.Join(older, "tree"), 0o500); err != nil {
		t.Fatal(err)
	}
	got := PruneSharedTreeCopies(root, map[string]bool{}, true, true, tcNow, nil)
	if exists(older) {
		t.Fatalf("read-only superseded copy survived: %+v", got)
	}
	if got.Removed != 1 || got.Bytes == 0 {
		t.Fatalf("result = %+v, want one removed copy with bytes", got)
	}
}

// TestSharedTreeCopiesLockFileSurvives: <slug>.lock is never unlinked, so its inode is the same
// before and after a sweep that reclaims the slug's copies.
func TestSharedTreeCopiesLockFileSurvives(t *testing.T) {
	root := t.TempDir()
	tcCopy(t, root, "slug", "v1", true, 3*time.Hour)
	tcCopy(t, root, "slug", "v2", true, time.Hour)
	lock := filepath.Join(root, "slug.lock")
	mustWrite(t, lock, nil)
	before, err := os.Stat(lock)
	if err != nil {
		t.Fatal(err)
	}
	PruneSharedTreeCopies(root, map[string]bool{}, true, true, tcNow, nil)
	after, err := os.Stat(lock)
	if err != nil {
		t.Fatalf("<slug>.lock was removed: %v", err)
	}
	if !os.SameFile(before, after) {
		t.Fatal("<slug>.lock was replaced by a different inode")
	}
}

// TestSharedTreeCopiesDryRunReportsExactlyAndDeletesNothing: apply=false names and sizes what an
// apply would remove, and leaves the tree whole.
func TestSharedTreeCopiesDryRunReportsExactlyAndDeletesNothing(t *testing.T) {
	root := t.TempDir()
	older := tcCopy(t, root, "slug", "v1", true, 3*time.Hour)
	tcCopy(t, root, "slug", "v2", true, time.Hour)
	want := dirSizeBytes(older)
	got := PruneSharedTreeCopies(root, map[string]bool{}, true, false, tcNow, nil)
	if !exists(older) {
		t.Fatal("dry run deleted the superseded copy")
	}
	if got.Removed != 1 || got.Bytes != want || len(got.Names) != 1 || got.Names[0] != "slug/v1" {
		t.Fatalf("dry-run result = %+v, want slug/v1 with %d bytes", got, want)
	}
}

// TestSharedTreeCopiesGuardDeclinesDeletion: a Guard that reports it did not run the deletion
// leaves the copy in place and does not count it.
func TestSharedTreeCopiesGuardDeclinesDeletion(t *testing.T) {
	root := t.TempDir()
	older := tcCopy(t, root, "slug", "v1", true, 3*time.Hour)
	tcCopy(t, root, "slug", "v2", true, time.Hour)
	refuse := Guard(func(recheck func() bool, del func()) bool { return false })
	got := PruneSharedTreeCopies(root, map[string]bool{}, true, true, tcNow, refuse)
	if !exists(older) || got.Removed != 0 {
		t.Fatalf("refusing guard still removed: exists=%v result=%+v", exists(older), got)
	}
}

// TestSharedTreeCopiesStampedTmpAndReapLeftoverHaveNoGrace: only an UNSTAMPED .tmp- waits out the
// grace. A fresh stamped (unmounted, unleased) .tmp- fallback and a fresh .reap- leftover go now.
func TestSharedTreeCopiesStampedTmpAndReapLeftoverHaveNoGrace(t *testing.T) {
	root := t.TempDir()
	tcCopy(t, root, "slug", "newest", true, time.Hour)
	freshStamped := tcTmp(t, root, "slug", "fallback", true, 0)
	youngUnstamped := tcTmp(t, root, "slug", "inflight", false, time.Minute)
	reap := filepath.Join(root, "slug", ".reap-fresh")
	mustMkdir(t, filepath.Join(reap, "x", "tree"))
	mustWrite(t, filepath.Join(reap, "x", "lease"), nil)
	backdate(t, reap, tcNow)

	got := PruneSharedTreeCopies(root, map[string]bool{}, true, true, tcNow, nil)
	if exists(freshStamped) {
		t.Errorf("fresh stamped .tmp- fallback survived: %+v", got)
	}
	if exists(reap) {
		t.Errorf("fresh .reap- leftover survived: %+v", got)
	}
	if !exists(youngUnstamped) {
		t.Error("a young unstamped .tmp- inside grace was removed")
	}
	if got.Removed != 2 {
		t.Fatalf("Removed = %d (%v), want 2", got.Removed, got.Names)
	}
}

// TestSharedTreeCopiesKeepsReapLeftoverWithHeldLease: a .reap- leftover keeps its renamed copy's
// lease at .reap-*/x/lease; a launch holding that lease keeps the leftover, fail-closed.
func TestSharedTreeCopiesKeepsReapLeftoverWithHeldLease(t *testing.T) {
	root := t.TempDir()
	tcCopy(t, root, "slug", "newest", true, time.Hour)
	reap := filepath.Join(root, "slug", ".reap-held")
	mustMkdir(t, filepath.Join(reap, "x", "tree"))
	mustWrite(t, filepath.Join(reap, "x", "lease"), nil)
	backdate(t, reap, tcNow.Add(-tcOld))
	tcHoldLease(t, filepath.Join(reap, "x"))

	got := PruneSharedTreeCopies(root, map[string]bool{}, true, true, tcNow, nil)
	if !exists(reap) {
		t.Fatalf("a .reap- leftover with a held nested lease was removed: %+v", got)
	}
	if got.Kept["leased"] != 1 {
		t.Fatalf("Kept = %v, want leased=1", got.Kept)
	}
}
