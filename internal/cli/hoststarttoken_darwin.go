//go:build darwin

package cli

import (
	"time"

	"golang.org/x/sys/unix"
)

// platformProcStart reads pid's P_starttime from kern.proc.pid.
func platformProcStart(pid int) (time.Time, bool) {
	kp, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil {
		return time.Time{}, false
	}
	sec, nsec := kp.Proc.P_starttime.Unix()
	if sec == 0 && nsec == 0 {
		return time.Time{}, false
	}
	return time.Unix(sec, nsec), true
}
