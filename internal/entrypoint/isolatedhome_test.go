package entrypoint

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestGenerateAgentLaunchersIsolatedHome(t *testing.T) {
	home := t.TempDir()
	durable := t.TempDir()
	packRoot := t.TempDir()
	fakeBin := t.TempDir()

	// Create fake real binaries under $HOME/.local/bin.
	localBin := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(localBin, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"myagent", "plainagent"} {
		script := "#!/bin/sh\necho \"RUN:" + name + ":HOME=$HOME\"\n"
		if err := os.WriteFile(filepath.Join(localBin, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	// Create a fake yolo binary on PATH that records the invocation and simulates bucket setup.
	yoloLog := filepath.Join(t.TempDir(), "yolo-calls.log")
	yoloScript := `#!/bin/sh
echo "BYPASS=${YOLO_BYPASS_SHIMS:-} ARGS=$*" >> ` + yoloLog + `
bucket=""
jail_home=""
while [ $# -gt 0 ]; do
    case "$1" in
        --bucket) bucket="$2"; shift 2 ;;
        --home) jail_home="$2"; shift 2 ;;
        *) shift ;;
    esac
done
bucket_dir="` + durable + `/agent-homes/$bucket"
mkdir -p "$bucket_dir/.local"
ln -sfn "$jail_home/.local/bin" "$bucket_dir/.local/bin"
echo "$bucket_dir"
`
	if err := os.WriteFile(filepath.Join(fakeBin, "yolo"), []byte(yoloScript), 0o755); err != nil {
		t.Fatal(err)
	}

	// Pack with [isolated_home].
	withHomeDir := filepath.Join(packRoot, "withhome")
	if err := os.MkdirAll(withHomeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	withHomeToml := `name = "withhome"

[[program]]
via = "installer"
bin = "myagent"
url = "https://example.com/install.sh"

[isolated_home]
dir = ".myagent"
local_dirs = ["conversations"]
shared = ["settings.json"]
shared_home = [".shared-config"]
`
	if err := os.WriteFile(filepath.Join(withHomeDir, "pack.toml"), []byte(withHomeToml), 0o644); err != nil {
		t.Fatal(err)
	}

	// Pack without [isolated_home].
	noHomeDir := filepath.Join(packRoot, "nohome")
	if err := os.MkdirAll(noHomeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	noHomeToml := `name = "nohome"

[[program]]
via = "installer"
bin = "plainagent"
url = "https://example.com/install.sh"
`
	if err := os.WriteFile(filepath.Join(noHomeDir, "pack.toml"), []byte(noHomeToml), 0o644); err != nil {
		t.Fatal(err)
	}

	var stderr bytes.Buffer
	e := NewEnv(map[string]string{
		"JAIL_HOME":       home,
		"YOLO_WORKSPACE":  filepath.Join(home, "workspace"),
		"YOLO_PACK_ROOT":  packRoot,
		"YOLO_PACK_ORDER": "withhome,nohome",
	})
	e.Stderr = &stderr
	if err := GenerateAgentLaunchers(e); err != nil {
		t.Fatalf("GenerateAgentLaunchers: %v (stderr: %s)", err, stderr.String())
	}

	myagentLauncher := filepath.Join(e.LaunchDir(), "myagent")
	plainagentLauncher := filepath.Join(e.LaunchDir(), "plainagent")
	basePath := fakeBin + ":" + os.Getenv("PATH")

	t.Run("unset YOLO_AGENT_HOME is a no-op", func(t *testing.T) {
		cmd := exec.Command(myagentLauncher)
		cmd.Env = []string{"HOME=" + home, "PATH=" + basePath}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("launcher failed: %v\n%s", err, out)
		}
		if !strings.Contains(string(out), "RUN:myagent:HOME="+home) {
			t.Fatalf("unexpected output: %s", out)
		}
	})

	t.Run("YOLO_AGENT_HOME prepares bucket and exports HOME", func(t *testing.T) {
		cmd := exec.Command(myagentLauncher)
		cmd.Env = []string{"HOME=" + home, "PATH=" + basePath, "YOLO_AGENT_HOME=tillr"}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("launcher failed: %v\n%s", err, out)
		}
		wantBucket := filepath.Join(durable, "agent-homes", "tillr")
		if !strings.Contains(string(out), "RUN:myagent:HOME="+wantBucket) {
			t.Fatalf("expected HOME=%s, got:\n%s", wantBucket, out)
		}
		calls, err := os.ReadFile(yoloLog)
		if err != nil {
			t.Fatal(err)
		}
		callStr := string(calls)
		if !strings.Contains(callStr, "BYPASS=1") ||
			!strings.Contains(callStr, "internal agent-home prepare") ||
			!strings.Contains(callStr, "--bucket tillr") ||
			!strings.Contains(callStr, "--home "+home) {
			t.Fatalf("unexpected yolo invocation:\n%s", callStr)
		}
	})

	t.Run("missing isolated_home refuses with next step", func(t *testing.T) {
		cmd := exec.Command(plainagentLauncher)
		cmd.Env = []string{"HOME=" + home, "PATH=" + basePath, "YOLO_AGENT_HOME=tillr"}
		out, err := cmd.CombinedOutput()
		if err == nil {
			t.Fatalf("expected refusal when [isolated_home] is missing, got success:\n%s", out)
		}
		if !strings.Contains(string(out), "[isolated_home]") || !strings.Contains(string(out), "unset YOLO_AGENT_HOME") {
			t.Fatalf("expected refusal naming next step, got:\n%s", out)
		}
	})

	t.Run("direct HOME=bucket reuses bucket without YOLO_AGENT_HOME", func(t *testing.T) {
		wantBucket := filepath.Join(durable, "agent-homes", "tillr")
		cmd := exec.Command(myagentLauncher)
		cmd.Env = []string{"HOME=" + wantBucket, "PATH=" + basePath}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("direct HOME=bucket failed: %v\n%s", err, out)
		}
		if !strings.Contains(string(out), "RUN:myagent:HOME="+wantBucket) {
			t.Fatalf("expected HOME=%s, got:\n%s", wantBucket, out)
		}
	})
}
