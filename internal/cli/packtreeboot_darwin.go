package cli

import (
	"fmt"

	"golang.org/x/sys/unix"
)

// packTreeBootID is the host's boot identity (BG-D13): kern.boottime as <sec>:<usec>, "" when the
// sysctl is unreadable or reports no boot time. A variable so a test injects it.
var packTreeBootID = func() string {
	tv, err := unix.SysctlTimeval("kern.boottime")
	if err != nil || tv.Sec <= 0 {
		return ""
	}
	return fmt.Sprintf("%d:%d", tv.Sec, tv.Usec)
}
