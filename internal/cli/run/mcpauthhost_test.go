package run

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/claudeview"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/mcpauth"
	"github.com/mschulkind-oss/yolo-jail/internal/mcpauthdaemon"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

// ID-21: at `yolo host` on Linux the session adopts a sign_in = "once" server's sign-in from the
// real home's ~/.claude/.credentials.json, writes the fresh access token back there without the
// refresh token, and the canonical record names ~/.claude as its source store (ID-18), so a
// jail's bridge file that never held the entry is not a sign-out. Deleting the host's source
// resolver in HostOnceSession (the real home's store) adopts nothing and fails here.
func TestHostOnceSessionAdoptsFromTheRealHomesClaudeStore(t *testing.T) {
	t.Cleanup(SetOnceTierGOOSForTest("linux"))
	t.Setenv("HOME", t.TempDir())
	home := t.TempDir()
	refreshes := make(chan string, 4)
	var base string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/.well-known/oauth-authorization-server":
			_ = json.NewEncoder(w).Encode(map[string]any{"issuer": base, "token_endpoint": base + "/token"})
		case "/token":
			_ = r.ParseForm()
			refreshes <- r.PostForm.Get("refresh_token")
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "at-2", "token_type": "Bearer", "expires_in": 3600, "refresh_token": "rt-2"})
		default:
			http.NotFound(w, r)
		}
	}))
	base = srv.URL
	t.Cleanup(srv.Close)

	claudeDir := filepath.Join(home, ".claude")
	if err := os.MkdirAll(claudeDir, 0o700); err != nil {
		t.Fatal(err)
	}
	entry := map[string]any{"accessToken": "at-1", "refreshToken": "rt-1", "expiresAt": time.Now().Add(time.Hour).UnixMilli(),
		"clientId": "client-1", "issuer": base, "serverName": "plugin:slack:slack", "serverUrl": base + "/mcp"}
	doc, _ := json.Marshal(map[string]any{"claudeAiOauth": map[string]any{"accessToken": "login"},
		"mcpOAuth": map[string]any{"plugin:slack:slack|0000000000000000": entry}})
	store := filepath.Join(claudeDir, ".credentials.json")
	if err := os.WriteFile(store, doc, 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := jsonx.Decode([]byte(`{"packs":["claude"],"allow":{"mcp_servers":{"always":["slack"]}},"mcp_servers":{"slack":{"url":"` + base + `/mcp","sign_in":"once"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	claude := shippedPack(t, "claude")
	session, err := HostOnceSession(cfg.(*jsonx.OrderedMap), []*packload.Pack{claude}, claude, home, t.TempDir(), nil, nil, nil)
	if err != nil || session == nil {
		t.Fatalf("HostOnceSession = %v, %v; want a session", session, err)
	}
	if got := session.Stores(); len(got) != 1 || got[0] != store {
		t.Fatalf("the session's stores = %q, want the real home's %s", got, store)
	}
	state := t.TempDir()
	if err := mcpauthdaemon.BoundaryPass(context.Background(), state, session.share, nil); err != nil {
		t.Fatal(err)
	}
	if rt := <-refreshes; rt != "rt-1" {
		t.Fatalf("redeemed %q, want ~/.claude's own token", rt)
	}
	data, err := os.ReadFile(store)
	if err != nil {
		t.Fatal(err)
	}
	var back struct {
		Login map[string]any            `json:"claudeAiOauth"`
		MCP   map[string]map[string]any `json:"mcpOAuth"`
	}
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatal(err)
	}
	if e := back.MCP["plugin:slack:slack|0000000000000000"]; e["accessToken"] != "at-2" || e["refreshToken"] != nil {
		t.Fatalf("~/.claude's entry = %v, want the fresh access token and no refresh token", e)
	}
	if back.Login["accessToken"] != "login" {
		t.Fatalf("the Claude login beside the entry was touched: %v", back.Login)
	}
	once, err := mcpauth.NewOnceStore(filepath.Join(state, "once"))
	if err != nil {
		t.Fatal(err)
	}
	file, err := once.Read()
	if err != nil || len(file.Records) != 1 || file.Records[0].SourceDir != claudeDir {
		t.Fatalf("canonical records = %+v, err %v; want one whose source_dir is %s", file.Records, err, claudeDir)
	}
}

// The host session adopts only from the launched program's own pack, and nothing at all without
// a sign_in = "once" server: `yolo host -- pi` never writes into ~/.claude.
func TestHostOnceSessionKeepsNothingElse(t *testing.T) {
	claude := shippedPack(t, "claude")
	for name, tc := range map[string]struct {
		cfg   string
		agent *packload.Pack
	}{
		"no once server":     {`{"mcp_servers":{"slack":{"url":"https://mcp.slack.com/mcp"}}}`, claude},
		"another program":    {`{"mcp_servers":{"slack":{"url":"https://mcp.slack.com/mcp","sign_in":"once"}}}`, &packload.Pack{Name: "pi"}},
		"no launched pack":   {`{"mcp_servers":{"slack":{"url":"https://mcp.slack.com/mcp","sign_in":"once"}}}`, nil},
		"no mcp_servers key": {`{}`, claude},
	} {
		t.Run(name, func(t *testing.T) {
			cfg, err := jsonx.Decode([]byte(tc.cfg))
			if err != nil {
				t.Fatal(err)
			}
			session, err := HostOnceSession(cfg.(*jsonx.OrderedMap), []*packload.Pack{claude}, tc.agent, t.TempDir(), t.TempDir(), nil, nil, nil)
			if err != nil || session != nil {
				t.Fatalf("HostOnceSession = %v, %v; want none", session, err)
			}
		})
	}
}

// KH-D1 / kh3b: at `yolo host` on darwin, HostHeaderShare names Claude's login Keychain item as
// the once server's source, and mcpauthdaemon.ReadHostStatus reports it in source_stores. The
// security runner is a stub (no /usr/bin/security), and HostHeaderShare itself never reads it.
func TestHostHeaderShareNamesClaudesKeychainItemOnDarwin(t *testing.T) {
	t.Cleanup(setHostHeaderGOOSForTest("darwin"))
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USER", "tester")
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("CLAUDE_SECURESTORAGE_CONFIG_DIR", "")
	calls := stubKeychainSecurityForTest(t)

	cfg := keychainHeaderConfig(t)
	share, err := HostHeaderShare(cfg, []*packload.Pack{shippedPack(t, "claude")}, home, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if len(*calls) != 0 {
		t.Fatalf("HostHeaderShare ran the security command %v; it must stay read-only", *calls)
	}
	if len(share.Sources) != 1 || share.Sources[0].Keychain == nil {
		t.Fatalf("sources = %+v, want one Claude Keychain source", share.Sources)
	}
	if got := share.Sources[0].Keychain.Service; got != "Claude Code-credentials" {
		t.Fatalf("service = %q, want the default Claude service", got)
	}
	rows := mcpauthdaemon.ReadHostStatus(t.TempDir(), share, "slack")
	if len(rows) != 1 {
		t.Fatalf("status rows = %v, want the slack row", rows)
	}
	stores, _ := rows[0]["source_stores"].([]any)
	if len(stores) != 1 {
		t.Fatalf("source_stores = %v, want the Keychain item", rows[0]["source_stores"])
	}
	want := "Claude Code in your login keychain (Claude Code-credentials)"
	if got := stores[0].(map[string]any)["path"]; got != want {
		t.Fatalf("source_stores path = %v, want %q", got, want)
	}
}

// The credential view (CLAUDE_SECURESTORAGE_CONFIG_DIR, CL-D27) keeps Claude's store a file, so the
// darwin Keychain item is not attached, and a non-Claude pack never gets a darwin source.
func TestHostHeaderShareDarwinSourceExclusions(t *testing.T) {
	t.Cleanup(setHostHeaderGOOSForTest("darwin"))
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USER", "tester")
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	calls := stubKeychainSecurityForTest(t)
	cfg := keychainHeaderConfig(t)

	t.Run("credential view", func(t *testing.T) {
		t.Setenv(claudeview.SecureStorageEnv, filepath.Join(home, "view"))
		share, err := HostHeaderShare(cfg, []*packload.Pack{shippedPack(t, "claude")}, home, t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		if len(share.Sources) != 0 {
			t.Fatalf("sources = %+v, want none under the credential view", share.Sources)
		}
		rows := mcpauthdaemon.ReadHostStatus(t.TempDir(), share, "slack")
		if stores, _ := rows[0]["source_stores"].([]any); len(stores) != 0 {
			t.Fatalf("source_stores = %v, want none under the credential view", stores)
		}
	})
	t.Run("non-Claude pack", func(t *testing.T) {
		share, err := HostHeaderShare(cfg, []*packload.Pack{shippedPack(t, "codex")}, home, t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		for _, src := range share.Sources {
			if src.Keychain != nil || src.Pack != "codex" && src.Pack != "claude" {
				t.Fatalf("source %+v: a non-Claude pack must have no darwin source", src)
			}
			if src.Pack == "codex" {
				t.Fatalf("source %+v: codex got a source on darwin", src)
			}
		}
	})
	if len(*calls) != 0 {
		t.Fatalf("the security command ran %v; HostHeaderShare must not read it", *calls)
	}
}

// setHostHeaderGOOSForTest stands in for a host OS and returns the restore function.
func setHostHeaderGOOSForTest(goos string) func() {
	prev := hostHeaderGOOS
	hostHeaderGOOS = goos
	return func() { hostHeaderGOOS = prev }
}

// stubKeychainSecurityForTest replaces the security runner with one that answers "absent" (exit 44)
// and records every call, so no test reaches the real /usr/bin/security.
func stubKeychainSecurityForTest(t *testing.T) *[][]string {
	calls := &[][]string{}
	t.Cleanup(mcpauth.SetKeychainSecurityRunnerForTest(func(_ context.Context, args []string, _ io.Reader) ([]byte, int, error) {
		*calls = append(*calls, args)
		return nil, 44, nil
	}))
	return calls
}

func keychainHeaderConfig(t *testing.T) *jsonx.OrderedMap {
	t.Helper()
	cfg, err := jsonx.Decode([]byte(`{"packs":["claude","codex"],"allow":{"mcp_servers":{"always":["slack"]}},"mcp_servers":{"slack":{"url":"https://mcp.slack.com/mcp","sign_in":"once"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	return cfg.(*jsonx.OrderedMap)
}
