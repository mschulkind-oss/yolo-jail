// Command yolo-ps is the in-jail client for the host-processes loophole. It's a
// pure frameproto client over the framework's transport (no config, no json5),
// baked into the jail image.
//
// CLI contract: -t/--tree, --pid, --endpoint. The endpoint resolves from
// $YOLO_SERVICE_HOST_PROCESSES_ENDPOINT and names a FILE, not an address: the
// address lives inside it so a restarted daemon is picked up without relaunching
// the jail, whose environment is frozen at container start.
//
// # This client no longer names its own jail
//
// It used to: every request carried a jail_id read from $YOLO_JAIL_ID, else
// $HOSTNAME, else the literal "unknown", and the daemon's access log printed
// whatever it was told. That was always the wrong end of the connection to ask.
// The HOST knows which jail it handed an endpoint to, and it now says so itself
// — yolo prepends a connection preamble carrying the jail's identity, derived
// host-side from the path it published at (internal/svcendpoint/preamble.go),
// and hostservice prefers it over anything in the request. So the field is not
// removed to save bytes: it is removed because a value a client asserts about
// itself cannot be audit evidence, and leaving it on the wire invites someone to
// start trusting it again.
//
// It was also WRONG in a real configuration, not merely redundant: nothing in
// this repo sets $YOLO_JAIL_ID, so the value was always $HOSTNAME — and a nested
// jail is forced onto --net=host, where $HOSTNAME is the HOST's hostname.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/companiondocs"
	"github.com/mschulkind-oss/yolo-jail/internal/frameproto"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholegrant"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/svcendpoint"
)

// dialTimeout bounds the TCP+TLS dial and the accept ack, and NOTHING ELSE — see
// call below for why a session deadline would be a bug here.
const dialTimeout = 30 * time.Second

// inertEnv carries the inert note's reason when the launch found host-processes inert on
// this setup (plan PD-8). paths.LoopholeInertEnv is the one spelling the launch writes and
// recognizes, so the client never spells the name itself.
var inertEnv = paths.LoopholeInertEnv("host-processes")

// noGrantEnv is set by the launch when the host-processes pack is selected and active on this
// setup but holds zero granted kinds, so its host daemon was not spawned (LG-D2).
var noGrantEnv = paths.LoopholeNoGrantEnv("host-processes")

var defaultNoGrantRefusal = loopholegrant.Refusal{
	Client:    "yolo-ps",
	Pack:      "host-processes",
	Access:    "see host processes",
	Kind:      "view",
	ValueNoun: "process names",
}

// noEndpointMsg is the client's fallback when no endpoint names the daemon (design §5's
// shape, filled for a loophole whose pack is not selected).
const noEndpointMsg = "yolo-ps: host process viewing is not turned on in this jail, so nothing ran.\n" +
	"  1. On the host, the human adds it:            yolo pack add host-processes\n" +
	"  2. Then this project asks to see processes:   yolo request host-processes view <process names>\n" +
	"  3. On the host, in this workspace:            yolo config apply   (answer y)\n" +
	"  4. Restart the jail.\n" +
	"If step 2 says your config does not allow asking, it prints the yolo allow command to run on the host first.\n"

func main() {
	os.Exit(run())
}

func run() int {
	return runArgs(os.Args[1:])
}

const usageText = `yolo-ps — View allowlisted host processes from inside YOLO Jail.

Usage:
  yolo-ps [--tree | -t] [--format table|json] [--wide | -w] [--pid PID] [--endpoint PATH]
  yolo-ps --self [--tree | -t] [--format table|json] [--wide | -w] [--pid PID]

Options:
  --self             Inspect this jail/sandbox's own processes (PID, PPID, %MEM, RSS, COMM) locally
  -t, --tree         pstree-style output, filtered to allowlisted comms + their children
  --format FORMAT    Output format: table (default) or json
  -w, --wide         Do not truncate the command column
  --pid PID          Details for a single PID (rejected if its comm isn't allowlisted)
  --endpoint PATH    Override endpoint file (default: $YOLO_SERVICE_HOST_PROCESSES_ENDPOINT)
  --socket PATH      Alias for --endpoint (accepted for compatibility)

Examples:
  yolo-ps
  yolo-ps --self
  yolo-ps --self --format json
  yolo-ps --tree
  yolo-ps --pid 1234
  yolo-ps --format json

Exit codes: 0 ok, 1 runtime fault, 2 usage error, 4 host process viewing not turned on,
64 a grant refused the request.
More: yolo-ps --docs   (also --docs reference, --docs --json)
`

