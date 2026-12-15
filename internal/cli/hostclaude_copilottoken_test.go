package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/copilotauth"
	"github.com/mschulkind-oss/yolo-jail/internal/helperpin"
	"github.com/mschulkind-oss/yolo-jail/internal/hostservice"
	"github.com/mschulkind-oss/yolo-jail/internal/oauthbroker"
	"github.com/mschulkind-oss/yolo-jail/internal/testtmp"
)

func TestCredentialsOnlyGrantsRenewableClaudeAndCopilotTokenSockets(t *testing.T) {
	origClaude := startHostClaudeAccess
	origCopilot := startHostCopilotAccess
	t.Cleanup(func() {
		startHostClaudeAccess = origClaude
		startHostCopilotAccess = origCopilot
	})

	claudeStarts, claudeStops := 0, 0
	copilotStarts, copilotStops := 0, 0
	startHostClaudeAccess = func(io.Writer, func() (*helperpin.Pin, error), string) (string, func(), error) {
		claudeStarts++
		return "/owned/claude-access.sock", func() { claudeStops++ }, nil
	}
	startHostCopilotAccess = func(io.Writer, copilotauth.HelperPin, string) (string, func(), error) {
		copilotStarts++
		return "/owned/copilot-access.sock", func() { copilotStops++ }, nil
	}

	for _, credentialsOnly := range []bool{true, false} {
		for _, tc := range []struct {
			grant       string
			packs       string
			wantClaude  bool
			wantCopilot bool
		}{
			{"anthropic", `["claude-auth", "zai"]`, true, false},
			{"github-copilot", `["copilot-auth", "zai"]`, false, true},
			{"all", `["claude-auth", "copilot-auth", "zai"]`, true, true},
			{"zai", `["claude-auth", "copilot-auth", "zai"]`, false, false},
			{"all", `["zai"]`, false, false},
		} {
			t.Run(fmt.Sprintf("credentials-only=%v/%s/%s", credentialsOnly, tc.grant, tc.packs), func(t *testing.T) {
				withTestFloor(t)
				cBefore, gBefore := claudeStarts, copilotStarts
				flags := []string{"--with-credentials", tc.grant}
				if credentialsOnly {
					flags = append([]string{"--credentials-only"}, flags...)
				}
				inherited := map[string]string{
					oauthbroker.AccessSocketEnv: "/inherited/forbidden-claude.sock",
					copilotauth.AccessSocketEnv: "/inherited/forbidden-copilot.sock",
				}
				rc, env, logs := hostGateRun(t, "packs = "+tc.packs+"\n[env.secrets]\nset = { ZAI_API_KEY = \"fixture-api-key\" }\n", wcShell(inherited), flags, "credential-consumer")
				if rc != 0 || env == nil {
					t.Fatalf("launch rc=%d: %s", rc, logs)
				}
				if got := env[oauthbroker.AccessSocketEnv]; (got == "/owned/claude-access.sock") != tc.wantClaude || (!tc.wantClaude && got != "") {
					t.Fatalf("claude socket %q, want=%v grant=%s", got, tc.wantClaude, tc.grant)
				}
				if got := env[copilotauth.AccessSocketEnv]; (got == "/owned/copilot-access.sock") != tc.wantCopilot || (!tc.wantCopilot && got != "") {
					t.Fatalf("copilot socket %q, want=%v grant=%s", got, tc.wantCopilot, tc.grant)
				}
				wantC, wantG := 0, 0
				if tc.wantClaude {
					wantC = 1
				}
				if tc.wantCopilot {
					wantG = 1
				}
				if claudeStarts-cBefore != wantC || copilotStarts-gBefore != wantG {
					t.Fatalf("starts claude=%d copilot=%d", claudeStarts-cBefore, copilotStarts-gBefore)
				}
				if tc.wantClaude && !strings.Contains(logs, "renewable Claude access-token") {
					t.Fatalf("missing claude disclosure: %s", logs)
				}
				if tc.wantCopilot && !strings.Contains(logs, "renewable Copilot access-token") {
					t.Fatalf("missing copilot disclosure: %s", logs)
				}
			})
		}
	}

	if claudeStops != claudeStarts || copilotStops != copilotStarts {
		t.Fatalf("mock cleanup mismatch: claude %d/%d copilot %d/%d", claudeStops, claudeStarts, copilotStops, copilotStarts)
	}
}

func TestClaudeAndCopilotAuthTokenDiscoverableInPublicCatalog(t *testing.T) {
	rc, out, errs := captureDispatchRC(t, []string{"docs"})
	if rc != 0 {
		t.Fatalf("docs rc=%d: %s", rc, errs)
	}
	var sawClaude, sawCopilot bool
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "claude-auth") && strings.Contains(line, "token") {
			sawClaude = true
		}
		if strings.Contains(line, "copilot-auth") && strings.Contains(line, "token") {
			sawCopilot = true
		}
	}
	if !sawClaude || !sawCopilot {
		t.Fatalf("public catalog missing token commands (claude=%v copilot=%v):\n%s", sawClaude, sawCopilot, out)
	}
}

