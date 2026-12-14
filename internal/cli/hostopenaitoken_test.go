package cli

import (
	"fmt"
	"io"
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
	for _, tc := range []struct {
		grant string
		want  bool
	}{{"openai-codex", true}, {"all", false}, {"zai", false}} {
		t.Run(tc.grant, func(t *testing.T) {
			before := starts
			rc, env, logs := hostGateRun(t, `packs = ["codex-auth", "zai"]`, wcShell(map[string]string{openauthclient.AccessSocketEnv: "/inherited/forbidden.sock"}), []string{"--credentials-only", "--with-credentials", tc.grant}, "tokenbadger")
			if rc != 0 || env == nil {
				t.Fatalf("launch rc=%d: %s", rc, logs)
			}
			if got := env[openauthclient.AccessSocketEnv]; (got == "/owned/access.sock") != tc.want || (!tc.want && got != "") {
				t.Fatalf("socket %q, grant=%s", got, tc.grant)
			}
			if (starts > before) != tc.want {
				t.Fatalf("broker starts=%d before=%d", starts, before)
			}
			if tc.want && !strings.Contains(logs, "renewable OpenAI access-token") {
				t.Fatalf("missing disclosure: %s", logs)
			}
			for _, secret := range []string{"access-secret", "refresh-secret", "id-secret"} {
				if strings.Contains(fmt.Sprint(env)+logs, secret) {
					t.Fatal("secret leaked")
				}
			}
		})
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
