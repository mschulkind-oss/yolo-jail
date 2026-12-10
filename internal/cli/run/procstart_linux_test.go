//go:build linux

package run

import (
	"testing"
	"time"
)

func TestParseSelfStartTime(t *testing.T) {
	boot := time.Unix(1_700_000_000, 0)
	stat := []byte("1234 (yolo (dev)) S 1 1234 1234 0 -1 4194304 100 0 0 0 1 0 0 0 20 0 1 0 54321 1000 100")
	got, reason := parseSelfStartTime(stat, boot)
	if reason != "" {
		t.Fatalf("unexpected reason: %s", reason)
	}
	want := boot.Add(54321 * time.Second / userHZ)
	if !got.Equal(want) {
		t.Errorf("got %v, want %v", got, want)
	}

	if bad, reason := parseSelfStartTime([]byte("garbage"), boot); !bad.IsZero() || reason == "" {
		t.Errorf("expected zero time and reason for garbage, got %v %q", bad, reason)
	}
}

func TestParseSelfStartTimeFromBootElapsed(t *testing.T) {
	// Simulate a host booted at 1700000000.922s (0.922s sub-second offset that /proc/stat btime
	// truncates away). Process started at 100.00s uptime (ticks=10000) and collector sampled 50ms
	// later (bootElapsed=100.05s). pre_collector must be 50ms, not 972ms.
	now := time.Unix(1_700_000_100, 972_000_000)
	bootElapsed := 100*time.Second + 50*time.Millisecond
	stat := []byte("1234 (yolo (dev)) S 1 1234 1234 0 -1 4194304 100 0 0 0 1 0 0 0 20 0 1 0 10000 1000 100")

	got, reason := parseSelfStartTimeFromBootElapsed(stat, now, bootElapsed)
	if reason != "" {
		t.Fatalf("unexpected reason: %s", reason)
	}
	want := now.Add(-50 * time.Millisecond)
	if !got.Equal(want) {
		t.Errorf("got %v, want %v (age=%v, want 50ms)", got, want, now.Sub(got))
	}

	// Clamps negative age (e.g. tick rounding) to 0 rather than returning a future start time.
	clamped, reason := parseSelfStartTimeFromBootElapsed(stat, now, 100*time.Second-5*time.Millisecond)
	if reason != "" {
		t.Fatalf("unexpected reason on clamp: %s", reason)
	}
	if !clamped.Equal(now) {
		t.Errorf("clamped = %v, want %v", clamped, now)
	}

	if bad, reason := parseSelfStartTimeFromBootElapsed([]byte("garbage"), now, bootElapsed); !bad.IsZero() || reason == "" {
		t.Errorf("expected zero time and reason for garbage, got %v %q", bad, reason)
	}
}

func TestOSProcessStartTimeReturnsValidTimestamp(t *testing.T) {
	got, reason := osProcessStartTime()
	if reason != "" {
		t.Fatalf("osProcessStartTime() failed: %s", reason)
	}
	if got.IsZero() {
		t.Fatal("osProcessStartTime() returned zero time")
	}
}
