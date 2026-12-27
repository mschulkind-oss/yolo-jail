//go:build !linux && !darwin

package packsrc

import "os"

func tryCloneSkillPayloadPath(src, dst string, mode os.FileMode) (bool, error) {
	return false, nil
}

func tryCloneSkillPayloadFiles(in, out *os.File) bool {
	return false
}
