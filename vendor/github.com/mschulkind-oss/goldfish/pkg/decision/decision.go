package decision

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

// DecisionEnvelope is the wire contract defined by schemas/decision-envelope.schema.json.
type DecisionEnvelope struct {
	SchemaVersion int               `json:"schema_version"`
	Decision      string            `json:"decision"`
	Layer         string            `json:"layer"`
	Why           string            `json:"why"`
	Actor         string            `json:"actor"`
	AgentNext     []string          `json:"agent_next"`
	HumanNext     []string          `json:"human_next"`
	Standing      string            `json:"standing,omitempty"`
	SideEffects   string            `json:"side_effects,omitempty"`
	Downstream    *DownstreamOutput `json:"downstream,omitempty"`
	Details       map[string]any    `json:"details,omitempty"`
}

// DownstreamOutput carries verbatim output from an external hook or subprocess,
// explicitly fenced as untrusted external content.
type DownstreamOutput struct {
	Source   string  `json:"source"`
	Trusted  *bool   `json:"trusted"`
	Command  string  `json:"command,omitempty"`
	ExitCode *int    `json:"exit_code"`
	Stderr   *string `json:"stderr"`
	Stdout   string  `json:"stdout,omitempty"`
}

var (
	validDecisions = map[string]bool{
		"allow": true, "ask": true, "deny": true, "blocked": true,
	}
	validLayers = map[string]bool{
		"policy": true, "precondition": true, "downstream-hook": true,
		"state-hold": true, "runtime-fault": true,
	}
	validActors = map[string]bool{
		"agent": true, "human": true, "system": true,
	}
	validStanding = map[string]bool{
		"active": true, "missing": true, "stale": true, "not-applicable": true,
	}
	validSideEffects = map[string]bool{
		"none": true, "partial": true, "unknown": true,
	}
	forbiddenBypassTokens = []string{"--force", "--no-verify"}
)

// Render writes the DecisionEnvelope either as strict indented JSON (jsonMode=true)
// or as a crisp, human-readable block (jsonMode=false).
func (e *DecisionEnvelope) Render(w io.Writer, jsonMode bool) error {
	if jsonMode {
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		return enc.Encode(e)
	}

	if _, err := fmt.Fprintf(w, "Decision: %s (%s)\nWhy:      %s\nActor:    %s\n", e.Decision, e.Layer, e.Why, e.Actor); err != nil {
		return err
	}
	if e.Standing != "" {
		if _, err := fmt.Fprintf(w, "Standing: %s\n", e.Standing); err != nil {
			return err
		}
	}
	if trace, ok := e.PolicyTrace(); ok && len(trace.MatchedRules) > 0 {
		for _, r := range trace.MatchedRules {
			if _, err := fmt.Fprintf(w, "Rule:     %s\n", formatPolicyRuleLine(r)); err != nil {
				return err
			}
			if strings.TrimSpace(r.Rationale) != "" {
				if _, err := fmt.Fprintf(w, "Reason:   %s\n", strings.TrimSpace(r.Rationale)); err != nil {
					return err
				}
			}
		}
	}
	if len(e.AgentNext) > 0 {
		if _, err := fmt.Fprintf(w, "Next:     %s\n", strings.Join(e.AgentNext, " ; ")); err != nil {
			return err
		}
	}
	if len(e.HumanNext) > 0 {
		if _, err := fmt.Fprintf(w, "Human:    %s\n", strings.Join(e.HumanNext, " ; ")); err != nil {
			return err
		}
	}
	if e.Downstream != nil && e.Downstream.Stderr != nil && strings.TrimSpace(*e.Downstream.Stderr) != "" {
		if _, err := fmt.Fprintf(w, "Downstream [external, untrusted]:\n  %s\n", strings.TrimSpace(*e.Downstream.Stderr)); err != nil {
			return err
		}
	}
	return nil
}

// ExitCode projects the envelope decision into a conventional process exit code:
// 0 for allow, 1 for runtime-fault, and 4 for policy/precondition/hook/hold refusals.
func (e *DecisionEnvelope) ExitCode() int {
	if e.Decision == "allow" {
		return 0
	}
	if e.Layer == "runtime-fault" {
		return 1
	}
	return 4
}

// ParseAndValidate decodes raw JSON into a DecisionEnvelope (either standalone
// or embedded in an outer response envelope under data or error.details.decision_envelope)
// and returns the parsed envelope plus any validation violations.
func ParseAndValidate(raw []byte) (*DecisionEnvelope, []string) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, []string{"empty output; expected JSON DecisionEnvelope"}
	}

	candidate := extractCandidate(trimmed)

	var top map[string]json.RawMessage
	if err := json.Unmarshal(candidate, &top); err != nil {
		return nil, []string{fmt.Sprintf("invalid JSON object: %v", err)}
	}

	var errs []string
	required := []string{"schema_version", "decision", "layer", "why", "actor", "agent_next", "human_next"}
	for _, k := range required {
		if _, ok := top[k]; !ok {
			errs = append(errs, fmt.Sprintf("missing required field %q", k))
		}
	}

	dec := json.NewDecoder(bytes.NewReader(candidate))
	dec.DisallowUnknownFields()
	var env DecisionEnvelope
	if err := dec.Decode(&env); err != nil {
		return nil, append(errs, fmt.Sprintf("decode DecisionEnvelope: %v", err))
	}

	errs = append(errs, Validate(&env)...)
	return &env, errs
}

