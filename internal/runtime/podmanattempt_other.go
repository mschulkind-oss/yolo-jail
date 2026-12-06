//go:build !linux

package runtime

import (
	"os"
	"syscall"
)

func memfdTemp(string) (*os.File, error) {
	return nil, os.NewSyscallError("memfd_create", syscall.ENOSYS)
}
