package run

// seal_test.go pins THE SEAL (docs/reference/forked-programs-as-packs.md FP-D9, seal.go) at the one
// place it can be seen whole: the container argv a sealed launch actually hands its runtime. The
// launch runs end to end through Run, with a fake `podman` on PATH recording what it is handed, under
// a user config declaring every crossing FP-D9 names — env_sources, host_files, mounts, a loophole
// pack with a machine-scope shared dir and host-layer surfaces, cache relocations, host port
// forwards, MCP and LSP servers with literal secrets — so each would cross on an ordinary launch.
//
// THE -e ASSERTION IS AN ALLOWLIST, so a crossing added to the pipeline later fails this test until
// someone decides whether a fork build may have it. The -v assertion is a containment rule: every
// bind source is this launch's own (its workspace, its state, its staged trees, yolo's binaries),
// never a host directory. And THE GREP is the rule for what those sources hold: no value of the
// user's own (sealFixtureSecrets) is in any file of the build workspace, which the jail binds
// read-write, or of the staged agents dir, or in any argv element — so a file the launch writes
// into the workspace, as the assembled config copy was, fails this test whichever site wrote it.

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/hostfloor/floortest"
	"github.com/mschulkind-oss/yolo-jail/internal/image"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	yoloruntime "github.com/mschulkind-oss/yolo-jail/internal/runtime"
)

// sealedEnvAllowlist is every -e NAME a sealed launch may hand its jail. Adding one is a decision
// about what a fork's build may see; graphics is present only as an explicit disabled value.
var sealedEnvAllowlist = map[string]bool{
	"CARGO_HOME": true, "COPILOT_ALLOW_ALL": true, "GOCACHE": true, "GOMODCACHE": true, "GOPATH": true,
	"HOME": true, "IS_SANDBOX": true, "JAIL_HOME": true, "LD_LIBRARY_PATH": true, "MISE_CACHE_DIR": true,
	"MISE_DATA_DIR": true, "MISE_ENV": true,
	"MISE_PYTHON_GITHUB_ATTESTATIONS": true, "MISE_PYTHON_PRECOMPILED_FLAVOR": true,
	"MISE_TRUSTED_CONFIG_PATHS": true, "MISE_YES": true, "NPM_CONFIG_CACHE": true, "NPM_CONFIG_PREFIX": true, "YARN_CACHE_FOLDER": true,
	"NPM_CONFIG_FUND": true, "NPM_CONFIG_UPDATE_NOTIFIER": true, "npm_config_cache": true,
	"OVERMIND_SOCKET": true, "PNPM_STORE_DIR": true, "RUSTUP_HOME": true, "SCCACHE_DIR": true, "TZ": true,
	"UV_CACHE_DIR": true, "VISUAL": true, "YOLO_AGENT_UPDATES": true, "YOLO_CONTEXT_DIR": true,
	"YOLO_CONTRACT_TAGS": true, "YOLO_DURABLE_DIR": true, "YOLO_HOST_CA_FILE": true, "YOLO_HOME_STATE": true, "YOLO_HOST_DIR": true, "YOLO_HOST_LAYERS": true,
	"YOLO_HOST_LOOPBACK": true, "YOLO_JAIL_BACKEND": true, "YOLO_HOST_OS": true, "YOLO_JAIL_MAIN": true, "YOLO_LAUNCH_ID": true,
	"YOLO_PACK_ROOT": true, "YOLO_GPU_ENABLED": true, "YOLO_SETUP": true,
	"YOLO_SEALED_BUILD": true, "YOLO_VERSION": true,
	// The boot's read-only boundary assertion carries destinations, never host bytes.
	"YOLO_READONLY_CONTEXT_MOUNTS": true,
}

// sealFixture is one launch of the seal's end-to-end fixture: a host home holding files, a user
// config declaring crossings, and a fake podman recording the argv it is handed.
type sealFixture struct {
	// dirs and files are made under the host home first (files' bodies 0600).
	dirs  []string
	files map[string]string
	// config is the user config, ~/.config/yolo-jail/config.jsonc.
	config string
	// only is Options.OnlyPacks under the seal, as the fork build act sets it; nil for none.
	only []string
	// moduleNames is the selected pack closure whose loophole declarations should be visible to
	// config validation before Run stages its private tree. Isolated fixtures must not inherit a
	// previous test's process-wide PackModules record.
	moduleNames []string
	// hostPaths are the host paths PathExists answers true for, beyond the jail's own binaries.
	hostPaths []string
}

// launch runs the fixture's one launch, sealed or not, and returns the argv its runtime was
// handed, the workspace, the host home and everything the launch printed.
func (f sealFixture) launch(t *testing.T, sealed bool) (argv []string, ws, home, printed string) {
	t.Helper()
	argv, ws, home, stdout, stderr := f.launchStreams(t, sealed)
	return argv, ws, home, stdout + stderr
}

// launchStreams is launch with the launcher's two streams kept apart, for a test about which one
// a line reaches: a jail command's stdout is the launcher's stdout, so a launch line there is read
// as the command's output by anything that pipes it.
func (f sealFixture) launchStreams(t *testing.T, sealed bool) (argv []string, ws, home, stdoutText, stderrText string) {
	t.Helper()
	home = packHome(t)
	f.prepareHome(t, home)
	argv, ws, stdoutText, stderrText = f.launchInHome(t, home, sealed)
	return argv, ws, home, stdoutText, stderrText
}

