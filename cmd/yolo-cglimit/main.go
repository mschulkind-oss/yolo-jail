// Command yolo-cglimit is the in-jail client for the cgroup-delegate loophole:
// it asks the host-side delegate to create a child cgroup with the requested
// limits, move THIS process into it, and then execs the user's command.
//
// It replaces the stdlib-only Python script internal/entrypoint/scripts.go used
// to generate into ~/.local/bin. Two implementations of one client is the drift
// the transport unification exists to end (docs/reference/loophole-transport.md
// §7.4 / §8.4), and a Go client is the only kind that can dial the framework's
// transport at all — a second TLS+token implementation in generated Python is
// explicitly not an option.
//
// EXEC, NOT SPAWN. The daemon moves the CALLER into the job cgroup by the PID
// it read off the connection, so this process must hand its PID to the user's
// command rather than fork one. syscall.Exec keeps the PID; exec.Command would
// place the limits on a process that immediately exits.
//
// PARITY IS THE CONTRACT for this step: same socket path, same newline-JSON
// request, same messages, same exit codes as the script it replaces — with one
// deliberate exception, the no-socket message, whose old wording had gone false
// (noDelegateMsg says why).
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"strconv"
	"syscall"

	"github.com/mschulkind-oss/yolo-jail/internal/companiondocs"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// usage is the help text, byte-for-byte the retired script's module docstring.
// `--help` printed it verbatim and the integration suite greps it for "--cpu",
// so it is part of the parity surface, not decoration.
const usage = `yolo-cglimit — Run a command under cgroup v2 resource limits.

Usage: yolo-cglimit [OPTIONS] -- COMMAND [ARGS...]
       yolo-cglimit --name NAME --join PID [OPTIONS]

Options:
  --cpu PCT       CPU limit as percentage of ALL CPUs (e.g. 75 = 75% of total)
  --memory LIMIT  Memory limit (e.g. 512m, 2g, 1073741824)
  --pids LIMIT    Max number of processes
  --weight N      Relative CPU share, 1-10000 (the kernel's cpu.weight; 100 is
                  the default). Not a limit: it only matters while processes
                  compete for CPU, and never holds work back on an idle machine.
  --name NAME     Cgroup name (default: auto-generated from PID). A second
                  command with the same NAME joins the same group; a later
                  --weight (or other limit) for that NAME replaces the earlier one.
  --join PID      Move the already running process PID (a PID in this jail)
                  into the group NAME instead of running a command. The host
                  refuses a process that is not inside this jail.

Examples:
  yolo-cglimit --cpu 75 -- python train.py           # 75% of all CPUs
  yolo-cglimit --cpu 50 --memory 2g -- make -j8      # 50% CPU + 2GB RAM
  yolo-cglimit --pids 100 -- ./fork-heavy-script.sh  # Max 100 processes
  yolo-cglimit --weight 800 --name gates -- make test    # share 8x the default
  yolo-cglimit --weight 800 --name gates --join 4321     # move a running process

The kernel enforces these limits, so the command cannot go over them.

Exit codes: 0 ok, 1 runtime fault, 2 usage error, 4 resource limits not turned on.
More: yolo-cglimit --docs   (also --docs reference, --docs --json)
`

// cgdSocket is the delegate's in-jail socket path. The retired script hardcoded
// the literal; this composes it from internal/paths, which is where the
// producer/consumer contract for the name is documented (a refactor once left
// the two spellings apart and silently disabled the delegate in every jail).
var cgdSocket = paths.JailHostServicesDir + "/" + paths.CgdSocketName

// noDelegateMsg is what a jail with no delegate socket hears, and it is the one
// message here that deliberately LEFT the retired script's wording. That said the
// yolo CLI runs the delegate "automatically", which stopped being true on
// 2026-08-18, when the delegate became an opt-in loophole shipped by the
// `cgroup-delegate` pack (docs/reference/loophole-system.md OQ-A4): its reader had
// already launched with the yolo CLI and was left with nothing to do. It names the
// command that selects the pack instead (docs/reference/happy-path-principle.md, rule 1):
// a loophole runs whenever its pack is selected, and this one grants nothing a grant could
// gate (docs/reference/loophole-grants.md §4.3). The pack and the loophole share the
// name, which TestTheNamedPackShipsTheDelegate checks against the shipped pack.
const noDelegateMsg = "Error: resource limits are not turned on in this jail.\n" +
	"On the host, add the pack that turns them on:\n" +
	"  yolo pack add " + paths.BuiltinCgroupLoopholeName + "\n" +
	"Then restart the jail. This works only on a Linux host with cgroup v2.\n" +
	"If the pack is already added, the jail's launch output says why it did not start.\n"

