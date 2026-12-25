package cli

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
)

type normalizedUsage struct {
	Provider    string                  `json:"provider"`
	CollectedAt string                  `json:"collected_at"`
	Windows     []normalizedUsageWindow `json:"windows"`
	Raw         json.RawMessage         `json:"raw"`
}

type normalizedUsageWindow struct {
	ID                string   `json:"id"`
	Group             string   `json:"group,omitempty"`
	Name              string   `json:"name,omitempty"`
	Window            string   `json:"window,omitempty"`
	UsedPercent       float64  `json:"used_percent"`
	WindowSeconds     int64    `json:"window_seconds"`
	ResetAfterSeconds *int64   `json:"reset_after_seconds,omitempty"`
	ResetAt           string   `json:"reset_at,omitempty"`
	WindowPacePercent *float64 `json:"window_pace_percent,omitempty"`
	PaceDeltaPts      *float64 `json:"pace_delta_pts,omitempty"`
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}

func clampFloat(v, minVal, maxVal float64) float64 {
	if v < minVal {
		return minVal
	}
	if v > maxVal {
		return maxVal
	}
	return v
}

func populatePace(w *normalizedUsageWindow) {
	if w.WindowSeconds <= 0 || w.ResetAfterSeconds == nil {
		return
	}
	resetAfter := *w.ResetAfterSeconds
	if resetAfter < 0 {
		resetAfter = 0
	} else if resetAfter > w.WindowSeconds {
		resetAfter = w.WindowSeconds
	}
	pace := round2(100 * (1 - float64(resetAfter)/float64(w.WindowSeconds)))
	delta := round2(w.UsedPercent - pace)
	w.WindowPacePercent = &pace
	w.PaceDeltaPts = &delta
}

func windowLabelFromSeconds(ws int64) string {
	switch ws {
	case 604800:
		return "weekly"
	case 18000:
		return "5h"
	case 86400:
		return "24h"
	default:
		if ws > 0 {
			return fmt.Sprintf("%ds", ws)
		}
		return ""
	}
}

func windowSecondsFromLabel(label string) int64 {
	switch strings.ToLower(strings.TrimSpace(label)) {
	case "weekly", "7d":
		return 604800
	case "5h":
		return 18000
	case "24h", "1d", "daily":
		return 86400
	default:
		return 0
	}
}

func normalizeUsage(provider string, raw []byte, now time.Time) (*normalizedUsage, error) {
	if !json.Valid(raw) {
		return nil, fmt.Errorf("provider %s returned invalid JSON", provider)
	}
	out := &normalizedUsage{
		Provider:    provider,
		CollectedAt: now.UTC().Format(time.RFC3339),
		Windows:     []normalizedUsageWindow{},
		Raw:         json.RawMessage(raw),
	}
	var err error
	switch provider {
	case "codex":
		out.Windows, err = normalizeCodexWindows(raw, now)
	case "agy":
		out.Windows, err = normalizeAgyWindows(raw, now)
	case "claude":
		out.Windows, err = normalizeClaudeWindows(raw, now)
	default:
		return nil, fmt.Errorf("unknown provider %q", provider)
	}
	if err != nil {
		return nil, err
	}
	return out, nil
}

type codexRawWindow struct {
	UsedPercent        float64 `json:"used_percent"`
	LimitWindowSeconds int64   `json:"limit_window_seconds"`
	ResetAfterSeconds  *int64  `json:"reset_after_seconds"`
	ResetAt            *int64  `json:"reset_at"`
}

type codexRateLimitGroup struct {
	PrimaryWindow   *codexRawWindow `json:"primary_window"`
	SecondaryWindow *codexRawWindow `json:"secondary_window"`
}

