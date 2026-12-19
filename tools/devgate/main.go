package main

import (
	"fmt"
	"os"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: devgate <packages|leak-gate|done|affected|fuzz|shard|integration-shards> [args...]")
		os.Exit(2)
	}
	sub := os.Args[1]
	args := os.Args[2:]
	var code int
	switch sub {
	case "packages":
		code = runPackagesCmd(args, os.Stdout, os.Stderr)
	case "leak-gate":
		code = runLeakGateCmd(args, os.Stdout, os.Stderr)
	case "done":
		code = runDoneCmd(args, os.Stdout, os.Stderr)
	case "affected":
		code = runAffectedCmd(args, os.Stdout, os.Stderr)
	case "fuzz":
		code = runFuzzCmd(args, os.Stdout, os.Stderr)
	case "shard":
		code = runShardCmd(args, os.Stdin, os.Stdout, os.Stderr)
	case "integration-shards":
		code = runIntegrationShardsCmd(args, os.Stdout, os.Stderr)
	default:
		fmt.Fprintf(os.Stderr, "devgate: unknown subcommand %q\n", sub)
		code = 2
	}
	os.Exit(code)
}
