//go:build darwin

package packstage

import (
	"os"

	"golang.org/x/sys/unix"
)

func tryClonePath(src, dst string, mode os.FileMode) (bool, error) {
	if err := unix.Clonefile(src, dst, 0); err != nil {
		return false, nil
	}
	return true, os.Chmod(dst, mode)
}

func tryCloneOpenFiles(in, out *os.File) bool {
	return false
}
