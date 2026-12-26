package cli

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/approvalwait"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jailhistory"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
	"github.com/mschulkind-oss/yolo-jail/internal/termsafe"
)

// history.go is `yolo history`, the verb that answers "what just happened in this jail"
// (docs/reference/jail-history.md, yolo history; JH-D7..JH-D9). MAIN ROUTES IT BEFORE THE FRONT DOOR
// (cli.go), as it does `yolo wait`: an agent reads its output, and the banner or an update
// notice would be noise in it.

const historyUsage = `Usage: yolo history [-C DIR] [--since DURATION|TIME] [--json] [SUBJECT]

Report what happened in this workspace: launches, config changes, broker
requests and calls, host-run commands, and what to do next. Runs in a jail
and on the host.

Subjects:
  (none)     This launch's events, oldest first, then a next-step line.
  requests   Every broker request of this workspace: filed, answered how
             (once, for a time, added, remembered, denied), spent, or refused.
  config     Requested vs allowed vs applied vs skipped config events.
  launches   Launches and attaches of this workspace, with rc and end reason.
  r-<id>     One request, end to end, with the call that spent it.
  <label>    One host-run line, by label or run id.

Flags:
  -C DIR           Find the workspace from DIR instead of this directory.
  --since VALUE    Only events since then: a duration such as 30m, 2h
                   or 7d, or an RFC 3339 time.
  --json           The records as stored, one JSON object per line.
  --help, -h       Show this help.

Not flags: history has no count flag. --last, --limit, --tail and --count are
refused: use --since 2h (or a longer window) to widen the record instead.

Examples:
  yolo history
  yolo history requests
  yolo history config
  yolo history launches
  yolo history r-0123456789abcdef0123456789abcdef
  yolo history --since 2h

` + "`yolo wait`" + ` lists only what still waits on you; this lists everything.`

func runHistoryVerb(args []string) int { return historyMain(args[1:]) }

// historyMain is `yolo history` after the verb.
func historyMain(args []string) int {
	if answerHelp("history", args, os.Stdout) {
		return 0
	}
	fail := func(format string, v ...any) int {
		fmt.Fprintf(os.Stderr, "yolo history: "+format+"; see `yolo history --help`.\n", v...)
		return approvalwait.ExitUsage
	}
	var dir, subject string
	var since time.Time
	var asJSON bool
	countFlag := map[string]bool{"--last": true, "-n": true, "--limit": true, "--tail": true, "--count": true}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		name, val, glued := strings.Cut(arg, "=")
		switch name {
		case "-C", "--since":
			if !glued {
				if i+1 >= len(args) {
					return fail("%s needs a value", name)
				}
				i++
				val = args[i]
			}
			if name == "-C" {
				dir = val
				continue
			}
			t, err := parseSince(val, time.Now())
			if err != nil {
				return fail("the since value %s: %v", shquote.QuoteDisplay(val), err)
			}
			since = t
		case "--json":
			if glued {
				return fail("the json flag takes no value")
			}
			asJSON = true
		default:
			if strings.HasPrefix(arg, "-") {
				if countFlag[name] {
					return fail("yolo history does not take %s: it has no count flag. This launch is the default window: for an older refusal, pass `--since 2h` (or a longer window) to widen it. `--json` only changes the output format and keeps the same selection; use `yolo history requests` or `yolo history launches` to narrow it", shquote.QuoteDisplay(arg))
				}
				return fail("yolo history does not take %s: its flags are -C DIR, --since VALUE and --json", shquote.QuoteDisplay(arg))
			}
			if subject != "" {
				return fail("yolo history does not take %s", shquote.QuoteDisplay(arg))
			}
			subject = arg
		}
	}
	ws, ok := historyWorkspace(dir)
	if !ok {
		return approvalwait.ExitUsage
	}
	inJail := config.InJail()

	// `requests` and `r-<id>` continue to use approvalwait.History for rich twin detail,
	// enriched with events.jsonl call events (for r-<id>) and host-store authority.
	if subject == "requests" {
		return approvalwait.History(approvalwait.HistoryOpts{
			Workspace: ws,
			Since:     since,
			JSON:      asJSON,
			InJail:    inJail,
		})
	}
	if approvalwait.LooksLikeID(subject) {
		rc := approvalwait.History(approvalwait.HistoryOpts{
			Workspace: ws,
			ID:        subject,
			Since:     since,
			JSON:      asJSON,
			InJail:    inJail,
		})
		if rc == 0 && !asJSON {
			printRequestCallEvents(os.Stdout, ws, subject)
		}
		return rc
	}

	res, err := jailhistory.Read(ws)
	if err != nil {
		fmt.Fprintf(os.Stderr, "yolo history: cannot read %s: %v\n", filepath.Join(ws, ".yolo", jailhistory.EventsFileName), err)
		return approvalwait.ExitUnavailable
	}
	if !res.Exists {
		printNoEventRecord(os.Stdout, ws, subject)
		return 0
	}

	var hostReqs map[string]brokerstore.Request
	if !inJail {
		hostReqs = loadHostStoreRequests(ws)
	}

	events := res.Events
	launchID := ""
	if !since.IsZero() {
		events = filterEventsSince(events, since)
	} else if subject == "" || subject == "config" {
		launchID, events = jailhistory.CurrentLaunchWindow(events)
	}

	switch subject {
	case "":
	case "config":
		events = filterEventsByPrefix(events, "config.")
	case "launches":
		events = filterLaunchEvents(events)
	default:
		// Host-run label or id.
		events = filterHostRunEvents(events, subject)
	}

	if asJSON {
		enc := json.NewEncoder(os.Stdout)
		for _, ev := range events {
			_ = enc.Encode(ev)
		}
		return 0
	}

	printEventHistory(os.Stdout, ws, subject, launchID, events, res.Unreadable, hostReqs, inJail)
	return 0
}

