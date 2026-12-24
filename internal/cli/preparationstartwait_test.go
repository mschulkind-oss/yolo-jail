package cli

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/pidlock"
)

// A builder that holds worker.lock but has not published control.endpoint yet is the start-up window.
// The second registration of one launch reaches it while the first has spawned it: that call must
// wait for the endpoint, not report the builder unreachable. The window is held open by blocking the
// builder inside its executable-identity read, which runs after the lease is taken and before Listen.
func TestALaunchWaitsForAStartingBuilderToPublishItsEndpoint(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	t.Setenv("HOME", t.TempDir())
	root := preparationRoot()
	exe := run.SelfExecPath()
	savedGuard := preparationEndpointBound
	preparationEndpointBound = preparationTestGuard
	t.Cleanup(func() { preparationEndpointBound = savedGuard })
	savedDigest := preparationBinaryDigest
	t.Cleanup(func() { preparationBinaryDigest = savedDigest })
	reached, gate := make(chan struct{}), make(chan struct{})
	var gateOnce, once sync.Once
	preparationBinaryDigest = func(path string) (string, error) {
		once.Do(func() {
			close(reached)
			<-gate
		})
		return savedDigest(path)
	}

	ctx, cancel := context.WithCancel(context.Background())
	builderDone := make(chan error, 1)
	saved := preparationSpawn
	preparationSpawn = func() error {
		go func() {
			builderDone <- runPreparationWorkerReady(ctx, root, exe, nil, func(context.Context) error { return nil }, nil)
		}()
		return nil
	}
	t.Cleanup(func() {
		preparationSpawn = saved
		gateOnce.Do(func() { close(gate) })
		cancel()
		select {
		case err := <-builderDone:
			if err != nil && !errors.Is(err, context.Canceled) {
				t.Errorf("builder exit: %v", err)
			}
		case <-time.After(preparationTestGuard):
			t.Error("builder did not exit after cancellation")
		}
	})

	if err := ensurePreparationScheduler(); err != nil {
		t.Fatalf("first registration failed: %v", err)
	}
	awaitBuilderLease(t, reached)

	second := make(chan error, 1)
	go func() { second <- ensurePreparationScheduler() }()
	// Negative window: the second registration must not return while the builder is unpublished.
	select {
	case err := <-second:
		t.Fatalf("second registration returned %v before the builder published its endpoint", err)
	case <-time.After(200 * time.Millisecond):
	}
	gateOnce.Do(func() { close(gate) })
	select {
	case err := <-second:
		if err != nil {
			t.Fatalf("second registration warned about a builder that started cleanly: %v", err)
		}
	case <-time.After(preparationTestGuard):
		t.Fatal("second registration did not finish after the builder published")
	}
}

// A builder that never publishes is a real failure: the wait ends at its bound and says so.
func TestAStartingBuilderThatNeverPublishesFailsAtItsBound(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	t.Setenv("HOME", t.TempDir())
	root := preparationRoot()
	if err := ensurePreparationRoot(root); err != nil {
		t.Fatal(err)
	}
	lock, err := pidlock.Acquire(filepath.Join(root, "worker.lock"), pidlock.NoWait, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	savedGuard := preparationEndpointBound
	preparationEndpointBound = 50 * time.Millisecond
	t.Cleanup(func() { preparationEndpointBound = savedGuard })

	err = ensurePreparationScheduler()
	if err == nil {
		t.Fatal("a builder that never published its endpoint was reported as started")
	}
	if got := err.Error(); !strings.Contains(got, "did not publish") {
		t.Fatalf("the failure does not say the builder never published its endpoint: %v", got)
	}
}

func awaitBuilderLease(t *testing.T, reached <-chan struct{}) {
	t.Helper()
	select {
	case <-reached:
	case <-time.After(preparationTestGuard):
		t.Fatal("builder never took its lease")
	}
}