// exitPrecondition is the Goldfish exit for a refused precondition: the delegate loophole is
// not turned on, so nothing ran.
const exitPrecondition = 4

// doc is the self-description behind --docs.
var doc = companiondocs.Doc{
	DocsCmd: "yolo-cglimit --docs",
	Name:    "yolo-cglimit",
	Summary: "run a command, or a running process, under cgroup v2 resource limits",
	Usage: []string{
		"yolo-cglimit [OPTIONS] -- COMMAND [ARGS...]",
		"yolo-cglimit --name NAME --join PID [OPTIONS]",
		"yolo-cglimit --docs [overview|exit-codes|reference] [--reference] [--json]",
	},
	Flags: []companiondocs.Flag{
		{Name: "--cpu PCT", Description: "CPU limit as a percentage of all CPUs"},
		{Name: "--memory LIMIT", Description: "memory limit (512m, 2g, bytes)"},
		{Name: "--pids LIMIT", Description: "maximum number of processes"},
		{Name: "--weight N", Description: "relative CPU share, 1-10000"},
		{Name: "--name NAME", Description: "cgroup name; a second command with the same NAME joins it"},
		{Name: "--join PID", Description: "move a running process into group NAME instead of running a command"},
		{Name: "--docs [TOPIC]", Description: "print this reference; with --json, as JSON"},
	},
	Examples: []string{
		"yolo-cglimit --cpu 75 -- python train.py",
		"yolo-cglimit --cpu 50 --memory 2g -- make -j8",
		"yolo-cglimit --weight 800 --name gates --join 4321",
	},
	ExitCodes: companiondocs.StandardExits(),
	Notes:     []string{"Without the cgroup-delegate pack nothing runs and the exit is 4; the message names the command that turns it on."},
}

// minWeight and maxWeight are the kernel's cpu.weight range. The daemon checks
// them again: this copy only gives the answer before a socket is opened.
const (
	minWeight = 1
	maxWeight = 10000
)

// options is the parsed command line.
type options struct {
	cpuPct  *int
	memory  *string
	pids    *int
	weight  *int
	join    *int
	name    string
	command []string
}

// request is the wire request. The field set and their names are frozen: the
// daemon (internal/cgd) reads exactly these, and `omitempty` on the pointers
// reproduces Python's "only set the key when the flag was given" — a present
// key with a zero value is NOT the same request (cgd range-checks 0 and errors).
type request struct {
	Op     string  `json:"op"`
	Name   string  `json:"name"`
	CPUPct *int    `json:"cpu_pct,omitempty"`
	Memory *string `json:"memory,omitempty"`
	Pids   *int    `json:"pids,omitempty"`
	Weight *int    `json:"weight,omitempty"`
}

func main() {
	code, command := run(os.Args[1:], os.Stdout, os.Stderr)
	if command != nil {
		code = execCommand(command, os.Stderr)
	}
	os.Exit(code)
}

// run is main's testable body: argv in, streams out, and either an exit code or
// the command to exec.
//
// The exec is main's job, not run's, and the split is deliberate rather than a
// testing convenience: everything run does is reversible, and the exec is the
// one step that ends this process. Returning the argv makes "the delegate said
// yes" an assertable outcome instead of something only observable by watching a
// process disappear.
func run(args []string, stdout, stderr io.Writer) (int, []string) {
	opts, code, done := parseArgs(args, stdout, stderr)
	if done {
		return code, nil
	}

	if opts.join != nil {
		return runJoin(opts, stdout, stderr)
	}

	// ORDER IS PARITY: the retired script checked for a command BEFORE it
	// checked for the socket, so `yolo-cglimit --cpu 50` in a jail with no
	// delegate reports the usage error, not the unavailability one.
	if len(opts.command) == 0 {
		fmt.Fprintln(stderr, "Error: no command specified. Usage: yolo-cglimit [OPTIONS] -- COMMAND")
		return 2, nil
	}
	if _, err := os.Stat(cgdSocket); err != nil {
		fmt.Fprint(stderr, noDelegateMsg)
		return exitPrecondition, nil
	}

	name := opts.name
	if name == "" {
		name = "job-" + strconv.Itoa(os.Getpid())
	}
	req := request{Op: "create_and_join", Name: name, CPUPct: opts.cpuPct, Memory: opts.memory, Pids: opts.pids, Weight: opts.weight}

	resp, err := sendRequest(cgdSocket, req, -1)
	if err != nil {
		fmt.Fprintf(stderr, "Error: cannot reach the host's resource-limit service (%v). Restart the jail.\n", err)
		return 1, nil
	}
	if !truthy(resp["ok"]) {
		msg := "unknown error"
		if s, ok := resp["error"].(string); ok {
			msg = s
		}
		fmt.Fprintf(stderr, "Error: %s\n", msg)
		return 1, nil
	}
	for _, w := range warnings(resp) {
		fmt.Fprintf(stderr, "Warning: %s\n", w)
	}

	// We are already in the cgroup — the daemon moved us there by the PID it
	// read off the connection. The exec is the caller's, so the limits land on
	// the command with this PID intact.
	return 0, opts.command
}