func printNoEventRecord(out io.Writer, ws, subject string) {
	what := ""
	if subject != "" {
		what = " for " + shquote.QuoteDisplay(subject)
	}
	fmt.Fprintf(out, "No workspace event record yet%s (%s does not exist — this workspace has not been launched since event recording shipped).\n",
		what, filepath.Join(ws, ".yolo", jailhistory.EventsFileName))
	fmt.Fprintf(out, "Next: read .yolo/logs/launch.log and .yolo/logs/boot.log in the workspace (or .yolo/launch.log and .yolo/boot.log for an older yolo), or run `yolo history requests` for approval records.\n")
}

func printRequestCallEvents(out io.Writer, ws, reqID string) {
	res, err := jailhistory.Read(ws)
	if err != nil || !res.Exists {
		return
	}
	for _, ev := range res.Events {
		if ev.ID == reqID && strings.HasPrefix(ev.Kind, "call.") {
			fmt.Fprintf(out, "  call: %s\n", formatEventSummary(ev, nil))
		}
	}
}

func printEventHistory(out io.Writer, ws, subject, launchID string, events []jailhistory.Event, unreadable int, hostReqs map[string]brokerstore.Request, inJail bool) {
	if subject == "" {
		if launchID != "" {
			lineRange := findLaunchLogRange(ws, launchID)
			rangeNote := ""
			if lineRange != "" {
				rangeNote = " (" + lineRange + ")"
			}
			fmt.Fprintf(out, "yolo history — %s, launch %s%s\n", termsafe.Visible(ws), launchID, rangeNote)
		} else {
			fmt.Fprintf(out, "yolo history — %s\n", termsafe.Visible(ws))
		}
	} else {
		fmt.Fprintf(out, "yolo history %s — %s\n", termsafe.Visible(subject), termsafe.Visible(ws))
	}

	if len(events) == 0 {
		if launchID != "" {
			fmt.Fprintf(out, "no events since launch %s\n", launchID)
		} else if subject != "" {
			fmt.Fprintf(out, "no %s events recorded for this workspace.\n", termsafe.Visible(subject))
		} else {
			fmt.Fprintf(out, "no events recorded for this workspace.\n")
		}
		if unreadable > 0 {
			fmt.Fprintf(out, "%d line(s) unreadable\n", unreadable)
		}
		fmt.Fprintf(out, "Next: nothing waits on you.\n")
		return
	}

	for _, ev := range events {
		ts := ev.T
		if parsed := ev.Time(); !parsed.IsZero() {
			ts = parsed.Local().Format("15:04:05")
		}
		side := ev.By
		if side == "" {
			side = "host"
		}
		summary := formatEventSummary(ev, hostReqs)
		fmt.Fprintf(out, "%s %-4s  %s\n", ts, side, summary)
	}
	if unreadable > 0 {
		fmt.Fprintf(out, "%d line(s) unreadable\n", unreadable)
	}
	fmt.Fprintf(out, "\nNext: %s\n", nextStepForEvents(events, inJail))
}

