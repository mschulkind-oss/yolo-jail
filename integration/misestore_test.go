package integration

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

// TestMiseStoreSelectsExternalDirOnLinuxRootlessPodman verifies STR-D1..STR-D6 end to end
// on a real Linux rootless-Podman host: an explicit user-scope `mise_store` mounts at /mise,
// reads and writes land in the selected directory, GlobalMise() is neither created nor
// modified, and `yolo stores` / `yolo prune` target the selected store.
func TestMiseStoreSelectsExternalDirOnLinuxRootlessPodman(t *testing.T) {
	requireJail(t)
	if runtime.GOOS != "linux" {
		t.Skip("mise_store is supported only on Linux rootless Podman (STR-D4)")
	}
	if os.Getenv("YOLO_VERSION") != "" {
		t.Skip("nested jails keep /mise and cannot verify host rootless Podman mise_store")
	}
	out, err := exec.Command("podman", "info", "--format", "{{.Host.Security.Rootless}}").Output()
	if err != nil || strings.TrimSpace(string(out)) != "true" {
		t.Skipf("requires Linux rootless Podman (got %q, err=%v)", strings.TrimSpace(string(out)), err)
	}

	extMise, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	seed := filepath.Join(extMise, "seed-from-host.txt")
	if err := os.WriteFile(seed, []byte("hello-from-external-mise-store\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	dir := writeProject(t, `{}`)
	home := withPrivateFixtureYoloStore(t)
	if err := os.WriteFile(filepath.Join(home, ".config", "yolo-jail", "config.jsonc"),
		[]byte(`{"mise_store": `+strconv.Quote(extMise)+`}`), 0o644); err != nil {
		t.Fatal(err)
	}

	r := runYolo(t, dir,
		`cat /mise/seed-from-host.txt && echo written-in-jail > /mise/from-jail.txt`)
	if r.rc != 0 {
		t.Fatalf("jail launch with mise_store failed: rc %d\nstdout: %s\nstderr: %s", r.rc, r.stdout, r.stderr)
	}
	if !strings.Contains(r.stdout, "hello-from-external-mise-store") {
		t.Fatalf("expected seeded file from external mise_store at /mise:\n%s", r.stdout)
	}
	got, err := os.ReadFile(filepath.Join(extMise, "from-jail.txt"))
	if err != nil || strings.TrimSpace(string(got)) != "written-in-jail" {
		t.Fatalf("expected jail write in external mise_store, got %q err=%v", string(got), err)
	}

	// Default GlobalMise() must not have been created.
	defaultMise := filepath.Join(os.Getenv("HOME"), ".local", "share", "yolo-jail", "mise")
	if _, err := os.Stat(defaultMise); !os.IsNotExist(err) {
		t.Fatalf("default GlobalMise() must not be created when mise_store is set; stat err=%v", err)
	}

	// Host identity pin and store marker must exist after first host launch (STR-D2).
	if _, err := os.Stat(filepath.Join(extMise, ".yolo-mise-store")); err != nil {
		t.Fatalf("expected .yolo-mise-store marker in external store: %v", err)
	}
	pinPath := filepath.Join(os.Getenv("HOME"), ".local", "share", "yolo-jail", "mise-store-identity.json")
	if _, err := os.Stat(pinPath); err != nil {
		t.Fatalf("expected host identity pin at %s: %v", pinPath, err)
	}

	// `yolo stores --json` reports the external mise_store row.
	storesRes := runYoloCLI(t, dir, "stores", "--json", "--no-record")
	if storesRes.rc != 0 {
		t.Fatalf("yolo stores failed: rc %d\nstdout: %s\nstderr: %s", storesRes.rc, storesRes.stdout, storesRes.stderr)
	}
	if !strings.Contains(storesRes.stdout, extMise) || !strings.Contains(storesRes.stdout, `"mise_store"`) {
		t.Fatalf("expected external mise_store row in yolo stores --json:\n%s", storesRes.stdout)
	}

	// `yolo prune --dedup-global` excludes the external mise store (STR-D6).
	pruneRes := runYoloCLI(t, dir, "prune", "--dedup-global")
	if pruneRes.rc != 0 {
		t.Fatalf("yolo prune failed: rc %d\nstdout: %s\nstderr: %s", pruneRes.rc, pruneRes.stdout, pruneRes.stderr)
	}
	if !strings.Contains(pruneRes.stdout, "external mise_store and inactive default mise/ excluded") {
		t.Fatalf("expected STR-D6 dedup exclusion note in yolo prune output:\n%s", pruneRes.stdout)
	}
}
