package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
)

// writeFile is a tiny helper for the fixtures.
func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

const piHostSettings = `{"theme":"dark","defaultModel":"claude-fable-5",` +
	`"extensions":["extensions/permission-gate.ts","extensions/git-helper.ts"]}`

// resolvedTempDir is t.TempDir() with its symlinks resolved.
func resolvedTempDir(t *testing.T) string {
	t.Helper()
	d, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// withHomeAndCwd points HOME at a scratch home and chdirs to a scratch repo,
// restoring both after the test. Returns (homeDir, repoDir).
func withHomeAndCwd(t *testing.T) (string, string) {
	t.Helper()
	// RESOLVED where minted: on macOS t.TempDir() sits under the /var -> /private/var link, and
	// the trace store refuses a root with a symlinked ancestor (perf.openStoreRoot), so a launch
	// under an unresolved home recorded no trace there while Linux passed.
	home := resolvedTempDir(t)
	repo := resolvedTempDir(t)
	t.Setenv("HOME", home)
	orig, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(repo); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(orig) })
	return home, repo
}

// TestConfigRenderExplain shows the winning layer per key.
//
// The host layer comes from the STAGED COPY now, not the destination
// ([OQ-CR6](docs/reference/config-target-resolution.md#oq-cr6)): this writes the bytes where the
// LAUNCH puts them and leaves the destination empty, so the test fails if renderSurface goes
// back to reading `~/.pi/agent/settings.json` — which after one boot is yolo's own output.
func TestConfigRenderExplain(t *testing.T) {
	withHomeAndCwd(t)
	tgt := withStagedHostLayer(t, "pi", "settings", piHostSettings, usersOwnBytes)

	var out, errw bytes.Buffer
	rc := configRender(tgt, []string{"pi", "--explain"}, &out, &errw, false)
	if rc != 0 {
		t.Fatalf("rc=%d, stderr=%s", rc, errw.String())
	}
	got := out.String()
	for _, want := range []string{
		"defaultModel\thost",
		"defaultProjectTrust\tmanaged",
		"extensions\thost",
		"theme\thost",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("--explain output missing %q:\n%s", want, got)
		}
	}
}

// TestConfigRenderExplainColor: with color forced, --explain wraps each layer
// in its distinct hue (managed=green, host=blue) and the key in cyan — the
// syntax-highlight-provenance from docs/reference/cli-color.md. With color off the output
// is plain (the byte-stable path the other tests assert).
func TestConfigRenderExplainColor(t *testing.T) {
	withHomeAndCwd(t)
	tgt := withStagedHostLayer(t, "pi", "settings", piHostSettings, usersOwnBytes)

	var out bytes.Buffer
	// Drive configRender with color=true (the front door gates this on a real
	// TTY; here we force it to assert the ANSI mapping).
	rc := configRender(tgt, []string{"pi", "--explain"}, &out, &bytes.Buffer{}, true)
	if rc != 0 {
		t.Fatalf("rc=%d", rc)
	}
	got := out.String()
	// Green for managed, blue for host, cyan for the key.
	for _, want := range []string{
		"\x1b[32mmanaged\x1b[0m", // green
		"\x1b[34mhost\x1b[0m",    // blue
		"\x1b[36m",               // cyan (keys)
	} {
		if !strings.Contains(got, want) {
			t.Errorf("--explain color output missing %q:\n%q", want, got)
		}
	}
}

// TestConfigRenderMergesThenEnforces: render is a plain merge+enforce, so every
// host-declared extension survives into the preview.
func TestConfigRenderMergesThenEnforces(t *testing.T) {
	withHomeAndCwd(t)
	tgt := withStagedHostLayer(t, "pi", "settings", piHostSettings, usersOwnBytes)

	var out, errw bytes.Buffer
	rc := configRender(tgt, []string{"pi"}, &out, &errw, false)
	if rc != 0 {
		t.Fatalf("rc=%d, stderr=%s", rc, errw.String())
	}
	got := out.String()
	if !strings.Contains(got, "permission-gate") || !strings.Contains(got, "git-helper") {
		t.Errorf("both host extensions should survive:\n%s", got)
	}
}