func formatEventSummary(ev jailhistory.Event, hostReqs map[string]brokerstore.Request) string {
	var b strings.Builder
	switch ev.Kind {
	case jailhistory.KindLaunchStarted:
		fmt.Fprintf(&b, "launch started (%s)", ev.Launch)
		if ev.Invocation != "" {
			fmt.Fprintf(&b, ": %s", termsafe.Visible(ev.Invocation))
		}
	case jailhistory.KindLaunchAttached:
		fmt.Fprintf(&b, "launch attached (%s)", ev.Launch)
		if ev.Joined != "" {
			fmt.Fprintf(&b, " to %s", ev.Joined)
		}
	case jailhistory.KindLaunchRefused:
		fmt.Fprintf(&b, "launch refused (%s)", ev.Launch)
		if ev.RC != nil {
			fmt.Fprintf(&b, ", rc %d", *ev.RC)
		}
		if ev.Reason != "" {
			fmt.Fprintf(&b, ": %s", termsafe.Visible(ev.Reason))
		}
	case jailhistory.KindLaunchDone:
		fmt.Fprintf(&b, "launch done (%s)", ev.Launch)
		if ev.RC != nil {
			fmt.Fprintf(&b, ", rc %d", *ev.RC)
		}
	case jailhistory.KindJailEnded:
		fmt.Fprintf(&b, "jail ended")
		if ev.EndedBy != "" {
			fmt.Fprintf(&b, " (%s", ev.EndedBy)
			if ev.Reason != "" {
				fmt.Fprintf(&b, ": %s", termsafe.Visible(ev.Reason))
			}
			b.WriteString(")")
		}
	case jailhistory.KindBootStarted:
		b.WriteString("boot started")
	case jailhistory.KindBootReady:
		b.WriteString("boot ready")
	case jailhistory.KindBootRefused:
		fmt.Fprintf(&b, "boot refused: %s", termsafe.Visible(ev.Reason))
	case jailhistory.KindServiceReady:
		fmt.Fprintf(&b, "service %s ready", termsafe.Visible(ev.Service))
	case jailhistory.KindServiceUnreachable:
		fmt.Fprintf(&b, "service %s unreachable: %s", termsafe.Visible(ev.Service), termsafe.Visible(ev.Reason))
	case jailhistory.KindConfigRequestSkipped:
		fmt.Fprintf(&b, "config: project requests %s %s", termsafe.Visible(ev.Source), termsafe.Visible(ev.Capability))
		if len(ev.Values) > 0 {
			fmt.Fprintf(&b, " (%s)", termsafe.Visible(strings.Join(ev.Values, ", ")))
		}
		b.WriteString("; skipped by user ceiling")
	case jailhistory.KindConfigNothingToApply:
		b.WriteString("config: nothing to apply (jail already matches)")
	case jailhistory.KindConfigApplied:
		fmt.Fprintf(&b, "config applied: %d live, %d pending restart", len(ev.Live), len(ev.PendingRestart))
	case jailhistory.KindBrokerCleanupUnconfirmed:
		fmt.Fprintf(&b, "config apply: could not confirm that host service %s stopped: %s; %s",
			termsafe.Visible(ev.Name), termsafe.Visible(ev.Reason), termsafe.Visible(ev.Next))
	case jailhistory.KindConfigGate:
		fmt.Fprintf(&b, "config gate: %s", ev.Answer)
	case jailhistory.KindConfigRequested:
		fmt.Fprintf(&b, "config requested: %s", termsafe.Visible(ev.Key))
	case jailhistory.KindConfigAllowed:
		fmt.Fprintf(&b, "config allowed: %s %s (%s)", termsafe.Visible(ev.Source), termsafe.Visible(ev.Capability), termsafe.Visible(ev.Key))
	case jailhistory.KindRequestFiled:
		fmt.Fprintf(&b, "%s filed (%s): %s", ev.ID, ev.Source, termsafe.Visible(ev.Command))
	case jailhistory.KindRequestHook:
		fmt.Fprintf(&b, "%s on_request hook %s", ev.ID, ev.Outcome)
		if ev.Reason != "" {
			fmt.Fprintf(&b, ": %s", termsafe.Visible(ev.Reason))
		}
	case jailhistory.KindRequestAnswered:
		fmt.Fprintf(&b, "%s answered %s", ev.ID, ev.Answer)
		if ev.Via != "" {
			fmt.Fprintf(&b, " (via %s)", ev.Via)
		}
	case jailhistory.KindRequestSpent:
		fmt.Fprintf(&b, "%s spent: %s", ev.ID, termsafe.Visible(ev.Command))
	case jailhistory.KindRequestLapsed:
		fmt.Fprintf(&b, "%s lapsed unspent", ev.ID)
	case jailhistory.KindRequestExpired:
		fmt.Fprintf(&b, "%s expired unanswered", ev.ID)
	case jailhistory.KindRequestRefused:
		fmt.Fprintf(&b, "%s refused", ev.ID)
		if ev.Reason != "" {
			fmt.Fprintf(&b, " (%s)", termsafe.Visible(ev.Reason))
		}
	case jailhistory.KindCallRan:
		fmt.Fprintf(&b, "%s ran: %s", ev.Source, termsafe.Visible(ev.Command))
		if ev.RC != nil {
			fmt.Fprintf(&b, ", rc %d", *ev.RC)
		}
		if ev.Authority != "" {
			fmt.Fprintf(&b, ", under %s", ev.Authority)
		}
		if ev.ElapsedMS != nil {
			fmt.Fprintf(&b, " (%.1fs)", float64(*ev.ElapsedMS)/1000.0)
		}
	case jailhistory.KindCallRefused:
		fmt.Fprintf(&b, "%s refused: %s", ev.Source, termsafe.Visible(ev.Command))
		if ev.Reason != "" {
			fmt.Fprintf(&b, " (%s)", termsafe.Visible(ev.Reason))
		}
		if ev.ID != "" {
			fmt.Fprintf(&b, " -> %s", ev.ID)
		}
	case jailhistory.KindHostRunRequested, jailhistory.KindHostRunStarted, jailhistory.KindHostRunDone, jailhistory.KindHostRunRefused:
		fmt.Fprintf(&b, "%s %s", ev.Kind, ev.ID)
		if ev.Label != "" {
			fmt.Fprintf(&b, " [%s]", termsafe.Visible(ev.Label))
		}
		if ev.Exit != nil {
			fmt.Fprintf(&b, " exit %d", *ev.Exit)
		}
		if ev.Reason != "" {
			fmt.Fprintf(&b, ": %s", termsafe.Visible(ev.Reason))
		}
	case jailhistory.KindWaitStarted:
		target := ev.ID
		if target == "" {
			target = ev.Label
		}
		fmt.Fprintf(&b, "yolo wait %s started", termsafe.Visible(target))
	case jailhistory.KindWaitWoke:
		target := ev.ID
		if target == "" {
			target = ev.Label
		}
		fmt.Fprintf(&b, "yolo wait %s woke", termsafe.Visible(target))
		if ev.Exit != nil {
			fmt.Fprintf(&b, " (exit %d)", *ev.Exit)
		}
	case jailhistory.KindWaitTimeout:
		target := ev.ID
		if target == "" {
			target = ev.Label
		}
		fmt.Fprintf(&b, "yolo wait %s timed out", termsafe.Visible(target))
	case jailhistory.KindDaemonStarted, jailhistory.KindDaemonReused, jailhistory.KindDaemonStopped, jailhistory.KindDaemonFailed:
		fmt.Fprintf(&b, "%s %s", ev.Kind, termsafe.Visible(ev.Name))
		if ev.PID > 0 {
			fmt.Fprintf(&b, " (pid %d)", ev.PID)
		}
		if ev.Reason != "" {
			fmt.Fprintf(&b, ": %s", termsafe.Visible(ev.Reason))
		}
	default:
		b.WriteString(ev.Kind)
		if ev.ID != "" {
			fmt.Fprintf(&b, " %s", ev.ID)
		}
		if ev.Reason != "" {
			fmt.Fprintf(&b, ": %s", termsafe.Visible(ev.Reason))
		}
	}
	if ev.Truncated {
		b.WriteString(" [truncated]")
	}
	// Host-side authority check (JH-D9): a jail-written request event that contradicts the
	// host store is shown with the store's version and marked.
	if hostReqs != nil && ev.By == jailhistory.SideJail && strings.HasPrefix(ev.Kind, "request.") && ev.ID != "" {
		if q, ok := hostReqs[ev.ID]; !ok {
			b.WriteString(" [contradicts host store: request not found in host store]")
		} else if ev.Kind == jailhistory.KindRequestAnswered && (q.State != "allowed" && q.State != "denied" || (ev.Answer != "" && q.Answer != ev.Answer)) {
			fmt.Fprintf(&b, " [contradicts host store: store state=%s answer=%s]", q.State, q.Answer)
		}
	}
	return b.String()
}

