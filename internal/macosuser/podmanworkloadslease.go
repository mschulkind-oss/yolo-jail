package macosuser

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/pidlock"
)

// The lifecycle lock covers prune, start, lease publication, release and stop together: a new
// jail cannot race the last jail's stop. Each session gets a unique file, even in the same PID.
func workloadsLeasesDir(h podmanHost) string {
	return filepath.Join(filepath.Dir(h.lockPath), "yolo-workloads-leases")
}

func workloadsHolderAlive(h podmanHost, pid int) bool {
	if h.alive != nil {
		return h.alive(pid)
	}
	err := syscall.Kill(pid, 0)
	return !errors.Is(err, syscall.ESRCH)
}

// Unknown liveness is retained. A malformed/unreadable lease refuses a stop rather than
// mistaking an unqueryable jail for an exited one.
func pruneWorkloadsLeases(h podmanHost) (int, error) {
	dir := workloadsLeasesDir(h)
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	live := 0
	for _, entry := range entries {
		path := filepath.Join(dir, entry.Name())
		body, err := os.ReadFile(path)
		if err != nil {
			return 0, err
		}
		pid, err := strconv.Atoi(strings.TrimSpace(string(body)))
		if err != nil || pid <= 0 {
			return 0, fmt.Errorf("invalid holder PID in %s; inspect the lease before retrying: yolo check", path)
		}
		if workloadsHolderAlive(h, pid) {
			live++
			continue
		}
		if err := os.Remove(path); err != nil {
			return 0, err
		}
	}
	return live, nil
}

// acquireWorkloadsLease is called only while the lifecycle lock is held.
func acquireWorkloadsLease(h podmanHost, bin string) (func() error, error) {
	dir := workloadsLeasesDir(h)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	f, err := os.CreateTemp(dir, "session-*.lease")
	if err != nil {
		return nil, err
	}
	path := f.Name()
	_, writeErr := fmt.Fprintln(f, os.Getpid())
	closeErr := f.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		_ = os.Remove(path)
		return nil, err
	}
	var once sync.Once
	var releaseErr error
	return func() error {
		once.Do(func() { releaseErr = releaseWorkloadsLease(h, bin, path) })
		return releaseErr
	}, nil
}

func releaseWorkloadsLease(h podmanHost, bin, path string) error {
	lock, err := pidlock.Acquire(h.lockPath, pidlock.Mode{Wait: true, Bound: 30 * time.Second}, h.onWait)
	if err != nil {
		return workloadsStopError(fmt.Errorf("cannot take lifecycle lock: %w", err))
	}
	defer lock.Release()
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return workloadsStopError(err)
	}
	return stopIdleWorkloads(h, bin)
}

func workloadsStopError(err error) error {
	return fmt.Errorf("could not reclaim the yolo-workloads VM's RAM: %w\nStop it after the remaining jails exit:\npodman machine stop yolo-workloads\nThen run: yolo check", err)
}

func stopIdleWorkloads(h podmanHost, bin string) error {
	live, err := pruneWorkloadsLeases(h)
	if err != nil {
		return workloadsStopError(err)
	}
	if live != 0 {
		return nil
	}
	// Only the reserved yolo-owned name is ever stopped, never a user's other machine.
	if _, err := workloadsRunBounded(h, 30*time.Second, bin, "machine", "stop", PodmanWorkloadsMachine); err != nil {
		return workloadsStopError(err)
	}
	return nil
}
