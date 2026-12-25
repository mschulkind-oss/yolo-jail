package cli

import (
	"bytes"
	"encoding/json"
	"io"
	"math"
	"strings"
	"testing"
	"time"
)

func TestRunUsageHelpAndValidation(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if rc := runUsageWith(nil, true, func(string) string { return "" }, &stdout, &stderr); rc != 2 {
		t.Fatalf("empty args rc = %d, want 2", rc)
	}
	if !strings.Contains(stderr.String(), "yolo usage <claude|codex|agy>") {
		t.Fatalf("stderr = %q, want usage text", stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	if rc := runUsageWith([]string{"--help"}, false, func(string) string { return "" }, &stdout, &stderr); rc != 0 {
		t.Fatalf("--help rc = %d, want 0", rc)
	}
	if !strings.Contains(stdout.String(), "yolo usage codex --json") {
		t.Fatalf("stdout = %q, want examples", stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	if rc := runUsageWith([]string{"bogus"}, true, func(string) string { return "" }, &stdout, &stderr); rc != 2 {
		t.Fatalf("unknown provider rc = %d, want 2", rc)
	}
	if !strings.Contains(stderr.String(), `unknown provider "bogus"`) {
		t.Fatalf("stderr = %q, want unknown provider error", stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	if rc := runUsageWith([]string{"codex", "--bogus"}, true, func(string) string { return "" }, &stdout, &stderr); rc != 2 {
		t.Fatalf("unknown flag rc = %d, want 2", rc)
	}
	if !strings.Contains(stderr.String(), `unknown flag "--bogus"`) {
		t.Fatalf("stderr = %q, want unknown flag error", stderr.String())
	}
}

func TestRunUsageInJailDelegatesToProviderHandlers(t *testing.T) {
	var stdout, stderr bytes.Buffer
	rc := runUsageWith([]string{"codex"}, true, func(string) string { return "" }, &stdout, &stderr)
	if rc != 1 || !strings.Contains(stderr.String(), "Codex usage broker unavailable") {
		t.Fatalf("codex in-jail rc=%d stderr=%q, want broker unavailable", rc, stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	rc = runUsageWith([]string{"claude"}, true, func(string) string { return "" }, &stdout, &stderr)
	if rc != 1 || !strings.Contains(stderr.String(), "Claude usage broker unavailable") {
		t.Fatalf("claude in-jail rc=%d stderr=%q, want broker unavailable", rc, stderr.String())
	}
}

func assertFloatPtrNear(t *testing.T, label string, got *float64, want float64) {
	t.Helper()
	if got == nil {
		t.Fatalf("%s = nil, want %.2f", label, want)
	}
	if math.Abs(*got-want) > 0.02 {
		t.Fatalf("%s = %.4f, want %.2f", label, *got, want)
	}
}

func TestNormalizeUsageCodex(t *testing.T) {
	now := time.Date(2026, 12, 25, 22, 0, 0, 0, time.UTC)
	raw := `{
		"rate_limit": {
			"primary_window": {
				"used_percent": 81,
				"limit_window_seconds": 604800,
				"reset_after_seconds": 151200,
				"reset_at": 1798388400
			},
			"secondary_window": null
		},
		"code_review_rate_limit": {
			"primary_window": {
				"used_percent": 10,
				"limit_window_seconds": 18000,
				"reset_after_seconds": 9000
			}
		}
	}`
	norm, err := normalizeUsage("codex", []byte(raw), now)
	if err != nil {
		t.Fatalf("normalizeUsage(codex): %v", err)
	}
	if norm.Provider != "codex" || len(norm.Windows) != 2 {
		t.Fatalf("got provider=%s windows=%d, want codex / 2", norm.Provider, len(norm.Windows))
	}

	w0 := norm.Windows[0]
	if w0.ID != "rate_limit.primary_window" || w0.Window != "weekly" || w0.UsedPercent != 81 || w0.WindowSeconds != 604800 {
		t.Fatalf("w0 = %+v", w0)
	}
	if w0.ResetAfterSeconds == nil || *w0.ResetAfterSeconds != 151200 {
		t.Fatalf("w0.ResetAfterSeconds = %v, want 151200", w0.ResetAfterSeconds)
	}
	if w0.ResetAt == "" {
		t.Fatalf("w0.ResetAt empty")
	}
	assertFloatPtrNear(t, "w0.WindowPacePercent", w0.WindowPacePercent, 75.0)
	assertFloatPtrNear(t, "w0.PaceDeltaPts", w0.PaceDeltaPts, 6.0)

	w1 := norm.Windows[1]
	if w1.ID != "code_review_rate_limit.primary_window" || w1.Window != "5h" || w1.WindowSeconds != 18000 {
		t.Fatalf("w1 = %+v", w1)
	}
	assertFloatPtrNear(t, "w1.WindowPacePercent", w1.WindowPacePercent, 50.0)
	assertFloatPtrNear(t, "w1.PaceDeltaPts", w1.PaceDeltaPts, -40.0)
}

func TestNormalizeUsageAgy(t *testing.T) {
	now := time.Date(2026, 12, 25, 22, 0, 0, 0, time.UTC)
	raw := `{
		"status": "SUCCESS",
		"command": {
			"name": "usage",
			"data": {
				"groups": [
					{
						"name": "Gemini Models",
						"buckets": [
							{
								"id": "gemini-weekly",
								"name": "Weekly Limit Remaining",
								"window": "weekly",
								"remaining_fraction": 0.75,
								"reset_time": "2026-12-27T16:00:00Z"
							},
							{
								"id": "gemini-5h",
								"name": "Five Hour Limit Remaining",
								"window": "5h",
								"remaining_fraction": 0.90,
								"reset_time": "2026-12-26T00:30:00Z"
							}
						]
					},
					{
						"name": "Claude and GPT models",
						"buckets": [
							{
								"id": "3p-weekly",
								"name": "Weekly Limit Remaining",
								"window": "weekly",
								"remaining_fraction": 1
							}
						]
					}
				]
			}
		}
	}`
	norm, err := normalizeUsage("agy", []byte(raw), now)
	if err != nil {
		t.Fatalf("normalizeUsage(agy): %v", err)
	}
	if len(norm.Windows) != 3 {
		t.Fatalf("windows = %d, want 3", len(norm.Windows))
	}

	w0 := norm.Windows[0]
	// 42h remaining out of 168h (604800s) => 75% elapsed, 25% used => delta -50.
	if w0.ID != "gemini-weekly" || w0.UsedPercent != 25 || w0.WindowSeconds != 604800 {
		t.Fatalf("w0 = %+v", w0)
	}
	if w0.ResetAfterSeconds == nil || *w0.ResetAfterSeconds != 151200 {
		t.Fatalf("w0.ResetAfterSeconds = %v, want 151200", w0.ResetAfterSeconds)
	}
	assertFloatPtrNear(t, "w0.WindowPacePercent", w0.WindowPacePercent, 75.0)
	assertFloatPtrNear(t, "w0.PaceDeltaPts", w0.PaceDeltaPts, -50.0)

	w1 := norm.Windows[1]
	// 2.5h remaining out of 5h (18000s) => 50% elapsed, 10% used => delta -40.
	if w1.ID != "gemini-5h" || w1.UsedPercent != 10 || w1.WindowSeconds != 18000 {
		t.Fatalf("w1 = %+v", w1)
	}
	assertFloatPtrNear(t, "w1.WindowPacePercent", w1.WindowPacePercent, 50.0)
	assertFloatPtrNear(t, "w1.PaceDeltaPts", w1.PaceDeltaPts, -40.0)

	w2 := norm.Windows[2]
	if w2.ID != "3p-weekly" || w2.UsedPercent != 0 || w2.WindowPacePercent != nil || w2.PaceDeltaPts != nil {
		t.Fatalf("untouched bucket should omit pace fields: %+v", w2)
	}
}

func TestNormalizeUsageClaude(t *testing.T) {
	now := time.Date(2026, 12, 25, 22, 0, 0, 0, time.UTC)
	raw := `{
		"five_hour": {"utilization": 40, "resets_at": "2026-12-26T00:30:00Z"},
		"seven_day": {"utilization": 60, "resets_at": "2026-12-27T16:00:00Z"},
		"seven_day_sonnet": {"utilization": 5, "resets_at": null}
	}`
	norm, err := normalizeUsage("claude", []byte(raw), now)
	if err != nil {
		t.Fatalf("normalizeUsage(claude): %v", err)
	}
	if len(norm.Windows) != 3 {
		t.Fatalf("windows = %d, want 3", len(norm.Windows))
	}

	w0 := norm.Windows[0]
	if w0.ID != "five_hour" || w0.Window != "5h" || w0.WindowSeconds != 18000 || w0.UsedPercent != 40 {
		t.Fatalf("w0 = %+v", w0)
	}
	assertFloatPtrNear(t, "w0.WindowPacePercent", w0.WindowPacePercent, 50.0)
	assertFloatPtrNear(t, "w0.PaceDeltaPts", w0.PaceDeltaPts, -10.0)

	w1 := norm.Windows[1]
	if w1.ID != "seven_day" || w1.Window != "weekly" || w1.WindowSeconds != 604800 || w1.UsedPercent != 60 {
		t.Fatalf("w1 = %+v", w1)
	}
	assertFloatPtrNear(t, "w1.WindowPacePercent", w1.WindowPacePercent, 75.0)
	assertFloatPtrNear(t, "w1.PaceDeltaPts", w1.PaceDeltaPts, -15.0)

	w2 := norm.Windows[2]
	if w2.ID != "seven_day_sonnet" || w2.WindowPacePercent != nil || w2.PaceDeltaPts != nil {
		t.Fatalf("w2 should omit pace fields when resets_at is null: %+v", w2)
	}
}

func TestRunUsageJSONFlag(t *testing.T) {
	now := time.Date(2026, 12, 25, 22, 0, 0, 0, time.UTC)
	raw := `{"rate_limit":{"primary_window":{"used_percent":81,"limit_window_seconds":604800,"reset_after_seconds":151200}}}`
	runner := func(provider string, _ []string, _ bool, _ func(string) string, stdout, _ io.Writer) int {
		if provider != "codex" {
			t.Fatalf("provider = %q, want codex", provider)
		}
		_, _ = io.WriteString(stdout, raw)
		return 0
	}

	for _, args := range [][]string{{"codex", "--json"}, {"--json", "codex"}} {
		var out, errBuf bytes.Buffer
		rc := runUsageWithDeps(args, true, func(string) string { return "" }, func() time.Time { return now }, runner, &out, &errBuf)
		if rc != 0 || errBuf.Len() != 0 {
			t.Fatalf("args=%v rc=%d err=%q", args, rc, errBuf.String())
		}
		var parsed normalizedUsage
		if err := json.Unmarshal(out.Bytes(), &parsed); err != nil {
			t.Fatalf("args=%v unmarshal: %v\n%s", args, err, out.String())
		}
		if parsed.Provider != "codex" || len(parsed.Windows) != 1 {
			t.Fatalf("args=%v parsed=%+v", args, parsed)
		}
		assertFloatPtrNear(t, "pace_delta_pts", parsed.Windows[0].PaceDeltaPts, 6.0)
	}
}
