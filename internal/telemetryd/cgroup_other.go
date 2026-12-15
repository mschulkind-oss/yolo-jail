//go:build !linux

package telemetryd

import "fmt"

func resolveContainerCgroupHost(LaunchInput) (CallerIdentity, error) {
	return CallerIdentity{}, fmt.Errorf("telemetry: cgroup-bound self-profiling is supported on Linux hosts only")
}
