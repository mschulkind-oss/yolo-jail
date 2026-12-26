// Command yolo-serial is the in-jail client for the serial loophole. It communicates
// with the host serial bridge daemon over loopback-TLS.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/companiondocs"
	"github.com/mschulkind-oss/yolo-jail/internal/frameproto"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholegrant"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/svcendpoint"
)

const dialTimeout = 30 * time.Second

// inertEnv carries the inert note's reason when the serial loophole does nothing on this setup
// (plan PD-8): the launch sets it, and the client says so before trying any endpoint.
var inertEnv = paths.LoopholeInertEnv("serial")

// noGrantEnv is set by the launch when the serial pack is selected and active on this setup
// but holds zero granted kinds, so its host daemon was not spawned (LG-D2).
var noGrantEnv = paths.LoopholeNoGrantEnv("serial")

var defaultNoGrantRefusal = loopholegrant.Refusal{
	Client:    "yolo-serial",
	Pack:      "serial",
	Access:    "open host serial devices",
	Kind:      "devices",
	ValueNoun: "device globs",
}

// refusedExit is a grant refusal's exit code (plan PD-7), the daemon's own for the same stop.
const refusedExit = loopholegrant.RefusedExit

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) == 0 {
		printUsage(os.Stderr)
		return 2
	}

	cmd := args[0]
	subArgs := args[1:]

	if cmd == "docs" {
		return runDocs(subArgs)
	}

	switch cmd {
	case "list", "read", "write", "monitor", "stream", "pty", "bridge":
		if reason := os.Getenv(inertEnv); reason != "" {
			fmt.Fprint(os.Stderr, loopholegrant.Refusal{Client: "yolo-serial", Pack: "serial", Inert: reason}.Text())
			return refusedExit
		}
	}

	switch cmd {
	case "list":
		return runList(subArgs)
	case "read":
		return runRead(subArgs)
	case "write":
		return runWrite(subArgs)
	case "monitor", "stream":
		return runMonitor(subArgs)
	case "pty", "bridge":
		return runPty(subArgs)
	case "-h", "--help", "help":
		printUsage(os.Stdout)
		return 0
	default:
		fmt.Fprintf(os.Stderr, "yolo-serial: unknown subcommand %q\nRun `yolo-serial --help` for usage.\n", cmd)
		return 2
	}
}

// doc is the self-description behind `yolo-serial docs`.
var doc = companiondocs.Doc{
	Name:    "yolo-serial",
	Summary: "access and monitor host serial devices from inside the jail",
	Usage: []string{
		"yolo-serial list [--json] [--endpoint PATH]",
		"yolo-serial read <device> [--baud RATE] [--timeout DURATION] [--max-bytes N]",
		"yolo-serial write <device> <data> [--baud RATE] [--no-newline]",
		"yolo-serial monitor <device> [--baud RATE]",
		"yolo-serial pty <device> [--link PATH] [--baud RATE]",
		"yolo-serial docs [overview|exit-codes|reference] [--reference] [--output json]",
	},
	Flags: []companiondocs.Flag{
		{Name: "--endpoint PATH", Description: "override the endpoint file (default $YOLO_SERVICE_SERIAL_ENDPOINT)"},
		{Name: "--baud RATE", Description: "baud rate (default 115200)"},
		{Name: "--timeout DURATION", Description: "read timeout (default 2s)"},
		{Name: "--max-bytes N", Description: "most bytes a read returns (default 65536)"},
		{Name: "--no-newline", Description: "send data without a trailing newline"},
		{Name: "--link PATH", Description: "symlink to the virtual PTY"},
		{Name: "--json", Description: "list: format devices as JSON"},
	},
	Examples: []string{
		"yolo-serial list --json",
		"yolo-serial read /dev/ttyUSB0 --baud 115200",
		"yolo-serial write /dev/ttyUSB0 AT",
	},
	ExitCodes: append(companiondocs.StandardExits(), companiondocs.ExitCode{Code: refusedExit, Meaning: "a grant refused the request (loophole protocol; the message names the next step)"}),
}

// runDocs answers `yolo-serial docs`: read-only, no endpoint needed.
func runDocs(args []string) int {
	if err := companiondocs.Render(os.Stdout, doc, companiondocs.Topic(args), companiondocs.WantsJSON(args)); err != nil {
		fmt.Fprintln(os.Stderr, "yolo-serial:", err)
		return 2
	}
	return 0
}