// doc is the self-description behind --docs.
var doc = companiondocs.Doc{
	DocsCmd: "yolo-ps --docs",
	Name:    "yolo-ps",
	Summary: "view allowlisted host processes from inside the jail",
	Usage: []string{
		"yolo-ps [--tree | -t] [--format table|json] [--wide | -w] [--pid PID] [--endpoint PATH]",
		"yolo-ps --self [--tree | -t] [--format table|json] [--wide | -w] [--pid PID]",
		"yolo-ps --docs [overview|exit-codes|reference] [--reference] [--json]",
	},
	Flags: []companiondocs.Flag{
		{Name: "--self", Description: "inspect this jail/sandbox's own processes (PID, PPID, %MEM, RSS, COMM) locally without dialing the host"},
		{Name: "-t, --tree", Description: "pstree-style output, filtered to allowlisted comms and their children"},
		{Name: "--format FORMAT", Description: "table (default) or json"},
		{Name: "-w, --wide", Description: "do not truncate the command column"},
		{Name: "--pid PID", Description: "details for one PID (rejected if its comm is not allowlisted)"},
		{Name: "--endpoint PATH", Description: "override the endpoint file (default $YOLO_SERVICE_HOST_PROCESSES_ENDPOINT)"},
	},
	Examples: []string{
		"yolo-ps --self",
		"yolo-ps --self --format json",
		"yolo-ps --format json",
		"yolo-ps --tree",
		"yolo-ps --pid 1234",
	},
	ExitCodes: append(companiondocs.StandardExits(), companiondocs.ExitCode{Code: loopholegrant.RefusedExit, Meaning: "a grant refused the request (loophole protocol; the message names the next step)"}),
}

// exitPrecondition is the Goldfish exit for a refused precondition: host process viewing is
// not turned on, so nothing ran.
const exitPrecondition = 4

// exitRuntime is the Goldfish exit for a runtime or transport fault, such as a failed dial.
const exitRuntime = 1

func printUsage(w io.Writer) {
	fmt.Fprint(w, usageText)
}

