//go:build darwin

package callbroker

import "syscall"

func newFileStatKey(st *syscall.Stat_t) fileStatKey {
	return fileStatKey{
		dev:     uint64(st.Dev), //nolint:unconvert // widths differ per platform
		ino:     st.Ino,
		size:    st.Size,
		mode:    uint32(st.Mode),
		mtimeNS: st.Mtimespec.Nano(),
		ctimeNS: st.Ctimespec.Nano(),
	}
}
