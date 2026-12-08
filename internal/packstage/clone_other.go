//go:build !linux && !darwin

package packstage

import "os"

func tryClonePath(src, dst string, mode os.FileMode) (bool, error) {
	return false, nil
}

func tryCloneOpenFiles(in, out *os.File) bool {
	return false
}
