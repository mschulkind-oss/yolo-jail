//go:build linux

package storage

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

func evalTempDir(t *testing.T) string {
	t.Helper()
	d, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("eval temp dir: %v", err)
	}
	return d
}

func setupMiseStoreTestHome(t *testing.T, toml string) string {
	t.Helper()
	home := evalTempDir(t)
	t.Setenv("HOME", home)
	t.Setenv("YOLO_VERSION", "")
	if toml != "" {
		cfgPath := filepath.Join(home, ".config", "yolo-jail", "config.toml")
		if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(cfgPath, []byte(toml), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return home
}

func TestResolveMiseStoreEnrollmentVerificationAndHRDCounterexample(t *testing.T) {
	ext := evalTempDir(t)
	setupMiseStoreTestHome(t, `mise_store = "`+ext+`"`+"\n")

	// Read-only mode before first launch: unpinned, writes neither pin nor marker.
	curMount := MiseStoreMountIdentity{MountPoint: "/mnt/hdd", FSType: "ext4"}
	probe := func(string) (MiseStoreMountIdentity, error) { return curMount, nil }

	res, err := ResolveMiseStore(MiseStoreResolveOptions{Enroll: false, ProbeMount: probe})
	if err != nil {
		t.Fatalf("read-only unpinned ResolveMiseStore: %v", err)
	}
	if !res.External || res.Path != ext || res.PinStatus != MiseStorePinUnpinned {
		t.Fatalf("got %+v, want External=true Path=%q PinStatus=unpinned", res, ext)
	}
	if _, err := os.Stat(paths.MiseStoreIdentityPath()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("read-only mode must not write identity pin, stat err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(ext, MiseStoreMarkerName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("read-only mode must not create marker, stat err=%v", err)
	}

	// First host launch enrolls the store and atomically writes the pin.
	res, err = ResolveMiseStore(MiseStoreResolveOptions{Enroll: true, ProbeMount: probe})
	if err != nil {
		t.Fatalf("enroll ResolveMiseStore: %v", err)
	}
	if !res.External || res.PinStatus != MiseStorePinEnrolled || res.Pin == nil || res.Pin.StoreID == "" {
		t.Fatalf("got %+v, want enrolled with non-empty StoreID", res)
	}
	if _, err := os.Stat(paths.MiseStoreIdentityPath()); err != nil {
		t.Fatalf("expected identity pin at %s: %v", paths.MiseStoreIdentityPath(), err)
	}
	if _, err := os.Stat(paths.GlobalMise()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("GlobalMise must not be created when mise_store is set, stat err=%v", err)
	}

	// Subsequent launch verifies the pin.
	res2, err := ResolveMiseStore(MiseStoreResolveOptions{Enroll: true, ProbeMount: probe})
	if err != nil {
		t.Fatalf("verify ResolveMiseStore: %v", err)
	}
	if res2.PinStatus != MiseStorePinPinned || res2.Pin.StoreID != res.Pin.StoreID {
		t.Fatalf("got %+v, want pinned with same StoreID %q", res2, res.Pin.StoreID)
	}

	// H/R/D counterexample: drive D (/mnt/hdd, ext4) is unmounted so the empty mountpoint
	// now sits on root R (/, btrfs) even though R != H (/home). Must refuse!
	curMount = MiseStoreMountIdentity{MountPoint: "/", FSType: "btrfs"}
	if _, err := ResolveMiseStore(MiseStoreResolveOptions{Enroll: true, ProbeMount: probe}); err == nil || !strings.Contains(err.Error(), "mount identity mismatch") {
		t.Fatalf("H/R/D counterexample must refuse with mount identity mismatch, got %v", err)
	}

	// Changed fs_type on same mount_point must also refuse.
	curMount = MiseStoreMountIdentity{MountPoint: "/mnt/hdd", FSType: "xfs"}
	if _, err := ResolveMiseStore(MiseStoreResolveOptions{Enroll: true, ProbeMount: probe}); err == nil || !strings.Contains(err.Error(), "mount identity mismatch") {
		t.Fatalf("fs_type mismatch must refuse, got %v", err)
	}
}

func TestResolveMiseStoreMarkerAdoptionAndTamperRefusals(t *testing.T) {
	ext := evalTempDir(t)
	setupMiseStoreTestHome(t, `mise_store = "`+ext+`"`+"\n")

	// Pre-seed marker as from a manual copy of an existing store.
	markerPath := filepath.Join(ext, MiseStoreMarkerName)
	if err := os.WriteFile(markerPath, []byte("copied-store-id-123\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	probe := func(string) (MiseStoreMountIdentity, error) {
		return MiseStoreMountIdentity{MountPoint: "/mnt/data", FSType: "ext4"}, nil
	}

	res, err := ResolveMiseStore(MiseStoreResolveOptions{Enroll: true, ProbeMount: probe})
	if err != nil {
		t.Fatalf("enroll adopting marker: %v", err)
	}
	if res.Pin.StoreID != "copied-store-id-123" {
		t.Fatalf("adopted StoreID = %q, want copied-store-id-123", res.Pin.StoreID)
	}

	// Tampered marker content must refuse.
	if err := os.WriteFile(markerPath, []byte("different-id\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ResolveMiseStore(MiseStoreResolveOptions{Enroll: false, ProbeMount: probe}); err == nil || !strings.Contains(err.Error(), "mismatch") {
		t.Fatalf("tampered marker must refuse, got %v", err)
	}

	// Missing marker must refuse.
	if err := os.Remove(markerPath); err != nil {
		t.Fatal(err)
	}
	if _, err := ResolveMiseStore(MiseStoreResolveOptions{Enroll: false, ProbeMount: probe}); err == nil || !strings.Contains(err.Error(), "unavailable") {
		t.Fatalf("missing marker must refuse, got %v", err)
	}

	// Symlinked marker must be refused by O_NOFOLLOW.
	decoy := filepath.Join(evalTempDir(t), "decoy")
	if err := os.WriteFile(decoy, []byte("copied-store-id-123\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(decoy, markerPath); err != nil {
		t.Fatal(err)
	}
	if _, err := ResolveMiseStore(MiseStoreResolveOptions{Enroll: false, ProbeMount: probe}); err == nil || !strings.Contains(err.Error(), "symbolic link") {
		t.Fatalf("symlinked marker must be refused by O_NOFOLLOW, got %v", err)
	}
}

func TestResolveMiseStoreUnreadableMountinfoAndPathSwitch(t *testing.T) {
	extA := evalTempDir(t)
	extB := evalTempDir(t)
	home := setupMiseStoreTestHome(t, `mise_store = "`+extA+`"`+"\n")

	// Unreadable /proc/self/mountinfo must fail closed.
	origRead := readProcMountinfo
	origStatx := statxMountID
	t.Cleanup(func() {
		readProcMountinfo = origRead
		statxMountID = origStatx
	})
	readProcMountinfo = func() ([]byte, error) { return nil, errors.New("permission denied") }
	if _, err := ResolveMiseStore(MiseStoreResolveOptions{Enroll: true}); err == nil || !strings.Contains(err.Error(), "/proc/self/mountinfo") {
		t.Fatalf("unreadable mountinfo must fail closed, got %v", err)
	}

	// Inject valid mountinfo + statx mount ID (including octal-escaped space in mount point).
	statxMountID = func(int) (uint64, error) { return 77, nil }
	readProcMountinfo = func() ([]byte, error) {
		return []byte("77 29 8:1 / /mnt/big\\040drive rw,relatime - ext4 /dev/sdb1 rw\n"), nil
	}
	resA, err := ResolveMiseStore(MiseStoreResolveOptions{Enroll: true})
	if err != nil {
		t.Fatalf("enroll extA via real mountinfo parser: %v", err)
	}
	if resA.Pin.MountPoint != "/mnt/big drive" || resA.Pin.FSType != "ext4" {
		t.Fatalf("parsed mountinfo = %+v, want (/mnt/big drive, ext4)", resA.Pin)
	}

	// Switching mise_store to a new canonical path re-enrolls on launch.
	cfgPath := filepath.Join(home, ".config", "yolo-jail", "config.toml")
	if err := os.WriteFile(cfgPath, []byte(`mise_store = "`+extB+`"`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	resB, err := ResolveMiseStore(MiseStoreResolveOptions{Enroll: true})
	if err != nil {
		t.Fatalf("switch to extB: %v", err)
	}
	if resB.Path != extB || resB.PinStatus != MiseStorePinEnrolled || resB.Pin.CanonicalPath != extB {
		t.Fatalf("switch to extB got %+v", resB)
	}
}

func TestEnsureGlobalStorageDoesNotCreateGlobalMiseOnConfiguredFailure(t *testing.T) {
	setupMiseStoreTestHome(t, `mise_store = "/definitely-missing-mise-store-target"`+"\n")
	if err := EnsureGlobalStorage(nil); err != nil {
		t.Fatalf("EnsureGlobalStorage: %v", err)
	}
	if _, err := ResolveMiseStore(MiseStoreResolveOptions{Enroll: true, EnsureDefault: true}); err == nil {
		t.Fatal("expected ResolveMiseStore to fail on missing target")
	}
	if _, err := os.Stat(paths.GlobalMise()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("GlobalMise must not exist after EnsureGlobalStorage + configured failure, stat err=%v", err)
	}
}
