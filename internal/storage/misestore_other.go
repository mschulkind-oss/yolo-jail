//go:build !linux

package storage

import (
	"fmt"
	"runtime"
)

func probeMiseStoreMount(canonicalPath string) (MiseStoreMountIdentity, error) {
	return MiseStoreMountIdentity{}, fmt.Errorf("mise_store mount-identity verification is supported only on Linux rootless Podman (this host is %s)", runtime.GOOS)
}

func readMiseStoreMarkerNoFollow(canonicalDir string) (string, error) {
	return "", fmt.Errorf("mise_store is supported only on Linux rootless Podman (this host is %s)", runtime.GOOS)
}

func ensureMiseStoreMarkerNoFollow(canonicalDir string) (string, error) {
	return "", fmt.Errorf("mise_store is supported only on Linux rootless Podman (this host is %s)", runtime.GOOS)
}
