package hostcmdcheck

import (
	"path/filepath"
	"sort"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/hostrun"
	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
)

// Evaluate classifies line against snap and an optional pre-fetched broker prediction. It is pure:
// the same inputs always give the same CheckResult, and it does no I/O.
func Evaluate(l hostrun.Line, snap CheckSnapshot, pred *BrokerPrediction) CheckResult {
	argv, sudo := normalizeArgv(l.Argv)
	r := CheckResult{
		Argv: append([]string(nil), l.Argv...), HadSudo: sudo, InJail: snap.InJail,
		HostOS: snap.HostOS, HostDirSet: snap.HostDirSet, SnapshotState: snap.SnapshotState,
		Warnings: append([]string(nil), snap.Warnings...),
	}
	dir := l.Dir
	if dir == "" && snap.HostDirSet {
		dir = snap.HostDir
	}
	r.HostCommand = shquote.Join(argv)
	r.HostRunLine = hostrun.FormatLine(hostrun.Line{Dir: dir, Label: l.Label, Argv: l.Argv})
	r.WaitCommand = "yolo host-run wait"
	if l.Label != "" {
		r.WaitCommand = "yolo wait " + l.Label
	}
	if len(argv) == 0 {
		r.Kind = "unmatched"
		r.askHostRun()
		return r
	}
	if filepath.Base(argv[0]) == "yolo" {
		r.Kind = "yolo_verb"
		if r.classifyYolo(argv) {
			return r
		}
	}
	if hostrun.PrintsGHCredential(argv) {
		r.Kind = "gh_credential"
		r.HostRunLine = ""
		r.Decision, r.Layer, r.Actor = "deny", "policy", "agent"
		r.Why = "the host's `yolo host-run` refuses commands that print a GitHub credential; use the github broker instead"
		r.AgentNext = []Action{{Text: "yolo access --json github", Kind: "text"}}
		return r
	}
	if !snap.InJail {
		r.Kind = "host"
		r.Decision, r.Layer, r.Actor, r.Standing = "allow", "policy", "human", "not-applicable"
		r.Why = "this is a host terminal, so the command runs here"
		return r
	}
	matches := buildMatches(snap, argv, pred, &r.Warnings)
	r.Matches = matches
	if len(matches) == 0 {
		r.Kind = "unmatched"
		r.askHostRun()
		return r
	}
	r.Kind = "match"
	top := matches[0]
	if top.State == StateEnabledReady {
		r.Decision, r.Layer, r.Actor, r.Standing = "allow", "policy", "agent", "active"
		r.Why = "the in-jail tool " + top.Loophole + " answers this command"
		r.AgentNext = []Action{{Text: top.InJailCommand, Kind: "in_jail"}}
		return r
	}
	r.Decision, r.Layer, r.Actor, r.Standing = "ask", "precondition", "human", "missing"
	r.Why = "the in-jail tool " + top.Loophole + " answers this command but is not ready here"
	for _, c := range top.EnableCommands {
		r.HumanNext = append(r.HumanNext, Action{Text: c, Kind: "text"})
	}
	r.HumanNext = append(r.HumanNext, Action{Text: r.HostRunLine, Kind: "host_run"})
	r.AgentNext = append(r.AgentNext, Action{Text: r.WaitCommand, Kind: "text"})
	return r
}

// askHostRun is the unmatched or host-only result: a human pastes the one-off host-run line.
func (r *CheckResult) askHostRun() {
	r.Decision, r.Layer, r.Actor, r.Standing = "ask", "policy", "human", "not-applicable"
	r.Why = "no in-jail tool answers this command, so it runs on the host only when a human pastes the line"
	r.HumanNext = []Action{{Text: r.HostRunLine, Kind: "host_run"}}
	r.AgentNext = []Action{{Text: r.WaitCommand, Kind: "text"}}
}

// normalizeArgv strips leading sudo and `env KEY=VAL [--]` for matching (HCH-D3). The caller's
// verbatim argv is kept separately for the paste line.
func normalizeArgv(argv []string) ([]string, bool) {
	orig := argv
	sudo := false
	for {
		switch {
		case len(argv) > 0 && argv[0] == "sudo":
			sudo = true
			argv = argv[1:]
			continue
		case len(argv) > 0 && argv[0] == "env":
			i := 1
			for i < len(argv) && strings.Contains(argv[i], "=") && !strings.HasPrefix(argv[i], "-") {
				i++
			}
			if i < len(argv) && argv[i] == "--" {
				i++
			}
			if i >= len(argv) {
				return orig, sudo
			}
			argv = argv[i:]
			continue
		}
		break
	}
	if len(argv) == 0 {
		return orig, sudo
	}
	return argv, sudo
}

// yoloInJailVerbs are the core verbs that run directly in the jail (HCH-D4).
var yoloInJailVerbs = map[string]bool{
	"request": true, "access": true, "loopholes": true, "history": true,
	"wait": true, "docs": true, "paths": true,
}

