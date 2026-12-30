package capture

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// materialize_test.go measures the second verb: an admitted entry put into a home, and the
// three-step fallback that puts it there.
//
// TWO KINDS OF TEST LIVE HERE and they answer different questions.
//
//   - The PREMISE test (TestReflinkGivesTheDestinationItsOwnInode) measures the real ioctl on
//     whatever filesystem the test's temp dir is on, and skips when there is none. It cannot
//     measure the property that actually matters — reflink ACROSS MOUNTS, where link(2) fails
//     — because a unit test cannot make a second mount. That measurement was taken by hand
//     (see clone_linux.go's header: a `:ro` bind of a store and a rw bind of a home in a real
//     podman container, FICLONE OK where link(2) returned EXDEV) and is re-measured on every
//     run of integration/capturematerialize_test.go, which materializes through exactly those
//     two mounts.
//   - The CHAIN tests drive the fallback with the two O(1) arms replaced, because arranging a
//     real ext4 (no reflink) and a real second mount (no hardlink) inside `go test` would need
//     root and two loopback filesystems to assert a branch. What they pin is the ORDER, the
//     STICKINESS, and the loudness of the copy — none of which the filesystem decides.

// entryFixture admits a small entry into a fresh store and returns it, plus the store.
//
// It goes through Store.Stage + Store.AdmitEntry rather than laying out entries/<key>/ by
// hand, so the tree the test materializes from is one the real admit produced — frozen
// modes included, which is the whole reason materialize reads the manifest.
func entryFixture(t *testing.T, home, platform string, refs []AbsoluteRef) (*Store, *Entry) {
	t.Helper()
	store := &Store{Dir: t.TempDir()}
	staged, err := store.Stage("fixture")
	if err != nil {
		t.Fatal(err)
	}
	tree := TreeDir(staged)
	mk := func(rel string, perm fs.FileMode, body string) {
		p := filepath.Join(tree, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), perm); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p, perm); err != nil {
			t.Fatal(err)
		}
	}
	mk(".local/share/vendor/1.0/vendor", 0o755, "#!/bin/sh\necho vendor\n")
	mk(".local/share/vendor/1.0/data.txt", 0o644, "payload\n")
	if err := os.MkdirAll(filepath.Join(tree, ".local", "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(home+"/.local/share/vendor/1.0/vendor",
		filepath.Join(tree, ".local", "bin", "vendor")); err != nil {
		t.Fatal(err)
	}
	entries, gathered, err := describeTree(tree, home)
	if err != nil {
		t.Fatal(err)
	}
	if refs == nil {
		refs = gathered
	}
	if err := WriteManifest(staged, &Manifest{
		Schema: ManifestSchema, Home: home, Platform: platform,
		Surfaces: []string{".local"}, Excluded: []string{},
		Entries: entries, AbsoluteRefs: refs,
	}); err != nil {
		t.Fatal(err)
	}
	entry, err := store.AdmitEntry(staged)
	if err != nil {
		t.Fatal(err)
	}
	return store, entry
}

// VerifyMaterialized uses the admitted manifest and content address rather than a caller's key
// stamp: matching paths alone are not enough if the files have changed since materialization.
func TestVerifyMaterializedChecksTheAdmittedOutputTree(t *testing.T) {
	for _, tc := range []struct {
		name    string
		mutate  func(t *testing.T, home string)
		wantOK  bool
		outputs []string
	}{
		{name: "valid", wantOK: true},
		{name: "stale bytes", mutate: func(t *testing.T, home string) {
			path := filepath.Join(home, ".local/share/vendor/1.0/vendor")
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte("stale program\n"), 0o755); err != nil {
				t.Fatal(err)
			}
		}, wantOK: false},
		{name: "stale symlink target", mutate: func(t *testing.T, home string) {
			path := filepath.Join(home, ".local/share/vendor/1.0/vendor")
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte("#!/bin/sh\\necho stale vendor\\n"), 0o755); err != nil {
				t.Fatal(err)
			}
		}, wantOK: false, outputs: []string{".local/bin/vendor"}},
		{name: "missing output", mutate: func(t *testing.T, home string) {
			if err := os.Remove(filepath.Join(home, ".local/share/vendor/1.0/vendor")); err != nil {
				t.Fatal(err)
			}
		}, wantOK: false},
		{name: "extra output", mutate: func(t *testing.T, home string) {
			if err := os.WriteFile(filepath.Join(home, ".local/share/vendor/1.0/stale"), []byte("stale\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}, wantOK: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			_, entry := entryFixture(t, home, Platform(), nil)
			if _, err := Materialize(MaterializeOptions{Entry: entry, Home: home}); err != nil {
				t.Fatal(err)
			}
			if tc.mutate != nil {
				tc.mutate(t, home)
			}
			outputs := tc.outputs
			if outputs == nil {
				outputs = []string{".local/share/vendor/1.0", ".local/bin/vendor"}
			}
			err := VerifyMaterialized(entry, home, ".local/bin/vendor", outputs)
			if (err == nil) != tc.wantOK {
				t.Errorf("VerifyMaterialized() error = %v, want success %t", err, tc.wantOK)
			}
		})
	}
}

