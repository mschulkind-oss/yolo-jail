//go:build !linux

package telemetryd

import "fmt"

func cgroupIDFromFSPath(string) uint64 {
	return 0
}

func resolveContainerCgroupHost(LaunchInput) (CallerIdentity, error) {
	return CallerIdentity{}, fmt.Errorf("telemetry: cgroup-bound self-profiling is supported on Linux hosts only")
}
