package run

import (
	"io/fs"
	"os"
	"path/filepath"
)

// cloneRegularBeneath is the copy-on-write arm of copyRegularBeneath: on APFS it gives target its
// own inode sharing the source's blocks, so building the home overlay copies no bytes. The clone
// is made relative to a descriptor of target's directory opened through root, so a link swapped
// into the tree cannot redirect it outside root. It reports whether target now exists; false means
// the caller copies the bytes (another volume, a filesystem without clones, a refusal, or a
// target that already exists, which the byte copy truncates as before). The clone carries the
// source's mode, so the caller's mode is set after.
func cloneRegularBeneath(p string, root *os.Root, target string, m fs.FileMode) bool {
	dir, err := root.Open(filepath.Dir(target))
	if err != nil {
		return false
	}
	defer dir.Close()
	if err := cloneFileInDir(p, dir, filepath.Base(target)); err != nil {
		return false
	}
	if err := root.Chmod(target, m); err != nil {
		_ = root.Remove(target)
		return false
	}
	return true
}

// cloneFileInDir is a variable so a test can answer as an unsupported or a denying filesystem would.
var cloneFileInDir = platformCloneFileInDir