// classifyYolo settles a `yolo …` argv (HCH-D4). It returns false when the verb needs no special
// treatment and the caller should continue with the loophole matcher.
func (r *CheckResult) classifyYolo(argv []string) bool {
	sub := ""
	if len(argv) > 1 {
		sub = argv[1]
	}
	third := ""
	if len(argv) > 2 {
		third = argv[2]
	}
	switch {
	case sub == "approve" || sub == "allow" || (sub == "config" && third == "apply"):
		r.HostRunLine = ""
		r.Decision, r.Layer, r.Actor, r.Standing = "deny", "policy", "human", ""
		r.Why = "approvals and ceiling edits are human actions run directly in a host terminal, never through `yolo host-run`"
		r.HumanNext = []Action{{Text: r.HostCommand, Kind: "host_cmd"}}
		return true
	case (sub == "auth" || sub == "mcp-auth") && third == "login":
		// Interactive logins work best in a host terminal: the bare command comes first, and the
		// one-off line stays available for a human who must run it under host-run anyway.
		r.Decision, r.Layer, r.Actor, r.Standing = "ask", "policy", "human", "not-applicable"
		r.Why = "interactive host logins work best directly in a host terminal rather than under `yolo host-run`'s piped output"
		r.HumanNext = []Action{{Text: r.HostCommand, Kind: "host_cmd"}, {Text: r.HostRunLine, Kind: "host_run"}}
		r.AgentNext = []Action{{Text: r.WaitCommand, Kind: "text"}}
		return true
	case yoloInJailVerbs[sub] || (sub == "pack" && (third == "ls" || third == "explain" || third == "footprint" || third == "upgrade")) ||
		(sub == "config" && (third == "check" || third == "drift" || third == "dump" || third == "why")) ||
		((sub == "config" && (third == "set" || third == "add" || third == "unset")) && !containsStr(argv, "--user")):
		r.Decision, r.Layer, r.Actor, r.Standing = "allow", "policy", "agent", "active"
		r.Why = "this yolo command runs directly in the jail"
		r.InJailCommand = r.HostCommand
		r.AgentNext = []Action{{Text: r.HostCommand, Kind: "in_jail"}}
		return true
	}
	return false
}

// buildMatches returns the catalog entries argv answers, ranked (HCH-D5, HCH-D6).
func buildMatches(snap CheckSnapshot, argv []string, pred *BrokerPrediction, warnings *[]string) []Match {
	var out []Match
	for _, e := range snap.Catalog {
		if !platformOK(e.Platforms, snap.HostOS) {
			continue
		}
		h, ok := matchingHint(e, argv)
		if !ok {
			continue
		}
		lp := e.Loophole
		grants := e.Grants
		if g, ok := snap.Grants[lp]; ok {
			grants = g
		}
		m := Match{
			Pack: e.Pack, Loophole: lp, ClientBin: e.ClientBin, Access: e.Access,
			NarrowedNote: h.NarrowedNote, GrantStanding: grants,
		}
		if h.Rewrite == RewriteAdvisory {
			m.Advisory = true
			if snap.Selected[lp] || snap.Live[lp] {
				m.State, m.Rank = StateEnabledAdvisory, 3
			} else {
				m.State, m.Rank = StateAvailableNotSelected, 4
			}
			out = append(out, m)
			continue
		}
		m.InJailCommand = inJailCommand(e, h, argv)
		switch {
		case !snap.Selected[lp] && !snap.AppleUnadmitted[lp]:
			m.State, m.Rank = StateAvailableNotSelected, 2
			m.EnableCommands = append([]string{"yolo pack add " + e.Pack}, grantCommands(e.Pack, grants)...)
		case brokerDecides(pred, lp, warnings):
			m.State, m.Rank = stateFromBroker(pred, lp), 0
			if m.State != StateEnabledReady {
				m.Rank = 1
				m.EnableCommands = grantCommands(e.Pack, grants)
			}
		case snap.AppleUnadmitted[lp] || snap.Inert[lp] || snap.NoGrant[lp]:
			m.State, m.Rank = StateEnabledNeedsGrant, 1
			m.EnableCommands = grantCommands(e.Pack, grants)
		case snap.Live[lp] && grantOK(grants):
			m.State, m.Rank = StateEnabledReady, 0
		default:
			m.State, m.Rank = StateEnabledNeedsGrant, 1
			m.EnableCommands = grantCommands(e.Pack, grants)
		}
		out = append(out, m)
	}
	sortMatches(out)
	return out
}

// brokerDecides reports whether the live broker prediction answers for lp. A timed-out probe
// does not answer: it is recorded as a warning and the static state stands.
func brokerDecides(pred *BrokerPrediction, lp string, warnings *[]string) bool {
	if pred == nil || pred.Loophole != lp {
		return false
	}
	if pred.Timeout || pred.Decision == "" {
		*warnings = append(*warnings, "the live "+lp+" broker did not answer in time; its state is from the static catalog")
		return false
	}
	return true
}

func stateFromBroker(pred *BrokerPrediction, lp string) string {
	if pred.Decision == "allow" {
		return StateEnabledReady
	}
	return StateEnabledNeedsGrant
}

// grantOK reports whether a loophole's grants let its command run: no grant table, or any kind
// granted.
func grantOK(grants map[string]string) bool {
	if len(grants) == 0 {
		return true
	}
	for _, s := range grants {
		if s == "granted" {
			return true
		}
	}
	return false
}

// grantCommands are the next steps a loophole's grant standings call for, sorted by kind.
func grantCommands(pack string, grants map[string]string) []string {
	kinds := make([]string, 0, len(grants))
	for k := range grants {
		kinds = append(kinds, k)
	}
	sort.Strings(kinds)
	var out []string
	for _, k := range kinds {
		switch grants[k] {
		case "requestable":
			out = append(out, "yolo request "+pack+" "+k)
		case "pending":
			out = append(out, "yolo config apply")
		case "not_allowed":
			out = append(out, "yolo allow "+pack+" on_request "+k)
		}
	}
	return out
}

// inJailCommand is the command the agent runs in the jail for an executable hint.
func inJailCommand(e CatalogEntry, h Hint, argv []string) string {
	switch h.Rewrite {
	case RewriteReplaceBin:
		if e.ClientBin != "" {
			return shquote.Join(append([]string{e.ClientBin}, argv[1:]...))
		}
	case RewriteTemplate:
		return h.Example
	}
	return shquote.Join(argv)
}
