package copilotauth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"
)

// AccessSocketEnv is a host launch's restricted renewable Copilot capability.
// Its lifetime follows the granted daemon's process.
const AccessSocketEnv = "YOLO_COPILOT_ACCESS_SOCKET"

// AccessTokenView is the minimum broker credential view needed by a host daemon
// calling the Copilot API. It never carries github_token.
type AccessTokenView struct {
	Token      string
	ExpiresAt  time.Time
	APIBaseURL string
	Generation uint64
}

// RequestAccessTokenUnix requests a renewable Copilot access-only token over
// the host launch's restricted Unix socket.
func RequestAccessTokenUnix(socketPath string) (AccessTokenView, error) {
	if socketPath == "" {
		return AccessTokenView{}, fmt.Errorf("%s is not set", AccessSocketEnv)
	}
	client := &http.Client{
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(ctx, "unix", socketPath)
			},
		},
		Timeout: DefaultUpstreamTimeout + 5*time.Second,
	}
	defer client.CloseIdleConnections()

	req, err := http.NewRequest(http.MethodPost, "http://copilot-auth-broker/v1/token", bytes.NewReader([]byte("{}")))
	if err != nil {
		return AccessTokenView{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return AccessTokenView{}, fmt.Errorf("connect to host Copilot credential service: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxStateReadBytes+1))
	if err != nil {
		return AccessTokenView{}, fmt.Errorf("read Copilot credential response: %w", err)
	}
	if len(body) > MaxStateReadBytes {
		return AccessTokenView{}, errors.New("Copilot credential response exceeded limit")
	}
	if resp.StatusCode != http.StatusOK {
		return AccessTokenView{}, fmt.Errorf("Copilot credential service returned HTTP %d", resp.StatusCode)
	}
	return decodeAccessTokenView(body, time.Now())
}

func decodeAccessTokenView(response []byte, now time.Time) (AccessTokenView, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(response, &raw); err != nil {
		return AccessTokenView{}, fmt.Errorf("decode Copilot access-token view: %w", err)
	}
	if _, present := raw["github_token"]; present {
		return AccessTokenView{}, errors.New("Copilot credential service returned a credential outside the access-token view")
	}
	var wire TokenResult
	if err := json.Unmarshal(response, &wire); err != nil {
		return AccessTokenView{}, fmt.Errorf("decode Copilot access-token view: %w", err)
	}
	if wire.CopilotToken == "" || wire.ExpiresAt <= now.Unix() || wire.APIBaseURL == "" || wire.Generation == 0 {
		return AccessTokenView{}, errors.New("Copilot credential service returned an incomplete or expired access-token view")
	}
	return AccessTokenView{
		Token:      wire.CopilotToken,
		ExpiresAt:  time.Unix(wire.ExpiresAt, 0),
		APIBaseURL: wire.APIBaseURL,
		Generation: wire.Generation,
	}, nil
}

// RunToken is the public access-only consumer interface for `yolo copilot-auth token`.
// No credential files are read and no interactive sign-in is attempted.
func RunToken(args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	if len(args) != 0 {
		fmt.Fprintln(stderr, "yolo copilot-auth token: takes no arguments; run `yolo copilot-auth --help`.")
		return 2
	}
	socket := getenv(AccessSocketEnv)
	if socket == "" {
		fmt.Fprintln(stderr, "yolo copilot-auth token: no renewable Copilot capability. Launch the consumer with `yolo host --credentials-only --with-credentials github-copilot -- <command>` (select `copilot-auth` with `yolo pack add copilot-auth` first).")
		return 1
	}
	view, err := RequestAccessTokenUnix(socket)
	if err != nil {
		// Never relay untrusted server/transport bytes into daemon logs or stdout.
		fmt.Fprintln(stderr, "yolo copilot-auth token: the shared GitHub Copilot broker could not supply a current access token. Run `yolo copilot-auth status` on the host; restore the shared GitHub Copilot sign-in with `yolo copilot-auth login` or `yolo copilot-auth import` if needed, or restart the granted host launch, then retry.")
		return 1
	}
	result := struct {
		AccessToken string `json:"access_token"`
		TokenType   string `json:"token_type"`
		ExpiresAt   int64  `json:"expires_at"`
		APIBaseURL  string `json:"api_base_url"`
	}{view.Token, "Bearer", view.ExpiresAt.UnixMilli(), view.APIBaseURL}
	if err := json.NewEncoder(stdout).Encode(result); err != nil {
		return 1
	}
	return 0
}
