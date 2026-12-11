package image

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

func writeFlakePair(t *testing.T, dir, nixBody, lockBody string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "flake.nix"), []byte(nixBody), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "flake.lock"), []byte(lockBody), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestCopierCacheKeySensitivityAndInputs(t *testing.T) {
	dir := t.TempDir()
	writeFlakePair(t, dir, "{ outputs = _: {}; }\n", `{"version":7}`)

	base := copierCacheKeyForSystem(dir, "x86_64-linux")
	if len(base) != 64 || strings.TrimLeft(base, "0123456789abcdef") != "" {
		t.Fatalf("copierCacheKeyForSystem = %q, want 64-char lowercase hex", base)
	}
	if again := copierCacheKeyForSystem(dir, "x86_64-linux"); again != base {
		t.Fatalf("copierCacheKeyForSystem is not deterministic: %q != %q", again, base)
	}

	// Changing flake.nix changes the key.
	otherNix := t.TempDir()
	writeFlakePair(t, otherNix, "{ outputs = _: { a = 1; }; }\n", `{"version":7}`)
	if k := copierCacheKeyForSystem(otherNix, "x86_64-linux"); k == base {
		t.Errorf("key did not change when flake.nix changed: %q", k)
	}

	// Changing flake.lock changes the key.
	otherLock := t.TempDir()
	writeFlakePair(t, otherLock, "{ outputs = _: {}; }\n", `{"version":8}`)
	if k := copierCacheKeyForSystem(otherLock, "x86_64-linux"); k == base {
		t.Errorf("key did not change when flake.lock changed: %q", k)
	}

	// Changing host Nix system across all four supported targets changes the key.
	seen := map[string]string{}
	for _, sys := range []string{"x86_64-linux", "aarch64-linux", "x86_64-darwin", "aarch64-darwin"} {
		k := copierCacheKeyForSystem(dir, sys)
		if k == "" {
			t.Fatalf("copierCacheKeyForSystem(%q) = empty, want key", sys)
		}
		if prev, dup := seen[k]; dup {
			t.Errorf("systems %q and %q share key %q", prev, sys, k)
		}
		seen[k] = sys
	}

	// hostNixSystem maps supported Go OS/arch pairs and rejects unsupported ones.
	if got := hostNixSystem("linux", "amd64"); got != "x86_64-linux" {
		t.Errorf("hostNixSystem(linux, amd64) = %q, want x86_64-linux", got)
	}
	if got := hostNixSystem("linux", "arm64"); got != "aarch64-linux" {
		t.Errorf("hostNixSystem(linux, arm64) = %q, want aarch64-linux", got)
	}
	if got := hostNixSystem("darwin", "amd64"); got != "x86_64-darwin" {
		t.Errorf("hostNixSystem(darwin, amd64) = %q, want x86_64-darwin", got)
	}
	if got := hostNixSystem("darwin", "arm64"); got != "aarch64-darwin" {
		t.Errorf("hostNixSystem(darwin, arm64) = %q, want aarch64-darwin", got)
	}
	for _, pair := range [][2]string{{"windows", "amd64"}, {"linux", "386"}, {"freebsd", "amd64"}} {
		if got := hostNixSystem(pair[0], pair[1]); got != "" {
			t.Errorf("hostNixSystem(%q, %q) = %q, want empty", pair[0], pair[1], got)
		}
	}
}

func TestCopierCacheKeyReturnsEmptyOnMissingOrUnsupportedInputs(t *testing.T) {
	if got := copierCacheKey(""); got != "" {
		t.Errorf("empty repoRoot key = %q, want empty", got)
	}

	noLock := t.TempDir()
	if err := os.WriteFile(filepath.Join(noLock, "flake.nix"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := copierCacheKeyForSystem(noLock, "x86_64-linux"); got != "" {
		t.Errorf("missing flake.lock key = %q, want empty", got)
	}

	noNix := t.TempDir()
	if err := os.WriteFile(filepath.Join(noNix, "flake.lock"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := copierCacheKeyForSystem(noNix, "x86_64-linux"); got != "" {
		t.Errorf("missing flake.nix key = %q, want empty", got)
	}

	unreadable := t.TempDir()
	if err := os.Mkdir(filepath.Join(unreadable, "flake.nix"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(unreadable, "flake.lock"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := copierCacheKeyForSystem(unreadable, "x86_64-linux"); got != "" {
		t.Errorf("directory flake.nix key = %q, want empty", got)
	}

	valid := t.TempDir()
	writeFlakePair(t, valid, "{}", "{}")
	for _, badSys := range []string{"", "i686-linux", "x86_64-windows"} {
		if got := copierCacheKeyForSystem(valid, badSys); got != "" {
			t.Errorf("unsupported system %q key = %q, want empty", badSys, got)
		}
	}
}

func TestCopierCacheRecordPathAndAtomicWrite(t *testing.T) {
	bd := withBuildDir(t)
	const key = "deadbeef01234567"
	wantPath := filepath.Join(paths.BuildDir(), "image-copiers", key)
	if got := copierCachePath(key); got != wantPath {
		t.Fatalf("copierCachePath(%q) = %q, want %q", key, got, wantPath)
	}

	const firstSP = "/nix/store/aaa-skopeo-1.0"
	const secondSP = "/nix/store/bbb-skopeo-1.1"
	writeCopierCache(key, firstSP)
	data, err := os.ReadFile(wantPath)
	if err != nil {
		t.Fatalf("cache file not written: %v", err)
	}
	if string(data) != firstSP+"\n" {
		t.Errorf("cache content = %q, want %q", string(data), firstSP+"\n")
	}

	writeCopierCache(key, secondSP)
	data, err = os.ReadFile(wantPath)
	if err != nil {
		t.Fatalf("cache file not overwritten: %v", err)
	}
	if string(data) != secondSP+"\n" {
		t.Errorf("overwritten content = %q, want %q", string(data), secondSP+"\n")
	}

	// Atomic rename leaves no temp files behind.
	entries, err := os.ReadDir(filepath.Join(bd, "image-copiers"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != key {
		t.Errorf("image-copiers entries = %v, want only [%s]", entries, key)
	}

	// Unwritable cache dir never panics.
	bdBlocked := withBuildDir(t)
	if err := os.MkdirAll(bdBlocked, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bdBlocked, "image-copiers"), []byte("blocker"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeCopierCache(key, firstSP)
}

func TestIsValidCopierStorePathRejectsNonStorePrefix(t *testing.T) {
	for _, bad := range []string{"", "nix/store/abc", "/usr/bin/skopeo", "/nix/store/definitely-missing-copier-xyz"} {
		if isValidCopierStorePath(bad) {
			t.Errorf("isValidCopierStorePath(%q) = true, want false", bad)
		}
	}
}
