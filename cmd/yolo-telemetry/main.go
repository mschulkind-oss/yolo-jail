// Command yolo-telemetry is the in-jail client for the cgroup-bound
// self-profiling `telemetry` loophole (YOLO-JAIL-26, Scope A).
//
// It sends requests over the framework's loopback-TLS transport
// ($YOLO_SERVICE_TELEMETRY_ENDPOINT) and never accepts or forwards any
// caller-supplied cgroup or container targeting arguments; the host daemon
// derives the jail's cgroup identity strictly from its host-private launch input.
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

const dialTimeout = 30 * time.Second

const (
	exitPrecondition = 4
	exitRuntime      = 1
)

var (
	inertEnv   = paths.LoopholeInertEnv("telemetry")
	noGrantEnv = paths.LoopholeNoGrantEnv("telemetry")
)

var defaultNoGrantRefusal = loopholegrant.Refusal{
	Client: "yolo-telemetry",
	Pack:   "telemetry",
	Access: "read this jail's own cgroup telemetry and run bounded self-profiles",
	Kind:   "self",
}

const noEndpointMsg = "yolo-telemetry: cgroup self-profiling telemetry is not turned on in this jail, so nothing ran.\n" +
	"  1. On the host, the human adds it:            yolo pack add telemetry\n" +
	"  2. Then this project asks to profile itself:  yolo request telemetry self\n" +
	"  3. On the host, in this workspace:            yolo config apply   (answer y)\n" +
	"  4. Restart the jail.\n"

const usageText = `yolo-telemetry — Cgroup-bound self-profiling telemetry for this jail.

Usage:
  yolo-telemetry metrics [--tail N] [--endpoint PATH]
  yolo-telemetry probe [--duration-ms N] [--freq N] [--top N] [--endpoint PATH]
  yolo-telemetry --docs [overview|exit-codes|reference] [--reference] [--json]

Subcommands:
  metrics   Stream recent hurld/v1 snapshots filtered strictly to this jail's cgroup (default).
  probe     Run a bounded hurld-deep-probe/v1 stack profile on this jail's cgroup.

Probe caps (enforced host-side):
  --duration-ms   1..10000 (default 3000)
  --freq          1..499   (default 499)
  --top           1..15    (default 15)

Exit codes: 0 ok, 1 runtime/daemon fault, 2 usage error, 4 telemetry not turned on,
64 a grant refused the request, 127 hurld/yeet unavailable on host.
`

var doc = companiondocs.Doc{
	DocsCmd: "yolo-telemetry --docs",
	Name:    "yolo-telemetry",
	Summary: "read this jail's own cgroup telemetry and run bounded self-profiles",
	Usage: []string{
		"yolo-telemetry metrics [--tail N] [--endpoint PATH]",
		"yolo-telemetry probe [--duration-ms N] [--freq N] [--top N] [--endpoint PATH]",
		"yolo-telemetry --docs [overview|exit-codes|reference] [--reference] [--json]",
	},
	Flags: []companiondocs.Flag{
		{Name: "--tail N", Description: "number of recent hurld/v1 snapshots to return (1..500, default 20)"},
		{Name: "--duration-ms N", Description: "deep probe duration in ms (1..10000, default 3000)"},
		{Name: "--freq N", Description: "deep probe sampling frequency in Hz (1..499, default 499)"},
		{Name: "--top N", Description: "number of top symbolized stacks (1..15, default 15)"},
		{Name: "--endpoint PATH", Description: "override the endpoint file (default $YOLO_SERVICE_TELEMETRY_ENDPOINT)"},
	},
	Examples: []string{
		"yolo-telemetry metrics --tail 10",
		"yolo-telemetry probe --duration-ms 3000 --freq 499 --top 15",
	},
	ExitCodes: append(companiondocs.StandardExits(),
		companiondocs.ExitCode{Code: loopholegrant.RefusedExit, Meaning: "a grant refused the request (loophole protocol; the message names the next step)"},
		companiondocs.ExitCode{Code: 127, Meaning: "hurld or yeet is unavailable on the host"},
	),
}

func main() {
	os.Exit(runArgs(os.Args[1:]))
}

