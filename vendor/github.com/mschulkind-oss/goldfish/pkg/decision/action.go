package decision

import (
	"encoding/json"
	"fmt"
	"io"
)

// ActionResult implements Pillar 2 streaming-vs-JSON duality for action verbs:
// in human mode, status lines stream immediately to w; in JSON mode, lines are
// captured silently and emitted together as one valid JSON object on Finish.
type ActionResult struct {
	w        io.Writer
	jsonMode bool
	steps    []string
	data     map[string]any
}

// ActionPayload is the JSON structure emitted by ActionResult.Finish in JSON mode.
type ActionPayload struct {
	OK      bool           `json:"ok"`
	Summary string         `json:"summary,omitempty"`
	Steps   []string       `json:"steps,omitempty"`
	Data    map[string]any `json:"data,omitempty"`
}

// NewActionResult constructs an ActionResult targeting w.
func NewActionResult(w io.Writer, jsonMode bool) *ActionResult {
	return &ActionResult{
		w:        w,
		jsonMode: jsonMode,
		data:     make(map[string]any),
	}
}

// Line records a progress or outcome line. In human mode it streams immediately
// to stdout; in JSON mode it is buffered into the final payload's steps slice.
func (a *ActionResult) Line(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	a.steps = append(a.steps, msg)
	if !a.jsonMode {
		fmt.Fprintln(a.w, msg)
	}
}

// Set attaches a structured key-value field to the JSON payload's data map.
func (a *ActionResult) Set(key string, val any) {
	a.data[key] = val
}

// Finish completes the action verb. In JSON mode it encodes one strict JSON object;
// in human mode it prints summary if non-empty.
func (a *ActionResult) Finish(ok bool, summary string) error {
	if a.jsonMode {
		payload := ActionPayload{
			OK:      ok,
			Summary: summary,
			Steps:   a.steps,
		}
		if len(a.data) > 0 {
			payload.Data = a.data
		}
		enc := json.NewEncoder(a.w)
		enc.SetIndent("", "  ")
		return enc.Encode(payload)
	}
	if summary != "" {
		_, err := fmt.Fprintln(a.w, summary)
		return err
	}
	return nil
}
