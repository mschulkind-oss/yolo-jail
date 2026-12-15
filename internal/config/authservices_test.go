package config

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
)

func TestAuthServicesValidationAndInlineSecretRefusal(t *testing.T) {
	ws := t.TempDir()
	t.Setenv("YOLO_VERSION", "")
	t.Chdir(ws)

	for _, tc := range []struct {
		name string
		cfg  string
		want string
	}{
		{
			name: "valid with client_secret_file",
			cfg: `{"auth_services":{"example-svc":{
				"type":"oauth2",
				"issuer":"https://auth.example.com",
				"client_id":"cid-123",
				"client_secret_file":"~/.config/yolo-jail/secrets/example.secret",
				"scopes":["read","write"],
				"extra_auth_params":{"access_type":"offline","prompt":"consent"},
				"callback_port":8400,
				"resource":"https://api.example.com",
				"audience":"api-aud"
			}}}`,
		},
		{
			name: "valid with client_secret_command and token_endpoint",
			cfg: `{"auth_services":{"cmd-svc":{
				"type":"oauth2",
				"token_endpoint":"http://127.0.0.1:9000/token",
				"client_id":"cid-456",
				"client_secret_command":["pass","show","example-secret"]
			}}}`,
		},
		{
			name: "valid public client without secret",
			cfg: `{"auth_services":{"pub-svc":{
				"type":"oauth2",
				"issuer":"https://auth.example.com",
				"client_id":"cid-pub"
			}}}`,
		},
		{
			name: "inline client_secret refused",
			cfg: `{"auth_services":{"bad-svc":{
				"type":"oauth2",
				"issuer":"https://auth.example.com",
				"client_id":"cid-1",
				"client_secret":"raw-secret-in-config"
			}}}`,
			want: "inline client_secret is refused",
		},
		{
			name: "unknown key refused",
			cfg: `{"auth_services":{"bad-svc":{
				"type":"oauth2",
				"issuer":"https://auth.example.com",
				"client_id":"cid-1",
				"extra_unknown":"x"
			}}}`,
			want: "unknown key",
		},
		{
			name: "mutually exclusive secret file and command",
			cfg: `{"auth_services":{"bad-svc":{
				"type":"oauth2",
				"issuer":"https://auth.example.com",
				"client_id":"cid-1",
				"client_secret_file":"/etc/secret",
				"client_secret_command":["pass","show","x"]
			}}}`,
			want: "mutually exclusive",
		},
		{
			name: "relative client_secret_file refused",
			cfg: `{"auth_services":{"bad-svc":{
				"type":"oauth2",
				"issuer":"https://auth.example.com",
				"client_id":"cid-1",
				"client_secret_file":"relative/secret"
			}}}`,
			want: "client_secret_file must be an absolute path or start with ~/",
		},
		{
			name: "traversal in client_secret_file refused",
			cfg: `{"auth_services":{"bad-svc":{
				"type":"oauth2",
				"issuer":"https://auth.example.com",
				"client_id":"cid-1",
				"client_secret_file":"/tmp/../etc/secret"
			}}}`,
			want: "must not contain '..'",
		},
		{
			name: "non-https non-loopback issuer refused",
			cfg: `{"auth_services":{"bad-svc":{
				"type":"oauth2",
				"issuer":"http://auth.example.com",
				"client_id":"cid-1"
			}}}`,
			want: "must be an https:// URL",
		},
		{
			name: "missing issuer and token_endpoint refused",
			cfg: `{"auth_services":{"bad-svc":{
				"type":"oauth2",
				"client_id":"cid-1"
			}}}`,
			want: "either issuer or token_endpoint is required",
		},
		{
			name: "callback_port out of range refused",
			cfg: `{"auth_services":{"bad-svc":{
				"type":"oauth2",
				"issuer":"https://auth.example.com",
				"client_id":"cid-1",
				"callback_port":80
			}}}`,
			want: "expected an integer from 1024 to 65535",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			errs, _ := ValidateConfig(decode(t, tc.cfg), ws, nil)
			joined := strings.Join(errs, "\n")
			if tc.want == "" {
				for _, e := range errs {
					if strings.Contains(e, "auth_services") {
						t.Fatalf("unexpected auth_services error: %v", errs)
					}
				}
				return
			}
			if !strings.Contains(joined, tc.want) {
				t.Fatalf("errors = %v, want substring %q", errs, tc.want)
			}
		})
	}
}

