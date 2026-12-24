package entrypoint

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/testtmp"
)

// devOverrideLauncherRun is one execution of the generated source launcher for "mybin": a temp HOME, a
// fake `yolo` whose resolver answer the test sets, and the target the override names.
type devOverrideLauncherRun struct {
	stdout, stderr string
	exit           int
	resolverCalled bool
}

// runDevOverrideLauncher writes the source launcher, runs it with args under env, and reports what it
// did. resolveRC is the fake resolver's exit code (DevOverrideResolve*), and the resolver prints target
// on the valid path. overrideRecord, when non-empty, is written as the bin's record so the launcher's
// file check sees it.
func runDevOverrideLauncher(t *testing.T, resolveRC int, target string, overrideRecord bool, env []string, args ...string) devOverrideLauncherRun {
	t.Helper()
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not found")
	}
	home := t.TempDir()
	inst := &packdecl.Install{Kind: packdecl.InstallKindSource, Bin: "mybin", ForkedBy: "fork-pack"}
	segments := sourceAgentLauncherSegmentsWithTmpdir(inst, ForkDelivery{Key: "key"}, t.TempDir(), t.TempDir(),
		"", "", false, launcherServers{}, nil, "", false)
	body := strings.Join(segments, "")
	assertParses(t, body, "source launcher for the dev override run")
	launcher := filepath.Join(home, "mybin-launcher")
	if err := os.WriteFile(launcher, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	if overrideRecord {
		overrideDir := filepath.Join(home, ".local", "state", "yolo", "dev-overrides")
		if err := os.MkdirAll(overrideDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(overrideDir, "mybin.json"), []byte("{}"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	fakeBin := filepath.Join(home, "fakebin")
	if err := os.MkdirAll(fakeBin, 0o755); err != nil {
		t.Fatal(err)
	}
	resolverLog := filepath.Join(home, "resolver.log")
	fakeYolo := `#!/bin/bash
case "$1 $2" in
    "internal dev-override-resolve")
        echo called >> ` + shq(resolverLog) + `
        if [ ` + strconv.Itoa(resolveRC) + ` = 0 ]; then printf '%s\n' ` + shq(target) + `; fi
        exit ` + strconv.Itoa(resolveRC) + `
        ;;
esac
exit 0
`
	if err := os.WriteFile(filepath.Join(fakeBin, "yolo"), []byte(fakeYolo), 0o755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "bash", append([]string{launcher}, args...)...)
	cmd.Env = testtmp.ChildEnv(append([]string{
		"HOME=" + home,
		"PATH=" + fakeBin + string(os.PathListSeparator) + os.Getenv("PATH"),
		"TMPDIR=/var/tmp",
	}, env...))
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	run := devOverrideLauncherRun{stdout: stdout.String(), stderr: stderr.String()}
	if ee, ok := err.(*exec.ExitError); ok {
		run.exit = ee.ExitCode()
	} else if err != nil {
		t.Fatalf("run launcher: %v\nstderr:\n%s", err, run.stderr)
	}
	if _, statErr := os.Stat(resolverLog); statErr == nil {
		run.resolverCalled = true
	}
	return run
}

// devOverrideTargetScript is an executable that echoes its argv, so a test can see the override exec
// the target with the caller's arguments.
func devOverrideTargetScript(t *testing.T) string {
	t.Helper()
	target := filepath.Join(t.TempDir(), "mybin-target")
	if err := os.WriteFile(target, []byte("#!/bin/sh\nprintf 'target:%s\\n' \"$*\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return target
}

// TestDevOverrideLauncherFastPathSkipsResolver pins the zero-overhead rule: with no override file the
// launcher never starts the resolver.
func TestDevOverrideLauncherFastPathSkipsResolver(t *testing.T) {
	run := runDevOverrideLauncher(t, 0, "/unused", false, nil)
	if run.resolverCalled {
		t.Fatalf("no override file, yet the resolver ran; stderr:\n%s", run.stderr)
	}
}

// TestDevOverrideLauncherValidExecsTargetWithArgs pins the valid path: the target runs with the launch's
// arguments and nothing else is executed.
func TestDevOverrideLauncherValidExecsTargetWithArgs(t *testing.T) {
	target := devOverrideTargetScript(t)
	run := runDevOverrideLauncher(t, DevOverrideResolveValid, target, true, nil, "a", "b c")
	if run.exit != 0 {
		t.Fatalf("valid override exited %d; stderr:\n%s", run.exit, run.stderr)
	}
	if want := "target:a b c"; !strings.Contains(run.stdout, want) {
		t.Fatalf("stdout %q lacks %q", run.stdout, want)
	}
}

// TestDevOverrideLauncherStaleAndCorruptFailClosedInNormalMode pins that a stale or corrupt record stops
// a normal launch with exit 1 and names the clearing verb, never falling back to the build.
func TestDevOverrideLauncherStaleAndCorruptFailClosedInNormalMode(t *testing.T) {
	for _, tc := range []struct {
		name string
		rc   int
		why  string
	}{
		{"stale", DevOverrideResolveStale, "no longer validates"},
		{"corrupt", DevOverrideResolveCorrupt, "corrupt"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run := runDevOverrideLauncher(t, tc.rc, "", true, nil)
			if run.exit != 1 {
				t.Fatalf("exit %d, want 1; stderr:\n%s", run.exit, run.stderr)
			}
			if !strings.Contains(run.stderr, tc.why) || !strings.Contains(run.stderr, "yolo programs override clear mybin") {
				t.Fatalf("refusal does not name the cause and the clear verb: %q", run.stderr)
			}
		})
	}
}

// TestDevOverrideLauncherStaleAndCorruptWarnInUpdateAndInstallOnly pins that update and install-only mode
// warn and exit 0, so the readiness act never bricks boot on a bad record.
func TestDevOverrideLauncherStaleAndCorruptWarnInUpdateAndInstallOnly(t *testing.T) {
	for _, mode := range []string{"YOLO_PACK_UPDATE=1", "YOLO_INSTALL_ONLY=1"} {
		for _, tc := range []struct {
			name string
			rc   int
		}{
			{"stale", DevOverrideResolveStale},
			{"corrupt", DevOverrideResolveCorrupt},
		} {
			t.Run(mode+"/"+tc.name, func(t *testing.T) {
				run := runDevOverrideLauncher(t, tc.rc, "", true, []string{mode})
				if run.exit != 0 {
					t.Fatalf("exit %d, want 0; stderr:\n%s", run.exit, run.stderr)
				}
				if !strings.Contains(run.stderr, "dev override ignored") {
					t.Fatalf("no warning: %q", run.stderr)
				}
			})
		}
	}
}
