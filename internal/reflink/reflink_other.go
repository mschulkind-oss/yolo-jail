//go:build !linux

package reflink

import "os"

func tryCloneOpenFiles(in, out *os.File) bool {
	return false
}
