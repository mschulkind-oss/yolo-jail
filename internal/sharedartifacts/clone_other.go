//go:build !linux && !darwin

package sharedartifacts

import (
	"fmt"
	"io/fs"
)

const platformCloneMechanism = ""

func cloneFilePath(src, dst string, perm fs.FileMode) error {
	return fmt.Errorf("%w: unsupported platform", errCloneUnsupported)
}

func probeDirFilesystem(dir string) (fsName string, availBytes uint64, err error) {
	return "unknown", 0, nil
}