func printUsage(w io.Writer) {
	fmt.Fprint(w, `yolo-serial — Access and monitor host serial devices from inside YOLO Jail.

Usage:
  yolo-serial list [--json] [--endpoint PATH]
  yolo-serial read <device> [--baud RATE] [--timeout DURATION] [--max-bytes N] [--endpoint PATH]
  yolo-serial write <device> <data> [--baud RATE] [--no-newline] [--endpoint PATH]
  yolo-serial monitor <device> [--baud RATE] [--endpoint PATH]
  yolo-serial pty <device> [--link PATH] [--baud RATE] [--endpoint PATH]

Subcommands:
  list       List host serial devices matching allowlist patterns
  read       Read available data from a host serial port
  write      Send data to a host serial port
  monitor    Stream serial output continuously with auto-reconnect on resets
  pty        Create a virtual pseudo-terminal (PTY) device node in the jail
             that standard serial tools (minicom, esptool, screen, etc.) can connect to

Options:
  --link PATH        Create a symlink to the virtual PTY (e.g. /tmp/ttyUSB0)
  --endpoint PATH    Override endpoint file (default: $YOLO_SERVICE_SERIAL_ENDPOINT)
  --baud RATE        Baud rate (default: 115200)
  --timeout DURATION Read timeout (e.g. 2s, 500ms; default: 2s)
  --max-bytes N      Most bytes a read returns (default: 65536)
  --no-newline       Send the data without a trailing newline
  --json             Format device list as JSON

Examples:
  yolo-serial list
  yolo-serial read /dev/ttyUSB0 --baud 115200
  yolo-serial write /dev/ttyUSB0 "AT"
  yolo-serial monitor /dev/ttyUSB0

Exit codes: 0 ok, 1 runtime fault, 2 usage error, 4 serial access not turned on, 64 a grant refused.
More: yolo-serial docs   (also docs reference, docs --output json)

Options go before or after the device and data. Put -- before data that starts
with a dash: yolo-serial write /dev/ttyUSB0 -- -x
`)
}

// parseExit is the exit code for a flag-parse error: 0 when the user asked for help, else usage (2).
func parseExit(err error) int {
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	return 2
}

// parseArgs is fs.Parse with the flags read wherever they are written, and returns the arguments
// that are not flags, in order. The usage text puts each subcommand's flags after its device and
// data (`read <device> [--baud RATE]`), and flag.Parse alone stops at the first argument that is
// not a flag, so a flag written there was never read: `read /dev/ttyUSB0 --baud 9600` read at the
// default rate, and an `--endpoint` after the device was ignored. A `--` ends the flags, so data
// that starts with a dash is written after it: `write <device> -- -x`.
//
// Each flag is handed to fs.Parse alone, with its value when it takes the next argument, so a
// value is never mistaken for a flag or an argument, and an unknown flag is refused wherever it
// sits, as fs.Parse refuses one.
func parseArgs(fs *flag.FlagSet, args []string) ([]string, error) {
	var positional []string
	for len(args) > 0 {
		a := args[0]
		switch {
		case a == "--":
			return append(positional, args[1:]...), nil
		case a == "-h" || a == "-help" || a == "--help":
			// Asked-for help is data: usage goes to stdout and the run succeeds.
			fs.SetOutput(os.Stdout)
			fs.Usage()
			return nil, flag.ErrHelp
		case len(a) < 2 || a[0] != '-':
			positional = append(positional, a)
			args = args[1:]
			continue
		}
		n := min(flagTokens(fs, a), len(args))
		if err := fs.Parse(args[:n]); err != nil {
			return nil, err
		}
		args = args[n:]
	}
	return positional, nil
}

// flagTokens is how many arguments the flag a spells takes: two for one whose value is the next
// argument, one for `-name=value`, a boolean flag, or a flag fs does not have, which fs.Parse
// then refuses.
func flagTokens(fs *flag.FlagSet, a string) int {
	name := strings.TrimPrefix(strings.TrimPrefix(a, "-"), "-")
	if strings.Contains(name, "=") {
		return 1
	}
	f := fs.Lookup(name)
	if f == nil {
		return 1
	}
	if b, ok := f.Value.(interface{ IsBoolFlag() bool }); ok && b.IsBoolFlag() {
		return 1
	}
	return 2
}

// resolveEndpoint reads the endpoint FILE's path: --endpoint, else paths.SerialEndpointEnv,
// the one spelling the macos-user launch also keys on when it decides to stage this client in
// its guest (macosuser.GuestClients).
func resolveEndpoint(custom string) (string, error) {
	if custom != "" {
		return custom, nil
	}
	if ep := svcendpoint.ResolveEndpoint("serial", os.Getenv(paths.SerialEndpointEnv)); ep != "" {
		return ep, nil
	}
	return "", errors.New("no endpoint")
}

