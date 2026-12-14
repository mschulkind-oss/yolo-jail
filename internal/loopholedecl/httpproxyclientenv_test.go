package loopholedecl

import (
	"strings"
	"testing"
)

const clientEnvProxyManifest = `name = "fixture"
access = "call fixture"
[[grants]]
kind = "use"
text = "use fixture"
[settings.url]
type = "string"
scope = "user"
[settings.token_file]
type = "string"
scope = "user"
[http_proxy]
listen = "127.0.0.1:8391"
caller_token = true
[http_proxy.client_env]
url = "FIXTURE_URL"
token = "FIXTURE_TOKEN"
`

func TestHTTPProxyClientEnvDeclaration(t *testing.T) {
	if _, err := Decode([]byte(clientEnvProxyManifest), "/fixture"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, from, to string }{
		{"requires auth", "caller_token = true", "caller_token = false"},
		{"requires listener", `listen = "127.0.0.1:8391"`, `listen = ""`},
		{"requires pair", `token = "FIXTURE_TOKEN"`, ""},
		{"wrong value type", `token = "FIXTURE_TOKEN"`, `token = 7`},
		{"invalid name", `url = "FIXTURE_URL"`, `url = "BAD-NAME"`},
		{"reserved name", `token = "FIXTURE_TOKEN"`, `token = "YOLO_SERVICE_OTHER_TOKEN"`},
		{"shell path collision", `token = "FIXTURE_TOKEN"`, `token = "PATH"`},
		{"shell startup collision", `url = "FIXTURE_URL"`, `url = "BASH_ENV"`},
		{"duplicate name", `token = "FIXTURE_TOKEN"`, `token = "FIXTURE_URL"`},
		{"unknown field", `token = "FIXTURE_TOKEN"`, "token = \"FIXTURE_TOKEN\"\nother = \"X\""},
		{"requires grant", "[[grants]]\nkind = \"use\"\ntext = \"use fixture\"\n", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Decode([]byte(strings.Replace(clientEnvProxyManifest, tc.from, tc.to, 1)), "/fixture"); err == nil {
				t.Fatal("invalid client projection accepted")
			}
		})
	}
}