func TestClaudeAndCopilotAuthTokenRefuseWithoutLaunchGrant(t *testing.T) {
	t.Setenv(oauthbroker.AccessSocketEnv, "")
	rc, out, errs := captureDispatchRC(t, []string{"claude-auth", "token"})
	if rc != 1 || out != "" || !strings.Contains(errs, "--credentials-only --with-credentials anthropic") {
		t.Fatalf("claude-auth token: rc=%d out=%q err=%s", rc, out, errs)
	}

	t.Setenv(copilotauth.AccessSocketEnv, "")
	rc, out, errs = captureDispatchRC(t, []string{"copilot-auth", "token"})
	if rc != 1 || out != "" || !strings.Contains(errs, "--credentials-only --with-credentials github-copilot") {
		t.Fatalf("copilot-auth token: rc=%d out=%q err=%s", rc, out, errs)
	}
}

func TestHostEnvDoesNotStartClaudeOrCopilotAccessBroker(t *testing.T) {
	hostGateHome(t, `packs = ["claude-auth", "copilot-auth", "zai"]
[env.secrets]
set = { ZAI_API_KEY = "fixture-api-key" }
`, wcShell(nil))
	origClaude := startHostClaudeAccess
	origCopilot := startHostCopilotAccess
	t.Cleanup(func() {
		startHostClaudeAccess = origClaude
		startHostCopilotAccess = origCopilot
	})
	startHostClaudeAccess = func(io.Writer, func() (*helperpin.Pin, error), string) (string, func(), error) {
		t.Fatal("environment serialization started Claude broker")
		return "", nil, nil
	}
	startHostCopilotAccess = func(io.Writer, copilotauth.HelperPin, string) (string, func(), error) {
		t.Fatal("environment serialization started Copilot broker")
		return "", nil, nil
	}
	var out, logs bytes.Buffer
	rc := hostMain([]string{"env", "--with-credentials", "all"}, &out, &logs, false, nil)
	if rc != 0 || !strings.Contains(out.String(), "fixture-api-key") ||
		strings.Contains(out.String(), oauthbroker.AccessSocketEnv) ||
		strings.Contains(out.String(), copilotauth.AccessSocketEnv) ||
		!strings.Contains(logs.String(), "anthropic: renewable access requires a child launch") ||
		!strings.Contains(logs.String(), "github-copilot: renewable access requires a child launch") {
		t.Fatalf("rc=%d out=%s logs=%s", rc, &out, &logs)
	}
}

func TestHostClaudeAndCopilotGrantsRefuseUnconfiguredSourceAndBrokerFailure(t *testing.T) {
	for _, provider := range []struct {
		name      string
		pack      string
		statusCmd string
	}{
		{"anthropic", "claude-auth", "yolo claude-auth status"},
		{"github-copilot", "copilot-auth", "yolo copilot-auth status"},
	} {
		for _, credentialsOnly := range []bool{true, false} {
			for _, configured := range []bool{true, false} {
				t.Run(fmt.Sprintf("%s/credentials-only=%v/configured=%v", provider.name, credentialsOnly, configured), func(t *testing.T) {
					withTestFloor(t)
					origClaude := startHostClaudeAccess
					origCopilot := startHostCopilotAccess
					t.Cleanup(func() {
						startHostClaudeAccess = origClaude
						startHostCopilotAccess = origCopilot
					})
					starts := 0
					startHostClaudeAccess = func(io.Writer, func() (*helperpin.Pin, error), string) (string, func(), error) {
						starts++
						return "", nil, fmt.Errorf("fixture unavailable")
					}
					startHostCopilotAccess = func(io.Writer, copilotauth.HelperPin, string) (string, func(), error) {
						starts++
						return "", nil, fmt.Errorf("fixture unavailable")
					}
					cfg := `packs = ["zai"]`
					if configured {
						cfg = fmt.Sprintf("packs = [%q, \"zai\"]", provider.pack)
					}
					flags := []string{"--with-credentials", provider.name}
					if credentialsOnly {
						flags = append([]string{"--credentials-only"}, flags...)
					}
					rc, env, logs := hostGateRun(t, cfg, wcShell(nil), flags, "credential-consumer")
					if rc == 0 || env != nil {
						t.Fatalf("failure reached child: rc=%d env=%v", rc, env)
					}
					if configured {
						if starts != 1 || !strings.Contains(logs, provider.statusCmd) {
							t.Fatalf("starts=%d logs=%s", starts, logs)
						}
					} else if starts != 0 || !strings.Contains(logs, provider.name) {
						t.Fatalf("unconfigured source: starts=%d logs=%s", starts, logs)
					}
				})
			}
		}
	}
}

