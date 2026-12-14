package entrypoint

import (
	"fmt"
	"os"
	"path"
	"runtime"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/ioprio"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

const contextMountFix = "Remove or narrow the affected context with `yolo config set mounts` and relaunch. Read-only context mounts must have no writable mounted descendants."

// checkReadOnlyContextMounts runs before provisioning, including on session entry.
// Only the actual mount namespace can answer: podman inspect's RW=false describes
// the top-level bind, not its inherited child mounts. Never make a write probe.
func checkReadOnlyContextMounts(session bool) error {
	if runtime.GOOS != "linux" {
		return nil
	}
	roots, err := paths.ParseReadOnlyContextMounts(os.Getenv(paths.ReadOnlyContextMountsEnv))
	if err != nil {
		return fmt.Errorf("refusing launch: %w; rebuild with `just install` on the host and recreate the jail", err)
	}
	data, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return fmt.Errorf("refusing launch: cannot read the kernel mount table: %w. Recreate the jail with /proc mounted before launching again", err)
	}
	if err := verifyReadOnlyContextMounts(roots, data, session); err != nil {
		return fmt.Errorf("refusing launch: %w. %s", err, contextMountFix)
	}
	return nil
}

func verifyReadOnlyContextMounts(roots []string, data []byte, session bool) error {
	mounts, err := contextMountTable(data)
	if err != nil {
		return err
	}
	if session {
		// Live apply may remove or replace a launch-time /ctx bind. Its injector already
		// makes read-only additions recursively read-only. Inspect the CURRENT /ctx
		// mounts, not the frozen launch contract. Custom destinations outside /ctx are
		// restart-only and keep the original contract.
		current := make([]string, 0, len(roots))
		for _, root := range roots {
			if !beneathContext(root) {
				current = append(current, root)
			}
		}
		for _, m := range mounts {
			if beneathContext(m.dest) && m.ro {
				current = append(current, m.dest)
			}
		}
		roots = current
	}
	return verifyContextMountTable(roots, mounts)
}

type contextKernelMount struct {
	dest string
	ro   bool
}

func beneathContext(dest string) bool { return strings.HasPrefix(dest, paths.ContainerContextDir+"/") }

func contextMountTable(data []byte) ([]contextKernelMount, error) {
	var mounts []contextKernelMount
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		fields := strings.Fields(line)
		separator := -1
		for i, f := range fields {
			if f == "-" {
				separator = i
				break
			}
		}
		if len(fields) < 10 || separator < 6 || len(fields) < separator+4 {
			return nil, fmt.Errorf("invalid kernel mount table")
		}
		dest := ioprio.UnescapeMountinfo(fields[4])
		if !path.IsAbs(dest) || path.Clean(dest) != dest {
			return nil, fmt.Errorf("invalid path in kernel mount table")
		}
		ro, rw := false, false
		for _, opt := range strings.Split(fields[5], ",") {
			if opt == "ro" {
				ro = true
			}
			if opt == "rw" {
				rw = true
			}
		}
		if ro == rw {
			return nil, fmt.Errorf("invalid flags in kernel mount table")
		}
		mounts = append(mounts, contextKernelMount{dest: dest, ro: ro})
	}
	return mounts, nil
}

func verifyContextMountTable(roots []string, mounts []contextKernelMount) error {
	for _, root := range roots {
		if !path.IsAbs(root) || path.Clean(root) != root || root == "/" {
			return fmt.Errorf("read-only context root %q must be a clean absolute non-root path", root)
		}
		found := false
		for _, m := range mounts {
			if m.dest == root {
				found = true
			}
			if (m.dest == root || strings.HasPrefix(m.dest, root+"/")) && !m.ro {
				return fmt.Errorf("read-only context %q contains writable mount %q", root, m.dest)
			}
		}
		if !found {
			return fmt.Errorf("read-only context %q is not present in the kernel mount table", root)
		}
	}
	return nil
}
