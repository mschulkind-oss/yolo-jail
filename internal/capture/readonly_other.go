//go:build !linux && !darwin

package capture

func isReadOnlyMount(string) bool { return false }
