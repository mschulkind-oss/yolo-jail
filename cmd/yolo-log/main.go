// Command yolo-log is the in-jail client for the macos-log loophole (packs/macos-log): it
// forwards a `log` invocation to the host, where Apple's /usr/bin/log runs as the host user,
// streams the output back, and exits with the host process's code.
//
// It replaces the `yolo-log` shell wrapper a macos-user bootstrap used to write into the
// sandbox's ~/.local/bin, which ran /usr/bin/log INSIDE the sandbox. That could never read
// anything: the sandbox account cannot read the unified log even with no Seatbelt profile
// (packs/macos-log/README.md). The bootstrap now removes that wrapper, which would otherwise
// shadow this binary on PATH.
//
// THE FRAMING IS THE JOURNAL BRIDGE'S, not frameproto: ">BI" frames whose stream IDs are
// 1=stdout, 2=stderr, 3=exit (internal/journald). The request is one JSON line,
// {"args": [...]}. main_test.go pins the IDs to the daemon's.
//
// TRANSPORT: loopback-TLS (internal/svcendpoint), through the endpoint FILE the variable
// names. That file carries this jail's bearer token, so nothing here prints its contents.
package main

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/loopholegrant"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/svcendpoint"
)

// dialTimeout bounds the dial and the accept ack only, never the session: `yolo-log stream`
// runs for as long as the user leaves it.
const dialTimeout = 30 * time.Second

const (
	frameStdout = 1
	frameStderr = 2
	frameExit   = 3
)

const usage = "yolo-log — read the Mac's unified log through yolo-jail.\n" +
	"\n" +
	"Usage: yolo-log [show|stream] [log args...]\n" +
	"\n" +
	"Runs Apple's `log` on the host and streams its output back. With no arguments it\n" +
	"shows the last five minutes; a first argument that is a flag is a `show` flag.\n" +
	"\n" +
	"With `read` access, only `show` and `stream` work. The output is one JSON object\n" +
	"per line. It holds only what the sandbox account logged, which covers this\n" +
	"sandbox and every other sandbox on this Mac. With `read_all` access, yolo passes\n" +
	"every argument to `log` as it is. Without access, yolo-log refuses and tells you\n" +
	"to run `yolo request macos-log read`.\n" +
	"\n" +
	"Examples:\n" +
	"  yolo-log show --last 10m --predicate 'process == \"myapp\"'\n" +
	"  yolo-log stream --level debug\n" +
	"\n" +
	"Exit codes: Apple log's own, plus 4 when reading the log is not turned on, 64 when a\n" +
	"grant refuses the request, and 1 when the bridge itself fails.\n" +
	"More: yolo docs   (on the host; this binary forwards every argument, so it has no docs verb)\n"

// inertEnv is set by the launch, to the inert note's reason, when the macos-log loophole does
// nothing on this setup (plan PD-8), named by the one derivation the launch uses too.
var inertEnv = paths.LoopholeInertEnv("macos-log")

// noGrantEnv is set by the launch when the macos-log pack is selected and active on this setup
// but holds zero granted kinds, so its host daemon was not spawned (LG-D2).
var noGrantEnv = paths.LoopholeNoGrantEnv("macos-log")

var defaultNoGrantRefusal = loopholegrant.Refusal{
	Client: "yolo-log",
	Pack:   "macos-log",
	Access: "read the Mac's unified log",
	Kind:   "read",
}

// refusalExit is a refusal's exit code, the daemon's and the brokers' (plan PD-7).
const refusalExit = loopholegrant.RefusedExit

const sigintExit = 130

// exitPrecondition is the Goldfish exit for a refused precondition: the loophole is not
// turned on, so nothing ran.
const exitPrecondition = 4

