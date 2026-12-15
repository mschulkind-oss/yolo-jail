package oauthbroker

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/frameproto"
)

// AccessSocketEnv is a host launch's restricted renewable Claude capability.
// Its lifetime follows the granted daemon's process.
const AccessSocketEnv = "YOLO_CLAUDE_ACCESS_SOCKET"

const accessDialTimeout = 5 * time.Second

// AccessTokenView is the minimum broker credential view needed by a host daemon
// calling the Anthropic API. It never carries refreshToken.
type AccessTokenView struct {
	Token     string
	ExpiresAt time.Time
}

// PingUnix checks whether the access-only Claude broker socket answers ping.
func PingUnix(socketPath string) error {
	_, err := requestAccessUnix(socketPath, map[string]any{"action": "ping"}, io.Discard)
	return err
}

func requestAccessUnix(socketPath string, request any, stderr io.Writer) (json.RawMessage, error) {
	if socketPath == "" {
		return nil, fmt.Errorf("%s is not set", AccessSocketEnv)
	}
	conn, err := net.DialTimeout("unix", socketPath, accessDialTimeout)
	if err != nil {
		return nil, fmt.Errorf("connect to host Claude credential service: %w", err)
	}
	defer conn.Close()
	if stderr == nil {
		stderr = io.Discard
	}
	body, err := json.Marshal(request)
	if err != nil {
		return nil, fmt.Errorf("encode Claude credential request: %w", err)
	}
	if err := frameproto.WriteRequest(conn, body); err != nil {
		return nil, fmt.Errorf("send Claude credential request: %w", err)
	}
	var stdout bytes.Buffer
	for {
		frame, err := frameproto.ReadFrame(conn)
		if err != nil {
			return nil, fmt.Errorf("read Claude credential response: %w", err)
		}
		switch frame.StreamID {
		case frameproto.StreamStdout:
			_, _ = stdout.Write(frame.Payload)
		case frameproto.StreamStderr:
			if _, err := stderr.Write(frame.Payload); err != nil {
				return nil, fmt.Errorf("write Claude credential diagnostic: %w", err)
			}
		case frameproto.StreamExit:
			rc, err := frameproto.ExitCode(frame.Payload)
			if err != nil {
				return nil, err
			}
			if rc != 0 {
				return nil, fmt.Errorf("Claude credential service exited with status %d", rc)
			}
			response := bytes.TrimSpace(stdout.Bytes())
			if len(response) == 0 || !json.Valid(response) {
				return nil, errors.New("Claude credential service returned malformed JSON")
			}
			return append(json.RawMessage(nil), response...), nil
		default:
			return nil, fmt.Errorf("Claude credential service returned unknown stream %d", frame.StreamID)
		}
	}
}

// RequestAccessTokenUnix requests a renewable access-only token over the host
// launch's restricted Unix socket.
func RequestAccessTokenUnix(socketPath string, stderr io.Writer) (AccessTokenView, error) {
	response, err := requestAccessUnix(socketPath, map[string]any{"action": "token", "view": "access"}, stderr)
	if err != nil {
		return AccessTokenView{}, err
	}
	return decodeAccessTokenView(response, time.Now())
}

func decodeAccessTokenView(response json.RawMessage, now time.Time) (AccessTokenView, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(response, &raw); err != nil {
		return AccessTokenView{}, fmt.Errorf("decode Claude access-token view: %w", err)
	}
	for _, field := range []string{"refresh_token", "refreshToken", "error"} {
		if _, present := raw[field]; present {
			return AccessTokenView{}, errors.New("Claude credential service returned a credential outside the access-token view or an error")
		}
	}
	var wire struct {
		Token     string `json:"access_token"`
		ExpiresAt int64  `json:"expires_at"`
	}
	if err := json.Unmarshal(response, &wire); err != nil {
		return AccessTokenView{}, fmt.Errorf("decode Claude access-token view: %w", err)
	}
	if wire.Token == "" || wire.ExpiresAt <= now.UnixMilli() {
		return AccessTokenView{}, errors.New("Claude credential service returned an incomplete or expired access-token view")
	}
	return AccessTokenView{
		Token:     wire.Token,
		ExpiresAt: time.UnixMilli(wire.ExpiresAt),
	}, nil
}

// RunToken is the public access-only consumer interface for `yolo claude-auth token`.
// No credential files are read and no interactive sign-in is attempted.
func RunToken(args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	if len(args) != 0 {
		fmt.Fprintln(stderr, "yolo claude-auth token: takes no arguments; run `yolo claude-auth --help`.")
		return 2
	}
	socket := getenv(AccessSocketEnv)
	if socket == "" {
		fmt.Fprintln(stderr, "yolo claude-auth token: no renewable Claude capability. Launch the consumer with `yolo host --credentials-only --with-credentials anthropic -- <command>` (select `claude-auth` with `yolo pack add claude-auth` first).")
		return 1
	}
	view, err := RequestAccessTokenUnix(socket, io.Discard)
	if err != nil {
		// Never relay untrusted server/transport bytes into daemon logs or stdout.
		fmt.Fprintln(stderr, "yolo claude-auth token: the shared Claude subscription broker could not supply a current access token. Run `yolo claude-auth status` on the host; restore the shared Claude sign-in through a jail's `/login` if needed, or restart the granted host launch, then retry.")
		return 1
	}
	result := struct {
		AccessToken string `json:"access_token"`
		TokenType   string `json:"token_type"`
		ExpiresAt   int64  `json:"expires_at"`
	}{view.Token, "Bearer", view.ExpiresAt.UnixMilli()}
	if err := json.NewEncoder(stdout).Encode(result); err != nil {
		return 1
	}
	return 0
}
