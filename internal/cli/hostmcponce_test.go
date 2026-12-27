package cli

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/claudesecurity"
	"github.com/mschulkind-oss/yolo-jail/internal/claudeview"
	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
	"github.com/mschulkind-oss/yolo-jail/internal/mcpauth"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

const hostOnceSlackConfig = `{"packs": ["claude"], "allow": {"mcp_servers": {"always": ["slack"]}}, "mcp_servers": {"slack": {"url": "https://mcp.slack.com/mcp", "sign_in": "once"}}}`

// recordHostOnce stands in for the session's poll: it records each session started, and whether
// its stop (the last pass) ran.
func recordHostOnce(t *testing.T) (started *[]*run.OnceSession, stopped *int) {
	t.Helper()
	started, stopped = new([]*run.OnceSession), new(int)
	prev := hostOnceStart
	t.Cleanup(func() { hostOnceStart = prev })
	hostOnceStart = func(s *run.OnceSession) func() {
		*started = append(*started, s)
		return func() { *stopped++ }
	}
	return started, stopped
}

func setHostOnceGOOS(t *testing.T, goos string) {
	t.Helper()
	// A jail's own Claude bridge variable would point the program elsewhere than ~/.claude.
	t.Setenv(claudeview.SecureStorageEnv, "")
	prev := hostOnceGOOS
	t.Cleanup(func() { hostOnceGOOS = prev })
	hostOnceGOOS = goos
	t.Cleanup(run.SetOnceTierGOOSForTest(goos))
}

// ID-21 (OQ-MA10, ruled on by default): `yolo host -- claude` on Linux keeps a sign_in = "once"
// server for the session's length on the real home's ~/.claude store, so it stays resident
// rather than exec'ing the program, and runs the last pass once the program has exited. Deleting
// the host launch's call to the session, or the resident branch, fails here.
func TestHostLaunchOnLinuxKeepsTheOneSignInForTheSession(t *testing.T) {
	setHostOnceGOOS(t, "linux")
	started, stopped := recordHostOnce(t)
	rc, env, errs := hostGateRunIn(t, hostOnceSlackConfig, nil, nil, "claude", nil)
	if rc != 0 {
		t.Fatalf("rc = %d:\n%s", rc, errs)
	}
	if env != nil {
		t.Fatalf("the launch exec'd the program, so nothing kept the sign-in while it ran:\n%s", errs)
	}
	if len(*started) != 1 || *stopped != 1 {
		t.Fatalf("sessions started = %d, stopped = %d; want one, ended after the program\n%s", len(*started), *stopped, errs)
	}
	want := filepath.Join(paths.Home(), ".claude", ".credentials.json")
	if got := (*started)[0].Stores(); len(got) != 1 || got[0] != want {
		t.Fatalf("the session's store = %q, want the real home's %s", got, want)
	}
	if (*started)[0].Names() != "slack" {
		t.Fatalf("the session keeps %q, want slack", (*started)[0].Names())
	}
	for _, want := range []string{"MCP one sign-in: slack signs in once", "~/.claude/.credentials.json", "yolo audit --service mcp-auth"} {
		if !strings.Contains(errs, want) {
			t.Errorf("the host launch does not say %q:\n%s", want, errs)
		}
	}
	if strings.Contains(errs, "is not kept") {
		t.Errorf("the Linux launch still says the tier is not kept:\n%s", errs)
	}
}

// On a Mac, non-Claude packs (e.g. codex) still keep no MCP one sign-in at yolo host, the
// launch says so naming the Keychain and the jail launch that keeps it, and the program is
// exec'd as before. Deleting the non-Claude darwin branch fails here.
func TestHostLaunchOnAMacSaysTheOneSignInIsNotKeptHere(t *testing.T) {
	setHostOnceGOOS(t, "darwin")
	started, _ := recordHostOnce(t)
	const codexSlackConfig = `{"packs": ["codex"], "allow": {"mcp_servers": {"always": ["slack"]}}, "mcp_servers": {"slack": {"url": "https://mcp.slack.com/mcp", "sign_in": "once"}}}`
	rc, env, errs := hostGateRunIn(t, codexSlackConfig, nil, nil, "codex", nil)
	if rc != 0 {
		t.Fatalf("rc = %d:\n%s", rc, errs)
	}
	if env == nil || len(*started) != 0 {
		t.Fatalf("a Mac launch started a session or did not exec:\n%s", errs)
	}
	for _, want := range []string{"MCP one sign-in is not kept at yolo host on macOS: slack", "Keychain", "`yolo -- codex`"} {
		if !strings.Contains(errs, want) {
			t.Errorf("the host launch does not say %q:\n%s", want, errs)
		}
	}
	if strings.Contains(errs, "OQ-MA10") {
		t.Errorf("the line still calls the ruling pending:\n%s", errs)
	}
}