// runArgs is the client on its arguments, parsed by its own flag set so a test can run it.
func runArgs(args []string) int {
	if len(args) > 0 && args[0] == "--docs" {
		if err := companiondocs.Render(os.Stdout, doc, companiondocs.Topic(args[1:]), companiondocs.WantsJSON(args)); err != nil {
			fmt.Fprintln(os.Stderr, "yolo-ps:", err)
			return 2
		}
		return 0
	}
	fs := flag.NewFlagSet("yolo-ps", flag.ContinueOnError)
	fs.Usage = func() {}
	tree := fs.Bool("tree", false, "pstree-style output, filtered to allowlisted comms + their children")
	fs.BoolVar(tree, "t", false, "pstree-style output (short)")
	pid := fs.Int("pid", 0, "Details for a single PID (rejected if its comm isn't allowlisted)")
	endpoint := fs.String("endpoint", "", "Override endpoint file (default: $YOLO_SERVICE_HOST_PROCESSES_ENDPOINT)")
	socket := fs.String("socket", "", "Alias for --endpoint (accepted for compatibility)")
	format := fs.String("format", "table", "Output format: table or json")
	wide := fs.Bool("wide", false, "Do not truncate the command column")
	fs.BoolVar(wide, "w", false, "Do not truncate the command column (short)")
	self := fs.Bool("self", false, "Inspect this jail/sandbox's own processes locally without dialing the host")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			printUsage(os.Stdout)
			return 0
		}
		printUsage(os.Stderr)
		return 2
	}

	// Validate --format locally, before anything is dialed (YP-D1).
	if *format != "table" && *format != "json" {
		fmt.Fprintf(os.Stderr, "yolo-ps: invalid --format %q: use \"table\" or \"json\" (for example: yolo-ps --format json).\n", *format)
		return 2
	}

	// --pid is detected by PRESENCE, not by value: `--pid 0` is a query about
	// pid 0, not an absent flag.
	pidSet := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "pid" {
			pidSet = true
		}
	})

	if *self {
		return runSelf(os.Stdout, os.Stderr, pidSet, *pid, *tree, *format, *wide)
	}

	// INERT FIRST, before any endpoint is looked for: on a setup where the loophole does
	// nothing, the launch says why in this variable (plan PD-8), and that is the whole answer.
	// A missing endpoint there is the setup's doing, and a dial error would send the reader to
	// relaunch a jail that will never have one.
	if reason := os.Getenv(inertEnv); reason != "" {
		fmt.Fprint(os.Stderr, loopholegrant.Refusal{Client: "yolo-ps", Pack: "host-processes", Inert: reason}.Text())
		return loopholegrant.RefusedExit
	}

	ep := *endpoint
	if ep == "" {
		ep = *socket
	}
	if ep == "" {
		ep = svcendpoint.ResolveEndpoint("host-processes", os.Getenv("YOLO_SERVICE_HOST_PROCESSES_ENDPOINT"))
	}
	if ep == "" {
		// When the host-processes pack is selected and active here but holds zero granted kinds,
		// the launch skipped spawning its host daemon and set noGrantEnv with the §5 refusal
		// fields (docs/reference/loophole-grants.md LG-D2, PD-7).
		if raw := os.Getenv(noGrantEnv); raw != "" {
			fmt.Fprint(os.Stderr, loopholegrant.ParseEnvRefusal(raw, defaultNoGrantRefusal).Text())
			return loopholegrant.RefusedExit
		}
		// Otherwise the pack is not selected: this, the client's own fallback, names the
		// request and the selection, never a switch.
		fmt.Fprint(os.Stderr, noEndpointMsg)
		return exitPrecondition
	}

	return call(ep, buildRequest(pidSet, *pid, *tree, *format, *wide))
}

// buildRequest maps the selector flags to the daemon's request object: --pid
// takes priority over --tree, which takes priority over the list default. The
// daemon dispatches on "mode" and reads "pid" and nothing else
// (internal/hostprocesses.BuildHandler).
//
// Split out of run so a test can pin the request WITHOUT a daemon, because the
// property worth pinning is an absence — see requestBody.
//
// "format" and "wide" ride along only when non-default, so a default request is
// byte-identical to what it always was (YP-D2).
func buildRequest(pidSet bool, pid int, tree bool, format string, wide bool) map[string]any {
	var req map[string]any
	switch {
	case pidSet:
		req = map[string]any{"mode": "pid", "pid": pid}
	case tree:
		req = map[string]any{"mode": "tree"}
	default:
		req = map[string]any{"mode": "list"}
	}
	if format != "" && format != "table" {
		req["format"] = format
	}
	if wide {
		req["wide"] = true
	}
	return req
}

// requestBody renders the request exactly as it goes on the wire: the object
// buildRequest returned, and nothing else.
//
// It is a named function for one reason — "and nothing else" is testable here
// and nowhere else. This is the site where a jail_id used to be merged in ahead
// of the caller's fields, so this is where a regression would land.
func requestBody(request map[string]any) []byte {
	// A map of strings and ints; json.Marshal cannot fail on it.
	body, _ := json.Marshal(request)
	return body
}

