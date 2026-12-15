package jailcontent

import (
	"strings"
	"testing"
)

func TestBriefingCaptureBuildsAlert(t *testing.T) {
	base := BriefingInput{
		Workspace: "/workspace",
		NetMode:   "bridge",
	}

	t.Run("omits_alert_when_empty_or_all_current", func(t *testing.T) {
		if got := BriefingContent(base); strings.Contains(got, "Fallback/skipped") {
			t.Fatalf("empty CaptureBuilds must not add fallback notice:\n%s", got)
		}
		current := base
		current.CaptureBuilds = []CaptureBuildStatus{
			{
				Key:          "forkpack/tool",
				Pack:         "forkpack",
				Name:         "tool",
				Kind:         "patched-fork",
				ActiveSHA:    "2222222222222222222222222222222222222222",
				RequestedSHA: "2222222222222222222222222222222222222222",
				Status:       "current",
			},
		}
		if got := BriefingContent(current); strings.Contains(got, "Fallback/skipped") {
			t.Fatalf("all-current CaptureBuilds must not bloat routine briefing:\n%s", got)
		}
	})

	t.Run("surfaces_one_line_notice_for_cached_good_and_skipped", func(t *testing.T) {
		degraded := base
		degraded.CaptureBuilds = []CaptureBuildStatus{
			{
				Key:            "forkpack/tool",
				Pack:           "forkpack",
				Name:           "tool",
				Kind:           "patched-fork",
				ActiveSHA:      "2222222222222222222222222222222222222222",
				ActiveLabel:    "v1.1.0 (22222222) + 1 patch",
				RequestedSHA:   "3333333333333333333333333333333333333333",
				RequestedLabel: "v1.2.0 (33333333)",
				Status:         "cached-good",
				Hatch:          "YOLO_USE_CACHED_GOOD",
			},
			{
				Key:            "extpack/myext",
				Pack:           "extpack",
				Name:           "myext",
				Kind:           "patched-extension",
				RequestedSHA:   "4444444444444444444444444444444444444444",
				RequestedLabel: "44444444",
				Status:         "skipped",
				Hatch:          "YOLO_SKIP_EXTENSIONS",
			},
		}
		got := BriefingContent(degraded)
		for _, want := range []string{
			"Fallback/skipped",
			"forkpack/tool",
			"cached-good",
			"22222222",
			"33333333",
			"extpack/myext",
			"skipped",
			"yolo describe --json",
			"yolo pack ls",
		} {
			if !strings.Contains(got, want) {
				t.Errorf("degraded briefing missing %q:\n%s", want, got)
			}
		}
	})
}
