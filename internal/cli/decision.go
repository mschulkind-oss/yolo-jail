package cli

import (
	"fmt"
	"io"
	"strings"

	"github.com/mschulkind-oss/goldfish/pkg/decision"
)

// newDecisionEnvelope builds a schema-v1 DecisionEnvelope with non-nil
// agent_next and human_next slices so JSON serialization never emits null.
func newDecisionEnvelope(decisionKind, layer, why, actor string, agentNext, humanNext []string) *decision.DecisionEnvelope {
	if agentNext == nil {
		agentNext = []string{}
	}
	if humanNext == nil {
		humanNext = []string{}
	}
	return &decision.DecisionEnvelope{
		SchemaVersion: 1,
		Decision:      decisionKind,
		Layer:         layer,
		Why:           why,
		Actor:         actor,
		AgentNext:     agentNext,
		HumanNext:     humanNext,
	}
}

// newFencedDownstream wraps external subprocess/hook output with trusted=false
// so downstream prose cannot masquerade as trusted yolo policy output.
func newFencedDownstream(command string, exitCode int, stderrText, stdoutText string) *decision.DownstreamOutput {
	trusted := false
	code := exitCode
	errStr := stderrText
	return &decision.DownstreamOutput{
		Source:   "external",
		Trusted:  &trusted,
		Command:  command,
		ExitCode: &code,
		Stderr:   &errStr,
		Stdout:   stdoutText,
	}
}

// emitDecision projects env onto stdout (when jsonMode is true) or stderr
// (when jsonMode is false, as Happy Path Principle prose) and returns
// env.ExitCode() (0 allow, 1 runtime-fault, 4 policy/precondition/hook/hold).
func emitDecision(env *decision.DecisionEnvelope, stdout, stderr io.Writer, jsonMode bool) int {
	return emitDecisionWithExit(env, env.ExitCode(), stdout, stderr, jsonMode)
}

// emitDecisionWithExit projects env using single-source rendering while
// preserving a documented protocol exit code (e.g., 64/69/75/77 for brokers).
func emitDecisionWithExit(env *decision.DecisionEnvelope, exitCode int, stdout, stderr io.Writer, jsonMode bool) int {
	if env.SchemaVersion == 0 {
		env.SchemaVersion = 1
	}
	if env.AgentNext == nil {
		env.AgentNext = []string{}
	}
	if env.HumanNext == nil {
		env.HumanNext = []string{}
	}
	if jsonMode {
		_ = env.Render(stdout, true)
		return exitCode
	}
	renderDecisionProse(env, stderr)
	return exitCode
}

func renderDecisionProse(env *decision.DecisionEnvelope, w io.Writer) {
	prefix := "yolo"
	if len(env.Details) > 0 {
		if cmd, ok := env.Details["command"].(string); ok && cmd != "" {
			prefix = cmd
		}
	}
	var parts []string
	parts = append(parts, fmt.Sprintf("%s: %s", prefix, env.Why))
	for _, cmd := range env.AgentNext {
		parts = append(parts, fmt.Sprintf("run `%s`", cmd))
	}
	for _, cmd := range env.HumanNext {
		parts = append(parts, fmt.Sprintf("run `%s` on the host", cmd))
	}
	fmt.Fprintln(w, strings.Join(parts, "; "))
	if env.Downstream != nil && env.Downstream.Stderr != nil && strings.TrimSpace(*env.Downstream.Stderr) != "" {
		fmt.Fprintf(w, "--- external output (%s, untrusted, exit %d) ---\n%s\n--- end external output ---\n",
			env.Downstream.Command, *env.Downstream.ExitCode, strings.TrimSpace(*env.Downstream.Stderr))
	}
}
