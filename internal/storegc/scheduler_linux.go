//go:build linux

package storegc

// DefaultPlatform is the user systemd manager.
func DefaultPlatform(uid int) Platform { return Systemd{} }
