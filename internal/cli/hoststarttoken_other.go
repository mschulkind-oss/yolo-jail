//go:build !linux && !darwin

package cli

import "time"

// platformProcStart has no process start-time reader here, so no token can be checked live: every
// host start is a start (fails open), and no token is minted.
func platformProcStart(pid int) (time.Time, bool) { return time.Time{}, false }
