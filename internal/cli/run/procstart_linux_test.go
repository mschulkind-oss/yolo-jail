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