// unansweredMsg attributes a connection that AUTHENTICATED and then produced no
// exit frame.
//
// IT EXISTS BECAUSE THE DAEMON MOVED BEHIND YOLO'S FRONT. While host-processes
// published its own endpoint file, a dead daemon was a DIAL failure — the file
// was unlinked with its listener, or named a port nobody was on — so the switch
// in call() attributed it and returned 2. Under `publishes: "socket"` yolo owns
// the listener and the daemon is upstream of it, so the front authenticates this
// jail from a perfectly valid file, fails to reach the daemon, and hangs up. The
// dial SUCCEEDS and the stream ends silently.
//
// Without this the whole failure was `yolo-ps` exiting 1 with no output at all,
// which from inside the jail is indistinguishable from a query that matched
// nothing. The exit code is left at 1 rather than moved to the 2 the dial
// failures use: 1 is what an interrupted stream has always returned, and the
// daemon's own exit codes ride this same channel.
//
// The endpoint's PATH is named and its CONTENTS never are — that file carries
// this jail's bearer token, and the rule holds for every diagnostic in this file.
func unansweredMsg(endpointPath string, partial bool) string {
	what := "never answered"
	if partial {
		what = "stopped answering partway through"
	}
	return fmt.Sprintf("yolo-ps: the host-processes service on the host %s. It has stopped. "+
		"Restart the jail. The host's ~/.local/share/yolo-jail/logs/host-service-host-processes.log "+
		"says why it stopped. The connection details are in %s.\n", what, endpointPath)
}

// call performs one request/response round trip, returning the daemon exit code.
// stream stdout/stderr, return the exit-frame code.
func call(endpointPath string, request map[string]any) int {
	// NO SESSION DEADLINE, deliberately. Python yolo-ps used a plain blocking
	// socket with no timeout after connect (yolo_ps._call): it streams until the
	// exit frame arrives. A whole-session deadline here would break the canonical
	// 124 path (the daemon's 30s ExecAllowlisted timeout sends exit-frame 124 just
	// after 30s; a client deadline started at connect would fire first) and abort
	// any legitimately long stream. svcendpoint.Dial honours that: dialTimeout
	// bounds the dial and the accept ack, and the returned conn carries no deadline.
	conn, err := svcendpoint.Dial(endpointPath, dialTimeout)
	if err != nil {
		// Attribution: three different faults, three different fixes. Nothing
		// printed here can carry the endpoint file's CONTENTS — that file holds
		// this jail's bearer token, and a diagnostic is not a place for it.
		switch {
		case errors.Is(err, svcendpoint.ErrEndpointMissing):
			fmt.Fprintf(os.Stderr,
				"yolo-ps: the host-processes service never started for this jail "+
					"(%s does not exist). Restart the jail.\n", endpointPath)
		case errors.Is(err, svcendpoint.ErrEndpointMalformed):
			fmt.Fprintf(os.Stderr,
				"yolo-ps: %s is incomplete. Restart the jail to rewrite it.\n", endpointPath)
		case errors.Is(err, svcendpoint.ErrAuthRejected):
			fmt.Fprintf(os.Stderr,
				"yolo-ps: the host-processes service on the host did not accept this jail's key, "+
					"because the key in %s is out of date. Restart the jail to get a new one.\n", endpointPath)
		default:
			fmt.Fprintf(os.Stderr,
				"yolo-ps: cannot connect to the host-processes service (%v). Restart the jail. "+
					"If that does not help, run `yolo loopholes list` on the host to see whether the service is running.\n",
				err)
		}
		return exitRuntime
	}
	defer conn.Close()

	if err := frameproto.WriteRequest(conn, requestBody(request)); err != nil {
		fmt.Fprint(os.Stderr, unansweredMsg(endpointPath, false))
		return 1
	}

	// Stream framed response: stdout/stderr to our fds, exit frame -> rc.
	answered := false
	for {
		f, err := frameproto.ReadFrame(conn)
		if err != nil {
			fmt.Fprint(os.Stderr, unansweredMsg(endpointPath, answered))
			return 1 // EOF before an exit frame
		}
		answered = true
		switch f.StreamID {
		case frameproto.StreamStdout:
			os.Stdout.Write(f.Payload)
		case frameproto.StreamStderr:
			os.Stderr.Write(f.Payload)
		case frameproto.StreamExit:
			rc, err := frameproto.ExitCode(f.Payload)
			if err != nil {
				return 1
			}
			return rc
		default:
			// Unknown stream — ignore, keep reading (matches yolo_ps).
		}
	}
}
