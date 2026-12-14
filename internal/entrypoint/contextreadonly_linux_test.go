//go:build linux

package entrypoint

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"

	"golang.org/x/sys/unix"
	"testing"
)

func TestContextReadOnlyFallbackPreservesAllMountedContent(t *testing.T) {
	mounts := []contextKernelMount{{dest: "/ctx/code"}, {dest: "/ctx/code/a"}, {dest: "/ctx/code/a/deep"}, {dest: "/ctx/code/safe", ro: true}, {dest: "/ctx/rw"}}
	var got []string
	if err := protectContextMount("/ctx/code", mounts, func(string) error { return errors.New("unsupported") }, func(m contextKernelMount) error { got = append(got, m.dest); return nil }); err != nil {
		t.Fatal(err)
	}
	want := []string{"/ctx/code/a/deep", "/ctx/code/a", "/ctx/code"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("fallback mounts=%v want %v", got, want)
	}
	if err := protectContextMount("/ctx/code", mounts, func(string) error { return nil }, func(contextKernelMount) error { t.Fatal("fallback after success"); return nil }); err != nil {
		t.Fatal(err)
	}
	if err := protectContextMount("/ctx/code", mounts, func(string) error { return errors.New("unsupported") }, func(contextKernelMount) error { return errors.New("denied") }); err == nil {
		t.Fatal("fallback failure was ignored")
	}
}

// The fallback is exercised against real mounts in a disposable namespace. Its
// caller independently verifies flags; this also checks host-side controls and
// unrelated nosuid/nodev/noexec flags without attempting any context writes.
func TestContextReadOnlyKernelFallback(t *testing.T) {
	if os.Getenv("YOLO_TEST_CONTEXT_REMOUNT") != "1" {
		exe, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		probe := exec.Command("unshare", "--mount", "--", "true")
		if out, err := probe.CombinedOutput(); err != nil {
			t.Skipf("private mount namespace unavailable: %v: %s", err, out)
		}
		cmd := exec.Command("unshare", "--mount", "--", exe, "-test.run=^TestContextReadOnlyKernelFallback$")
		cmd.Env = append(os.Environ(), "YOLO_TEST_CONTEXT_REMOUNT=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("kernel fallback: %v\n%s", err, out)
		}
		return
	}
	base := t.TempDir()
	source := filepath.Join(base, "source")
	child := filepath.Join(source, "child")
	original := filepath.Join(base, "original")
	dest := filepath.Join(base, "dest")
	for _, p := range []string{child, original, dest} {
		if err := os.MkdirAll(p, 0700); err != nil {
			t.Fatal(err)
		}
	}
	// Use our own filesystem for the child: an inherited noatime mount may
	// have its atime policy locked by the outer runtime.
	if err := unix.Mount("tmpfs", original, "tmpfs", unix.MS_RELATIME, ""); err != nil {
		t.Fatal(err)
	}
	defer unix.Unmount(original, unix.MNT_DETACH)
	if err := unix.Mount(original, child, "", unix.MS_BIND, ""); err != nil {
		t.Fatal(err)
	}
	defer unix.Unmount(child, unix.MNT_DETACH)
	if err := unix.Mount(source, dest, "", unix.MS_BIND|unix.MS_REC, ""); err != nil {
		t.Fatal(err)
	}
	defer unix.Unmount(dest, unix.MNT_DETACH)
	if err := unix.Mount("", filepath.Join(dest, "child"), "", unix.MS_BIND|unix.MS_REMOUNT|unix.MS_NOSUID|unix.MS_NODEV|unix.MS_NOEXEC|unix.MS_RELATIME|unix.MS_NOSYMFOLLOW, ""); err != nil {
		t.Fatal(err)
	}
	read := func() ([]byte, error) { return os.ReadFile("/proc/self/mountinfo") }
	err := enforceReadOnlyContextMounts([]string{dest}, false, read, func(root string, mounts []contextKernelMount) error {
		return protectContextMount(root, mounts, func(string) error { return unix.ENOSYS }, remountContextReadOnly)
	})
	if err != nil {
		t.Fatal(err)
	}
	data, err := read()
	if err != nil {
		t.Fatal(err)
	}
	mounts, err := contextMountTable(data)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range mounts {
		if m.dest == filepath.Join(dest, "child") && !strings.Contains(","+m.options+",", ",nosymfollow,") {
			t.Fatalf("fallback cleared nosymfollow: %s", m.options)
		}
	}
	for _, p := range []string{source, child, original} {
		var st unix.Statfs_t
		if err := unix.Statfs(p, &st); err != nil {
			t.Fatal(err)
		}
		if st.Flags&unix.ST_RDONLY != 0 {
			t.Fatalf("original source became readonly: %s", p)
		}
	}
	var st unix.Statfs_t
	if err := unix.Statfs(filepath.Join(dest, "child"), &st); err != nil {
		t.Fatal(err)
	}
	const flags = unix.ST_RDONLY | unix.ST_NOSUID | unix.ST_NODEV | unix.ST_NOEXEC | unix.ST_RELATIME
	if st.Flags&flags != flags {
		t.Fatalf("fallback lost VFS flags: %#x", st.Flags)
	}
}
