package run

import (
	"os"
	"strconv"
	"time"
)

// WrapperStartNSEnv carries the development wrapper's Unix-nanosecond start time across its exec
// into the launcher so process.wrapper can be recorded as a completed interval.
const WrapperStartNSEnv = "YOLO_WRAPPER_START_NS"

func (o *Options) procStartTime() (time.Time, string) {
	if o.ProcessStartTime != nil {
		return o.ProcessStartTime()
	}
	return osProcessStartTime()
}

// recordPreCollectorSpans enters process.wrapper and process.pre_collector as completed intervals
// from actual available start evidence without inventing unavailable timestamps.
func (o *Options) recordPreCollectorSpans() {
	if o.Perf == nil {
		return
	}
	collectorStart := o.Perf.StartTime()
	if collectorStart.IsZero() {
		return
	}

	if raw := os.Getenv(WrapperStartNSEnv); raw != "" {
		ns, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || ns <= 0 {
			o.Perf.Note("process.wrapper.unavailable", "invalid wrapper start timestamp")
		} else {
			wrapperStart := time.Unix(0, ns)
			if collectorStart.Before(wrapperStart) {
				o.Perf.Note("process.wrapper.unavailable", "wrapper start after collector start")
			} else {
				o.Perf.Record("process.wrapper", collectorStart.Sub(wrapperStart))
			}
		}
	}

	osStart, reason := o.procStartTime()
	if osStart.IsZero() {
		if reason == "" {
			reason = "unavailable"
		}
		o.Perf.Note("process.pre_collector.unavailable", reason)
		return
	}
	if collectorStart.Before(osStart) {
		o.Perf.Note("process.pre_collector.unavailable", "process start after collector start")
		return
	}
	o.Perf.Record("process.pre_collector", collectorStart.Sub(osStart))
}
