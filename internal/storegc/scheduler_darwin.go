//go:build darwin

package storegc

// DefaultPlatform is the launchd user agent in the gui/<uid> domain.
func DefaultPlatform(uid int) Platform { return Launchd{UID: uid} }