// noEndpointMsg is the client's own fallback when no bridge is wired up in this jail: the
// serial pack is not selected. `yolo pack add` edits the host's user config, and run in a jail
// it prints the host-run line for the human. A loophole runs whenever its pack is selected
// and grants nothing until a grant covers the project
// (docs/reference/loophole-grants.md §4), so the steps are the pack, then the request.
func noEndpointMsg(w io.Writer) {
	fmt.Fprint(w,
		"yolo-serial: serial device access is not turned on in this jail, so nothing ran.\n"+
			"  1. On the host, the human adds it:                yolo pack add serial\n"+
			"  2. Then this project asks for the devices:        yolo request serial devices <device globs>\n"+
			"  3. On the host, in this workspace:                yolo config apply   (answer y)\n"+
			"  4. Restart the jail.\n")
}

// noEndpointOrNoGrant handles a missing endpoint: when the launch skipped the host daemon for
// zero granted kinds (LG-D2), it prints the §5 refusal and exits 64 (PD-7); otherwise the pack
// is not selected and it prints noEndpointMsg and exits 4.
func noEndpointOrNoGrant(w io.Writer) int {
	if raw := os.Getenv(noGrantEnv); raw != "" {
		fmt.Fprint(w, loopholegrant.ParseEnvRefusal(raw, defaultNoGrantRefusal).Text())
		return refusedExit
	}
	noEndpointMsg(w)
	return exitPrecondition
}

// exitPrecondition is the Goldfish exit for a refused precondition: serial access is not
// turned on, so nothing ran.
const exitPrecondition = 4

// exitRuntime is the Goldfish exit for a runtime or transport fault, such as a failed dial.
const exitRuntime = 1

func runList(args []string) int {
	fs := flag.NewFlagSet("list", flag.ContinueOnError)
	jsonFormat := fs.Bool("json", false, "Output in JSON format")
	endpoint := fs.String("endpoint", "", "Override endpoint file")
	if _, err := parseArgs(fs, args); err != nil {
		return parseExit(err)
	}

	ep, err := resolveEndpoint(*endpoint)
	if err != nil {
		return noEndpointOrNoGrant(os.Stderr)
	}

	req := map[string]any{"mode": "list"}
	if *jsonFormat {
		req["format"] = "json"
	}
	return call(ep, req)
}

func runRead(args []string) int {
	fs := flag.NewFlagSet("read", flag.ContinueOnError)
	baud := fs.Int("baud", 115200, "Baud rate")
	timeout := fs.Duration("timeout", 2*time.Second, "Read timeout duration")
	maxBytes := fs.Int("max-bytes", 65536, "Max bytes to read")
	endpoint := fs.String("endpoint", "", "Override endpoint file")
	remaining, err := parseArgs(fs, args)
	if err != nil {
		return parseExit(err)
	}
	if len(remaining) < 1 {
		fmt.Fprintln(os.Stderr, "yolo-serial read needs a device, such as /dev/ttyUSB0. Usage: yolo-serial read <device> [options]. Run `yolo-serial --help` for the options.")
		return 2
	}

	ep, err := resolveEndpoint(*endpoint)
	if err != nil {
		return noEndpointOrNoGrant(os.Stderr)
	}

	req := map[string]any{
		"mode":       "read",
		"device":     remaining[0],
		"baud":       *baud,
		"timeout_ms": int(timeout.Milliseconds()),
		"max_bytes":  *maxBytes,
	}
	return call(ep, req)
}

func runWrite(args []string) int {
	fs := flag.NewFlagSet("write", flag.ContinueOnError)
	baud := fs.Int("baud", 115200, "Baud rate")
	noNewline := fs.Bool("no-newline", false, "Do not append newline to data")
	endpoint := fs.String("endpoint", "", "Override endpoint file")
	remaining, err := parseArgs(fs, args)
	if err != nil {
		return parseExit(err)
	}
	if len(remaining) < 2 {
		fmt.Fprintln(os.Stderr, "yolo-serial write needs a device, such as /dev/ttyUSB0, and the data to send. Usage: yolo-serial write <device> <data> [options]. Run `yolo-serial --help` for the options.")
		return 2
	}

	ep, err := resolveEndpoint(*endpoint)
	if err != nil {
		return noEndpointOrNoGrant(os.Stderr)
	}

	req := map[string]any{
		"mode":           "write",
		"device":         remaining[0],
		"data":           remaining[1],
		"baud":           *baud,
		"append_newline": !*noNewline,
	}
	return call(ep, req)
}

