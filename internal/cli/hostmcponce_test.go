package cli

import (
	"context"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/claudesecurity"
	"github.com/mschulkind-oss/yolo-jail/internal/claudeview"
	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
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
		"pi":             `{"packs": ["claude", "pi"], "allow": {"mcp_servers": {"always": ["slack"]}}, "mcp_servers": {"slack": {"url": "https://mcp.slack.com/mcp", "sign_in": "once"}}}`,
	} {
		t.Run(name, func(t *testing.T) {
			started, _ := recordHostOnce(t)
			agent := "claude"
			if name == "pi" {
				agent = "pi"
			}
			_, env, errs := hostGateRunIn(t, cfg, nil, nil, agent, nil)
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
	if s := hostOnceSignIn(launch, environ, nil, &errs); s != nil {
		t.Fatal("a session was started under the credential view")
	}
	if !strings.Contains(errs.String(), "not kept for this launch") || !strings.Contains(errs.String(), claudeview.SwitchEnv) {
		t.Errorf("the launch does not say why the tier is not kept:\n%s", errs.String())
	}
	// Without the view's variable, the same composition keeps it.
	errs.Reset()
	if s := hostOnceSignIn(launch, nil, nil, &errs); s == nil {
		t.Fatalf("no session without the view:\n%s", errs.String())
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
		if s := hostOnceSignIn(launch, environ, nil, &errs); s != nil {
			t.Fatal("a session was started under the credential view on darwin")
		}
		if probeCount != 0 {
			t.Fatalf("probeCount = %d, want 0 under credential view", probeCount)
		}
		if !strings.Contains(errs.String(), "not kept for this launch") || !strings.Contains(errs.String(), claudeview.SwitchEnv) {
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
		if s := hostOnceSignIn(launch, environ, nil, &errs); s != nil {
			t.Fatal("a session was started despite SourceUnavailable")
		}
		if probeCount != 1 {
			t.Fatalf("probeCount = %d, want 1", probeCount)
		}
		wantOff := "yolo host: MCP one sign-in is off for this session: macOS did not unlock your login keychain " +
			"(Claude Code-credentials). slack signs in on its own until the next `yolo host -- claude`."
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

	t.Run("SourceUnavailable execs without starting poll and prints 3.3 line", func(t *testing.T) {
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
		if env == nil || len(*started) != 0 {
			t.Fatalf("SourceUnavailable started a session or did not exec:\n%s", errs)
		}
		if !strings.Contains(errs, "macOS did not unlock your login keychain (Claude Code-credentials)") {
			t.Errorf("output missing 3.3 line:\n%s", errs)
		}
	})
}