// TestConfigHelpExitsZero: `config`, `config --help`, `config help` answer with config help.
func TestConfigHelpExitsZero(t *testing.T) {
	for _, args := range [][]string{{}, {"--help"}, {"-h"}, {"help"}} {
		var out, errw bytes.Buffer
		rc := configRunW(args, &out, &errw)
		if rc != 0 {
			t.Errorf("config %v: rc=%d, want 0", args, rc)
		}
		if !strings.Contains(out.String(), "Usage: yolo config") || !strings.Contains(out.String(), "apply") || strings.Contains(out.String(), "render <agent[/surface]>") {
			t.Errorf("config %v: wrong config help:\n%s", args, out.String())
		}
	}
}

// TestSurfaceRenderMisuse: unknown subcommand and missing agent are machine-
// detectable errors (non-zero, message on stderr).
func TestSurfaceRenderMisuse(t *testing.T) {
	cases := []struct {
		args    []string
		wantRC  int
		wantErr string
	}{
		{[]string{"bogus"}, 2, "unknown subcommand"},
		{[]string{"render"}, 2, "needs an agent"},
		{[]string{"render", "nonesuch"}, 1, "manages no config files for agent"},
		{[]string{"render", "pi/nonesuch"}, 1, "does not manage a config file named"},
		{[]string{"render", "pi", "--bogus"}, 2, "unknown flag"},
	}
	for _, c := range cases {
		var out, errw bytes.Buffer
		rc := surfaceRunW(c.args, &out, &errw)
		if rc != c.wantRC {
			t.Errorf("config %v: rc=%d, want %d", c.args, rc, c.wantRC)
		}
		if !strings.Contains(errw.String(), c.wantErr) {
			t.Errorf("config %v: stderr %q missing %q", c.args, errw.String(), c.wantErr)
		}
	}
}

func TestSurfaceCanonicalIdentityThroughDispatch(t *testing.T) {
	var out, errw bytes.Buffer
	if rc := surfaceRunW([]string{"render", "pi/settings"}, &out, &errw); rc != 0 {
		t.Fatalf("config render pi/settings: rc=%d, stderr=%s", rc, errw.String())
	}
	if !strings.Contains(out.String(), "pi/settings") {
		t.Fatalf("canonical target did not select pi/settings:\n%s", out.String())
	}
}

func TestSurfaceIdentityValidationThroughDispatch(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"leading slash", []string{"render", "/settings"}, "is not a valid file name"},
		{"trailing slash", []string{"render", "pi/"}, "is not a valid file name"},
		{"multiple slashes", []string{"render", "pi/settings/extra"}, "is not a valid file name"},
		{"removed legacy form", []string{"render", "pi", "--surface", "settings"}, "--surface was removed"},
		{"removed equals form", []string{"render", "pi", "--surface=settings"}, "--surface was removed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out, errw bytes.Buffer
			if rc := surfaceRunW(tc.args, &out, &errw); rc != 2 {
				t.Fatalf("config %v: rc=%d, want 2; stderr=%s", tc.args, rc, errw.String())
			}
			if !strings.Contains(errw.String(), tc.want) {
				t.Fatalf("config %v: stderr %q missing %q", tc.args, errw.String(), tc.want)
			}
		})
	}
}

