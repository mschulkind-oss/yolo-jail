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
	knownDead := make(map[int]string)
	for {
		if !time.Now().Before(deadline) {
			return fmt.Errorf("browser group %d did not exit within %s", pgid, guard)
		}
		entries, err := os.ReadDir("/proc")
		if err != nil {
			return err
		}
		browserGroupCensusRead(pgid)
		transition := false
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
			if errors.Is(err, syscall.ESRCH) {
				// An unclassified entry may have been an owned member that
				// forked after ReadDir, then exited before inspection.
				transition = true
				continue
			}
			if err == nil && group != pgid {
				continue
			}
			if err != nil {
				closeWatched()
				return err
			}
			b, err := os.ReadFile("/proc/" + entry.Name() + "/stat")
			if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ESRCH) {
				transition = true
				continue
			}
			if err != nil {
				closeWatched()
				return err
			}
			end := strings.LastIndexByte(string(b), ')')
			fields := strings.Fields(string(b[end+1:]))
			if end < 0 || len(fields) < 20 {
				closeWatched()
				return fmt.Errorf("malformed process stat for PID %d", pid)
			}
			if fields[2] != strconv.Itoa(pgid) {
				transition = true
				continue
			}
			if fields[0] == "Z" || fields[0] == "X" {
				// A newly observed dead incarnation may have forked a child
				// omitted by this census. A known zombie cannot fork again.
				if knownDead[pid] != fields[19] {
					transition = true
					knownDead[pid] = fields[19]
				}
				continue
			}
			fd, err := unix.PidfdOpen(pid, 0)
			if errors.Is(err, syscall.ESRCH) {
				transition = true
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
				transition = true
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
			if transition {
				// No watches is not quiescence when inspection observed an
				// exit or identity change since the non-atomic census.
				continue
			}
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