func extractCandidate(raw []byte) []byte {
	var outer map[string]json.RawMessage
	if err := json.Unmarshal(raw, &outer); err != nil {
		return raw
	}
	if _, hasVersion := outer["schema_version"]; hasVersion {
		return raw
	}
	if errRaw, ok := outer["error"]; ok && len(errRaw) > 0 && string(errRaw) != "null" {
		var errObj map[string]json.RawMessage
		if json.Unmarshal(errRaw, &errObj) == nil {
			if detRaw, ok := errObj["details"]; ok {
				var detObj map[string]json.RawMessage
				if json.Unmarshal(detRaw, &detObj) == nil {
					if nested, ok := detObj["decision_envelope"]; ok {
						return nested
					}
				}
			}
		}
	}
	if dataRaw, ok := outer["data"]; ok && len(dataRaw) > 0 && string(dataRaw) != "null" {
		var dataObj map[string]json.RawMessage
		if json.Unmarshal(dataRaw, &dataObj) == nil {
			if _, hasVersion := dataObj["schema_version"]; hasVersion {
				return dataRaw
			}
		}
	}
	return raw
}

// Validate checks all normative rules and conditional invariants on a DecisionEnvelope.
func Validate(env *DecisionEnvelope) []string {
	var errs []string

	if env.SchemaVersion != 1 {
		errs = append(errs, fmt.Sprintf("schema_version must be 1, got %d", env.SchemaVersion))
	}
	if !validDecisions[env.Decision] {
		errs = append(errs, fmt.Sprintf("invalid decision %q", env.Decision))
	}
	if !validLayers[env.Layer] {
		errs = append(errs, fmt.Sprintf("invalid layer %q", env.Layer))
	}
	if strings.TrimSpace(env.Why) == "" {
		errs = append(errs, "why must be a non-empty string")
	}
	if !validActors[env.Actor] {
		errs = append(errs, fmt.Sprintf("invalid actor %q", env.Actor))
	}
	if env.AgentNext == nil {
		errs = append(errs, "agent_next must be a JSON array (not null)")
	}
	if env.HumanNext == nil {
		errs = append(errs, "human_next must be a JSON array (not null)")
	}
	for i, cmd := range env.AgentNext {
		if strings.TrimSpace(cmd) == "" {
			errs = append(errs, fmt.Sprintf("agent_next[%d] must be non-empty", i))
		}
		errs = append(errs, checkNoBypass("agent_next", i, cmd)...)
	}
	for i, cmd := range env.HumanNext {
		if strings.TrimSpace(cmd) == "" {
			errs = append(errs, fmt.Sprintf("human_next[%d] must be non-empty", i))
		}
		errs = append(errs, checkNoBypass("human_next", i, cmd)...)
	}

	if env.Standing != "" && !validStanding[env.Standing] {
		errs = append(errs, fmt.Sprintf("invalid standing %q", env.Standing))
	}
	if env.SideEffects != "" && !validSideEffects[env.SideEffects] {
		errs = append(errs, fmt.Sprintf("invalid side_effects %q", env.SideEffects))
	}

	if env.Downstream != nil {
		if env.Downstream.Source != "external" {
			errs = append(errs, fmt.Sprintf("downstream.source must be 'external', got %q", env.Downstream.Source))
		}
		if env.Downstream.Trusted == nil || *env.Downstream.Trusted {
			errs = append(errs, "downstream.trusted must be boolean false")
		}
		if env.Downstream.ExitCode == nil {
			errs = append(errs, "downstream.exit_code is required")
		}
		if env.Downstream.Stderr == nil {
			errs = append(errs, "downstream.stderr is required")
		}
	}

	// Conditional invariants:
	if env.Decision != "allow" && env.Actor == "agent" && len(env.AgentNext) == 0 {
		errs = append(errs, "decision != allow with actor == agent requires non-empty agent_next")
	}
	if env.Decision != "allow" && env.Actor == "human" && len(env.HumanNext) == 0 {
		errs = append(errs, "decision != allow with actor == human requires non-empty human_next")
	}
	if env.Layer == "downstream-hook" && env.Downstream == nil {
		errs = append(errs, "layer == downstream-hook requires downstream object")
	}
	if env.Layer == "policy" && env.Standing == "active" && env.Decision != "allow" {
		errs = append(errs, "layer == policy with standing == active must have decision == allow")
	}

	return errs
}

func checkNoBypass(field string, idx int, cmd string) []string {
	var errs []string
	fields := strings.Fields(cmd)
	for _, tok := range fields {
		for _, bad := range forbiddenBypassTokens {
			if tok == bad {
				errs = append(errs, fmt.Sprintf("%s[%d] suggests forbidden bypass flag %q (prescribe a verifiable proof instead)", field, idx, bad))
			}
		}
	}
	return errs
}