// A program symlink may traverse a captured directory link before it reaches its executable.
// The warm verifier follows that admitted closure, rather than trusting the first link's text.
func TestVerifyMaterializedChecksTransitiveSymlinkTarget(t *testing.T) {
	home := t.TempDir()
	// A captured directory-link target may itself be a native directory binding.
	bound := t.TempDir()
	binding := filepath.Join(home, ".local", "share", "vendor", "1.0")
	if err := os.MkdirAll(filepath.Dir(binding), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(bound, binding); err != nil {
		t.Fatal(err)
	}
	store := &Store{Dir: t.TempDir()}
	staged, err := store.Stage("transitive-link")
	if err != nil {
		t.Fatal(err)
	}
	tree := TreeDir(staged)
	program := filepath.Join(tree, ".local", "share", "vendor", "1.0", "vendor")
	if err := os.MkdirAll(filepath.Dir(program), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(program, []byte("#!/bin/sh\\necho vendor\\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(tree, ".local", "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("1.0", filepath.Join(tree, ".local", "share", "vendor", "current")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(home+"/.local/share/vendor/current/vendor", filepath.Join(tree, ".local", "bin", "vendor")); err != nil {
		t.Fatal(err)
	}
	entries, refs, err := describeTree(tree, home)
	if err != nil {
		t.Fatal(err)
	}
	if err := WriteManifest(staged, &Manifest{Schema: ManifestSchema, Home: home, Platform: Platform(),
		Surfaces: []string{".local"}, Excluded: []string{}, Entries: entries, AbsoluteRefs: refs}); err != nil {
		t.Fatal(err)
	}
	entry, err := store.AdmitEntry(staged)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Materialize(MaterializeOptions{Entry: entry, Home: home}); err != nil {
		t.Fatal(err)
	}
	if err := VerifyMaterialized(entry, home, ".local/bin/vendor", []string{".local/bin/vendor"}); err != nil {
		t.Fatalf("valid bound directory target rejected: %v", err)
	}
	installed := filepath.Join(home, ".local", "share", "vendor", "1.0", "vendor")
	if err := os.Remove(installed); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(installed, []byte("#!/bin/sh\\necho stale\\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := VerifyMaterialized(entry, home, ".local/bin/vendor", []string{".local/bin/vendor"}); err == nil {
		t.Fatal("the verifier trusted a stale executable behind a captured directory-link chain")
	}
}

// A macos-user launch verifies a fork build against a SEALED COPY of its store entry: the stage
// script runs `chmod -R a-w,a+rX,ug-s` over the copy, so every directory's mode differs from the
// one the manifest recorded at capture. The content address never covered directory modes
// (treedigest hashes names, link targets, bytes and exec bits only), so verification must not
// reject an entry over one. Seen on the macos-user CI job: every patched-fork launch refused
// with "did not materialize as the admitted output tree".
func TestVerifyMaterializedAcceptsASealedStagedEntry(t *testing.T) {
	home := t.TempDir()
	_, entry := entryFixture(t, home, Platform(), nil)
	if _, err := Materialize(MaterializeOptions{Entry: entry, Home: home}); err != nil {
		t.Fatal(err)
	}
	var dirs []string
	if err := filepath.WalkDir(entry.Tree, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			dirs = append(dirs, path)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// Seal deepest first, as the stage script leaves them; restore for t.TempDir's cleanup.
	for i := len(dirs) - 1; i >= 0; i-- {
		if err := os.Chmod(dirs[i], 0o555); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		for _, dir := range dirs {
			_ = os.Chmod(dir, 0o755)
		}
	})
	if err := VerifyMaterialized(entry, home, ".local/bin/vendor",
		[]string{".local/share/vendor/1.0", ".local/bin/vendor"}); err != nil {
		t.Fatalf("VerifyMaterialized() over a sealed staged entry = %v, want success", err)
	}
}

// An admitted symlink to a path outside the capture is validated by its target text only. The
// verifier must not turn it into an arbitrary host-file read or invalidate this captured shape.
func TestVerifyMaterializedDoesNotReadExternalSymlinkTargets(t *testing.T) {
	home, external := t.TempDir(), filepath.Join(t.TempDir(), "external-program")
	if err := os.WriteFile(external, []byte("#!/bin/sh\\necho external\\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	store := &Store{Dir: t.TempDir()}
	staged, err := store.Stage("external-link")
	if err != nil {
		t.Fatal(err)
	}
	tree := TreeDir(staged)
	if err := os.MkdirAll(filepath.Join(tree, ".local", "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(external, filepath.Join(tree, ".local", "bin", "vendor")); err != nil {
		t.Fatal(err)
	}
	entries, refs, err := describeTree(tree, home)
	if err != nil {
		t.Fatal(err)
	}
	if err := WriteManifest(staged, &Manifest{Schema: ManifestSchema, Home: home, Platform: Platform(),
		Surfaces: []string{".local"}, Excluded: []string{}, Entries: entries, AbsoluteRefs: refs}); err != nil {
		t.Fatal(err)
	}
	entry, err := store.AdmitEntry(staged)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Materialize(MaterializeOptions{Entry: entry, Home: home}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(external, []byte("changed outside the admitted capture"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := VerifyMaterialized(entry, home, ".local/bin/vendor", []string{".local/bin/vendor"}); err != nil {
		t.Fatalf("an external target's bytes were read or required: %v", err)
	}
}

func TestVerifyMaterializedWarmFastPath(t *testing.T) {
	outputs := []string{".local/share/vendor/1.0", ".local/bin/vendor"}

	t.Run("non-captures temp dir still runs full verification even with warm key stamp", func(t *testing.T) {
		home := t.TempDir()
		_, entry := entryFixture(t, home, Platform(), nil)
		if _, err := Materialize(MaterializeOptions{Entry: entry, Home: home}); err != nil {
			t.Fatal(err)
		}
		dataPath := filepath.Join(home, ".local/share/vendor/1.0/data.txt")
		if err := os.Remove(dataPath); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dataPath, []byte("PAYLOAD\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		err := VerifyMaterializedWithOptions(VerifyOptions{
			Entry:             entry,
			Home:              home,
			ProgramPath:       ".local/bin/vendor",
			Produces:          outputs,
			WarmKeyStampMatch: true,
		})
		if err == nil {
			t.Fatal("expected non-/ctx/captures store to run full verification and reject same-length tampered data.txt")
		}
	})

	t.Run("read-only captures store verifies metadata plus entrypoint hash without hashing non-entrypoint files", func(t *testing.T) {
		orig := isReadOnlyCapturesStore
		isReadOnlyCapturesStore = func(root string) bool { return true }
		t.Cleanup(func() { isReadOnlyCapturesStore = orig })

		home := t.TempDir()
		_, entry := entryFixture(t, home, Platform(), nil)
		if _, err := Materialize(MaterializeOptions{Entry: entry, Home: home}); err != nil {
			t.Fatal(err)
		}

		// Valid warm hit succeeds.
		opts := VerifyOptions{
			Entry:             entry,
			Home:              home,
			ProgramPath:       ".local/bin/vendor",
			Produces:          outputs,
			WarmKeyStampMatch: true,
		}
		if err := VerifyMaterializedWithOptions(opts); err != nil {
			t.Fatalf("valid warm fast path failed: %v", err)
		}

		// Same-length, same-mode byte change in non-entrypoint data.txt is not hashed on warm hit,
		// proving full-tree hashing is skipped; cold check (WarmKeyStampMatch: false) still catches it.
		dataPath := filepath.Join(home, ".local/share/vendor/1.0/data.txt")
		if err := os.Remove(dataPath); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dataPath, []byte("PAYLOAD\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := VerifyMaterializedWithOptions(opts); err != nil {
			t.Fatalf("warm fast path hashed non-entrypoint file unexpectedly: %v", err)
		}
		coldOpts := opts
		coldOpts.WarmKeyStampMatch = false
		if err := VerifyMaterializedWithOptions(coldOpts); err == nil {
			t.Fatal("cold check failed to catch same-length tampered non-entrypoint file")
		}

		// Size change in non-entrypoint file is caught by lstat metadata.
		if err := os.WriteFile(dataPath, []byte("longer payload\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := VerifyMaterializedWithOptions(opts); err == nil {
			t.Fatal("warm fast path failed to catch size change in non-entrypoint file")
		}

		// Exec mode change in non-entrypoint file is caught by lstat metadata.
		if err := os.WriteFile(dataPath, []byte("payload\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(dataPath, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := VerifyMaterializedWithOptions(opts); err == nil {
			t.Fatal("warm fast path failed to catch exec mode change in non-entrypoint file")
		}
		if err := os.Chmod(dataPath, 0o644); err != nil {
			t.Fatal(err)
		}

		// Same-length, same-mode byte change in the resolved entrypoint binary IS caught by hash.
		binPath := filepath.Join(home, ".local/share/vendor/1.0/vendor")
		if err := os.Remove(binPath); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(binPath, []byte("#!/bin/sh\necho VENDOR\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := VerifyMaterializedWithOptions(opts); err == nil {
			t.Fatal("warm fast path failed to catch same-length tampered entrypoint binary")
		}
		if err := os.WriteFile(binPath, []byte("#!/bin/sh\necho vendor\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := VerifyMaterializedWithOptions(opts); err != nil {
			t.Fatalf("restored tree failed warm fast path: %v", err)
		}

		// Wrong symlink target is caught.
		linkPath := filepath.Join(home, ".local/bin/vendor")
		if err := os.Remove(linkPath); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("wrong-target", linkPath); err != nil {
			t.Fatal(err)
		}
		if err := VerifyMaterializedWithOptions(opts); err == nil {
			t.Fatal("warm fast path failed to catch wrong symlink target")
		}
	})

	t.Run("isReadOnlyCapturesEntry rejects non-captures paths", func(t *testing.T) {
		if isReadOnlyCapturesEntry("") {
			t.Error("empty path should not be a read-only captures entry")
		}
		if isReadOnlyCapturesEntry(t.TempDir()) {
			t.Error("temp dir should not be a read-only captures entry")
		}
		if isReadOnlyCapturesEntry("/ctx/captures-other/entries/k1") {
			t.Error("sibling prefix should not match /ctx/captures")
		}
	})
}

// the modes the INSTALLER made rather than the read-only modes admit froze the entry to.
//
// The mode assertion is the one that would not survive a walk-the-tree implementation:
// Store.Admit chmods every entry file 0444/0555 so a hardlinked file cannot be written
// through, so the tree on disk no longer remembers the vendor's 0755. Only the manifest does.
func TestMaterializePutsAnEntryIntoAPopulatedHome(t *testing.T) {
	home := t.TempDir()
	// Pre-populate: a directory the capture also names, with a mode of its own and a file
	// in it that the capture does NOT name.
	if err := os.MkdirAll(filepath.Join(home, ".local", "bin"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".local", "bin", "unrelated"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, entry := entryFixture(t, home, Platform(), nil)

	var errw bytes.Buffer
	res, err := Materialize(MaterializeOptions{Entry: entry, Home: home, Stderr: &errw})
	if err != nil {
		t.Fatalf("materialize: %v", err)
	}

	bin := filepath.Join(home, ".local", "share", "vendor", "1.0", "vendor")
	body, err := os.ReadFile(bin)
	if err != nil {
		t.Fatalf("the vendor binary is not in the home: %v", err)
	}
	if !strings.Contains(string(body), "echo vendor") {
		t.Errorf("the materialized binary has the wrong bytes: %q", body)
	}
	fi, err := os.Lstat(bin)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm()&0o111 == 0 {
		t.Errorf("the materialized binary is not executable: %v", fi.Mode())
	}
	// THE ONE OBSERVABLE DIFFERENCE BETWEEN THE ARMS. A hardlinked file IS the store's
	// inode, so its mode cannot be restored without unfreezing the store for every
	// workspace; a reflinked or copied one is its own inode and gets the vendor's 0755
	// back. Asserting per-arm rather than picking one keeps this test honest on both a
	// btrfs developer machine (reflink) and an ext4 runner (hardlink, same /tmp mount).
	switch res.Mechanism() {
	case "hardlink":
		if fi.Mode().Perm() != 0o555 {
			t.Errorf("a HARDLINKED file must keep the store's frozen mode, got %v", fi.Mode())
		}
	default:
		if fi.Mode().Perm() != 0o755 {
			t.Errorf("a %s'd file must get the manifest's mode back, got %v",
				res.Mechanism(), fi.Mode())
		}
	}

	target, err := os.Readlink(filepath.Join(home, ".local", "bin", "vendor"))
	if err != nil {
		t.Fatalf("the symlink is not in the home: %v", err)
	}
	if target != home+"/.local/share/vendor/1.0/vendor" {
		t.Errorf("symlink target = %q, want the capture's verbatim", target)
	}

	// An existing directory keeps its own mode and its own contents.
	di, err := os.Lstat(filepath.Join(home, ".local", "bin"))
	if err != nil {
		t.Fatal(err)
	}
	if di.Mode().Perm() != 0o700 {
		t.Errorf("materialize changed an existing home directory's mode to %v — it may add "+
			"to a home, not edit it", di.Mode())
	}
	if _, err := os.Stat(filepath.Join(home, ".local", "bin", "unrelated")); err != nil {
		t.Errorf("materialize removed a file the capture does not name: %v", err)
	}

	if res.Files != 2 || res.Symlinks != 1 {
		t.Errorf("counts = %d files / %d symlinks, want 2/1", res.Files, res.Symlinks)
	}
	if res.Reflinked+res.Linked+res.Copied != res.Files {
		t.Errorf("the mechanism counters (%d/%d/%d) do not partition the %d files",
			res.Reflinked, res.Linked, res.Copied, res.Files)
	}
	if res.Copied == 0 && errw.Len() != 0 {
		t.Errorf("nothing was copied, so nothing should have been reported: %s", errw.String())
	}
}

// THE PREMISE, measured rather than assumed: a reflinked file is a SEPARATE INODE holding the
// same bytes.
//
// That is the property that downgrades install-capture.md's sharpest trap. The plan warns
// that "a hardlinked CAS file is the running program's bytes", so an installer that opens one
// for write corrupts every workspace at once — true of a hardlink, and structurally false of
// a reflink, which copies on write. Skipped, with the filesystem named, where the kernel says
// no: that skip is itself the measurement that ext4 forces the copy arm.
func TestReflinkGivesTheDestinationItsOwnInode(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	if err := os.WriteFile(src, bytes.Repeat([]byte("x"), 1<<16), 0o644); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "dst")
	if err := reflinkOne(src, dst, 0o644); err != nil {
		if errors.Is(err, errCloneUnsupported) {
			t.Skipf("no reflink on %s (%s) — materialize takes the hardlink or copy arm here",
				dir, orUnknown(fsName(dir)))
		}
		t.Fatalf("reflink: %v", err)
	}
	si, di := statT(t, src), statT(t, dst)
	if si.Ino == di.Ino {
		t.Errorf("the reflinked file shares the source's inode (%d) — then it would be a "+
			"hardlink, and a write through it would reach the store", si.Ino)
	}
	if di.Nlink != 1 {
		t.Errorf("the reflinked file has nlink %d, want 1", di.Nlink)
	}
	a, _ := os.ReadFile(src)
	b, _ := os.ReadFile(dst)
	if !bytes.Equal(a, b) {
		t.Errorf("the reflinked file does not hold the source's bytes")
	}
	// The measurement slice 5 has to account for: a REFERENCED entry file whose nlink is
	// still 1. See install-capture.md's slice-5 correction.
	if statT(t, src).Nlink != 1 {
		t.Errorf("the SOURCE's nlink moved to %d — a reflink must not bump it, which is "+
			"exactly why st_nlink cannot be the GC's reference oracle", statT(t, src).Nlink)
	}
}

func statT(t *testing.T, path string) *syscall.Stat_t {
	t.Helper()
	fi, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		t.Skip("no syscall.Stat_t on this platform")
	}
	return st
}

// The chain falls REFLINK → HARDLINK → COPY, retires an arm exactly once, and says out loud
// which filesystems forced the copy.
//
// Stickiness is asserted by counting calls: an arm that answered "not here" must not be asked
// again, or a 1.2 GB tree of thousands of files pays one failed ioctl per file for an answer
// the pair of filesystems already gave.
func TestMaterializeFallsThroughToHardlinkThenCopy(t *testing.T) {
	home := t.TempDir()
	_, entry := entryFixture(t, home, Platform(), nil)

	reflinks, links := 0, 0
	restore := forceChain(t,
		func(src, dst string, perm fs.FileMode) error {
			reflinks++
			return errCloneUnsupported
		},
		func(src, dst string) error {
			links++
			return &os.LinkError{Op: "link", Old: src, New: dst, Err: syscall.EXDEV}
		})
	defer restore()

	var errw bytes.Buffer
	res, err := Materialize(MaterializeOptions{Entry: entry, Home: home, Stderr: &errw})
	if err != nil {
		t.Fatalf("materialize: %v", err)
	}

	if res.Copied != 2 || res.Reflinked != 0 || res.Linked != 0 {
		t.Errorf("counters = %d reflinked / %d linked / %d copied, want 0/0/2",
			res.Reflinked, res.Linked, res.Copied)
	}
	if reflinks != 1 {
		t.Errorf("reflink was attempted %d times — an arm that reported 'not here' must be "+
			"retired for the run, not retried per file", reflinks)
	}
	if links != 1 {
		t.Errorf("hardlink was attempted %d times, want 1 (same reason)", links)
	}
	if res.ReflinkRetired == "" || res.LinkRetired == "" {
		t.Errorf("the retirement reasons were not recorded: %+v", res)
	}
	// The copy is LOUD and names the filesystems. A silent copy is indistinguishable from
	// the property this subsystem promises.
	report := errw.String()
	for _, want := range []string{"COPIED", entry.Key, home, "2 of 2"} {
		if !strings.Contains(report, want) {
			t.Errorf("the copy report does not mention %q:\n%s", want, report)
		}
	}
	if fs := fsName(home); fs != "" && !strings.Contains(report, fs) {
		t.Errorf("the copy report does not name this home's filesystem (%s):\n%s", fs, report)
	}
	// The bytes still arrived.
	if body, err := os.ReadFile(filepath.Join(home, ".local", "share", "vendor", "1.0", "data.txt")); err != nil {
		t.Errorf("the copy arm did not place the file: %v", err)
	} else if string(body) != "payload\n" {
		t.Errorf("the copied file has the wrong bytes: %q", body)
	}
}

// The MIDDLE arm is reachable: reflink off, hardlink on.
func TestMaterializeUsesHardlinkWhenReflinkCannot(t *testing.T) {
	home := t.TempDir()
	_, entry := entryFixture(t, home, Platform(), nil)

	restore := forceChain(t,
		func(src, dst string, perm fs.FileMode) error { return errCloneUnsupported },
		os.Link)
	defer restore()

	var errw bytes.Buffer
	res, err := Materialize(MaterializeOptions{Entry: entry, Home: home, Stderr: &errw})
	if err != nil {
		t.Fatalf("materialize: %v", err)
	}
	if res.Linked != 2 || res.Copied != 0 {
		t.Fatalf("counters = %d linked / %d copied, want 2/0 (store and home are both under "+
			"the test's temp root, so link(2) works)", res.Linked, res.Copied)
	}
	if errw.Len() != 0 {
		t.Errorf("nothing was copied, so nothing should have been reported: %s", errw.String())
	}
	// A hardlink IS the store's inode — the trap install-capture.md names, and the reason
	// this arm is second rather than first.
	src := statT(t, filepath.Join(entry.Tree, ".local", "share", "vendor", "1.0", "vendor"))
	dst := statT(t, filepath.Join(home, ".local", "share", "vendor", "1.0", "vendor"))
	if src.Ino != dst.Ino {
		t.Errorf("the hardlink arm did not share the store's inode (%d vs %d)", src.Ino, dst.Ino)
	}
}

// forceChain replaces the two O(1) arms and returns the undo. See the file comment for why
// the mechanisms are seams here and measured for real elsewhere.
//
// It also switches the copy_file_range arm off, so the copy these tests force is the user-space
// one: on btrfs that arm reflinks after a forced reflink refusal, which is right, and is
// copyrange_linux_test.go's to measure.
func forceChain(t *testing.T, rl func(string, string, fs.FileMode) error, hl func(string, string) error) func() {
	t.Helper()
	oldR, oldH, oldC := reflinkOne, hardlinkOne, copyRangeOne
	reflinkOne, hardlinkOne = rl, hl
	copyRangeOne = func(string, string, fs.FileMode) (copyRangeVerdict, error) {
		return rangeUnknown, errCopyRangeUnsupported
	}
	return func() { reflinkOne, hardlinkOne, copyRangeOne = oldR, oldH, oldC }
}

// An entry captured under ANOTHER HOME whose record says it may not move is refused (clause two
// of Manifest.Relocatable's contract), naming both homes and writing nothing.
//
// Unreachable on the container backends (capture home and materialize home are both
// /home/agent). The relocatable half — clause three, the rewrite — is rewrite_test.go's.
func TestMaterializeRefusesAnEntryCapturedUnderAnotherHome(t *testing.T) {
	home := t.TempDir()
	_, entry := entryFixture(t, "/some/other/home", Platform(), []AbsoluteRef{{
		Path: ".local/bin/vendor", Kind: RefSymlinkTarget,
		Value: "/some/other/home/.local/share/vendor/1.0/vendor",
	}})

	_, err := Materialize(MaterializeOptions{Entry: entry, Home: home})
	if !errors.Is(err, ErrNotRelocatable) {
		t.Fatalf("materialize into a different home = %v, want ErrNotRelocatable", err)
	}
	if !strings.Contains(err.Error(), "/some/other/home") || !strings.Contains(err.Error(), home) {
		t.Errorf("the refusal names neither home: %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(home, ".local")); !os.IsNotExist(statErr) {
		t.Errorf("the refusal still wrote into the home: %v", statErr)
	}
}

// A capture from another PLATFORM is refused by the mechanism itself, not only by whatever
// chose it. §6.3: "captures are per-platform (and only for platforms we can run)".
func TestMaterializeRefusesAnotherPlatform(t *testing.T) {
	home := t.TempDir()
	_, entry := entryFixture(t, home, "plan9/mips", nil)

	_, err := Materialize(MaterializeOptions{Entry: entry, Home: home})
	if err == nil || !strings.Contains(err.Error(), "plan9/mips") {
		t.Fatalf("materialize of a foreign-platform entry = %v, want a refusal naming it", err)
	}
}

// A caller that names the platform its home runs — the host floor, whose platform is its own
// field — is judged by that platform, not by the process's: an entry of it is placed, and an entry
// of this process's platform is refused.
func TestMaterializeJudgesTheCallersPlatform(t *testing.T) {
	home := t.TempDir()
	_, entry := entryFixture(t, home, "plan9/mips", nil)
	if _, err := Materialize(MaterializeOptions{Entry: entry, Home: home, Platform: "plan9/mips"}); err != nil {
		t.Fatalf("materialize of a plan9/mips entry for a plan9/mips home = %v, want it placed", err)
	}

	other := t.TempDir()
	_, native := entryFixture(t, other, Platform(), nil)
	_, err := Materialize(MaterializeOptions{Entry: native, Home: other, Platform: "plan9/mips"})
	if err == nil || !strings.Contains(err.Error(), "this is plan9/mips") {
		t.Fatalf("materialize of a %s entry for a plan9/mips home = %v, want a refusal naming plan9/mips",
			Platform(), err)
	}
}

// The platform is a RECORD's, not the entry's: the store keys by content alone, so the same bytes
// admitted for a second platform keep the first one's manifest. A record beside the entry naming
// the platform asked for licenses it; a reader with no such record, an unreadable log, and no
// reader at all each refuse with ErrWrongPlatform.
func TestMaterializeAcceptsAPlatformARecordBesideTheEntryNames(t *testing.T) {
	home := t.TempDir()
	_, entry := entryFixture(t, home, "plan9/mips", nil)
	records := func(platforms ...string) Records {
		return func(root string) ([]Record, error) {
			if root != entry.Root {
				t.Errorf("records read beside %s, want the entry's own %s", root, entry.Root)
			}
			var out []Record
			for _, p := range platforms {
				out = append(out, Record{Bin: "vendor", Platform: p})
			}
			return out, nil
		}
	}
	if _, err := Materialize(MaterializeOptions{Entry: entry, Home: home, Platform: "plan9/arm",
		PlatformRecords: records("plan9/mips", "plan9/arm")}); err != nil {
		t.Fatalf("materialize for a platform a record names = %v, want it placed", err)
	}
	for name, read := range map[string]Records{
		"no record for it": records("plan9/mips", "plan9/386"),
		"unreadable log":   func(string) ([]Record, error) { return nil, errors.New("torn") },
		"no reader":        nil,
	} {
		_, err := Materialize(MaterializeOptions{Entry: entry, Home: t.TempDir(), Platform: "plan9/arm",
			PlatformRecords: read})
		if !errors.Is(err, ErrWrongPlatform) || !strings.Contains(err.Error(), "this is plan9/arm") {
			t.Errorf("%s: materialize = %v, want ErrWrongPlatform naming plan9/arm", name, err)
		}
	}
}

// A stale FILE at a captured path is replaced; a DIRECTORY there is refused rather than
// removed, because os.RemoveAll on the home's side of that disagreement is how a materialize
// would delete a user's data.
func TestMaterializeReplacesAFileAndRefusesADirectory(t *testing.T) {
	home := t.TempDir()
	_, entry := entryFixture(t, home, Platform(), nil)
	stale := filepath.Join(home, ".local", "share", "vendor", "1.0", "data.txt")
	if err := os.MkdirAll(filepath.Dir(stale), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stale, []byte("stale\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Materialize(MaterializeOptions{Entry: entry, Home: home}); err != nil {
		t.Fatalf("materialize over a stale file: %v", err)
	}
	if body, _ := os.ReadFile(stale); string(body) != "payload\n" {
		t.Errorf("the stale file was not replaced: %q", body)
	}

	home2 := t.TempDir()
	_, entry2 := entryFixture(t, home2, Platform(), nil)
	blocked := filepath.Join(home2, ".local", "share", "vendor", "1.0", "data.txt")
	if err := os.MkdirAll(filepath.Join(blocked, "someone-elses-stuff"), 0o755); err != nil {
		t.Fatal(err)
	}
	_, err := Materialize(MaterializeOptions{Entry: entry2, Home: home2})
	if err == nil || !strings.Contains(err.Error(), "refusing to remove") {
		t.Fatalf("materialize over a directory = %v, want a refusal", err)
	}
	if _, err := os.Stat(filepath.Join(blocked, "someone-elses-stuff")); err != nil {
		t.Errorf("the refusal still removed the directory's contents: %v", err)
	}
}

func TestSameMaterializedFile(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, data []byte) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}

	emptyA := write("empty-a", nil)
	emptyB := write("empty-b", nil)
	if err := sameMaterializedFile(emptyA, emptyB, "empty", nil); err != nil {
		t.Fatalf("matching empty files failed: %v", err)
	}

	smallA := write("small-a", []byte("hello world"))
	smallB := write("small-b", []byte("hello world"))
	smallDiffByte := write("small-diff-byte", []byte("hello worlD"))
	smallLonger := write("small-longer", []byte("hello world!"))
	smallShorter := write("small-shorter", []byte("hello worl"))

	if err := sameMaterializedFile(smallA, smallB, "small", nil); err != nil {
		t.Fatalf("matching small files failed: %v", err)
	}
	if err := sameMaterializedFile(smallA, smallDiffByte, "small", nil); err == nil {
		t.Fatal("expected byte mismatch on small file")
	}
	if err := sameMaterializedFile(smallA, smallLonger, "small", nil); err == nil {
		t.Fatal("expected length mismatch when installed is longer")
	}
	if err := sameMaterializedFile(smallA, smallShorter, "small", nil); err == nil {
		t.Fatal("expected length mismatch when installed is shorter")
	}

	// Exact 32 KiB boundary and multi-chunk (> 32 KiB) files.
	exact32K := bytes.Repeat([]byte("a"), 32*1024)
	exact32KA := write("32k-a", exact32K)
	exact32KB := write("32k-b", exact32K)
	exact32KPlus1 := write("32k-plus-1", append(append([]byte(nil), exact32K...), 'x'))
	if err := sameMaterializedFile(exact32KA, exact32KB, "32k", nil); err != nil {
		t.Fatalf("matching 32 KiB files failed: %v", err)
	}
	if err := sameMaterializedFile(exact32KA, exact32KPlus1, "32k", nil); err == nil {
		t.Fatal("expected length mismatch at 32 KiB boundary")
	}
	if err := sameMaterializedFile(exact32KPlus1, exact32KA, "32k", nil); err == nil {
		t.Fatal("expected length mismatch at 32 KiB boundary (reversed)")
	}

	large := bytes.Repeat([]byte("0123456789abcdef"), 5*1024) // 80 KiB
	largeDiffSecondChunk := append([]byte(nil), large...)
	largeDiffSecondChunk[40*1024] ^= 0xff
	largeA := write("large-a", large)
	largeB := write("large-b", large)
	largeMismatch := write("large-mismatch", largeDiffSecondChunk)
	if err := sameMaterializedFile(largeA, largeB, "large", nil); err != nil {
		t.Fatalf("matching 80 KiB files failed: %v", err)
	}
	if err := sameMaterializedFile(largeA, largeMismatch, "large", nil); err == nil {
		t.Fatal("expected byte mismatch in second chunk of 80 KiB file")
	}
}

func TestVerifyMaterializedWarmFastPathClosureCorruption(t *testing.T) {
	orig := isReadOnlyCapturesStore
	isReadOnlyCapturesStore = func(string) bool { return true }
	t.Cleanup(func() { isReadOnlyCapturesStore = orig })

	outputs := []string{".local/bin/vendor"}
	setup := func(t *testing.T) (string, *Entry, VerifyOptions) {
		t.Helper()
		home := t.TempDir()
		_, entry := entryFixture(t, home, Platform(), nil)
		if _, err := Materialize(MaterializeOptions{Entry: entry, Home: home}); err != nil {
			t.Fatal(err)
		}
		return home, entry, VerifyOptions{
			Entry:             entry,
			Home:              home,
			ProgramPath:       ".local/bin/vendor",
			Produces:          outputs,
			WarmKeyStampMatch: true,
		}
	}

	t.Run("entrypoint mode corruption", func(t *testing.T) {
		home, _, opts := setup(t)
		binPath := filepath.Join(home, ".local/share/vendor/1.0/vendor")
		if err := os.Chmod(binPath, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := VerifyMaterializedWithOptions(opts); err == nil {
			t.Fatal("expected warm fast path to fail on corrupted entrypoint mode")
		}
	})

	t.Run("entrypoint size corruption", func(t *testing.T) {
		home, _, opts := setup(t)
		binPath := filepath.Join(home, ".local/share/vendor/1.0/vendor")
		if err := os.Remove(binPath); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(binPath, []byte("#!/bin/sh\necho vendor longer\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := VerifyMaterializedWithOptions(opts); err == nil {
			t.Fatal("expected warm fast path to fail on corrupted entrypoint size")
		}
	})

	t.Run("entrypoint bytes corruption", func(t *testing.T) {
		home, _, opts := setup(t)
		binPath := filepath.Join(home, ".local/share/vendor/1.0/vendor")
		if err := os.Remove(binPath); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(binPath, []byte("#!/bin/sh\necho VENDOR\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := VerifyMaterializedWithOptions(opts); err == nil {
			t.Fatal("expected warm fast path to fail on corrupted entrypoint bytes")
		}
	})

	t.Run("symlink target corruption", func(t *testing.T) {
		home, _, opts := setup(t)
		linkPath := filepath.Join(home, ".local/bin/vendor")
		if err := os.Remove(linkPath); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("wrong-target", linkPath); err != nil {
			t.Fatal(err)
		}
		if err := VerifyMaterializedWithOptions(opts); err == nil {
			t.Fatal("expected warm fast path to fail on corrupted symlink target")
		}
	})
}

func TestReadOnlyCapturesStoreFenceNoOps(t *testing.T) {
	home := t.TempDir()
	store, entry := entryFixture(t, home, Platform(), nil)

	orig := isReadOnlyCapturesStore
	isReadOnlyCapturesStore = func(string) bool { return true }
	t.Cleanup(func() { isReadOnlyCapturesStore = orig })

	if err := os.RemoveAll(store.useDir()); err != nil {
		t.Fatal(err)
	}

	ob, err := store.BeginRead(context.Background(), entry.Key, "materialize")
	if err != nil {
		t.Fatalf("BeginRead on read-only captures store failed: %v", err)
	}
	if ob == nil || !ob.noop || ob.ID() != "" || ob.Key() != entry.Key {
		t.Fatalf("BeginRead = %+v, want noop obligation for %s", ob, entry.Key)
	}
	if err := ob.Release(); err != nil {
		t.Fatalf("Release on noop obligation: %v", err)
	}
	if err := (&Obligation{}).Release(); err != nil {
		t.Fatalf("Release on zero-value Obligation: %v", err)
	}
	if entries, err := os.ReadDir(store.obligationsDir()); err == nil && len(entries) != 0 {
		t.Fatalf("BeginRead wrote obligation files on read-only captures store: %v", entries)
	}

	if _, err := store.BeginRead(context.Background(), "0000000000000000", "materialize"); err == nil {
		t.Fatal("BeginRead for missing key on read-only captures store must still fail")
	}

	if err := store.RecordVerifiedUseAt(context.Background(), entry.Key, time.Now().UTC(), time.Hour); err != nil {
		t.Fatalf("RecordVerifiedUseAt on read-only captures store failed: %v", err)
	}
	if store.ReadVerifiedUse(entry.Key).Known {
		t.Fatal("RecordVerifiedUseAt wrote verified use on read-only captures store")
	}
}