// runJoin moves an already running process into the named group. The target is
// sent as a PIDFD, never as a number: the PID this jail knows is meaningless in
// the host's pid namespace, and the daemon must read, from the kernel, which
// host process it really is before it checks that it belongs to this jail.
func runJoin(opts options, stdout, stderr io.Writer) (int, []string) {
	if opts.name == "" {
		fmt.Fprintln(stderr, "Error: --join needs --name NAME, the group to move the process into.")
		return 2, nil
	}
	if len(opts.command) != 0 {
		fmt.Fprintln(stderr, "Error: --join moves a running process and takes no COMMAND.")
		return 2, nil
	}
	if _, err := os.Stat(cgdSocket); err != nil {
		fmt.Fprint(stderr, noDelegateMsg)
		return exitPrecondition, nil
	}
	fd, err := openPidfd(*opts.join)
	if err != nil {
		fmt.Fprintf(stderr, "Error: cannot open process %d: %v\n", *opts.join, err)
		return 1, nil
	}
	defer closeFd(fd)
	req := request{Op: "join", Name: opts.name, CPUPct: opts.cpuPct, Memory: opts.memory, Pids: opts.pids, Weight: opts.weight}
	resp, err := sendRequest(cgdSocket, req, fd)
	if err != nil {
		fmt.Fprintf(stderr, "Error: cannot reach the host's resource-limit service (%v). Restart the jail.\n", err)
		return 1, nil
	}
	if !truthy(resp["ok"]) {
		msg := "unknown error"
		if s, ok := resp["error"].(string); ok {
			msg = s
		}
		fmt.Fprintf(stderr, "Error: %s\n", msg)
		return 1, nil
	}
	for _, w := range warnings(resp) {
		fmt.Fprintf(stderr, "Warning: %s\n", w)
	}
	fmt.Fprintf(stdout, "Moved process %d into cgroup %s\n", *opts.join, opts.name)
	return 0, nil
}

// parseArgs mirrors the retired script's hand-rolled loop exactly, including
// its quirks: a flag whose value is missing falls through to the unknown-option
// branch, and `--` ends parsing with everything after it as the command.
//
// done reports that run should return code immediately (help or a parse error).
func parseArgs(args []string, stdout, stderr io.Writer) (options, int, bool) {
	var o options
	for i := 0; i < len(args); {
		switch {
		case args[i] == "--cpu" && i+1 < len(args):
			n, err := strconv.Atoi(args[i+1])
			if err != nil {
				fmt.Fprintf(stderr, "Error: --cpu expects an integer, got %q\n", args[i+1])
				return o, 2, true
			}
			o.cpuPct = &n
			i += 2
		case args[i] == "--memory" && i+1 < len(args):
			v := args[i+1]
			o.memory = &v
			i += 2
		case args[i] == "--pids" && i+1 < len(args):
			n, err := strconv.Atoi(args[i+1])
			if err != nil {
				fmt.Fprintf(stderr, "Error: --pids expects an integer, got %q\n", args[i+1])
				return o, 2, true
			}
			o.pids = &n
			i += 2
		case args[i] == "--weight" && i+1 < len(args):
			n, err := strconv.Atoi(args[i+1])
			if err != nil || n < minWeight || n > maxWeight {
				fmt.Fprintf(stderr, "Error: --weight expects an integer from %d to %d (the kernel's cpu.weight range), got %q\n",
					minWeight, maxWeight, args[i+1])
				return o, 2, true
			}
			o.weight = &n
			i += 2
		case args[i] == "--join" && i+1 < len(args):
			n, err := strconv.Atoi(args[i+1])
			if err != nil || n < 2 {
				fmt.Fprintf(stderr, "Error: --join expects a process id, got %q\n", args[i+1])
				return o, 2, true
			}
			o.join = &n
			i += 2
		case args[i] == "--name" && i+1 < len(args):
			o.name = args[i+1]
			i += 2
		case args[i] == "--":
			o.command = args[i+1:]
			return o, 0, false
		case args[i] == "--docs":
			if err := companiondocs.Render(stdout, doc, companiondocs.Topic(args[i+1:]), companiondocs.WantsJSON(args)); err != nil {
				fmt.Fprintln(stderr, "Error:", err)
				return o, 2, true
			}
			return o, 0, true
		case args[i] == "-h", args[i] == "--help":
			fmt.Fprint(stdout, usage+"\n")
			return o, 0, true
		default:
			fmt.Fprintf(stderr, "Error: unknown option %s. Run `yolo-cglimit --help` for the options.\n", args[i])
			return o, 2, true
		}
	}
	return o, 0, false
}

