package mcpauthdaemon

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/mcpauth"
)

// TestHeaderAuthServiceTwoWorkspaceIsolationAndLiveRevocation pins c5/c7 for mcp-auth: two
// workspace brokers name the same auth_service. Only workspace A is granted live, so concurrent
// header requests from B never read host custody, A keeps its header, and revoking A refuses its
// next header before custody is read.
func TestHeaderAuthServiceTwoWorkspaceIsolationAndLiveRevocation(t *testing.T) {
	var mu sync.Mutex
	granted := map[string]bool{"/wa": true}
	origLive, origTok := liveAuthServiceGrant, serviceHeaderToken
	defer func() { liveAuthServiceGrant, serviceHeaderToken = origLive, origTok }()
	liveAuthServiceGrant = func(workspace, _ string) error {
		mu.Lock()
		defer mu.Unlock()
		if !granted[workspace] {
			return errors.New("not granted to " + workspace)
		}
		return nil
	}
	var custodyReads atomic.Int64
	serviceHeaderToken = func(context.Context, string) (string, error) {
		custodyReads.Add(1)
		return "host-access-token", nil
	}
	mk := func(ws string) *broker {
		return &broker{share: mcpauth.Share{Version: 1, Jail: "jail-" + ws, Workspace: ws, WrittenAt: time.Now().UTC(),
			Once: []mcpauth.OnceServer{{Name: "example-mcp", Identity: strings.Repeat("a", 64),
				URL: "https://mcp.example.test/mcp", AuthService: "example-svc"}}}}
	}
	a, b := mk("/wa"), mk("/wb")

	var wg sync.WaitGroup
	var aOK, bOK atomic.Int64
	for i := 0; i < 16; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			if tok, err := a.header(context.Background(), "example-mcp"); err == nil && tok == "host-access-token" {
				aOK.Add(1)
			}
		}()
		go func() {
			defer wg.Done()
			if _, err := b.header(context.Background(), "example-mcp"); err == nil {
				bOK.Add(1)
			}
		}()
	}
	wg.Wait()
	if aOK.Load() != 16 || bOK.Load() != 0 {
		t.Fatalf("A served %d/16, B served %d/16 (B must be refused)", aOK.Load(), bOK.Load())
	}
	if custodyReads.Load() != 16 {
		t.Fatalf("custody reads = %d, want 16: B must never read host custody", custodyReads.Load())
	}

	mu.Lock()
	delete(granted, "/wa")
	mu.Unlock()
	if _, err := a.header(context.Background(), "example-mcp"); err == nil {
		t.Fatal("revoked workspace A still received a header")
	}
	if custodyReads.Load() != 16 {
		t.Fatal("revoked header read host custody before refusing")
	}
}
