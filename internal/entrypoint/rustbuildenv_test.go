package entrypoint

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func cargoTargetRustflagsVar(t *testing.T) string {
	t.Helper()
	switch runtime.GOARCH {
	case "amd64":
		return "CARGO_TARGET_X86_64_UNKNOWN_LINUX_GNU_RUSTFLAGS"
	case "arm64":
		return "CARGO_TARGET_AARCH64_UNKNOWN_LINUX_GNU_RUSTFLAGS"
	default:
		t.Skipf("unsupported GOARCH %s for mold target rustflags", runtime.GOARCH)
		return ""
	}
}

func makeFakeTools(t *testing.T, dir string, names ...string) {
	t.Helper()
	for _, name := range names {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatalf("write fake %s: %v", name, err)
		}
	}
}

func runCleanBash(t *testing.T, script, home, pathVal string, extraEnv ...string) string {
	t.Helper()
	cmd := exec.Command("bash", "-c", script)
	env := []string{
		"PATH=" + pathVal,
		"HOME=" + home,
	}
	env = append(env, extraEnv...)
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("bash -c failed: %v\nscript:\n%s\nout:\n%s", err, script, out)
	}
	return string(out)
}

func TestRustBuildEnvShell(t *testing.T) {
	rustflagsVar := cargoTargetRustflagsVar(t)
	home := t.TempDir()
	e := &Env{Home: home}
	bashrcPath := e.BashrcPath()
	if err := os.WriteFile(bashrcPath, []byte(Bashrc(e)), 0o644); err != nil {
		t.Fatalf("write Bashrc: %v", err)
	}
	inspect := `printf 'WRAPPER=%s|FLAGS=%s|SET=%s\n' "${CARGO_BUILD_RUSTC_WRAPPER-<unset>}" "${` + rustflagsVar + `-<unset>}" "${CARGO_BUILD_RUSTC_WRAPPER+set}"`

	// Bashrc resets PATH to the jail's fixed PATH, which includes $HOME/.local/bin.
	toolsDir := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(toolsDir, 0o755); err != nil {
		t.Fatalf("mkdir toolsDir: %v", err)
	}
	sysPath := "/usr/bin:/bin"

	for _, mode := range []struct {
		name   string
		script string
	}{
		{"activationPrefix", activationPrefix(e) + inspect},
		{"bashrc", `source ` + bashrcPath + ` && ` + inspect},
	} {
		t.Run(mode.name, func(t *testing.T) {
			// 1. Both tools present on PATH -> defaults exported.
			makeFakeTools(t, toolsDir, "sccache", "mold")
			got := runCleanBash(t, mode.script, home, toolsDir+":"+sysPath)
			want := "WRAPPER=sccache|FLAGS=-C link-arg=-fuse-ld=mold|SET=set"
			if !strings.Contains(got, want) {
				t.Errorf("with tools: got %q, want substring %q", got, want)
			}

			// 2. Tools absent from PATH -> both remain unset.
			for _, name := range []string{"sccache", "mold"} {
				_ = os.Remove(filepath.Join(toolsDir, name))
			}
			got = runCleanBash(t, mode.script, home, sysPath)
			want = "WRAPPER=<unset>|FLAGS=<unset>|SET="
			if !strings.Contains(got, want) {
				t.Errorf("without tools: got %q, want substring %q", got, want)
			}

			// 3. Explicit user overrides (including empty CARGO_BUILD_RUSTC_WRAPPER="") preserved.
			makeFakeTools(t, toolsDir, "sccache", "mold")
			got = runCleanBash(t, mode.script, home, toolsDir+":"+sysPath,
				"CARGO_BUILD_RUSTC_WRAPPER=",
				rustflagsVar+"=-C target-cpu=native",
			)
			want = "WRAPPER=|FLAGS=-C target-cpu=native|SET=set"
			if !strings.Contains(got, want) {
				t.Errorf("with overrides: got %q, want substring %q", got, want)
			}
		})
	}
}
