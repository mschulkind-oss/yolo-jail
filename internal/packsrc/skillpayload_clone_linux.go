//go:build linux

package packsrc

import (
	"os"

	"golang.org/x/sys/unix"
)

func tryCloneSkillPayloadPath(src, dst string, mode os.FileMode) (bool, error) {
	return false, nil
}

func tryCloneSkillPayloadFiles(in, out *os.File) bool {
	return unix.IoctlFileClone(int(out.Fd()), int(in.Fd())) == nil
}
