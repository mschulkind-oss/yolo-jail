//go:build linux

package run

import (
	"os"
	"strconv"
	"strings"
	"time"
)

func osProcessStartTime() (time.Time, string) {
	boot := bootTime()
	if boot.IsZero() {
		return time.Time{}, "/proc/stat btime unavailable"
	}
	statData, err := os.ReadFile("/proc/self/stat")
	if err != nil {
		return time.Time{}, "/proc/self/stat unavailable"
	}
	return parseSelfStartTime(statData, boot)
}

func parseSelfStartTime(statData []byte, boot time.Time) (time.Time, string) {
	if boot.IsZero() {
		return time.Time{}, "/proc/stat btime unavailable"
	}
	s := string(statData)
	i := strings.LastIndex(s, ")")
	if i < 0 {
		return time.Time{}, "/proc/self/stat malformed"
	}
	fields := strings.Fields(s[i+1:])
	const starttimeField, firstAfterComm = 22, 3
	if len(fields) <= starttimeField-firstAfterComm {
		return time.Time{}, "/proc/self/stat missing starttime"
	}
	ticks, err := strconv.ParseInt(fields[starttimeField-firstAfterComm], 10, 64)
	if err != nil || ticks < 0 {
		return time.Time{}, "/proc/self/stat invalid starttime"
	}
	return boot.Add(time.Duration(ticks) * time.Second / userHZ), ""
}