func nextStepForEvents(events []jailhistory.Event, inJail bool) string {
	// Track unresolved pending requests and skipped config requests.
	reqState := map[string]string{}
	var reqOrder []string
	var skipped []jailhistory.Event
	var lastNext string
	for _, ev := range events {
		if ev.Next != "" {
			lastNext = ev.Next
		}
		switch ev.Kind {
		case jailhistory.KindRequestFiled:
			if _, seen := reqState[ev.ID]; !seen {
				reqOrder = append(reqOrder, ev.ID)
			}
			reqState[ev.ID] = "pending"
		case jailhistory.KindRequestAnswered, jailhistory.KindRequestSpent,
			jailhistory.KindRequestLapsed, jailhistory.KindRequestExpired, jailhistory.KindRequestRefused:
			reqState[ev.ID] = ev.Kind
		case jailhistory.KindConfigRequestSkipped:
			skipped = append(skipped, ev)
		}
	}
	for i := len(reqOrder) - 1; i >= 0; i-- {
		id := reqOrder[i]
		if reqState[id] == "pending" {
			if inJail {
				return fmt.Sprintf("%s is pending; run `yolo wait %s`.", id, id)
			}
			return fmt.Sprintf("%s is pending; run `yolo approve %s` on the host.", id, id)
		}
	}
	if len(skipped) > 0 {
		s := skipped[len(skipped)-1]
		allowCmd := s.Next
		if allowCmd == "" {
			allowCmd = fmt.Sprintf("yolo allow %s on_request %s", s.Source, s.Capability)
		}
		return fmt.Sprintf("the ceiling still skips %s %s; to allow it, the human runs on the host:\n    %s\n    yolo config apply",
			termsafe.Visible(s.Source), termsafe.Visible(s.Capability), termsafe.Visible(allowCmd))
	}
	if lastNext != "" {
		return lastNext
	}
	return "nothing waits on you."
}

