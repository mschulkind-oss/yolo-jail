//go:build linux

package cli

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// linuxStartUserHZ is USER_HZ, the unit of /proc/<pid>/stat's starttime (a userspace ABI constant).
const linuxStartUserHZ = 100

// platformProcStart reads pid's start time from /proc/<pid>/stat (starttime, field 22, in ticks since
// boot) and the boot time from /proc/stat's btime line.
func platformProcStart(pid int) (time.Time, bool) {
	raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return time.Time{}, false
	}
	// comm is parenthesised and may hold spaces, so the fields start after its closing paren; the
	// state is field 3, so starttime (field 22) is the 20th field after the paren.
	s := string(raw)
	i := strings.LastIndexByte(s, ')')
	if i < 0 {
		return time.Time{}, false
	}
	fields := strings.Fields(s[i+1:])
	const starttimeIndex = 22 - 3
	if len(fields) <= starttimeIndex {
		return time.Time{}, false
	}
	ticks, err := strconv.ParseInt(fields[starttimeIndex], 10, 64)
	if err != nil {
		return time.Time{}, false
	}
	stat, err := os.ReadFile("/proc/stat")
	if err != nil {
		return time.Time{}, false
	}
	for _, line := range strings.Split(string(stat), "\n") {
		if v, ok := strings.CutPrefix(line, "btime "); ok {
			btime, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
			if err != nil {
				return time.Time{}, false
			}
			return time.Unix(btime, 0).Add(time.Duration(ticks) * time.Second / linuxStartUserHZ), true
		}
	}
	return time.Time{}, false
}
