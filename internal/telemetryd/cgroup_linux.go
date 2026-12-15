//go:build linux

package telemetryd

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func cgroupIDFromFSPath(path string) uint64 {
	if path == "" {
		return 0
	}
	st, err := os.Stat(path)
	if err != nil {
		return 0
	}
	sys, ok := st.Sys().(*syscall.Stat_t)
	if !ok || sys == nil {
		return 0
	}
	return sys.Ino
}

// resolveContainerCgroupHost resolves the caller container's host-side cgroup
// identity from the host-private LaunchInput (container name + runtime). It
// never accepts any cgroup path or container name from the jail.
func resolveContainerCgroupHost(li LaunchInput) (CallerIdentity, error) {
	if li.Container == "" || li.Runtime == "" {
		return CallerIdentity{}, fmt.Errorf("telemetry: launch input missing container or runtime")
	}
	id := CallerIdentity{ContainerName: li.Container}

	if li.Runtime == "podman" {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, "podman", "inspect", "--format", "{{.State.CgroupPath}}", li.Container).Output()
		if err == nil {
			if cg := strings.TrimSpace(string(out)); cg != "" {
				rel := normalizeCgroupRelPath(cg)
				fsPath := filepath.Join("/sys/fs/cgroup", strings.TrimPrefix(rel, "/"))
				if _, serr := os.Stat(fsPath); serr == nil {
					id.CgroupRelPath = rel
					id.CgroupFSPath = fsPath
					id.CgroupID = cgroupIDFromFSPath(fsPath)
					return id, nil
				}
			}
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, li.Runtime, "inspect", "--format", "{{.State.Pid}}", li.Container).Output()
	if err != nil {
		return CallerIdentity{}, fmt.Errorf("telemetry: cannot inspect container %q via %s: %w", li.Container, li.Runtime, err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil || pid <= 0 {
		return CallerIdentity{}, fmt.Errorf("telemetry: container %q has invalid host pid %q", li.Container, strings.TrimSpace(string(out)))
	}
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cgroup")
	if err != nil {
		return CallerIdentity{}, fmt.Errorf("telemetry: cannot read /proc/%d/cgroup: %w", pid, err)
	}
	for _, line := range strings.Split(string(data), "\n") {
		parts := strings.SplitN(line, ":", 3)
		if len(parts) == 3 && parts[0] == "0" {
			rel := normalizeCgroupRelPath(parts[2])
			fsPath := filepath.Join("/sys/fs/cgroup", strings.TrimPrefix(rel, "/"))
			if _, serr := os.Stat(fsPath); serr == nil {
				id.CgroupRelPath = rel
				id.CgroupFSPath = fsPath
				id.CgroupID = cgroupIDFromFSPath(fsPath)
				return id, nil
			}
		}
	}
	return CallerIdentity{}, fmt.Errorf("telemetry: cgroup v2 path not found for container %q (pid %d)", li.Container, pid)
}
