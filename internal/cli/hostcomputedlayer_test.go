package cli

// hostcomputedlayer_test.go pins OQ-HC1 at the CLI's front doors (docs/reference/host-agent-environment.md):
// `yolo host apply --assert`, the automatic apply a wrapped launch runs (`host_apply_on_launch`),
// and `yolo config render|ls --setup host-self` all compose the host's derive inputs (composeHostInputs)
// and hand them to the render, so your MCP servers, LSP servers, providers and selected model
// reach host agents' files as they reach a jail's. Each test goes through the real command, in a
// temp HOME with YOLO_CTX_ROOT pointed at an empty dir, so deleting the composition from
// applyHostSurveyed or configRenderHost fails it. Every user config declares
// `host_management: "own"`: the unset key is `none` since the `assert` retirement (OQ-CO14),
// under which the host composes nothing and none of these front doors renders a layer.

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// hostComputedHome is a temp HOME whose user config is cfg, with the environment neutralized:
// not in a jail, no staged host layers, an empty ctx root, the declared binaries stubbed.
func hostComputedHome(t *testing.T, cfg string) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("YOLO_VERSION", "")
	t.Setenv("YOLO_USE_PROFILES", "")
	t.Setenv("YOLO_CTX_ROOT", t.TempDir())
	t.Chdir(t.TempDir())
	writeFile(t, filepath.Join(home, ".config", "yolo-jail", "config.jsonc"), cfg)
	stubDeclaredBins(t)
	return home
}

// readJSONAt decodes home/rel.
func readJSONAt(t *testing.T, home, rel string) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(home, rel))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("%s: %v\n%s", rel, err, raw)
	}
	return m
}

// THE REAL `yolo host apply --assert`, end to end: pi with a user MCP server, an LSP server and
// `profile` selecting the codex profile. Every derived pi surface gets its computed layer,
// and the inputs the host does not carry — the retired preset key, an entry naming a jail path —
// are named.
func TestYoloHostApplyAssertWritesTheComputedLayer(t *testing.T) {
	home := hostComputedHome(t, `{"packs":["pi","codex-auth"],"host_management":"own",
		"mcp_servers":{"tavily":{"command":"npx","args":["-y","tavily-mcp"]},
		               "jailed":{"command":"/ctx/bin/mcp"}},
		"mcp_presets":["sequential-thinking"],
		"profile":{"pi":"codex"}}`)
	if len(entrypoint.JailPathsIn("/ctx/bin/mcp", home)) == 0 {
		t.Fatal("fixture command must be outside rendered HOME and classified jail-only")
	}

	var out, errw bytes.Buffer
	if rc := hostMain([]string{"apply", "--assert"}, &out, &errw, false, strings.NewReader("y\n")); rc != 0 {
		t.Fatalf("yolo host apply --assert rc=%d\n%s%s", rc, out.String(), errw.String())
	}
	report := out.String() + errw.String()

	models, _ := readJSONAt(t, home, ".pi/agent/yolo-openai-codex-models.json")["models"].([]any)
	if len(models) == 0 {
		t.Errorf("pi/codex-models holds no openai-codex list at the host")
	}
	servers, _ := readJSONAt(t, home, ".pi/agent/mcp.json")["mcpServers"].(map[string]any)
	if _, ok := servers["tavily"]; !ok {
		t.Errorf("your mcp_servers entry did not reach pi/mcp (~/.pi/agent/mcp.json, the "+
			"file pi's own MCP client reads): %v", servers)
	}
	if _, err := os.Stat(filepath.Join(home, ".pi", "agent", "mcp-adapter.json")); !os.IsNotExist(err) {
		t.Errorf("host apply wrote pi-mcp-adapter's mcp-adapter.json (stat err %v): pi's MCP "+
			"servers go to mcp.json now", err)
	}
	for _, absent := range []string{"jailed", "sequential-thinking"} {
		if _, ok := servers[absent]; ok {
			t.Errorf("%s reached a real home: %v", absent, servers)
		}
	}
	if countLines(report, "mcp_servers jailed is not written at the host") != 1 ||
		!strings.Contains(report, "config.mcp_presets: yolo no longer reads this key") {
		t.Errorf("the omitted inputs are not named in the report:\n%s", report)
	}
	settings := readJSONAt(t, home, ".pi/agent/settings.json")
	if settings["defaultProvider"] != "openai-codex" || settings["defaultModel"] == nil {
		t.Errorf("profile pi=codex did not select pi's provider and model: %v", settings)
	}
}