func TestSurfaceRemovedFlagHasMigrationHintThroughDispatch(t *testing.T) {
	for _, cmd := range []string{"render", "diff", "reset", "capture", "promote"} {
		t.Run(cmd, func(t *testing.T) {
			var out, errw bytes.Buffer
			if rc := surfaceRunW([]string{cmd, "pi", "--surface", "settings"}, &out, &errw); rc != 2 {
				t.Fatalf("config %s: rc=%d, want 2; stderr=%s", cmd, rc, errw.String())
			}
			if got := errw.String(); !strings.Contains(got, "--surface was removed") || !strings.Contains(got, "pi/settings") {
				t.Fatalf("config %s migration error was not actionable: %q", cmd, got)
			}
		})
	}
}

// A3: `config render claude` composed claude/config (~/.claude.json) even though
// the JAIL NEVER COMPOSES THAT FILE — the boot path writes it via
// writeClaudeJSON's read-modify-write, which is why the manifest labels it
// "unrendered" and ls/diff/reset already skip it. Rendering it printed live agent
// state (machineID, the full mcpServers table, onboarding timestamps) as though it
// were a yolo-composed preview, breaking the §6 promise that what render prints is
// what the jail gets.
func TestConfigRenderSkipsUnrenderedSurfaces(t *testing.T) {
	var out, errw bytes.Buffer
	rc := configRender(jailPreviewTargetForTest(t), []string{"claude"}, &out, &errw, false)
	if rc != 0 {
		t.Fatalf("rc = %d, stderr = %s", rc, errw.String())
	}
	got := out.String()
	if strings.Contains(got, "claude/config") {
		t.Errorf("render must skip the unrendered claude/config surface:\n%s", got)
	}
	// The genuinely composed surface must still render.
	if !strings.Contains(got, "claude/settings") {
		t.Errorf("render dropped claude/settings:\n%s", got)
	}
}

// A7: `config render --explain` read the surface's OWN DESTINATION as the `host`
// layer. For a yolo-OWNED surface that destination is yolo's previous output, so
// every key it had written came back labelled `host` — mise's computed [tools]
// table reported as host-provided, and a claude `model` key that exists in no boot
// layer printed as though yolo composed it.
//
// A surface gets host bytes at boot exactly when its HostSource is set
// (Surface.HasHostLayer, the predicate entrypoint.hostSurfaceBytes reads); everything
// else must compose with NO host layer, exactly as the jail does. This test is the CALL
// SITE's pin: it fails if renderSurface stops asking, because mise/config would then be
// re-read from its own previous output and every key yolo wrote would come back labelled
// `host`.
func TestConfigRenderExplainDoesNotAttributeOwnOutputToHost(t *testing.T) {
	var out, errw bytes.Buffer
	if rc := configRender(jailPreviewTargetForTest(t), []string{"mise", "--explain"}, &out, &errw, false); rc != 0 {
		t.Fatalf("rc != 0: %s", errw.String())
	}
	// mise/config has no host layer; its tools table is computed. Whatever the
	// local machine's rendered file contains, nothing may be attributed to `host`.
	for _, line := range strings.Split(out.String(), "\n") {
		if strings.HasSuffix(strings.TrimSpace(line), "\thost") {
			t.Errorf("mise/config has no host layer, but render attributed a key to it: %q", line)
		}
	}
}