// sendRequest performs the newline-JSON round trip: one request line, one
// response line. The 8192-byte read cap is the retired script's and is kept —
// it bounds what a compromised or wedged daemon can make this client allocate.
//
// fd, when not -1, is sent with the request line as SCM_RIGHTS ancillary data:
// the pidfd of a join's target.
func sendRequest(socket string, req request, fd int) (map[string]any, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	conn, err := net.Dial("unix", socket)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	if fd >= 0 {
		if _, _, err := conn.(*net.UnixConn).WriteMsgUnix(append(body, '\n'), syscall.UnixRights(fd), nil); err != nil {
			return nil, err
		}
	} else if _, err := conn.Write(append(body, '\n')); err != nil {
		return nil, err
	}
	line, err := readLineCapped(conn, 8192)
	if err != nil {
		return nil, err
	}
	var resp map[string]any
	if err := json.Unmarshal(line, &resp); err != nil {
		return nil, err
	}
	return resp, nil
}

// readLineCapped reads until '\n' or cap bytes, whichever comes first, and
// returns what it got. A clean EOF before any newline is not an error here —
// the JSON decode is what judges the payload, exactly as the script's was.
func readLineCapped(conn net.Conn, cap int) ([]byte, error) {
	buf := make([]byte, 0, 256)
	tmp := make([]byte, 4096)
	for len(buf) < cap {
		n, err := conn.Read(tmp)
		if n > 0 {
			buf = append(buf, tmp[:n]...)
			for _, b := range buf {
				if b == '\n' {
					return buf, nil
				}
			}
		}
		if err != nil {
			// EOF with bytes in hand is the normal end of a short response.
			if len(buf) > 0 {
				return buf, nil
			}
			return nil, err
		}
	}
	return buf, nil
}

// truthy applies Python's `if not resp.get("ok")` to a decoded JSON value:
// absent, null, false, 0 and "" are all falsy.
func truthy(v any) bool {
	switch t := v.(type) {
	case nil:
		return false
	case bool:
		return t
	case float64:
		return t != 0
	case string:
		return t != ""
	default:
		return true
	}
}

// warnings extracts resp["warnings"] as strings, ignoring anything else in the
// list — a diagnostic channel must never be the reason a limited command
// refuses to run.
func warnings(resp map[string]any) []string {
	list, ok := resp["warnings"].([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(list))
	for _, w := range list {
		if s, ok := w.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// execCommand replaces this process with command, resolving argv[0] through
// PATH the way execvp does.
//
// It returns only on failure. The retired script let a missing command surface
// as an uncaught Python traceback (exit 1); this reports it on one line and
// keeps the code.
func execCommand(command []string, stderr io.Writer) int {
	bin, err := exec.LookPath(command[0])
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			fmt.Fprintf(stderr, "Error: command not found: %s\n", command[0])
		} else {
			fmt.Fprintf(stderr, "Error: cannot execute %s: %v\n", command[0], err)
		}
		return 1
	}
	if err := syscall.Exec(bin, command, os.Environ()); err != nil {
		fmt.Fprintf(stderr, "Error: cannot execute %s: %v\n", command[0], err)
		return 1
	}
	return 0 // unreachable: a successful Exec never returns
}