func main() {
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT)
	go func() { <-sigCh; os.Exit(sigintExit) }()
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run is main's testable body.
func run(args []string, stdout, stderr io.Writer) int {
	endpoint := svcendpoint.ResolveEndpoint("macos-log", os.Getenv(paths.MacosLogEndpointEnv))
	if len(args) > 0 && (args[0] == "-h" || args[0] == "--help") {
		fmt.Fprint(stdout, usage+"\n")
		if endpoint == "" {
			fmt.Fprint(stdout, "Endpoint: (not set — reading the Mac's log is off in this jail)\n")
		} else {
			fmt.Fprintf(stdout, "Endpoint: %s\n", endpoint)
		}
		return 0
	}
	// A loophole that does nothing on this setup says so before the endpoint is tried (PD-8).
	if reason := os.Getenv(inertEnv); reason != "" {
		fmt.Fprint(stderr, loopholegrant.Refusal{Client: "yolo-log", Pack: "macos-log", Inert: reason}.Text())
		return refusalExit
	}
	if endpoint == "" {
		// When the macos-log pack is selected and active here but holds zero granted kinds, the
		// launch skipped spawning its host daemon and set noGrantEnv with the §5 refusal fields
		// (docs/reference/loophole-grants.md LG-D2, PD-7).
		if raw := os.Getenv(noGrantEnv); raw != "" {
			fmt.Fprint(stderr, loopholegrant.ParseEnvRefusal(raw, defaultNoGrantRefusal).Text())
			return refusalExit
		}
		// Otherwise the pack is not selected. `yolo pack add` adds to the user's packs, never
		// replaces the list.
		fmt.Fprint(stderr, "yolo-log: reading the Mac's log is not turned on in this jail, so nothing ran.\n")
		fmt.Fprint(stderr, "  On the host, the human adds it:      yolo pack add macos-log\n")
		fmt.Fprint(stderr, "  then this project asks:              yolo request macos-log read\n")
		fmt.Fprint(stderr, "  then the human runs `yolo config apply` on the host, in this workspace, answers y,\n")
		fmt.Fprint(stderr, "  and relaunches the jail.\n")
		return exitPrecondition
	}
	conn, err := svcendpoint.Dial(endpoint, dialTimeout)
	if err != nil {
		switch {
		case errors.Is(err, svcendpoint.ErrEndpointMissing):
			fmt.Fprintf(stderr, "yolo-log: the macos-log service never started for this jail "+
				"(%s does not exist). Restart the jail.\n", endpoint)
		case errors.Is(err, svcendpoint.ErrEndpointMalformed):
			fmt.Fprintf(stderr, "yolo-log: %s is incomplete. Restart the jail to rewrite it.\n", endpoint)
		case errors.Is(err, svcendpoint.ErrAuthRejected):
			fmt.Fprintf(stderr, "yolo-log: the macos-log service on the host did not accept this jail's key, "+
				"because the key in %s is out of date. Restart the jail to get a new one.\n", endpoint)
		default:
			fmt.Fprintf(stderr, "yolo-log: cannot connect to the macos-log service at %s (%v). "+
				"Restart the jail. If that does not help, `yolo loopholes list` on the host shows "+
				"whether the service is running.\n", endpoint, err)
		}
		return 1
	}
	defer conn.Close()
	return converse(conn, args, stdout, stderr)
}

// converse sends the request and streams the framed reply until the exit frame. A stream that
// ends without one is a failure (1), never an empty success.
func converse(conn io.ReadWriter, args []string, stdout, stderr io.Writer) int {
	if args == nil {
		args = []string{}
	}
	body, err := json.Marshal(map[string]any{"args": args})
	if err != nil {
		return 1
	}
	if _, err := conn.Write(append(body, '\n')); err != nil {
		return 1
	}
	for {
		var header [5]byte
		if _, err := io.ReadFull(conn, header[:]); err != nil {
			return 1
		}
		length := binary.BigEndian.Uint32(header[1:])
		payload := make([]byte, length)
		if length > 0 {
			if _, err := io.ReadFull(conn, payload); err != nil {
				return 1
			}
		}
		switch header[0] {
		case frameStdout:
			_, _ = stdout.Write(payload)
		case frameStderr:
			_, _ = stderr.Write(payload)
		case frameExit:
			if len(payload) != 4 {
				return 1
			}
			return int(int32(binary.BigEndian.Uint32(payload)))
		}
	}
}
