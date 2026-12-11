//go:build !darwin

package entrypoint

import "golang.org/x/sys/unix"

// platformCloneFileAt: clonefile(2) is macOS only, so every other platform copies the bytes.
func platformCloneFileAt(string, int, string) error { return unix.ENOTSUP }
