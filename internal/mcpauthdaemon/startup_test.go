package mcpauthdaemon

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/mcpauth"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
)

func TestMCPAuthSeedRespectsOneAbsoluteStartupBudgetAcrossNativeLock(t *testing.T) {
	for _, tc := range []struct {
		name      string
		budget    time.Duration
		releaseIn time.Duration
		wantError bool
	}{
		{name: "lock released within allowance", budget: 5 * time.Second, releaseIn: 25 * time.Millisecond, wantError: false},
		{name: "lock outlives total startup budget", budget: 50 * time.Millisecond, wantError: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			workspace, state := t.TempDir(), t.TempDir()
			native := filepath.Join(workspace, ".yolo", "home", "codex")
			if err := os.MkdirAll(filepath.Join(native, "mcp-oauth-locks"), 0o700); err != nil {
				t.Fatal(err)
			}
			lock, err := os.OpenFile(filepath.Join(native, "mcp-oauth-locks", "file-store.lock"), os.O_CREATE|os.O_RDWR, 0o600)
			if err != nil {
				t.Fatal(err)
			}
			defer lock.Close()
			if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
				t.Fatal(err)
			}
			defer func() { _ = syscall.Flock(int(lock.Fd()), syscall.LOCK_UN) }()
			derive, err := filepath.Abs(filepath.Join("..", "..", "packs", "codex", "derive.lua"))
			if err != nil {
				t.Fatal(err)
			}
			decl := packdecl.MCPAuth{Format: "json", EmptyStore: "delete", Lock: &packdecl.MCPAuthLock{Protocol: "flock", Path: "mcp-oauth-locks/file-store.lock"}, Fields: packdecl.MCPAuthFields{AccessToken: "access_token", RefreshToken: "refresh_token"}}
			id := strings.Repeat("a", 64)
			share := mcpauth.Share{Workspace: workspace, Replicas: []mcpauth.Replica{{Pack: "codex", DeriveFile: derive, Root: []string{"home", "codex"}, Store: ".credentials.json", Lock: *decl.Lock, Decl: decl, Shared: []mcpauth.SharedEntry{{Name: "linear", Identity: id, URL: "https://mcp.example/linear", Key: "linear|1111111111111111"}}}}}
			canonical, err := mcpauth.NewCanonicalStore(state)
			if err != nil {
				t.Fatal(err)
			}
			entry := json.RawMessage(`{"server_url":"https://mcp.example/linear","access_token":"fake-access","refresh_token":"fake-refresh"}`)
			if err := canonical.WithLock(func(f *mcpauth.CanonicalFile) error {
				f.Records = []mcpauth.Record{{Server: "linear", Identity: id, URL: "https://mcp.example/linear", Generation: 1, State: "live", Entry: entry}}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			b := broker{share: share, canonical: canonical}
			if err := b.loadScripts(); err != nil {
				t.Fatal(err)
			}
			b.startupDeadline = time.Now().Add(tc.budget)
			var released chan struct{}
			if tc.releaseIn > 0 {
				released = make(chan struct{})
				time.AfterFunc(tc.releaseIn, func() {
					_ = syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
					close(released)
				})
			}
			err = b.seed()
			if released != nil {
				<-released
			} else {
				_ = syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
			}
			if tc.wantError && err == nil {
				t.Fatal("seed ignored its absolute startup budget")
			}
			if !tc.wantError && err != nil {
				t.Fatalf("lock released within allowance: %v", err)
			}
			if tc.wantError {
				if _, err := os.Stat(filepath.Join(native, ".credentials.json")); !os.IsNotExist(err) {
					t.Fatal("late seed wrote an access token")
				}
			}
		})
	}
}