func filterEventsSince(events []jailhistory.Event, since time.Time) []jailhistory.Event {
	var out []jailhistory.Event
	for _, ev := range events {
		if t := ev.Time(); !t.IsZero() && !t.Before(since) {
			out = append(out, ev)
		}
	}
	return out
}

func filterEventsByPrefix(events []jailhistory.Event, prefix string) []jailhistory.Event {
	var out []jailhistory.Event
	for _, ev := range events {
		if strings.HasPrefix(ev.Kind, prefix) {
			out = append(out, ev)
		}
	}
	return out
}

func filterLaunchEvents(events []jailhistory.Event) []jailhistory.Event {
	var out []jailhistory.Event
	for _, ev := range events {
		if strings.HasPrefix(ev.Kind, "launch.") || ev.Kind == jailhistory.KindJailEnded {
			out = append(out, ev)
		}
	}
	return out
}

func filterHostRunEvents(events []jailhistory.Event, subject string) []jailhistory.Event {
	var out []jailhistory.Event
	for _, ev := range events {
		if (strings.HasPrefix(ev.Kind, "hostrun.") || strings.HasPrefix(ev.Kind, "wait.")) &&
			(ev.Label == subject || ev.ID == subject) {
			out = append(out, ev)
		}
	}
	return out
}

