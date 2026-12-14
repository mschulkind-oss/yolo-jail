//go:build linux

package entrypoint

import (
	"fmt"
	"sort"
	"strings"

	"golang.org/x/sys/unix"
)

// These are already separate binds in the jail's mount namespace. Read-only is
// a per-mount attribute: neither operation changes the backing superblock or the
// host's original mounts. Unlike ctxinject, no cross-namespace clone is needed.
func makeContextMountReadOnly(root string, mounts []contextKernelMount) error {
	return protectContextMount(root, mounts, recursiveContextReadOnly, remountContextReadOnly)
}

func protectContextMount(root string, mounts []contextKernelMount, recursive func(string) error, remount func(contextKernelMount) error) error {
	if err := recursive(root); err != nil {
		// Older kernels or runtime syscall filters may lack mount_setattr. Bind
		// remount is per mount (never a superblock remount), and keeps every child.
		recursiveErr := err
		var children []contextKernelMount
		for _, m := range mounts {
			if !m.ro && (m.dest == root || strings.HasPrefix(m.dest, root+"/")) {
				children = append(children, m)
			}
		}
		sort.Slice(children, func(i, j int) bool { return len(children[i].dest) > len(children[j].dest) })
		for _, dest := range children {
			if err := remount(dest); err != nil {
				return fmt.Errorf("recursive mount_setattr: %v; bind remount %q: %w", recursiveErr, dest.dest, err)
			}
		}
	}
	return nil
}

func recursiveContextReadOnly(root string) error {
	fd, err := unix.Open(root, unix.O_PATH|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	return unix.MountSetattr(fd, "", unix.AT_EMPTY_PATH|unix.AT_RECURSIVE, &unix.MountAttr{Attr_set: unix.MOUNT_ATTR_RDONLY})
}

func remountContextReadOnly(m contextKernelMount) error {
	dest := m.dest
	fd, err := unix.Open(dest, unix.O_PATH|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	// Use mountinfo's per-mount options, not statfs bits (whose RELATIME bit
	// differs, and which do not report every VFS attribute such as nosymfollow).
	flags := uintptr(unix.MS_STRICTATIME)
	for _, option := range strings.Split(m.options, ",") {
		switch option {
		case "nosuid":
			flags |= unix.MS_NOSUID
		case "nodev":
			flags |= unix.MS_NODEV
		case "noexec":
			flags |= unix.MS_NOEXEC
		case "nosymfollow":
			flags |= unix.MS_NOSYMFOLLOW
		case "noatime":
			flags = flags&^unix.MS_STRICTATIME | unix.MS_NOATIME
		case "nodiratime":
			flags |= unix.MS_NODIRATIME
		case "relatime":
			flags = flags&^unix.MS_STRICTATIME | unix.MS_RELATIME
		}
	}
	return unix.Mount("", fmt.Sprintf("/proc/self/fd/%d", fd), "", flags|unix.MS_BIND|unix.MS_REMOUNT|unix.MS_RDONLY, "")
}
