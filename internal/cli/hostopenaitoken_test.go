package cli

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/openaiauth"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/openaiauthhost"
	"github.com/mschulkind-oss/yolo-jail/internal/openauthclient"
)

func TestCredentialsOnlyGrantsRenewableOpenAITokenSocket(t *testing.T) {
	original := startHostOpenAIAccess
	t.Cleanup(func() { startHostOpenAIAccess = original })
	starts, stops := 0, 0
	startHostOpenAIAccess = func(io.Writer, openaiauthhost.HelperPin, string) (string, func(), error) {
		starts++
		return "/owned/access.sock", func() { stops++ }, nil
	}
	for _, credentialsOnly := range []bool{true, false} {
		for _, tc := range []struct {
			grant string
			packs string
			want  bool
		}{
			{"openai-codex", `["codex-auth", "zai"]`, true},
			{"all", `["codex-auth", "zai"]`, true},
			{"all,openai-codex,all", `["codex-auth", "zai"]`, true},
			{"zai", `["codex-auth", "zai"]`, false},
			{"all", `["zai"]`, false},
		} {
			t.Run(fmt.Sprintf("credentials-only=%v/%s/%s", credentialsOnly, tc.grant, tc.packs), func(t *testing.T) {
				withTestFloor(t)
				before := starts
				flags := []string{"--with-credentials", tc.grant}
				if credentialsOnly {
					flags = append([]string{"--credentials-only"}, flags...)
				}
				rc, env, logs := hostGateRun(t, "packs = "+tc.packs+"\n[env.secrets]\nset = { ZAI_API_KEY = \"fixture-api-key\" }\n", wcShell(map[string]string{openauthclient.AccessSocketEnv: "/inherited/forbidden.sock", openauthclient.HostSocketEnv: "/operator/forbidden.sock"}), flags, "credential-consumer")
				if rc != 0 || env == nil {
					t.Fatalf("launch rc=%d: %s", rc, logs)
				}
				if got := env[openauthclient.AccessSocketEnv]; (got == "/owned/access.sock") != tc.want || (!tc.want && got != "") {
					t.Fatalf("socket %q, grant=%s", got, tc.grant)
				}
				if env["ZAI_API_KEY"] != "fixture-api-key" && tc.grant != "openai-codex" {
					t.Fatal("static key not delivered")
				}
				wantStarts := 0
				if tc.want {
					wantStarts = 1
				}
				if starts-before != wantStarts {
					t.Fatalf("broker starts=%d before=%d", starts, before)
				}
				if env[openauthclient.HostSocketEnv] != "" {
					t.Fatal("inherited operator socket leaked")
				}
				if tc.want && !strings.Contains(logs, "renewable OpenAI access-token") {
					t.Fatalf("missing disclosure: %s", logs)
				}
				if strings.Contains(logs, "fixture-api-key") {
					t.Fatal("secret leaked")
				}
			})
		}
	}

	if stops != starts {
		t.Fatalf("mock exec cleanup stops=%d starts=%d", stops, starts)
	}
}

func TestOpenAIAuthTokenIsDiscoverableInPublicCatalog(t *testing.T) {
	rc, out, errs := captureDispatchRC(t, []string{"docs"})
	if rc != 0 {
		t.Fatalf("docs rc=%d: %s", rc, errs)
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "openai-auth") && strings.Contains(line, "token") {
			return
		}
	}
	t.Fatalf("public command catalog does not advertise OpenAI token acquisition:\n%s", out)
}

func TestOpenAIAuthTokenRefusesWithoutLaunchGrant(t *testing.T) {
	t.Setenv(openauthclient.AccessSocketEnv, "")
	rc, out, errs := captureDispatchRC(t, []string{"openai-auth", "token"})
	if rc != 1 || out != "" || !strings.Contains(errs, "--credentials-only --with-credentials openai-codex") {
		t.Fatalf("rc=%d out=%q err=%s", rc, out, errs)
	}
}

