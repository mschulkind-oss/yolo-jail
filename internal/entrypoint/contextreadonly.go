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

const contextMountFix = "Remove or narrow the affected context with `yolo config set mounts` and relaunch. If recursive protection is unavailable, update the host kernel/container runtime before relaunching; read-only contexts must have no writable mounted descendants."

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
	err = enforceReadOnlyContextMounts(roots, session, func() ([]byte, error) {
		data, err := os.ReadFile("/proc/self/mountinfo")
		if err != nil {
			return nil, fmt.Errorf("cannot read the kernel mount table: %w; recreate the jail with /proc mounted before launching again", err)
		}
		return data, nil
	}, makeContextMountReadOnly)
	if err != nil {
		return fmt.Errorf("refusing launch: %w. %s", err, contextMountFix)
	}
	return nil
}

func verifyReadOnlyContextMounts(roots []string, data []byte, session bool) error {
	mounts, err := contextMountTable(data)
	if err != nil {
		return err
	}
	return verifyContextMountTable(currentReadOnlyContextRoots(roots, mounts, session), mounts)
}

func currentReadOnlyContextRoots(roots []string, mounts []contextKernelMount, session bool) []string {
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
	return roots
}

type contextKernelMount struct {
	dest    string
	ro      bool
	options string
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
		mounts = append(mounts, contextKernelMount{dest: dest, ro: ro, options: fields[5]})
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

// enforceReadOnlyContextMounts repairs only unsafe context binds, then independently
// rereads the kernel table. A successful syscall is not evidence of protection.
func enforceReadOnlyContextMounts(roots []string, session bool, read func() ([]byte, error), enforce func(string, []contextKernelMount) error) error {
	data, err := read()
	if err != nil {
		return err
	}
	mounts, err := contextMountTable(data)
	if err != nil {
		return err
	}
	roots = currentReadOnlyContextRoots(roots, mounts, session)
	changed := false
	for _, root := range roots {
		// Validate presence and path before any mutation, even when all flags are ro.
		found := false
		for _, m := range mounts {
			if m.dest == root {
				found = true
			}
		}
		if !found || !path.IsAbs(root) || path.Clean(root) != root || root == "/" {
			return verifyContextMountTable([]string{root}, mounts)
		}
		if verifyContextMountTable([]string{root}, mounts) == nil {
			continue
		}
		if err := enforce(root, mounts); err != nil {
			return fmt.Errorf("cannot enforce read-only context %q: %w", root, err)
		}
		changed = true
	}
	if changed {
		data, err = read()
		if err != nil {
			return fmt.Errorf("verify read-only contexts: %w", err)
		}
		mounts, err = contextMountTable(data)
		if err != nil {
			return err
		}
	}
	return verifyContextMountTable(roots, mounts)
}
