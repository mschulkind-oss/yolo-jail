//go:build linux

package reflink

import (
	"os"

	"golang.org/x/sys/unix"
)

func tryCloneOpenFiles(in, out *os.File) bool {
	return unix.IoctlFileClone(int(out.Fd()), int(in.Fd())) == nil
}
