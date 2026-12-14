package openauthclient

import (
	"encoding/json"
	"fmt"
	"io"
)

// AccessSocketEnv is a host launch's restricted renewable capability, not the
// private operator socket. Its lifetime follows the granted daemon's process.
const AccessSocketEnv = "YOLO_OPENAI_ACCESS_SOCKET"

// RunToken is the public access-only consumer interface. No credential files are
// read and no interactive sign-in is attempted. Only the typed access view can
// reach stdout, even if a server returns a broader credential record.
func RunToken(args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	if len(args) != 0 {
		fmt.Fprintln(stderr, "yolo openai-auth token: takes no arguments; run `yolo openai-auth --help`.")
		return 2
	}
	socket := getenv(AccessSocketEnv)
	if socket == "" {
		fmt.Fprintln(stderr, "yolo openai-auth token: no renewable OpenAI capability. Launch the consumer with `yolo host --credentials-only --with-credentials openai-codex -- <command>` (select `codex-auth` with `yolo pack add codex-auth --user` first).")
		return 1
	}
	view, err := RequestAccessTokenUnix(socket, io.Discard)
	if err != nil || view.AccountID == "" {
		// The transport or a malformed response may contain arbitrary server bytes.
		// Do not relay them into a daemon's logs or stdout.
		fmt.Fprintln(stderr, "yolo openai-auth token: the shared OpenAI subscription broker could not supply a current access token. Run `yolo openai-auth status` on the host; restore the shared OpenAI sign-in through Pi if needed, or restart the granted host launch, then retry.")
		return 1
	}
	result := struct {
		AccessToken string `json:"access_token"`
		TokenType   string `json:"token_type"`
		ExpiresAt   int64  `json:"expires_at"`
		AccountID   string `json:"account_id"`
	}{view.Token, "Bearer", view.ExpiresAt.UnixMilli(), view.AccountID}
	if err := json.NewEncoder(stdout).Encode(result); err != nil {
		return 1
	}
	return 0
}
