package cli

import (
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/copilotauth"
	"github.com/mschulkind-oss/yolo-jail/internal/oauthbroker"
	"github.com/mschulkind-oss/yolo-jail/internal/openaiauthhost"
	"github.com/mschulkind-oss/yolo-jail/internal/openauthclient"
)

var (
	startHostOpenAIAccess  = openaiauthhost.StartAccess
	startHostClaudeAccess  = startHostClaudeAccessBroker
	startHostCopilotAccess = copilotauth.StartAccess
)

// enableAccessTokenGrant is execution-only: an env dump owns no child lifetime.
func (c *hostComposition) enableAccessTokenGrant() {
	if c.grant != nil {
		c.grant.openAIAccess = slices.Contains(c.grant.providers, "openai-codex")
		c.grant.claudeAccess = slices.Contains(c.grant.providers, "anthropic")
		c.grant.copilotAccess = slices.Contains(c.grant.providers, "github-copilot")
	}
}

// hostAccessTokenEnvironment adds the restricted launch-owned native doorways for
// granted subscriptions, whether selected by name or by all.
func hostAccessTokenEnvironment(c *hostComposition, env []string, errw io.Writer) ([]string, func(), error) {
	// Credentials-only does not inherit a parent launch's operator socket.
	env = slices.DeleteFunc(env, func(kv string) bool { return strings.HasPrefix(kv, openauthclient.HostSocketEnv+"=") })
	if c.grant == nil {
		return env, func() {}, nil
	}
	var stops []func()
	stopAll := func() {
		for i := len(stops) - 1; i >= 0; i-- {
			stops[i]()
		}
	}
	if c.grant.openAIAccess {
		socket, stop, err := startHostOpenAIAccess(errw, c.helperPin, c.helperJail())
		if err != nil {
			stopAll()
			return nil, nil, fmt.Errorf("OpenAI access-token broker (run `yolo openai-auth status` on the host and retry): %w", err)
		}
		stops = append(stops, stop)
		fmt.Fprintln(errw, "yolo host: openai-codex grants renewable OpenAI access-token acquisition via `yolo openai-auth token`; this command and its children can acquire access tokens until it exits. No refresh/ID tokens or login/import/logout authority.")
		env = append(env, openauthclient.AccessSocketEnv+"="+socket)
	}
	if c.grant.claudeAccess {
		socket, stop, err := startHostClaudeAccess(errw, c.helperPin, c.helperJail())
		if err != nil {
			stopAll()
			return nil, nil, fmt.Errorf("Claude access-token broker (run `yolo claude-auth status` on the host and retry): %w", err)
		}
		stops = append(stops, stop)
		fmt.Fprintln(errw, "yolo host: anthropic grants renewable Claude access-token acquisition via `yolo claude-auth token`; this command and its children can acquire access tokens until it exits. No refresh tokens or logout authority.")
		env = append(env, oauthbroker.AccessSocketEnv+"="+socket)
	}
	if c.grant.copilotAccess {
		socket, stop, err := startHostCopilotAccess(errw, c.helperPin, c.helperJail())
		if err != nil {
			stopAll()
			return nil, nil, fmt.Errorf("Copilot access-token broker (run `yolo copilot-auth status` on the host and retry): %w", err)
		}
		stops = append(stops, stop)
		fmt.Fprintln(errw, "yolo host: github-copilot grants renewable Copilot access-token acquisition via `yolo copilot-auth token`; this command and its children can acquire access tokens until it exits. No GitHub tokens or login/import/logout authority.")
		env = append(env, copilotauth.AccessSocketEnv+"="+socket)
	}
	return env, stopAll, nil
}

func clearHostAccessTokenCapability(env []string) []string {
	return slices.DeleteFunc(env, func(kv string) bool {
		return strings.HasPrefix(kv, openauthclient.AccessSocketEnv+"=") ||
			strings.HasPrefix(kv, oauthbroker.AccessSocketEnv+"=") ||
			strings.HasPrefix(kv, copilotauth.AccessSocketEnv+"=")
	})
}