func TestWorkspaceCannotDefineAuthServicesOrCredentialPaths(t *testing.T) {
	t.Run("legacy JSONC workspace auth_services refused", func(t *testing.T) {
		ws := t.TempDir()
		t.Setenv("YOLO_VERSION", "")
		t.Chdir(ws)
		wsBody := `{"auth_services":{"example-svc":{"type":"oauth2","issuer":"https://auth.example.com","client_id":"cid","client_secret_file":"/home/u/.secret"}}}`
		write(t, filepath.Join(ws, WorkspaceConfigName), wsBody)
		errs, _ := ValidateConfig(decode(t, wsBody), ws, nil)
		joined := strings.Join(errs, "\n")
		if !strings.Contains(joined, "only your own user config can register host-side auth_services") {
			t.Fatalf("errors = %v, want user-only refusal", errs)
		}
	})

	t.Run("readable TOML workspace auth_services refused", func(t *testing.T) {
		values := decode(t, `{"auth_services":{"example-svc":{"type":"oauth2","issuer":"https://auth.example.com","client_id":"cid","client_secret_file":"/home/u/.secret"}}}`)
		if v := firstReadableTOMLViolation(values, SchemaScopeWorkspaceOnly); v == nil {
			t.Fatal("expected workspace TOML violation for auth_services")
		}
		if v := firstReadableTOMLViolation(values, SchemaScopeUserOnly); v != nil {
			t.Fatalf("user TOML unexpectedly refused auth_services: %+v", v)
		}
	})

	t.Run("workspace mcp_servers auth_service refused in JSONC and TOML", func(t *testing.T) {
		ws := t.TempDir()
		t.Setenv("YOLO_VERSION", "")
		t.Chdir(ws)
		wsBody := `{"mcp_servers":{"remote-a":{"url":"https://mcp.example.com/mcp","auth_service":"example-svc"}}}`
		write(t, filepath.Join(ws, WorkspaceConfigName), wsBody)
		merged := decode(t, `{"auth_services":{"example-svc":{"type":"oauth2","issuer":"https://auth.example.com","client_id":"cid"}},"mcp_servers":{"remote-a":{"url":"https://mcp.example.com/mcp","auth_service":"example-svc"}}}`)
		errs, _ := ValidateConfig(merged, ws, nil)
		if !strings.Contains(strings.Join(errs, "\n"), "only your own user config can bind mcp_servers.remote-a.auth_service") {
			t.Fatalf("errors = %v, want user-only refusal for mcp_servers.remote-a.auth_service", errs)
		}

		tomlValues := decode(t, wsBody)
		if v := firstReadableTOMLViolation(tomlValues, SchemaScopeWorkspaceOnly); v == nil {
			t.Fatal("expected workspace TOML violation for mcp_servers.*.auth_service")
		}
		if v := firstReadableTOMLViolation(tomlValues, SchemaScopeUserOnly); v != nil {
			t.Fatalf("user TOML unexpectedly refused mcp_servers.*.auth_service: %+v", v)
		}
	})
}

func TestMCPServerAuthServiceBindingValidation(t *testing.T) {
	ws := t.TempDir()
	t.Setenv("YOLO_VERSION", "")
	t.Chdir(ws)

	// Undefined auth_service refused.
	errs, _ := ValidateConfig(decode(t, `{"mcp_servers":{"srv":{"url":"https://mcp.example.com/mcp","auth_service":"missing-svc"}}}`), ws, nil)
	if !strings.Contains(strings.Join(errs, "\n"), "references undefined [auth_services.missing-svc]") {
		t.Fatalf("expected undefined auth_service error, got %v", errs)
	}

	// Mutually exclusive with oauth.
	errs, _ = ValidateConfig(decode(t, `{
		"auth_services":{"svc":{"type":"oauth2","issuer":"https://auth.example.com","client_id":"cid"}},
		"mcp_servers":{"srv":{"url":"https://mcp.example.com/mcp","auth_service":"svc","oauth":{"client_id":"cid"}}}
	}`), ws, nil)
	if !strings.Contains(strings.Join(errs, "\n"), "auth_service and oauth are mutually exclusive") {
		t.Fatalf("expected auth_service+oauth conflict error, got %v", errs)
	}

	// Valid user-scope binding passes.
	errs, _ = ValidateConfig(decode(t, `{
		"auth_services":{"svc":{"type":"oauth2","issuer":"https://auth.example.com","client_id":"cid"}},
		"mcp_servers":{"srv":{"url":"https://mcp.example.com/mcp","auth_service":"svc"}}
	}`), ws, nil)
	for _, e := range errs {
		if strings.Contains(e, "auth_service") {
			t.Fatalf("unexpected auth_service error: %v", errs)
		}
	}
}

