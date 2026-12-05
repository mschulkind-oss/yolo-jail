package gitremote

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The fake Git answers each probe PreparePush makes before the trial push, logs the
// trial push's arguments, then fails it with the text in DRY_RUN_STDERR.
func TestTrialPushSkipsLocalHooksAndNamesTheCauseOfAFailure(t *testing.T) {
	cases := []struct{ name, stderr, cause string }{
		{"hook", "error: failed to push some refs\nhook declined to update refs", CauseHookFailed},
		{"broker", "remote: git-broker: permission denied for refs/heads/main", CauseBrokerDenied},
		{"remote", "fatal: unable to access 'https://example.invalid/': Could not resolve host", CauseRemoteUnreachable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bin := t.TempDir()
			log := filepath.Join(bin, "dry-run-args")
			script := `#!/bin/sh
case "$*" in
  "remote get-url --push --all origin") echo yolo::https://example.invalid/o/r ;;
  "config --null --get-regexp "*) exit 0 ;;
  "check-ref-format refs/heads/main") exit 0 ;;
  "config --null --get-all push.pushOption") exit 1 ;;
  "rev-parse --verify --end-of-options HEAD^{object}") printf '%040d\n' 1 ;;
  "push --dry-run "*) echo "$*" > "$ARGS_LOG"; printf '%s\n' "$DRY_RUN_STDERR" >&2; exit 1 ;;
  *) exit 2 ;;
esac
`
			if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("ARGS_LOG", log)
			t.Setenv("DRY_RUN_STDERR", tc.stderr)
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			var stderr bytes.Buffer
			_, code := ForwardAccess("evaluate", []string{"git", "push", "origin", "HEAD:refs/heads/main"}, Env{
				Getenv: func(key string) string {
					if key == EndpointEnv {
						return filepath.Join(bin, "no-broker-endpoint")
					}
					return ""
				},
				Stderr: &stderr,
			})
			args, err := os.ReadFile(log)
			if err != nil {
				t.Fatalf("trial push never ran: %v; stderr=%s", err, stderr.String())
			}
			if !strings.Contains(string(args), "--no-verify") {
				t.Fatalf("trial push must skip repository hooks, ran: %s", args)
			}
			msg := stderr.String()
			if code != exitUsage || !strings.Contains(msg, tc.cause) || !strings.Contains(msg, strings.Split(tc.stderr, "\n")[len(strings.Split(tc.stderr, "\n"))-1]) {
				t.Fatalf("want cause %s and Git's stderr, got code=%d %q", tc.cause, code, msg)
			}
			if strings.Contains(msg, "cannot reach git-broker") {
				t.Fatalf("a failed trial push must not read as a broker outage: %q", msg)
			}
		})
	}
}