// `config drift` exit codes are the agent-facing interface: 4 cannot determine (no
// baseline here; a replaced one is TestConfigDriftNamesAReplacedBaseline's), 0 in sync,
// 3 drifted. These pin them so an agent branching on $? never silently breaks.
func TestConfigDriftExitCodes(t *testing.T) {
	_, repo := withHomeAndCwd(t)
	// The setup a launch here selects, and the one a jail of it exports (SUP-D4): its records
	// are under .yolo/setups/podman-self.
	t.Setenv("YOLO_SETUP", "podman-self")
	writeFile(t, filepath.Join(repo, "yolo-jail.jsonc"), `{"packs":["claude"]}`)

	// No baseline yet → exit 4 (cannot determine).
	var out, errw bytes.Buffer
	if rc := configRunW([]string{"drift"}, &out, &errw); rc != 4 {
		t.Fatalf("no baseline should exit 4, got %d\n%s%s", rc, out.String(), errw.String())
	}

	// Freeze a baseline matching the current config → in sync, exit 0.
	writeFile(t, config.WorkspaceConfigBootPath(repo, "podman-self"), canonicalWS(t, repo))
	out.Reset()
	errw.Reset()
	if rc := configRunW([]string{"drift"}, &out, &errw); rc != 0 {
		t.Fatalf("matching baseline should exit 0, got %d\n%s%s", rc, out.String(), errw.String())
	}
	if !strings.Contains(out.String(), "In sync") {
		t.Errorf("in-sync output unclear:\n%s", out.String())
	}

	// Edit the config after the baseline → drift, exit 3, diff printed.
	writeFile(t, filepath.Join(repo, "yolo-jail.jsonc"), `{"packs":["claude","codex"]}`)
	out.Reset()
	errw.Reset()
	if rc := configRunW([]string{"drift"}, &out, &errw); rc != 3 {
		t.Fatalf("drift should exit 3, got %d\n%s%s", rc, out.String(), errw.String())
	}
	if !strings.Contains(out.String(), "codex") || !strings.Contains(out.String(), "drifted") {
		t.Errorf("drift output should name the change:\n%s", out.String())
	}
}

// OQ-LP9 R7: `config drift` must NAME the scope it does not compare.
//
// The inherited user scope is launch-frozen — a generated, filtered render taken at launch —
// so a host-side user-config edit is invisible in-jail and undetectable as drift. Before
// OQ-LP9 the host's real config.jsonc was bind-mounted live, so the question never arose.
// Saying "In sync" with no qualifier would now let an agent conclude that nothing changed
// ANYWHERE, and go debug a stale `packs` list as a code problem.
//
// The exit codes are deliberately unchanged: the limit is not itself drift, and an agent
// branching on 0/3/4 must keep working. So this asserts the OUTPUT gained a note while
// TestConfigDriftExitCodes keeps pinning the interface.
func TestConfigDriftNamesTheUserScopeItCannotCompare(t *testing.T) {
	_, repo := withHomeAndCwd(t)
	// The setup a launch here selects, and the one a jail of it exports (SUP-D4): its records
	// are under .yolo/setups/podman-self.
	t.Setenv("YOLO_SETUP", "podman-self")
	writeFile(t, filepath.Join(repo, "yolo-jail.jsonc"), `{"packs":["claude"]}`)
	writeFile(t, config.WorkspaceConfigBootPath(repo, "podman-self"), canonicalWS(t, repo))

	// On the HOST the user config is right there and live — no note, nothing to disclose.
	//
	// YOLO_VERSION must be cleared EXPLICITLY: this suite runs inside a jail, so the var is
	// genuinely set in the environment and a "host" case that did not unset it would be
	// testing the in-jail branch under a host label. (Caught by this test on its first run.)
	t.Setenv("YOLO_VERSION", "")
	var hostOut, hostErr bytes.Buffer
	if rc := configRunW([]string{"drift"}, &hostOut, &hostErr); rc != 0 {
		t.Fatalf("host: want exit 0, got %d\n%s%s", rc, hostOut.String(), hostErr.String())
	}
	if strings.Contains(hostOut.String(), "not visible in here") {
		t.Errorf("the in-jail-only note appeared on the HOST, where the user config is live:\n%s",
			hostOut.String())
	}

	// IN A JAIL the note must appear, on the in-sync path...
	t.Setenv("YOLO_VERSION", "9.9.9-test")
	var out, errw bytes.Buffer
	rc := configRunW([]string{"drift"}, &out, &errw)
	if rc != 0 {
		t.Fatalf("in-jail in-sync: want exit 0 (the note must not change the interface), got %d\n%s%s",
			rc, out.String(), errw.String())
	}
	for _, want := range []string{"WORKSPACE config only", "next launch", "config dump"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("in-sync output is missing %q — an agent reading \"In sync\" would "+
				"conclude the user half was checked too:\n%s", want, out.String())
		}
	}

	// ...and on the DRIFTED path, because the limit is a property of the command, not of
	// the result.
	writeFile(t, filepath.Join(repo, "yolo-jail.jsonc"), `{"packs":["claude","codex"]}`)
	out.Reset()
	errw.Reset()
	if rc := configRunW([]string{"drift"}, &out, &errw); rc != 3 {
		t.Fatalf("in-jail drifted: want exit 3, got %d\n%s%s", rc, out.String(), errw.String())
	}
	if !strings.Contains(out.String(), "WORKSPACE config only") {
		t.Errorf("the drifted path lost the note:\n%s", out.String())
	}
}

