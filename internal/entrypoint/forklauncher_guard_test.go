package entrypoint

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
)

// TestForkLauncherRematerializesUnderDotYoloHomeWithGuardrailsRmGuard pins the macos-user /
// seatbelt-self + guardrails case: $HOME lives beneath <ws>/.yolo/setups/<setup>/home, and the
// guardrails rm guard sits first on PATH. When the fork KEY changes, the launcher's pre-materialize
// rm -rf on $HOME/<produces> must bypass the shim so rematerialization succeeds.
func TestForkLauncherRematerializesUnderDotYoloHomeWithGuardrailsRmGuard(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not available")
	}
	realRm, err := exec.LookPath("rm")
	if err != nil {
		t.Skip("rm not available")
	}
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ws := filepath.Join(tmp, "ws")
	home := filepath.Join(ws, ".yolo", "setups", "seatbelt-self", "home")
	blockDir := filepath.Join(tmp, "block")
	stubBinDir := filepath.Join(tmp, "stubs")
	capturesDir := filepath.Join(tmp, "captures")
	stampsDir := filepath.Join(home, ".yolo", "stamps")
	keysDir := filepath.Join(home, ".yolo", "keys")
	for _, d := range []string{
		filepath.Join(home, ".local", "bin"),
		blockDir,
		stubBinDir,
		capturesDir,
		stampsDir,
		keysDir,
	} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	// Render the real guardrails rm guard first on PATH.
	guard, ok := renderGuard("rm", "workspace-state", BlockerRender{
		Workspace: ws,
		Behind:    func(string) string { return realRm },
	}, func(msg string) { t.Fatalf("renderGuard warning: %s", msg) })
	if !ok {
		t.Fatal("renderGuard did not render rm guard")
	}
	if err := os.WriteFile(filepath.Join(blockDir, "rm"), []byte(guard.Content), 0o755); err != nil {
		t.Fatal(err)
	}

	// Pre-populate an old binary and old KEY stamp so the new KEY forces rematerialization.
	oldBin := filepath.Join(home, ".local", "bin", "tool")
	if err := os.WriteFile(oldBin, []byte("#!/bin/sh\necho old-build\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(keysDir, "tool"), []byte("old-key\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Sanity check: bare rm without YOLO_BYPASS_SHIMS=1 IS refused by the guard on $HOME under .yolo.
	guardedPath := blockDir + string(os.PathListSeparator) + stubBinDir + string(os.PathListSeparator) + os.Getenv("PATH")
	probe := exec.Command(filepath.Join(blockDir, "rm"), "-rf", "--", oldBin)
	probe.Env = append(os.Environ(), "PATH="+guardedPath, "HOME="+home, "YOLO_BYPASS_SHIMS=")
	if out, err := probe.CombinedOutput(); err == nil {
		t.Fatalf("expected guardrails rm guard to refuse bare rm on %s; got success:\n%s", oldBin, out)
	}

	// Stub yolo implementing `internal capture-materialize` (both --verify-installed and materialize).
	stubYolo := `#!/bin/sh
if [ "$1" = "internal" ] && [ "$2" = "capture-materialize" ]; then
    shift 2
    verify=0
    home_arg=""
    key_arg=""
    for a in "$@"; do
        case "$a" in
            --verify-installed) verify=1 ;;
            --home=*) home_arg="${a#--home=}" ;;
            --key=*) key_arg="${a#--key=}" ;;
        esac
    done
    if [ "$verify" = "1" ]; then
        exit 0
    fi
    mkdir -p "$home_arg/.local/bin"
    printf '#!/bin/sh\necho materialized:%s\n' "$key_arg" > "$home_arg/.local/bin/tool"
    chmod 0755 "$home_arg/.local/bin/tool"
    exit 0
fi
exit 0
`
	if err := os.WriteFile(filepath.Join(stubBinDir, "yolo"), []byte(stubYolo), 0o755); err != nil {
		t.Fatal(err)
	}

	body := strings.Join(sourceAgentLauncherSegments(
		&packdecl.Install{
			Kind:     packdecl.InstallKindSource,
			Bin:      "tool",
			ForkedBy: "forkpack",
			Produces: []string{".local/bin/tool"},
		},
		ForkDelivery{Key: "new-key"},
		stampsDir,
		keysDir,
		filepath.Join(home, "receipts.jsonl"),
		capturesDir,
		true,
		launcherServers{},
		nil,
	), "")

	cmd := exec.Command("bash", "-c", body, "tool")
	cmd.Env = append(os.Environ(), "PATH="+guardedPath, "HOME="+home, "YOLO_BYPASS_SHIMS=")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("fork launcher failed to rematerialize under .yolo HOME with guardrails rm guard: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "materialized:new-key") {
		t.Fatalf("expected materialized:new-key output, got:\n%s", out)
	}
}

func TestForkLauncherNamesStepWhenClearFails(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not available")
	}
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(tmp, "home")
	stubBinDir := filepath.Join(tmp, "stubs")
	capturesDir := filepath.Join(tmp, "captures")
	stampsDir := filepath.Join(home, ".yolo", "stamps")
	keysDir := filepath.Join(home, ".yolo", "keys")
	for _, d := range []string{filepath.Join(home, ".local", "bin"), stubBinDir, capturesDir, stampsDir, keysDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// Failing rm stub (even with YOLO_BYPASS_SHIMS=1) and noop yolo stub.
	if err := os.WriteFile(filepath.Join(stubBinDir, "rm"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stubBinDir, "yolo"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	body := strings.Join(sourceAgentLauncherSegments(
		&packdecl.Install{
			Kind:     packdecl.InstallKindSource,
			Bin:      "tool",
			ForkedBy: "forkpack",
			Produces: []string{".local/bin/tool"},
		},
		ForkDelivery{Key: "new-key"},
		stampsDir,
		keysDir,
		filepath.Join(home, "receipts.jsonl"),
		capturesDir,
		true,
		launcherServers{},
		nil,
	), "")

	cmd := exec.Command("bash", "-c", body, "tool")
	cmd.Env = append(os.Environ(), "PATH="+stubBinDir+string(os.PathListSeparator)+os.Getenv("PATH"), "HOME="+home)
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("expected launcher to fail when rm fails, got success:\n%s", out)
	}
	if !strings.Contains(string(out), "tool launcher: failed to clear") {
		t.Fatalf("expected launcher failure to name itself and clear step, got:\n%s", out)
	}
}
