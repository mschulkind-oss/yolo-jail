package main

import (
	"fmt"
	"os"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: ci <tcb-audit|govulncheck|rerun-unacquired> [args...]")
		os.Exit(2)
	}
	sub := os.Args[1]
	args := os.Args[2:]
	var code int
	switch sub {
	case "tcb-audit":
		code = runTCBAudit(args, os.Stdout, os.Stderr)
	case "govulncheck":
		code = runGovulncheck(args, os.Stdin, os.Stdout, os.Stderr)
	case "rerun-unacquired":
		code = runRerunUnacquired(args, os.Stdout, os.Stderr)
	default:
		fmt.Fprintf(os.Stderr, "ci: unknown subcommand %q (expected tcb-audit, govulncheck, rerun-unacquired)\n", sub)
		code = 2
	}
	os.Exit(code)
}
