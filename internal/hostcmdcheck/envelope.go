package hostcmdcheck

import (
	"strings"

	"github.com/mschulkind-oss/goldfish/pkg/decision"
)

// CheckSchema is the details.schema every projected envelope carries (HCH-D7).
const CheckSchema = "yolo.host-command-check/1"

// bypassTokens are the flags an envelope's `*_next` strings must never carry (HCH-D7): a bypass is
// named in details, never offered as a next step. They match as whole whitespace-delimited tokens,
// as decision.Validate does, so `--force-with-lease` is not a bypass.
var bypassTokens = []string{"--force", "--no-verify"}

// ProjectEnvelope turns a CheckResult into the stable DecisionEnvelope (schema_version 1). It is
// pure. Caller-derived next-steps that carry a bypass token are replaced by a pointer to the verbatim
// command in details, and each replacement adds a details.warnings note.
func ProjectEnvelope(r CheckResult) *decision.DecisionEnvelope {
	warnings := append([]string{}, r.Warnings...)
	agent := make([]string, 0, len(r.AgentNext))
	for _, a := range r.AgentNext {
		s, w := safeNext(a)
		agent = append(agent, s)
		if w != "" {
			warnings = append(warnings, w)
		}
	}
	human := make([]string, 0, len(r.HumanNext))
	for _, a := range r.HumanNext {
		s, w := safeNext(a)
		human = append(human, s)
		if w != "" {
			warnings = append(warnings, w)
		}
	}
	details := map[string]any{
		"schema":        CheckSchema,
		"argv":          append([]string{}, r.Argv...),
		"kind":          r.Kind,
		"had_sudo":      r.HadSudo,
		"host_os":       r.HostOS,
		"in_jail":       r.InJail,
		"host_dir_set":  r.HostDirSet,
		"snapshot":      r.SnapshotState,
		"host_command":  r.HostCommand,
		"host_run_line": r.HostRunLine,
		"matches":       matchDetails(r.Matches),
		"warnings":      warnings,
	}
	if r.InJailCommand != "" {
		details["in_jail_command"] = r.InJailCommand
	}
	env := &decision.DecisionEnvelope{
		SchemaVersion: 1,
		Decision:      r.Decision,
		Layer:         r.Layer,
		Why:           r.Why,
		Actor:         r.Actor,
		AgentNext:     agent,
		HumanNext:     human,
		Standing:      r.Standing,
		SideEffects:   "none",
		Details:       details,
	}
	return env
}

// safeNext returns the next-step text, or a bypass-free pointer when the text carries a bypass
// token. The second result is the warning to add, empty when nothing was replaced.
func safeNext(a Action) (string, string) {
	fields := strings.Fields(a.Text)
	for _, t := range bypassTokens {
		if containsStr(fields, t) {
			return "copy the verbatim command from details.host_run_line (it carries a bypass flag, which is never offered as a next step)",
				"a next step carried the bypass flag " + t + "; replaced by a pointer to details.host_run_line"
		}
	}
	return a.Text, ""
}

func matchDetails(ms []Match) []map[string]any {
	out := make([]map[string]any, 0, len(ms))
	for _, m := range ms {
		out = append(out, map[string]any{
			"pack": m.Pack, "loophole": m.Loophole, "state": m.State, "advisory": m.Advisory,
		})
	}
	return out
}