func runArgs(args []string) int {
	if len(args) > 0 && args[0] == "--docs" {
		if err := companiondocs.Render(os.Stdout, doc, companiondocs.Topic(args[1:]), companiondocs.WantsJSON(args)); err != nil {
			fmt.Fprintln(os.Stderr, "yolo-telemetry:", err)
			return 2
		}
		return 0
	}

	op := "metrics"
	rest := args
	if len(args) > 0 {
		switch args[0] {
		case "-h", "--help", "help":
			fmt.Fprint(os.Stdout, usageText)
			return 0
		case "metrics", "probe":
			op = args[0]
			rest = args[1:]
		default:
			if args[0] != "" && args[0][0] != '-' {
				fmt.Fprintf(os.Stderr, "yolo-telemetry: unknown subcommand %q (want \"metrics\" or \"probe\")\n", args[0])
				return 2
			}
		}
	}

	fs := flag.NewFlagSet("yolo-telemetry "+op, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	endpoint := fs.String("endpoint", "", "Override endpoint file")
	tail := fs.Int("tail", 0, "Number of recent snapshots")
	durationMS := fs.Int("duration-ms", 0, "Probe duration in ms")
	freq := fs.Int("freq", 0, "Probe frequency in Hz")
	top := fs.Int("top", 0, "Top stack count")
	if err := fs.Parse(rest); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprint(os.Stdout, usageText)
			return 0
		}
		fmt.Fprintf(os.Stderr, "yolo-telemetry: %v\n", err)
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "yolo-telemetry: unexpected positional arguments: %v\n", fs.Args())
		return 2
	}

	if reason := os.Getenv(inertEnv); reason != "" {
		fmt.Fprint(os.Stderr, loopholegrant.Refusal{Client: "yolo-telemetry", Pack: "telemetry", Inert: reason}.Text())
		return loopholegrant.RefusedExit
	}

	ep := *endpoint
	if ep == "" {
		ep = svcendpoint.ResolveEndpoint("telemetry", os.Getenv(paths.ServiceEnvVarPrefix+"TELEMETRY"+paths.ServiceEnvVarSuffix))
	}
	if ep == "" {
		if raw := os.Getenv(noGrantEnv); raw != "" {
			fmt.Fprint(os.Stderr, loopholegrant.ParseEnvRefusal(raw, defaultNoGrantRefusal).Text())
			return loopholegrant.RefusedExit
		}
		fmt.Fprint(os.Stderr, noEndpointMsg)
		return exitPrecondition
	}

	req := buildRequest(op, *tail, *durationMS, *freq, *top)
	return call(ep, req)
}

func buildRequest(op string, tail, durationMS, freq, top int) map[string]any {
	req := map[string]any{"op": op}
	if op == "metrics" && tail != 0 {
		req["tail"] = tail
	}
	if op == "probe" {
		if durationMS != 0 {
			req["duration_ms"] = durationMS
		}
		if freq != 0 {
			req["freq"] = freq
		}
		if top != 0 {
			req["top"] = top
		}
	}
	return req
}

func call(endpointPath string, req map[string]any) int {
	conn, err := svcendpoint.Dial(endpointPath, dialTimeout)
	if err != nil {
		fmt.Fprintf(os.Stderr, "yolo-telemetry: failed to reach host telemetry service (%s): %v\n", endpointPath, err)
		return exitRuntime
	}
	defer conn.Close()

	body, _ := json.Marshal(req)
	if err := frameproto.WriteRequest(conn, body); err != nil {
		fmt.Fprintf(os.Stderr, "yolo-telemetry: failed to send request: %v\n", err)
		return exitRuntime
	}

	var exitCode int
	gotExit := false
	for {
		f, err := frameproto.ReadFrame(conn)
		if err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				if !gotExit {
					fmt.Fprintf(os.Stderr, "yolo-telemetry: host telemetry service (%s) closed without answering\n", endpointPath)
					return exitRuntime
				}
				return exitCode
			}
			fmt.Fprintf(os.Stderr, "yolo-telemetry: stream error: %v\n", err)
			return exitRuntime
		}
		switch f.StreamID {
		case frameproto.StreamStdout:
			_, _ = os.Stdout.Write(f.Payload)
		case frameproto.StreamStderr:
			_, _ = os.Stderr.Write(f.Payload)
		case frameproto.StreamExit:
			rc, err := frameproto.ExitCode(f.Payload)
			if err != nil {
				return exitRuntime
			}
			exitCode = rc
			gotExit = true
			return exitCode
		}
	}
}
