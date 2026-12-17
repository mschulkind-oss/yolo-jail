package brokercore

import (
	"path/filepath"
	"sync"
	"time"
)

// PredictionWindow is how long an evaluate prediction is kept per workspace and
// command digest for equal-input truthfulness comparison at act time
// (docs/reference/access-introspection.md §8).
const PredictionWindow = 15 * time.Minute

type predictionKey struct {
	workspace     string
	commandDigest string
}

type predictionRecord struct {
	inputsDigest string
	verdict      string
	recordedAt   time.Time
}

// PredictionTracker keeps each workspace's evaluate predictions for PredictionWindow,
// keyed by command digest, so an act with an equal inputs_digest and a different
// verdict can emit a non-blocking prediction-diverged audit event.
type PredictionTracker struct {
	mu      sync.Mutex
	records map[predictionKey]predictionRecord
}

func normalizePredictionWorkspace(workspace string) string {
	if workspace == "" {
		return ""
	}
	return filepath.Clean(workspace)
}

func (t *PredictionTracker) pruneLocked(now time.Time) {
	for k, rec := range t.records {
		if !now.Before(rec.recordedAt.Add(PredictionWindow)) {
			delete(t.records, k)
		}
	}
}

// Record stores an evaluate prediction for (workspace, commandDigest) at now.
func (t *PredictionTracker) Record(now time.Time, workspace, commandDigest, inputsDigest, verdict string) {
	if t == nil || commandDigest == "" || inputsDigest == "" || verdict == "" {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.records == nil {
		t.records = make(map[predictionKey]predictionRecord)
	}
	t.pruneLocked(now)
	key := predictionKey{workspace: normalizePredictionWorkspace(workspace), commandDigest: commandDigest}
	t.records[key] = predictionRecord{
		inputsDigest: inputsDigest,
		verdict:      verdict,
		recordedAt:   now,
	}
}

// CheckAct compares an act's (inputsDigest, actVerdict) against any kept prediction
// for (workspace, commandDigest) within PredictionWindow. It returns (true, predictedVerdict)
// only when a live prediction exists with an equal inputsDigest and a different verdict.
func (t *PredictionTracker) CheckAct(now time.Time, workspace, commandDigest, inputsDigest, actVerdict string) (bool, string) {
	if t == nil || commandDigest == "" || inputsDigest == "" || actVerdict == "" {
		return false, ""
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.records) == 0 {
		return false, ""
	}
	t.pruneLocked(now)
	key := predictionKey{workspace: normalizePredictionWorkspace(workspace), commandDigest: commandDigest}
	rec, ok := t.records[key]
	if !ok {
		return false, ""
	}
	if rec.inputsDigest == inputsDigest && rec.verdict != actVerdict {
		return true, rec.verdict
	}
	return false, ""
}