func (f sealFixture) prepareHome(t *testing.T, home string) {
	t.Helper()
	previousModules := loopholes.SnapshotPackModules()
	t.Cleanup(previousModules)
	byName := make(map[string]*packload.Pack)
	for _, p := range packload.Embedded() {
		byName[p.Name] = p
	}
	var modules []*packload.Pack
	for _, name := range f.moduleNames {
		p := byName[name]
		if p == nil {
			t.Fatalf("fixture pack %q is not embedded", name)
		}
		modules = append(modules, p)
	}
	loopholes.SetPackModules(packLoopholeModules(modules))
	for _, d := range f.dirs {
		if err := os.MkdirAll(filepath.Join(home, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for rel, body := range f.files {
		p := filepath.Join(home, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	dir := filepath.Join(home, ".config", "yolo-jail")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	// A JSONC body is the legacy file; anything else is TOML, the only file that can hold a
	// provider's key (docs/reference/providers.md#the-two-env-sets-public-and-private SE-D6).
	name := "config.toml"
	if strings.HasPrefix(strings.TrimSpace(f.config), "{") {
		name = "config.jsonc"
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(f.config), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (f sealFixture) launchInHome(t *testing.T, home string, sealed bool) (argv []string, ws, stdoutText, stderrText string) {
	t.Helper()
	// Resolved like packHome's home and dispatchOptions' repo root: every -v source is compared
	// against it, and on darwin t.TempDir() is under a /var symlink the launch may resolve.
	ws = floortest.ResolvedTemp(t)
	cname := yoloruntime.JailName(ws, "podman-self")
	bin, rec := t.TempDir(), t.TempDir()
	argvFile := filepath.Join(rec, "argv")
	// The fake runtime also notes whether the jail's host-services dir exists as its container
	// starts: the keeper starts every host service before the container, and its teardown removes
	// the dir, so that moment is the one a whole launch shows a started service at.
	script := "#!/bin/sh\nif [ \"$1\" = run ]; then printf '%s\\n' \"$@\" > '" + argvFile + "'; " +
		"if [ -e '" + hostServiceSocketsDir(cname, false) + "' ]; then : > '" + servicesAtRun(ws) + "'; fi; " +
		// And what the jail's per-agent env files hold as it starts: the launch's teardown removes
		// them once the (fake) container is gone, so this moment is the only one that sees them.
		"if [ -d '" + filepath.Join(runtimeHome(ws, "podman"), "agent-env") + "' ]; then cp -R '" +
		filepath.Join(runtimeHome(ws, "podman"), "agent-env") + "' '" + agentEnvAtRun(ws) + "'; fi; fi\nexit 3\n"
	if err := os.WriteFile(filepath.Join(bin, "podman"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	fakeAWS := "#!/bin/sh\nif [ \"$1\" = --version ]; then echo 'aws-cli/2.99.0 fake'; exit 0; fi\nexit 2\n"
	if err := os.WriteFile(filepath.Join(bin, "aws"), []byte(fakeAWS), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":/bin:/usr/bin")
	o := dispatchOptions(t, ws, "podman", new(bytes.Buffer), new(bytes.Buffer), nil)
	// Locked, since a launch past its bound is still writing them when the failure reads them.
	var stdout, stderr lockedBuffer
	o.Stdout, o.Stderr = &stdout, &stderr
	repo, _ := o.RepoRoot()
	o.PathExists = func(p string) bool {
		return p == filepath.Join(prebuiltBinDir(repo.Root), "yolo-entrypoint") || slices.Contains(f.hostPaths, p)
	}
	o.Exec = func([]string, string, []string, time.Duration) ExecResult { return ExecResult{Ran: true, RC: 0} }
	o.autoLoad = func(image.AutoLoadOptions) image.LoadResult { return image.LoadResult{OK: true, Ref: goldenImageRef} }
	o.CapturesDir = func() string { return "" }
	o.NeverAttach, o.AcceptConfigChanges = true, true
	o.Sealed = sealed
	if sealed {
		o.OnlyPacks = f.only
	}
	o.Args = []string{"yolo", "internal", "capture-run", "--out=/workspace/out", "--", "true"}
	t.Cleanup(func() { _ = os.RemoveAll(hostServiceSocketsDir(cname, false)) })
	// BOUNDED: the launch runs its keeper (in-process here, inProcessKeeper) and relays it until the
	// keeper ends, so a keeper that never ends, or a pipe something else still holds, would otherwise
	// hold this test for the package's whole timeout, as it once did.
	returned := make(chan struct{})
	go func() {
		defer close(returned)
		Run(*o)
	}()
	select {
	case <-returned:
	case <-time.After(sealedLaunchBound):
		t.Fatalf("the launch (sealed=%v) had not returned after %s\nstdout:\n%s\nstderr:\n%s",
			sealed, sealedLaunchBound, stdout.String(), stderr.String())
	}
	raw, err := os.ReadFile(argvFile)
	if err != nil {
		t.Fatalf("the launch (sealed=%v) never ran its runtime (%v)\nstdout:\n%s\nstderr:\n%s",
			sealed, err, stdout.String(), stderr.String())
	}
	return strings.Split(strings.TrimRight(string(raw), "\n"), "\n"), ws, stdout.String(), stderr.String()
}

// sealCrossingsFixture is the fixture declaring every crossing FP-D9 and FP-D11 name: env_sources,
// host_files, mounts, a loophole pack with a machine-scope shared dir and host-layer surfaces,
// cache relocations, host port forwards, a device and KVM, the host's gitignore and briefing, and
// MCP and LSP servers whose literal env and args carry a secret. The host has a nix daemon, the
// device node and /dev/kvm, so each of those crossings is one an unsealed launch makes
// (TestTheSealFixtureCrossesUnsealed).
var sealCrossingsFixture = sealFixture{
	moduleNames: []string{"claude", "codex-auth", "wire-bridge"},
	dirs:        []string{"sealtest-notes", ".config/nvim", ".config/git", ".claude", "bigdisk/hf"},
	files: map[string]string{
		".config/git/ignore":    "sealtest-host-ignore-pattern\n",
		".npmrc":                "//registry.example/:_authToken=npm-secret-token\n",
		".claude/CLAUDE.md":     "the user's own house rules\n",
		".claude/settings.json": `{"env": {"SEALTEST_IN_SETTINGS": "settings-secret"}}`,
	},
	config: `{
  "packs": ["claude"],
  "env_sources": [{"SEALTEST_SECRET": "sealtest-secret-value"}],
  "host_files": ["~/.npmrc", "~/.claude/CLAUDE.md"],
  "mounts": ["~/sealtest-notes"],
  "agents_md_extra": "sealtest-extra-secret",
  "cache_relocations": {"huggingface": "~/bigdisk/hf"},
  "network": {"forward_host_ports": [5432], "ports": ["8080:8080"]},
  "devices": ["` + sealTestDevice + `"],
  "kvm": true,
  "mcp_servers": {"sealtest": {"command": "sealtest-mcp", "env": {"SEALTEST_MCP_KEY": "sealtest-mcp-secret"}}},
  "lsp_servers": {"sealtest": {"command": "sealtest-lsp", "args": ["--token=sealtest-lsp-secret"],
    "fileExtensions": {".sealtest": "sealtest"}}}
}
`,
	hostPaths: []string{hostNixSocket, hostNixStore, sealTestDevice, "/dev/kvm"},
}

// sealFixtureSecrets is every value of the crossings fixture's that is the user's own — a secret in
// a host file, an inline env_sources value, an MCP server's literal env, an LSP server's argument,
// the host's house rules and gitignore, the user's agents_md_extra text and the name of a host
// directory its `mounts` names — and so must reach no byte a sealed jail can read.
var sealFixtureSecrets = []string{
	"sealtest-secret-value", "npm-secret-token", "settings-secret", "the user's own house rules",
	"sealtest-host-ignore-pattern", "sealtest-mcp-secret", "sealtest-lsp-secret", "sealtest-extra-secret",
	"sealtest-notes",
}

// sealBriefingCrossings are the briefing's descriptions of a crossing the seal withholds, each
// keyed by what it describes: the loopholes, the context mounts, the two port directions, the host
// nix daemon and the host loopback forwarded in (FP-D13). An unsealed launch of the crossings
// fixture renders every one (TestTheSealFixtureCrossesUnsealed); a sealed one renders none, since
// a briefing describing a host connection the build does not have is the untrue disclosure DP-B2
// rules out.
var sealBriefingCrossings = map[string]string{
	"the loopholes":                "## Loopholes — host capabilities wired into this jail",
	"the context mounts":           "## Additional Context Mounts",
	"the published ports":          "**Published Ports**",
	"the forwarded host ports":     "**Forwarded Host Ports**",
	"the host nix daemon":          "uses the host's daemon and store",
	"the host loopback forwarding": "which yolo has the network stack forward in",
}

// sealedNetworkLine is how a sealed build's briefing begins its network line.
const sealedNetworkLine = "- **Network**: Bridge mode, on the runtime's own bridge. This is a sealed build jail"

// sealedLaunch runs one launch of the crossings fixture, sealed or not.
func sealedLaunch(t *testing.T, sealed bool) (argv []string, ws, home, printed string) {
	t.Helper()
	return sealCrossingsFixture.launch(t, sealed)
}

// sealedJailReadable is every place a sealed launch writes for its jail: the build workspace,
// which the jail binds read-write at /workspace (its env files, home overlay, launch log and
// config copies included), and the launch's staged agents dir (pack tree, skeleton, briefings,
// skills).
func sealedJailReadable(ws string) []string {
	return []string{ws, filepath.Join(paths.AgentsDir(), yoloruntime.JailName(ws, "podman-self"))}
}

// grepTree reports every regular file under root whose bytes contain any needle, as
// "<path> ~ <needle>".
func grepTree(t *testing.T, root string, needles ...string) []string {
	t.Helper()
	var hits []string
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return nil
		}
		b, rerr := os.ReadFile(p)
		if rerr != nil {
			return nil
		}
		for _, n := range needles {
			if bytes.Contains(b, []byte(n)) {
				hits = append(hits, p+" ~ "+n)
			}
		}
		return nil
	})
	return hits
}

// argvCarrying reports every argv element containing any needle.
func argvCarrying(argv []string, needles ...string) []string {
	var hits []string
	for _, a := range argv {
		for _, n := range needles {
			if strings.Contains(a, n) {
				hits = append(hits, a+" ~ "+n)
			}
		}
	}
	return hits
}

// sealTestDevice is the device node the seal fixture's config passes through.
const sealTestDevice = "/dev/sealtest0"

// servicesAtRun is the file the fixture's fake runtime leaves in ws when the jail's host-services
// dir existed as its container started.
func servicesAtRun(ws string) string { return filepath.Join(ws, ".sealtest-services-at-run") }

// agentEnvAtRun is the copy the fixture's fake runtime makes, in ws, of the jail's per-agent env
// directory as its container starts (absent when the launch wrote none).
func agentEnvAtRun(ws string) string { return filepath.Join(ws, ".sealtest-agent-env-at-run") }

// sealedLaunchBound bounds one fixture launch, which takes well under a second when it works.
const sealedLaunchBound = 90 * time.Second

// keeperLineHolding is how the fixture launch's keeper line begins, up to what the keeper will hold
// (keeperLine): the container alone, or the host services and the container.
const keeperLineHolding = "A background yolo process keeps "

// sealedDeviceAllowlist is every --device a sealed launch may hand its jail: the nesting devices
// every podman jail gets (podmanNestingArgs), never one the config passes through.
var sealedDeviceAllowlist = map[string]bool{"/dev/fuse": true, "/dev/net/tun": true}

// pairs collects the values of every occurrence of flag in argv.
func argvValues(argv []string, flag string) []string {
	var out []string
	for i := 0; i+1 < len(argv); i++ {
		if argv[i] == flag {
			out = append(out, argv[i+1])
		}
	}
	return out
}

// bindSources is every -v source in argv, a named volume included as its name.
func sealedBindSources(argv []string) map[string]string {
	out := map[string]string{}
	for _, v := range argvValues(argv, "-v") {
		src, rest, _ := strings.Cut(v, ":")
		dest, _, _ := strings.Cut(rest, ":")
		out[dest] = src
	}
	return out
}

func sealWithin(dir, p string) bool {
	return p == dir || strings.HasPrefix(p, dir+string(filepath.Separator))
}

func TestASealedLaunchHandsTheJailNoCrossing(t *testing.T) {
	argv, ws, home, printed := sealedLaunch(t, true)
	cname := yoloruntime.JailName(ws, "podman-self")

	// SBC-D3: SealedBuildCacheDir() is strictly separate from GlobalCache, GlobalHome, GlobalMise,
	// and every user-home config/credential directory.
	// CBC-D4: SealedKeyedCacheDir() is likewise separate (including from SealedBuildCacheDir)
	// and is NEVER mounted into any jail.
	buildCache := paths.SealedBuildCacheDir()
	keyedCache := paths.SealedKeyedCacheDir()
	for _, forbidden := range []string{
		paths.GlobalCache(), paths.GlobalHome(), paths.GlobalMise(),
		filepath.Join(home, ".config"), filepath.Join(home, ".claude"),
		filepath.Join(home, ".ssh"), filepath.Join(home, ".gitconfig"), filepath.Join(home, ".npmrc"),
	} {
		if sealWithin(forbidden, buildCache) || sealWithin(buildCache, forbidden) {
			t.Errorf("SealedBuildCacheDir %q overlaps forbidden host path %q", buildCache, forbidden)
		}
		if sealWithin(forbidden, keyedCache) || sealWithin(keyedCache, forbidden) {
			t.Errorf("SealedKeyedCacheDir %q overlaps forbidden host path %q", keyedCache, forbidden)
		}
	}
	if sealWithin(buildCache, keyedCache) || sealWithin(keyedCache, buildCache) {
		t.Errorf("SealedKeyedCacheDir %q overlaps SealedBuildCacheDir %q", keyedCache, buildCache)
	}

	// -e: THE ALLOWLIST.
	for _, e := range argvValues(argv, "-e") {
		name, _, _ := strings.Cut(e, "=")
		if !sealedEnvAllowlist[name] {
			t.Errorf("a sealed launch hands the jail -e %s, which is not on the seal's allowlist", name)
		}
	}
	// A sealed config projection cannot request GPU exposure; its explicit zero also
	// prevents a value from any lower-priority image/runtime environment taking effect.
	if got, ok := envValue(argv, "YOLO_GPU_ENABLED"); !ok || got != "0" {
		t.Errorf("sealed launch graphics state = %q, present=%v; want explicit 0", got, ok)
	}
	// -v: every source is this launch's own — its workspace (the build's workspace, state and
	// private stores), its staged trees under the agents dir, yolo's own binaries — or a named
	// scratch volume. Never a host directory.
	repo := strings.TrimSuffix(sealedBindSources(argv)["/opt/yolo-jail/share/yolo-jail"], "/")
	for dest, src := range sealedBindSources(argv) {
		switch {
		case !strings.HasPrefix(src, "/"): // a named per-launch scratch volume
		case sealWithin(ws, src), sealWithin(filepath.Join(paths.AgentsDir(), cname), src), repo != "" && sealWithin(repo, src):
		case src == hostNixStore && dest == hostNixStore:
			// FP-D11 keeps the host's store, read-only, for store-delivered packages: toolchain.
		case src == paths.SealedBuildCacheDir() && dest == "/var/cache/yolo-build":
			// SBC-D2: the dedicated, credential-free sealed build cache store.
		default:
			t.Errorf("a sealed launch binds the host's %s at %s", src, dest)
		}
	}
	// The nix store stays, and only read-only: never the daemon socket that builds into it.
	for _, v := range argvValues(argv, "-v") {
		if strings.HasPrefix(v, hostNixStore+":") && !strings.HasSuffix(v, ":ro") {
			t.Errorf("a sealed launch binds the host's nix store writable: %s", v)
		}
	}
	// The git identity is a name and an address (FP-D11); the host's global gitignore is a file of
	// the user's home, so it neither crosses nor is named by the composed config.
	if _, ok := sealedBindSources(argv)["/home/agent/.config/git/ignore"]; ok {
		t.Error("a sealed launch binds the host's global gitignore")
	}
	if body, _ := os.ReadFile(filepath.Join(runtimeHome(ws, "podman"), "yolo-gitconfig")); strings.Contains(string(body), "excludesFile") {
		t.Errorf("a sealed launch's git config names the host's gitignore:\n%s", body)
	}
	// No host layer crossed, and the jail is told so rather than that the user has none.
	if v, _ := envValue(argv, packload.HostLayerEnvVar); v != packload.HostLayersUnsupportedWire() {
		t.Errorf("a sealed launch reports %s=%q, want the no-host-layer report", packload.HostLayerEnvVar, v)
	}
	// --device: nothing but the nesting devices every jail gets.
	for _, dev := range argvValues(argv, "--device") {
		if !sealedDeviceAllowlist[dev] {
			t.Errorf("a sealed launch passes the host's device %s through", dev)
		}
	}
	// ~/.cache and /mise are the build's own.
	for _, dest := range []string{"/home/agent/.cache", "/mise"} {
		if src := sealedBindSources(argv)[dest]; !sealWithin(ws, src) {
			t.Errorf("%s is bound from %q, not from the build's own workspace", dest, src)
		}
	}
	if slices.Contains(argv, "-p") {
		t.Errorf("a sealed launch publishes a port: %q", argv)
	}
	// The channel's one crossing is the env file, and it carries no env_sources.
	if body, err := os.ReadFile(filepath.Join(runtimeHome(ws, "podman"), "yolo-user-env.sh")); err != nil ||
		strings.Contains(string(body), "sealtest-secret-value") {
		t.Errorf("the sealed channel file (err %v) carries the user's env_sources", err)
	}
	// No briefing prepends the user's own host file.
	if stagedBriefingsHold(t, cname, "the user's own house rules") {
		t.Error("a sealed launch's briefing prepends the user's host CLAUDE.md")
	}
	// Nor describes a crossing the seal withholds, and its network line says the jail is sealed.
	for what, text := range sealBriefingCrossings {
		if stagedBriefingsHold(t, cname, text) {
			t.Errorf("a sealed launch's briefing describes %s (%q), which the seal withholds", what, text)
		}
	}
	if !stagedBriefingsHold(t, cname, sealedNetworkLine) {
		t.Errorf("a sealed launch's briefing does not say its network is the runtime's own bridge (%q)", sealedNetworkLine)
	}
	// ~/.cache and /mise are the build's own, so the briefing does not say every jail shares them.
	if stagedBriefingsHold(t, cname, "- **Every workspace on this machine**") {
		t.Error("a sealed launch's briefing says the build shares machine-wide stores with every jail")
	}
	// No host service was started, or disclosed as about to be.
	if strings.Contains(printed, "runs pack code on your machine") {
		t.Errorf("a sealed launch reached the host-service start:\n%s", printed)
	}
	// THE KEEPER STILL RUNS IT (FP-D15), and holds the container alone: its plan names no service,
	// and it refused none, since the launch ran its runtime above.
	if !strings.Contains(printed, keeperLineHolding+"this jail's container running until") {
		t.Errorf("a sealed launch's keeper line does not say it holds the container alone:\n%s", printed)
	}
	if _, err := os.Stat(hostServiceSocketsDir(cname, false)); !os.IsNotExist(err) {
		t.Errorf("a sealed launch made the host-services dir (err %v)", err)
	}
	if _, err := os.Stat(servicesAtRun(ws)); err == nil {
		t.Error("a sealed launch's keeper started host services before its container (their dir existed at the run)")
	}
	// EVERY BYTE THE JAIL CAN READ, grepped for every value of the user's own: the build workspace
	// is bound read-write at /workspace, so a file the launch writes there — the assembled config
	// copy, the launch log, an env file — is one the build reads, and the staged agents dir is
	// bound in too. And the argv, whose -e pairs are the container's environment.
	for _, root := range sealedJailReadable(ws) {
		for _, hit := range grepTree(t, root, sealFixtureSecrets...) {
			t.Errorf("a sealed launch wrote the user's own value where its jail reads it: %s", hit)
		}
	}
	for _, hit := range argvCarrying(argv, sealFixtureSecrets...) {
		t.Errorf("a sealed launch's argv carries the user's own value: %s", hit)
	}
	// The assembled config copy is the empty object (assembledConfigFor), not the user's config.
	if body, err := os.ReadFile(config.WorkspaceAssembledConfigPath(ws, "podman-self")); err != nil || strings.TrimSpace(string(body)) != "{}" {
		t.Errorf("a sealed launch's assembled config copy (err %v) is not the empty object:\n%s", err, body)
	}
	// No MCP or LSP server (agentServerTables): a build runs no agent.
	jail := launchedJailEnv(t, argv, ws)
	for name, want := range map[string]string{"YOLO_MCP_SERVERS": "{}", "YOLO_LSP_SERVERS": "{}"} {
		if v := jail[name]; v != want {
			t.Errorf("a sealed launch hands the jail %s=%s, want %s", name, v, want)
		}
	}
}

func TestANarrowedSealedLaunchSkipsBriefingAndSkills(t *testing.T) {
	f := sealCrossingsFixture
	f.only = []string{"claude"}
	_, ws, _, _ := f.launch(t, true)
	cname := yoloruntime.JailName(ws, "podman-self")

	if matches, _ := filepath.Glob(filepath.Join(paths.AgentsDir(), cname, "briefing-*")); len(matches) != 0 {
		t.Errorf("a narrowed sealed launch staged briefing files %v, want none", matches)
	}
	if skills, _ := filepath.Glob(filepath.Join(paths.AgentsDir(), cname, "skills-*")); len(skills) != 0 {
		t.Errorf("a narrowed sealed launch staged skills dirs %v, want none", skills)
	}
}

// TestTheSealFixtureCrossesUnsealed is the fixture's own proof: the same config, UNSEALED, does
// hand the jail the crossings the test above says the seal withholds — so a gate removed from any
// of those sites is a failure there rather than a fixture that never exercised it.
func TestTheSealFixtureCrossesUnsealed(t *testing.T) {
	argv, ws, home, printed := sealedLaunch(t, false)
	// The keeper's host services: unsealed, the plan names the claude pack's broker, so a sealed
	// plan's naming none is the seal's doing.
	if !strings.Contains(printed, keeperLineHolding+"this jail and its host services (") ||
		!strings.Contains(printed, "the claude-oauth-broker service") {
		t.Errorf("the unsealed fixture's keeper holds no host service, so that site is unexercised:\n%s", printed)
	}
	if _, err := os.Stat(servicesAtRun(ws)); err != nil {
		t.Errorf("the unsealed fixture's keeper started no host service before its container (%v), so that site is unexercised", err)
	}
	srcs := sealedBindSources(argv)
	var sawHome, sawCache bool
	for _, src := range srcs {
		sawHome = sawHome || sealWithin(filepath.Join(home, "sealtest-notes"), src)
		sawCache = sawCache || src == paths.GlobalCache()
	}
	if !sawHome {
		t.Errorf("the unsealed fixture does not bind ~/sealtest-notes, so the `mounts` site is unexercised: %v", srcs)
	}
	if !sawCache {
		t.Errorf("the unsealed fixture does not bind the machine cache: %v", srcs)
	}
	if _, ok := srcs["/home/agent/.config/git/ignore"]; !ok {
		t.Errorf("the unsealed fixture does not bind the host's gitignore, so that site is unexercised: %v", srcs)
	}
	if _, ok := srcs[hostNixSocket]; !ok {
		t.Errorf("the unsealed fixture does not bind the nix daemon socket, so that site is unexercised: %v", srcs)
	}
	for _, dev := range []string{sealTestDevice, "/dev/kvm"} {
		if !slices.Contains(argvValues(argv, "--device"), dev) {
			t.Errorf("the unsealed fixture does not pass %s through, so that site is unexercised", dev)
		}
	}
	if !slices.Contains(argv, "-p") {
		t.Error("the unsealed fixture publishes no port, so the publish site is unexercised")
	}
	body, _ := os.ReadFile(filepath.Join(runtimeHome(ws, "podman"), "yolo-user-env.sh"))
	if !strings.Contains(string(body), "sealtest-secret-value") {
		t.Error("the unsealed fixture's env_sources never reach the channel file")
	}
	wantClaude := filepath.Join(home, ".claude", "CLAUDE.md")
	var claudeBound bool
	for _, src := range srcs {
		claudeBound = claudeBound || src == wantClaude
	}
	if !claudeBound {
		t.Errorf("the unsealed fixture does not bind the user's CLAUDE.md host file: %v", srcs)
	}
	// Every crossing the sealed briefing must not describe is described unsealed, with the user's
	// agents_md_extra and the machine-wide stores, so the seal's withholding each is its doing.
	for what, text := range sealBriefingCrossings {
		if !stagedBriefingsHold(t, yoloruntime.JailName(ws, "podman-self"), text) {
			t.Errorf("the unsealed fixture's briefing does not describe %s (%q), so that site is unexercised", what, text)
		}
	}
	for _, text := range []string{"sealtest-extra-secret", "- **Every workspace on this machine**"} {
		if !stagedBriefingsHold(t, yoloruntime.JailName(ws, "podman-self"), text) {
			t.Errorf("the unsealed fixture's briefing does not carry %q, so that site is unexercised", text)
		}
	}
	if stagedBriefingsHold(t, yoloruntime.JailName(ws, "podman-self"), sealedNetworkLine) {
		t.Error("the unsealed fixture's briefing calls its jail sealed")
	}
	// The assembled config copy, the MCP and LSP tables and the LSP plugin cross
	// unsealed, so a sealed launch's withholding each is the seal's doing.
	if body, _ := os.ReadFile(config.WorkspaceAssembledConfigPath(ws, "podman-self")); !strings.Contains(string(body), "sealtest-secret-value") {
		t.Errorf("the unsealed fixture's assembled config copy carries no env_sources value:\n%s", body)
	}
	jail := launchedJailEnv(t, argv, ws)
	for name, secret := range map[string]string{"YOLO_MCP_SERVERS": "sealtest-mcp-secret", "YOLO_LSP_SERVERS": "sealtest-lsp-secret"} {
		if v := jail[name]; !strings.Contains(v, secret) {
			t.Errorf("the unsealed fixture's %s=%s carries no %q, so that site is unexercised", name, v, secret)
		}
	}
	if hits := grepTree(t, filepath.Join(paths.AgentsDir(), yoloruntime.JailName(ws, "podman-self")), "sealtest-lsp-secret"); len(hits) == 0 {
		t.Error("the unsealed fixture renders no LSP plugin from lsp_servers, so that site is unexercised")
	}
}

// stagedBriefingsHold reports whether any briefing the launch staged for cname contains text.
func stagedBriefingsHold(t *testing.T, cname, text string) bool {
	t.Helper()
	matches, _ := filepath.Glob(filepath.Join(paths.AgentsDir(), cname, "briefing-*"))
	for _, m := range matches {
		if body, err := os.ReadFile(m); err == nil && strings.Contains(string(body), text) {
			return true
		}
	}
	// And the jail-mechanics topic files the briefings' core points at, each headed `## ` as the
	// inlined fallback heads it (docs/reference/agent-briefings.md): a crossing that left the briefing
	// for a topic file is still described to the agent.
	topics, _ := filepath.Glob(filepath.Join(paths.AgentsDir(), cname, "skills-*", "jail-mechanics", "topics", "*.md"))
	for _, m := range topics {
		if body, err := os.ReadFile(m); err == nil && strings.Contains("#"+string(body), text) {
			return true
		}
	}
	return false
}

// TestASealedBuildReachesNoHostServiceThroughTheNetwork: the seal withholds a port forward because
// a forward reaches a host service (FP-D11), and the host's network reaches every one of them. So a
// sealed build is handed neither the host's loopback — the forwarding option a rootless pasta host
// gets on the default bridge — nor the host's namespace a user config's `network.mode: "host"` asks
// for: either puts every service the host binds to 127.0.0.1 in reach of the build. The build keeps
// the network itself, on the runtime's own bridge, for its dependencies.
func TestASealedBuildReachesNoHostServiceThroughTheNetwork(t *testing.T) {
	for name, cfgNet := range map[string]any{"the default bridge": nil, `network.mode "host"`: newConfig("mode", "host")} {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			emptyLoopholeDirs(t)
			for _, sealed := range []bool{false, true} {
				o, _ := pastaHostOptions(t, "/ws", home, false)
				o.Sealed = sealed
				in := relocationInput(t, "podman", t.TempDir(), nil)
				in.sealed = sealed
				if cfgNet != nil {
					in.cfg.Set("network", cfgNet)
				}
				argv := o.assembleRunCmd(in)
				selectors := networkSelectors(argv)
				loopback, _ := envValue(argv, paths.HostLoopbackEnvVar)
				if !sealed {
					// The fixture's own proof: unsealed, this host does reach the host's network.
					if len(selectors) == 0 {
						t.Fatalf("the unsealed fixture emits no network selector, so the site is unexercised")
					}
					continue
				}
				if len(selectors) != 0 {
					t.Errorf("a sealed build is handed the host's network: %v", selectors)
				}
				if loopback != paths.HostLoopbackUnknown {
					t.Errorf("a sealed build is told %s=%q, want %q: yolo asked for no forwarding",
						paths.HostLoopbackEnvVar, loopback, paths.HostLoopbackUnknown)
				}
			}
		})
	}
}

// A SEALED BUILD'S NETWORK, AS ITS START LINE NAMES IT, IS THE ONE ITS LAUNCH APPLIES: the runtime's
// bridge on a host, and the launcher's own namespace from inside a container, where a nested podman is
// forced onto --net=host whatever the seal asks. SealedBuildSharesLauncherNetwork answers the same
// question as assembleRunCmd's argv for both. Red when the predicate stops reading the nested-container
// probe the assembler reads, which is how a jail's build was told it ran bridged.
func TestASealedBuildsNetworkDisclosureIsWhatItsLaunchApplies(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	emptyLoopholeDirs(t)
	for _, nested := range []bool{false, true} {
		o, _ := pastaHostOptions(t, "/ws", home, nested)
		o.Sealed = true
		in := relocationInput(t, "podman", t.TempDir(), nil)
		in.sealed = true
		shared := slices.Contains(networkSelectors(o.assembleRunCmd(in)), "--net=host")
		if shared != nested {
			t.Fatalf("nested %v: the sealed argv shares the launcher's network %v; the fixture is not what it says", nested, shared)
		}
		if got := sealedBuildSharesNetns("podman", false, o.PathExists); got != shared {
			t.Errorf("nested %v: the start line's predicate says shared %v, the argv %v", nested, got, shared)
		}
		if got := sealedBuildSharesNetns("", false, o.PathExists); got != shared {
			t.Errorf("nested %v: with the runtime left to the build's launch the predicate says %v, want %v", nested, got, shared)
		}
	}
	if sealedBuildSharesNetns("container", false, func(string) bool { return true }) {
		t.Error("Apple Container's sealed build is said to share the launcher's network; it runs on its own bridge")
	}
}

func TestSealedBuildCacheMountAndEnv(t *testing.T) {
	// Sealed end-to-end launch: mounts paths.SealedBuildCacheDir() at /var/cache/yolo-build,
	// creates tool cache subdirs (0o755) + cargo-registry/.package-cache (0o644), symlinks
	// build-mise/cargo/{registry,git,.package-cache}, and sets Go/npm/pnpm/uv cache env vars
	// while keeping CARGO_HOME=/mise/cargo.
	sealedArgv, ws, _, _ := sealedLaunch(t, true)
	cacheRoot := paths.SealedBuildCacheDir()
	binds := sealedBindSources(sealedArgv)
	if got := binds["/var/cache/yolo-build"]; got != cacheRoot {
		t.Errorf("sealed /var/cache/yolo-build source = %q, want %q", got, cacheRoot)
	}
	keyedRoot := paths.SealedKeyedCacheDir()
	for dest, src := range binds {
		if sealWithin(keyedRoot, src) || sealWithin(src, keyedRoot) {
			t.Errorf("sealed launch unexpectedly binds SealedKeyedCacheDir (%s -> %s)", src, dest)
		}
	}
	for dest := range binds {
		if strings.HasPrefix(dest, "/mise/") {
			t.Errorf("sealed launch has nested bind mount %q under /mise", dest)
		}
	}
	for _, sub := range []string{"go-build", "go-mod", "npm", "pnpm-store", "uv", "cargo-registry", "cargo-git", "sccache"} {
		info, err := os.Stat(filepath.Join(cacheRoot, sub))
		if err != nil {
			t.Fatalf("sealed build cache subdir %s missing: %v", sub, err)
		}
		if !info.IsDir() {
			t.Errorf("sealed build cache subdir %s is not a directory", sub)
		}
		if perm := info.Mode().Perm(); perm != 0o755 {
			t.Errorf("sealed build cache subdir %s mode = %o, want 0755", sub, perm)
		}
	}
	lockInfo, err := os.Stat(filepath.Join(cacheRoot, "cargo-registry", ".package-cache"))
	if err != nil {
		t.Fatalf("cargo-registry/.package-cache missing: %v", err)
	}
	if !lockInfo.Mode().IsRegular() {
		t.Errorf("cargo-registry/.package-cache is not a regular file")
	}
	if perm := lockInfo.Mode().Perm(); perm != 0o644 {
		t.Errorf("cargo-registry/.package-cache mode = %o, want 0644", perm)
	}

	miseDir := filepath.Join(paths.WorkspaceStateDir(ws), sealedMiseLeaf)
	wantCargoLinks := map[string]string{
		"registry":       "/var/cache/yolo-build/cargo-registry",
		"git":            "/var/cache/yolo-build/cargo-git",
		".package-cache": "/var/cache/yolo-build/cargo-registry/.package-cache",
	}
	for name, wantTarget := range wantCargoLinks {
		gotTarget, err := os.Readlink(filepath.Join(miseDir, "cargo", name))
		if err != nil {
			t.Fatalf("Readlink build-mise/cargo/%s: %v", name, err)
		}
		if gotTarget != wantTarget {
			t.Errorf("build-mise/cargo/%s -> %q, want %q", name, gotTarget, wantTarget)
		}
	}

	wantEnv := map[string]string{
		"CARGO_HOME":       "/mise/cargo",
		"GOCACHE":          "/var/cache/yolo-build/go-build",
		"GOMODCACHE":       "/var/cache/yolo-build/go-mod",
		"NPM_CONFIG_CACHE": "/var/cache/yolo-build/npm",
		"npm_config_cache": "/var/cache/yolo-build/npm",
		"PNPM_STORE_DIR":   "/var/cache/yolo-build/pnpm-store",
		"SCCACHE_DIR":      "/var/cache/yolo-build/sccache",
		"UV_CACHE_DIR":     "/var/cache/yolo-build/uv",
	}
	for k, want := range wantEnv {
		if got, ok := envValue(sealedArgv, k); !ok || got != want {
			t.Errorf("sealed launch -e %s = %q (present=%v), want %q", k, got, ok, want)
		}
	}

	// Unsealed end-to-end launch: binds neither /var/cache/yolo-build nor SealedBuildCacheDir,
	// leaves CARGO_HOME at /mise/cargo and NPM_CONFIG_CACHE at /home/agent/.cache/npm without
	// GOCACHE/GOMODCACHE/npm_config_cache/PNPM_STORE_DIR/UV_CACHE_DIR.
	unsealedArgv, _, _, _ := sealedLaunch(t, false)
	if src, ok := sealedBindSources(unsealedArgv)["/var/cache/yolo-build"]; ok {
		t.Errorf("unsealed launch unexpectedly binds /var/cache/yolo-build from %q", src)
	}
	for dest, src := range sealedBindSources(unsealedArgv) {
		if src == paths.SealedBuildCacheDir() {
			t.Errorf("unsealed launch unexpectedly binds SealedBuildCacheDir at %s", dest)
		}
		if sealWithin(keyedRoot, src) || sealWithin(src, keyedRoot) {
			t.Errorf("unsealed launch unexpectedly binds SealedKeyedCacheDir (%s -> %s)", src, dest)
		}
	}
	if got, ok := envValue(unsealedArgv, "CARGO_HOME"); !ok || got != "/mise/cargo" {
		t.Errorf("unsealed CARGO_HOME = %q (present=%v), want /mise/cargo", got, ok)
	}
	if got, ok := envValue(unsealedArgv, "NPM_CONFIG_CACHE"); !ok || got != "/home/agent/.cache/npm" {
		t.Errorf("unsealed NPM_CONFIG_CACHE = %q (present=%v), want /home/agent/.cache/npm", got, ok)
	}
	for _, k := range []string{"GOCACHE", "GOMODCACHE", "npm_config_cache", "PNPM_STORE_DIR", "SCCACHE_DIR", "UV_CACHE_DIR"} {
		if got, ok := envValue(unsealedArgv, k); ok {
			t.Errorf("unsealed launch unexpectedly sets %s=%q", k, got)
		}
	}

	// Both container backends (podman and container) emit /var/cache/yolo-build only when
	// in.sealed && in.sealedBuildCache != "".
	for _, rt := range []string{"podman", "container"} {
		home := t.TempDir()
		t.Setenv("HOME", home)
		emptyLoopholeDirs(t)
		o := goldenOptions("/ws", home)
		o.Sealed = true
		in := relocationInput(t, rt, t.TempDir(), nil)
		in.sealed = true
		in.sealedBuildCache = "/host/build-cache"
		argv := o.assembleRunCmd(in)
		if got := sealedBindSources(argv)["/var/cache/yolo-build"]; got != "/host/build-cache" {
			t.Errorf("%s sealed argv /var/cache/yolo-build = %q, want /host/build-cache", rt, got)
		}

		in.sealed = false
		unsealed := o.assembleRunCmd(in)
		if src, ok := sealedBindSources(unsealed)["/var/cache/yolo-build"]; ok {
			t.Errorf("%s unsealed argv unexpectedly binds /var/cache/yolo-build from %q", rt, src)
		}
	}
}

func TestEnsureSealedBuildCacheFailsLoudly(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	// Block GlobalStorage() with a regular file so ensureSealedBuildCache cannot MkdirAll.
	storage := paths.GlobalStorage()
	if err := os.MkdirAll(filepath.Dir(storage), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(storage, []byte("not-a-dir"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ensureSealedBuildCache(); err == nil {
		t.Fatal("ensureSealedBuildCache() succeeded when GlobalStorage() is a file, want error")
	}

	// Block cargo-registry/.package-cache with a directory so OpenFile fails loudly.
	home2 := t.TempDir()
	t.Setenv("HOME", home2)
	if err := os.MkdirAll(filepath.Join(paths.SealedBuildCacheDir(), "cargo-registry", ".package-cache"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := ensureSealedBuildCache(); err == nil {
		t.Fatal("ensureSealedBuildCache() succeeded when cargo-registry/.package-cache is a directory, want error")
	}
}

func TestSealedBuildCacheReusedAcrossInvocations(t *testing.T) {
	home := packHome(t)
	sealCrossingsFixture.prepareHome(t, home)

	// First sealed build in ws1: mounts paths.SealedBuildCacheDir() at /var/cache/yolo-build
	// and writes a build artifact into go-build.
	argv1, ws1, _, _ := sealCrossingsFixture.launchInHome(t, home, true)
	cacheRoot := paths.SealedBuildCacheDir()
	if got := sealedBindSources(argv1)["/var/cache/yolo-build"]; got != cacheRoot {
		t.Fatalf("invocation 1 /var/cache/yolo-build source = %q, want %q", got, cacheRoot)
	}
	artifact := filepath.Join(cacheRoot, "go-build", "warm-artifact.txt")
	if err := os.WriteFile(artifact, []byte("compiled-by-build-1\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Second sealed build in a distinct workspace ws2 under the same HOME: mounts the exact same
	// persistent host cache directory with the first build's artifact still present, while
	// exposing zero host credentials, GlobalCache(), or user-home config.
	argv2, ws2, _, _ := sealCrossingsFixture.launchInHome(t, home, true)
	if ws1 == ws2 {
		t.Fatalf("expected distinct workspaces for the two invocations, both got %q", ws1)
	}
	if got := sealedBindSources(argv2)["/var/cache/yolo-build"]; got != cacheRoot {
		t.Fatalf("invocation 2 /var/cache/yolo-build source = %q, want %q", got, cacheRoot)
	}
	gotBytes, err := os.ReadFile(artifact)
	if err != nil {
		t.Fatalf("artifact written by invocation 1 missing after invocation 2: %v", err)
	}
	if string(gotBytes) != "compiled-by-build-1\n" {
		t.Errorf("artifact contents = %q, want %q", string(gotBytes), "compiled-by-build-1\n")
	}

	for i, argv := range [][]string{argv1, argv2} {
		for dest, src := range sealedBindSources(argv) {
			if src == paths.GlobalCache() || src == paths.GlobalHome() || src == paths.GlobalMise() {
				t.Errorf("invocation %d unexpectedly binds machine store %q at %s", i+1, src, dest)
			}
			for _, secretDir := range []string{".config", ".claude", ".ssh", ".npmrc"} {
				if sealWithin(filepath.Join(home, secretDir), src) {
					t.Errorf("invocation %d unexpectedly binds user-home %s (%q) at %s", i+1, secretDir, src, dest)
				}
			}
		}
		for _, hit := range argvCarrying(argv, sealFixtureSecrets...) {
			t.Errorf("invocation %d argv carries user secret: %s", i+1, hit)
		}
	}
	for _, root := range append(sealedJailReadable(ws1), append(sealedJailReadable(ws2), cacheRoot)...) {
		for _, hit := range grepTree(t, root, sealFixtureSecrets...) {
			t.Errorf("sealed readable tree %q carries user secret: %s", root, hit)
		}
	}
}

func TestSccacheCacheSizeForwardedUnsealedOnly(t *testing.T) {
	home := t.TempDir()
	emptyLoopholeDirs(t)
	o := goldenOptions("/ws", home)
	o.Getenv = func(k string) string {
		if k == "SCCACHE_CACHE_SIZE" {
			return "20G"
		}
		return ""
	}
	in := relocationInput(t, "podman", t.TempDir(), nil)
	in.sealed = false
	unsealed := o.assembleRunCmd(in)
	if got, ok := envValue(unsealed, "SCCACHE_CACHE_SIZE"); !ok || got != "20G" {
		t.Errorf("unsealed SCCACHE_CACHE_SIZE = %q (present=%v), want 20G", got, ok)
	}

	o.Sealed = true
	in.sealed = true
	in.sealedBuildCache = "/host/build-cache"
	sealed := o.assembleRunCmd(in)
	if got, ok := envValue(sealed, "SCCACHE_CACHE_SIZE"); ok {
		t.Errorf("sealed launch unexpectedly forwarded SCCACHE_CACHE_SIZE=%q", got)
	}
}