// Without a one-sign-in server, or for a program whose pack keeps no MCP sign-ins, nothing is
// said, nothing is started, and the program is exec'd.
func TestHostLaunchIsSilentWithoutAOneSignInServer(t *testing.T) {
	setHostOnceGOOS(t, "linux")
	for name, cfg := range map[string]string{
		"no once server": `{"packs": ["claude"], "mcp_servers": {"slack": {"url": "https://mcp.slack.com/mcp"}}}`,
	} {
		t.Run(name, func(t *testing.T) {
			started, _ := recordHostOnce(t)
			_, env, errs := hostGateRunIn(t, cfg, nil, nil, "claude", nil)
			if strings.Contains(errs, "MCP one sign-in") {
				t.Errorf("the line was printed:\n%s", errs)
			}
			if env == nil || len(*started) != 0 {
				t.Errorf("a session started or the program was not exec'd:\n%s", errs)
			}
		})
	}
}

// Under the Claude credential view the program keeps its sign-ins in the managed view directory,
// not ~/.claude, so the tier is not kept there, as in a jail's credential-view mode (ID-16).
// Deleting the view check fails here.
func TestHostOnceSignInIsNotKeptUnderTheCredentialView(t *testing.T) {
	setHostOnceGOOS(t, "linux")
	cfg, err := jsonx.Decode([]byte(hostOnceSlackConfig))
	if err != nil {
		t.Fatal(err)
	}
	root, err := filepath.Abs(filepath.Join("..", "..", "packs", "claude"))
	if err != nil {
		t.Fatal(err)
	}
	claude, problems := packload.LoadDirForUse(root, "claude")
	if len(problems) != 0 {
		t.Fatal(problems)
	}
	launch := &hostComposition{agent: "claude", cfg: cfg.(*jsonx.OrderedMap), packs: []*packload.Pack{claude}, workspace: t.TempDir()}
	var errs strings.Builder
	environ := []string{claudeview.SecureStorageEnv + "=/state/host-agents/claude"}
	// HMA-D2: under the view the native store is not captured, but a canonical-only session still
	// refreshes the existing records, with no native store to write.
	s := hostOnceSignIn(launch, environ, nil, &errs)
	if s == nil || len(s.Stores()) != 0 {
		t.Fatalf("want a canonical-only session under the credential view, got %v:\n%s", s, errs.String())
	}
	if !strings.Contains(errs.String(), "native-store capture is off") || !strings.Contains(errs.String(), claudeview.SwitchEnv) {
		t.Errorf("the launch does not say why native capture is off:\n%s", errs.String())
	}
	// Without the view's variable, the same composition captures the native store.
	errs.Reset()
	if s := hostOnceSignIn(launch, nil, nil, &errs); s == nil || len(s.Stores()) == 0 {
		t.Fatalf("no native session without the view:\n%s", errs.String())
	}
}

func loadClaudeHostOnceFixture(t *testing.T) *hostComposition {
	t.Helper()
	cfg, err := jsonx.Decode([]byte(hostOnceSlackConfig))
	if err != nil {
		t.Fatal(err)
	}
	root, err := filepath.Abs(filepath.Join("..", "..", "packs", "claude"))
	if err != nil {
		t.Fatal(err)
	}
	claude, problems := packload.LoadDirForUse(root, "claude")
	if len(problems) != 0 {
		t.Fatal(problems)
	}
	return &hostComposition{agent: "claude", cfg: cfg.(*jsonx.OrderedMap), packs: []*packload.Pack{claude}, workspace: t.TempDir()}
}

