//go:build darwin

package run

import (
	"os"
	"time"

	"golang.org/x/sys/unix"
)

func osProcessStartTime() (time.Time, string) {
	kp, err := unix.SysctlKinfoProc("kern.proc.pid", os.Getpid())
	if err != nil || kp == nil || int(kp.Proc.P_pid) != os.Getpid() {
		return time.Time{}, "sysctl kern.proc.pid unavailable"
	}
	sec, nsec := kp.Proc.P_starttime.Unix()
	if sec <= 0 {
		return time.Time{}, "sysctl kern.proc.pid start time unavailable"
	}
	return time.Unix(sec, nsec), ""
}
