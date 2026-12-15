//go:build !darwin

package macosuser

import "os"

func cloneOrCopyFile(src, dst string, mode os.FileMode) error {
	return copyRegularFile(src, dst, mode)
}
