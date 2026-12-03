//go:build linux

package storage

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/sys/unix"
)

// readProcMountinfo is injectable for unit tests.
var readProcMountinfo = func() ([]byte, error) {
	return os.ReadFile("/proc/self/mountinfo")
}

// statxMountID is injectable for unit tests.
var statxMountID = func(fd int) (uint64, error) {
	var stx unix.Statx_t
	if err := unix.Statx(fd, "", unix.AT_EMPTY_PATH, unix.STATX_MNT_ID, &stx); err != nil {
		return 0, err
	}
	if stx.Mask&unix.STATX_MNT_ID == 0 {
		return 0, nil
	}
	return stx.Mnt_id, nil
}

func probeMiseStoreMount(canonicalPath string) (MiseStoreMountIdentity, error) {
	fd, err := unix.Open(canonicalPath, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return MiseStoreMountIdentity{}, fmt.Errorf("open %s: %w", canonicalPath, err)
	}
	defer unix.Close(fd)

	mntID, err := statxMountID(fd)
	if err != nil {
		return MiseStoreMountIdentity{}, fmt.Errorf("statx %s: %w", canonicalPath, err)
	}
	data, err := readProcMountinfo()
	if err != nil {
		return MiseStoreMountIdentity{}, fmt.Errorf("read /proc/self/mountinfo: %w", err)
	}
	id, ok := parseMountinfoForID(data, mntID, canonicalPath)
	if !ok {
		return MiseStoreMountIdentity{}, fmt.Errorf("mount id %d for %s not found in /proc/self/mountinfo", mntID, canonicalPath)
	}
	return id, nil
}

func readMiseStoreMarkerNoFollow(canonicalDir string) (string, error) {
	dirfd, err := unix.Open(canonicalDir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return "", err
	}
	defer unix.Close(dirfd)

	fd, err := unix.Openat(dirfd, MiseStoreMarkerName, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		if errors.Is(err, unix.ENOENT) {
			return "", os.ErrNotExist
		}
		if errors.Is(err, unix.ELOOP) {
			return "", fmt.Errorf("%s is a symbolic link (refused by O_NOFOLLOW)", MiseStoreMarkerName)
		}
		return "", err
	}
	f := os.NewFile(uintptr(fd), MiseStoreMarkerName)
	defer f.Close()

	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return "", err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG {
		return "", fmt.Errorf("%s is not a regular file", MiseStoreMarkerName)
	}
	b, err := io.ReadAll(io.LimitReader(f, 256))
	if err != nil {
		return "", err
	}
	id := strings.TrimSpace(string(b))
	if id == "" {
		return "", fmt.Errorf("%s is empty", MiseStoreMarkerName)
	}
	return id, nil
}

func ensureMiseStoreMarkerNoFollow(canonicalDir string) (string, error) {
	existing, err := readMiseStoreMarkerNoFollow(canonicalDir)
	if err == nil {
		return existing, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}

	dirfd, err := unix.Open(canonicalDir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return "", err
	}
	defer unix.Close(dirfd)

	id, err := generateStoreID()
	if err != nil {
		return "", err
	}
	fd, err := unix.Openat(dirfd, MiseStoreMarkerName, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o644)
	if err != nil {
		if errors.Is(err, unix.EEXIST) {
			return readMiseStoreMarkerNoFollow(canonicalDir)
		}
		return "", err
	}
	f := os.NewFile(uintptr(fd), MiseStoreMarkerName)
	if _, err := f.WriteString(id + "\n"); err != nil {
		f.Close()
		return "", err
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	return id, nil
}
