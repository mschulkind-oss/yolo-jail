package decision

import (
	"encoding/json"
	"fmt"
	"strings"
)

// PolicyRule describes a single matched or effective authorization rule
// attached to policy explain, policy rules, or policy-layer refusals.
type PolicyRule struct {
	ID        string `json:"id"`
	Effect    string `json:"effect,omitempty"`
	Origin    string `json:"origin"`
	Owner     string `json:"owner,omitempty"`
	Rationale string `json:"rationale,omitempty"`
	Scope     string `json:"scope,omitempty"`
}

// PolicyTrace carries matched rule attribution inside DecisionEnvelope.Details["policy"].
type PolicyTrace struct {
	MatchedRules []PolicyRule `json:"matched_rules"`
}

// PolicyRulesView is the JSON projection for `<tool> policy rules --json`.
type PolicyRulesView struct {
	Principal string       `json:"principal"`
	Rules     []PolicyRule `json:"rules"`
}

// ValidatePolicyRule checks required fields on a PolicyRule.
func ValidatePolicyRule(r *PolicyRule) []string {
	var errs []string
	if strings.TrimSpace(r.ID) == "" {
		errs = append(errs, "policy rule id must be non-empty")
	}
	if strings.TrimSpace(r.Origin) == "" {
		errs = append(errs, "policy rule origin must be non-empty")
	}
	return errs
}

// SetPolicyTrace attaches structured policy rule attribution to e.Details["policy"].
func (e *DecisionEnvelope) SetPolicyTrace(trace PolicyTrace) {
	if e.Details == nil {
		e.Details = map[string]any{}
	}
	e.Details["policy"] = trace
}

// PolicyTrace extracts PolicyTrace from e.Details["policy"] if present.
func (e *DecisionEnvelope) PolicyTrace() (*PolicyTrace, bool) {
	if e.Details == nil {
		return nil, false
	}
	raw, ok := e.Details["policy"]
	if !ok || raw == nil {
		return nil, false
	}
	switch v := raw.(type) {
	case PolicyTrace:
		cp := v
		return &cp, true
	case *PolicyTrace:
		if v == nil {
			return nil, false
		}
		cp := *v
		return &cp, true
	default:
		b, err := json.Marshal(raw)
		if err != nil {
			return nil, false
		}
		var trace PolicyTrace
		if err := json.Unmarshal(b, &trace); err != nil {
			return nil, false
		}
		return &trace, true
	}
}

func formatPolicyRuleLine(r PolicyRule) string {
	var meta []string
	meta = append(meta, "origin="+r.Origin)
	if r.Owner != "" {
		meta = append(meta, "owner="+r.Owner)
	}
	if r.Effect != "" {
		meta = append(meta, "effect="+r.Effect)
	}
	return fmt.Sprintf("%s (%s)", r.ID, strings.Join(meta, ", "))
}
