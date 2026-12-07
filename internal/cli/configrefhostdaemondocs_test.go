package cli

import (
	"bytes"
	"strings"
	"testing"
)

// TestConfigRefDocumentsCustomHostDaemonAndHTTPProxy pins `yolo config-ref`'s
// `allow.<pack>` section to the custom host-daemon contract (`host_daemon`,
// `[[grants]]`, `[settings.<key>]`, `publishes = "socket"` lifecycle, `{settings}`
// JSON payload with resolved settings and grants, `.endpoint` cross-link) and
// `[allow.<pack>]` / `[http_proxy]` HTTP/SSE auth-proxy configuration.
func TestConfigRefDocumentsCustomHostDaemonAndHTTPProxy(t *testing.T) {
	var buf bytes.Buffer
	configRefRun(&buf, false)
	text := buf.String()

	start := strings.Index(text, "allow.<pack> (table")
	if start < 0 {
		t.Fatal("config-ref has no allow.<pack> block — this test has lost its subject")
	}
	block := text[start:]
	if end := strings.Index(block, "BROKERED LOOPHOLES:"); end >= 0 {
		block = block[:end]
	}

	for _, want := range []string{
		// HTTP proxy user-scope [allow.<pack>] and manifest [http_proxy] keys
		"HTTP PROXY ([http_proxy] loopholes)",
		"`url`",
		"`token_file`",
		"`allowed_routes`",
		"`allowed_methods`",
		"`127.0.0.1`",
		"`https://`",
		"`0600`",
		"`[http_proxy]`",
		"`listen`",
		"`caller_token`",
		"`strip_headers`",
		"`inject_headers`",
		// Custom host-daemon loophole.toml keys
		"CUSTOM HOST DAEMONS (`loophole.toml`)",
		"`[host_daemon]`",
		"`publishes = \"socket\"`",
		"`request_end`",
		"`preamble`",
		"`settings_check`",
		"`launch_check`",
		"`detach`",
		"`[[grants]]`",
		"`[settings.<key>]`",
		// Lifecycle, {settings} payload with grants, and .endpoint cross-link
		"`publishes = \"socket\"` LIFECYCLE AND `{settings}` PAYLOAD",
		"`svcendpoint.ServeFront`",
		"\"grants\"",
		"kinds.<kind>.{standing,",
		"value_noun",
		"docs/reference/loophole-protocol.md",
		".endpoint",
	} {
		if !strings.Contains(block, want) {
			t.Errorf("config-ref's allow.<pack> block is missing %q", want)
		}
	}
}
