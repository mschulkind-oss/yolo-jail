//go:build linux

package entrypoint

import (
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

// separateWritableMount is the Linux probe behind ExportGoTmpDirEnv.
func separateWritableMount(tmpPath, varTmpPath string) bool {
	return usableSeparateMount(devOf(tmpPath), devOf(varTmpPath), varTmpPath, unix.Access)
}

// devOf stats path (following symlinks) and returns its device when it is a directory.
func devOf(path string) dirProbe {
	fi, err := os.Stat(path)
	if err != nil || !fi.IsDir() {
		return dirProbe{}
	}
	sys, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return dirProbe{}
	}
	return dirProbe{dev: uint64(sys.Dev), ok: true}
}
