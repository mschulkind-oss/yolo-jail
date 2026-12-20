package macosuser

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/pidlock"
)

func leaseHost(t *testing.T) (podmanHost, *fakePodman, *int) {
	t.Helper()
	f := newFake(t, ok(pwInspect(t, "running", `[]`, "")))
	h := pwHost(t, f)
	stops := new(int)
	h.runBounded = func(bound time.Duration, _ string, args ...string) ([]byte, error) {
		if bound != 30*time.Second || strings.Join(args, " ") != "machine stop yolo-workloads" {
			t.Errorf("unexpected stop: %v %v", bound, args)
		}
		*stops++ // protected by the lifecycle lock, just like the actual stop command
		return nil, nil
	}
	return h, f, stops
}

func TestPodmanWorkloadsLeasesRetainConcurrentJails(t *testing.T) {
	h, _, stops := leaseHost(t)
	first, err := ensurePodmanWorkloads(h)
	if err != nil {
		t.Fatal(err)
	}
	second, err := ensurePodmanWorkloads(h)
	if err != nil {
		t.Fatal(err)
	}
	if live, err := pruneWorkloadsLeases(h); err != nil || live != 2 {
		t.Fatalf("live=%d err=%v", live, err)
	}
	if err := first.Release(); err != nil {
		t.Fatal(err)
	}
	if *stops != 0 {
		t.Fatal("stopped with a live jail")
	}
	if err := first.Release(); err != nil {
		t.Fatal(err)
	}
	if err := second.Release(); err != nil {
		t.Fatal(err)
	}
	if *stops != 1 {
		t.Fatalf("stops=%d, want 1", *stops)
	}
	if live, err := pruneWorkloadsLeases(h); err != nil || live != 0 {
		t.Fatalf("live=%d err=%v", live, err)
	}
}

func TestPodmanWorkloadsLeasesPruneDeadHolders(t *testing.T) {
	h, _, stops := leaseHost(t)
	dir := workloadsLeasesDir(h)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	stale := filepath.Join(dir, "stale.lease")
	if err := os.WriteFile(stale, []byte("123456\n"), 0600); err != nil {
		t.Fatal(err)
	}
	h.alive = func(pid int) bool { return pid != 123456 }
	ready, err := ensurePodmanWorkloads(h)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(stale); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stale lease retained: %v", err)
	}
	if err := ready.Release(); err != nil {
		t.Fatal(err)
	}
	if *stops != 1 {
		t.Fatalf("stops=%d", *stops)
	}
}

func TestPodmanWorkloadsLeaseConcurrentRelease(t *testing.T) {
	h, _, stops := leaseHost(t)
	const n = 8
	releases := make([]func() error, n)
	for i := range releases {
		ready, err := ensurePodmanWorkloads(h)
		if err != nil {
			t.Fatal(err)
		}
		releases[i] = ready.Release
	}
	var wg sync.WaitGroup
	for _, release := range releases {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := release(); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if *stops != 1 {
		t.Fatalf("stops=%d, want only final release", *stops)
	}
}

func TestPodmanWorkloadsLeaseStopFailureIsActionable(t *testing.T) {
	h, _, _ := leaseHost(t)
	h.runBounded = func(_ time.Duration, _ string, _ ...string) ([]byte, error) {
		return nil, errors.New("stop failed: podman stderr")
	}
	ready, err := ensurePodmanWorkloads(h)
	if err != nil {
		t.Fatal(err)
	}
	err = ready.Release()
	if err == nil || !strings.Contains(err.Error(), "stop failed: podman stderr\n") || !strings.Contains(err.Error(), "\npodman machine stop yolo-workloads\n") {
		t.Fatalf("bad error: %v", err)
	}
}

func TestPodmanWorkloadsLeaseStartSharesStopLock(t *testing.T) {
	h, _, stops := leaseHost(t)
	ready, err := ensurePodmanWorkloads(h)
	if err != nil {
		t.Fatal(err)
	}
	stopping, resume := make(chan struct{}), make(chan struct{})
	base := h.runBounded
	h.runBounded = func(bound time.Duration, bin string, args ...string) ([]byte, error) {
		close(stopping)
		<-resume
		return base(bound, bin, args...)
	}
	// This session acquired with the original host seam. Use its lease path with the gated seam.
	entries, err := os.ReadDir(workloadsLeasesDir(h))
	if err != nil || len(entries) != 1 {
		t.Fatalf("leases=%v err=%v", entries, err)
	}
	_ = ready
	done := make(chan error, 1)
	go func() {
		done <- releaseWorkloadsLease(h, "/podman", filepath.Join(workloadsLeasesDir(h), entries[0].Name()))
	}()
	<-stopping
	if lock, err := pidlock.Acquire(h.lockPath, pidlock.NoWait, nil); !errors.Is(err, pidlock.ErrHeld) {
		if lock != nil {
			lock.Release()
		}
		t.Errorf("stop did not hold lifecycle lock: %v", err)
	}
	close(resume)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if *stops != 1 {
		t.Fatalf("stops=%d", *stops)
	}
}

func TestPodmanWorkloadsLeaseMalformedHolderNeverStops(t *testing.T) {
	h, _, stops := leaseHost(t)
	ready, err := ensurePodmanWorkloads(h)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workloadsLeasesDir(h), "unknown.lease"), []byte("not a PID"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := ready.Release(); err == nil {
		t.Fatal("unknown holder was treated as dead")
	}
	if *stops != 0 {
		t.Fatal("stopped with unknown holder")
	}
}

func TestPodmanWorkloadsLeaseReclaimsAfterSocketFailure(t *testing.T) {
	h, f, stops := leaseHost(t)
	f.inspects = []fakeResult{ok(pwInspect(t, "stopped", `[]`, ""))}
	f.notSock = true
	if _, err := ensurePodmanWorkloads(h); err == nil {
		t.Fatal("unusable socket admitted")
	}
	if *stops != 1 {
		t.Fatalf("started VM left running after refusal: stops=%d", *stops)
	}
}

func TestPodmanWorkloadsLeaseRecognizesLiveProcess(t *testing.T) {
	if !workloadsHolderAlive(podmanHost{}, os.Getpid()) {
		t.Fatal("current process considered dead")
	}
}
