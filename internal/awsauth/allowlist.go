package awsauth

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// MaxSessionPolicyBytes is AWS STS's plaintext limit on the inline `--policy` parameter of
// `AssumeRole` (docs/design/model-allowlist.md §4.4, MA-D8).
const MaxSessionPolicyBytes = 2048

const (
	// ModelAllowlistStatementSID is the Sid of the deny statement narrowing Bedrock models (MA-D6).
	ModelAllowlistStatementSID = "YoloModelAllowlist"
	// MantleDenyStatementSID is the Sid of the deny statement blocking bedrock-mantle:* (MA-D6).
	MantleDenyStatementSID = "YoloDenyBedrockMantle"
	// BedrockProjectDefaultARN is authorized by bedrock-runtime's OpenAI-compatible and Messages
	// routes beside the model ARN (docs/design/model-allowlist.md §4.2, §4.3).
	BedrockProjectDefaultARN = "arn:aws:bedrock:*:*:project/default"
)

// AllowlistResult is the composed STS session policy and its resolution notes.
type AllowlistResult struct {
	// Policy is the minified JSON policy ready for `aws sts assume-role --policy`.
	Policy string
	// UnlistedIDs are model IDs from the enforced set not found in the region's ModelList.
	// They were admitted literally as both inference-profile and foundation-model ARNs (§4.3).
	UnlistedIDs []string
	// ApplicationProfileARNs are application inference profile ARNs from the enforced set,
	// admitted literally without backing-model resolution (§10 Non-goals).
	ApplicationProfileARNs []string
}

type iamStatement struct {
	Sid         string `json:"Sid,omitempty"`
	Effect      string `json:"Effect"`
	Action      string `json:"Action"`
	Resource    any    `json:"Resource,omitempty"`
	NotResource any    `json:"NotResource,omitempty"`
}

// ComposeModelAllowlistPolicy turns an enforced set of wire model IDs, the region's ModelList,
// and an optional user session policy JSON into a minified STS session policy (MA-D1, MA-D5..D8).
//
// An empty ids slice is a valid EMPTY enforced set (MA-D7): it denies every Bedrock model.
// A policy exceeding MaxSessionPolicyBytes returns a *MintError naming the count, the limit,
// and both fixes (MA-D8).
func ComposeModelAllowlistPolicy(ids []string, list ModelList, userPolicy string) (AllowlistResult, error) {
	cleaned := dedupeSorted(ids)
	byID := make(map[string]BedrockModel, len(list.Models))
	for _, m := range list.Models {
		if m.ID != "" {
			byID[m.ID] = m
		}
	}

	var result AllowlistResult
	var denyStmt iamStatement
	if len(cleaned) == 0 {
		// MA-D7: an empty enforced set denies every model.
		denyStmt = iamStatement{
			Sid:      ModelAllowlistStatementSID,
			Effect:   "Deny",
			Action:   "bedrock:*",
			Resource: "*",
		}
	} else {
		seenARN := map[string]bool{}
		var notResources []string
		addARN := func(arn string) {
			if arn != "" && !seenARN[arn] {
				seenARN[arn] = true
				notResources = append(notResources, arn)
			}
		}
		for _, id := range cleaned {
			if isApplicationInferenceProfileARN(id) {
				result.ApplicationProfileARNs = append(result.ApplicationProfileARNs, id)
				addARN(id)
				continue
			}
			m, ok := byID[id]
			if !ok {
				result.UnlistedIDs = append(result.UnlistedIDs, id)
				addARN("arn:aws:bedrock:*:*:inference-profile/" + id)
				addARN("arn:aws:bedrock:*::foundation-model/" + id)
				if strings.HasPrefix(id, "global.") {
					addARN("arn:aws:bedrock:::foundation-model/" + id)
				}
				continue
			}
			if m.Kind == ModelKindInferenceProfile {
				addARN("arn:aws:bedrock:*:*:inference-profile/" + id)
				for _, backing := range m.BackingModels {
					addARN("arn:aws:bedrock:*::foundation-model/" + backing)
					if strings.HasPrefix(id, "global.") {
						addARN("arn:aws:bedrock:::foundation-model/" + backing)
					}
				}
			} else {
				addARN("arn:aws:bedrock:*::foundation-model/" + id)
			}
		}
		addARN(BedrockProjectDefaultARN)
		denyStmt = iamStatement{
			Sid:         ModelAllowlistStatementSID,
			Effect:      "Deny",
			Action:      "bedrock:*",
			NotResource: notResources,
		}
	}

	mantleStmt := iamStatement{
		Sid:      MantleDenyStatementSID,
		Effect:   "Deny",
		Action:   "bedrock-mantle:*",
		Resource: "*",
	}

	policyJSON, err := assembleSessionPolicy(userPolicy, denyStmt, mantleStmt)
	if err != nil {
		return AllowlistResult{}, err
	}
	if len(policyJSON) > MaxSessionPolicyBytes {
		return AllowlistResult{}, &MintError{
			Kind: FailureRejected,
			Code: "PolicyTooLarge",
			Message: fmt.Sprintf("the Bedrock model allowlist has %d models, producing a %d-character "+
				"STS session policy that exceeds AWS's %d-character limit — shorten the model list, "+
				"or put the model restriction in the IAM role's own policy and turn `enforce_models` "+
				"off for the variant (`yolo config set providers.<provider>.variants.<variant>.enforce_models false`)",
				len(cleaned), len(policyJSON), MaxSessionPolicyBytes),
		}
	}
	result.Policy = policyJSON
	return result, nil
}

