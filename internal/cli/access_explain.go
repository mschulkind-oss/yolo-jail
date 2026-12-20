package cli

import (
	"bytes"
	"encoding/json"
	"strings"
)

// withPredictionExplanation adds plain-language decision, why, agent_next and
// human_next fields to a broker prediction, so a JSON reader need not decode verdicts
// and rules. The broker's own fields are kept as they were; any body that is not a
// prediction is returned unchanged.
func withPredictionExplanation(body []byte) []byte {
	var fields map[string]json.RawMessage
	if json.Unmarshal(body, &fields) != nil {
		return body
	}
	var schema, verdict, rule string
	_ = json.Unmarshal(fields["schema"], &schema)
	_ = json.Unmarshal(fields["verdict"], &verdict)
	_ = json.Unmarshal(fields["rule"], &rule)
	var authorityErr string
	_ = json.Unmarshal(fields["authority_error"], &authorityErr)
	if schema != "yolo.access.prediction/1" || verdict == "" {
		return body
	}
	var next []struct{ Who, Run, Detail string }
	_ = json.Unmarshal(fields["next"], &next)
	pick := func(who string) string {
		var steps []string
		for _, n := range next {
			if n.Who != who {
				continue
			}
			if n.Run != "" {
				steps = append(steps, n.Run)
			} else if n.Detail != "" {
				steps = append(steps, n.Detail)
			}
		}
		return strings.Join(steps, "; ")
	}
	why := "the broker decided " + verdict
	if rule != "" {
		why += " by rule " + rule
	}
	if authorityErr != "" {
		why += "; standing authority is withheld because yolo could not read allow.git in your user config, so run yolo check on the host"
	}
	explained := map[string]any{
		"decision":   verdict,
		"why":        why,
		"agent_next": pick("agent"),
		"human_next": pick("human"),
	}
	for key, value := range explained {
		if _, taken := fields[key]; taken {
			continue
		}
		raw, _ := json.Marshal(value)
		fields[key] = raw
	}
	out, err := json.Marshal(fields)
	if err != nil {
		return body
	}
	return append(bytes.TrimRight(out, "\n"), '\n')
}
