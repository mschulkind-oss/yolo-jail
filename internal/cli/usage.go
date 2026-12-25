package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/oauthbroker"
	"github.com/mschulkind-oss/yolo-jail/internal/openaiauthdaemon"
)

const usageCmdUsage = `Usage: yolo usage <claude|codex|agy> [--json]
       yolo usage --help

Print live account subscription quota JSON for a supported provider. Inside a
jail, claude and codex query the host auth broker caches; on the host, they
query the host broker cache directly. agy invokes agy usage --json.

Subcommands:
  claude              Print Anthropic/Claude subscription usage JSON.
  codex               Print OpenAI/Codex subscription usage JSON.
  agy                 Print Antigravity (AGY) quota usage JSON (agy usage --json).

Flags:
  --json              Emit normalized quota windows (used_percent,
                      window_seconds, reset_after_seconds, reset_at,
                      window_pace_percent, pace_delta_pts) alongside raw JSON.
  -h, --help          Show this help and exit.

Examples:
  yolo usage codex
  yolo usage codex --json
  yolo usage claude
  yolo usage agy
`

func runUsageCmd(args []string) int {
	if answerHelp("usage", args, os.Stdout) {
		return 0
	}
	return runUsageWith(args[1:], config.InJail(), os.Getenv, os.Stdout, os.Stderr)
}

type usageProviderRunner func(provider string, args []string, inJail bool, getenv func(string) string, stdout, stderr io.Writer) int

func runUsageWith(
	args []string,
	inJail bool,
	getenv func(string) string,
	stdout, stderr io.Writer,
) int {
	return runUsageWithDeps(args, inJail, getenv, time.Now, defaultUsageProviderRunner, stdout, stderr)
}

func defaultUsageProviderRunner(provider string, args []string, inJail bool, getenv func(string) string, stdout, stderr io.Writer) int {
	switch provider {
	case "claude":
		if inJail {
			return runClaudeUsage(args, getenv, stdout, stderr)
		}
		oauthbroker.ConfigureStore()
		return oauthbroker.RunHostUsage(args, false, stdout, stderr)
	case "codex":
		if inJail {
			return runCodexUsage(args, getenv, stdout, stderr)
		}
		return openaiauthdaemon.RunHostUsage(args, false, stdout, stderr)
	case "agy":
		return runAgyUsage(args, stdout, stderr)
	default:
		return 2
	}
}

func runUsageWithDeps(
	args []string,
	inJail bool,
	getenv func(string) string,
	now func() time.Time,
	runner usageProviderRunner,
	stdout, stderr io.Writer,
) int {
	var provider string
	var jsonOut bool
	var passthrough []string

	for _, a := range args {
		switch {
		case a == "--help" || a == "-h":
			fmt.Fprint(stdout, usageCmdUsage)
			return 0
		case a == "--json":
			jsonOut = true
		case strings.HasPrefix(a, "-"):
			fmt.Fprintf(stderr, "yolo usage: unknown flag %q\n%s", a, usageCmdUsage)
			return 2
		case provider == "":
			provider = a
		default:
			passthrough = append(passthrough, a)
		}
	}

	if provider == "" {
		fmt.Fprint(stderr, usageCmdUsage)
		return 2
	}
	if len(passthrough) > 0 {
		fmt.Fprintf(stderr, "yolo usage: unexpected argument %q\n%s", passthrough[0], usageCmdUsage)
		return 2
	}

	switch provider {
	case "claude", "codex", "agy":
	default:
		fmt.Fprintf(stderr, "yolo usage: unknown provider %q (want claude, codex, or agy)\n%s", provider, usageCmdUsage)
		return 2
	}

	if !jsonOut {
		return runner(provider, nil, inJail, getenv, stdout, stderr)
	}

	var buf bytes.Buffer
	rc := runner(provider, nil, inJail, getenv, &buf, stderr)
	if rc != 0 {
		return rc
	}
	norm, err := normalizeUsage(provider, bytes.TrimSpace(buf.Bytes()), now())
	if err != nil {
		fmt.Fprintf(stderr, "yolo usage: %v\n", err)
		return 1
	}
	encoded, err := json.MarshalIndent(norm, "", "  ")
	if err != nil {
		fmt.Fprintf(stderr, "yolo usage: encode normalized JSON: %v\n", err)
		return 1
	}
	encoded = append(encoded, '\n')
	if _, err := stdout.Write(encoded); err != nil {
		return 1
	}
	return 0
}
