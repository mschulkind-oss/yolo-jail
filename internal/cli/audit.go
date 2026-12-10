package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/brokeraudit"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
	"github.com/mschulkind-oss/yolo-jail/internal/termsafe"
)

// audit.go is `yolo audit` (docs/design/boundary-broker.md §8, BB-D15): the host's view of
// every brokered call every broker on this machine made, read from the one audit log they
// append to. Host-only: the log is mounted into no jail, and an in-jail read would find an
// empty one and say nothing ran.

const auditUsage = `Usage: yolo audit [flags]

On the host: list broker audit events — every command a jail sent a broker such as
the github-broker, whether it ran, was refused, was out of the workspace's
repository scope, or needed an approval, plus events from services such as mcp-auth. One
line per event, oldest first, from
~/.local/share/yolo-jail/broker/audit.jsonl and its rotated archives.

Refuses inside a jail: the log is on the host, and yolo mounts it into no jail.

Flags:
  --since <when>      Only events at or after <when>: a duration back from now
                      (30m, 2h, 7d) or an RFC 3339 time.
  --event <name>      Only events of this kind, such as call, evaluate,
                      grant-ended, working-set-joined, working-set-ended, or
                      prediction-diverged.
  --service <source>  Only calls/events to this broker source, such as github or mcp-auth.
  --jail <id>         Only calls from this jail id.
  --workspace <path>  Only calls from this workspace.
  --set <name>        Only calls the broker assigned this set: read-only,
                      read-write, refused or out-of-scope.
  --grant <id>        Only calls/events for this grant or working-set id.
  --json              Print each matching line as stored, one JSON object per line.
  --help, -h          Show this help.

Examples:
  yolo audit                          # everything the log holds
  yolo audit --since 1h --set refused # the last hour's commands the broker never runs
  yolo audit --set out-of-scope       # commands that reached outside the workspace's repositories
  yolo audit --event evaluate         # predictions made by yolo access
  yolo audit --event prediction-diverged # equal-input prediction/act mismatches
  yolo audit --service mcp-auth       # MCP sign-in events`

func runAudit(args []string) int {
	if answerHelp("audit", args, os.Stdout) {
		return 0
	}
	// A registry handler receives the verb itself first (dispatch.go).
	return auditMain(args[1:], config.InJail(), paths.BrokerAuditLog(), time.Now(), os.Stdout, os.Stderr)
}

type auditFilter struct {
	since                                time.Time
	event, service, jail, workspace, set string
	grant                                string
	json                                 bool
}

func auditMain(args []string, inJail bool, logPath string, now time.Time, stdout, stderr io.Writer) int {
	if inJail {
		fmt.Fprintln(stderr, "yolo audit is host-only: the brokers' audit log is on the host and is mounted "+
			"into no jail. Run `yolo audit` in a terminal on the host.")
		return 2
	}
	var f auditFilter
	for i := 0; i < len(args); i++ {
		a := args[i]
		name, val, hasEq := strings.Cut(a, "=")
		value := func() (string, bool) {
			if hasEq {
				return val, true
			}
			if i+1 >= len(args) {
				fmt.Fprintf(stderr, "yolo audit: %s needs a value\n", name)
				return "", false
			}
			i++
			return args[i], true
		}
		switch name {
		case "--since":
			v, ok := value()
			if !ok {
				return 2
			}
			t, err := parseSince(v, now)
			if err != nil {
				fmt.Fprintf(stderr, "yolo audit: --since %q: %v\n", v, err)
				return 2
			}
			f.since = t
		case "--event", "--service", "--jail", "--workspace", "--set", "--grant":
			v, ok := value()
			if !ok {
				return 2
			}
			switch name {
			case "--event":
				f.event = v
			case "--service":
				f.service = v
			case "--jail":
				f.jail = v
			case "--workspace":
				f.workspace = v
			case "--set":
				f.set = v
			case "--grant":
				f.grant = v
			}
		case "--json":
			f.json = true
		default:
			fmt.Fprintf(stderr, "yolo audit: unknown argument %q (see `yolo audit --help`)\n", a)
			return 2
		}
	}

	events, skipped, err := brokeraudit.Read(logPath)
	if err != nil {
		fmt.Fprintf(stderr, "yolo audit: reading %s: %v\n", logPath, err)
		return 1
	}
	var shown int
	for _, e := range events {
		if !f.match(e) {
			continue
		}
		shown++
		if f.json {
			line, _ := json.Marshal(e)
			fmt.Fprintln(stdout, string(line))
			continue
		}
		fmt.Fprintln(stdout, auditLine(e))
	}
	if !f.json {
		switch {
		case len(events) == 0:
			fmt.Fprintf(stdout, "No broker audit events recorded (%s).\n", logPath)
		case shown == 0:
			fmt.Fprintf(stdout, "No broker audit events match (%d recorded).\n", len(events))
		}
	}
	if skipped > 0 {
		fmt.Fprintf(stderr, "yolo audit: skipped %d line(s) that do not decode\n", skipped)
	}
	return 0
}