// Exercise the production host launch, its child environment, and the public token
// helper over a real restricted daemon. No client credential files or live APIs.
func TestHostAllCredentialsReachesChildWithKeysAndRenewableOpenAI(t *testing.T) {
	for _, credentialsOnly := range []bool{true, false} {
		t.Run(fmt.Sprint(credentialsOnly), func(t *testing.T) {
			withTestFloor(t)
			hostGateHome(t, `packs = ["codex-auth", "zai"]
[env.secrets]
set = { ZAI_API_KEY = "fixture-api-key" }
`, wcShell(nil))
			socket, broker, _ := accessTokenDaemon(t, "http://unused.invalid")
			if _, err := broker.Replace(openaiauth.Tokens{AccessToken: "child-access-secret", RefreshToken: "never-export-refresh", IDToken: "never-export-id", ExpiresAt: time.Now().Add(time.Hour), AccountID: "fixture-account"}); err != nil {
				t.Fatal(err)
			}
			originalStart := startHostOpenAIAccess
			t.Cleanup(func() { startHostOpenAIAccess = originalStart })
			starts := 0
			startHostOpenAIAccess = func(io.Writer, openaiauthhost.HelperPin, string) (string, func(), error) {
				starts++
				return socket, func() {}, nil
			}
			exe, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			target := filepath.Join(t.TempDir(), "credential-consumer")
			script := "#!/bin/sh\nprintf '%s\\n' \"$ZAI_API_KEY\"\nexec \"" + exe + "\" " + testAsYoloArg + " openai-auth token\n"
			if err := os.WriteFile(target, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			originalExec := hostSyscallExec
			t.Cleanup(func() { hostSyscallExec = originalExec })
			var child bytes.Buffer
			hostSyscallExec = func(path string, argv, env []string) error {
				cmd := exec.Command(path, argv[1:]...)
				cmd.Env = env
				cmd.Stdout = &child
				cmd.Stderr = &child
				return cmd.Run()
			}
			flags := []string{"--with-credentials", "all", "--", target}
			if credentialsOnly {
				flags = append([]string{"--credentials-only"}, flags...)
			}
			var out, logs bytes.Buffer
			if rc := hostMain(flags, &out, &logs, false, nil); rc != 0 {
				t.Fatalf("rc=%d: %s child=%s", rc, &logs, &child)
			}
			if starts != 1 || !strings.Contains(child.String(), "fixture-api-key") || !strings.Contains(child.String(), `"access_token":"child-access-secret"`) {
				t.Fatalf("starts=%d child=%s logs=%s", starts, &child, &logs)
			}
			for _, forbidden := range []string{"never-export-refresh", "never-export-id", "refresh_token", "id_token"} {
				if strings.Contains(child.String()+logs.String(), forbidden) {
					t.Fatalf("exported %s", forbidden)
				}
			}
		})
	}
}

func TestHostOpenAICapabilityRequiresOwnGrant(t *testing.T) {
	original := startHostOpenAIAccess
	t.Cleanup(func() { startHostOpenAIAccess = original })
	startHostOpenAIAccess = func(io.Writer, openaiauthhost.HelperPin, string) (string, func(), error) {
		t.Fatal("ungranted broker started")
		return "", nil, nil
	}
	withTestFloor(t)
	rc, env, logs := hostGateRun(t, `packs = ["codex-auth"]`, wcShell(map[string]string{openauthclient.AccessSocketEnv: "/inherited/forbidden.sock"}), nil, "credential-consumer")
	if rc != 0 || env == nil || env[openauthclient.AccessSocketEnv] != "" {
		t.Fatalf("rc=%d env=%v logs=%s", rc, env, logs)
	}
}

func TestHostEnvAllReportsRenewableCapabilityNeedsExecution(t *testing.T) {
	hostGateHome(t, `packs = ["codex-auth", "zai"]
[env.secrets]
set = { ZAI_API_KEY = "fixture-api-key" }
`, wcShell(nil))
	original := startHostOpenAIAccess
	t.Cleanup(func() { startHostOpenAIAccess = original })
	startHostOpenAIAccess = func(io.Writer, openaiauthhost.HelperPin, string) (string, func(), error) {
		t.Fatal("environment serialization started a broker")
		return "", nil, nil
	}
	var out, logs bytes.Buffer
	rc := hostMain([]string{"env", "--with-credentials", "all"}, &out, &logs, false, nil)
	if rc != 0 || !strings.Contains(out.String(), "fixture-api-key") || strings.Contains(out.String(), openauthclient.AccessSocketEnv) || !strings.Contains(logs.String(), "renewable access requires a child launch") {
		t.Fatalf("rc=%d out=%s logs=%s", rc, &out, &logs)
	}
}

func TestHostOpenAIGrantRefusesUnconfiguredSourceAndBrokerFailure(t *testing.T) {
	for _, credentialsOnly := range []bool{true, false} {
		for _, configured := range []bool{true, false} {
			t.Run(fmt.Sprintf("credentials-only=%v/configured=%v", credentialsOnly, configured), func(t *testing.T) {
				withTestFloor(t)
				original := startHostOpenAIAccess
				t.Cleanup(func() { startHostOpenAIAccess = original })
				starts := 0
				startHostOpenAIAccess = func(io.Writer, openaiauthhost.HelperPin, string) (string, func(), error) {
					starts++
					return "", nil, fmt.Errorf("fixture unavailable")
				}
				cfg := `packs = ["zai"]`
				if configured {
					cfg = `packs = ["codex-auth", "zai"]`
				}
				flags := []string{"--with-credentials", "openai-codex"}
				if credentialsOnly {
					flags = append([]string{"--credentials-only"}, flags...)
				}
				rc, env, logs := hostGateRun(t, cfg, wcShell(nil), flags, "credential-consumer")
				if rc == 0 || env != nil {
					t.Fatalf("failure reached child: rc=%d env=%v", rc, env)
				}
				if configured {
					if starts != 1 || !strings.Contains(logs, "yolo openai-auth status") {
						t.Fatalf("starts=%d logs=%s", starts, logs)
					}
				} else if starts != 0 || !strings.Contains(logs, "openai-codex") {
					t.Fatalf("unconfigured source: starts=%d logs=%s", starts, logs)
				}
			})
		}
	}
}
