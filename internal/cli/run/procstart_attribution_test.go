package run

import (
	"fmt"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/perf"
)

// TestPreCollectorAttributionSeparatesWrapperTimeWhenExecd verifies that when yolo is launched
// via exec from a wrapper (such as dev-wrapper.sh), process.wrapper records the time spent in the
// wrapper and process.pre_collector records only the yolo launcher's pre-collector time rather than
// attributing the wrapper's startup latency to yolo.
func TestPreCollectorAttributionSeparatesWrapperTimeWhenExecd(t *testing.T) {
	wrapperStart := time.Unix(1_700_000_000, 0)
	t.Setenv(WrapperStartNSEnv, fmt.Sprintf("%d", wrapperStart.UnixNano()))

	yoloEntry := wrapperStart.Add(1060 * time.Millisecond)
	collectorStart := yoloEntry.Add(15 * time.Millisecond)

	log := perf.New(func() time.Time { return collectorStart })

	o := &Options{
		Perf: log,
		// ProcessStartTime simulates /proc/self/stat returning the PID creation time from
		// when Python started, before execve preserved the PID and kernel starttime.
		ProcessStartTime: func() (time.Time, string) {
			return wrapperStart.Add(-50 * time.Millisecond), ""
		},
		ProcessEntryTime: func() time.Time {
			return yoloEntry
		},
	}

	o.recordPreCollectorSpans()

	wrapEv, ok := log.LastEvent("process.wrapper")
	if !ok {
		t.Fatal("process.wrapper event not recorded")
	}
	wantWrapper := 1060 * time.Millisecond
	if wrapEv.Dur != wantWrapper {
		t.Errorf("process.wrapper dur = %v, want %v", wrapEv.Dur, wantWrapper)
	}

	preColEv, ok := log.LastEvent("process.pre_collector")
	if !ok {
		t.Fatal("process.pre_collector event not recorded")
	}
	wantPreCol := 15 * time.Millisecond
	if preColEv.Dur != wantPreCol {
		t.Errorf("process.pre_collector dur = %v, want %v", preColEv.Dur, wantPreCol)
	}
}

// TestPreCollectorAttributionWithoutWrapper verifies that when launched directly without a
// wrapper, process.wrapper is omitted and process.pre_collector measures from OS start time.
func TestPreCollectorAttributionWithoutWrapper(t *testing.T) {
	t.Setenv(WrapperStartNSEnv, "")

	osStart := time.Unix(1_700_000_000, 0)
	collectorStart := osStart.Add(25 * time.Millisecond)

	log := perf.New(func() time.Time { return collectorStart })

	o := &Options{
		Perf: log,
		ProcessStartTime: func() (time.Time, string) {
			return osStart, ""
		},
	}

	o.recordPreCollectorSpans()

	if _, ok := log.LastEvent("process.wrapper"); ok {
		t.Error("unexpected process.wrapper event recorded without wrapper")
	}

	preColEv, ok := log.LastEvent("process.pre_collector")
	if !ok {
		t.Fatal("process.pre_collector event not recorded")
	}
	wantPreCol := 25 * time.Millisecond
	if preColEv.Dur != wantPreCol {
		t.Errorf("process.pre_collector dur = %v, want %v", preColEv.Dur, wantPreCol)
	}
}

// TestPreCollectorAttributionBypassesUnnecessaryOSReadsOnExec verifies that when launched
// via exec from a wrapper and yolo entry time is available, avoidable synchronous OS start-time
// reads are bypassed.
func TestPreCollectorAttributionBypassesUnnecessaryOSReadsOnExec(t *testing.T) {
	wrapperStart := time.Unix(1_700_000_000, 0)
	t.Setenv(WrapperStartNSEnv, fmt.Sprintf("%d", wrapperStart.UnixNano()))

	yoloEntry := wrapperStart.Add(200 * time.Millisecond)
	collectorStart := yoloEntry.Add(10 * time.Millisecond)

	log := perf.New(func() time.Time { return collectorStart })

	osStartRead := false
	o := &Options{
		Perf: log,
		ProcessStartTime: func() (time.Time, string) {
			osStartRead = true
			return time.Time{}, "should not be probed"
		},
		ProcessEntryTime: func() time.Time {
			return yoloEntry
		},
	}

	o.recordPreCollectorSpans()

	if osStartRead {
		t.Error("o.ProcessStartTime was called when ProcessEntryTime already established yolo start")
	}

	if wrapEv, ok := log.LastEvent("process.wrapper"); !ok || wrapEv.Dur != 200*time.Millisecond {
		t.Errorf("process.wrapper dur = %v, want 200ms", wrapEv.Dur)
	}
	if preEv, ok := log.LastEvent("process.pre_collector"); !ok || preEv.Dur != 10*time.Millisecond {
		t.Errorf("process.pre_collector dur = %v, want 10ms", preEv.Dur)
	}
}

// TestPreCollectorAttributionInvalidWrapperFallback verifies that an invalid wrapper carrier
// records an unavailable note and falls back to OS start evidence.
func TestPreCollectorAttributionInvalidWrapperFallback(t *testing.T) {
	t.Setenv(WrapperStartNSEnv, "invalid-timestamp")

	osStart := time.Unix(1_700_000_000, 0)
	collectorStart := osStart.Add(40 * time.Millisecond)

	log := perf.New(func() time.Time { return collectorStart })

	o := &Options{
		Perf: log,
		ProcessStartTime: func() (time.Time, string) {
			return osStart, ""
		},
	}

	o.recordPreCollectorSpans()

	note, ok := log.LastEvent("process.wrapper.unavailable")
	if !ok || note.Detail != "invalid wrapper start timestamp" {
		t.Errorf("process.wrapper.unavailable note = %v, %v, want detail %q", ok, note.Detail, "invalid wrapper start timestamp")
	}

	preColEv, ok := log.LastEvent("process.pre_collector")
	if !ok {
		t.Fatal("process.pre_collector event not recorded on fallback")
	}
	if preColEv.Dur != 40*time.Millisecond {
		t.Errorf("process.pre_collector dur = %v, want 40ms", preColEv.Dur)
	}
}

// TestPreCollectorFlushesNamedIntervals verifies that pre-collector intervals are flushed into Perf.
func TestPreCollectorFlushesNamedIntervals(t *testing.T) {
	t.Setenv(WrapperStartNSEnv, "")

	osStart := time.Unix(1_700_000_000, 0)
	collectorStart := osStart.Add(20 * time.Millisecond)

	log := perf.New(func() time.Time { return collectorStart })

	o := &Options{
		Perf: log,
		ProcessStartTime: func() (time.Time, string) {
			return osStart, ""
		},
	}
	o.RecordPreCollector("process.parse_run_args", 3*time.Millisecond)
	o.RecordPreCollector("process.wire_pipeline", 5*time.Millisecond)

	o.recordPreCollectorSpans()

	ev1, ok1 := log.LastEvent("process.parse_run_args")
	if !ok1 || ev1.Dur != 3*time.Millisecond {
		t.Errorf("parse_run_args: ok=%v, dur=%v, want 3ms", ok1, ev1.Dur)
	}
	ev2, ok2 := log.LastEvent("process.wire_pipeline")
	if !ok2 || ev2.Dur != 5*time.Millisecond {
		t.Errorf("wire_pipeline: ok=%v, dur=%v, want 5ms", ok2, ev2.Dur)
	}
}
