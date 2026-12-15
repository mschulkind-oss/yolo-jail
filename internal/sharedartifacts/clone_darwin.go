//go:build darwin

package sharedartifacts

import (
	"fmt"
	"io/fs"
	"os"

	"golang.org/x/sys/unix"
)

const platformCloneMechanism = "clonefile"

var clonefileSyscall = unix.Clonefile

func cloneFilePath(src, dst string, perm fs.FileMode) error {
	if err := clonefileSyscall(src, dst, unix.CLONE_NOFOLLOW|unix.CLONE_NOOWNERCOPY); err != nil {
		switch err {
		case unix.ENOTSUP, unix.EOPNOTSUPP, unix.EXDEV, unix.ENOSYS, unix.EPERM:
			return fmt.Errorf("%w: clonefile: %v", errCloneUnsupported, err)
		}
		return &os.LinkError{Op: "clonefile", Old: src, New: dst, Err: err}
	}
	return os.Chmod(dst, perm)
}

func probeDirFilesystem(dir string) (fsName string, availBytes uint64, err error) {
	var st unix.Statfs_t
	if err := unix.Statfs(dir, &st); err != nil {
		return "unknown", 0, err
	}
	avail := uint64(0)
	if st.Bavail > 0 && st.Bsize > 0 {
		avail = st.Bavail * uint64(st.Bsize)
	}
	name := unix.ByteSliceToString(st.Fstypename[:])
	if name == "" {
		name = "unknown"
	}
	return name, avail, nil
}
