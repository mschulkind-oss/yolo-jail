package check

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/storage"
)

func TestCheckMiseStoreReadOnlyUnpinnedPinnedMismatchAndCutover(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("mise_store is supported only on Linux rootless Podman")
	}
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	extDir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	wsDir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("YOLO_VERSION", "")

	cfgDir := filepath.Dir(paths.UserConfigPath())
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "config.toml"), []byte("mise_store = "+strconv.Quote(extDir)+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	probe := func(p string) (storage.MiseStoreMountIdentity, error) {
		return storage.MiseStoreMountIdentity{MountPoint: "/mnt/data", FSType: "ext4"}, nil
	}
	noContainers := func(argv []string, dir string, env []string, timeout time.Duration) ExecResult {
		if len(argv) >= 2 && argv[0] == "podman" && argv[1] == "ps" {
			return ExecResult{Ran: true, RC: 0, Stdout: ""}
		}
		return ExecResult{}
	}

	// 1. Unpinned external store: read-only check accepts it, does NOT write identity pin,
	// and does NOT create GlobalMise().
	var buf bytes.Buffer
	r := newReporter(&buf, false)
	o := &Options{
		Workspace:           wsDir,
		MiseStoreMountProbe: probe,
		PathExists:          func(p string) bool { _, e := os.Stat(p); return e == nil },
		Getenv:              os.Getenv,
		Exec:                noContainers,
	}
	o.checkMiseStore(r, "podman")
	if r.failed != 0 {
		t.Fatalf("expected 0 failures for unpinned valid external store, got %d:\n%s", r.failed, buf.String())
	}
	if !strings.Contains(buf.String(), extDir) || !strings.Contains(buf.String(), "unpinned") {
		t.Fatalf("expected unpinned external path in output, got:\n%s", buf.String())
	}
	if _, err := os.Stat(paths.MiseStoreIdentityPath()); !os.IsNotExist(err) {
		t.Fatalf("yolo check must not write mise-store-identity.json; stat err=%v", err)
	}
	if _, err := os.Stat(paths.GlobalMise()); !os.IsNotExist(err) {
		t.Fatalf("yolo check must not create GlobalMise() when mise_store is set; stat err=%v", err)
	}

	// 2. Enroll (simulating first host launch) and verify pinned status.
	if _, err := storage.ResolveMiseStore(storage.MiseStoreResolveOptions{
		InJail:     false,
		Workspace:  wsDir,
		Enroll:     true,
		ProbeMount: probe,
	}); err != nil {
		t.Fatalf("enroll: %v", err)
	}
	buf.Reset()
	r = newReporter(&buf, false)
	o.checkMiseStore(r, "podman")
	if r.failed != 0 {
		t.Fatalf("expected 0 failures for pinned external store, got %d:\n%s", r.failed, buf.String())
	}
	if !strings.Contains(buf.String(), "mount identity pinned") {
		t.Fatalf("expected pinned status in output, got:\n%s", buf.String())
	}

	// 3. Mismatched mount identity: check reports [FAIL].
	o.MiseStoreMountProbe = func(p string) (storage.MiseStoreMountIdentity, error) {
		return storage.MiseStoreMountIdentity{MountPoint: "/", FSType: "btrfs"}, nil
	}
	buf.Reset()
	r = newReporter(&buf, false)
	o.checkMiseStore(r, "podman")
	if r.failed == 0 {
		t.Fatalf("expected failure on mount identity mismatch, got:\n%s", buf.String())
	}

	// 4. Live container holding a different /mise source: check reports cutover warning.
	o.MiseStoreMountProbe = probe
	mountsJSON, _ := json.Marshal([]map[string]string{
		{"Destination": "/mise", "Source": paths.GlobalMise(), "Type": "bind"},
	})
	o.Exec = func(argv []string, dir string, env []string, timeout time.Duration) ExecResult {
		if len(argv) >= 2 && argv[0] == "podman" && argv[1] == "ps" {
			return ExecResult{Ran: true, RC: 0, Stdout: "yolo-old-ws running\n"}
		}
		if len(argv) >= 2 && argv[0] == "podman" && argv[1] == "inspect" {
			return ExecResult{Ran: true, RC: 0, Stdout: string(mountsJSON)}
		}
		return ExecResult{}
	}
	buf.Reset()
	r = newReporter(&buf, false)
	o.checkMiseStore(r, "podman")
	if r.warned == 0 || !strings.Contains(buf.String(), "yolo-old-ws") || !strings.Contains(buf.String(), "cutover pending") {
		t.Fatalf("expected live cutover warning naming yolo-old-ws, got:\n%s", buf.String())
	}
}