func TestHostAllCredentialsReachesChildWithClaudeAndCopilotAccessDaemons(t *testing.T) {
	withTestFloor(t)
	hostGateHome(t, `packs = ["claude-auth", "copilot-auth", "zai"]
[env.secrets]
set = { ZAI_API_KEY = "fixture-api-key" }
`, wcShell(nil))

	sockDir, err := os.MkdirTemp(testtmp.ShortDir(), "host-cc-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })

	// Start real Claude access-only handler.
	claudeCreds := filepath.Join(t.TempDir(), "claude.json")
	cBody, _ := json.Marshal(map[string]any{
		"claudeAiOauth": map[string]any{
			"accessToken":  "claude-child-access-secret",
			"refreshToken": "claude-never-export-refresh",
			"expiresAt":    time.Now().Add(time.Hour).UnixMilli(),
			"scopes":       []string{"user:inference"},
		},
	})
	if err := os.WriteFile(claudeCreds, cBody, 0o600); err != nil {
		t.Fatal(err)
	}
	claudeSock := filepath.Join(sockDir, "claude.sock")
	claudeStop := make(chan struct{})
	claudeDone := make(chan error, 1)
	go func() {
		claudeDone <- hostservice.ServeUnix(oauthbroker.BuildAccessHandler(claudeCreds), claudeSock, claudeStop)
	}()
	t.Cleanup(func() { close(claudeStop); <-claudeDone })
	for deadline := time.Now().Add(3 * time.Second); oauthbroker.PingUnix(claudeSock) != nil; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("claude access socket never answered")
		}
	}

	// Start real Copilot access-only HTTP-over-unix handler.
	copilotDir := t.TempDir()
	copilotBroker := copilotauth.Broker{
		StatePath: filepath.Join(copilotDir, copilotauth.StateFileName),
		LockPath:  filepath.Join(copilotDir, copilotauth.LockFileName),
		Exchanger: copilotauth.Upstream{},
	}
	if _, err := copilotBroker.Replace("ghu_never_export_secret", "", copilotauth.ExchangedToken{
		CopilotToken: "tid=copilot_child_access_secret;proxy-ep=proxy.individual.githubcopilot.com",
		ExpiresAt:    time.Now().Add(30 * time.Minute).Unix(),
	}); err != nil {
		t.Fatal(err)
	}
	copilotSock := filepath.Join(sockDir, "copilot.sock")
	ln, err := net.Listen("unix", copilotSock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: copilotauth.NewAccessHandler(copilotBroker)}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Shutdown(context.Background()) })

	origClaude := startHostClaudeAccess
	origCopilot := startHostCopilotAccess
	t.Cleanup(func() {
		startHostClaudeAccess = origClaude
		startHostCopilotAccess = origCopilot
	})
	startHostClaudeAccess = func(io.Writer, func() (*helperpin.Pin, error), string) (string, func(), error) {
		return claudeSock, func() {}, nil
	}
	startHostCopilotAccess = func(io.Writer, copilotauth.HelperPin, string) (string, func(), error) {
		return copilotSock, func() {}, nil
	}

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "credential-consumer")
	script := "#!/bin/sh\nset -e\nprintf '%s\\n' \"$ZAI_API_KEY\"\n\"" + exe + "\" " + testAsYoloArg + " claude-auth token\n\"" + exe + "\" " + testAsYoloArg + " copilot-auth token\n"
	if err := os.WriteFile(target, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	origExec := hostSyscallExec
	t.Cleanup(func() { hostSyscallExec = origExec })
	var child bytes.Buffer
	hostSyscallExec = func(path string, argv, env []string) error {
		cmd := exec.Command(path, argv[1:]...)
		cmd.Env = env
		cmd.Stdout = &child
		cmd.Stderr = &child
		return cmd.Run()
	}

	var out, logs bytes.Buffer
	if rc := hostMain([]string{"--credentials-only", "--with-credentials", "all", "--", target}, &out, &logs, false, nil); rc != 0 {
		t.Fatalf("rc=%d: %s child=%s", rc, &logs, &child)
	}
	got := child.String()
	for _, want := range []string{"fixture-api-key", `"access_token":"claude-child-access-secret"`, `"access_token":"tid=copilot_child_access_secret`} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %s in child output:\n%s", want, got)
		}
	}
	for _, forbidden := range []string{"claude-never-export-refresh", "ghu_never_export_secret", "refresh_token", "github_token"} {
		if strings.Contains(got+logs.String(), forbidden) {
			t.Fatalf("exported forbidden secret %s", forbidden)
		}
	}
}

func TestHostClaudeAccessBrokerRefusesReplacedPin(t *testing.T) {
	if _, err := hostClaudeAccessBrokerArgv(nil, "/tmp/x.sock", 123); err == nil {
		t.Fatal("expected error for nil pin")
	}
}
