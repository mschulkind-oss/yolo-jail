package entrypoint

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// The bootstrap installs no MCP server package: the preset-gated `npm install -g` it carried
// went with the `mcp_presets` key (docs/reference/mcp-configuration.md, the retired mcp_presets key), and a pack's
// server program is installed by the readiness act and its launcher like any other program. A
// retired YOLO_MCP_PRESETS an older host still sends must move nothing.
func TestBootstrapInstallsNoMCPPresetPackage(t *testing.T) {
	e := &Env{Home: t.TempDir(), Vars: map[string]string{
		"YOLO_MCP_PRESETS": `["chrome-devtools","sequential-thinking"]`,
	}}
	script := BootstrapScript(e)
	for _, gone := range []string{"YOLO_MCP_NPM", "chrome-devtools-mcp", "server-sequential-thinking"} {
		if strings.Contains(script, gone) {
			t.Errorf("the bootstrap script still carries %q", gone)
		}
	}
}

func TestBashrcOmitsGuardrailsShellEnvDefaults(t *testing.T) {
	rc := Bashrc(NewEnv(map[string]string{"JAIL_HOME": "/home/agent"}))
	for _, gone := range []string{"export PAGER=", "export BAT_PAGER=", "export GIT_PAGER=", "export EDITOR="} {
		if strings.Contains(rc, gone) {
			t.Errorf("the generated .bashrc still sets %q, which belongs to packs/guardrails", gone)
		}
	}
}

// nowMSScript runs the generated _yolo_now_ms in a bash with EPOCHREALTIME unset (bash 3.2's
// condition) and a PATH holding only the given perl stand-in, and returns what it set _NOW_MS to.
func nowMSScript(t *testing.T, perlBody string) string {
	t.Helper()
	i := strings.Index(bootstrapTemplate, "_yolo_now_ms() {")
	j := strings.Index(bootstrapTemplate, "_yolo_provision_perf() {")
	if i < 0 || j < i {
		t.Fatal("_yolo_now_ms not found in the bootstrap template")
	}
	bin := t.TempDir()
	if perlBody != "" {
		writeTestFile(t, filepath.Join(bin, "perl"), "#!/bin/bash\n"+perlBody)
		if err := os.Chmod(filepath.Join(bin, "perl"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	script := "unset EPOCHREALTIME\n" + bootstrapTemplate[i:j] + "_yolo_now_ms; printf '%s' \"$_NOW_MS\"\n"
	cmd := exec.Command("bash", "-c", script)
	cmd.Env = []string{"PATH=" + bin + ":/bin:/usr/bin"}
	if perlBody == "" {
		cmd.Env = []string{"PATH=" + bin}
		cmd.Path = mustLookPath(t, "bash")
	}
	o, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("script failed: %v\n%s", err, o)
	}
	return string(o)
}

func mustLookPath(t *testing.T, name string) string {
	t.Helper()
	p, err := exec.LookPath(name)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// Without EPOCHREALTIME (stock macOS bash 3.2) _yolo_now_ms takes the millisecond clock from perl
// instead of rounding to whole seconds, so guest-side phase timings keep sub-second resolution.
func TestNowMSWithoutEpochrealtimeIsSubSecond(t *testing.T) {
	got := nowMSScript(t, "echo 1700000000123\n")
	if got != "1700000000123" {
		t.Errorf("_NOW_MS = %q, want the perl clock's 1700000000123 (not whole seconds)", got)
	}
}

// With no usable perl the clock degrades to SECONDS x 1000, never to an empty or garbled value.
func TestNowMSWithoutEpochrealtimeFallsBackToSeconds(t *testing.T) {
	for name, body := range map[string]string{"absent": "", "failing": "exit 1\n", "garbled": "echo oops\n"} {
		got := nowMSScript(t, body)
		n, err := strconv.Atoi(got)
		if err != nil || n%1000 != 0 {
			t.Errorf("%s perl: _NOW_MS = %q, want whole seconds x 1000", name, got)
		}
	}
}
