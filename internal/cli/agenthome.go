package cli

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/mschulkind-oss/yolo-jail/internal/agenthome"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
)

func runInternalAgentHome(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] != "prepare" {
		fmt.Fprintln(stderr, "usage: yolo internal agent-home prepare --spec <json> --bucket <name> [--home <dir>] [--durable <dir>]")
		return 2
	}
	fs := flag.NewFlagSet("agent-home prepare", flag.ContinueOnError)
	fs.SetOutput(stderr)
	specJSON := fs.String("spec", "", "JSON-encoded packdecl.IsolatedHome")
	bucket := fs.String("bucket", "", "isolated home bucket name")
	homeDir := fs.String("home", "", "real jail home directory (defaults to user home)")
	durableDir := fs.String("durable", "", "durable directory (defaults to $YOLO_DURABLE_DIR)")
	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}
	if *specJSON == "" {
		fmt.Fprintln(stderr, "yolo internal agent-home prepare: --spec is required")
		return 2
	}
	if *bucket == "" {
		fmt.Fprintln(stderr, "yolo internal agent-home prepare: --bucket is required")
		return 2
	}
	var spec packdecl.IsolatedHome
	if err := json.Unmarshal([]byte(*specJSON), &spec); err != nil {
		fmt.Fprintf(stderr, "yolo internal agent-home prepare: invalid --spec JSON: %v\n", err)
		return 2
	}
	realHome := *homeDir
	if realHome == "" {
		var err error
		realHome, err = os.UserHomeDir()
		if err != nil {
			fmt.Fprintf(stderr, "yolo internal agent-home prepare: resolve home: %v\n", err)
			return 1
		}
	}
	durable := *durableDir
	if durable == "" {
		durable = os.Getenv("YOLO_DURABLE_DIR")
	}
	if durable == "" {
		durable = "/workspace/.yolo/durable"
	}
	bucketDir, err := agenthome.Prepare(realHome, durable, *bucket, spec)
	if err != nil {
		fmt.Fprintf(stderr, "yolo internal agent-home prepare: %v\n", err)
		return 1
	}
	fmt.Fprintln(stdout, bucketDir)
	return 0
}