func isApplicationInferenceProfileARN(id string) bool {
	return strings.HasPrefix(id, "arn:") && strings.Contains(id, ":application-inference-profile/")
}

func assembleSessionPolicy(userPolicy string, appended ...iamStatement) (string, error) {
	if strings.TrimSpace(userPolicy) == "" {
		stmts := make([]any, 0, 1+len(appended))
		stmts = append(stmts, iamStatement{Effect: "Allow", Action: "*", Resource: "*"})
		for _, s := range appended {
			stmts = append(stmts, s)
		}
		doc := struct {
			Version   string `json:"Version"`
			Statement []any  `json:"Statement"`
		}{
			Version:   "2012-10-17",
			Statement: stmts,
		}
		return marshalCompact(doc)
	}

	var raw map[string]json.RawMessage
	if err := json.Unmarshal([]byte(userPolicy), &raw); err != nil {
		return "", &MintError{
			Kind:    FailureRejected,
			Code:    "InvalidSessionPolicy",
			Message: "the configured AWS session policy is not a valid JSON object: " + err.Error(),
		}
	}
	if _, hasVersion := raw["Version"]; !hasVersion {
		raw["Version"] = json.RawMessage(`"2012-10-17"`)
	}

	var stmts []json.RawMessage
	if existing, ok := raw["Statement"]; ok && len(bytes.TrimSpace(existing)) > 0 {
		trimmed := bytes.TrimSpace(existing)
		switch trimmed[0] {
		case '[':
			if err := json.Unmarshal(trimmed, &stmts); err != nil {
				return "", &MintError{
					Kind:    FailureRejected,
					Code:    "InvalidSessionPolicy",
					Message: "the configured AWS session policy Statement array could not be parsed: " + err.Error(),
				}
			}
		case '{':
			stmts = append(stmts, trimmed)
		default:
			return "", &MintError{
				Kind:    FailureRejected,
				Code:    "InvalidSessionPolicy",
				Message: "the configured AWS session policy Statement must be a JSON object or array",
			}
		}
	}
	for _, s := range appended {
		b, err := marshalCompact(s)
		if err != nil {
			return "", err
		}
		stmts = append(stmts, json.RawMessage(b))
	}
	stmtsJSON, err := marshalCompact(stmts)
	if err != nil {
		return "", err
	}
	raw["Statement"] = json.RawMessage(stmtsJSON)
	return marshalCompact(raw)
}

func marshalCompact(v any) (string, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return "", &MintError{
			Kind:    FailureUnavailable,
			Code:    "PolicyEncodeFailed",
			Message: "could not encode STS session policy: " + err.Error(),
		}
	}
	return strings.TrimSuffix(buf.String(), "\n"), nil
}

func dedupeSorted(in []string) []string {
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}
