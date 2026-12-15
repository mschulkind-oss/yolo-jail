package run

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/macosuser"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	yoloruntime "github.com/mschulkind-oss/yolo-jail/internal/runtime"
)

func TestConcurrentLaunchWaitsBeforeStagingAndTakesWarmAttachFastPath(t *testing.T) {
	home := packHome(t)
	writeUserPacks(t, home, `["claude"]`)
	ws := t.TempDir()
	cname := yoloruntime.JailName(ws, "podman-self")
	marker := fakePodmanExecOnPath(t)

	// Stage a tree as Launch 1 would, but do NOT write .live yet: Launch 1 is still
	// starting the container and holds launchLockPath(cname).
	var prepOut, prepErr bytes.Buffer
	prep := dispatchOptions(t, ws, "podman", &prepOut, &prepErr, nil)
	tree, _, _, err := prep.stagePacks(cname)
	if err != nil {
		t.Fatalf("stagePacks: %v\n%s", err, prepErr.String())
	}

	lockPath := launchLockPath(cname)
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
		t.Fatal(err)
	}
	lock, err := acquireWorkspaceLock(lockPath, ws, lockNotices{})
	if err != nil {
		t.Fatalf("acquireWorkspaceLock: %v", err)
	}
	defer lock.Close()

	var stdout syncBuffer
	var stderr syncBuffer
	waitingCh := make(chan struct{})
	var signalled bool
	watched := writerFunc(func(p []byte) (int, error) {
		n, err := stderr.Write(p)
		if !signalled && strings.Contains(stderr.String(), "Waiting for concurrent jail launch") {
			signalled = true
			close(waitingCh)
		}
		return n, err
	})

	var execRec [][]string
	o := dispatchOptions(t, ws, "podman", &bytes.Buffer{}, &bytes.Buffer{}, &execRec)
	o.Stdout = &stdout
	o.Stderr = watched
	o.Timing = true
	o.Exec = mockRunningPodmanExec(cname, &execRec)

	rcCh := make(chan int, 1)
	go func() {
		rcCh <- Run(*o)
	}()

	select {
	case <-waitingCh:
	case rc := <-rcCh:
		t.Fatalf("Run() exited %d before waiting on concurrent launch lock\nstdout:\n%s\nstderr:\n%s",
			rc, stdout.String(), stderr.String())
	case <-time.After(15 * time.Second):
		t.Fatalf("timed out waiting for concurrent launch notice\nstderr:\n%s", stderr.String())
	}

	// While Launch 1 still holds the lock, Launch 2 must NOT have run pack refresh or staging.
	if data, err := os.ReadFile(paths.WorkspaceLogPath(ws, HostPerfLogName)); err == nil {
		perfSoFar := string(data)
		for _, span := range []string{"launch.refresh_configured_packs", "launch.stage_packs", "launch.prepare_pack_pins"} {
			if strings.Contains(perfSoFar, span) {
				t.Errorf("concurrent launch ran %s before waiting on workspace lock; perf log:\n%s",
					span, perfSoFar)
			}
		}
	}

	// Launch 1 finishes starting the container: writes .live and releases the lock.
	if err := writeLivePackTree(cname, tree); err != nil {
		t.Fatalf("writeLivePackTree: %v", err)
	}
	lock.Close()

	var rc int
	select {
	case rc = <-rcCh:
	case <-time.After(15 * time.Second):
		t.Fatalf("Run() did not finish after lock release\nstderr:\n%s", stderr.String())
	}
	if rc != 0 {
		t.Fatalf("Run() = %d, want 0\nstdout:\n%s\nstderr:\n%s", rc, stdout.String(), stderr.String())
	}

	perfLog := readPerfLog(t, ws)
	if !strings.Contains(perfLog, "launch.wait_concurrent_launch") {
		t.Errorf("expected launch.wait_concurrent_launch span in perf log:\n%s", perfLog)
	}
	if strings.Contains(perfLog, "launch.refresh_configured_packs") {
		t.Errorf("concurrent launch ran launch.refresh_configured_packs instead of warm-attaching; perf log:\n%s", perfLog)
	}
	if strings.Contains(perfLog, "launch.stage_packs") {
		t.Errorf("concurrent launch ran launch.stage_packs instead of warm-attaching; perf log:\n%s", perfLog)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Errorf("concurrent launch did not exec into container (marker %s): %v", marker, err)
	}
}

func TestConcurrentMacosUserLaunchWaitsBeforeStaging(t *testing.T) {
	home := packHome(t)
	writeUserPacks(t, home, `["claude"]`)
	ws := t.TempDir()
	cname := macosUserJailName(ws, macosuser.ModeAccount)

	lockPath := launchLockPath(cname)
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
		t.Fatal(err)
	}
	lock, err := acquireWorkspaceLock(lockPath, ws, lockNotices{})
	if err != nil {
		t.Fatalf("acquireWorkspaceLock: %v", err)
	}
	defer lock.Close()

	var stdout syncBuffer
	var stderr syncBuffer
	waitingCh := make(chan struct{})
	var signalled bool
	watched := writerFunc(func(p []byte) (int, error) {
		n, err := stderr.Write(p)
		if !signalled && strings.Contains(stderr.String(), "Waiting for concurrent jail launch") {
			signalled = true
			close(waitingCh)
		}
		return n, err
	})

	o := dispatchOptions(t, ws, "macos-user", &bytes.Buffer{}, &bytes.Buffer{}, nil)
	o.Stdout = &stdout
	o.Stderr = watched
	o.Timing = true
	o.MacosUserRun = func(_ *jsonx.OrderedMap, _ string, _, _ []string, _, _ string, _ macosuser.HomeOverlay,
		_ macosuser.HostContext, _ bool, _ *jsonx.OrderedMap, _ []packload.BlockedTool, _ macosuser.JailDaemons) int {
		return 0
	}

	rcCh := make(chan int, 1)
	go func() {
		rcCh <- Run(*o)
	}()

	select {
	case <-waitingCh:
	case rc := <-rcCh:
		t.Fatalf("Run() exited %d before waiting on concurrent launch lock\nstdout:\n%s\nstderr:\n%s",
			rc, stdout.String(), stderr.String())
	case <-time.After(15 * time.Second):
		t.Fatalf("timed out waiting for concurrent launch notice\nstderr:\n%s", stderr.String())
	}

	if data, err := os.ReadFile(paths.WorkspaceLogPath(ws, HostPerfLogName)); err == nil {
		perfSoFar := string(data)
		for _, span := range []string{"launch.refresh_configured_packs", "launch.stage_packs", "launch.prepare_pack_pins"} {
			if strings.Contains(perfSoFar, span) {
				t.Errorf("concurrent macos-user launch ran %s before waiting on workspace lock; perf log:\n%s",
					span, perfSoFar)
			}
		}
	}

	lock.Close()

	var rc int
	select {
	case rc = <-rcCh:
	case <-time.After(15 * time.Second):
		t.Fatalf("Run() did not finish after lock release\nstderr:\n%s", stderr.String())
	}
	if rc != 0 {
		t.Fatalf("Run() = %d, want 0\nstdout:\n%s\nstderr:\n%s", rc, stdout.String(), stderr.String())
	}

	perfLog := readPerfLog(t, ws)
	if !strings.Contains(perfLog, "launch.wait_concurrent_launch") {
		t.Errorf("expected launch.wait_concurrent_launch span in perf log:\n%s", perfLog)
	}
}
