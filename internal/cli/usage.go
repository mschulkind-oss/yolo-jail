package cli

import (
	"fmt"
	"io"
	"os"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/oauthbroker"
	"github.com/mschulkind-oss/yolo-jail/internal/openaiauthdaemon"
)

const usageCmdUsage = `Usage: yolo usage <claude|codex|agy>
       yolo usage --help

Print live account subscription quota JSON for a supported provider. Inside a
jail, claude and codex query the host auth broker caches; on the host, they
query the host broker cache directly. agy invokes agy usage --json.

Subcommands:
  claude              Print Anthropic/Claude subscription usage JSON.
  codex               Print OpenAI/Codex subscription usage JSON.
  agy                 Print Antigravity (AGY) quota usage JSON (agy usage --json).

Flags:
  -h, --help          Show this help and exit.

Examples:
  yolo usage codex
  yolo usage claude
  yolo usage agy
`

func runUsageCmd(args []string) int {
	if answerHelp("usage", args, os.Stdout) {
		return 0
	}
	return runUsageWith(args[1:], config.InJail(), os.Getenv, os.Stdout, os.Stderr)
}

func runUsageWith(
	args []string,
	inJail bool,
	getenv func(string) string,
	stdout, stderr io.Writer,
) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usageCmdUsage)
		return 2
	}
	if args[0] == "--help" || args[0] == "-h" {
		fmt.Fprint(stdout, usageCmdUsage)
		return 0
	}
	switch args[0] {
	case "claude":
		if inJail {
			return runClaudeUsage(args[1:], getenv, stdout, stderr)
		}
		oauthbroker.ConfigureStore()
		return oauthbroker.RunHostUsage(args[1:], false, stdout, stderr)
	case "codex":
		if inJail {
			return runCodexUsage(args[1:], getenv, stdout, stderr)
		}
		return openaiauthdaemon.RunHostUsage(args[1:], false, stdout, stderr)
	case "agy":
		return runAgyUsage(args[1:], stdout, stderr)
	default:
		fmt.Fprintf(stderr, "yolo usage: unknown provider %q (want claude, codex, or agy)\n%s", args[0], usageCmdUsage)
		return 2
	}
}
