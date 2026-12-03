//go:build linux

package storage

import (
	"crypto/rand"
	"encoding/hex"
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

func generateStoreID() (string, error) {
	var buf [16]byte
	if _, err := io.ReadFull(rand.Reader, buf[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf[:]), nil
}

// parseMountinfoForID finds the mountinfo entry matching mountID (primary) or,
// when mountID == 0, the longest mount point covering targetPath.
func parseMountinfoForID(data []byte, mountID uint64, targetPath string) (MiseStoreMountIdentity, bool) {
	var best MiseStoreMountIdentity
	bestLen := -1
	for _, line := range strings.Split(string(data), "\n") {
		if line == "" {
			continue
		}
		sep := strings.Index(line, " - ")
		if sep < 0 {
			continue
		}
		pre := strings.Fields(line[:sep])
		post := strings.Fields(line[sep+3:])
		if len(pre) < 5 || len(post) < 1 {
			continue
		}
		mp := unescapeMountinfoPath(pre[4])
		fsType := post[0]
		if mountID != 0 {
			id, ok := parseUint64Decimal(pre[0])
			if ok && id == mountID {
				return MiseStoreMountIdentity{MountPoint: mp, FSType: fsType}, true
			}
			continue
		}
		if mountCoversPath(mp, targetPath) && len(mp) > bestLen {
			best = MiseStoreMountIdentity{MountPoint: mp, FSType: fsType}
			bestLen = len(mp)
		}
	}
	return best, bestLen >= 0
}

func parseUint64Decimal(s string) (uint64, bool) {
	if s == "" {
		return 0, false
	}
	var v uint64
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < '0' || c > '9' {
			return 0, false
		}
		v = v*10 + uint64(c-'0')
	}
	return v, true
}

func mountCoversPath(mp, path string) bool {
	if mp == "/" {
		return strings.HasPrefix(path, "/")
	}
	return path == mp || strings.HasPrefix(path, mp+"/")
}

func unescapeMountinfoPath(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			if v, ok := parseOctal3(s[i+1 : i+4]); ok {
				b.WriteByte(v)
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func parseOctal3(s string) (byte, bool) {
	v := 0
	for _, c := range s {
		if c < '0' || c > '7' {
			return 0, false
		}
		v = v*8 + int(c-'0')
	}
	return byte(v), v < 256
}
