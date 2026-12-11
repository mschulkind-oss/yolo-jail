//go:build darwin

package run

import (
	"os"

	"golang.org/x/sys/unix"
)

// platformCloneFileInDir clones the file at path p to name in dir, never following a link at the
// source and failing with EEXIST rather than replacing name.
func platformCloneFileInDir(p string, dir *os.File, name string) error {
	return unix.Clonefileat(unix.AT_FDCWD, p, int(dir.Fd()), name, unix.CLONE_NOFOLLOW|unix.CLONE_NOOWNERCOPY)
}
