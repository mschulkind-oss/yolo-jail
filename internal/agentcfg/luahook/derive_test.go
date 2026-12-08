package luahook

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// derive builds a DeriveCtx with the given live tables and runs one script.
func runDerive(t *testing.T, agent, surface, script string, tables map[string]map[string]any) (map[string]any, error) {
	t.Helper()
	return GopherLuaVM{}.Derive(script, &DeriveCtx{Agent: agent, Surface: surface, Tables: tables})
}

// A passthrough derive (agy/copilot MCP): read ctx.mcp_servers, return it under
// a renamed key.
func TestDerive_Passthrough(t *testing.T) {
	script := `
yolo.derive("agy", "mcp", function(ctx)
  return { mcpServers = ctx.mcp_servers }
end)`
	tables := map[string]map[string]any{
		"mcp_servers": {"fs": map[string]any{"command": "mcp-fs", "args": []any{"/work"}}},
	}
	got, err := runDerive(t, "agy", "mcp", script, tables)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"mcpServers": map[string]any{
		"fs": map[string]any{"command": "mcp-fs", "args": []any{"/work"}},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("passthrough:\n got: %#v\nwant: %#v", got, want)
	}
}

// The tombstone sentinel decodes to Go nil (an RFC-7386 delete), NOT a dropped
// key — the behavior the computed[] tombstone/false-flag relied on and that a
// bare Lua nil would silently lose.
func TestDerive_TombstoneBecomesNil(t *testing.T) {
	script := `
yolo.derive("claude", "settings", function(ctx)
  return { mcpServers = ctx.tombstone }
end)`
	got, err := runDerive(t, "claude", "settings", script, nil)
	if err != nil {
		t.Fatal(err)
	}
	v, present := got["mcpServers"]
	if !present {
		t.Fatal("tombstoned key must be PRESENT with a nil value (RFC-7386 delete), not dropped")
	}
	if v != nil {
		t.Errorf("tombstone should decode to Go nil, got %#v", v)
	}
}

// A tombstone is a VALUE under a key wherever that key sits, an object inside an array element
// included: pi's models.json `models` is an array of rows, and a row's `thinkingLevelMap` says a
// level is unsupported with a JSON null. A sentinel AS an element has no key to delete, and is
// refused.
func TestDerive_TombstoneInsideAnArrayElementObjectBecomesNil(t *testing.T) {
	got, err := runDerive(t, "claude", "settings", `
yolo.derive("claude", "settings", function(ctx)
  return { rows = { { id = "a", levels = { off = ctx.tombstone, low = "low" } } } }
end)`, nil)
	if err != nil {
		t.Fatal(err)
	}
	rows, _ := got["rows"].([]any)
	if len(rows) != 1 {
		t.Fatalf("rows = %#v", got["rows"])
	}
	levels, _ := rows[0].(map[string]any)["levels"].(map[string]any)
	if v, present := levels["off"]; !present || v != nil || levels["low"] != "low" {
		t.Errorf("levels = %#v, want off present as nil and low kept", levels)
	}
	_, err = runDerive(t, "claude", "settings", `
yolo.derive("claude", "settings", function(ctx)
  return { rows = { ctx.tombstone } }
end)`, nil)
	if err == nil || !strings.Contains(err.Error(), "null marker directly in a list") {
		t.Errorf("a sentinel as an array element: err = %v, want the refusal", err)
	}
}