func TestHostOnceSignInOnDarwinClaudeKeychain(t *testing.T) {
	t.Run("default env with SourceParsed", func(t *testing.T) {
		setHostOnceGOOS(t, "darwin")
		var probedArgs [][]string
		t.Cleanup(run.SetHostOnceKeychainRunnerForTest(func(_ context.Context, args []string, _ io.Reader) ([]byte, int, error) {
			probedArgs = append(probedArgs, append([]string(nil), args...))
			return []byte(`{"claudeAiOauth":{"accessToken":"login"}}`), 0, nil
		}))
		launch := loadClaudeHostOnceFixture(t)
		var errs strings.Builder
		environ := []string{"HOME=" + t.TempDir(), "USER=alice"}
		s := hostOnceSignIn(launch, environ, nil, &errs)
		if s == nil {
			t.Fatalf("hostOnceSignIn = nil, errs:\n%s", errs.String())
		}
		wantArgs := []string{"find-generic-password", "-a", "alice", "-s", "Claude Code-credentials", "-w"}
		if len(probedArgs) != 1 || !slices.Equal(probedArgs[0], wantArgs) {
			t.Fatalf("probed args = %q, want %q", probedArgs, wantArgs)
		}
		if got := s.Stores(); len(got) != 1 || got[0] != "Claude Code in your login keychain (Claude Code-credentials)" {
			t.Fatalf("Stores() = %q", got)
		}
		wantStart := "yolo host: MCP one sign-in: slack signs in once for every jail and host session on this machine. " +
			"yolo takes claude's sign-in over from Claude Code in your login keychain (Claude Code-credentials) " +
			"and refreshes it while claude runs, and once more when it ends, writing only that server's entry, " +
			"under claude's own lock; so this launch stays resident instead of exec'ing claude. " +
			"Follow it with `yolo audit --service mcp-auth`"
		if !strings.Contains(errs.String(), wantStart) {
			t.Errorf("disclosure = %q, want %q", errs.String(), wantStart)
		}
	})

	t.Run("SourceAbsent still starts session", func(t *testing.T) {
		setHostOnceGOOS(t, "darwin")
		var probeCount int
		t.Cleanup(run.SetHostOnceKeychainRunnerForTest(func(_ context.Context, _ []string, _ io.Reader) ([]byte, int, error) {
			probeCount++
			return nil, 44, nil
		}))
		launch := loadClaudeHostOnceFixture(t)
		var errs strings.Builder
		environ := []string{"HOME=" + t.TempDir(), "USER=alice"}
		s := hostOnceSignIn(launch, environ, nil, &errs)
		if s == nil {
			t.Fatalf("hostOnceSignIn = nil on SourceAbsent, errs:\n%s", errs.String())
		}
		if probeCount != 1 {
			t.Fatalf("probeCount = %d, want 1", probeCount)
		}
		if !strings.Contains(errs.String(), "Claude Code in your login keychain (Claude Code-credentials)") {
			t.Errorf("disclosure missing keychain store:\n%s", errs.String())
		}
	})

	t.Run("custom CLAUDE_CONFIG_DIR derives hashed service", func(t *testing.T) {
		setHostOnceGOOS(t, "darwin")
		customDir := filepath.Join(t.TempDir(), "custom-claude")
		wantService := claudesecurity.ViewService(customDir)
		var probedArgs [][]string
		t.Cleanup(run.SetHostOnceKeychainRunnerForTest(func(_ context.Context, args []string, _ io.Reader) ([]byte, int, error) {
			probedArgs = append(probedArgs, append([]string(nil), args...))
			return []byte(`{}`), 0, nil
		}))
		launch := loadClaudeHostOnceFixture(t)
		var errs strings.Builder
		environ := []string{"HOME=" + t.TempDir(), "USER=alice", "CLAUDE_CONFIG_DIR=" + customDir}
		s := hostOnceSignIn(launch, environ, nil, &errs)
		if s == nil {
			t.Fatalf("hostOnceSignIn = nil, errs:\n%s", errs.String())
		}
		wantArgs := []string{"find-generic-password", "-a", "alice", "-s", wantService, "-w"}
		if len(probedArgs) != 1 || !slices.Equal(probedArgs[0], wantArgs) {
			t.Fatalf("probed args = %q, want %q", probedArgs, wantArgs)
		}
		if !strings.Contains(errs.String(), "Claude Code in your login keychain ("+wantService+")") {
			t.Errorf("disclosure missing hashed service %q:\n%s", wantService, errs.String())
		}
	})

	t.Run("invalid USER falls back to claude-code-user", func(t *testing.T) {
		setHostOnceGOOS(t, "darwin")
		var probedArgs [][]string
		t.Cleanup(run.SetHostOnceKeychainRunnerForTest(func(_ context.Context, args []string, _ io.Reader) ([]byte, int, error) {
			probedArgs = append(probedArgs, append([]string(nil), args...))
			return []byte(`{}`), 0, nil
		}))
		launch := loadClaudeHostOnceFixture(t)
		var errs strings.Builder
		environ := []string{"HOME=" + t.TempDir(), "USER=bad user!"}
		s := hostOnceSignIn(launch, environ, nil, &errs)
		if s == nil {
			t.Fatalf("hostOnceSignIn = nil, errs:\n%s", errs.String())
		}
		wantArgs := []string{"find-generic-password", "-a", "claude-code-user", "-s", "Claude Code-credentials", "-w"}
		if len(probedArgs) != 1 || !slices.Equal(probedArgs[0], wantArgs) {
			t.Fatalf("probed args = %q, want %q", probedArgs, wantArgs)
		}
	})

	t.Run("credential view precedence on darwin never probes Keychain", func(t *testing.T) {
		setHostOnceGOOS(t, "darwin")
		var probeCount int
		t.Cleanup(run.SetHostOnceKeychainRunnerForTest(func(_ context.Context, _ []string, _ io.Reader) ([]byte, int, error) {
			probeCount++
			return nil, 0, nil
		}))
		launch := loadClaudeHostOnceFixture(t)
		var errs strings.Builder
		environ := []string{claudeview.SecureStorageEnv + "=/state/host-agents/claude", "USER=alice"}
		if s := hostOnceSignIn(launch, environ, nil, &errs); s == nil || len(s.Stores()) != 0 {
			t.Fatal("want a canonical-only session under the credential view on darwin")
		}
		if probeCount != 0 {
			t.Fatalf("probeCount = %d, want 0 under credential view", probeCount)
		}
		if !strings.Contains(errs.String(), "native-store capture is off") || !strings.Contains(errs.String(), claudeview.SwitchEnv) {
			t.Errorf("launch did not print credential-view line:\n%s", errs.String())
		}
	})

	t.Run("initial SourceUnavailable prints 3.3 line and returns nil", func(t *testing.T) {
		setHostOnceGOOS(t, "darwin")
		var probeCount int
		t.Cleanup(run.SetHostOnceKeychainRunnerForTest(func(_ context.Context, _ []string, _ io.Reader) ([]byte, int, error) {
			probeCount++
			return nil, 36, nil
		}))
		launch := loadClaudeHostOnceFixture(t)
		var errs strings.Builder
		environ := []string{"HOME=" + t.TempDir(), "USER=alice"}
		if s := hostOnceSignIn(launch, environ, nil, &errs); s == nil || len(s.Stores()) != 0 {
			t.Fatal("want a canonical-only session despite SourceUnavailable")
		}
		if probeCount != 1 {
			t.Fatalf("probeCount = %d, want 1", probeCount)
		}
		wantOff := "yolo host: MCP one sign-in: native-store capture is off for this launch (macOS did not unlock " +
			"your login keychain (Claude Code-credentials))"
		if !strings.Contains(errs.String(), wantOff) {
			t.Errorf("output = %q, want %q", errs.String(), wantOff)
		}
	})
}

