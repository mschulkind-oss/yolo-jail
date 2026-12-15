// Package reflink provides file cloning via Linux FICLONE with transparent
// regular-copy fallback for staging pack trees and setup state.
package reflink

import (
	"io"
	"io/fs"
	"os"
)

// CloneOrCopyFile copies src's contents to dst. On Linux it attempts an
// ioctl(FICLONE) reflink first and transparently falls back to io.CopyBuffer
// (or io.Copy when buf is nil) when the filesystem or mount pair does not
// support block cloning.
func CloneOrCopyFile(in, out *os.File, buf []byte) (cloned bool, err error) {
	if tryCloneOpenFiles(in, out) {
		return true, nil
	}
	return false, copyWithBuf(out, in, buf)
}

// CopyFile creates dst exclusively (O_EXCL) with perm, clones or copies src's
// contents into it, and applies perm explicitly via Chmod so umask does not
// strip requested bits.
func CopyFile(src, dst string, perm fs.FileMode) (cloned bool, err error) {
	in, err := os.Open(src)
	if err != nil {
		return false, err
	}
	defer in.Close()

	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return false, err
	}
	cloned, err = CloneOrCopyFile(in, out, nil)
	if err != nil {
		out.Close()
		_ = os.Remove(dst)
		return false, err
	}
	if err := out.Chmod(perm); err != nil {
		out.Close()
		_ = os.Remove(dst)
		return false, err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(dst)
		return false, err
	}
	return cloned, nil
}

func copyWithBuf(out, in *os.File, buf []byte) error {
	if len(buf) > 0 {
		_, err := io.CopyBuffer(out, in, buf)
		return err
	}
	_, err := io.Copy(out, in)
	return err
}
