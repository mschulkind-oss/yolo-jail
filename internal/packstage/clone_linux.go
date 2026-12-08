//go:build linux

package packstage

import (
	"os"

	"golang.org/x/sys/unix"
)

func tryClonePath(src, dst string, mode os.FileMode) (bool, error) {
	return false, nil
}

func tryCloneOpenFiles(in, out *os.File) bool {
	return unix.IoctlFileClone(int(out.Fd()), int(in.Fd())) == nil
}
