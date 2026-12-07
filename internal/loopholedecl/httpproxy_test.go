package loopholedecl

import (
	"strings"
	"testing"
)

func TestHTTPProxyValidTOMLAndJSONC(t *testing.T) {
	tomlData := []byte(`
name = "flapboard"
description = "Proxy requests to Flapboard API"
access = "call the Flapboard HTTP API"

[[grants]]
kind = "read"
text = "read Flapboard data"
requestable_by_default = true

[settings.url]
type = "string"
scope = "user"
description = "Upstream Flapboard URL"

[settings.token_file]
type = "string"
scope = "user"
description = "Host path to Flapboard bearer token"

[settings.allowed_routes]
type = "string_list"
scope = "user"
default = ["*"]

[settings.allowed_methods]
type = "string_list"
scope = "user"
default = ["GET", "POST"]

[http_proxy]
listen = "127.0.0.1:8311"
caller_token = true
strip_headers = ["X-Actor", "X-Scope-Project"]

[http_proxy.inject_headers]
"X-Actor" = "{actor}"
"X-Scope-Project" = "{workspace_name}"
`)

	m, err := Decode(tomlData, "/packs/flapboard/loopholes/flapboard")
	if err != nil {
		t.Fatalf("Decode(toml) failed: %v", err)
	}
	if m.HTTPProxy == nil {
		t.Fatalf("HTTPProxy is nil")
	}
	if m.HTTPProxy.Listen != "127.0.0.1:8311" {
		t.Fatalf("Listen = %q, want 127.0.0.1:8311", m.HTTPProxy.Listen)
	}
	if !m.HTTPProxy.CallerToken {
		t.Fatalf("CallerToken = false, want true")
	}
	if len(m.HTTPProxy.StripHeaders) != 2 || m.HTTPProxy.StripHeaders[0] != "X-Actor" || m.HTTPProxy.StripHeaders[1] != "X-Scope-Project" {
		t.Fatalf("StripHeaders = %v", m.HTTPProxy.StripHeaders)
	}
	if len(m.HTTPProxy.InjectHeaders) != 2 ||
		m.HTTPProxy.InjectHeaders[0] != (HTTPProxyInjectHeader{Name: "X-Actor", Value: "{actor}"}) ||
		m.HTTPProxy.InjectHeaders[1] != (HTTPProxyInjectHeader{Name: "X-Scope-Project", Value: "{workspace_name}"}) {
		t.Fatalf("InjectHeaders = %v", m.HTTPProxy.InjectHeaders)
	}
	if len(m.Grants) != 1 || m.Grants[0].Kind != "read" {
		t.Fatalf("Grants = %+v", m.Grants)
	}
	if probs := m.PackShippedProblems("/packs/flapboard/loopholes/flapboard/loophole.toml"); len(probs) != 0 {
		t.Fatalf("PackShippedProblems = %v, want empty", probs)
	}

	jsoncData := []byte(`{
		"name": "flapboard",
		"description": "Proxy requests to Flapboard API",
		"settings": {
			"url": {"type": "string", "scope": "user"},
			"token_file": {"type": "string", "scope": "user"}
		},
		"http_proxy": {
			"listen": "127.0.0.1:8311",
			"caller_token": true,
			"strip_headers": ["X-Actor"],
			"inject_headers": {"X-Actor": "{actor}"}
		}
	}`)
	jm, err := Decode(jsoncData, "/packs/flapboard/loopholes/flapboard")
	if err != nil {
		t.Fatalf("Decode(jsonc) failed: %v", err)
	}
	if jm.HTTPProxy == nil || jm.HTTPProxy.Listen != "127.0.0.1:8311" || !jm.HTTPProxy.CallerToken {
		t.Fatalf("JSONC HTTPProxy = %+v", jm.HTTPProxy)
	}
}

func TestHTTPProxyMutualExclusivityAndTransport(t *testing.T) {
	baseSettings := `
[settings.url]
type = "string"
scope = "user"

[settings.token_file]
type = "string"
scope = "user"
`
	cases := []struct {
		name string
		doc  string
		want string
	}{
		{
			name: "with_host_daemon",
			doc: `name = "x"
` + baseSettings + `
[host_daemon]
cmd = ["echo"]
publishes = "socket"

[http_proxy]
listen = "127.0.0.1:8311"
`,
			want: "mutually exclusive",
		},
		{
			name: "with_call_broker",
			doc: `name = "x"
` + baseSettings + `
[call_broker]
source = "x"
front = "cli"
program = "x"
classifier = ["yolo", "internal", "call-broker-classify", "x"]

[call_broker.scope]
roots = "declared"

[[call_broker.resource]]
type = "item"

[[call_broker.cell]]
name = "list"
kind = "read"

[http_proxy]
listen = "127.0.0.1:8311"
`,
			want: "mutually exclusive",
		},
		{
			name: "wrong_transport",
			doc: `name = "x"
transport = "none"
` + baseSettings + `
[http_proxy]
listen = "127.0.0.1:8311"
`,
			want: "requires transport",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Decode([]byte(tc.doc), "/packs/x/loopholes/x")
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %q, want substring %q", err.Error(), tc.want)
			}
		})
	}
}

