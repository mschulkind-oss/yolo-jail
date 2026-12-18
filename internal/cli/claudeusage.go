package cli

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/oauthterminator"
)

const claudeUsageHelp = `Usage: yolo internal claude-usage

Print raw Anthropic subscription usage JSON using the host's shared Claude
OAuth broker cache. Takes no arguments. Requires the claude-auth pack's broker
endpoint in the jail. Exit 0 on HTTP 200; 1 if unavailable or upstream failed;
2 for invalid arguments. Errors go to stderr, never stdout.
`

func runClaudeUsage(args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprint(stdout, claudeUsageHelp)
		return 0
	}
	if len(args) != 0 {
		fmt.Fprint(stderr, claudeUsageHelp)
		return 2
	}
	endpoint := getenv(oauthterminator.BrokerEndpointEnv)
	if endpoint == "" {
		fmt.Fprintln(stderr, "Claude usage broker unavailable: select `yolo pack add claude-auth` on the host and restart the jail, then retry.")
		return 1
	}
	request := jsonx.NewOrderedMap()
	request.Set("action", "usage")
	response, err := oauthterminator.AskHostBroker(endpoint, request)
	if err != nil {
		fmt.Fprintln(stderr, "Claude usage broker unavailable; run `yolo check` on the host and restart the jail, then retry.")
		return 1
	}
	wire, err := jsonx.DumpsCompact(response)
	var envelope struct {
		Status  int               `json:"status"`
		Headers map[string]string `json:"headers"`
		Body    string            `json:"body_b64"`
	}
	if err != nil || json.Unmarshal([]byte(wire), &envelope) != nil || envelope.Status == 0 {
		fmt.Fprintln(stderr, "Claude usage broker could not supply usage; run `yolo claude-auth status` on the host, restore sign-in if needed, then retry.")
		return 1
	}
	if envelope.Status != 200 {
		fmt.Fprintf(stderr, "Claude usage upstream HTTP %d", envelope.Status)
		if retry := envelope.Headers["Retry-After"]; retry != "" {
			fmt.Fprintf(stderr, "; retry after %s seconds", retry)
		}
		fmt.Fprintln(stderr, "; retry later or use your caller's fallback.")
		return 1
	}
	body, err := base64.StdEncoding.DecodeString(envelope.Body)
	if err != nil || !json.Valid(body) {
		fmt.Fprintln(stderr, "Claude usage broker returned malformed usage; run `yolo check` on the host, then retry.")
		return 1
	}
	if _, err := stdout.Write(body); err != nil {
		return 1
	}
	return 0
}
