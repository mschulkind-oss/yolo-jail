//go:build linux

package approvalqueue

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func waitBrowserFixturePidfd(fd int) error {
	deadline := time.Now().Add(guard)
	for {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return fmt.Errorf("fixture process did not exit within %s", guard)
		}
		fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
		_, err := unix.Poll(fds, int(remaining.Milliseconds())+1)
		if err == syscall.EINTR {
			continue
		}
		if err != nil {
			return err
		}
		if fds[0].Revents&unix.POLLIN == 0 {
			return fmt.Errorf("fixture exit event missing: revents=%d", fds[0].Revents)
		}
		return nil
	}
}

// The launcher forks AFTER the real /proc census, then becomes a zombie BEFORE
// that census is inspected. Its writer is absent from the census. The actual
// cleanup call site must re-inspect rather than reap/delete on an empty watch set.
func TestBrowserCleanupRechecksForkAfterCensus(t *testing.T) {
	dir := t.TempDir()
	profile, written := filepath.Join(dir, "profile"), filepath.Join(dir, "written")
	if err := os.Mkdir(profile, 0700); err != nil {
		t.Fatal(err)
	}
	release, send, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer release.Close()
	defer send.Close()
	ready, readyWriter, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer ready.Close()
	cmd := exec.Command(os.Args[0], "-test.run=^TestBrowserFixtureProcess$")
	cmd.Env = append(replaceEnv(os.Environ(), browserFixtureProcessEnv, "fork-after-census"),
		"BROWSER_FIXTURE_PROFILE="+profile, "BROWSER_FIXTURE_WRITTEN="+written)
	cmd.ExtraFiles = []*os.File{release, readyWriter}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		readyWriter.Close()
		t.Fatal(err)
	}
	readyWriter.Close()
	leaderFD, err := unix.PidfdOpen(cmd.Process.Pid, 0)
	if err != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		_ = cmd.Wait()
		t.Fatal(err)
	}
	defer unix.Close(leaderFD)
	reaped := false
	writerFD := -1
	defer func() {
		if writerFD >= 0 {
			_ = unix.PidfdSendSignal(writerFD, unix.SIGKILL, nil, 0)
			if err := waitBrowserFixturePidfd(writerFD); err != nil {
				t.Error(err)
			}
			unix.Close(writerFD)
		}
		if !reaped {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			_ = cmd.Wait()
		}
	}()

	previousCensus, previousWatching := browserGroupCensusRead, browserGroupExitWatching
	defer func() { browserGroupCensusRead, browserGroupExitWatching = previousCensus, previousWatching }()
	var once sync.Once
	browserGroupCensusRead = func(pgid int) {
		if pgid != cmd.Process.Pid {
			return
		}
		once.Do(func() {
			if _, err := send.Write([]byte{1}); err != nil {
				t.Error(err)
				return
			}
			line, err := bufio.NewReader(ready).ReadString('\n')
			if err != nil {
				t.Error(err)
				return
			}
			pid, err := strconv.Atoi(strings.TrimSpace(line))
			if err != nil {
				t.Error(err)
				return
			}
			writerFD, err = unix.PidfdOpen(pid, 0)
			if err != nil {
				t.Error(err)
				return
			}
			if err := waitBrowserFixturePidfd(leaderFD); err != nil {
				t.Error(err)
			}
		})
	}
	watching := make(chan struct{}, 1)
	browserGroupExitWatching = func() {
		select {
		case watching <- struct{}{}:
		default:
		}
	}
	type stopResult struct {
		stopped bool
		err     error
	}
	finished := make(chan stopResult, 1)
	go func() {
		stopped, err := stopHeadlessBrowserProcess(cmd, func() error { return nil }, func() (bool, error) { return true, nil })
		finished <- stopResult{stopped, err}
	}()
	select {
	case <-watching:
		if cmd.ProcessState != nil {
			t.Error("leader reaped before newly forked writer exited")
		}
		if _, err := os.Stat(profile); err != nil {
			t.Errorf("profile released before newly forked writer exited: %v", err)
		}
	case result := <-finished:
		finished <- result
		t.Error("cleanup falsely proved quiescence from the pre-fork census")
	case <-time.After(guard):
		t.Error("cleanup did not watch the newly forked writer")
	}
	if _, err := send.Write([]byte{2}); err != nil {
		t.Error(err)
	}
	var result stopResult
	select {
	case result = <-finished:
	case <-time.After(guard):
		t.Fatal("cleanup did not finish after writer release")
	}
	reaped = result.stopped
	if !result.stopped || result.err != nil {
		t.Errorf("stopped=%t error=%v", result.stopped, result.err)
	}
	if writerFD < 0 {
		t.Fatal("fork-after-census handshake did not pin the writer")
	}
	if err := waitBrowserFixturePidfd(writerFD); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(written); err != nil {
		t.Fatalf("writer did not complete its profile write: %v", err)
	}
	if err := os.RemoveAll(profile); err != nil {
		t.Fatal(err)
	}
}
