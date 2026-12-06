//go:build linux

package runtime

import (
	"os"

	"golang.org/x/sys/unix"
)

// memfdTemp creates an anonymous in-memory file descriptor on Linux so Podman
// readiness probes never touch /tmp (immune to /tmp ENOSPC) while remaining a
// regular seekable/preadable file descriptor rather than a pipe (PR-D3).
func memfdTemp(name string) (*os.File, error) {
	fd, err := unix.MemfdCreate(name, unix.MFD_CLOEXEC)
	if err != nil {
		return nil, os.NewSyscallError("memfd_create", err)
	}
	return os.NewFile(uintptr(fd), name), nil
}
