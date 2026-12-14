//go:build darwin

package approvalqueue

import (
	"errors"
	"fmt"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// kqueue supplies actual exit events without reaping the browser's leader or
// adopting any other test's children.
func waitBrowserGroupExit(pgid int) error {
	deadline := time.Now().Add(guard)
	knownDead := make(map[int]unix.Timeval)
	for {
		if !time.Now().Before(deadline) {
			return fmt.Errorf("browser group %d did not exit within %s", pgid, guard)
		}
		rows, err := unix.SysctlKinfoProcSlice("kern.proc.pgrp", pgid)
		if err != nil {
			return err
		}
		browserGroupCensusRead(pgid)
		kq, err := unix.Kqueue()
		if err != nil {
			return err
		}
		transition := false
		var changes []unix.Kevent_t
		for _, row := range rows {
			if int(row.Eproc.Pgid) != pgid {
				continue
			}
			if row.Proc.P_stat == 5 || row.Proc.P_stat == 6 {
				pid := int(row.Proc.P_pid)
				if birth, known := knownDead[pid]; !known || birth != row.Proc.P_starttime {
					transition = true
					knownDead[pid] = row.Proc.P_starttime
				}
			} else {
				changes = append(changes, unix.Kevent_t{Ident: uint64(row.Proc.P_pid), Filter: unix.EVFILT_PROC,
					Flags: unix.EV_ADD | unix.EV_ONESHOT, Fflags: unix.NOTE_EXIT})
			}
		}
		if len(changes) == 0 {
			unix.Close(kq)
			if transition {
				// First-observed dead members cannot prove that their last
				// children were included in this census.
				continue
			}
			return nil
		}
		if _, err := unix.Kevent(kq, changes, nil, nil); err != nil {
			unix.Close(kq)
			if errors.Is(err, syscall.ESRCH) || errors.Is(err, syscall.EINTR) {
				continue
			}
			return err
		}
		// Pin the watched incarnation: registration by PID alone could race
		// an exit/reuse and otherwise wait for an unrelated process.
		changed := false
		for _, row := range rows {
			if int(row.Eproc.Pgid) != pgid || row.Proc.P_stat == 5 || row.Proc.P_stat == 6 {
				continue
			}
			current, err := unix.SysctlKinfoProcSlice("kern.proc.pid", int(row.Proc.P_pid))
			if err != nil {
				unix.Close(kq)
				return err
			}
			if len(current) != 1 || current[0].Proc.P_starttime != row.Proc.P_starttime || int(current[0].Eproc.Pgid) != pgid {
				changed = true
			}
		}
		if changed {
			unix.Close(kq)
			continue
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			unix.Close(kq)
			return fmt.Errorf("browser group %d did not exit within %s", pgid, guard)
		}
		events := make([]unix.Kevent_t, len(changes))
		timeout := unix.NsecToTimespec(remaining.Nanoseconds())
		browserGroupExitWatching()
		n, err := unix.Kevent(kq, nil, events, &timeout)
		unix.Close(kq)
		if err != nil {
			if errors.Is(err, syscall.EINTR) || errors.Is(err, syscall.ESRCH) {
				continue
			}
			return err
		}
		if err == nil && n == 0 {
			return fmt.Errorf("browser group %d did not exit within %s", pgid, guard)
		}
		for _, event := range events[:n] {
			if event.Flags&unix.EV_ERROR != 0 && event.Data != 0 && syscall.Errno(event.Data) != syscall.ESRCH {
				return syscall.Errno(event.Data)
			}
		}
		// Membership is re-read after exit/registration events, not on a timer.
	}
}