func TestHostLaunchOnDarwinClaudeEndToEnd(t *testing.T) {
	t.Run("SourceParsed stays resident and prints 3.5 line", func(t *testing.T) {
		setHostOnceGOOS(t, "darwin")
		t.Setenv("USER", "alice")
		t.Setenv("CLAUDE_CONFIG_DIR", "")
		t.Cleanup(run.SetHostOnceKeychainRunnerForTest(func(_ context.Context, _ []string, _ io.Reader) ([]byte, int, error) {
			return []byte(`{"claudeAiOauth":{"accessToken":"login"}}`), 0, nil
		}))
		started, stopped := recordHostOnce(t)
		rc, env, errs := hostGateRunIn(t, hostOnceSlackConfig, nil, nil, "claude", nil)
		if rc != 0 {
			t.Fatalf("rc = %d:\n%s", rc, errs)
		}
		if env != nil {
			t.Fatalf("launch exec'd instead of staying resident:\n%s", errs)
		}
		if len(*started) != 1 || *stopped != 1 {
			t.Fatalf("sessions started = %d, stopped = %d; want 1, 1\n%s", len(*started), *stopped, errs)
		}
		if !strings.Contains(errs, "Claude Code in your login keychain (Claude Code-credentials)") {
			t.Errorf("disclosure missing keychain store:\n%s", errs)
		}
	})

	t.Run("SourceUnavailable stays resident with a canonical-only session and says so", func(t *testing.T) {
		setHostOnceGOOS(t, "darwin")
		t.Setenv("USER", "alice")
		t.Setenv("CLAUDE_CONFIG_DIR", "")
		t.Cleanup(run.SetHostOnceKeychainRunnerForTest(func(_ context.Context, _ []string, _ io.Reader) ([]byte, int, error) {
			return nil, 36, nil
		}))
		started, _ := recordHostOnce(t)
		rc, env, errs := hostGateRunIn(t, hostOnceSlackConfig, nil, nil, "claude", nil)
		if rc != 0 {
			t.Fatalf("rc = %d:\n%s", rc, errs)
		}
		if env != nil || len(*started) != 1 {
			t.Fatalf("SourceUnavailable must stay resident with one canonical-only session; exec=%v started=%d:\n%s", env != nil, len(*started), errs)
		}
		if !strings.Contains(errs, "macOS did not unlock your login keychain (Claude Code-credentials)") {
			t.Errorf("output missing 3.3 line:\n%s", errs)
		}
	})
}

