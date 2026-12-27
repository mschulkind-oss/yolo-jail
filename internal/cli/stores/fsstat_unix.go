//go:build linux || darwin

package stores

import (
	"path/filepath"
	"syscall"
)

// DeviceIDOf is the device number of the filesystem a path lives on, or 0 when it cannot be read.
//
// It walks up to the nearest existing ancestor, exactly as capturegc.ObservedFreeSpace does for
// free space, so the two answers describe one filesystem even for a store that does not exist
// yet. uint64(st.Dev) is an explicit cast because Dev is uint64 on Linux and int32 on Darwin.
func DeviceIDOf(path string) uint64 {
	if path == "" {
		return 0
	}
	for d := path; ; d = filepath.Dir(d) {
		var st syscall.Stat_t
		if err := syscall.Stat(d, &st); err == nil {
			return uint64(st.Dev)
		}
		if filepath.Dir(d) == d {
			return 0
		}
	}
}
