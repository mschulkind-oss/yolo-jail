//go:build darwin

package macosuser

import (
	"os"

	"golang.org/x/sys/unix"
)

var clonefileFn = unix.Clonefile

func cloneOrCopyFile(src, dst string, mode os.FileMode) error {
	if err := clonefileFn(src, dst, 0); err == nil {
		return os.Chmod(dst, mode)
	}
	return copyRegularFile(src, dst, mode)
}
