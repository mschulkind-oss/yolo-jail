package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os/exec"
	"strings"
)

const agyUsageHelp = `Usage: yolo internal agy-usage

Print Antigravity (AGY) account quota usage JSON by invoking agy usage --json.
Takes no arguments. Requires the agy pack / binary on PATH. Exit 0 on success;
1 if agy is unavailable, fails, or returns invalid JSON; 2 for invalid
arguments. Errors go to stderr, never stdout.
`

func runAgyUsage(args []string, stdout, stderr io.Writer) int {
	return runAgyUsageWith(args, exec.LookPath, func(bin string) ([]byte, []byte, error) {
		var outBuf, errBuf bytes.Buffer
		cmd := exec.Command(bin, "usage", "--json")
		cmd.Stdout = &outBuf
		cmd.Stderr = &errBuf
		err := cmd.Run()
		return outBuf.Bytes(), errBuf.Bytes(), err
	}, stdout, stderr)
}

func runAgyUsageWith(
	args []string,
	lookPath func(string) (string, error),
	runCmd func(string) ([]byte, []byte, error),
	stdout, stderr io.Writer,
) int {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprint(stdout, agyUsageHelp)
		return 0
	}
	if len(args) != 0 {
		fmt.Fprint(stderr, agyUsageHelp)
		return 2
	}
	bin, err := lookPath("agy")
	if err != nil {
		fmt.Fprintln(stderr, "AGY usage unavailable: select `yolo pack add agy` on the host and restart the jail, then retry.")
		return 1
	}
	out, cmdErr, err := runCmd(bin)
	if err != nil {
		detail := strings.TrimSpace(string(cmdErr))
		if detail != "" {
			fmt.Fprintf(stderr, "AGY usage failed: %s\n", detail)
		} else {
			fmt.Fprintf(stderr, "AGY usage failed: %v\n", err)
		}
		return 1
	}
	trimmed := bytes.TrimSpace(out)
	if !json.Valid(trimmed) || !bytes.HasPrefix(trimmed, []byte("{")) {
		fmt.Fprintln(stderr, "AGY usage returned malformed JSON; run `agy usage --json` to inspect.")
		return 1
	}
	if _, err := stdout.Write(trimmed); err != nil {
		return 1
	}
	return 0
}