func TestAuthServiceGrantsDefaultOffAndPerWorkspaceGate(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	wsApproved := filepath.Join(home, "ws-approved")
	wsUnapproved := filepath.Join(home, "ws-unapproved")

	// 1. Default-off: when [allow.auth_services] is absent, zero workspaces are granted.
	userEmpty := decode(t, `{}`)
	wsReq := decode(t, `{"requests":{"auth_services":["svc-a"]}}`)
	if err := CheckAuthServiceGrant(wsApproved, userEmpty, wsReq, "svc-a"); err == nil || !strings.Contains(err.Error(), "default-off") {
		t.Fatalf("expected default-off refusal, got %v", err)
	}

	// 2. User allows svc-a on_request, workspace requests it, but gate has not approved yet -> refused.
	userOnReq := decode(t, `{"allow":{"auth_services":{"on_request":["svc-a"],"never":["svc-blocked"]}}}`)
	if err := CheckAuthServiceGrant(wsApproved, userOnReq, wsReq, "svc-a"); err == nil || !strings.Contains(err.Error(), "not been approved at the workspace gate") {
		t.Fatalf("expected pending gate refusal, got %v", err)
	}

	// 3. Approve wsApproved at the gate -> wsApproved binds cleanly, wsUnapproved is still refused!
	if err := WriteApprovedAuthServices(wsApproved, []string{"svc-a"}); err != nil {
		t.Fatalf("WriteApprovedAuthServices: %v", err)
	}
	if err := CheckAuthServiceGrant(wsApproved, userOnReq, wsReq, "svc-a"); err != nil {
		t.Fatalf("approved workspace refused: %v", err)
	}
	if err := CheckAuthServiceGrant(wsUnapproved, userOnReq, wsReq, "svc-a"); err == nil {
		t.Fatal("unapproved workspace was granted svc-a")
	}

	// 4. `never` overrides `always` and `on_request`.
	userAlwaysAndNever := decode(t, `{"allow":{"auth_services":{"always":["svc-always","svc-blocked"],"never":["svc-blocked"]}}}`)
	if err := CheckAuthServiceGrant(wsUnapproved, userAlwaysAndNever, decode(t, `{}`), "svc-always"); err != nil {
		t.Fatalf("always grant refused: %v", err)
	}
	if err := CheckAuthServiceGrant(wsApproved, userAlwaysAndNever, decode(t, `{"requests":{"auth_services":["svc-blocked"]}}`), "svc-blocked"); err == nil {
		t.Fatal("service in never list was granted")
	}
}

func TestAuthServiceHTTPProxyConfigValidation(t *testing.T) {
	decl := &loopholedecl.HTTPProxy{Listen: "127.0.0.1:8311"}
	resolver := stubHTTPProxyResolver{
		known: map[string]LoopholeInfo{
			"example-proxy": {HTTPProxy: decl},
		},
	}

	valid := decode(t, `{
		"auth_services": {
			"example-api": {
				"type": "oauth2",
				"issuer": "https://auth.example.test",
				"client_id": "cid"
			}
		},
		"allow": {
			"example-proxy": {
				"url": "https://api.example.test",
				"auth_service": "example-api"
			}
		}
	}`)
	if errs, _ := ValidateConfig(valid, "", resolver); len(errs) != 0 {
		t.Fatalf("valid auth_service proxy returned errors: %v", errs)
	}

	undefined := decode(t, `{
		"allow": {
			"example-proxy": {
				"url": "https://api.example.test",
				"auth_service": "missing-svc"
			}
		}
	}`)
	if errs, _ := ValidateConfig(undefined, "", resolver); len(errs) == 0 || !strings.Contains(strings.Join(errs, "\n"), "undefined [auth_services.missing-svc]") {
		t.Fatalf("expected undefined auth_services error, got %v", errs)
	}

	conflict := decode(t, `{
		"auth_services": {
			"example-api": {
				"type": "oauth2",
				"issuer": "https://auth.example.test",
				"client_id": "cid"
			}
		},
		"allow": {
			"example-proxy": {
				"url": "https://api.example.test",
				"token_file": "/home/user/.config/yolo-jail/tok",
				"auth_service": "example-api"
			}
		}
	}`)
	if errs, _ := ValidateConfig(conflict, "", resolver); len(errs) == 0 || !strings.Contains(strings.Join(errs, "\n"), "mutually exclusive") {
		t.Fatalf("expected mutual exclusion error, got %v", errs)
	}
}
