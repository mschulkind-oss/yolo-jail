package integration

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/brokeraudit"
	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
)

func TestAccessEndToEnd(t *testing.T) {
	fx := newGitHubBrokerFixture(t)
	fx.recordScope(t, "yolo-it/app")

	script := strings.Join([]string{
		"set -e",
		"echo '===READOUT==='",
		"yolo access --json",
		"echo '===PREDICT==='",
		"yolo access --json -- gh pr merge 40 -R yolo-it/app",
		"echo '===ASK==='",
		"yolo access --ask --json -- gh pr merge 40 -R yolo-it/app",
	}, "\n")

	r := runYolo(t, fx.dir, script, fx.opts...)
	if r.rc != 0 {
		t.Fatalf("in-jail script failed (rc=%d):\n%s", r.rc, r.combined())
	}

	out := r.stdout
	readoutBody, rest, ok := strings.Cut(out, "===PREDICT===")
	if !ok {
		t.Fatalf("missing ===PREDICT=== marker:\n%s", out)
	}
	_, readoutJSON, ok := strings.Cut(readoutBody, "===READOUT===")
	if !ok {
		t.Fatalf("missing ===READOUT=== marker:\n%s", out)
	}
	predictJSON, askJSON, ok := strings.Cut(rest, "===ASK===")
	if !ok {
		t.Fatalf("missing ===ASK=== marker:\n%s", out)
	}

	var readout struct {
		Schema  string `json:"schema"`
		Sources []struct {
			Source string `json:"source"`
			State  string `json:"state"`
			Read   string `json:"read"`
		} `json:"sources"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(readoutJSON)), &readout); err != nil {
		t.Fatalf("decode readout: %v\n%s", err, readoutJSON)
	}
	if readout.Schema != "yolo.access/1" {
		t.Fatalf("unexpected readout schema: %+v", readout)
	}
	foundGH := false
	for _, s := range readout.Sources {
		if s.Source == "github" {
			foundGH = true
			if s.State != "running" || s.Read != "granted" {
				t.Fatalf("unexpected github readout source: %+v", s)
			}
		}
	}
	if !foundGH {
		t.Fatalf("github source missing from readout: %+v", readout)
	}

	var pred, ask struct {
		Schema        string `json:"schema"`
		Source        string `json:"source"`
		Verdict       string `json:"verdict"`
		CommandDigest string `json:"command_digest"`
		InputsDigest  string `json:"inputs_digest"`
		RequestID     string `json:"request_id"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(predictJSON)), &pred); err != nil {
		t.Fatalf("decode prediction: %v\n%s", err, predictJSON)
	}
	if pred.Schema != "yolo.access.prediction/1" || pred.Source != "github" || pred.Verdict != "asks" || pred.CommandDigest == "" || pred.InputsDigest == "" || pred.RequestID != "" {
		t.Fatalf("unexpected prediction: %+v", pred)
	}

	if err := json.Unmarshal([]byte(strings.TrimSpace(askJSON)), &ask); err != nil {
		t.Fatalf("decode ask: %v\n%s", err, askJSON)
	}
	if ask.Schema != "yolo.access.prediction/1" || ask.Verdict != "asks" || ask.CommandDigest != pred.CommandDigest || !strings.HasPrefix(ask.RequestID, "r-") {
		t.Fatalf("unexpected ask response: %+v", ask)
	}

	ghLog, err := os.ReadFile(fx.argvLog)
	if err != nil {
		t.Fatalf("reading fake gh log: %v", err)
	}
	if strings.Contains(string(ghLog), "pr merge") {
		t.Fatalf("fake host gh ran during evaluate/--ask:\n%s", ghLog)
	}

	// Verify host audit parity via `yolo audit --event evaluate --json` and `--event prediction-diverged`.
	auditRes := runCommand(t, fx.dir, []string{"audit", "--event", "evaluate", "--json"}, append(fx.opts, withHostSemantics())...)
	if auditRes.rc != 0 {
		t.Fatalf("yolo audit --event evaluate failed (rc=%d):\n%s", auditRes.rc, auditRes.combined())
	}
	var matchedEval bool
	for _, line := range strings.Split(strings.TrimSpace(auditRes.stdout), "\n") {
		if line == "" {
			continue
		}
		var ev brokeraudit.Event
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			t.Fatalf("decode audit line %q: %v", line, err)
		}
		if ev.Event != "evaluate" {
			t.Fatalf("unexpected event from --event evaluate: %+v", ev)
		}
		if ev.CommandDigest == pred.CommandDigest && ev.InputsDigest == pred.InputsDigest && ev.Outcome == "asks" {
			matchedEval = true
		}
	}
	if !matchedEval {
		t.Fatalf("expected evaluate audit event matching digest %s / %s, got:\n%s",
			shquote.Join([]string{pred.CommandDigest}), pred.InputsDigest, auditRes.stdout)
	}

	divRes := runCommand(t, fx.dir, []string{"audit", "--event", "prediction-diverged", "--json"}, append(fx.opts, withHostSemantics())...)
	if divRes.rc != 0 {
		t.Fatalf("yolo audit --event prediction-diverged failed (rc=%d):\n%s", divRes.rc, divRes.combined())
	}
	if strings.TrimSpace(divRes.stdout) != "" {
		t.Fatalf("unexpected prediction-diverged events:\n%s", divRes.stdout)
	}
}