// HMA-D2 / c6: `yolo host -- pi` is a non-source header consumer with no mcp_auth store; it keeps
// a canonical-only session (no native stores) instead of none.
func TestHostOnceSignInForPiIsCanonicalOnly(t *testing.T) {
	setHostOnceGOOS(t, "linux")
	cfg, err := jsonx.Decode([]byte(hostOnceSlackConfig))
	if err != nil {
		t.Fatal(err)
	}
	root, err := filepath.Abs(filepath.Join("..", "..", "packs", "pi"))
	if err != nil {
		t.Fatal(err)
	}
	pi, problems := packload.LoadDirForUse(root, "pi")
	if len(problems) != 0 {
		t.Fatal(problems)
	}
	launch := &hostComposition{agent: "pi", cfg: cfg.(*jsonx.OrderedMap), packs: []*packload.Pack{pi}, workspace: t.TempDir()}
	var errs strings.Builder
	s := hostOnceSignIn(launch, nil, nil, &errs)
	if s == nil {
		t.Fatalf("pi got no canonical-only session:\n%s", errs.String())
	}
	if len(s.Stores()) != 0 {
		t.Fatalf("pi session names native stores %v; want none (Sources: [])", s.Stores())
	}
	if strings.Contains(errs.String(), "native-store capture is off") {
		t.Errorf("a header consumer has no native store to turn off:\n%s", errs.String())
	}
}

// c4: a dead record names the plain sign-in point only when host_apply_on_launch is off; on, the
// apply gate renders it and the launch says nothing.
func TestHostOnceDeadNoticeDependsOnHostApplyOnLaunch(t *testing.T) {
	var off strings.Builder
	hostOnceDeadNotice(&off, []string{"slack"}, false)
	if !strings.Contains(off.String(), "yolo host apply --assert") || !strings.Contains(off.String(), "slack") {
		t.Errorf("disabled: want the apply remedy naming slack, got %q", off.String())
	}
	var on strings.Builder
	hostOnceDeadNotice(&on, []string{"slack"}, true)
	if on.Len() != 0 {
		t.Errorf("enabled: the gate renders the plain point, want no notice, got %q", on.String())
	}
	var none strings.Builder
	hostOnceDeadNotice(&none, nil, false)
	if none.Len() != 0 {
		t.Errorf("no dead record: want no notice, got %q", none.String())
	}
}

// hostOnceRenewFixture is one host user with a sign_in = "once" server whose canonical record the
// test seeds expired. Its token endpoint answers with provider and counts redemptions, so a test
// can see the launch's pass reach the provider, and what it committed.
type hostOnceRenewFixture struct {
	cfg       *jsonx.OrderedMap
	cfgText   string
	stateDir  string
	refreshes atomic.Int32
	tokenURL  string
}

func newHostOnceRenewFixture(t *testing.T, agent string, applyOn bool, provider http.HandlerFunc) *hostOnceRenewFixture {
	t.Helper()
	f := &hostOnceRenewFixture{stateDir: t.TempDir()}
	prev := loopholes.StateDirFor
	loopholes.StateDirFor = func(string) string { return f.stateDir }
	t.Cleanup(func() { loopholes.StateDirFor = prev })
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/token" {
			http.NotFound(w, r)
			return
		}
		f.refreshes.Add(1)
		provider(w, r)
	}))
	t.Cleanup(srv.Close)
	f.tokenURL = srv.URL + "/token"
	apply := "false"
	if applyOn {
		apply = "true"
	}
	// host_management is set here, so hostGateHome does not prepend a second copy of the keys.
	f.cfgText = `{"host_management":"own","host_apply_on_launch":` + apply + `,"packs":["` + agent + `"],` +
		`"allow":{"mcp_servers":{"always":["slack"]}},"mcp_servers":{"slack":{"url":"` + srv.URL + `/mcp","sign_in":"once"}}}`
	cfg, err := jsonx.Decode([]byte(f.cfgText))
	if err != nil {
		t.Fatal(err)
	}
	f.cfg = cfg.(*jsonx.OrderedMap)
	return f
}

