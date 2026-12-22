package cli

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"

	"github.com/mschulkind-oss/yolo-jail/internal/openauthclient"
)

const codexUsageHelp = `Usage: yolo internal codex-usage

Print raw OpenAI/Codex subscription usage JSON using the host's shared OpenAI
auth broker cache. Takes no arguments. Requires the codex-auth (or openai-auth)
pack's broker endpoint in the jail. Exit 0 on HTTP 200; 1 if unavailable or
upstream failed; 2 for invalid arguments. Errors go to stderr, never stdout.
`

func runCodexUsage(args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprint(stdout, codexUsageHelp)
		return 0
	}
	if len(args) != 0 {
		fmt.Fprint(stderr, codexUsageHelp)
		return 2
	}
	endpoint := getenv(openauthclient.EndpointEnv)
	if endpoint == "" {
		fmt.Fprintln(stderr, "Codex usage broker unavailable: select `yolo pack add codex-auth` on the host and restart the jail, then retry.")
		return 1
	}
	raw, err := openauthclient.Request(endpoint, map[string]any{"action": "usage"}, io.Discard)
	if err != nil {
		fmt.Fprintln(stderr, "Codex usage broker unavailable; run `yolo check` on the host and restart the jail, then retry.")
		return 1
	}
	var envelope struct {
		Status  int               `json:"status"`
		Headers map[string]string `json:"headers"`
		Body    string            `json:"body_b64"`
	}
	if json.Unmarshal(raw, &envelope) != nil || envelope.Status == 0 {
		fmt.Fprintln(stderr, "Codex usage broker could not supply usage; run `yolo openai-auth status` on the host, restore sign-in if needed, then retry.")
		return 1
	}
	if envelope.Status != 200 {
		fmt.Fprintf(stderr, "Codex usage upstream HTTP %d", envelope.Status)
		if retry := envelope.Headers["Retry-After"]; retry != "" {
			fmt.Fprintf(stderr, "; retry after %s seconds", retry)
		}
		fmt.Fprintln(stderr, "; retry later or use your caller's fallback.")
		return 1
	}
	body, err := base64.StdEncoding.DecodeString(envelope.Body)
	if err != nil || !json.Valid(body) {
		fmt.Fprintln(stderr, "Codex usage broker returned malformed usage; run `yolo check` on the host, then retry.")
		return 1
	}
	if _, err := stdout.Write(body); err != nil {
		return 1
	}
	return 0
}
