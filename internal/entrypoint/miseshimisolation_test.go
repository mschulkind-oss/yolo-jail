package entrypoint

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestInactiveMiseShimNotExposedOnJailPath reproduces YOLO-JAIL-34:
// when the shared mise store ($MISE_DATA_DIR/shims) contains a shim for a tool
// (e.g. "just" installed by another workspace) that has no version configured in
// generated ~/.config/mise/config.toml, the jail's PATH (BootPath, Bashrc,
// BootstrapScript) must not expose $MISE_DATA_DIR/shims so `command -v just`
// never resolves to the broken shim.
func TestInactiveMiseShimNotExposedOnJailPath(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	ws := filepath.Join(root, "ws")
	miseData := filepath.Join(root, "mise")
	shimsDir := filepath.Join(miseData, "shims")
	for _, d := range []string{home, ws, shimsDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// Plant a broken shim in the shared /mise/shims, simulating another workspace's install.
	const toolName = "yolo-test-inactive-mise-tool"
	brokenShim := filepath.Join(shimsDir, toolName)
	if err := os.WriteFile(brokenShim, []byte("#!/bin/sh\necho 'mise ERROR No version is set for shim: "+toolName+"' >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	e := NewEnv(map[string]string{
		"JAIL_HOME":         home,
		"YOLO_WORKSPACE":    ws,
		"NPM_CONFIG_PREFIX": filepath.Join(home, ".npm-global"),
		"GOPATH":            filepath.Join(home, "go"),
		"MISE_DATA_DIR":     miseData,
		"YOLO_MISE_TOOLS":   `{"neovim":"nightly"}`,
	})
	if err := ConfigureMisePrism(e); err != nil {
		t.Fatalf("ConfigureMisePrism: %v", err)
	}

	// Confirm generated ~/.config/mise/config.toml does not configure the tool.
	cfgBytes, err := os.ReadFile(filepath.Join(home, ".config", "mise", "config.toml"))
	if err != nil {
		t.Fatalf("read mise config.toml: %v", err)
	}
	if strings.Contains(string(cfgBytes), toolName) {
		t.Fatalf("generated config.toml unexpectedly mentions %s:\n%s", toolName, cfgBytes)
	}

	// 1. BootPath must not include $MISE_DATA_DIR/shims.
	bootPath := BootPath(e)
	if strings.Contains(bootPath, shimsDir) {
		t.Errorf("BootPath exposes shared mise shims %q: %s", shimsDir, bootPath)
	}
	if found := lookPathIn(bootPath, toolName); found != "" {
		t.Errorf("lookPathIn(BootPath, %q) = %q, want \"\" (broken shim exposed)", toolName, found)
	}

	// 2. Bashrc PATH must not include $MISE_DATA_DIR/shims.
	rc := Bashrc(e)
	if strings.Contains(rc, shimsDir) {
		t.Errorf("Bashrc exposes shared mise shims %q", shimsDir)
	}

	// 3. BootstrapScript PATH must not include $MISE_DATA_DIR/shims.
	bs := BootstrapScript(e)
	if strings.Contains(bs, shimsDir) {
		t.Errorf("BootstrapScript exposes shared mise shims %q", shimsDir)
	}
}

// TestMiseActivationKeepsBlockersAndLaunchersAhead verifies that when mise env
// or mise activate prepends active tool bin/ dirs to PATH, BlockDir and LaunchDir
// remain ahead of them (docs/reference/program-delivery/evergreen-and-updates.md,
// "Active mise tools"), and non-interactive Bashrc
// preserves active mise install dirs already on PATH.
func TestMiseActivationKeepsBlockersAndLaunchersAhead(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	miseData := filepath.Join(root, "mise")
	activeToolBin := filepath.Join(miseData, "installs", "just", "1.58.0")
	fakeMiseDir := filepath.Join(root, "fakebin")
	for _, d := range []string{home, activeToolBin, fakeMiseDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	e := NewEnv(map[string]string{
		"JAIL_HOME":         home,
		"NPM_CONFIG_PREFIX": filepath.Join(home, ".npm-global"),
		"GOPATH":            filepath.Join(home, "go"),
		"MISE_DATA_DIR":     miseData,
	})
	for _, d := range []string{e.BlockDir(), e.LaunchDir()} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	// Fake mise binary that prepends activeToolBin to PATH, matching real `mise env -s bash`
	// and `mise activate bash` behavior when shims are not on PATH.
	fakeMise := `#!/bin/sh
case "$1" in
  env|activate)
    printf 'export PATH="%s:$PATH"\n' ` + "'" + strings.ReplaceAll(activeToolBin, "'", "'\\''") + "'" + `
    ;;
esac
`
	if err := os.WriteFile(filepath.Join(fakeMiseDir, "mise"), []byte(fakeMise), 0o755); err != nil {
		t.Fatal(err)
	}

	// Test activationPrefix: BlockDir and LaunchDir must precede activeToolBin.
	// Put fakeMiseDir ahead of /bin so our stub `mise` runs rather than /bin/mise.
	testPath := strings.Replace(BootPath(e), ":/bin:", ":"+fakeMiseDir+":/bin:", 1)
	prefix := activationPrefix(e)
	cmd := exec.Command("bash", "-c", prefix+`printf '%s\n' "$PATH"`)
	cmd.Env = []string{
		"HOME=" + home,
		"MISE_DATA_DIR=" + miseData,
		"PATH=" + testPath,
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("activationPrefix bash failed: %v\n%s", err, out)
	}
	gotPath := strings.TrimSpace(string(out))
	blockIdx := strings.Index(gotPath, e.BlockDir())
	launchIdx := strings.Index(gotPath, e.LaunchDir())
	miseIdx := strings.Index(gotPath, activeToolBin)
	if miseIdx < 0 {
		t.Fatalf("activeToolBin %q missing from PATH after activationPrefix: %s", activeToolBin, gotPath)
	}
	if blockIdx < 0 || blockIdx > miseIdx {
		t.Errorf("BlockDir (%d) must precede activeToolBin (%d) in PATH: %s", blockIdx, miseIdx, gotPath)
	}
	if launchIdx < 0 || launchIdx > miseIdx {
		t.Errorf("LaunchDir (%d) must precede activeToolBin (%d) in PATH: %s", launchIdx, miseIdx, gotPath)
	}

	// Test non-interactive Bashrc preserves activeToolBin when resetting PATH.
	rcPath := filepath.Join(home, ".bashrc")
	if err := os.WriteFile(rcPath, []byte(Bashrc(e)), 0o644); err != nil {
		t.Fatal(err)
	}
	cmdRC := exec.Command("bash", "-c", prefix+`. "`+rcPath+`" && printf '%s\n' "$PATH"`)
	cmdRC.Env = []string{
		"HOME=" + home,
		"MISE_DATA_DIR=" + miseData,
		"PATH=" + testPath,
	}
	outRC, err := cmdRC.CombinedOutput()
	if err != nil {
		t.Fatalf("non-interactive bashrc failed: %v\n%s", err, outRC)
	}
	gotRCPath := strings.TrimSpace(string(outRC))
	if !strings.Contains(gotRCPath, activeToolBin) {
		t.Errorf("non-interactive Bashrc dropped activeToolBin %q from PATH: %s", activeToolBin, gotRCPath)
	}
	if strings.Index(gotRCPath, e.BlockDir()) > strings.Index(gotRCPath, activeToolBin) {
		t.Errorf("BlockDir must precede activeToolBin in non-interactive Bashrc PATH: %s", gotRCPath)
	}
	if strings.Index(gotRCPath, e.LaunchDir()) > strings.Index(gotRCPath, activeToolBin) {
		t.Errorf("LaunchDir must precede activeToolBin in non-interactive Bashrc PATH: %s", gotRCPath)
	}
}
