//go:build linux

package storagetiers

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// readMountinfo is injectable for tests.
var readMountinfo = func() ([]byte, error) { return os.ReadFile("/proc/self/mountinfo") }

// statxMountID is injectable for tests.
var statxMountID = func(fd int) (uint64, error) {
	var stx unix.Statx_t
	if err := unix.Statx(fd, "", unix.AT_EMPTY_PATH, unix.STATX_MNT_ID, &stx); err != nil {
		return 0, err
	}
	if stx.Mask&unix.STATX_MNT_ID == 0 {
		return 0, fmt.Errorf("the kernel did not return a mount ID")
	}
	return stx.Mnt_id, nil
}

// probeMount resolves the mount covering root by its statx mount ID in /proc/self/mountinfo. An
// unreadable mountinfo, or an ID absent from it, is an error: admission never guesses a mount.
func probeMount(root string) (MountIdentity, error) {
	fd, err := unix.Open(root, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return MountIdentity{}, err
	}
	defer unix.Close(fd)
	id, err := statxMountID(fd)
	if err != nil {
		return MountIdentity{}, fmt.Errorf("statx %s: %w", root, err)
	}
	data, err := readMountinfo()
	if err != nil {
		return MountIdentity{}, fmt.Errorf("read /proc/self/mountinfo: %w", err)
	}
	for _, line := range strings.Split(string(data), "\n") {
		sep := strings.Index(line, " - ")
		if sep < 0 {
			continue
		}
		pre := strings.Fields(line[:sep])
		post := strings.Fields(line[sep+3:])
		if len(pre) < 6 || len(post) < 2 {
			continue
		}
		n, err := strconv.ParseUint(pre[0], 10, 64)
		if err != nil || n != id {
			continue
		}
		// noexec is a per-mount option (pre[5]) or a superblock option (post[2]); both count.
		opts := strings.Split(pre[5], ",")
		if len(post) >= 3 {
			opts = append(opts, strings.Split(post[2], ",")...)
		}
		return MountIdentity{MountID: id, MountPoint: unescapeMountinfo(pre[4]),
			FSType: post[0], Options: opts}, nil
	}
	return MountIdentity{}, fmt.Errorf("mount ID %d for %s is not in /proc/self/mountinfo", id, root)
}

// unescapeMountinfo decodes the \040-style octal escapes mountinfo uses for space, tab, newline
// and backslash.
func unescapeMountinfo(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			if v, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(v))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}