// THE WRAPPER'S AUTOMATIC APPLY — through its real call site, `yolo host -- <program>` with
// `host_apply_on_launch` — renders the computed layer too (OQ-HC1: "and the auto one in a
// wrapper"). A settled home gains an MCP server in the user config; the next wrapped launch
// writes it into claude's file, and a second launch finds nothing to do.
func TestTheWrapperAutoApplyWritesTheComputedLayer(t *testing.T) {
	home := gateFixture(t, true)
	writeFile(t, filepath.Join(home, ".config", "yolo-jail", "config.jsonc"),
		`{"packs":["claude"],"host_management":"own","host_apply_on_launch":true}`)
	t.Setenv("YOLO_CTX_ROOT", t.TempDir())
	if rc, report := applyWith(t, true, nil); rc != 0 {
		t.Fatalf("assert apply rc=%d\n%s", rc, report)
	}
	writeFile(t, filepath.Join(home, ".config", "yolo-jail", "config.jsonc"),
		`{"packs":["claude"],"host_management":"own","host_apply_on_launch":true,
		  "mcp_servers":{"tavily":{"command":"npx","args":["-y","tavily-mcp"]}}}`)

	var out, errw bytes.Buffer
	rc := hostMain([]string{"--", "no-such-agent-binary"}, &out, &errw, false, nil)
	report := out.String() + errw.String()
	if rc != 127 {
		t.Fatalf("rc = %d, want 127 (the launch proceeds past the gate to the PATH lookup)\n%s", rc, report)
	}
	servers, _ := readJSONAt(t, home, ".claude.json")["mcpServers"].(map[string]any)
	if _, ok := servers["tavily"]; !ok {
		t.Fatalf("the wrapper's automatic apply did not write your mcp_servers entry into "+
			"~/.claude.json: %v\n%s", servers, report)
	}
	// Settled: the observe pass the gate runs derives from the same inputs, so it does not
	// report the rows it just wrote as drift.
	out.Reset()
	errw.Reset()
	if rc := hostMain([]string{"--", "no-such-agent-binary"}, &out, &errw, false, nil); rc != 127 ||
		strings.Contains(out.String()+errw.String(), "synchronized") {
		t.Errorf("a second wrapped launch re-applied a settled home (rc=%d):\n%s%s", rc,
			out.String(), errw.String())
	}
}

// `yolo config render --setup host-self` shows the computed layer's content — the bytes host apply
// would write, derive included — and `yolo config ls --setup host-self` lists the layer.
func TestConfigRenderAndLsAtHostShowTheComputedLayer(t *testing.T) {
	hostComputedHome(t, `{"packs":["pi","codex-auth"],"host_management":"own","mcp_servers":{"tavily":{"command":"npx"}}}`)
	rc, out, errs := runSurfaceVerb(t, "render", "pi/mcp", "--setup", "host-self")
	if rc != 0 {
		t.Fatalf("config render --setup host-self rc=%d\n%s%s", rc, out, errs)
	}
	if !strings.Contains(previewBody(t, out), `"tavily"`) {
		t.Errorf("the host preview of pi/mcp does not show your server:\n%s", out)
	}
	rc, out, errs = runSurfaceVerb(t, "render", "pi/codex-models", "--setup", "host-self")
	if rc != 0 || !strings.Contains(out, `"models"`) {
		t.Errorf("the host preview of pi/codex-models shows no list (rc=%d):\n%s%s", rc, out, errs)
	}
	rc, out, errs = runSurfaceVerb(t, "ls", "--setup", "host-self", "--all")
	if rc != 0 {
		t.Fatalf("config ls --setup host-self rc=%d\n%s%s", rc, out, errs)
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "pi/codex-models ") && !strings.Contains(line, "computed") {
			t.Errorf("config ls --setup host-self does not list pi/codex-models' computed layer: %q", line)
		}
	}
}

// The host render's jail-path check reads the install prefix from internal/paths, which cannot
// import the launcher's own constant: the two spellings must stay one path.
func TestTheJailPrefixHasOneSpelling(t *testing.T) {
	if paths.JailPrefixDir != run.JailPrefixDir {
		t.Errorf("paths.JailPrefixDir = %q, run.JailPrefixDir = %q", paths.JailPrefixDir, run.JailPrefixDir)
	}
}

