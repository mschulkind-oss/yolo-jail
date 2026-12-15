package mcpauthdaemon

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/mcpauth"
)

func TestHeaderAuthServiceUsesHostCustody(t *testing.T) {
	orig := serviceHeaderToken
	defer func() { serviceHeaderToken = orig }()

	custodyDir := filepath.Join(t.TempDir(), "service-auth")
	custody, err := mcpauth.NewServiceCustodyStore(custodyDir)
	if err != nil {
		t.Fatal(err)
	}
	_, err = custody.SaveLogin("example-svc", mcpauth.AuthDiscovery{
		Issuer:        "https://auth.example.test",
		TokenEndpoint: "https://auth.example.test/token",
	}, mcpauth.ServiceLoginSpec{
		Service:  "example-svc",
		ClientID: "cid",
	}, mcpauth.Tokens{
		AccessToken:  "host-custody-access-token",
		RefreshToken: "host-custody-refresh-never-leaks",
		ExpiresIn:    3600,
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}

	serviceHeaderToken = func(ctx context.Context, service string) (string, error) {
		sb := &mcpauth.ServiceBroker{Custody: custody, Client: mcpauth.TokenClient{}}
		return sb.EnsureFresh(ctx, service, mcpauth.ClientSecretSource{})
	}

	b := &broker{
		share: mcpauth.Share{
			Version:   1,
			Jail:      "jail-test",
			Workspace: t.TempDir(),
			WrittenAt: time.Now().UTC(),
			Once: []mcpauth.OnceServer{{
				Name:        "example-mcp",
				Identity:    strings.Repeat("a", 64),
				URL:         "https://mcp.example.test/mcp",
				AuthService: "example-svc",
			}},
		},
	}

	tok, err := b.header(context.Background(), "example-mcp")
	if err != nil {
		t.Fatalf("header: %v", err)
	}
	if tok != "host-custody-access-token" {
		t.Fatalf("header token = %q, want host-custody-access-token", tok)
	}
	if strings.Contains(tok, "host-custody-refresh-never-leaks") {
		t.Fatal("refresh_token leaked into header token")
	}
}
