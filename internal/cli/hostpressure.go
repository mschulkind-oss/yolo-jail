package cli

import (
	"fmt"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The host CPU contention hint (FBD-D3): a build pool that has run for HostContentionHintAfter while
// Linux CPU pressure stall information reports `some avg10` at or above HostCPUSaturationPSI says
// so, because a saturated host is why its builds crawl.
const (
	HostContentionHintAfter = 10 * time.Second
	HostCPUSaturationPSI    = 25.0
	hostPressureSampleEvery = 5 * time.Second
	hostPressureCPUFile     = "/proc/pressure/cpu"
)

// hostPressureRead reads the CPU pressure file; hostPressureNow is its clock. Tests replace them.
var (
	hostPressureRead = func() ([]byte, error) {
		if runtime.GOOS != "linux" {
			return nil, os.ErrNotExist
		}
		return os.ReadFile(hostPressureCPUFile)
	}
	hostPressureNow = time.Now
)

// parseCPUPressureAvg10 returns the `some avg10=` percentage of a /proc/pressure/cpu body, false
// when the body has no such number.
func parseCPUPressureAvg10(body []byte) (float64, bool) {
	for _, line := range strings.Split(string(body), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 || fields[0] != "some" {
			continue
		}
		for _, f := range fields[1:] {
			if v, ok := strings.CutPrefix(f, "avg10="); ok {
				n, err := strconv.ParseFloat(v, 64)
				if err != nil || n < 0 {
					return 0, false
				}
				return n, true
			}
		}
	}
	return 0, false
}

// hostPressure samples the CPU pressure at most once per hostPressureSampleEvery.
type hostPressure struct {
	mu     sync.Mutex
	at     time.Time
	sample float64
	ok     bool
	tried  bool
}

// avg10 is the latest sample, taken afresh when the cached one is old; false when unavailable.
func (h *hostPressure) avg10() (float64, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	now := hostPressureNow()
	if h.tried && now.Sub(h.at) < hostPressureSampleEvery {
		return h.sample, h.ok
	}
	h.tried, h.at = true, now
	body, err := hostPressureRead()
	if err != nil {
		h.sample, h.ok = 0, false
		return 0, false
	}
	h.sample, h.ok = parseCPUPressureAvg10(body)
	return h.sample, h.ok
}

// hint is the panel's contention hint after elapsed, empty below the threshold, before
// HostContentionHintAfter, or when pressure is unavailable.
func (h *hostPressure) hint(elapsed time.Duration) string {
	if elapsed < HostContentionHintAfter {
		return ""
	}
	v, ok := h.avg10()
	if !ok || v < HostCPUSaturationPSI {
		return ""
	}
	return fmt.Sprintf("host CPU busy (PSI %.0f%%)", v)
}
