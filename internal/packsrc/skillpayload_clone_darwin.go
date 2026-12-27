//go:build darwin

package packsrc

import (
	"os"

	"golang.org/x/sys/unix"
)

func tryCloneSkillPayloadPath(src, dst string, mode os.FileMode) (bool, error) {
	if err := unix.Clonefile(src, dst, 0); err != nil {
		return false, nil
	}
	return true, os.Chmod(dst, mode)
}

func tryCloneSkillPayloadFiles(in, out *os.File) bool {
	return false
}
