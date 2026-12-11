//go:build !darwin

package run

import (
	"os"
	"syscall"
)

// platformCloneFileInDir: clonefile(2) is macOS only, so every other platform copies the bytes.
func platformCloneFileInDir(string, *os.File, string) error { return syscall.ENOTSUP }