func TestHTTPProxySettingsConstraints(t *testing.T) {
	cases := []struct {
		name string
		doc  string
		want string
	}{
		{
			name: "missing_url",
			doc: `name = "x"
[settings.token_file]
type = "string"
scope = "user"
[http_proxy]
`,
			want: "[settings.url]",
		},
		{
			name: "missing_token_file",
			doc: `name = "x"
[settings.url]
type = "string"
scope = "user"
[http_proxy]
`,
			want: "[settings.token_file]",
		},
		{
			name: "url_request_scope_refused",
			doc: `name = "x"
[settings.url]
type = "string"
scope = "request"
[settings.token_file]
type = "string"
scope = "user"
[http_proxy]
`,
			want: "settings.url.scope",
		},
		{
			name: "token_file_workspace_scope_refused",
			doc: `name = "x"
[settings.url]
type = "string"
scope = "user"
[settings.token_file]
type = "string"
scope = "workspace"
[http_proxy]
`,
			want: "scope",
		},
		{
			name: "url_default_refused",
			doc: `name = "x"
[settings.url]
type = "string"
scope = "user"
default = "https://api.example.com"
[settings.token_file]
type = "string"
scope = "user"
[http_proxy]
`,
			want: "cannot declare a pack default",
		},
		{
			name: "token_file_default_refused",
			doc: `name = "x"
[settings.url]
type = "string"
scope = "user"
[settings.token_file]
type = "string"
scope = "user"
default = ""
[http_proxy]
`,
			want: "cannot declare a pack default",
		},
		{
			name: "url_legacy_workspace_refused",
			doc: `name = "x"
[settings.url]
type = "string"
scope = "user"
legacy_workspace = true
[settings.token_file]
type = "string"
scope = "user"
[http_proxy]
`,
			want: "legacy_workspace",
		},
		{
			name: "allowed_routes_wrong_type",
			doc: `name = "x"
[settings.url]
type = "string"
scope = "user"
[settings.token_file]
type = "string"
scope = "user"
[settings.allowed_routes]
type = "string"
scope = "user"
[http_proxy]
`,
			want: "settings.allowed_routes.type",
		},
		{
			name: "allowed_methods_wrong_scope",
			doc: `name = "x"
[settings.url]
type = "string"
scope = "user"
[settings.token_file]
type = "string"
scope = "user"
[settings.allowed_methods]
type = "string_list"
scope = "request"
[http_proxy]
`,
			want: "settings.allowed_methods.scope",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Decode([]byte(tc.doc), "/packs/x/loopholes/x")
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %q, want substring %q", err.Error(), tc.want)
			}
		})
	}
}

func TestHTTPProxyFieldValidationAndUnknownKeys(t *testing.T) {
	base := `name = "x"
[settings.url]
type = "string"
scope = "user"
[settings.token_file]
type = "string"
scope = "user"
`
	cases := []struct {
		name string
		doc  string
		want string
	}{
		{
			name: "invalid_listen",
			doc:  base + "[http_proxy]\nlisten = \"not-a-host-port\"\n",
			want: "http_proxy.listen",
		},
		{
			name: "non_bool_caller_token",
			doc:  base + "[http_proxy]\ncaller_token = \"true\"\n",
			want: "http_proxy.caller_token",
		},
		{
			name: "strip_hop_by_hop_header",
			doc:  base + "[http_proxy]\nstrip_headers = [\"Host\"]\n",
			want: "not a valid strippable HTTP header name",
		},
		{
			name: "strip_duplicate_header",
			doc:  base + "[http_proxy]\nstrip_headers = [\"X-Actor\", \"x-actor\"]\n",
			want: "duplicate header",
		},
		{
			name: "inject_authorization_refused",
			doc:  base + "[http_proxy.inject_headers]\nAuthorization = \"Bearer evil\"\n",
			want: "not a valid injectable HTTP header name",
		},
		{
			name: "inject_duplicate_case_insensitive",
			doc:  base + "[http_proxy.inject_headers]\nX-Actor = \"a\"\nx-actor = \"b\"\n",
			want: "duplicate header",
		},
		{
			name: "inject_empty_value",
			doc:  base + "[http_proxy.inject_headers]\nX-Actor = \"\"\n",
			want: "must be a non-empty string",
		},
		{
			name: "unknown_key_strict",
			doc:  base + "[http_proxy]\nbogus = 1\n",
			want: "unknown key \"http_proxy.bogus\"",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Decode([]byte(tc.doc), "/packs/x/loopholes/x")
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %q, want substring %q", err.Error(), tc.want)
			}
		})
	}

	// Tolerant decoder ignores unknown key under [http_proxy] with a skew note.
	tm, skipped, err := DecodeTolerant([]byte(base+"[http_proxy]\nfuture_key = 1\n"), "/packs/x/loopholes/x")
	if err != nil {
		t.Fatalf("DecodeTolerant failed: %v", err)
	}
	if tm.HTTPProxy == nil || len(skipped) != 1 || !strings.Contains(skipped[0], "http_proxy.future_key") {
		t.Fatalf("DecodeTolerant got hp=%+v skipped=%v", tm.HTTPProxy, skipped)
	}
}

func TestPackShippedProblemsChecksHTTPProxySettings(t *testing.T) {
	m := &Manifest{
		Name:      "x",
		Transport: TransportLoopbackTLS,
		HTTPProxy: &HTTPProxy{Listen: "127.0.0.1:8311"},
	}
	probs := m.PackShippedProblems("/packs/x/loopholes/x/loophole.toml")
	if len(probs) == 0 || !strings.Contains(probs[0], "[settings.url]") {
		t.Fatalf("PackShippedProblems = %v, want [settings.url] problem", probs)
	}
}
