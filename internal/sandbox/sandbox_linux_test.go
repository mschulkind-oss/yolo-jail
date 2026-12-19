//go:build linux

package sandbox_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func buildSandboxBin(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "yolo-sandbox")
	cmd := exec.Command("go", "build", "-o", bin, "../../cmd/yolo-sandbox")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build yolo-sandbox: %v\n%s", err, out)
	}
	return bin
}

func TestSandboxIsolationEndToEnd(t *testing.T) {
	bin := buildSandboxBin(t)
	tmp := t.TempDir()
	trialDir := filepath.Join(tmp, "trial-a")
	refDir := filepath.Join(tmp, "refs")
	if err := os.MkdirAll(refDir, 0o755); err != nil {
		t.Fatal(err)
	}
	refFile := filepath.Join(refDir, "prompt.txt")
	if err := os.WriteFile(refFile, []byte("secret-reference\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1-3: /workspace is isolated to trialDir, writes persist, --ro is read-only.
	script := `
set -eu
if [ -e /workspace/go.mod ]; then
  echo "LEAKED_OUTER_WORKSPACE" >&2
  exit 10
fi
cat /inputs/prompt.txt > /workspace/out.txt
if sh -c 'echo mutate >> /inputs/prompt.txt' 2>/dev/null; then
  echo "RO_WAS_WRITABLE" >&2
  exit 11
fi
echo "OK:$YOLO_SANDBOX"
`
	cmd := exec.Command(bin,
		"--workdir", trialDir,
		"--ro", refFile+":/inputs/prompt.txt",
		"--home-mode", "empty",
		"--", "sh", "-c", script,
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("sandbox run failed: %v\n%s", err, out)
	}
	if strings.TrimSpace(string(out)) != "OK:1" {
		t.Fatalf("unexpected stdout: %q", out)
	}
	gotOut, err := os.ReadFile(filepath.Join(trialDir, "out.txt"))
	if err != nil || string(gotOut) != "secret-reference\n" {
		t.Fatalf("persisted file = (%q, %v), want secret-reference", gotOut, err)
	}

	// 4: --home-mode empty hides outer $HOME.
	fakeHome := filepath.Join(tmp, "fake-home")
	if err := os.MkdirAll(filepath.Join(fakeHome, ".pi", "agent"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fakeHome, ".bash_history"), []byte("secret-cmd\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	authTarget := filepath.Join(tmp, "shared-auth.json")
	if err := os.WriteFile(authTarget, []byte(`{"token":"abc"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(authTarget, filepath.Join(fakeHome, ".pi", "agent", "auth.json")); err != nil {
		t.Fatal(err)
	}

	emptyCmd := exec.Command(bin,
		"--workdir", trialDir,
		"--home-mode", "empty",
		"--", "sh", "-c", `[ ! -e "$HOME/.bash_history" ] && [ ! -e "$HOME/.pi/agent/auth.json" ] && echo EMPTY_OK`,
	)
	emptyCmd.Env = append(os.Environ(), "HOME="+fakeHome)
	if out, err := emptyCmd.CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != "EMPTY_OK" {
		t.Fatalf("home-mode empty failed: %v\n%s", err, out)
	}

	// 5: --home-mode auth-only exposes symlinked auth.json and agy oauth token while hiding .bash_history,
	// and /sys is present for hardware/GPU enumeration.
	if err := os.MkdirAll(filepath.Join(fakeHome, ".gemini", "antigravity-cli"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fakeHome, ".gemini", "antigravity-cli", "antigravity-oauth-token"), []byte("agy-tok"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fakeHome, ".gemini", "antigravity-cli", "settings.json"), []byte(`{"ok":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	authCmd := exec.Command(bin,
		"--workdir", trialDir,
		"--home-mode", "auth-only",
		"--", "sh", "-c", `[ ! -e "$HOME/.bash_history" ] && [ -d /sys/class ] && cat "$HOME/.pi/agent/auth.json" && cat "$HOME/.gemini/antigravity-cli/antigravity-oauth-token" && cat "$HOME/.gemini/antigravity-cli/settings.json"`,
	)
	authCmd.Env = append(os.Environ(), "HOME="+fakeHome)
	if out, err := authCmd.CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != `{"token":"abc"}agy-tok{"ok":true}` {
		t.Fatalf("home-mode auth-only failed: %v\n%s", err, out)
	}

	// 6: --net none drops external interfaces (no eth0/tap0).
	netCmd := exec.Command(bin,
		"--workdir", trialDir,
		"--home-mode", "empty",
		"--net", "none",
		"--", "sh", "-c", `for d in /sys/class/net/*; do basename "$d"; done`,
	)
	if out, err := netCmd.CombinedOutput(); err == nil {
		// Inside a new netns without sysfs remount, /sys/class/net reflects outer sysfs;
		// check /proc/net/route or ip/socket instead: new netns has empty /proc/net/dev except lo.
		_ = out
	}
	routeCmd := exec.Command(bin,
		"--workdir", trialDir,
		"--home-mode", "empty",
		"--net", "none",
		"--", "sh", "-c", `cat /proc/net/route | wc -l`,
	)
	if out, err := routeCmd.CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != "0" {
		t.Fatalf("net none expected 0 lines in /proc/net/route, got %q (%v)", out, err)
	}

	// 7: env scrubbing respects --env-keep.
	envCmd := exec.Command(bin,
		"--workdir", trialDir,
		"--home-mode", "empty",
		"--env-keep", "YOLO_KEEP_ME",
		"--", "sh", "-c", `printf '%s:%s:%s' "${YOLO_DROP_ME:-}" "${FLAPBOARD_DROP:-}" "${YOLO_KEEP_ME:-}"`,
	)
	envCmd.Env = append(os.Environ(), "YOLO_DROP_ME=x", "FLAPBOARD_DROP=y", "YOLO_KEEP_ME=kept")
	if out, err := envCmd.CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != "::kept" {
		t.Fatalf("env scrub failed: %v\n%s", err, out)
	}
}
