//go:build darwin

package entrypoint

import "golang.org/x/sys/unix"

// platformCloneFileAt clones the file at path from to name in the directory dirfd. It never
// follows a link at the source (CLONE_NOFOLLOW), gives the clone the caller as owner
// (CLONE_NOOWNERCOPY), and fails with EEXIST rather than replace name.
func platformCloneFileAt(from string, dirfd int, name string) error {
	return unix.Clonefileat(unix.AT_FDCWD, from, dirfd, name, unix.CLONE_NOFOLLOW|unix.CLONE_NOOWNERCOPY)
}
