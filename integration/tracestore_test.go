package integration

import (
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// traceStoreDir is the suite-owned isolated trace store root set by setUpTraceStore.
// Empty under -short and until runSuite creates it.
var traceStoreDir string

// setUpTraceStore gives each `go test ./integration` run a private trace store root via
// YOLO_TRACE_STORE_DIR so no test launch writes to the machine's ~/.local/share/yolo-jail/logs/traces
// or trace-sources, even when runStore degrades, ambientHome is used, or isolateHome symlinks
// .local/share/yolo-jail back to the machine's global store.
func setUpTraceStore() {
	dir, err := os.MkdirTemp("", "yolo-integration-traces-")
	if err != nil {
		degraded("creating the run's isolated trace store: %v", err)
		return
	}
	if r, err := filepath.EvalSymlinks(dir); err == nil {
		dir = r
	}
	traceStoreDir = dir
	_ = os.Setenv(paths.TraceStoreDirEnv, dir)
	log.Printf("[integration] this run's isolated trace store: %s", dir)
}

func tearDownTraceStore() {
	_ = os.Unsetenv(paths.TraceStoreDirEnv)
	if traceStoreDir == "" {
		return
	}
	dir := traceStoreDir
	traceStoreDir = ""
	makeTreeRemovable(dir)
	if err := removeAllFn(dir); err == nil {
		return
	}
	_ = unshareRemoveAll(detectRuntime(), dir)
	if err := removeAllFn(dir); err != nil {
		log.Printf("[integration] could not remove this run's trace store %s: %v", dir, err)
	}
}

// TestIntegrationTraceStoreIsolatesEvenWithSymlinkedGlobalStorage pins under -short that:
//   - setUpTraceStore sets YOLO_TRACE_STORE_DIR to a private directory and tearDownTraceStore removes it;
//   - even when HOME/.local/share/yolo-jail is symlinked back to a machine global store,
//     paths.TracesDir() and paths.TraceSourcesDir() resolve inside the isolated trace store;
//   - launchEnvironment preserves YOLO_TRACE_STORE_DIR for every child launch.
func TestIntegrationTraceStoreIsolatesEvenWithSymlinkedGlobalStorage(t *testing.T) {
	savedDir := traceStoreDir
	savedEnv, hadEnv := os.LookupEnv(paths.TraceStoreDirEnv)
	t.Cleanup(func() {
		traceStoreDir = savedDir
		if hadEnv {
			_ = os.Setenv(paths.TraceStoreDirEnv, savedEnv)
		} else {
			_ = os.Unsetenv(paths.TraceStoreDirEnv)
		}
	})

	machineHome := resolvedTempDir(t)
	machineStorage := paths.GlobalStorageUnder(machineHome)
	if err := os.MkdirAll(machineStorage, 0o700); err != nil {
		t.Fatal(err)
	}

	isolatedHome := resolvedTempDir(t)
	if err := os.MkdirAll(filepath.Join(isolatedHome, ".local", "share"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(machineStorage, filepath.Join(isolatedHome, yoloStoreRel)); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", isolatedHome)

	setUpTraceStore()
	if traceStoreDir == "" {
		t.Fatal("setUpTraceStore did not create an isolated trace store")
	}
	createdDir := traceStoreDir

	if got, want := os.Getenv(paths.TraceStoreDirEnv), createdDir; got != want {
		t.Fatalf("%s = %q, want %q", paths.TraceStoreDirEnv, got, want)
	}
	if got, want := paths.TracesDir(), filepath.Join(createdDir, "traces"); got != want {
		t.Errorf("paths.TracesDir() = %q, want %q (not under %s)", got, want, machineStorage)
	}
	if got, want := paths.TraceSourcesDir(), filepath.Join(createdDir, "trace-sources"); got != want {
		t.Errorf("paths.TraceSourcesDir() = %q, want %q (not under %s)", got, want, machineStorage)
	}
	if strings.HasPrefix(paths.TracesDir(), machineStorage) {
		t.Errorf("TracesDir %q leaked into machine storage %q", paths.TracesDir(), machineStorage)
	}
	if strings.HasPrefix(paths.TraceSourcesDir(), machineStorage) {
		t.Errorf("TraceSourcesDir %q leaked into machine storage %q", paths.TraceSourcesDir(), machineStorage)
	}

	env := launchEnvironment(runConfig{})
	wantKV := paths.TraceStoreDirEnv + "=" + createdDir
	if !slices.Contains(env, wantKV) {
		t.Errorf("launchEnvironment did not preserve %q", wantKV)
	}

	tearDownTraceStore()
	if _, err := os.Stat(createdDir); !os.IsNotExist(err) {
		t.Errorf("tearDownTraceStore left %s behind: %v", createdDir, err)
	}
}

// TestIntegrationLaunchTracesDoNotWriteToHostStore pins that a real timed launch in the
// integration suite writes traces to the suite's isolated trace store and never to hostHome's
// ~/.local/share/yolo-jail/logs/traces or trace-sources.
func TestIntegrationLaunchTracesDoNotWriteToHostStore(t *testing.T) {
	requireJail(t)
	if traceStoreDir == "" {
		t.Fatal("integration suite has no isolated trace store (setUpTraceStore did not run)")
	}
	dir := writeProject(t, `{}`)
	r := runYolo(t, dir, "echo TRACE-ISOLATED", withEnv("YOLO_TIMING=1"))
	if r.rc != 0 || !strings.Contains(r.stdout, "TRACE-ISOLATED") {
		t.Fatalf("timed launch failed (rc %d):\n%s", r.rc, r.combined())
	}
	entries, err := os.ReadDir(paths.TracesDir())
	if err != nil || len(entries) == 0 {
		t.Fatalf("expected trace entry in isolated TracesDir %s, got err=%v entries=%d",
			paths.TracesDir(), err, len(entries))
	}
	if hostHome != "" {
		hostStorage := paths.GlobalStorageUnder(hostHome)
		if strings.HasPrefix(paths.TracesDir(), hostStorage) {
			t.Errorf("isolated TracesDir %s is inside host storage %s", paths.TracesDir(), hostStorage)
		}
		if strings.HasPrefix(paths.TraceSourcesDir(), hostStorage) {
			t.Errorf("isolated TraceSourcesDir %s is inside host storage %s", paths.TraceSourcesDir(), hostStorage)
		}
	}
}
