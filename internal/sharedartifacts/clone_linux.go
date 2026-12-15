//go:build linux

package sharedartifacts

import (
	"fmt"
	"io/fs"
	"os"

	"golang.org/x/sys/unix"
)

const platformCloneMechanism = "reflink"

var ficloneSyscall = unix.IoctlFileClone

func cloneFilePath(src, dst string, perm fs.FileMode) error {
	sf, err := os.Open(src)
	if err != nil {
		return err
	}
	defer sf.Close()

	df, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	if err := ficloneSyscall(int(df.Fd()), int(sf.Fd())); err != nil {
		_ = df.Close()
		_ = os.Remove(dst)
		switch err {
		case unix.EXDEV, unix.EOPNOTSUPP, unix.ENOTTY, unix.EINVAL, unix.ENOSYS, unix.EPERM:
			return fmt.Errorf("%w: %w", errCloneUnsupported, err)
		}
		return err
	}
	if err := df.Close(); err != nil {
		return err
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
	return linuxFSName(int64(st.Type)), avail, nil
}

func linuxFSName(fsType int64) string {
	switch fsType {
	case unix.BTRFS_SUPER_MAGIC:
		return "btrfs"
	case unix.XFS_SUPER_MAGIC:
		return "xfs"
	case unix.EXT4_SUPER_MAGIC:
		return "ext4"
	case unix.TMPFS_MAGIC:
		return "tmpfs"
	case unix.OVERLAYFS_SUPER_MAGIC:
		return "overlayfs"
	case unix.NFS_SUPER_MAGIC:
		return "nfs"
	default:
		return fmt.Sprintf("linux-0x%x", fsType)
	}
}