func runMonitor(args []string) int {
	fs := flag.NewFlagSet("monitor", flag.ContinueOnError)
	baud := fs.Int("baud", 115200, "Baud rate")
	endpoint := fs.String("endpoint", "", "Override endpoint file")
	remaining, err := parseArgs(fs, args)
	if err != nil {
		return parseExit(err)
	}
	if len(remaining) < 1 {
		fmt.Fprintln(os.Stderr, "yolo-serial monitor needs a device, such as /dev/ttyUSB0. Usage: yolo-serial monitor <device> [options]. Run `yolo-serial --help` for the options.")
		return 2
	}

	ep, err := resolveEndpoint(*endpoint)
	if err != nil {
		return noEndpointOrNoGrant(os.Stderr)
	}

	req := map[string]any{
		"mode":   "monitor",
		"device": remaining[0],
		"baud":   *baud,
	}
	return call(ep, req)
}

func runPty(args []string) int {
	fs := flag.NewFlagSet("pty", flag.ContinueOnError)
	baud := fs.Int("baud", 115200, "Baud rate")
	link := fs.String("link", "", "Symlink path to create pointing to the PTY (e.g. /tmp/ttyUSB0)")
	endpoint := fs.String("endpoint", "", "Override endpoint file")
	remaining, err := parseArgs(fs, args)
	if err != nil {
		return parseExit(err)
	}
	if len(remaining) < 1 {
		fmt.Fprintln(os.Stderr, "yolo-serial pty needs a device, such as /dev/ttyUSB0. Usage: yolo-serial pty <device> [--link PATH] [--baud RATE]. Run `yolo-serial --help` for the options.")
		return 2
	}

	device := remaining[0]
	ep, err := resolveEndpoint(*endpoint)
	if err != nil {
		return noEndpointOrNoGrant(os.Stderr)
	}

	masterFile, slavePath, err := openPty()
	if err != nil {
		fmt.Fprintf(os.Stderr, "yolo-serial: cannot allocate virtual PTY: %v\n", err)
		return 1
	}
	defer masterFile.Close()

	if *link != "" {
		_ = os.Remove(*link)
		if err := os.Symlink(slavePath, *link); err != nil {
			fmt.Fprintf(os.Stderr, "yolo-serial: warning: could not create the link %s (%v). Point your serial tool at %s instead.\n", *link, err, slavePath)
		} else {
			defer os.Remove(*link)
		}
	}

	fmt.Println("=== YOLO Jail Serial PTY Bridge Active ===")
	fmt.Printf("Host Device:  %s (%d baud)\n", device, *baud)
	fmt.Printf("Virtual PTY:  %s\n", slavePath)
	if *link != "" {
		fmt.Printf("Symlink:      %s -> %s\n", *link, slavePath)
		fmt.Printf("\nPoint serial tools (minicom, esptool, screen, etc.) to:\n  %s\n\n", *link)
	} else {
		fmt.Printf("\nPoint serial tools (minicom, esptool, screen, etc.) to:\n  %s\n\n", slavePath)
	}
	fmt.Println("Press Ctrl+C to disconnect.")

	conn, err := svcendpoint.Dial(ep, dialTimeout)
	if err != nil {
		fmt.Fprint(os.Stderr, dialFailureMsg(ep, err))
		return exitRuntime
	}
	defer conn.Close()

	req := map[string]any{"mode": "monitor", "device": device, "baud": *baud}
	body, _ := json.Marshal(req)
	if err := frameproto.WriteRequest(conn, body); err != nil {
		fmt.Fprint(os.Stderr, unansweredMsg(ep, false))
		return 1
	}

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	stopCh := make(chan struct{})

	go func() {
		<-sigCh
		close(stopCh)
		conn.Close()
		masterFile.Close()
	}()

	// Pump PTY master -> loopback-TLS connection
	go func() {
		buf := make([]byte, 1024)
		for {
			select {
			case <-stopCh:
				return
			default:
			}
			n, err := masterFile.Read(buf)
			if n > 0 {
				_, _ = frameproto.WriteFrame(conn, frameproto.StreamStdout, buf[:n])
			}
			if err != nil {
				return
			}
		}
	}()

	// Read frames from loopback-TLS connection -> PTY master. The session ends with the
	// bridge's exit frame, whose code is this command's, or with Ctrl+C. A stream that ends
	// any other way is the dead bridge call() names (unansweredMsg); this loop used to read
	// both of those, and a device the bridge refused, as success.
	answered := false
	for {
		f, err := frameproto.ReadFrame(conn)
		if err != nil {
			select {
			case <-stopCh:
				return 0 // Ctrl+C closed the connection
			default:
			}
			fmt.Fprint(os.Stderr, unansweredMsg(ep, answered))
			return 1
		}
		answered = true
		switch f.StreamID {
		case frameproto.StreamStdout:
			_, _ = masterFile.Write(f.Payload)
		case frameproto.StreamStderr:
			os.Stderr.Write(f.Payload)
		case frameproto.StreamExit:
			if rc, err := frameproto.ExitCode(f.Payload); err == nil {
				return rc
			}
			return 0
		}
	}
}

