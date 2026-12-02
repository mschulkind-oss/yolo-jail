//go:build !linux && !darwin

package run

import "time"

func osProcessStartTime() (time.Time, string) {
	return time.Time{}, "process start time unavailable on this OS"
}
