package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/goldfish/pkg/decision"
	"github.com/mschulkind-oss/yolo-jail/internal/ghbroker"
)

func TestDecisionEnvelopeSingleSourceProjection(t *testing.T) {
	env := newDecisionEnvelope(
		"deny",
		"policy",
		"push to main requires host approval",
		"human",
		[]string{"yolo access --ask -- git push origin main"},
		[]string{"yolo approve"},
	)
	env.Details = map[string]any{"command": "yolo git-remote"}

	// Human mode: Happy Path prose on stderr, empty stdout, exit 4.
	var outHuman, errHuman bytes.Buffer
	rcHuman := emitDecision(env, &outHuman, &errHuman, false)
	if rcHuman != 4 {
		t.Errorf("human exit = %d, want 4", rcHuman)
	}
	if outHuman.Len() != 0 {
		t.Errorf("human refusal wrote to stdout: %q", outHuman.String())
	}
	if !strings.Contains(errHuman.String(), "yolo git-remote: push to main requires host approval") {
		t.Errorf("human stderr missing why: %q", errHuman.String())
	}
	if !strings.Contains(errHuman.String(), "yolo approve") {
		t.Errorf("human stderr missing next step: %q", errHuman.String())
	}

	// JSON mode: valid DecisionEnvelope on stdout, empty stderr, exit 4.
	var outJSON, errJSON bytes.Buffer
	rcJSON := emitDecision(env, &outJSON, &errJSON, true)
	if rcJSON != 4 {
		t.Errorf("json exit = %d, want 4", rcJSON)
	}
	if errJSON.Len() != 0 {
		t.Errorf("json refusal wrote to stderr: %q", errJSON.String())
	}
	parsed, errs := decision.ParseAndValidate(outJSON.Bytes())
	if len(errs) > 0 {
		t.Fatalf("ParseAndValidate errors: %v\nraw:\n%s", errs, outJSON.String())
	}
	if parsed.Decision != "deny" || parsed.Layer != "policy" || parsed.Actor != "human" {
		t.Errorf("unexpected parsed envelope: %+v", parsed)
	}
}

func TestDecisionEnvelopeFencedDownstreamOutput(t *testing.T) {
	env := newDecisionEnvelope(
		"blocked",
		"downstream-hook",
		"pre-commit hook failed",
		"agent",
		[]string{"yolo check"},
		[]string{},
	)
	env.Downstream = newFencedDownstream("git commit", 1, "lint error on line 4", "")

	var outJSON, errJSON bytes.Buffer
	rc := emitDecision(env, &outJSON, &errJSON, true)
	if rc != 4 {
		t.Errorf("downstream-hook exit = %d, want 4", rc)
	}
	parsed, errs := decision.ParseAndValidate(outJSON.Bytes())
	if len(errs) > 0 {
		t.Fatalf("ParseAndValidate errors: %v", errs)
	}
	if parsed.Downstream == nil || parsed.Downstream.Trusted == nil || *parsed.Downstream.Trusted {
		t.Errorf("downstream must be marked trusted=false: %+v", parsed.Downstream)
	}

	var outHuman, errHuman bytes.Buffer
	emitDecision(env, &outHuman, &errHuman, false)
	if !strings.Contains(errHuman.String(), "untrusted") {
		t.Errorf("human stderr must fence untrusted downstream output: %q", errHuman.String())
	}
}

func TestAccessNoBrokerEmitsDecisionEnvelopeInJSONMode(t *testing.T) {
	dir := t.TempDir()
	outF, err := os.Create(filepath.Join(dir, "stdout"))
	if err != nil {
		t.Fatalf("create stdout: %v", err)
	}
	errF, err := os.Create(filepath.Join(dir, "stderr"))
	if err != nil {
		t.Fatalf("create stderr: %v", err)
	}
	rc := runAccessWith([]string{"--json"}, nil, func(string) string { return "" }, strings.NewReader(""), outF, errF)
	_ = outF.Close()
	_ = errF.Close()
	outBytes, _ := os.ReadFile(filepath.Join(dir, "stdout"))
	errBytes, _ := os.ReadFile(filepath.Join(dir, "stderr"))

	if rc != ghbroker.ExitUnavailable {
		t.Fatalf("access --json no-broker exit = %d, want %d", rc, ghbroker.ExitUnavailable)
	}
	if len(errBytes) != 0 {
		t.Errorf("access --json wrote to stderr: %q", string(errBytes))
	}
	parsed, errs := decision.ParseAndValidate(outBytes)
	if len(errs) > 0 {
		t.Fatalf("access --json DecisionEnvelope invalid: %v\nraw:\n%s", errs, string(outBytes))
	}
	if parsed.Decision != "deny" || parsed.Layer != "precondition" || parsed.Actor != "human" {
		t.Errorf("unexpected envelope: %+v", parsed)
	}
}