func normalizeCodexWindows(raw []byte, now time.Time) ([]normalizedUsageWindow, error) {
	var payload struct {
		RateLimit           *codexRateLimitGroup `json:"rate_limit"`
		CodeReviewRateLimit *codexRateLimitGroup `json:"code_review_rate_limit"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, fmt.Errorf("parse codex usage JSON: %w", err)
	}
	windows := []normalizedUsageWindow{}
	addGroup := func(groupName string, grp *codexRateLimitGroup) {
		if grp == nil {
			return
		}
		for _, slot := range []struct {
			key string
			win *codexRawWindow
		}{
			{"primary_window", grp.PrimaryWindow},
			{"secondary_window", grp.SecondaryWindow},
		} {
			if slot.win == nil {
				continue
			}
			w := normalizedUsageWindow{
				ID:            groupName + "." + slot.key,
				Group:         groupName,
				Name:          slot.key,
				Window:        windowLabelFromSeconds(slot.win.LimitWindowSeconds),
				UsedPercent:   round2(slot.win.UsedPercent),
				WindowSeconds: slot.win.LimitWindowSeconds,
			}
			if slot.win.ResetAfterSeconds != nil {
				v := *slot.win.ResetAfterSeconds
				if v < 0 {
					v = 0
				}
				w.ResetAfterSeconds = &v
			} else if slot.win.ResetAt != nil {
				v := *slot.win.ResetAt - now.Unix()
				if v < 0 {
					v = 0
				}
				w.ResetAfterSeconds = &v
			}
			if slot.win.ResetAt != nil {
				w.ResetAt = time.Unix(*slot.win.ResetAt, 0).UTC().Format(time.RFC3339)
			}
			populatePace(&w)
			windows = append(windows, w)
		}
	}
	addGroup("rate_limit", payload.RateLimit)
	addGroup("code_review_rate_limit", payload.CodeReviewRateLimit)
	return windows, nil
}

func normalizeAgyWindows(raw []byte, now time.Time) ([]normalizedUsageWindow, error) {
	var payload struct {
		Command struct {
			Data struct {
				Groups []struct {
					Name    string `json:"name"`
					Buckets []struct {
						ID                string  `json:"id"`
						Name              string  `json:"name"`
						Window            string  `json:"window"`
						RemainingFraction float64 `json:"remaining_fraction"`
						ResetTime         string  `json:"reset_time"`
					} `json:"buckets"`
				} `json:"groups"`
			} `json:"data"`
		} `json:"command"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, fmt.Errorf("parse agy usage JSON: %w", err)
	}
	windows := []normalizedUsageWindow{}
	for _, grp := range payload.Command.Data.Groups {
		for _, b := range grp.Buckets {
			w := normalizedUsageWindow{
				ID:            b.ID,
				Group:         grp.Name,
				Name:          b.Name,
				Window:        b.Window,
				UsedPercent:   round2(clampFloat((1-b.RemainingFraction)*100, 0, 100)),
				WindowSeconds: windowSecondsFromLabel(b.Window),
			}
			if b.ResetTime != "" {
				if t, err := time.Parse(time.RFC3339, b.ResetTime); err == nil {
					w.ResetAt = t.UTC().Format(time.RFC3339)
					after := int64(math.Round(t.Sub(now).Seconds()))
					if after < 0 {
						after = 0
					}
					w.ResetAfterSeconds = &after
					populatePace(&w)
				}
			}
			windows = append(windows, w)
		}
	}
	return windows, nil
}

func normalizeClaudeWindows(raw []byte, now time.Time) ([]normalizedUsageWindow, error) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		return nil, fmt.Errorf("parse claude usage JSON: %w", err)
	}
	priorityKeys := []string{"five_hour", "seven_day"}
	seen := make(map[string]bool, len(priorityKeys))
	orderedKeys := make([]string, 0, len(top))
	for _, k := range priorityKeys {
		if _, ok := top[k]; ok {
			orderedKeys = append(orderedKeys, k)
			seen[k] = true
		}
	}
	var rest []string
	for k := range top {
		if !seen[k] {
			rest = append(rest, k)
		}
	}
	slices.Sort(rest)
	orderedKeys = append(orderedKeys, rest...)

	windows := []normalizedUsageWindow{}
	for _, key := range orderedKeys {
		var entry struct {
			Utilization *float64 `json:"utilization"`
			ResetsAt    *string  `json:"resets_at"`
		}
		if err := json.Unmarshal(top[key], &entry); err != nil || entry.Utilization == nil {
			continue
		}
		var winLabel string
		var winSecs int64
		switch {
		case strings.HasPrefix(key, "five_hour"):
			winLabel = "5h"
			winSecs = 18000
		case strings.HasPrefix(key, "seven_day"):
			winLabel = "weekly"
			winSecs = 604800
		}
		w := normalizedUsageWindow{
			ID:            key,
			Name:          key,
			Window:        winLabel,
			UsedPercent:   round2(*entry.Utilization),
			WindowSeconds: winSecs,
		}
		if entry.ResetsAt != nil && *entry.ResetsAt != "" {
			if t, err := time.Parse(time.RFC3339, *entry.ResetsAt); err == nil {
				w.ResetAt = t.UTC().Format(time.RFC3339)
				after := int64(math.Round(t.Sub(now).Seconds()))
				if after < 0 {
					after = 0
				}
				w.ResetAfterSeconds = &after
				populatePace(&w)
			}
		}
		windows = append(windows, w)
	}
	return windows, nil
}
