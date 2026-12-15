package cli

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
)

func TestEnvListShowShimAndRun(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	cfgDir := filepath.Join(home, ".config", "yolo-jail")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := `
[envs.triage]
description = "Inbox triage"
setup = "podman-self"
packs = ["claude"]
profile = "zai"
network = "bridge"
ephemeral = true
shims = ["claude"]

[envs.triage.env]
TRIAGE_MODE = "1"

[envs.host-only]
setup = "host-self"
profile = "zai"
shims = ["mycmd"]
`
	if err := os.WriteFile(filepath.Join(cfgDir, "config.toml"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. list
	var out, errw bytes.Buffer
	if rc := envMain([]string{"env", "list"}, &out, &errw); rc != 0 {
		t.Fatalf("env list rc=%d stderr=%s", rc, errw.String())
	}
	if !strings.Contains(out.String(), "triage") || !strings.Contains(out.String(), "host-only") {
		t.Fatalf("env list output missing envs:\n%s", out.String())
	}

	// 2. show
	out.Reset()
	errw.Reset()
	if rc := envMain([]string{"env", "show", "triage"}, &out, &errw); rc != 0 {
		t.Fatalf("env show rc=%d stderr=%s", rc, errw.String())
	}
	if !strings.Contains(out.String(), "setup:        podman-self") || !strings.Contains(out.String(), "ephemeral:    true") {
		t.Fatalf("env show output unexpected:\n%s", out.String())
	}

	// 3. shim
	out.Reset()
	errw.Reset()
	if rc := envMain([]string{"env", "shim", "triage"}, &out, &errw); rc != 0 {
		t.Fatalf("env shim rc=%d stderr=%s", rc, errw.String())
	}
	shimPath := filepath.Join(home, ".local", "share", "yolo-jail", "envs", "triage", "bin", "claude")
	if _, err := os.Stat(shimPath); err != nil {
		t.Fatalf("expected shim at %s: %v", shimPath, err)
	}

	// 4. run (jail)
	origJail := envLaunchJail
	defer func() { envLaunchJail = origJail }()
	var gotOpts run.Options
	var workspaceExistedDuringRun bool
	envLaunchJail = func(opts run.Options) int {
		gotOpts = opts
		_, err := os.Stat(opts.Workspace)
		workspaceExistedDuringRun = err == nil
		return 0
	}
	out.Reset()
	errw.Reset()
	if rc := envMain([]string{"env", "run", "triage", "--", "claude", "-p", "hi"}, &out, &errw); rc != 0 {
		t.Fatalf("env run triage rc=%d stderr=%s", rc, errw.String())
	}
	if !workspaceExistedDuringRun {
		t.Error("ephemeral workspace did not exist during run")
	}
	if _, err := os.Stat(gotOpts.Workspace); !os.IsNotExist(err) {
		t.Errorf("ephemeral workspace %s was not cleaned up", gotOpts.Workspace)
	}
	if gotOpts.SetupName != "podman-self" || gotOpts.Network != "bridge" || gotOpts.ProfileName != "zai" {
		t.Errorf("unexpected jail opts: %+v", gotOpts)
	}
	if len(gotOpts.EnvPacks) != 1 || gotOpts.EnvPacks[0] != "claude" {
		t.Errorf("gotOpts.EnvPacks = %v, want [claude]", gotOpts.EnvPacks)
	}
	if gotOpts.TrialEnvPass["TRIAGE_MODE"] != "1" {
		t.Errorf("gotOpts.TrialEnvPass = %v, want TRIAGE_MODE=1", gotOpts.TrialEnvPass)
	}
	if len(gotOpts.Args) != 3 || gotOpts.Args[0] != "claude" {
		t.Errorf("gotOpts.Args = %v, want [claude -p hi]", gotOpts.Args)
	}

	// 5. run (host)
	origHost := envLaunchHost
	defer func() { envLaunchHost = origHost }()
	var gotHostArgs []string
	envLaunchHost = func(args []string, _, _ io.Writer) int {
		gotHostArgs = append([]string(nil), args...)
		return 0
	}
	out.Reset()
	errw.Reset()
	if rc := envMain([]string{"env", "run", "host-only", "--", "mycmd", "--flag"}, &out, &errw); rc != 0 {
		t.Fatalf("env run host-only rc=%d stderr=%s", rc, errw.String())
	}
	if strings.Join(gotHostArgs, " ") != "-p zai -- mycmd --flag" {
		t.Errorf("gotHostArgs = %v, want [-p zai -- mycmd --flag]", gotHostArgs)
	}
}
