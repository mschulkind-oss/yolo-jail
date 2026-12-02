package check

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/brokeraudit"
)

func TestPredictionDivergenceFinding(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	auditPath := filepath.Join(t.TempDir(), "audit.jsonl")
	log := brokeraudit.Open(auditPath, nil)
	log.Append(brokeraudit.Event{
		Event:            "prediction-diverged",
		Service:          "github",
		Jail:             "j1",
		Workspace:        "/ws",
		Argv:             []string{"pr", "merge", "1"},
		Set:              "prediction-diverged",
		Outcome:          "runs",
		PredictedVerdict: "asks",
		ActVerdict:       "runs",
		CommandDigest:    "cmd1",
		InputsDigest:     "in1",
		Reason:           "predicted asks, act runs",
	})

	var out bytes.Buffer
	opts := baseOptions(t, &out)
	opts.BrokerAuditLog = auditPath
	rc := Check(opts)
	got := stripANSI(out.String())
	if rc != 1 {
		t.Fatalf("Check exit = %d, want 1\n%s", rc, got)
	}
	if !strings.Contains(got, "[FAIL]") || !strings.Contains(got, "yolo audit --event prediction-diverged") {
		t.Fatalf("expected [FAIL] finding naming `yolo audit --event prediction-diverged`, got:\n%s", got)
	}
}
