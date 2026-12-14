//go:build linux

package approvalqueue

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// waitBrowserGroupExit leaves the leader unreaped, reserving its PGID. pidfds
// observe actual exits, including a descendant that closed stderr before exit.
func waitBrowserGroupExit(pgid int) error {
	deadline := time.Now().Add(guard)
	for {
		entries, err := os.ReadDir("/proc")
		if err != nil {
			return err
		}
		var watched []unix.PollFd
		closeWatched := func() {
			for _, p := range watched {
				unix.Close(int(p.Fd))
			}
		}
		for _, entry := range entries {
			pid, err := strconv.Atoi(entry.Name())
			if err != nil {
				continue
			}
			group, err := unix.Getpgid(pid)
			if errors.Is(err, syscall.ESRCH) || (err == nil && group != pgid) {
				continue
			}
			if err != nil {
				closeWatched()
				return err
			}
			b, err := os.ReadFile("/proc/" + entry.Name() + "/stat")
			if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ESRCH) {
				continue
			}
			if err != nil {
				closeWatched()
				return err
			}
			end := strings.LastIndexByte(string(b), ')')
			fields := strings.Fields(string(b[end+1:]))
			if end < 0 || len(fields) < 3 {
				closeWatched()
				return fmt.Errorf("malformed process stat for PID %d", pid)
			}
			if fields[2] != strconv.Itoa(pgid) || fields[0] == "Z" || fields[0] == "X" {
				continue
			}
			fd, err := unix.PidfdOpen(pid, 0)
			if errors.Is(err, syscall.ESRCH) {
				continue
			}
			if err != nil {
				closeWatched()
				return err
			}
			// Revalidate membership after pinning the process, so PID reuse
			// cannot turn the observation into a wait on an unrelated process.
			current, err := unix.Getpgid(pid)
			if errors.Is(err, syscall.ESRCH) || (err == nil && current != pgid) {
				unix.Close(fd)
				continue
			}
			if err != nil {
				unix.Close(fd)
				closeWatched()
				return err
			}
			watched = append(watched, unix.PollFd{Fd: int32(fd), Events: unix.POLLIN})
		}
		if len(watched) == 0 {
			return nil
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			closeWatched()
			return fmt.Errorf("browser group %d did not exit within %s", pgid, guard)
		}
		browserGroupExitWatching()
		_, err = unix.Poll(watched, int(remaining.Milliseconds())+1)
		closeWatched()
		if err != nil && !errors.Is(err, syscall.EINTR) {
			return err
		}
		if err == nil {
			exited := false
			for _, p := range watched {
				exited = exited || p.Revents&unix.POLLIN != 0
			}
			if !exited {
				return fmt.Errorf("browser group %d did not exit within %s", pgid, guard)
			}
		}
		// Rescan only after a process-exit event (or interrupted syscall),
		// accounting for descendants forked during graceful shutdown.
	}
}