// dialFailureMsg attributes a failed dial of the serial bridge's endpoint and names the
// next step after each fault, which for every one of them is a relaunch that republishes
// the endpoint. Each used to stop at the fault, leaving the reader to work the fix out
// (docs/reference/happy-path-principle.md, rule 1). The wording follows yolo-ps, the
// sibling client of the same transport.
//
// The endpoint's PATH is named and its CONTENTS never are: that file carries this
// jail's bearer token, and a diagnostic is not a place for it.
func dialFailureMsg(endpointPath string, err error) string {
	switch {
	case errors.Is(err, svcendpoint.ErrEndpointMissing):
		return fmt.Sprintf("yolo-serial: the serial service never started for this jail "+
			"(%s does not exist). Restart the jail.\n", endpointPath)
	case errors.Is(err, svcendpoint.ErrEndpointMalformed):
		return fmt.Sprintf("yolo-serial: %s is incomplete. Restart the jail to rewrite it.\n", endpointPath)
	case errors.Is(err, svcendpoint.ErrAuthRejected):
		return fmt.Sprintf("yolo-serial: the serial service on the host did not accept this jail's key, "+
			"because the key in %s is out of date. Restart the jail to get a new one.\n",
			endpointPath)
	default:
		return fmt.Sprintf("yolo-serial: cannot connect to the serial service at %s (%v). "+
			"Restart the jail.\n", endpointPath, err)
	}
}

// unansweredMsg attributes a connection that AUTHENTICATED and then hung up before the
// bridge's exit frame. The serial loophole is `publishes: "socket"`: yolo's front owns
// the listener and the bridge is upstream of it, so a bridge that crashed or was killed
// on the host does not fail the dial. The front authenticates the jail from a valid
// endpoint file, cannot reach the bridge, and hangs up, so the request write fails or
// the stream ends early.
//
// Both used to be wrong in different ways: a failed write printed the bare socket
// error, and an early end of stream was read as success, so `yolo-serial list` against
// a dead bridge printed nothing and exited 0. The bridge always ends a session with an
// exit frame (hostservice's handleOne sends Exit(0) when a handler does not), so a
// stream that ends without one is this fault and nothing else.
func unansweredMsg(endpointPath string, partial bool) string {
	what := "never answered"
	if partial {
		what = "stopped answering partway through"
	}
	return fmt.Sprintf("yolo-serial: the serial service on the host %s. It has stopped. "+
		"Restart the jail. The host's ~/.local/share/yolo-jail/logs/host-service-serial.log "+
		"says why it stopped. The connection details are in %s.\n", what, endpointPath)
}

func call(endpointPath string, request map[string]any) int {
	conn, err := svcendpoint.Dial(endpointPath, dialTimeout)
	if err != nil {
		fmt.Fprint(os.Stderr, dialFailureMsg(endpointPath, err))
		return exitRuntime
	}
	defer conn.Close()

	body, _ := json.Marshal(request)
	if err := frameproto.WriteRequest(conn, body); err != nil {
		fmt.Fprint(os.Stderr, unansweredMsg(endpointPath, false))
		return 1
	}

	answered := false
	for {
		f, err := frameproto.ReadFrame(conn)
		if err != nil {
			fmt.Fprint(os.Stderr, unansweredMsg(endpointPath, answered))
			return 1 // the stream ended before the bridge's exit frame
		}
		answered = true
		switch f.StreamID {
		case frameproto.StreamStdout:
			os.Stdout.Write(f.Payload)
		case frameproto.StreamStderr:
			os.Stderr.Write(f.Payload)
		case frameproto.StreamExit:
			if rc, err := frameproto.ExitCode(f.Payload); err == nil {
				return rc
			}
			return 0
		}
	}
}