// findLaunchLogRange locates the line range of launchID's block in <ws>/.yolo/logs/launch.log
// (JH-D8: free-text pointer naming file and line range, e.g. "launch.log:6301-6320").
func findLaunchLogRange(ws, launchID string) string {
	if launchID == "" || launchID == jailhistory.NoLaunchID {
		return ""
	}
	p := paths.FindWorkspaceLog(ws, "launch.log")
	if p == "" {
		return ""
	}
	f, err := os.Open(p)
	if err != nil {
		return ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 16<<10), 1<<20)
	lineNo, start, end := 0, 0, 0
	needle := "launch=" + launchID
	for sc.Scan() {
		lineNo++
		line := sc.Text()
		if strings.HasPrefix(line, "=== yolo launch") {
			if start > 0 {
				end = lineNo - 1
				break
			}
			if strings.Contains(line, needle) {
				start = lineNo
			}
		}
	}
	if start == 0 {
		return ""
	}
	if end == 0 {
		end = lineNo
	}
	return fmt.Sprintf("launch.log:%d-%d", start, end)
}

// loadHostStoreRequests reads every broker source's request records for workspace directly
// from the host store, read-only (JH-D9).
func loadHostStoreRequests(ws string) map[string]brokerstore.Request {
	out := map[string]brokerstore.Request{}
	brokerDir := paths.BrokerDir()
	entries, err := os.ReadDir(brokerDir)
	if err != nil {
		return out
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		reqDir := filepath.Join(brokerDir, e.Name(), "requests")
		files, err := os.ReadDir(reqDir)
		if err != nil {
			continue
		}
		for _, f := range files {
			if f.IsDir() || !strings.HasSuffix(f.Name(), ".json") {
				continue
			}
			raw, err := os.ReadFile(filepath.Join(reqDir, f.Name()))
			if err != nil {
				continue
			}
			var q brokerstore.Request
			if err := json.Unmarshal(raw, &q); err != nil || q.ID == "" {
				continue
			}
			if brokerstore.SameWorkspace(q.Workspace, ws) {
				out[q.ID] = q
			}
		}
	}
	return out
}

// historyWorkspace is the workspace at or above dir (the working directory when empty), as
// `yolo wait` finds it.
func historyWorkspace(dir string) (string, bool) {
	start := dir
	if start == "" {
		start, _ = os.Getwd()
	}
	if abs, err := filepath.Abs(start); err == nil {
		start = abs
	}
	if r, err := filepath.EvalSymlinks(start); err == nil {
		start = r
	}
	ws, ok := resolveWorkspaceRootFrom(start)
	if !ok {
		fmt.Fprintf(os.Stderr, "yolo history: no yolo workspace at or above %s; run it from the workspace or add `-C <workspace>`.\n", termsafe.Visible(start))
	}
	return ws, ok
}
