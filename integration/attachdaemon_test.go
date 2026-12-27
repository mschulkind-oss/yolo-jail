package integration

// attachdaemon_test.go is the end-to-end acceptance of adding a profile-served daemon to a running
// jail (docs/design/attach-daemon-activation.md). The unit tiers pin each half against a stand-in
// for the other (internal/cli/run attachadditions_test.go, internal/supervisor); only a real jail
// proves the host's requests, the snapshot it wrote and the supervisor that starts from it agree.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

const lateRelay = "late-relay"

// writeLateRelayPack stages a local pack whose one loophole is an in-jail daemon, and whose pointer
// to it only an agent on the zai profile gets. The daemon answers its pid to a caller holding its
// token and 401 to any other, and reports ready once it is bound.
func writeLateRelayPack(t *testing.T) {
	t.Helper()
	src := `import http.server, os, sys
token = os.environ["` + paths.ServiceCallerTokenEnv(lateRelay) + `"]
class H(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        ok = self.headers.get("Authorization") == token
        self.send_response(200 if ok else 401)
        self.end_headers()
        self.wfile.write(b"PID-%d\n" % os.getpid() if ok else b"refused\n")
    def log_message(self, *a):
        pass
host, port = sys.argv[1].rsplit(":", 1)
server = http.server.HTTPServer((host, int(port)), H)
os.write(int(os.environ["` + paths.JailDaemonReadyFDEnv + `"]), b"ready ` + lateRelay + `\n")
server.serve_forever()
`
	// A command may carry no newline, so the program crosses as one Python string literal.
	quoted := strconv.Quote(src)
	manifest, err := json.Marshal(map[string]any{
		"name": lateRelay, "description": "a relay inside the jail", "transport": "none",
		"jail_daemon": map[string]any{"cmd": []string{"python3", "-c", "exec(" + quoted + ")", "{listen}"},
			"listen": "127.0.0.1:18467", "restart": "on-failure", "caller_token": true},
	})
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(os.Getenv("HOME"), ".config", "yolo-jail", "packs", lateRelay)
	mod := filepath.Join(root, "loopholes", lateRelay)
	if err := os.MkdirAll(mod, 0o755); err != nil {
		t.Fatal(err)
	}
	for path, body := range map[string][]byte{
		filepath.Join(mod, "manifest.jsonc"): manifest,
		filepath.Join(root, "pack.json"): []byte(`{"name": "` + lateRelay + `", "contributes": [
			{"kind": "loophole", "from": "loopholes/` + lateRelay + `"},
			{"kind": "env", "profile": "zai", "served_by": "` + lateRelay + `",
			 "vars": {"LATE_RELAY_URL": "http://{listen}/", "LATE_RELAY_TOKEN": "{caller_token}"}}]}`),
	} {
		if err := os.WriteFile(path, body, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// askLateRelay prints what an agent on the profile sees: the daemon's address and pid, and a digest
// of the token, never the token.
const askLateRelay = `( . ~/.config/yolo-agent-env/claude.sh; ` +
	`echo "RELAY $LATE_RELAY_URL $(printf %s "$LATE_RELAY_TOKEN" | sha256sum | cut -c1-16) ` +
	`$(curl -s -m 10 -H "Authorization: $LATE_RELAY_TOKEN" "$LATE_RELAY_URL")" )`

var lateRelayAnswer = regexp.MustCompile(`RELAY http://127\.0\.0\.1:[0-9]+/ [0-9a-f]{16} PID-[0-9]+`)

// TestAnAttachAddsTheDaemonItsProfileNeeds: a jail launched with no profile runs no relay. An
// attach on the profile starts it, a second one reuses its token, address and process, and closing
// the first session stops neither the daemon nor the session beside it.
func TestAnAttachAddsTheDaemonItsProfileNeeds(t *testing.T) {
	requireJail(t)
	if detectRuntime() == "macos-user" {
		t.Skip("macos-user has no running jail to attach to")
	}

	dir := writeWorkspaceTOML(t, "")
	writeUserTOML(t, `packs = ["claude", "zai", "local/`+lateRelay+`"]
`)
	writeLateRelayPack(t)
	t.Setenv("ZAI_API_KEY", "integration-probe-not-a-real-key")

	release := func(name string) {
		_ = os.WriteFile(filepath.Join(dir, "release-"+name), []byte("go\n"), 0o644)
	}
	hold := func(name string) string {
		return `; for _ in $(seq 1 1200); do [ -f /workspace/release-` + name + ` ] && break; sleep 0.25; done`
	}
	t.Cleanup(func() { release("first"); release("second") })

	first := startYoloBackground(t, "first", dir, `echo UP-$((1+1))`+hold("first"))
	awaitOutput(t, first, regexp.MustCompile(`UP-2`))
	awaitLaunchLockReleased(t, dir, first)
	if strings.Contains(first.combined(), "Started the "+lateRelay) {
		t.Fatalf("the unprofiled launch started the relay:\n%s", first.combined())
	}

	second := startYoloBackgroundWith(t, "second", dir, []string{"-p", "claude=zai"},
		askLateRelay+hold("second")+`; echo SECOND-$((40+2)); `+askLateRelay)
	awaitOutput(t, second, lateRelayAnswer)
	added := lateRelayAnswer.FindString(second.combined())
	if out := second.combined(); !strings.Contains(out, "Attaching to existing jail") ||
		!strings.Contains(out, "Started the "+lateRelay+" service in the running jail") {
		t.Errorf("the second session did not add the daemon to the running jail:\n%s", out)
	}

	third := runCommand(t, dir, append(jailRunArgs(), "-p", "claude=zai", "--", "bash", "-lc", askLateRelay))
	if third.rc != 0 || strings.TrimSpace(third.stdout) != added {
		t.Fatalf("a second attach got %q (rc %d), want the first one's %q\n%s", third.stdout, third.rc, added, third.stderr)
	}
	if strings.Contains(third.stderr, "Started the ") {
		t.Errorf("the second attach started the daemon again:\n%s", third.stderr)
	}

	release("first")
	select {
	case <-first.exited:
	case <-time.After(jailTimeout()):
		t.Fatalf("the first session never ended:\n%s", first.combined())
	}
	release("second")
	select {
	case <-second.exited:
	case <-time.After(jailTimeout()):
		t.Fatalf("the second session never ended:\n%s", second.combined())
	}
	_, after, ok := strings.Cut(second.combined(), "\nSECOND-42")
	if !ok || lateRelayAnswer.FindString(after) != added {
		t.Errorf("after the first session closed, its sibling saw %q, want %q still served:\n%s",
			lateRelayAnswer.FindString(after), added, second.combined())
	}
}
