package entrypoint

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// writeFakeNpm puts an `npm` on PATH that appends what each call was given, and where it ran, to
// $FAKE_NPM_LOG. `npm view` answers 9.9.9 (newer than the installed 1.0.0) and every call succeeds.
func writeFakeNpm(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	script := `#!/bin/sh
{
  printf 'ARGS:%s\n' "$*"
  printf 'PREFIX:%s\n' "$NPM_CONFIG_PREFIX"
  printf 'LOWER:%s\n' "${npm_config_prefix-unset}"
  printf 'HOME:%s\n' "$HOME"
  printf 'CACHE:%s\n' "$NPM_CONFIG_CACHE"
  printf 'END\n'
} >> "$FAKE_NPM_LOG"
if [ "$1" = view ]; then echo 9.9.9; fi
exit 0
`
	if err := os.WriteFile(filepath.Join(dir, "npm"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	log := filepath.Join(t.TempDir(), "npm.log")
	t.Setenv("FAKE_NPM_LOG", log)
	return log
}

// npmCalls splits the fake npm log into one record per call, each a map of its lines.
func npmCalls(t *testing.T, log string) []map[string]string {
	t.Helper()
	raw, err := os.ReadFile(log)
	if err != nil {
		t.Fatalf("no npm subprocess ran: %v", err)
	}
	var calls []map[string]string
	cur := map[string]string{}
	for _, line := range strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n") {
		if line == "END" {
			calls = append(calls, cur)
			cur = map[string]string{}
			continue
		}
		k, v, _ := strings.Cut(line, ":")
		cur[k] = v
	}
	return calls
}

// TestServerRefreshNpmRunsInTheWritablePrefix pins the npm prefix wiring on the real refresh path:
// the process environment a macos-user refresh inherits names the read-only nix-store prefix, and
// both npm subprocesses (`npm view` for the stale check, `npm install -g` for the newer version)
// must run in the guest's writable prefix instead, with the inherited spellings stripped.
func TestServerRefreshNpmRunsInTheWritablePrefix(t *testing.T) {
	log := writeFakeNpm(t)
	home := t.TempDir()
	const nix = "/nix/store/read-only-nodejs/lib"
	t.Setenv("NPM_CONFIG_PREFIX", nix)
	t.Setenv("npm_config_prefix", nix)
	t.Setenv("NPM_CONFIG_CACHE", nix+"/cache")

	writable := filepath.Join(home, ".npm-global")
	if err := os.MkdirAll(filepath.Join(writable, "lib", "node_modules", "acme-mcp-pkg"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(writable, "lib", "node_modules", "acme-mcp-pkg", "package.json"),
		[]byte(`{"version":"1.0.0"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	start := filepath.Join(home, filepath.FromSlash(JailStartRel))
	if err := os.MkdirAll(filepath.Dir(start), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(start, []byte("start-1\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	err := RefreshServers(ServerRefreshRequest{
		Env: NewRefreshEnv(home, os.Environ()), NpmSpecs: "acme-mcp-pkg", Updates: true,
		Stderr: io.Discard, Bin: "acme",
	})
	if err != nil {
		t.Fatalf("refresh of a stale server failed: %v", err)
	}
	calls := npmCalls(t, log)
	var sawView, sawInstall bool
	for _, c := range calls {
		switch {
		case strings.HasPrefix(c["ARGS"], "view "):
			sawView = true
		case strings.HasPrefix(c["ARGS"], "install -g "):
			sawInstall = true
		default:
			t.Errorf("unexpected npm call %q", c["ARGS"])
		}
		if c["PREFIX"] != writable {
			t.Errorf("npm %q ran with NPM_CONFIG_PREFIX=%q, want the writable %q (the nix-store prefix is read-only: EPERM)",
				c["ARGS"], c["PREFIX"], writable)
		}
		if c["LOWER"] != "unset" {
			t.Errorf("npm %q still sees an inherited npm_config_prefix=%q", c["ARGS"], c["LOWER"])
		}
		if c["HOME"] != home {
			t.Errorf("npm %q ran with HOME=%q, want %q", c["ARGS"], c["HOME"], home)
		}
		if want := filepath.Join(home, ".cache", "npm"); c["CACHE"] != want {
			t.Errorf("npm %q cache = %q, want %q", c["ARGS"], c["CACHE"], want)
		}
	}
	if !sawView || !sawInstall {
		t.Errorf("want both npm view and npm install -g through the refresh; saw view=%v install=%v", sawView, sawInstall)
	}
}

// TestRefreshEnvHonorsOnlyAGuestPrefix pins which inherited NPM_CONFIG_PREFIX the refresh keeps:
// an explicit prefix inside the guest home is the guest's own, while the read-only node prefix
// (or anything outside home) conflicts with it and yields $HOME/.npm-global.
func TestRefreshEnvHonorsOnlyAGuestPrefix(t *testing.T) {
	home := filepath.FromSlash("/guest/home")
	cases := []struct {
		name    string
		environ []string
		want    string
	}{
		{"no inherited prefix", nil, filepath.Join(home, ".npm-global")},
		{"read-only node prefix", []string{"NPM_CONFIG_PREFIX=/nix/store/ro/lib"}, filepath.Join(home, ".npm-global")},
		{"empty inherited prefix", []string{"NPM_CONFIG_PREFIX="}, filepath.Join(home, ".npm-global")},
		{"outside home", []string{"NPM_CONFIG_PREFIX=/guest/elsewhere"}, filepath.Join(home, ".npm-global")},
		{"explicit guest prefix", []string{"NPM_CONFIG_PREFIX=" + filepath.Join(home, "custom")}, filepath.Join(home, "custom")},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := NewRefreshEnv(home, c.environ).NpmPrefix; got != c.want {
				t.Errorf("NpmPrefix = %q, want %q", got, c.want)
			}
		})
	}
}

// TestUnrelatedProgramLauncherRunsNoServerRefresh is the blast-radius pin (PD-D1), executed rather
// than read. Two packs in one jail: `acme` is an MCP consumer whose server is yolo-installed, and
// `flapboard` is an unrelated npm program with no MCP-consuming surface. The `yolo` on PATH is a
// refresh stub that exits UpdateRefusedStatus (the launcher's stop status) whenever it is asked to
// refresh servers, so a refresh that runs would stop the launch. The unrelated launcher must run
// its program with the stub never invoked; the consumer's launcher, the control, must reach it.
func TestUnrelatedProgramLauncherRunsNoServerRefresh(t *testing.T) {
	const agent = "yolo-not-a-real-agent"
	const unrelated = "flapboard"
	home := t.TempDir()
	root := writePackWithServerAgent(t, "npm", agent)
	other := filepath.Join(root, unrelated)
	if err := os.MkdirAll(other, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := `{"name":"` + unrelated + `","contributes":[` +
		`{"kind":"program","bin":"` + unrelated + `","via":"npm","package":"` + unrelated + `-pkg"}]}`
	if err := os.WriteFile(filepath.Join(other, "pack.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	e := NewEnv(map[string]string{
		"JAIL_HOME":        home,
		"YOLO_PACK_ROOT":   root,
		"YOLO_MCP_SERVERS": acmeServerWire,
	})
	if err := GenerateAgentLaunchers(e); err != nil {
		t.Fatal(err)
	}

	// The guest prefix already holds each program, so the launcher runs it without a cold install.
	prefix := filepath.Join(home, ".npm-global")
	for _, bin := range []string{unrelated, agent} {
		if err := os.MkdirAll(filepath.Join(prefix, "bin"), 0o755); err != nil {
			t.Fatal(err)
		}
		body := "#!/bin/sh\necho " + bin + "-ran\n"
		if err := os.WriteFile(filepath.Join(prefix, "bin", bin), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// A failing registry: npm cannot be asked for a version or install one.
	npmDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(npmDir, "npm"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	stubDir := t.TempDir()
	stubLog := filepath.Join(stubDir, "calls.log")
	stub := "#!/bin/sh\necho \"$*\" >> '" + stubLog + "'\n" +
		"case \"$*\" in *refresh-servers*) echo 'refresh stub: server refresh must not run here' >&2; exit " +
		"75 ;; esac\nexit 0\n"
	if err := os.WriteFile(filepath.Join(stubDir, "yolo"), []byte(stub), 0o755); err != nil {
		t.Fatal(err)
	}
	pathEnv := npmDir + string(os.PathListSeparator) + stubDir + string(os.PathListSeparator) + "/usr/bin:/bin"

	run := func(bin string) (string, error) {
		cmd := exec.Command(filepath.Join(e.LaunchDir(), bin))
		cmd.Env = []string{"HOME=" + home, "JAIL_HOME=" + home, "PATH=" + pathEnv,
			"NPM_CONFIG_PREFIX=" + prefix, "YOLO_BYPASS_SHIMS=1", "YOLO_WORKSPACE=" + t.TempDir()}
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	calls := func() string {
		raw, _ := os.ReadFile(stubLog)
		return string(raw)
	}

	out, err := run(unrelated)
	if err != nil || !strings.Contains(out, unrelated+"-ran") {
		t.Fatalf("the unrelated %s did not run (err %v):\n%s", unrelated, err, out)
	}
	if strings.Contains(calls(), "refresh-servers") {
		t.Errorf("the unrelated %s launch invoked a server refresh; a failing update of another "+
			"program's server would block it:\n%s", unrelated, calls())
	}

	// Control: the consumer's launcher does reach the refresh, so the stub is live. The stub stops
	// that launch with UpdateRefusedStatus, which is the point: a refresh here would stop it.
	if _, err := run(agent); err == nil {
		t.Fatalf("control: the MCP-consuming %s launch ran past the refresh stub", agent)
	}
	if !strings.Contains(calls(), "refresh-servers") {
		t.Fatalf("control: the stub never saw the consumer's refresh; the isolation check proves nothing")
	}
}