// THE REAL `yolo host apply --assert` WRITES oh-omp's YAML CATALOG, under `own`, and asks first
// when it would drop a provider you added by hand (HC-D8's first-apply prompt). Until 2026-10-04
// both oh-omp surfaces were refused under the retired `assert`: "no RMW encoder for codec yaml".
// Neither surface declares `rmw`, so `own` composes both whole and the "no RMW" check below is a
// guard rather than the codec's pin; the rmw arm's yaml encoder is pinned at the writer
// (internal/entrypoint/hostrmwcodec_test.go's yaml cells).
func TestYoloHostApplyAssertWritesTheOmpYAMLCatalog(t *testing.T) {
	// llamacpp: cerebras is one of omp's own built-in providers (OQ-3), which gets no row.
	home := hostComputedHome(t, `{"packs":["omp","llamacpp"],"host_management":"own"}`)
	models := filepath.Join(home, ".oh-omp", "agent", "models.yml")
	mine := "# my catalog\nproviders:\n  mine:\n    baseUrl: http://127.0.0.1:9/v1\n" +
		"    api: openai-completions\n"
	writeFile(t, models, mine)

	var out, errw bytes.Buffer
	if rc := hostMain([]string{"apply", "--assert"}, &out, &errw, false, strings.NewReader("n\n")); rc == 0 {
		t.Fatalf("declining the first-apply prompt applied anyway:\n%s%s", out.String(), errw.String())
	}
	report := out.String() + errw.String()
	if !strings.Contains(report, "First apply") || !strings.Contains(report, "providers.mine") {
		t.Errorf("the first apply did not ask before dropping your provider:\n%s", report)
	}
	if got, _ := os.ReadFile(models); string(got) != mine {
		t.Errorf("a declined apply rewrote models.yml:\n%s", got)
	}

	out.Reset()
	errw.Reset()
	if rc := hostMain([]string{"apply", "--assert"}, &out, &errw, false, strings.NewReader("y\n")); rc != 0 {
		t.Fatalf("yolo host apply --assert rc=%d\n%s%s", rc, out.String(), errw.String())
	}
	raw, _ := os.ReadFile(models)
	if !strings.Contains(string(raw), "llamacpp:") || !strings.Contains(string(raw), "http://localhost:8080/v1") {
		t.Errorf("~/.oh-omp/agent/models.yml has no llamacpp row:\n%s\n%s", raw, out.String()+errw.String())
	}
	if strings.Contains(out.String()+errw.String(), "no RMW") {
		t.Errorf("an oh-omp surface is still refused for its codec:\n%s", out.String()+errw.String())
	}
}

// A VALUE OF YOURS A COMPUTED LEAF REPLACES IS ITS OWN REMEDY GROUP, naming the input in your
// config it is computed from, and — for a key the profile's selection writes — that a pick of
// yours after the first activation stands (HC-D17). Before 2026-10-04 the profile replaced pi's
// defaultModel and no group, no line and no count said so.
func TestHostApplyGroupsAComputedOverwriteUnderItsInput(t *testing.T) {
	home := hostComputedHome(t, `{"packs":["pi","codex-auth"],"host_management":"own","profile":{"pi":"codex"}}`)
	writeFile(t, filepath.Join(home, ".pi", "agent", "settings.json"),
		`{"theme":"dark","defaultModel":"before-yolo"}`)
	var out, errw bytes.Buffer
	hostMain([]string{"apply"}, &out, &errw, false, strings.NewReader(""))
	report := out.String() + errw.String()
	for _, want := range []string{
		"by what your profile selects: defaultModel in ~/.pi/agent/settings.json",
		"change or remove `profile` in ~/.config/yolo-jail/config.jsonc",
		"a pick of your own after that",
	} {
		if !strings.Contains(report, want) {
			t.Errorf("the dry run's computed-overwrite group lacks %q:\n%s", want, report)
		}
	}
}

// A VALUE YOUR PROFILE RECOMPUTES ON EVERY APPLY IS NOT PROMISED TO STAND. pi-subagents'
// subagents.defaultModel is computed from your profile and written on every apply, so a pick of
// yours there is replaced each time; only the selection keys (defaultModel, defaultProvider) are
// edge-triggered (HC-D17). MEASURED before 2026-10-05 (the reviewer's probe): the dry run named
// subagents.defaultModel under "a pick of your own after that (your agent's /model) stands on
// every later apply", and the apply then replaced it.
func TestHostApplyDoesNotPromiseARecomputedValueStands(t *testing.T) {
	home := hostComputedHome(t, `{"packs":["pi","codex-auth"],"host_management":"own","profile":{"pi":"codex"}}`)
	apply := func(args ...string) string {
		t.Helper()
		var out, errw bytes.Buffer
		hostMain(append([]string{"apply"}, args...), &out, &errw, false, strings.NewReader("y\ny\ny\n"))
		return out.String() + errw.String()
	}
	apply("--assert")
	settings := filepath.Join(home, ".pi", "agent", "settings.json")
	doc := readJSONAt(t, home, ".pi/agent/settings.json")
	sub, _ := doc["subagents"].(map[string]any)
	if sub == nil || sub["defaultModel"] == nil {
		t.Fatalf("fixture: the apply wrote no subagents.defaultModel: %v", doc)
	}
	sub["defaultModel"] = "my-own-subagent-model"
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, settings, string(raw))

	report := apply()
	for _, want := range []string{
		"by what yolo computes from your profile: subagents.defaultModel in ~/.pi/agent/settings.json",
		"change or remove `profile` in ~/.config/yolo-jail/config.jsonc",
	} {
		if !strings.Contains(report, want) {
			t.Errorf("the dry run's recomputed-overwrite group lacks %q:\n%s", want, report)
		}
	}
	if strings.Contains(report, "a pick of your own after that") {
		t.Errorf("the dry run promises a recomputed value of yours stands:\n%s", report)
	}
	apply("--assert")
	after, _ := readJSONAt(t, home, ".pi/agent/settings.json")["subagents"].(map[string]any)
	if after["defaultModel"] == "my-own-subagent-model" {
		t.Errorf("fixture: the derive no longer re-writes subagents.defaultModel, so this test "+
			"no longer tells the two groups apart: %v", after)
	}
}
