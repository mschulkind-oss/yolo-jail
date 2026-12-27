//go:build unix

package check

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
)

// probeSIGTERMReaping starts a long-running probe in its own process group,
// sends SIGTERM after WaitMS, and verifies that both the main process and its
// entire process group exit cleanly within GraceMS.
func probeSIGTERMReaping(ctx context.Context, bin string, prefixArgs []string, sc *ShutdownCase, add func(Finding)) {
	waitDur := time.Duration(sc.WaitMS) * time.Millisecond
	if waitDur <= 0 {
		waitDur = 200 * time.Millisecond
	}
	graceDur := time.Duration(sc.GraceMS) * time.Millisecond
	if graceDur <= 0 {
		graceDur = 2 * time.Second
	}

	base, err := os.MkdirTemp("", "goldfish-sigterm-*")
	if err != nil {
		add(Finding{
			ID:       "gc-sigterm-reaping",
			Level:    0,
			Advisory: true,
			OK:       false,
			Detail:   fmt.Sprintf("could not create temp dir: %v", err),
		})
		return
	}
	defer os.RemoveAll(base)

	cwd := filepath.Join(base, "cwd")
	home := filepath.Join(base, "home")
	_ = os.MkdirAll(cwd, 0o755)
	_ = os.MkdirAll(home, 0o755)

	fullArgs := append(append([]string{}, prefixArgs...), sc.Args...)
	cmd := exec.CommandContext(ctx, bin, fullArgs...)
	if !sc.UseCallerCwd {
		cmd.Dir = cwd
	}
	cmd.Env = replaceEnv(os.Environ(), map[string]string{
		"HOME":            home,
		"XDG_CONFIG_HOME": home,
		"XDG_CACHE_HOME":  home,
		"XDG_DATA_HOME":   home,
		"XDG_STATE_HOME":  home,
		"NO_COLOR":        "1",
	})
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	if err := cmd.Start(); err != nil {
		add(Finding{
			ID:       "gc-sigterm-reaping",
			Level:    0,
			Advisory: true,
			OK:       false,
			Detail:   fmt.Sprintf("shutdown_probe %v failed to start: %v", sc.Args, err),
			Fix:      "Verify shutdown_probe args in goldfish.json launch a long-running command.",
		})
		return
	}

	pgid := cmd.Process.Pid
	done := make(chan error, 1)
	go func() {
		done <- cmd.Wait()
	}()

	// Give the process time to start and spawn any children.
	select {
	case <-done:
		add(Finding{
			ID:       "gc-sigterm-reaping",
			Level:    0,
			Advisory: true,
			OK:       false,
			Detail:   fmt.Sprintf("shutdown_probe %v exited before SIGTERM was sent (after <%s)", sc.Args, waitDur),
			Fix:      "Point shutdown_probe at a command that stays running long enough to receive SIGTERM.",
		})
		return
	case <-time.After(waitDur):
	case <-ctx.Done():
		_ = syscall.Kill(-pgid, syscall.SIGKILL)
		return
	}

	startTerm := time.Now()
	_ = syscall.Kill(pgid, syscall.SIGTERM)

	select {
	case <-done:
		elapsed := time.Since(startTerm)
		// Brief settle window for children in the process group to exit.
		deadline := time.Now().Add(200 * time.Millisecond)
		for time.Now().Before(deadline) {
			if err := syscall.Kill(-pgid, 0); errors.Is(err, syscall.ESRCH) {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		if err := syscall.Kill(-pgid, 0); !errors.Is(err, syscall.ESRCH) {
			_ = syscall.Kill(-pgid, syscall.SIGKILL)
			add(Finding{
				ID:       "gc-sigterm-reaping",
				Level:    0,
				Advisory: true,
				OK:       false,
				Detail:   fmt.Sprintf("shutdown_probe %v exited in %s on SIGTERM, but orphaned child process(es) remained in pgid %d", sc.Args, elapsed.Round(time.Millisecond), pgid),
				Fix:      "Put spawned child workers in a process group (Setpgid) and forward SIGTERM so no orphans remain.",
			})
			return
		}
		add(Finding{
			ID:       "gc-sigterm-reaping",
			Level:    0,
			Advisory: true,
			OK:       true,
			Detail:   fmt.Sprintf("shutdown_probe %v exited cleanly on SIGTERM in %s with zero orphaned children", sc.Args, elapsed.Round(time.Millisecond)),
		})
	case <-time.After(graceDur):
		_ = syscall.Kill(-pgid, syscall.SIGKILL)
		<-done
		add(Finding{
			ID:       "gc-sigterm-reaping",
			Level:    0,
			Advisory: true,
			OK:       false,
			Detail:   fmt.Sprintf("shutdown_probe %v did not exit within %s after SIGTERM (killed)", sc.Args, graceDur),
			Fix:      "Handle SIGTERM promptly and shut down child workers within a bounded drain window.",
		})
	}
}
