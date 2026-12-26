package entrypoint

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

func TestBrewTapLauncherExecsDeliveredBinaryAndChecksReadiness(t *testing.T) {
	// The launcher must add its default flags; a worker's inherited YOLO_NO_LAUNCH_FLAGS=1 would drop them.
	t.Setenv(NoLaunchFlagsEnv, "0")
	tmp := t.TempDir()
	deliveredDir := filepath.Join(tmp, "delivered")
	if err := os.MkdirAll(deliveredDir, 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(deliveredDir, "swarf")
	if err := os.WriteFile(target, []byte("#!/bin/sh\necho \"swarf-ok:$*\"\n"), 0o555); err != nil {
		t.Fatal(err)
	}

	inst := &packdecl.Install{
		Kind:    packdecl.InstallKindBrew,
		Bin:     "swarf",
		Formula: "mschulkind-oss/tap/swarf",
	}
	script := brewTapLauncher(inst, []string{"--default-flag"})
	launcher := filepath.Join(tmp, "swarf")
	if err := os.WriteFile(launcher, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	// Normal exec passes flags and args.
	cmd := exec.Command(launcher, "--version")
	cmd.Env = append(os.Environ(), paths.TapProgramDirEnv+"="+deliveredDir)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("launcher exec failed: %v\n%s", err, out)
	}
	if strings.TrimSpace(string(out)) != "swarf-ok:--default-flag --version" {
		t.Errorf("stdout = %q, want %q", strings.TrimSpace(string(out)), "swarf-ok:--default-flag --version")
	}

	// Install-only mode succeeds when delivered binary is present.
	cmd = exec.Command(launcher)
	cmd.Env = append(os.Environ(), paths.TapProgramDirEnv+"="+deliveredDir, "YOLO_INSTALL_ONLY=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("YOLO_INSTALL_ONLY=1 with present binary failed: %v\n%s", err, out)
	}

	// Install-only mode fails when delivered binary is absent (e.g. nested jail, PT-P4).
	emptyDir := filepath.Join(tmp, "empty")
	if err := os.MkdirAll(emptyDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cmd = exec.Command(launcher)
	cmd.Env = append(os.Environ(), paths.TapProgramDirEnv+"="+emptyDir, "YOLO_INSTALL_ONLY=1")
	out, err = cmd.CombinedOutput()
	if err == nil {
		t.Fatal("YOLO_INSTALL_ONLY=1 with missing binary must fail")
	}
	if !strings.Contains(string(out), "mschulkind-oss/tap/swarf") {
		t.Errorf("missing-binary error %q should name formula", string(out))
	}
}
