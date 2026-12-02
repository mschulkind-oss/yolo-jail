package entrypoint

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/testtmp"
)

// pnpmMiseProbe runs the generated ~/.yolo/bin/launch/pnpm launcher (via
// GeneratePackageManagerLaunchers) with a fake `mise` and a fake `npm` on PATH so every
// branch of OQ-PD19's mise delegation is pinned through the real launcher template.
type pnpmMiseProbe struct {
	t        *testing.T
	home     string
	launcher string
	fakeBin  string
	miseLog  string
	npmLog   string
	misePnpm string
	npmPnpm  string
}

func newPnpmMiseProbe(t *testing.T, miseScript string) *pnpmMiseProbe {
	t.Helper()
	home := t.TempDir()
	fakeBin := t.TempDir()
	miseLog := filepath.Join(t.TempDir(), "mise.log")
	npmLog := filepath.Join(t.TempDir(), "npm.log")
	misePnpm := filepath.Join(t.TempDir(), "mise-pnpm")
	npmPrefix := filepath.Join(home, ".npm-global")

	if err := os.WriteFile(filepath.Join(fakeBin, "mise"), []byte(miseScript), 0o755); err != nil {
		t.Fatal(err)
	}
	npmScript := `#!/bin/sh
echo "npm $*" >> ` + npmLog + `
mkdir -p "$NPM_CONFIG_PREFIX/bin"
printf '#!/bin/sh\necho "NPM_PNPM $*"\n' > "$NPM_CONFIG_PREFIX/bin/pnpm"
chmod +x "$NPM_CONFIG_PREFIX/bin/pnpm"
`
	if err := os.WriteFile(filepath.Join(fakeBin, "npm"), []byte(npmScript), 0o755); err != nil {
		t.Fatal(err)
	}

	e := NewEnv(map[string]string{
		"JAIL_HOME":         home,
		"HOME":              home,
		"NPM_CONFIG_PREFIX": npmPrefix,
	})
	t.Cleanup(packload.OverrideSkewTolerance(false))
	t.Cleanup(OverrideImageProbeBase(t.TempDir()))
	if err := GeneratePackageManagerLaunchers(e); err != nil {
		t.Fatalf("GeneratePackageManagerLaunchers: %v", err)
	}

	return &pnpmMiseProbe{
		t:        t,
		home:     home,
		launcher: filepath.Join(e.LaunchDir(), "pnpm"),
		fakeBin:  fakeBin,
		miseLog:  miseLog,
		npmLog:   npmLog,
		misePnpm: misePnpm,
		npmPnpm:  filepath.Join(npmPrefix, "bin", "pnpm"),
	}
}

func (p *pnpmMiseProbe) run(cwd string, args ...string) (stdout, stderr string, rc int) {
	p.t.Helper()
	cmd := exec.Command(p.launcher, args...)
	cmd.Dir = cwd
	cmd.Env = testtmp.ChildEnv([]string{
		"HOME=" + p.home,
		"PATH=" + p.fakeBin + ":/usr/bin:/bin",
		"NPM_CONFIG_PREFIX=" + filepath.Join(p.home, ".npm-global"),
		"MISE_LOG=" + p.miseLog,
		"MISE_PNPM_BIN=" + p.misePnpm,
	})
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	err := cmd.Run()
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			rc = ee.ExitCode()
		} else {
			p.t.Fatalf("running pnpm launcher: %v", err)
		}
	}
	return outBuf.String(), errBuf.String(), rc
}

func (p *pnpmMiseProbe) readLog(path string) string {
	b, _ := os.ReadFile(path)
	return string(b)
}

