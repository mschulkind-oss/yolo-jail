package cli

// hostruncheck.go is `yolo host-run check`: the zero-side-effect verdict on one paste line
// (internal/hostcmdcheck). It runs nothing, writes nothing and creates no mailbox. The in-jail
// bare `yolo host-run` and the no-broker branch of `yolo access` read the same engine.
//
// Exit codes (Goldfish): 0 allow, 4 ask/deny/blocked, 2 usage or a line that fails the rune
// check, 1 internal fault. The verdict goes to stdout (human or --json); usage goes to stderr.

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/hostcmdcheck"
	"github.com/mschulkind-oss/yolo-jail/internal/hostrun"
)

const hostRunCheckUsage = `Usage: yolo host-run check [--json|--format json] [-C DIR] [--name LABEL] -- COMMAND [ARG...]

Say whether COMMAND would be routed in-jail, needs a human to run it on the host, or is refused.
Runs nothing, writes nothing. Exit 0 allow, 4 ask/deny, 2 usage, 1 internal fault.`

// hostRunCheckTimeout bounds the collection of the snapshot (the broker probe is off here).
const hostRunCheckTimeout = 5 * time.Second

// hostRunVerdict evaluates one parsed line against this process's environment.
func hostRunVerdict(l hostrun.Line) hostcmdcheck.CheckResult {
	ctx, cancel := context.WithTimeout(context.Background(), hostRunCheckTimeout)
	defer cancel()
	snap, pred := hostcmdcheck.CollectSnapshot(ctx, hostcmdcheck.CollectInput{Argv: l.Argv, Getenv: os.Getenv})
	return hostcmdcheck.Evaluate(l, snap, pred)
}

// hostRunCheck is `yolo host-run check ARGS`.
func hostRunCheck(args []string) int {
	jsonMode := false
	var pre []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--":
			pre = append(pre, args[i:]...)
			i = len(args)
		case a == "--json":
			jsonMode = true
		case a == "--format" || strings.HasPrefix(a, "--format="):
			val := strings.TrimPrefix(a, "--format=")
			if a == "--format" {
				if i+1 >= len(args) {
					fmt.Fprintf(os.Stderr, "yolo host-run check: --format needs a value (json)\n%s\n", hostRunCheckUsage)
					return 2
				}
				i++
				val = args[i]
			}
			if val != "json" {
				fmt.Fprintf(os.Stderr, "yolo host-run check: --format %q is not supported; use --format json\n", val)
				return 2
			}
			jsonMode = true
		default:
			pre = append(pre, a)
		}
	}
	l, err := hostrun.ParseHostArgs(pre)
	if err == nil {
		err = hostrun.CheckLine(l)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "yolo host-run check: %v\n", err)
		return 2
	}
	return writeHostRunVerdict(os.Stdout, hostRunVerdict(l), jsonMode)
}

// writeHostRunVerdict prints r to w and returns its Goldfish exit code.
func writeHostRunVerdict(w io.Writer, r hostcmdcheck.CheckResult, jsonMode bool) int {
	env := hostcmdcheck.ProjectEnvelope(r)
	if jsonMode {
		if err := env.Render(w, true); err != nil {
			fmt.Fprintf(os.Stderr, "yolo host-run check: %v\n", err)
			return 1
		}
		return env.ExitCode()
	}
	fmt.Fprint(w, hostcmdcheck.RenderHuman(r, hostcmdcheck.StyleCheck))
	return env.ExitCode()
}

// hostRunRefuseJSONFlags refuses --json and --format on the bare host form, before anything else:
// the bare form's terminal carries the command's output, not a verdict. Only the check verb
// takes them. It reports whether it refused.
func hostRunRefuseJSONFlags(args []string) bool {
	for _, a := range args {
		if a == "--" {
			return false
		}
		if a == "--json" || a == "--format" || strings.HasPrefix(a, "--format=") {
			hostRunSay("%s is for `yolo host-run check` only; nothing ran. Run `yolo host-run check %s -- COMMAND` for a verdict.", a, a)
			return true
		}
	}
	return false
}
