package run

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/claudeview"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
	"github.com/mschulkind-oss/yolo-jail/internal/mcpauth"
	"github.com/mschulkind-oss/yolo-jail/internal/mcpauthdaemon"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/testtmp"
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

// HMA-D2 / c1: a header consumer with no native store (pi) keeps a canonical-only session: the
// share names no source store, so the pass never opens an agent's native store (ID-21). Deleting
// the header-only tier makes this session nil and fails here.
func TestHostOnceHeaderSessionHasNoSourceStore(t *testing.T) {
	pi := &packload.Pack{Name: "pi"}
	cfg, err := jsonx.Decode([]byte(`{"allow":{"mcp_servers":{"always":["slack"]}},"mcp_servers":{"slack":{"url":"https://mcp.slack.com/mcp","sign_in":"once"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	session, err := HostOnceHeaderSession(cfg.(*jsonx.OrderedMap), []*packload.Pack{pi}, t.TempDir(), t.TempDir(), nil, nil)
	if err != nil || session == nil {
		t.Fatalf("HostOnceHeaderSession = %v, %v; want a canonical-only session", session, err)
	}
	if stores := session.Stores(); len(stores) != 0 {
		t.Fatalf("Stores() = %v; want none", stores)
	}
	if session.share.Sources != nil {
		t.Fatalf("share.Sources = %v; want nil (canonical-only)", session.share.Sources)
	}
	none, err := HostOnceHeaderSession(&jsonx.OrderedMap{}, []*packload.Pack{pi}, t.TempDir(), t.TempDir(), nil, nil)
	if err != nil || none != nil {
		t.Fatalf("no once server: HostOnceHeaderSession = %v, %v; want none", none, err)
	}
}

// preLaunchFixture is one host user: a home whose Claude store holds a sentinel, a state root for
// the canonical store (loopholes.StateDirFor redirected there), one sign_in = "once" server, and
// a token endpoint the test answers with provider.
type preLaunchFixture struct {
	cfg         *jsonx.OrderedMap
	home        string
	stateDir    string
	claudeStore string
	sentinel    []byte
	tokenURL    string
	refreshes   atomic.Int32
}

func newPreLaunchFixture(t *testing.T, provider func(w http.ResponseWriter, r *http.Request)) *preLaunchFixture {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	f := &preLaunchFixture{home: t.TempDir(), stateDir: t.TempDir(), sentinel: []byte(`{"claudeAiOauth":{"accessToken":"login"}}`)}
	prev := loopholes.StateDirFor
	loopholes.StateDirFor = func(string) string { return f.stateDir }
	t.Cleanup(func() { loopholes.StateDirFor = prev })
	claudeDir := filepath.Join(f.home, ".claude")
	if err := os.MkdirAll(claudeDir, 0o700); err != nil {
		t.Fatal(err)
	}
	f.claudeStore = filepath.Join(claudeDir, ".credentials.json")
	if err := os.WriteFile(f.claudeStore, f.sentinel, 0o600); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			f.refreshes.Add(1)
			provider(w, r)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	f.tokenURL = srv.URL + "/token"
	cfg, err := jsonx.Decode([]byte(`{"packs":["claude"],"allow":{"mcp_servers":{"always":["slack"]}},"mcp_servers":{"slack":{"url":"` + srv.URL + `/mcp","sign_in":"once"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	f.cfg = cfg.(*jsonx.OrderedMap)
	return f
}

// seed writes the one canonical record for the fixture's server, with the given access-token
// expiry and state, and returns the server's identity from the same share the launch builds.
func (f *preLaunchFixture) seed(t *testing.T, pack *packload.Pack, state string, expiresAtMS int64) {
	t.Helper()
	share, err := HostHeaderShare(f.cfg, []*packload.Pack{pack}, f.home, f.home)
	if err != nil || len(share.Once) != 1 {
		t.Fatalf("HostHeaderShare = %d once servers, %v; want one", len(share.Once), err)
	}
	server := share.Once[0]
	rec := mcpauth.Record{Server: server.Name, Identity: server.Identity, URL: server.URL, Generation: 1, State: state,
		Entry: json.RawMessage(`{}`), AccessToken: "at-old", RefreshToken: "rt-old", ExpiresAtMS: expiresAtMS,
		ClientID: "client-1", TokenEndpoint: f.tokenURL, Issuer: f.tokenURL, RefreshedAt: time.Now().UTC().Format(time.RFC3339)}
	data, err := json.Marshal(mcpauth.CanonicalFile{Version: 1, Records: []mcpauth.Record{rec}})
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(f.stateDir, "once")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "records.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "records.lock"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

// record reads the fixture's canonical record back.
func (f *preLaunchFixture) record(t *testing.T) mcpauth.Record {
	t.Helper()
	store, err := mcpauth.NewOnceStore(filepath.Join(f.stateDir, "once"))
	if err != nil {
		t.Fatal(err)
	}
	file, err := store.Read()
	if err != nil || len(file.Records) != 1 {
		t.Fatalf("canonical records = %+v, err %v; want one", file.Records, err)
	}
	return file.Records[0]
}

// claudeUntouched fails if the Claude store the launch could have written has changed.
func (f *preLaunchFixture) claudeUntouched(t *testing.T) {
	t.Helper()
	data, err := os.ReadFile(f.claudeStore)
	if err != nil || string(data) != string(f.sentinel) {
		t.Fatalf("~/.claude/.credentials.json = %q, err %v; want it untouched", data, err)
	}
}

func rotatingProvider(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "at-new", "token_type": "Bearer", "expires_in": 3600, "refresh_token": "rt-rotated"})
}

// The early pre-launch pass renews an expired live record canonical-only: one redemption of the
// canonical refresh token, the rotated pair committed, and ~/.claude untouched (ID-21, HMA-D3).
func TestPreLaunchPassRenewsAnExpiredRecordWithoutTouchingClaude(t *testing.T) {
	f := newPreLaunchFixture(t, rotatingProvider)
	pi := shippedPack(t, "pi")
	f.seed(t, pi, "live", time.Now().Add(-time.Minute).UnixMilli())
	pass := StartHostOncePreLaunch(f.cfg, []*packload.Pack{pi}, f.home, nil)
	if pass == nil {
		t.Fatal("no pre-launch pass for an expired live record")
	}
	if err := pass.Finish(); err != nil {
		t.Fatal(err)
	}
	if n := f.refreshes.Load(); n != 1 {
		t.Fatalf("provider redemptions = %d, want 1", n)
	}
	if rec := f.record(t); rec.RefreshToken != "rt-rotated" || rec.AccessToken != "at-new" || rec.State != "live" {
		t.Fatalf("record = %+v, want the rotated pair committed and live", rec)
	}
	f.claudeUntouched(t)
}

// A provider slower than the launch's wait keeps refreshing in this process: the pass has not
// settled when the wait ends, and once the provider replies Finish returns with the rotated refresh
// token committed, so nothing is lost to an exit or exec.
func TestPreLaunchPassCommitsARotatedTokenAfterTheWaitExpires(t *testing.T) {
	arrived, release := make(chan struct{}), make(chan struct{})
	f := newPreLaunchFixture(t, func(w http.ResponseWriter, r *http.Request) {
		close(arrived)
		<-release
		rotatingProvider(w, r)
	})
	pi := shippedPack(t, "pi")
	f.seed(t, pi, "live", time.Now().Add(-time.Minute).UnixMilli())
	pass := StartHostOncePreLaunch(f.cfg, []*packload.Pack{pi}, f.home, nil)
	if pass == nil {
		t.Fatal("no pre-launch pass for an expired live record")
	}
	<-arrived
	if pass.Settled(10 * time.Millisecond) {
		t.Fatal("the pass settled while the provider had not replied; the launch would not wait")
	}
	close(release)
	if err := pass.Finish(); err != nil {
		t.Fatal(err)
	}
	if rec := f.record(t); rec.RefreshToken != "rt-rotated" {
		t.Fatalf("refresh token = %q after the late reply, want the rotated one committed", rec.RefreshToken)
	}
}

// A warm record (access token unexpired) and a record with no refresh token cause no provider
// request and no pass at all: a warm launch does zero pre-launch I/O (HMA-D3).
func TestPreLaunchPassSkipsWarmRecords(t *testing.T) {
	f := newPreLaunchFixture(t, rotatingProvider)
	pi := shippedPack(t, "pi")
	f.seed(t, pi, "live", time.Now().Add(time.Hour).UnixMilli())
	if pass := StartHostOncePreLaunch(f.cfg, []*packload.Pack{pi}, f.home, nil); pass != nil {
		t.Fatal("a warm record started a pre-launch pass")
	}
	if n := f.refreshes.Load(); n != 0 {
		t.Fatalf("provider requests = %d for a warm record, want 0", n)
	}
}

// A definitive refusal marks the record dead, and DeadNames names its server once the pass ends.
func TestPreLaunchPassMarksARefusedRecordDead(t *testing.T) {
	f := newPreLaunchFixture(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
	})
	pi := shippedPack(t, "pi")
	f.seed(t, pi, "live", time.Now().Add(-time.Minute).UnixMilli())
	pass := StartHostOncePreLaunch(f.cfg, []*packload.Pack{pi}, f.home, nil)
	if pass == nil {
		t.Fatal("no pre-launch pass for an expired live record")
	}
	_ = pass.Finish()
	if rec := f.record(t); rec.State != "dead" {
		t.Fatalf("record state = %q after a refusal, want dead", rec.State)
	}
	if dead := pass.DeadNames(); len(dead) != 1 || dead[0] != "slack" {
		t.Fatalf("DeadNames = %v, want [slack]", dead)
	}
}

// Under a credential view or a locked Keychain the source agent's native store is not captured,
// but its expired canonical record still renews through the Sources: [] header session.
func TestHostOnceHeaderSessionRenewsCanonicalWithoutNativeStore(t *testing.T) {
	f := newPreLaunchFixture(t, rotatingProvider)
	claude := shippedPack(t, "claude")
	f.seed(t, claude, "live", time.Now().Add(-time.Minute).UnixMilli())
	session, err := HostOnceHeaderSession(f.cfg, []*packload.Pack{claude}, f.home, t.TempDir(), nil, nil)
	if err != nil || session == nil {
		t.Fatalf("HostOnceHeaderSession = %v, %v; want a session", session, err)
	}
	if len(session.Stores()) != 0 {
		t.Fatalf("header session names native stores %v; want none", session.Stores())
	}
	if err := mcpauthdaemon.BoundaryPass(context.Background(), f.stateDir, session.share, nil); err != nil {
		t.Fatal(err)
	}
	if rec := f.record(t); rec.RefreshToken != "rt-rotated" {
		t.Fatalf("refresh token = %q, want the header session to renew canonically", rec.RefreshToken)
	}
	f.claudeUntouched(t)
}

// The session binds its wake socket for its run and passes the name and token to the child's
// environment; stop removes the socket directory (OQ-HMA1, HMA-D5).
func TestOnceSessionBindsAWakeSocketForItsRunAndRemovesItOnStop(t *testing.T) {
	base, err := os.MkdirTemp(testtmp.ShortDir(), "yj-once-wake-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(base) })
	t.Setenv("TMPDIR", base)
	state := t.TempDir()
	prevState := loopholes.StateDirFor
	loopholes.StateDirFor = func(string) string { return state }
	t.Cleanup(func() { loopholes.StateDirFor = prevState })
	prevServe, prevBoundary := onceServeWake, onceBoundaryPass
	t.Cleanup(func() { onceServeWake, onceBoundaryPass = prevServe, prevBoundary })
	onceServeWake = func(_ string, _ mcpauth.Share, _ func(string), stop <-chan struct{}, ready func(mcpauthdaemon.Renewer)) error {
		ready(func(string, time.Duration) error { return nil })
		<-stop
		return nil
	}
	onceBoundaryPass = func(context.Context, string, mcpauth.Share, func(string)) error { return nil }
	session := &OnceSession{share: mcpauth.Share{Once: []mcpauth.OnceServer{{Name: "slack"}}}}
	stop := session.Start()
	environ := session.Environ([]string{"KEEP=1"})
	socket, token := envValueIn(environ, mcpauthdaemon.WakeSocketEnv), envValueIn(environ, mcpauthdaemon.WakeTokenEnv)
	if envValueIn(environ, "KEEP") != "1" || socket == "" || len(token) != 64 {
		t.Fatalf("environ = %v, want the socket and a 64-hex token beside KEEP", environ)
	}
	dirInfo, err := os.Stat(filepath.Dir(socket))
	if err != nil || dirInfo.Mode().Perm() != 0o700 {
		t.Fatalf("socket directory = %v, %v; want 0700", dirInfo, err)
	}
	sockInfo, err := os.Stat(socket)
	if err != nil || sockInfo.Mode().Perm() != 0o600 {
		t.Fatalf("socket = %v, %v; want 0600", sockInfo, err)
	}
	stop()
	if _, err := os.Stat(filepath.Dir(socket)); !os.IsNotExist(err) {
		t.Fatalf("socket directory survived the session's stop: %v", err)
	}
}

// Without a started session the child's environment is unchanged.
func TestOnceSessionEnvironIsUnchangedBeforeItStarts(t *testing.T) {
	session := &OnceSession{}
	in := []string{"A=1"}
	if out := session.Environ(in); len(out) != 1 || out[0] != "A=1" {
		t.Fatalf("Environ = %v, want the input unchanged", out)
	}
}

func envValueIn(environ []string, name string) string {
	value := ""
	for _, kv := range environ {
		if k, v, ok := strings.Cut(kv, "="); ok && k == name {
			value = v
		}
	}
	return value
}
