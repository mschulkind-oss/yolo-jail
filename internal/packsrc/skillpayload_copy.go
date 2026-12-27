package packsrc

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

const skillPayloadCopyBufferSize = 128 << 10

type skillPayloadClonePath func(src, dst string, mode os.FileMode) (bool, error)
type skillPayloadCloneFiles func(in, out *os.File) bool

func copySkillPayloadFile(srcBase, dstBase, rel string, mode os.FileMode, data []byte) error {
	return copySkillPayloadFileWithClone(srcBase, dstBase, rel, mode, data, tryCloneSkillPayloadPath, tryCloneSkillPayloadFiles)
}

func copySkillPayloadFileWithClone(srcBase, dstBase, rel string, mode os.FileMode, data []byte, clonePath skillPayloadClonePath, cloneFiles skillPayloadCloneFiles) error {
	root, err := os.OpenRoot(srcBase)
	if err != nil {
		return err
	}
	defer root.Close()
	in, err := root.Open(rel)
	if err != nil {
		return err
	}
	defer in.Close()
	before, err := in.Stat()
	if err != nil {
		return err
	}
	if !before.Mode().IsRegular() {
		return fmt.Errorf("payload source %s is not a regular file", rel)
	}

	src := filepath.Join(srcBase, rel)
	dst := filepath.Join(dstBase, rel)
	current, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if !os.SameFile(before, current) || current.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("payload source %s changed before copy", rel)
	}
	if cloned, cloneErr := clonePath(src, dst, mode); cloned {
		current, err = os.Lstat(src)
		if err != nil {
			return err
		}
		if !os.SameFile(before, current) || current.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("payload source %s changed during copy", rel)
		}
		return cloneErr
	}

	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	copied := false
	if cloneFiles(in, out) {
		copied = true
	}
	if !copied {
		if _, err = io.CopyBuffer(out, bytes.NewReader(data), make([]byte, skillPayloadCopyBufferSize)); err != nil {
			_ = out.Close()
			return err
		}
	}
	if err = out.Chmod(mode); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}
