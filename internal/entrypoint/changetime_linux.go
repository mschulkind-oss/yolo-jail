//go:build linux

package entrypoint

import (
	"syscall"
	"time"
)

func statChangeTime(st *syscall.Stat_t) time.Time {
	return time.Unix(st.Ctim.Unix())
}