func (f auditFilter) match(e brokeraudit.Event) bool {
	if !f.since.IsZero() {
		t, err := time.Parse(time.RFC3339, e.Time)
		if err != nil || t.Before(f.since) {
			return false
		}
	}
	return (f.event == "" || e.Event == f.event) &&
		(f.service == "" || e.Service == f.service) &&
		(f.jail == "" || e.Jail == f.jail) &&
		(f.workspace == "" || e.Workspace == f.workspace) &&
		(f.set == "" || e.Set == f.set) &&
		(f.grant == "" || e.Grant == f.grant)
}

// auditLine is one event for a reader: a command when argv is present, or the server and
// generation for a broker event that has no argv.
//
// THE ARGV IS THE JAIL'S WORDS, printed on the host's terminal, so it is quoted for DISPLAY
// (shquote.JoinDisplay): a word carrying an ESC or a carriage return would otherwise clear
// the screen, rewrite the lines above it, or retitle the window, and the audit would show
// something other than what ran. `--json` needs nothing: json.Marshal escapes them.
func auditLine(e brokeraudit.Event) string {
	exit := "-"
	if e.Exit != nil {
		exit = strconv.Itoa(*e.Exit)
	}
	var line string
	isLifecycle := e.Event == "grant-ended" || e.Event == "working-set-joined" || e.Event == "working-set-ended"
	if e.Server != "" && len(e.Argv) == 0 {
		detail := fmt.Sprintf("%s %s %s", termsafe.Visible(e.Service), termsafe.Visible(e.Event), termsafe.Visible(e.Server))
		if e.Generation != 0 {
			detail += fmt.Sprintf(" (generation %d)", e.Generation)
		}
		if e.Outcome != "" {
			detail += " " + termsafe.Visible(e.Outcome)
		}
		line = fmt.Sprintf("%s  %-12s  %-12s  %4s  %s", termsafe.Visible(e.Time),
			termsafe.Visible(e.Jail), termsafe.Visible(e.Set), exit, detail)
	} else if isLifecycle || len(e.Argv) == 0 {
		jail := e.Jail
		if jail == "" {
			jail = "-"
		}
		set := e.Set
		if set == "" {
			set = "-"
		}
		detail := fmt.Sprintf("%s %s", termsafe.Visible(e.Service), termsafe.Visible(e.Event))
		if e.Grant != "" {
			detail += " " + termsafe.Visible(e.Grant)
		}
		if e.Kind != "" {
			detail += " " + termsafe.Visible(e.Kind)
		}
		if e.Resource != "" {
			detail += " " + termsafe.Visible(e.Resource)
		}
		if e.Repo != "" {
			detail += " in " + termsafe.Visible(e.Repo)
		}
		if e.Reason != "" {
			detail += fmt.Sprintf(" (%s)", termsafe.Visible(e.Reason))
		} else if e.Outcome != "" {
			detail += " " + termsafe.Visible(e.Outcome)
		}
		line = fmt.Sprintf("%s  %-12s  %-12s  %4s  %s", termsafe.Visible(e.Time),
			termsafe.Visible(jail), termsafe.Visible(set), exit, detail)
	} else {
		line = fmt.Sprintf("%s  %-12s  %-12s  %-11s  %4s  %s: %s", termsafe.Visible(e.Time),
			termsafe.Visible(e.Jail), termsafe.Visible(e.Set), termsafe.Visible(e.Outcome), exit,
			termsafe.Visible(e.Service), shquote.JoinDisplay(e.Argv))
		if e.Remote != "" {
			line += "  remote=" + termsafe.Visible(e.Remote)
		} else if e.Repo != "" {
			line += "  in " + termsafe.Visible(e.Repo)
		}
		if len(e.Refs) > 0 {
			var refs []string
			for _, r := range e.Refs {
				if r.Ref != "" {
					refs = append(refs, termsafe.Visible(r.Ref))
				}
			}
			if len(refs) > 0 {
				line += "  refs=" + strings.Join(refs, ",")
			}
		}
		if e.Reason != "" {
			line += fmt.Sprintf("  (%s)", termsafe.Visible(e.Reason))
		}
	}
	if e.Event == "prediction-diverged" && (e.PredictedVerdict != "" || e.ActVerdict != "") {
		line += fmt.Sprintf("  (predicted %s, act %s)", termsafe.Visible(e.PredictedVerdict), termsafe.Visible(e.ActVerdict))
	}
	if e.Workspace != "" {
		line += "  [" + termsafe.Visible(e.Workspace) + "]"
	}
	if e.Redactions > 0 {
		line += fmt.Sprintf("  (%d redaction(s))", e.Redactions)
	}
	return line
}

// parseSince reads a duration back from now (with a `d` for days) or an RFC 3339 time.
func parseSince(v string, now time.Time) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339, v); err == nil {
		return t, nil
	}
	if days, ok := strings.CutSuffix(v, "d"); ok {
		n, err := strconv.Atoi(days)
		if err != nil || n < 0 {
			return time.Time{}, fmt.Errorf("want a duration such as 30m, 2h or 7d, or an RFC 3339 time")
		}
		return now.Add(-time.Duration(n) * 24 * time.Hour), nil
	}
	d, err := time.ParseDuration(v)
	if err != nil || d < 0 {
		return time.Time{}, fmt.Errorf("want a duration such as 30m, 2h or 7d, or an RFC 3339 time")
	}
	return now.Add(-d), nil
}