// `config dump` prints canonical JSON (sorted keys) of the effective config and
// exits 0.
func TestConfigDumpCanonical(t *testing.T) {
	_, repo := withHomeAndCwd(t)
	writeFile(t, filepath.Join(repo, "yolo-jail.jsonc"), `{"packs":["claude"],"resources":{"pids_limit":4096}}`)
	var out, errw bytes.Buffer
	if rc := configRunW([]string{"dump"}, &out, &errw); rc != 0 {
		t.Fatalf("dump should exit 0, got %d\n%s", rc, errw.String())
	}
	s := out.String()
	if !strings.Contains(s, `"pids_limit": 4096`) || !strings.Contains(s, `"packs"`) {
		t.Errorf("dump did not print the effective config:\n%s", s)
	}
	// Canonical: 2-space indent, so a nested key is indented and the output parses.
	if !strings.Contains(s, "\n  \"packs\"") {
		t.Errorf("dump is not 2-space-indented canonical JSON:\n%s", s)
	}
}

// canonicalWS returns the canonical snapshot JSON of a workspace's config, the form
// WriteWorkspaceBootBaseline writes — so a test can hand-place a matching baseline.
func canonicalWS(t *testing.T, repo string) string {
	t.Helper()
	wsCfg, err := config.LoadWorkspaceConfig(repo, false, func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	j, err := config.SnapshotJSON(wsCfg)
	if err != nil {
		t.Fatal(err)
	}
	return j + "\n"
}

// A macos-user session whose workspace was launched again after it started: that launch froze
// ITS config in config-boot.json, so the session's own digest (config.BootBaselineDigestEnv) no
// longer matches the file. `drift` exits 4, the "cannot determine" code an agent already keys on,
// and names the relaunch that gives it a baseline of its own — never 0, the false "in sync".
func TestConfigDriftNamesAReplacedBaseline(t *testing.T) {
	_, repo := withHomeAndCwd(t)
	// The setup a launch here selects, and the one a jail of it exports (SUP-D4): its records
	// are under .yolo/setups/podman-self.
	t.Setenv("YOLO_SETUP", "podman-self")
	writeFile(t, filepath.Join(repo, "yolo-jail.jsonc"), `{"packs":["claude"]}`)
	writeFile(t, config.WorkspaceConfigBootPath(repo, "podman-self"), canonicalWS(t, repo))
	t.Setenv("YOLO_VERSION", "9.9.9-test")
	t.Setenv("YOLO_WORKSPACE", repo) // the session's own workspace, as its launch names it
	t.Setenv(config.BootBaselineDigestEnv, "not-this-baseline")
	var out, errw bytes.Buffer
	if rc := configRunW([]string{"drift"}, &out, &errw); rc != 4 {
		t.Fatalf("a replaced baseline must exit 4, got %d\n%s%s", rc, out.String(), errw.String())
	}
	for _, want := range []string{"launched again", "relaunch"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("the replaced-baseline message is missing %q:\n%s", want, out.String())
		}
	}
	if strings.Contains(out.String(), "In sync") {
		t.Errorf("a replaced baseline was reported in sync:\n%s", out.String())
	}
}
