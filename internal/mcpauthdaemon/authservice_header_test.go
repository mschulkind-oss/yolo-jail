package mcpauthdaemon

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/mcpauth"
)

// TestHeaderAuthServiceRevokedLiveRefusesBeforeCustody pins c1 for the MCP header route: a
// revoked grant refuses the header before the host custody store is read.
func TestHeaderAuthServiceRevokedLiveRefusesBeforeCustody(t *testing.T) {
	origTok, origLive := serviceHeaderToken, liveAuthServiceGrant
	defer func() { serviceHeaderToken, liveAuthServiceGrant = origTok, origLive }()
	liveAuthServiceGrant = func(string, string) error { return errors.New("not granted") }
	called := false
	serviceHeaderToken = func(context.Context, string) (string, error) { called = true; return "should-not-leave", nil }
	b := &broker{share: mcpauth.Share{Version: 1, Jail: "jail-test", Workspace: t.TempDir(), WrittenAt: time.Now().UTC(),
		Once: []mcpauth.OnceServer{{Name: "example-mcp", Identity: strings.Repeat("a", 64), URL: "https://mcp.example.test/mcp", AuthService: "example-svc"}}}}
	if _, err := b.header(context.Background(), "example-mcp"); err == nil || called {
		t.Fatalf("revoked header issued: err=%v custodyRead=%v", err, called)
	}
}

func TestHeaderAuthServiceUsesHostCustody(t *testing.T) {
	orig := serviceHeaderToken
	defer func() { serviceHeaderToken = orig }()
	origLive := liveAuthServiceGrant
	defer func() { liveAuthServiceGrant = origLive }()
	liveAuthServiceGrant = func(string, string) error { return nil }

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
