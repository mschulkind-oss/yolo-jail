//go:build linux

package run

import (
	"os"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

func osProcessStartTime() (time.Time, string) {
	statData, err := os.ReadFile("/proc/self/stat")
	if err != nil {
		return time.Time{}, "/proc/self/stat unavailable"
	}
	var ts unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_BOOTTIME, &ts); err == nil {
		bootElapsed := time.Duration(ts.Sec)*time.Second + time.Duration(ts.Nsec)*time.Nanosecond
		return parseSelfStartTimeFromBootElapsed(statData, time.Now(), bootElapsed)
	}
	boot := bootTime()
	if boot.IsZero() {
		return time.Time{}, "/proc/stat btime unavailable"
	}
	return parseSelfStartTime(statData, boot)
}

func parseSelfStartTicks(statData []byte) (int64, string) {
	s := string(statData)
	i := strings.LastIndex(s, ")")
	if i < 0 {
		return 0, "/proc/self/stat malformed"
	}
	fields := strings.Fields(s[i+1:])
	const starttimeField, firstAfterComm = 22, 3
	if len(fields) <= starttimeField-firstAfterComm {
		return 0, "/proc/self/stat missing starttime"
	}
	ticks, err := strconv.ParseInt(fields[starttimeField-firstAfterComm], 10, 64)
	if err != nil || ticks < 0 {
		return 0, "/proc/self/stat invalid starttime"
	}
	return ticks, ""
}

// parseSelfStartTimeFromBootElapsed computes the process's wall-clock start time from
// CLOCK_BOOTTIME and /proc/self/stat's starttime ticks, avoiding /proc/stat btime's
// whole-second truncation bias (up to ~1s of phantom pre_collector duration per launch).
func parseSelfStartTimeFromBootElapsed(statData []byte, now time.Time, bootElapsed time.Duration) (time.Time, string) {
	ticks, reason := parseSelfStartTicks(statData)
	if reason != "" {
		return time.Time{}, reason
	}
	age := bootElapsed - time.Duration(ticks)*time.Second/userHZ
	if age < 0 {
		age = 0
	}
	return now.Add(-age), ""
}

func parseSelfStartTime(statData []byte, boot time.Time) (time.Time, string) {
	if boot.IsZero() {
		return time.Time{}, "/proc/stat btime unavailable"
	}
	ticks, reason := parseSelfStartTicks(statData)
	if reason != "" {
		return time.Time{}, reason
	}
	return boot.Add(time.Duration(ticks) * time.Second / userHZ), ""
}
