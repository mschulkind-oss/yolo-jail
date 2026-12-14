package cli

import (
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/openaiauthhost"
	"github.com/mschulkind-oss/yolo-jail/internal/openauthclient"
)

var startHostOpenAIAccess = openaiauthhost.StartAccess

// enableAccessTokenGrant is execution-only: an env dump owns no child lifetime.
func (c *hostComposition) enableAccessTokenGrant() {
	if c.grant != nil {
		c.grant.openAIAccess = slices.Contains(c.grant.providers, "openai-codex")
	}
}

// hostAccessTokenEnvironment adds the restricted launch-owned native doorway for
// a granted subscription, whether selected by name or by all.
func hostAccessTokenEnvironment(c *hostComposition, env []string, errw io.Writer) ([]string, func(), error) {
	// Credentials-only does not inherit a parent launch's operator socket.
	env = slices.DeleteFunc(env, func(kv string) bool { return strings.HasPrefix(kv, openauthclient.HostSocketEnv+"=") })
	if c.grant == nil || !c.grant.openAIAccess {
		return env, func() {}, nil
	}
	socket, stop, err := startHostOpenAIAccess(errw, c.helperPin, c.helperJail())
	if err != nil {
		return nil, nil, err
	}
	fmt.Fprintln(errw, "yolo host: openai-codex grants renewable OpenAI access-token acquisition via `yolo openai-auth token`; this command and its children can acquire access tokens until it exits. No refresh/ID tokens or login/import/logout authority.")
	return append(env, openauthclient.AccessSocketEnv+"="+socket), stop, nil
}

func clearHostAccessTokenCapability(env []string) []string {
	return slices.DeleteFunc(env, func(kv string) bool { return strings.HasPrefix(kv, openauthclient.AccessSocketEnv+"=") })
}
