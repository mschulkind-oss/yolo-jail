//go:build linux

package run

import (
	"syscall"
	"time"
)

// statChangeTime is st's inode change time (st_ctim). The attach receipt reads it so a file
// rewritten in place, or with its size and mtime kept, still changes the stamp.
func statChangeTime(st *syscall.Stat_t) time.Time {
	return time.Unix(st.Ctim.Unix())
}
