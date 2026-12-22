//go:build !linux

package storagetiers

import (
	"fmt"
	"runtime"
)

func probeMount(root string) (MountIdentity, error) {
	return MountIdentity{}, fmt.Errorf("storage tiers are supported only on Linux (this host is %s)", runtime.GOOS)
}
