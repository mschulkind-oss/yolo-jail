package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/mcpauthdaemon"
	"github.com/mschulkind-oss/yolo-jail/internal/testtmp"
)

// shortWakeTMPDir points TMPDIR at a short private directory. The wake socket's path must fit a
// Unix socket's address limit, and a test's own TMPDIR is too deep for it.
func shortWakeTMPDir(t *testing.T) {
	t.Helper()
	dir, err := os.MkdirTemp(testtmp.ShortDir(), "yj-wake-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	t.Setenv("TMPDIR", dir)
}

// installWakeEnvAgent puts a fake agent named name on PATH that dumps its environment to the
// returned file, and stubs the exec seam so a run that execs (rather than staying resident) shows.
func installWakeEnvAgent(t *testing.T, name string) (dump string, execed *bool) {
	t.Helper()
	bin := t.TempDir()
	dump = filepath.Join(t.TempDir(), "env")
	if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\nenv > '"+dump+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	execed = new(bool)
	origExec := hostSyscallExec
	hostSyscallExec = func(string, []string, []string) error { *execed = true; return nil }
	t.Cleanup(func() { hostSyscallExec = origExec })
	return dump, execed
}

// assertWakeEnv checks that the agent's environment carried both wake variables, non-empty, and
// that the launch ran the agent resident (a child of yolo, never exec'd).
func assertWakeEnv(t *testing.T, rc int, dump string, execed bool, errw *bytes.Buffer) {
	t.Helper()
	if rc != 0 || execed {
		t.Fatalf("rc=%d execed=%v, want the resident path:\n%s", rc, execed, errw.String())
	}
	env, err := os.ReadFile(dump)
	if err != nil {
		t.Fatalf("the agent never ran (%v):\n%s", err, errw.String())
	}
	for _, key := range []string{mcpauthdaemon.WakeSocketEnv, mcpauthdaemon.WakeTokenEnv} {
		found := false
		for _, line := range strings.Split(string(env), "\n") {
			if v, ok := strings.CutPrefix(line, key+"="); ok && v != "" {
				found = true
			}
		}
		if !found {
			t.Errorf("the agent's environment lacks a non-empty %s:\n%s\nlaunch stderr:\n%s", key, env, errw.String())
		}
	}
}

// The plain resident path: a `yolo host -- pi` launch that keeps a one-sign-in session hands the
// agent the wake socket and its caller token.
func TestHostLaunchGivesThePlainAgentTheWakeSocket(t *testing.T) {
	shortWakeTMPDir(t)
	setHostOnceGOOS(t, "linux")
	f := newHostOnceRenewFixture(t, "pi", false, hostOnceRotating)
	hostOnceHome(t, f)
	dump, execed := installWakeEnvAgent(t, "pi")
	var out, errw bytes.Buffer
	rc := hostMain([]string{"--", "pi"}, &out, &errw, false, nil)
	assertWakeEnv(t, rc, dump, *execed, &errw)
}

// The services path: a launch whose agent runs beside a launch-owned service (claude beside the
// codex wire bridge) hands the agent the wake socket and its caller token as well.
func TestHostLaunchGivesTheServicesAgentTheWakeSocket(t *testing.T) {
	shortWakeTMPDir(t)
	setHostOnceGOOS(t, "linux")
	upstream, _ := fakeUpstream(t)
	fakeHostBroker(t)
	cfg := `{"packs":["claude","codex-auth"],"host_management":"own","host_apply_on_launch":false,` +
		`"allow":{"mcp_servers":{"always":["slack"]}},"mcp_servers":{"slack":{"url":"https://mcp.example.test/mcp","sign_in":"once"}}}`
	repointCodexUpstream(t, upstream.URL)
	home := hostGateHome(t, cfg, wcShell(viewShell("1")))
	claudeViewHost(t)
	writeClaudeLogin(t, filepath.Join(home, ".local", "share", "yolo-jail", "state",
		"claude-oauth-broker", "claude-credentials.json"), "AT_machine", "RT_machine")
	dump, execed := installWakeEnvAgent(t, "claude")
	var out, errw bytes.Buffer
	rc := hostMain([]string{"-p", "codex", "--", "claude"}, &out, &errw, false, nil)
	if !strings.Contains(errw.String(), "started the") {
		t.Fatalf("the launch started no launch-owned service, so it is not the services path:\n%s", errw.String())
	}
	assertWakeEnv(t, rc, dump, *execed, &errw)
}