// A plain Lua nil, by contrast, drops the key (Lua tables can't hold nil) — this
// documents WHY the sentinel is needed rather than `= nil`.
func TestDerive_BareNilDropsKey(t *testing.T) {
	script := `
yolo.derive("x", "y", function(ctx)
  return { gone = nil, kept = "here" }
end)`
	got, err := runDerive(t, "x", "y", script, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, present := got["gone"]; present {
		t.Error("a bare Lua nil assignment drops the key (expected — use ctx.tombstone to delete)")
	}
	if got["kept"] != "here" {
		t.Errorf("kept: %#v", got)
	}
}

// The claude enabledPlugins flag pattern: a conditional key that is the value
// when its LSP is present and a NESTED tombstone when absent.
func TestDerive_NestedTombstoneInFlags(t *testing.T) {
	script := `
yolo.derive("claude", "settings", function(ctx)
  local plugin = { python = "pyright", go = "gopls" }
  local out = {}
  for lang, id in pairs(plugin) do
    out[id] = ctx.lsp_servers[lang] and true or ctx.tombstone
  end
  return { enabledPlugins = out }
end)`
	tables := map[string]map[string]any{"lsp_servers": {"python": map[string]any{}}}
	got, err := runDerive(t, "claude", "settings", script, tables)
	if err != nil {
		t.Fatal(err)
	}
	plugins, _ := got["enabledPlugins"].(map[string]any)
	if plugins["pyright"] != true {
		t.Errorf("python LSP present → pyright enabled, got %#v", plugins["pyright"])
	}
	v, present := plugins["gopls"]
	if !present || v != nil {
		t.Errorf("go LSP absent → gopls must be a nil tombstone (present, nil), got present=%v v=%#v", present, v)
	}
}

// whenAny pattern (ENABLE_LSP_TOOL): set when the table has ANY entry.
func TestDerive_WhenAny(t *testing.T) {
	script := `
yolo.derive("claude", "settings", function(ctx)
  return { env = { ENABLE_LSP_TOOL = next(ctx.lsp_servers) and "1" or ctx.tombstone } }
end)`
	withLSP, err := runDerive(t, "claude", "settings", script,
		map[string]map[string]any{"lsp_servers": {"go": map[string]any{}}})
	if err != nil {
		t.Fatal(err)
	}
	if env, _ := withLSP["env"].(map[string]any); env["ENABLE_LSP_TOOL"] != "1" {
		t.Errorf("with an LSP, ENABLE_LSP_TOOL=1, got %#v", withLSP["env"])
	}
	none, err := runDerive(t, "claude", "settings", script, nil)
	if err != nil {
		t.Fatal(err)
	}
	env, _ := none["env"].(map[string]any)
	if v, present := env["ENABLE_LSP_TOOL"]; !present || v != nil {
		t.Errorf("no LSP → ENABLE_LSP_TOOL tombstoned (present, nil), got present=%v v=%#v", present, v)
	}
}

// opencode's projection is the hardest: rename env→environment, fold command+args
// into one array, inject type+enabled. It must stay obvious Lua and produce the
// exact shape the Go projection did.
func TestDerive_OpencodeProjection(t *testing.T) {
	script := `
yolo.derive("opencode", "config", function(ctx)
  local out = {}
  for name, s in pairs(ctx.mcp_servers) do
    local cmd = { s.command }
    for _, a in ipairs(s.args or {}) do cmd[#cmd+1] = a end
    out[name] = { type = "local", enabled = true, command = cmd, environment = s.env }
  end
  return { mcp = out }
end)`
	tables := map[string]map[string]any{
		"mcp_servers": {"fs": map[string]any{
			"command": "mcp-fs", "args": []any{"/work"}, "env": map[string]any{"ROOT": "/work"},
		}},
	}
	got, err := runDerive(t, "opencode", "config", script, tables)
	if err != nil {
		t.Fatal(err)
	}
	mcp, _ := got["mcp"].(map[string]any)
	fs, _ := mcp["fs"].(map[string]any)
	if fs["type"] != "local" || fs["enabled"] != true {
		t.Errorf("injected keys wrong: %#v", fs)
	}
	if !reflect.DeepEqual(fs["command"], []any{"mcp-fs", "/work"}) {
		t.Errorf("command should fold command+args: %#v", fs["command"])
	}
	if !reflect.DeepEqual(fs["environment"], map[string]any{"ROOT": "/work"}) {
		t.Errorf("env should rename to environment: %#v", fs["environment"])
	}
}

// A script that registers no derive for this surface is the identity (no computed
// layer) — same as a surface with no computed[] declarations.
func TestDerive_NoRegistrationIsNil(t *testing.T) {
	got, err := runDerive(t, "claude", "config", `yolo.derive("other", "x", function() return {} end)`, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got != nil {
		t.Errorf("no derive for this surface → nil computed layer, got %#v", got)
	}
}

// A derive that returns a non-table fails loud (fail-closed).
func TestDerive_NonTableReturnFails(t *testing.T) {
	_, err := runDerive(t, "a", "b", `yolo.derive("a", "b", function() return "nope" end)`, nil)
	if err == nil {
		t.Fatal("a derive returning a non-table must be a loud error")
	}
}

// The live tables are exposed per surface identity: the SAME agent's two surfaces
// get their own derive fns (claude config vs settings).
func TestDerive_PerSurfaceRegistration(t *testing.T) {
	script := `
yolo.derive("claude", "config", function(ctx) return { which = "config" } end)
yolo.derive("claude", "settings", function(ctx) return { which = "settings" } end)`
	cfg, _ := runDerive(t, "claude", "config", script, nil)
	set, _ := runDerive(t, "claude", "settings", script, nil)
	if cfg["which"] != "config" || set["which"] != "settings" {
		t.Errorf("per-surface derives crossed: config=%#v settings=%#v", cfg, set)
	}
}

// Forbidden globals are absent in a derive too (same sandbox as transform).
func TestDerive_Sandboxed(t *testing.T) {
	_, err := runDerive(t, "a", "b", `yolo.derive("a","b",function() return { x = os.time() } end)`, nil)
	if err == nil {
		t.Fatal("os must be absent in a derive sandbox")
	}
}

// runEnvDerive is runDerive for the ENV producer: DeriveCtx.Env selects the
// yolo.env(agent, fn) registration instead of a (agent, surface) derive.
func runEnvDerive(t *testing.T, agent, script string, tables map[string]map[string]any) (map[string]any, error) {
	t.Helper()
	return GopherLuaVM{}.Derive(script, &DeriveCtx{
		Agent:            agent,
		Env:              true,
		SelectedProvider: "zai",
		ProfileName:      "zai",
		Tables:           tables,
	})
}

// The env registration is a THIRD registration, invoked through DeriveCtx.Env, and it
// sees the resolved selection the runner hands it (ctx.selected_provider,
// ctx.profile_name) beside the live tables every derive sees.
func TestDeriveEnv_ProducerRunsAndSeesTheSelection(t *testing.T) {
	script := `
yolo.env("claude", function(ctx)
  local out = {}
  local p = ctx.providers[ctx.selected_provider]
  if p then out.ENDPOINT = p.endpoints.anthropic.base_url end
  out.PROFILE = ctx.profile_name
  return out
end)`
	tables := map[string]map[string]any{
		"providers": {"zai": map[string]any{
			"endpoints": map[string]any{
				"anthropic": map[string]any{"base_url": "https://api.z.ai/api/anthropic"},
			},
		}},
	}
	got, err := runEnvDerive(t, "claude", script, tables)
	if err != nil {
		t.Fatal(err)
	}
	if got["ENDPOINT"] != "https://api.z.ai/api/anthropic" {
		t.Errorf("env producer should read the selected provider's endpoint, got %#v", got)
	}
	if got["PROFILE"] != "zai" {
		t.Errorf("env producer should see ctx.profile_name, got %#v", got)
	}
}

// THE COLLISION THE SEPARATE REGISTRATION EXISTS TO MAKE UNREPRESENTABLE: a pack may
// declare a real surface named "env" (yolo.derive(agent, "env", fn)), and that
// registration must satisfy the SURFACE path only — never the environment composition.
// If env were keyed as a surface, this script would hand the launch's provider
// environment to whatever a surface named "env" produced.
func TestDeriveEnv_ASurfaceNamedEnvIsNotTheEnvProducer(t *testing.T) {
	script := `yolo.derive("claude", "env", function(ctx) return { WRONG = "surface" } end)`
	got, err := runEnvDerive(t, "claude", script, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got != nil {
		t.Errorf("a yolo.derive(agent, \"env\", …) registration must NOT answer the env "+
			"composition — got %#v from a surface producer", got)
	}
	// And the converse: the surface registration still fires for the surface itself,
	// with the env registration nowhere in its way.
	both := `
yolo.derive("claude", "env", function(ctx) return { WHO = "surface" } end)
yolo.env("claude", function(ctx) return { WHO = "env" } end)`
	surface, err := runDerive(t, "claude", "env", both, nil)
	if err != nil {
		t.Fatal(err)
	}
	if surface["WHO"] != "surface" {
		t.Errorf("the surface named env keeps its own derive, got %#v", surface)
	}
}

// A script that registers no yolo.env for this agent is the identity: no environment
// to compose (the same contract a surface with no derive has).
func TestDeriveEnv_NoRegistrationIsNil(t *testing.T) {
	got, err := runEnvDerive(t, "claude", `yolo.env("other", function() return {} end)`, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got != nil {
		t.Errorf("no yolo.env for this agent → nil, got %#v", got)
	}
}

// A tombstoned env value is a REMOVAL: it decodes present-with-nil, which the runner
// turns into agentenv.Var{Unset: true} — the vocabulary a plain Lua nil cannot spell.
func TestDeriveEnv_TombstoneIsARemoval(t *testing.T) {
	script := `yolo.env("claude", function(ctx) return { AWS_PROFILE = ctx.tombstone, KEEP = "1" } end)`
	got, err := runEnvDerive(t, "claude", script, nil)
	if err != nil {
		t.Fatal(err)
	}
	if v, present := got["AWS_PROFILE"]; !present || v != nil {
		t.Errorf("tombstoned env var must be present-with-nil (a removal), got present=%v v=%#v",
			present, v)
	}
	if got["KEEP"] != "1" {
		t.Errorf("KEEP should survive beside the tombstone, got %#v", got)
	}
}

// A non-table return fails loud on the env path too (fail-closed).
func TestDeriveEnv_NonTableReturnFails(t *testing.T) {
	_, err := runEnvDerive(t, "claude", `yolo.env("claude", function() return "nope" end)`, nil)
	if err == nil {
		t.Fatal("an env producer returning a non-table must be a loud error")
	}
}

// TestDeriveRegistrationsAndDeriveAgreeOnWhatRegistered is the shared-setup contract, and
// it is what lets a reporting caller ask "does this surface have a computed layer?"
// without invoking anything.
//
// DeriveRegistrations lists the producers; Derive invokes one and reports (nil, nil) for a
// surface with none. The two run the same registration session, so a surface must appear in
// the listing exactly when Derive finds a producer for it. `yolo config ls`'s `computed`
// column is derived through the listing while the boot render goes through Derive
// (docs/reference/host-render-target.md#one-renderer-four-targets) — if these two could disagree, the column would
// be a second opinion about the render instead of a reading of it.
func TestDeriveRegistrationsAndDeriveAgreeOnWhatRegistered(t *testing.T) {
	script := `
yolo.derive("pi", "models", function(ctx) return { a = 1 } end)
yolo.derive("claude", "settings", function(ctx) return { b = 2 } end)
yolo.env("claude", function(ctx) return { c = "3" } end)`

	regs, err := GopherLuaVM{}.DeriveRegistrations(script)
	if err != nil {
		t.Fatalf("DeriveRegistrations: %v", err)
	}
	// Sorted, and the env producer is NOT a surface registration (it renders no file).
	want := []DeriveRegistration{{Agent: "claude", Surface: "settings"}, {Agent: "pi", Surface: "models"}}
	if !reflect.DeepEqual(regs, want) {
		t.Fatalf("DeriveRegistrations = %v, want %v", regs, want)
	}

	// The agreement, both directions.
	listed := map[DeriveRegistration]bool{}
	for _, r := range regs {
		listed[r] = true
	}
	for _, probe := range []DeriveRegistration{
		{Agent: "pi", Surface: "models"},
		{Agent: "claude", Surface: "settings"},
		{Agent: "claude", Surface: "config"}, // registered by neither
		{Agent: "claude", Surface: "env"},    // the env producer is not this
	} {
		out, err := GopherLuaVM{}.Derive(script, &DeriveCtx{Agent: probe.Agent, Surface: probe.Surface})
		if err != nil {
			t.Fatalf("Derive(%v): %v", probe, err)
		}
		invoked := out != nil
		if invoked != listed[probe] {
			t.Errorf("%v: Derive invoked a producer = %v, but DeriveRegistrations listed it = %v",
				probe, invoked, listed[probe])
		}
	}
}

// EnvRegistrations lists exactly the agents Derive finds an env producer for: the protocol
// gate asks it whether an agent's environment reads the provider table at all
// (packload.refuseUnspeakableProvider), so a listing that disagreed with the runner would
// excuse or refuse the wrong launches.
func TestEnvRegistrationsAndDeriveAgreeOnWhatRegistered(t *testing.T) {
	script := `
yolo.derive("pi", "models", function(ctx) return { a = 1 } end)
yolo.env("claude", function(ctx) return { c = "3" } end)
yolo.env("amp", function(ctx) return {} end)`

	agents, err := GopherLuaVM{}.EnvRegistrations(script)
	if err != nil {
		t.Fatalf("EnvRegistrations: %v", err)
	}
	if want := []string{"amp", "claude"}; !reflect.DeepEqual(agents, want) {
		t.Fatalf("EnvRegistrations = %v, want %v (sorted, surface producers excluded)", agents, want)
	}
	out, err := GopherLuaVM{}.Derive(script, &DeriveCtx{Agent: "pi", Env: true})
	if err != nil || out != nil {
		t.Errorf("pi registers a surface producer only, so its env composes nothing: %v, %v", out, err)
	}
	if none, err := (GopherLuaVM{}).EnvRegistrations("local x = 1"); err != nil || len(none) != 0 {
		t.Errorf("a script registering nothing lists nothing: %v, %v", none, err)
	}
}

// A script that registers nothing lists nothing — the identity, not an error. The reporting
// caller reads this as "no surface of this pack has a computed layer", which is what a pack
// shipping no derive.lua means (packload.DerivedSurfaces).
func TestDeriveRegistrationsEmptyScript(t *testing.T) {
	regs, err := GopherLuaVM{}.DeriveRegistrations("local x = 1")
	if err != nil {
		t.Fatalf("DeriveRegistrations: %v", err)
	}
	if len(regs) != 0 {
		t.Errorf("DeriveRegistrations = %v, want none", regs)
	}
}

// DeriveRegistrations TOLERATES an unknown `yolo.<name>`, and the reason is the one
// DeriveCtx.UnknownAPI records: the whole script runs to register, so one unknown call at
// the top level would otherwise take down every surface it serves — and a LISTING that
// failed would report "no computed layer" for all of them, which is the silent-skip shape
// host-render-target.md §6.2 exists to prevent.
func TestDeriveRegistrationsToleratesAnUnknownAPI(t *testing.T) {
	script := `
yolo.derive("pi", "models", function(ctx) return { a = 1 } end)
yolo.some_future_api("pi", function(ctx) return {} end)`

	regs, err := GopherLuaVM{}.DeriveRegistrations(script)
	if err != nil {
		t.Fatalf("DeriveRegistrations refused a script using an API this build lacks: %v", err)
	}
	if len(regs) != 1 || regs[0] != (DeriveRegistration{Agent: "pi", Surface: "models"}) {
		t.Errorf("DeriveRegistrations = %v, want just pi/models", regs)
	}
}

// `provides` is YOLO'S OWN vocabulary — the capability claim eligibleMCPServers answers —
// and it must not reach an agent's config file. Four shipped packs (agy, claude, copilot,
// pi) copy an MCP entry VERBATIM, so nothing downstream of this boundary can drop it for
// them; codex and opencode rebuild the entry field by field and never carried it.
//
// The shape below is the leaking one: a passthrough derive, and a source that declares
// NOTHING, which is the overwhelming case and the one eligibleMCPServers returns its input
// unchanged for. So the strip cannot live behind that early return.
func TestDerive_ProvidesNeverReachesADerive(t *testing.T) {
	script := `
yolo.derive("claude", "config", function(ctx)
  local servers = {}
  for name, cfg in pairs(ctx.mcp_servers or {}) do servers[name] = cfg end
  return { mcpServers = servers }
end)`
	tables := map[string]map[string]any{
		"mcp_servers": {"tavily": map[string]any{
			"command": "npx", "args": []any{"-y", "tavily-mcp"}, "provides": "web_search",
		}},
	}
	got, err := runDerive(t, "claude", "config", script, tables)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"mcpServers": map[string]any{
		"tavily": map[string]any{"command": "npx", "args": []any{"-y", "tavily-mcp"}},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("provides must not survive the ctx boundary:\n got: %#v\nwant: %#v", got, want)
	}
}

// The strip removes a KEY from the survivors; it must not change WHICH servers are
// delivered. That decision is eligibleMCPServers' alone, and all three of its answers are
// measured here against one source that declares `web_search`: the exact-name match is
// still DROPPED, a server claiming a capability the source lacks passes (minus the key),
// and a server making no claim passes untouched.
func TestDerive_StrippingProvidesKeepsCapabilitySuppression(t *testing.T) {
	script := `
yolo.derive("agy", "mcp", function(ctx)
  local servers = {}
  for name, cfg in pairs(ctx.mcp_servers or {}) do servers[name] = cfg end
  return { mcpServers = servers }
end)`
	ctx := &DeriveCtx{
		Agent:              "agy",
		Surface:            "mcp",
		NativeCapabilities: []string{"web_search"},
		Tables: map[string]map[string]any{
			"mcp_servers": {
				"tavily":      map[string]any{"command": "npx", "provides": "web_search"},
				"sourcegraph": map[string]any{"command": "sg-mcp", "provides": "code_search"},
				"fs":          map[string]any{"command": "mcp-fs"},
			},
		},
	}
	out, err := GopherLuaVM{}.Derive(script, ctx)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := out["mcpServers"].(map[string]any)
	want := map[string]any{
		"sourcegraph": map[string]any{"command": "sg-mcp"},
		"fs":          map[string]any{"command": "mcp-fs"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("suppression must survive the strip (tavily dropped, the other two kept "+
			"without the key):\n got: %#v\nwant: %#v", got, want)
	}
}

// WithheldMCPServers names exactly the servers the ctx boundary took out of ctx.mcp_servers,
// each with the capability that took it, for a source that is a selected provider as for an
// agent's built-in login: what it reports and what the derive was handed partition the
// configured table. The drop notice reads it to tell a declared, withheld server from an entry
// no config declares, so a server it names that the derive did see, or one it misses, is a
// notice that lies.
func TestWithheldMCPServersIsWhatTheDeriveWasNotHanded(t *testing.T) {
	script := `
yolo.derive("claude", "config", function(ctx)
  local servers = {}
  for name, cfg in pairs(ctx.mcp_servers or {}) do servers[name] = cfg end
  return { mcpServers = servers }
end)`
	servers := map[string]any{
		"tavily":      map[string]any{"command": "npx", "provides": "web_search"},
		"sourcegraph": map[string]any{"command": "sg-mcp", "provides": "code_search"},
		"fs":          map[string]any{"command": "mcp-fs"},
	}
	for _, tc := range []struct {
		name string
		ctx  *DeriveCtx
		want map[string]string
	}{
		{"built-in login", &DeriveCtx{NativeCapabilities: []string{"web_search"}},
			map[string]string{"tavily": "web_search"}},
		{"selected provider", &DeriveCtx{SelectedProvider: "p", NativeCapabilities: []string{"web_search"},
			Tables: map[string]map[string]any{"providers": {"p": map[string]any{
				"capabilities": []any{"code_search"}}}}},
			map[string]string{"sourcegraph": "code_search"}},
		{"a source that declares nothing", &DeriveCtx{}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.ctx.Agent, tc.ctx.Surface = "claude", "config"
			if tc.ctx.Tables == nil {
				tc.ctx.Tables = map[string]map[string]any{}
			}
			tc.ctx.Tables["mcp_servers"] = servers
			withheld := WithheldMCPServers(tc.ctx)
			if !reflect.DeepEqual(withheld, tc.want) {
				t.Errorf("WithheldMCPServers = %v, want %v", withheld, tc.want)
			}
			out, err := GopherLuaVM{}.Derive(script, tc.ctx)
			if err != nil {
				t.Fatal(err)
			}
			handed, _ := out["mcpServers"].(map[string]any)
			for name := range servers {
				_, saw := handed[name]
				_, held := withheld[name]
				if saw == held {
					t.Errorf("%s: handed to the derive = %v, reported withheld = %v; exactly one "+
						"must hold", name, saw, held)
				}
			}
		})
	}
}

// agy is the LOAD-BEARING pack for this change, not claude. Its derive exists only to
// supply a dynamic layer over `defaults.mcpServers = {}` (packs/agy/derive.lua says so),
// so any bug that hands it an empty table renders `{}` and silently removes every MCP
// server from agy's config. This runs the SHIPPED script — a fixture cannot notice that.
func TestDerive_AgyStillCarriesItsServersAfterTheStrip(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "..", "..", "packs", "agy", "derive.lua"))
	if err != nil {
		t.Fatal(err)
	}
	out, err := GopherLuaVM{}.Derive(string(src), &DeriveCtx{
		Agent:   "agy",
		Surface: "mcp",
		Tables: map[string]map[string]any{
			"mcp_servers": {
				"tavily": map[string]any{"command": "npx", "provides": "web_search"},
				"fs":     map[string]any{"command": "mcp-fs"},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	servers, ok := out["mcpServers"].(map[string]any)
	if !ok || len(servers) != 2 {
		t.Fatalf("agy's dynamic layer must still carry both servers — an empty table here "+
			"renders {} over defaults and deletes every MCP server: %#v", out["mcpServers"])
	}
	for name, v := range servers {
		cfg, _ := v.(map[string]any)
		if _, has := cfg["provides"]; has {
			t.Errorf("agy server %s still carries provides: %#v", name, cfg)
		}
	}
	if _, has := servers["tavily"]; !has {
		t.Error("the server that DECLARED a capability is the one that must survive when " +
			"the source declares none — it was dropped")
	}
}

func TestDerive_RemoteServersReachOnlyADeclaredTransport(t *testing.T) {
	script := `yolo.derive("codex", "config", function(ctx)
  local names = {}
  for name in pairs(ctx.mcp_servers or {}) do names[name] = true end
  return { seen = names }
end)`
	servers := map[string]any{
		"fs":     map[string]any{"command": "mcp-fs"},
		"linear": map[string]any{"url": "https://mcp.linear.app/mcp"},
		"legacy": map[string]any{"url": "https://sse.example.test/sse", "transport": "sse"},
	}
	for _, tc := range []struct {
		name       string
		transports []string
		seen       map[string]any
		withheld   map[string]string
	}{
		{"no remote form", nil, map[string]any{"fs": true}, map[string]string{"linear": "http", "legacy": "sse"}},
		{"http only", []string{"http"}, map[string]any{"fs": true, "linear": true}, map[string]string{"legacy": "sse"}},
		{"both", []string{"http", "sse"}, map[string]any{"fs": true, "linear": true, "legacy": true}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := &DeriveCtx{Agent: "codex", Surface: "config", RemoteMCPTransports: tc.transports,
				Tables: map[string]map[string]any{"mcp_servers": servers}}
			out, err := GopherLuaVM{}.Derive(script, ctx)
			if err != nil {
				t.Fatal(err)
			}
			if got := out["seen"]; !reflect.DeepEqual(got, tc.seen) {
				t.Errorf("derive saw %v, want %v", got, tc.seen)
			}
			if got := WithheldRemoteMCPServers(ctx); !reflect.DeepEqual(got, tc.withheld) {
				t.Errorf("WithheldRemoteMCPServers = %v, want %v", got, tc.withheld)
			}
		})
	}
}
