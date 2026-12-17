package cli

import (
	"net"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/hostservice"
	"github.com/mschulkind-oss/yolo-jail/internal/testtmp"
)

// TestPackUpgradeDaemonEndsWithItsKeeper pins the keeper-liveness watch: the pack-upgrade daemon
// serves until the process it was started for (--end-with-pid) is gone, then returns on its own,
// rather than outliving that launch to the host-daemon deadline. The keeper is stood in for by a
// child that the test kills; the daemon's return is the event awaited, not a timer.
func TestPackUpgradeDaemonEndsWithItsKeeper(t *testing.T) {
	saved := hostservice.ProcessPollInterval
	hostservice.ProcessPollInterval = 10 * time.Millisecond
	t.Cleanup(func() { hostservice.ProcessPollInterval = saved })

	keeper := exec.Command("sleep", "600")
	if err := keeper.Start(); err != nil {
		t.Skipf("no sleep to stand in for a keeper: %v", err)
	}
	t.Cleanup(func() { _ = keeper.Process.Kill(); _ = keeper.Wait() })

	dir := testtmp.ShortDir()
	sock := filepath.Join(dir, "d.sock")
	done := make(chan int, 1)
	go func() {
		done <- runPackUpgradeDaemon([]string{
			"--socket", sock,
			"--live-dir", filepath.Join(dir, "live"),
			"--end-with-pid", strconv.Itoa(keeper.Process.Pid),
		})
	}()

	// The daemon is serving while its keeper lives: the event awaited is its socket accepting a
	// connection. A return before that is an early exit and fails here; the deadline is a failure
	// guard only.
	guard := time.Now().Add(30 * time.Second)
	for served := false; !served; {
		select {
		case rc := <-done:
			t.Fatalf("daemon returned (rc=%d) before serving while its keeper was still running", rc)
		default:
		}
		if conn, err := net.Dial("unix", sock); err == nil {
			_ = conn.Close()
			served = true
		} else if time.Now().After(guard) {
			t.Fatal("pack-upgrade daemon never served its socket")
		} else {
			runtime.Gosched()
		}
	}

	_ = keeper.Process.Kill()
	_ = keeper.Wait()

	select {
	case rc := <-done:
		if rc != 0 {
			t.Fatalf("daemon exit rc = %d, want 0", rc)
		}
	case <-time.After(30 * time.Second): // failure guard only; the pass condition is the return
		t.Fatal("pack-upgrade daemon outlived its keeper")
	}
}