// seed writes the canonical record for slack, expired when expiresAtMS is past, as the launch's
// share would name it under home.
func (f *hostOnceRenewFixture) seed(t *testing.T, home string, pack *packload.Pack, expiresAtMS int64) {
	t.Helper()
	share, err := run.HostHeaderShare(f.cfg, []*packload.Pack{pack}, home, home)
	if err != nil || len(share.Once) != 1 {
		t.Fatalf("HostHeaderShare = %d once servers, %v; want one", len(share.Once), err)
	}
	server := share.Once[0]
	rec := mcpauth.Record{Server: server.Name, Identity: server.Identity, URL: server.URL, Generation: 1, State: "live",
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

// record reads the canonical record back; the test fails unless exactly one is stored.
func (f *hostOnceRenewFixture) record(t *testing.T) mcpauth.Record {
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

// hostOnceRotating answers a refresh with a rotated pair, as a healthy provider does.
func hostOnceRotating(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "at-new", "token_type": "Bearer", "expires_in": 3600, "refresh_token": "rt-rotated"})
}

// hostOnceExpired is an access-token expiry in the past, so the record needs a refresh.
func hostOnceExpired() int64 { return time.Now().Add(-time.Minute).UnixMilli() }

// hostOnceHome is the host user's home for the test: hostGateHome makes it and points HOME at it,
// and writes the user config the launch reads.
func hostOnceHome(t *testing.T, f *hostOnceRenewFixture) string {
	t.Helper()
	return hostGateHome(t, f.cfgText, nil)
}

// c6: the session a Pi launch selects renews the expired canonical record. Pi keeps no native
// store, so this is the canonical-only tier: its stop (the last pass) is what refreshes it.
func TestHostOnceSignInForPiRenewsTheExpiredRecord(t *testing.T) {
	setHostOnceGOOS(t, "linux")
	f := newHostOnceRenewFixture(t, "pi", false, hostOnceRotating)
	home := hostOnceHome(t, f)
	pi := loadHostOncePack(t, "pi")
	f.seed(t, home, pi, hostOnceExpired())
	launch := &hostComposition{agent: "pi", cfg: f.cfg, packs: []*packload.Pack{pi}, workspace: t.TempDir()}
	var errs strings.Builder
	s := hostOnceSignIn(launch, nil, nil, &errs)
	if s == nil {
		t.Fatalf("pi got no session:\n%s", errs.String())
	}
	s.Start()()
	if n := f.refreshes.Load(); n != 1 {
		t.Fatalf("provider redemptions = %d, want 1", n)
	}
	if rec := f.record(t); rec.RefreshToken != "rt-rotated" || rec.AccessToken != "at-new" {
		t.Fatalf("record = %+v, want the rotated pair committed", rec)
	}
}

// c6: under the Claude credential view the native store is not captured, yet the session the
// launch selects still renews the expired canonical record, and ~/.claude is left untouched.
func TestHostOnceSignInUnderCredentialViewRenewsTheRecord(t *testing.T) {
	setHostOnceGOOS(t, "linux")
	f := newHostOnceRenewFixture(t, "claude", false, hostOnceRotating)
	home := hostOnceHome(t, f)
	claude := loadHostOncePack(t, "claude")
	f.seed(t, home, claude, hostOnceExpired())
	sentinel := []byte(`{"claudeAiOauth":{"accessToken":"login"}}`)
	store := filepath.Join(home, ".claude", ".credentials.json")
	if err := os.MkdirAll(filepath.Dir(store), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(store, sentinel, 0o600); err != nil {
		t.Fatal(err)
	}
	launch := &hostComposition{agent: "claude", cfg: f.cfg, packs: []*packload.Pack{claude}, workspace: t.TempDir()}
	var errs strings.Builder
	environ := []string{claudeview.SecureStorageEnv + "=/state/host-agents/claude"}
	s := hostOnceSignIn(launch, environ, nil, &errs)
	if s == nil || len(s.Stores()) != 0 {
		t.Fatalf("want a canonical-only session under the view, got %v:\n%s", s, errs.String())
	}
	if !strings.Contains(errs.String(), "native-store capture is off") || strings.Contains(errs.String(), " in  here") {
		t.Errorf("the view launch does not say truthfully that capture is off (or formats an empty store path):\n%s", errs.String())
	}
	s.Start()()
	if rec := f.record(t); rec.RefreshToken != "rt-rotated" {
		t.Fatalf("refresh token = %q, want the view session to renew canonically", rec.RefreshToken)
	}
	if got, err := os.ReadFile(store); err != nil || string(got) != string(sentinel) {
		t.Fatalf("~/.claude/.credentials.json = %q, err %v; want it untouched", got, err)
	}
}

// c6: on a Mac with the login keychain locked (security exit 36), the Claude launch falls back to
// the canonical-only session, says why, and still renews the expired record.
func TestHostOnceSignInWithLockedKeychainRenewsTheRecord(t *testing.T) {
	setHostOnceGOOS(t, "darwin")
	t.Cleanup(run.SetHostOnceKeychainRunnerForTest(func(_ context.Context, _ []string, _ io.Reader) ([]byte, int, error) {
		return nil, 36, nil
	}))
	f := newHostOnceRenewFixture(t, "claude", false, hostOnceRotating)
	home := hostOnceHome(t, f)
	claude := loadHostOncePack(t, "claude")
	f.seed(t, home, claude, hostOnceExpired())
	launch := &hostComposition{agent: "claude", cfg: f.cfg, packs: []*packload.Pack{claude}, workspace: t.TempDir()}
	var errs strings.Builder
	s := hostOnceSignIn(launch, []string{"HOME=" + home, "USER=alice"}, nil, &errs)
	if s == nil {
		t.Fatalf("locked keychain got no canonical-only session:\n%s", errs.String())
	}
	if !strings.Contains(errs.String(), "did not unlock your login keychain") {
		t.Errorf("the launch does not say the keychain is locked:\n%s", errs.String())
	}
	if !strings.Contains(errs.String(), "native-store capture is off") {
		t.Errorf("the locked-keychain launch does not say native-store capture is off:\n%s", errs.String())
	}
	s.Start()()
	if rec := f.record(t); rec.RefreshToken != "rt-rotated" {
		t.Fatalf("refresh token = %q, want the locked-keychain session to renew canonically", rec.RefreshToken)
	}
}

// c6: a provider slower than the launch's wait. The launch names the still-running refresh and goes
// on; the pass is not settled until the provider answers, and Finish (the launch's last step) then
// returns with the rotated refresh token committed, so nothing is lost to the exec or exit.
func TestHostOncePreLaunchSlowProviderNoticeAndDurableCommit(t *testing.T) {
	prevWait := oncePreLaunchWait
	oncePreLaunchWait = 10 * time.Millisecond
	t.Cleanup(func() { oncePreLaunchWait = prevWait })
	arrived, release := make(chan struct{}), make(chan struct{})
	f := newHostOnceRenewFixture(t, "claude", false, func(w http.ResponseWriter, r *http.Request) {
		close(arrived)
		<-release
		hostOnceRotating(w, r)
	})
	home := hostOnceHome(t, f)
	claude := loadHostOncePack(t, "claude")
	f.seed(t, home, claude, hostOnceExpired())
	var errs strings.Builder
	pass, after := hostOncePreLaunch(&errs, nil, "claude")
	if pass == nil {
		t.Fatal("no pre-launch pass for an expired record")
	}
	<-arrived
	if !strings.Contains(errs.String(), "is still running after") || !strings.Contains(errs.String(), "the launch goes on") {
		t.Errorf("the launch does not name the slow refresh:\n%s", errs.String())
	}
	close(release)
	if err := pass.Finish(); err != nil {
		t.Fatalf("Finish = %v", err)
	}
	after()
	if rec := f.record(t); rec.RefreshToken != "rt-rotated" {
		t.Fatalf("refresh token = %q after the late reply, want the rotated one committed", rec.RefreshToken)
	}
}

// c4 through the launch path: a refused refresh marks the record dead, and the launch's notice
// depends on host_apply_on_launch. Off, it names the apply remedy; on, the gate renders the plain
// sign-in point and the launch says nothing.
func TestHostOncePreLaunchDeadRecordNoticeDependsOnHostApplyOnLaunch(t *testing.T) {
	refuse := func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
	}
	for _, tc := range []struct {
		name    string
		applyOn bool
		want    bool
	}{{"apply off names the remedy", false, true}, {"apply on says nothing", true, false}} {
		t.Run(tc.name, func(t *testing.T) {
			f := newHostOnceRenewFixture(t, "claude", tc.applyOn, refuse)
			home := hostOnceHome(t, f)
			claude := loadHostOncePack(t, "claude")
			f.seed(t, home, claude, hostOnceExpired())
			var errs strings.Builder
			pass, after := hostOncePreLaunch(&errs, nil, "claude")
			if pass == nil {
				t.Fatal("no pre-launch pass for an expired record")
			}
			_ = pass.Finish()
			after()
			if rec := f.record(t); rec.State != "dead" {
				t.Fatalf("record state = %q after a refusal, want dead", rec.State)
			}
			got := strings.Contains(errs.String(), "yolo host apply --assert")
			if got != tc.want {
				t.Fatalf("apply notice present = %v, want %v:\n%s", got, tc.want, errs.String())
			}
			if tc.want && !strings.Contains(errs.String(), "slack refused the saved sign-in") {
				t.Errorf("the notice does not name slack:\n%s", errs.String())
			}
		})
	}
}

// loadHostOncePack returns a shipped pack by name from the embedded set. It does not read the
// packs/ tree by path: hostGateHome changes the working directory, so a relative path breaks.
func loadHostOncePack(t *testing.T, name string) *packload.Pack {
	t.Helper()
	for _, p := range packload.Embedded() {
		if p.Name == name {
			return p
		}
	}
	t.Fatalf("no shipped pack named %q", name)
	return nil
}

// HMA-D2 §3.1: a source agent with no mcp_header_form (codex on Linux, whose flock store
// HostOnceSession does not adopt from) has no header route, so nothing it runs reads the
// canonical-only session. The launch starts none and says no canonical refresh is on.
func TestHostOnceSignInForCodexOnLinuxStartsNoSession(t *testing.T) {
	setHostOnceGOOS(t, "linux")
	const codexSlackConfig = `{"packs": ["codex"], "allow": {"mcp_servers": {"always": ["slack"]}}, "mcp_servers": {"slack": {"url": "https://mcp.slack.com/mcp", "sign_in": "once"}}}`
	cfg, err := jsonx.Decode([]byte(codexSlackConfig))
	if err != nil {
		t.Fatal(err)
	}
	root, err := filepath.Abs(filepath.Join("..", "..", "packs", "codex"))
	if err != nil {
		t.Fatal(err)
	}
	codex, problems := packload.LoadDirForUse(root, "codex")
	if len(problems) != 0 {
		t.Fatal(problems)
	}
	launch := &hostComposition{agent: "codex", cfg: cfg.(*jsonx.OrderedMap), packs: []*packload.Pack{codex}, workspace: t.TempDir()}
	var errs strings.Builder
	if s := hostOnceSignIn(launch, nil, nil, &errs); s != nil {
		t.Fatalf("codex (no mcp_header_form) got a session naming %v; want none:\n%s", s.Names(), errs.String())
	}
	if strings.Contains(errs.String(), "is refreshed in the shared store") {
		t.Errorf("the launch says a canonical refresh is on for a program with no header route:\n%s", errs.String())
	}
}

// HMA-D2 §3.1: a non-Claude macOS pack that declares both [[mcp_auth]] and mcp_header_form keeps
// its header route through a Sources: [] session, and the launch says native capture is off
// (the Keychain, which yolo cannot read). Deleting the macOS fallback fails here.
func TestHostOnceSignInForNonClaudeMacWithHeaderFormIsCanonicalOnly(t *testing.T) {
	setHostOnceGOOS(t, "darwin")
	const codexSlackConfig = `{"packs": ["codex"], "allow": {"mcp_servers": {"always": ["slack"]}}, "mcp_servers": {"slack": {"url": "https://mcp.slack.com/mcp", "sign_in": "once"}}}`
	cfg, err := jsonx.Decode([]byte(codexSlackConfig))
	if err != nil {
		t.Fatal(err)
	}
	root, err := filepath.Abs(filepath.Join("..", "..", "packs", "codex"))
	if err != nil {
		t.Fatal(err)
	}
	codex, problems := packload.LoadDirForUse(root, "codex")
	if len(problems) != 0 {
		t.Fatal(problems)
	}
	codex.Decl.MCPHeaderForm = "bare"
	launch := &hostComposition{agent: "codex", cfg: cfg.(*jsonx.OrderedMap), packs: []*packload.Pack{codex}, workspace: t.TempDir()}
	var errs strings.Builder
	s := hostOnceSignIn(launch, nil, nil, &errs)
	if s == nil {
		t.Fatalf("a header-form macOS pack got no canonical-only session:\n%s", errs.String())
	}
	if len(s.Stores()) != 0 {
		t.Fatalf("the session names native stores %v; want none (Sources: [])", s.Stores())
	}
	for _, want := range []string{"native-store capture is off", "macOS Keychain"} {
		if !strings.Contains(errs.String(), want) {
			t.Errorf("the launch does not say %q:\n%s", want, errs.String())
		}
	}
}