// TestPnpmLauncherDelegatesToMiseWhenConfiguredForPWD pins OQ-PD19: when mise configures pnpm
// for $PWD (including a backend spelling such as npm:pnpm), the fallback pnpm launcher
// delegates to mise's binary even if an npm-installed pnpm already exists in $NPM_CONFIG_PREFIX.
func TestPnpmLauncherDelegatesToMiseWhenConfiguredForPWD(t *testing.T) {
	miseScript := `#!/bin/sh
echo "mise $*" >> "$MISE_LOG"
case "$1" in
  ls)
    echo "npm:pnpm  9.12.0  $PWD/mise.toml  9.12.0"
    ;;
  which)
    if [ -x "$MISE_PNPM_BIN" ]; then
      echo "$MISE_PNPM_BIN"
      exit 0
    fi
    exit 1
    ;;
  install)
    echo "mise installing $2"
    printf '#!/bin/sh\necho "MISE_PNPM $*"\n' > "$MISE_PNPM_BIN"
    chmod +x "$MISE_PNPM_BIN"
    ;;
esac
`
	p := newPnpmMiseProbe(t, miseScript)
	// Pre-seed an npm-installed pnpm to prove mise wins for a mise-configured $PWD.
	if err := os.MkdirAll(filepath.Dir(p.npmPnpm), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p.npmPnpm, []byte("#!/bin/sh\necho NPM_PNPM\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	cwd := t.TempDir()
	// Cold in mise: must run `mise install npm:pnpm` (with chatter on stderr, not stdout)
	// and exec the mise-installed binary without touching npm.
	stdout, stderr, rc := p.run(cwd, "--version")
	if rc != 0 {
		t.Fatalf("cold mise delegation failed (rc=%d)\nstdout: %s\nstderr: %s", rc, stdout, stderr)
	}
	if strings.TrimSpace(stdout) != "MISE_PNPM --version" {
		t.Errorf("stdout = %q, want %q (mise install chatter must stay off stdout)", stdout, "MISE_PNPM --version\n")
	}
	if !strings.Contains(stderr, "mise installing npm:pnpm") {
		t.Errorf("stderr = %q, want mise install output on stderr", stderr)
	}
	if got := p.readLog(p.npmLog); got != "" {
		t.Errorf("npm was invoked while mise configured pnpm: %q", got)
	}
	if got := p.readLog(p.miseLog); !strings.Contains(got, "mise install npm:pnpm") {
		t.Errorf("mise log missing install of the configured tool key:\n%s", got)
	}

	// Warm in mise: must exec directly without calling `mise install` again.
	if err := os.WriteFile(p.miseLog, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	stdout, _, rc = p.run(cwd, "list")
	if rc != 0 || strings.TrimSpace(stdout) != "MISE_PNPM list" {
		t.Fatalf("warm mise delegation: rc=%d stdout=%q", rc, stdout)
	}
	if got := p.readLog(p.miseLog); strings.Contains(got, "mise install") {
		t.Errorf("warm mise delegation re-ran mise install:\n%s", got)
	}
}

// TestPnpmLauncherFailsWithMiseErrorInsteadOfFallingBackToNpm pins OQ-PD19 + P6 + PD-NF1:
// when mise configures pnpm for $PWD and `mise install` fails, the launcher exits with mise's
// error and NEVER silently falls back to npm's pnpm@latest or an existing $NPM_CONFIG_PREFIX/bin/pnpm.
func TestPnpmLauncherFailsWithMiseErrorInsteadOfFallingBackToNpm(t *testing.T) {
	miseScript := `#!/bin/sh
echo "mise $*" >> "$MISE_LOG"
case "$1" in
  ls)
    echo "pnpm  9.12.0 (missing)  $PWD/mise.toml  9.12.0"
    ;;
  which)
    exit 1
    ;;
  install)
    echo "mise ERROR failed to install pnpm@9.12.0" >&2
    exit 42
    ;;
esac
`
	p := newPnpmMiseProbe(t, miseScript)
	// Even with an npm-installed pnpm present, a failed mise pin must not fall back to it.
	if err := os.MkdirAll(filepath.Dir(p.npmPnpm), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p.npmPnpm, []byte("#!/bin/sh\necho NPM_PNPM\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	stdout, stderr, rc := p.run(t.TempDir(), "--version")
	if rc != 42 {
		t.Fatalf("rc = %d, want mise's exit code 42\nstdout: %s\nstderr: %s", rc, stdout, stderr)
	}
	if !strings.Contains(stderr, "mise ERROR failed to install pnpm@9.12.0") {
		t.Errorf("stderr = %q, want mise's error", stderr)
	}
	if strings.Contains(stdout, "NPM_PNPM") {
		t.Errorf("launcher silently fell back to npm's pnpm:\nstdout: %s", stdout)
	}
	if got := p.readLog(p.npmLog); got != "" {
		t.Errorf("launcher invoked npm after mise install failed: %q", got)
	}
}

// TestPnpmLauncherFallsBackToNpmWhenMiseDoesNotConfigurePnpm pins the other arm of OQ-PD19:
// when mise is on PATH but does not configure pnpm for $PWD, the launcher falls back to the
// lazy npm pnpm@latest install as before.
func TestPnpmLauncherFallsBackToNpmWhenMiseDoesNotConfigurePnpm(t *testing.T) {
	miseScript := `#!/bin/sh
echo "mise $*" >> "$MISE_LOG"
case "$1" in
  ls)
    # Empty output: pnpm is not configured for $PWD.
    exit 0
    ;;
  *)
    echo "unexpected mise call: $*" >&2
    exit 99
    ;;
esac
`
	p := newPnpmMiseProbe(t, miseScript)
	stdout, stderr, rc := p.run(t.TempDir(), "--version")
	if rc != 0 {
		t.Fatalf("npm fallback failed (rc=%d)\nstdout: %s\nstderr: %s", rc, stdout, stderr)
	}
	if strings.TrimSpace(stdout) != "NPM_PNPM --version" {
		t.Errorf("stdout = %q, want %q", stdout, "NPM_PNPM --version\n")
	}
	if got := p.readLog(p.npmLog); !strings.Contains(got, "install -g --prefer-online pnpm@latest") {
		t.Errorf("npm was not called to lazily install pnpm@latest:\n%s", got)
	}
}
