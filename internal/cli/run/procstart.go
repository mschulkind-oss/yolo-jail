package run

import (
	"os"
	"strconv"
	"time"
)

// WrapperStartNSEnv carries the development wrapper's Unix-nanosecond start time across its exec
// into the launcher so process.wrapper can be recorded as a completed interval.
const WrapperStartNSEnv = "YOLO_WRAPPER_START_NS"

// PreCollectorRecord is a named duration measured before initPerf constructs the collector.
type PreCollectorRecord struct {
	Name string
	Dur  time.Duration
}

// RecordPreCollector appends a pre-collector interval to be flushed into Perf by
// recordPreCollectorSpans once initPerf has constructed the collector.
func (o *Options) RecordPreCollector(name string, dur time.Duration) {
	if o == nil || name == "" {
		return
	}
	o.PreCollectorRecords = append(o.PreCollectorRecords, PreCollectorRecord{Name: name, Dur: dur})
}

var defaultProcessEntryTime = time.Now()

func (o *Options) procEntryTime() time.Time {
	if o != nil && o.ProcessEntryTime != nil {
		return o.ProcessEntryTime()
	}
	return defaultProcessEntryTime
}

func (o *Options) procStartTime() (time.Time, string) {
	if o != nil && o.ProcessStartTime != nil {
		return o.ProcessStartTime()
	}
	return osProcessStartTime()
}

// yoloStartTime returns the start time of the yolo launcher process.
// When launched from a wrapper via exec, the operating system's process start time reflects
// the wrapper's creation, not the exec into yolo. In that case, yolo's entry time establishes
// when yolo began execution, separating wrapper duration from yolo pre-collector duration.
func (o *Options) yoloStartTime(wrapperStart time.Time) time.Time {
	if o != nil && o.ProcessEntryTime != nil {
		return o.ProcessEntryTime()
	}
	if o != nil && o.ProcessStartTime != nil {
		if osStart, _ := o.ProcessStartTime(); !osStart.IsZero() && osStart.After(wrapperStart) {
			return osStart
		}
	}
	return o.procEntryTime()
}

// recordPreCollectorSpans enters process.wrapper and process.pre_collector as completed intervals
// from actual available start evidence without inventing unavailable timestamps.
// When launched via exec from a wrapper, wrapper time (wrapper start to yolo start) is accurately
// separated from yolo process pre-collector time (yolo start to collector start).
func (o *Options) recordPreCollectorSpans() {
	if o == nil || o.Perf == nil {
		return
	}
	collectorStart := o.Perf.StartTime()
	if collectorStart.IsZero() {
		return
	}

	raw := os.Getenv(WrapperStartNSEnv)
	if raw == "" && o.Getenv != nil {
		raw = o.Getenv(WrapperStartNSEnv)
	}

	hasWrapper := false
	var wrapperStart time.Time
	if raw != "" {
		ns, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || ns <= 0 {
			o.Perf.Note("process.wrapper.unavailable", "invalid wrapper start timestamp")
		} else {
			ws := time.Unix(0, ns)
			if collectorStart.Before(ws) {
				o.Perf.Note("process.wrapper.unavailable", "wrapper start after collector start")
			} else {
				wrapperStart = ws
				hasWrapper = true
			}
		}
	}

	if hasWrapper {
		yoloStart := o.yoloStartTime(wrapperStart)
		if yoloStart.Before(wrapperStart) {
			o.Perf.Note("process.wrapper.unavailable", "wrapper start after process start")
		} else {
			o.Perf.Record("process.wrapper", yoloStart.Sub(wrapperStart))
		}

		if collectorStart.Before(yoloStart) {
			o.Perf.Note("process.pre_collector.unavailable", "process start after collector start")
		} else {
			o.Perf.Record("process.pre_collector", collectorStart.Sub(yoloStart))
		}
	} else {
		osStart, reason := o.procStartTime()
		if osStart.IsZero() {
			if reason == "" {
				reason = "unavailable"
			}
			o.Perf.Note("process.pre_collector.unavailable", reason)
		} else if collectorStart.Before(osStart) {
			o.Perf.Note("process.pre_collector.unavailable", "process start after collector start")
		} else {
			o.Perf.Record("process.pre_collector", collectorStart.Sub(osStart))
		}
	}

	for _, r := range o.PreCollectorRecords {
		if r.Name == "" {
			continue
		}
		o.Perf.Record(r.Name, r.Dur)
	}
}

// recordKeeperPreCollectorSpans enters keeper.pre_collector and any pre-collector keeper records
// (such as keeper.read_plan) from actual OS process start evidence without reading the launcher's
// YOLO_WRAPPER_START_NS.
func (o *Options) recordKeeperPreCollectorSpans() {
	if o.Perf == nil {
		return
	}
	collectorStart := o.Perf.StartTime()
	if collectorStart.IsZero() {
		return
	}
	osStart, reason := o.procStartTime()
	if osStart.IsZero() {
		if reason == "" {
			reason = "unavailable"
		}
		o.Perf.Note("keeper.pre_collector.unavailable", reason)
	} else if collectorStart.Before(osStart) {
		o.Perf.Note("keeper.pre_collector.unavailable", "process start after collector start")
	} else {
		o.Perf.Record("keeper.pre_collector", collectorStart.Sub(osStart))
	}
	for _, r := range o.PreCollectorRecords {
		if r.Name == "" {
			continue
		}
		o.Perf.Record(r.Name, r.Dur)
	}
}
