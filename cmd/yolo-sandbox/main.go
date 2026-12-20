// Command yolo-sandbox runs a command inside an isolated empty-directory
// Linux user+mount namespace so blind A/B agent trials or tool runs see only
// --workdir at /workspace and explicit --ro/--rw mounts.
package main

import (
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/sandbox"
)

type stringList []string

func (l *stringList) String() string { return strings.Join(*l, ",") }
func (l *stringList) Set(v string) error {
	*l = append(*l, v)
	return nil
}

const usageText = `yolo-sandbox — Run a command in an isolated empty-directory sub-sandbox.

Usage: yolo-sandbox --workdir DIR [OPTIONS] -- COMMAND [ARGS...]

Options:
  --workdir DIR       Directory bound read-write at /workspace (required, created if absent)
  --ro SRC:DST        Read-only bind mount from SRC to absolute DST inside the sandbox (repeatable)
  --rw SRC:DST        Read-write bind mount from SRC to absolute DST inside the sandbox (repeatable)
  --home-mode MODE    $HOME isolation: empty, auth-only (default), or inherit
  --net MODE          Network namespace: inherit (default) or none
  --env-keep VAR      Keep VAR even if scrubbed by default or --env-clear (repeatable)
  --env-clear         Start with a minimal environment (PATH, TERM, LANG, LC_ALL, USER, certs)
  --transcripts-dir   Durable root directory for persisted agent transcripts (default: $YOLO_DURABLE_DIR/sandbox-sessions or ~/.local/share/yolo-jail/sandbox-sessions)
  -h, --help          Show this help

Examples:
  yolo-sandbox --workdir /workspace/.yolo/durable/trial-a \
    --ro /workspace/refs/chair.jpg:/inputs/chair.jpg \
    -- pi -p "Model the chair in /inputs/chair.jpg into /workspace/chair.blend"
`

func main() {
	if sandbox.IsChild() {
		if err := sandbox.RunChild(); err != nil {
			fmt.Fprintf(os.Stderr, "yolo-sandbox: %v\n", err)
			os.Exit(1)
		}
		return
	}

	fs := flag.NewFlagSet("yolo-sandbox", flag.ContinueOnError)
	fs.Usage = func() { fmt.Fprint(os.Stderr, usageText) }

	workdir := fs.String("workdir", "", "directory bound at /workspace")
	homeMode := fs.String("home-mode", "auth-only", "home mode: empty, auth-only, or inherit")
	netMode := fs.String("net", "inherit", "network mode: inherit or none")
	envClear := fs.Bool("env-clear", false, "minimal environment")
	transcriptsDir := fs.String("transcripts-dir", "", "durable root directory for persisted agent transcripts")
	var roSpecs, rwSpecs, envKeep stringList
	fs.Var(&roSpecs, "ro", "read-only bind mount SRC:DST")
	fs.Var(&rwSpecs, "rw", "read-write bind mount SRC:DST")
	fs.Var(&envKeep, "env-keep", "environment variable to preserve")

	if err := fs.Parse(os.Args[1:]); err != nil {
		if err == flag.ErrHelp {
			os.Exit(0)
		}
		os.Exit(2)
	}

	args := fs.Args()
	if len(args) > 0 && args[0] == "--" {
		args = args[1:]
	}
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "yolo-sandbox: command is required (pass `-- COMMAND [ARGS...]`)")
		os.Exit(2)
	}

	cfg := sandbox.Config{
		Workdir:        *workdir,
		HomeMode:       *homeMode,
		NetMode:        *netMode,
		EnvKeep:        envKeep,
		EnvClear:       *envClear,
		TranscriptsDir: *transcriptsDir,
		Command:        args,
	}
	for _, raw := range roSpecs {
		m, err := sandbox.ParseBindSpec(raw)
		if err != nil {
			fmt.Fprintf(os.Stderr, "yolo-sandbox: %v\n", err)
			os.Exit(2)
		}
		cfg.RO = append(cfg.RO, m)
	}
	for _, raw := range rwSpecs {
		m, err := sandbox.ParseBindSpec(raw)
		if err != nil {
			fmt.Fprintf(os.Stderr, "yolo-sandbox: %v\n", err)
			os.Exit(2)
		}
		cfg.RW = append(cfg.RW, m)
	}

	code, err := sandbox.Run(cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "yolo-sandbox: %v\n", err)
		os.Exit(code)
	}
	os.Exit(code)
}
