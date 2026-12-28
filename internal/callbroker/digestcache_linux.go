//go:build linux

package callbroker

import "syscall"

func newFileStatKey(st *syscall.Stat_t) fileStatKey {
	return fileStatKey{
		dev:     st.Dev,
		ino:     st.Ino,
		size:    st.Size,
		mode:    st.Mode,
		mtimeNS: st.Mtim.Nano(),
		ctimeNS: st.Ctim.Nano(),
	}
}
