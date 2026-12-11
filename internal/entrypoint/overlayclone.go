package entrypoint

import (
	"errors"

	"golang.org/x/sys/unix"
)

// overlayclone.go is the copy-on-write arm of copyFileAt. On APFS clonefile(2) gives the delivered
// file its own inode sharing the staged file's blocks until either is written, so a delivery costs
// no byte copy. It is still an independent copy in the sense MMP-D35 rules (never a hard link:
// os.SameFile(staged, delivered) is false, and a write to one never shows in the other).

// cloneUnavailable reports whether err means "a clone cannot be made here" — another volume, a
// filesystem without clones, a platform without clonefile, or a sandbox refusal — so the caller
// copies the bytes instead. Any other error (a missing source, a name that exists) is real.
func cloneUnavailable(err error) bool {
	for _, e := range []error{unix.ENOTSUP, unix.EXDEV, unix.EPERM, unix.ENOSYS, unix.EINVAL} {
		if errors.Is(err, e) {
			return true
		}
	}
	return false
}

// cloneFileAt is a variable so a test can answer as an unsupported or a denying filesystem would.
var cloneFileAt = platformCloneFileAt
