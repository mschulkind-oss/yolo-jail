package packload

// leasedtemp.go gives every per-process scratch tree in TMPDIR the liveness record the
// embedded fallback tree has: a shared flock on a `.lease` file inside it, held by the owner
// for as long as it uses the tree. The kernel drops that lock on every exit, SIGKILL
// included, so a later launch can tell a dead owner's tree from a live one and sweep it.

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// WorkspaceSkillsScratchPrefix names the per-launch scratch tree the workspace skills layer
// stages its composed skills in.
const WorkspaceSkillsScratchPrefix = "yolo-workspace-skills-"

// TempSpaceError rewrites a failure to create something under base into a plain statement
// when the cause is a full filesystem (no space or no inodes), naming the next step. Any
// other error is returned unchanged.
func TempSpaceError(base string, err error) error {
	if err == nil || !(errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EDQUOT)) {
		return err
	}
	if base == "" {
		if root, rerr := paths.TempRoot(); rerr == nil {
			base = root
		} else {
			base = os.TempDir()
		}
	}
	return fmt.Errorf("the temporary directory %s is out of space or inodes (%w); "+
		"free it, for example by removing stale yolo-embedded-lease-* and yolo-workspace-skills-* "+
		"directories there, or point TMPDIR at a roomier directory, then launch again", base, err)
}

// MkdirLeasedTemp sweeps the dead-owner trees named prefix* in base ("" is os.TempDir), then
// makes a fresh one with a shared lease held. The caller closes the returned lease (a nil
// lease means flock is unsupported here: the tree is used, just unprovable) and removes dir.
// A full filesystem is reported by TempSpaceError.
func MkdirLeasedTemp(base, prefix string) (string, *os.File, error) {
	root := base
	if root == "" {
		var err error
		root, err = paths.TempRoot()
		if err != nil {
			return "", nil, err
		}
	}
	SweepDeadLeasedTemp(root, prefix, time.Now())
	dir, err := os.MkdirTemp(root, prefix)
	if err != nil {
		return "", nil, TempSpaceError(root, err)
	}
	lease, err := createLease(filepath.Join(dir, EmbeddedLeaseName))
	if err != nil {
		_ = os.RemoveAll(dir)
		return "", nil, TempSpaceError(root, err)
	}
	return dir, lease, nil
}

// SweepDeadLeasedTemp removes prefix* trees in dir that this user owns and whose lease no
// process holds, by the same lease rule as the embedded fallback sweep. Free leases
// are reaped immediately; absent leases get a creation grace. Held, unprobeable, and
// another user's trees are kept.
func SweepDeadLeasedTemp(dir, prefix string, now time.Time) {
	sweepLeasedDirs(dir, now, func(name string) bool {
		return len(name) >= len(prefix) && name[:len(prefix)] == prefix
	})
}
