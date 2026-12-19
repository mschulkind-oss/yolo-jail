//go:build !linux

package sandbox

import (
	"fmt"
	"runtime"
)

// Run is unsupported on non-Linux hosts.
func Run(_ Config) (int, error) {
	return 1, fmt.Errorf("yolo-sandbox requires Linux user+mount namespaces (not supported on %s)", runtime.GOOS)
}

// RunChild is unsupported on non-Linux hosts.
func RunChild() error {
	return fmt.Errorf("yolo-sandbox requires Linux user+mount namespaces (not supported on %s)", runtime.GOOS)
}
