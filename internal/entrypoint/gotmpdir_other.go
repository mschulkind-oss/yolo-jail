//go:build !linux

package entrypoint

// separateWritableMount is false off Linux: a macOS host has no container scratch layout to
// default GOTMPDIR for.
func separateWritableMount(_, _ string) bool { return false }
