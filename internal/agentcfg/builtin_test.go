package agentcfg

import (
	"reflect"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/agentcfg/manifest"
)

// TestBuiltinManifestValid asserts the yolo-shipped manifest passes the
// manifest validator (catches a malformed builtin at test time, not runtime).
func TestBuiltinManifestValid(t *testing.T) {
	m := packManifest(t)
	if m.Len() == 0 {
		t.Fatal("builtin manifest is empty")
	}
	s, ok := m.Lookup("pi", "settings")
	if !ok {
		t.Fatal("builtin manifest missing pi/settings")
	}
	if s.Codec != "json" {
		t.Errorf("pi/settings codec = %q, want json", s.Codec)
	}
	if s.ManagedMap()["defaultProjectTrust"] != "always" {
		t.Errorf("pi/settings should enforce defaultProjectTrust=always, got %v", s.ManagedMap()["defaultProjectTrust"])
	}
}

// TestBuiltinClaudeSettingsSurface asserts claude/settings is in the manifest
// with the json codec at the right path and the static force-managed keys the
// bespoke ConfigureClaude asserts (internal/entrypoint/claude.go): the YOLO
// permissions posture, skipDangerousModePermissionPrompt, and the disabled
// auto-updater preference.
func TestBuiltinClaudeSettingsSurface(t *testing.T) {
	m := packManifest(t)
	s, ok := m.Lookup("claude", "settings")
	if !ok {
		t.Fatal("builtin manifest missing claude/settings")
	}
	if s.Codec != "json" {
		t.Errorf("claude/settings codec = %q, want json", s.Codec)
	}
	if s.Path != "~/.claude/settings.json" {
		t.Errorf("claude/settings path = %q, want ~/.claude/settings.json", s.Path)
	}
	if s.ManagedMap()["skipDangerousModePermissionPrompt"] != true {
		t.Errorf("claude/settings should enforce skipDangerousModePermissionPrompt=true, got %v", s.ManagedMap()["skipDangerousModePermissionPrompt"])
	}
	perms, ok := s.ManagedMap()["permissions"].(map[string]any)
	if !ok {
		t.Fatalf("claude/settings managed permissions not an object: %T", s.ManagedMap()["permissions"])
	}
	if perms["defaultMode"] != "acceptEdits" {
		t.Errorf("permissions.defaultMode = %v, want acceptEdits", perms["defaultMode"])
	}
	if !reflect.DeepEqual(perms["allow"], []any{}) {
		t.Errorf("permissions.allow = %#v, want []", perms["allow"])
	}
	if !reflect.DeepEqual(perms["deny"], []any{}) {
		t.Errorf("permissions.deny = %#v, want []", perms["deny"])
	}
	if !reflect.DeepEqual(perms["additionalDirectories"], []any{"/"}) {
		t.Errorf("permissions.additionalDirectories = %#v, want [/]", perms["additionalDirectories"])
	}
	// AND NO `preferences` BLOCK, which is the assertion this used to make backwards.
	// The pack rendered preferences.autoUpdaterStatus="disabled" as a MANAGED key — so it
	// won its layer on every boot — and Claude Code never read it: the string
	// `"preferences"` appears zero times in the shipped binary (measured in 2.1.220,
	// 2.1.260 and 2.1.261), so a key nested under that wrapper is unreachable whatever it
	// is called. `autoUpdaterStatus` does have a live reader, but it is a migration over
	// ~/.claude.json's global-config object — a different file entirely.
	//
	// Deleted 2026-09-04 under program-delivery.md §3.5: an agent CLI is an AGENT
	// dependency and wants to be current, so the correct value of a working switch here
	// would be "enabled" rather than "disabled". Re-adding either spelling is the mutation
	// this line exists to catch.
	if prefs, present := s.ManagedMap()["preferences"]; present {
		t.Errorf("claude/settings manages a `preferences` block (%v) — nothing in Claude "+
			"Code reads that wrapper, so a managed key under it is a promise the render "+
			"cannot keep", prefs)
	}
}

// TestBuiltinClaudeConfigSurface asserts claude/config (.claude.json) is present
// with the json codec, the managed workspace-project MCP-enable key, and the
// user-overridable trust-dialog default.
func TestBuiltinClaudeConfigSurface(t *testing.T) {
	m := packManifest(t)
	s, ok := m.Lookup("claude", "config")
	if !ok {
		t.Fatal("builtin manifest missing claude/config")
	}
	if s.Codec != "json" {
		t.Errorf("claude/config codec = %q, want json", s.Codec)
	}
	if s.Path != "~/.claude.json" {
		t.Errorf("claude/config path = %q, want ~/.claude.json", s.Path)
	}
	mProj, ok := s.ManagedMap()["projects"].(map[string]any)
	if !ok {
		t.Fatalf("claude/config managed projects not an object: %T", s.ManagedMap()["projects"])
	}
	// A11: the manifest holds the ${workspace} placeholder, not a jail literal.
	ws, ok := mProj[WorkspacePlaceholder].(map[string]any)
	if !ok {
		t.Fatalf("claude/config managed projects[%s] not an object: %T",
			WorkspacePlaceholder, mProj[WorkspacePlaceholder])
	}
	if ws["enableAllProjectMcpServers"] != true {
		t.Errorf("managed projects[/workspace].enableAllProjectMcpServers = %v, want true", ws["enableAllProjectMcpServers"])
	}
	dProj, ok := s.DefaultsMap()["projects"].(map[string]any)
	if !ok {
		t.Fatalf("claude/config default projects not an object: %T", s.DefaultsMap()["projects"])
	}
	dws, ok := dProj[WorkspacePlaceholder].(map[string]any)
	if !ok {
		t.Fatalf("claude/config default projects[%s] not an object: %T",
			WorkspacePlaceholder, dProj[WorkspacePlaceholder])
	}
	if dws["hasTrustDialogAccepted"] != true {
		t.Errorf("default projects[%s].hasTrustDialogAccepted = %v, want true",
			WorkspacePlaceholder, dws["hasTrustDialogAccepted"])
	}
}

// TestBuiltinMuseCodeTrustSurface asserts muse-code/trust is in the manifest as a stateful
// surface at Muse's user-global store, with the workspace trust entry a USER-OVERRIDABLE
// DEFAULT under the ${workspace} placeholder — the direct analogue of claude/config's
// hasTrustDialogAccepted.
//
// The shape is load-bearing and each part is pinned here: Muse 1.4.7 refuses `{"trusted":true}`
// (`missing field 'decision'`), a string value, an unknown decision variant and a store without
// the top-level `schema_version`, so both keys must be present and `decision` must be the
// `trusted` variant. `defaults` and NOT `managed` is the honest match for "trust by default":
// a `managed` entry would overwrite a user who has explicitly UNtrusted the workspace, while a
// `defaults` fill never touches a key the file already holds.
//
// The mode is `stateful` rather than claude's `rmw` for a measured reason: an `rmw` surface
// writes a whole manifest number through jsonx as `1.0`, and Muse REJECTS a float version
// (`invalid type: floating point `1.0`, expected u32`); the stateful compose path normalizes it
// to `1`. The entrypoint render test (muse_code_test.go) pins the accepted bytes.
func TestBuiltinMuseCodeTrustSurface(t *testing.T) {
	m := packManifest(t)
	s, ok := m.Lookup("muse", "trust")
	if !ok {
		t.Fatal("builtin manifest missing muse/trust — Muse's trust dialog would park every launch")
	}
	if s.Codec != "json" {
		t.Errorf("muse/trust codec = %q, want json", s.Codec)
	}
	if s.Path != "~/.config/muse/trust.json" {
		t.Errorf("muse/trust path = %q, want ~/.config/muse/trust.json", s.Path)
	}
	if s.ResolvedMode() != manifest.ModeStateful {
		t.Errorf("muse/trust mode = %q, want stateful: an rmw surface renders the numeric "+
			"schema_version as `1.0`, which Muse rejects", s.ResolvedMode())
	}
	if s.DefaultsMap()["schema_version"] != float64(1) {
		t.Errorf("muse/trust defaults schema_version = %v, want 1 (Muse refuses to start without it)",
			s.DefaultsMap()["schema_version"])
	}
	proj, ok := s.DefaultsMap()["projects"].(map[string]any)
	if !ok {
		t.Fatalf("muse/trust defaults projects not an object: %T", s.DefaultsMap()["projects"])
	}
	entry, ok := proj[WorkspacePlaceholder].(map[string]any)
	if !ok {
		t.Fatalf("muse/trust defaults projects[%s] not an object: %T",
			WorkspacePlaceholder, proj[WorkspacePlaceholder])
	}
	if entry["decision"] != "trusted" {
		t.Errorf("muse/trust defaults projects[%s].decision = %v, want trusted",
			WorkspacePlaceholder, entry["decision"])
	}
	// A `managed` projects entry would defeat a user's explicit untrust.
	if _, present := s.ManagedMap()["projects"]; present {
		t.Error("muse/trust projects must be a DEFAULT, not managed: managed would overwrite a user's untrust")
	}
}

// TestBuiltinCopilotConfigSurface asserts copilot/config (config.json) is in the
// manifest with the json codec at the right path, and — the §7 subtlety — that
// yolo:true is a USER-OVERRIDABLE DEFAULT (the bespoke write-if-absent), not a
// force-managed key. ConfigureCopilot never overwrites an existing config.json,
// so a managed yolo:true would misrepresent the port.
func TestBuiltinCopilotConfigSurface(t *testing.T) {
	m := packManifest(t)
	s, ok := m.Lookup("copilot", "config")
	if !ok {
		t.Fatal("builtin manifest missing copilot/config")
	}
	if s.Codec != "json" {
		t.Errorf("copilot/config codec = %q, want json", s.Codec)
	}
	if s.Path != "~/.copilot/config.json" {
		t.Errorf("copilot/config path = %q, want ~/.copilot/config.json", s.Path)
	}
	if s.DefaultsMap()["yolo"] != true {
		t.Errorf("copilot/config should default yolo=true, got %v", s.DefaultsMap()["yolo"])
	}
	// yolo:true must NOT be force-managed (write-if-absent = default semantics).
	if _, present := s.ManagedMap()["yolo"]; present {
		t.Error("copilot/config yolo must be a DEFAULT, not managed (write-if-absent semantics)")
	}
}

// TestBuiltinOpencodeConfigSurface asserts opencode/config (opencode.json) is in
// the manifest with the json codec at the right path, and that the two static
// keys land in the correct layers per the bespoke ConfigureOpencode
// (internal/entrypoint/agent_configs.go): $schema is a USER-OVERRIDABLE DEFAULT
// (bespoke setDefault) while permission="allow" is FORCE-MANAGED (bespoke .Set).
// It also pins the documented MCP gap: the dynamic "mcp" block is a transform,
// NOT static data, so it must appear in neither the defaults nor managed layer.
func TestBuiltinOpencodeConfigSurface(t *testing.T) {
	m := packManifest(t)
	s, ok := m.Lookup("opencode", "config")
	if !ok {
		t.Fatal("builtin manifest missing opencode/config")
	}
	if s.Codec != "json" {
		t.Errorf("opencode/config codec = %q, want json", s.Codec)
	}
	if s.Path != "~/.config/opencode/opencode.json" {
		t.Errorf("opencode/config path = %q, want ~/.config/opencode/opencode.json", s.Path)
	}

	// $schema is a DEFAULT (user-overridable), not managed.
	if s.DefaultsMap()["$schema"] != "https://opencode.ai/config.json" {
		t.Errorf("opencode/config should default $schema, got %v", s.DefaultsMap()["$schema"])
	}
	if _, present := s.ManagedMap()["$schema"]; present {
		t.Error("opencode/config $schema must be a DEFAULT, not managed (setDefault semantics)")
	}

	// permission="allow" is FORCE-MANAGED, not a default.
	if s.ManagedMap()["permission"] != "allow" {
		t.Errorf("opencode/config should enforce permission=allow, got %v", s.ManagedMap()["permission"])
	}
	if _, present := s.DefaultsMap()["permission"]; present {
		t.Error("opencode/config permission must be MANAGED, not a default (.Set semantics)")
	}

	// Documented MCP gap: the dynamic mcp translation is a transform-shaped
	// concern, so "mcp" must not be baked into either static layer.
	if _, present := s.DefaultsMap()["mcp"]; present {
		t.Error("opencode/config must NOT bake mcp into defaults (it is a dynamic transform)")
	}
	if _, present := s.ManagedMap()["mcp"]; present {
		t.Error("opencode/config must NOT bake mcp into managed (it is a dynamic transform)")
	}
}

// TestBuiltinCodexConfigSurface asserts codex/config (config.toml) is in the
// manifest with the TOML codec at the right path, the workspace trust entry,
// and the two static force-managed posture scalars: approval_policy="never"
// and sandbox_mode="danger-full-access".
// ConfigureCodex has no setDefault keys, so Defaults must be empty; the dynamic
// mcp_servers block is a transform and must appear in neither static layer.
func TestBuiltinCodexConfigSurface(t *testing.T) {
	m := packManifest(t)
	s, ok := m.Lookup("codex", "config")
	if !ok {
		t.Fatal("builtin manifest missing codex/config")
	}
	if s.Codec != "toml" {
		t.Errorf("codex/config codec = %q, want toml", s.Codec)
	}
	if s.Path != "~/.codex/config.toml" {
		t.Errorf("codex/config path = %q, want ~/.codex/config.toml", s.Path)
	}

	// Both scalars are FORCE-MANAGED (.Set semantics).
	if s.ManagedMap()["approval_policy"] != "never" {
		t.Errorf("codex/config should enforce approval_policy=never, got %v", s.ManagedMap()["approval_policy"])
	}
	if s.ManagedMap()["sandbox_mode"] != "danger-full-access" {
		t.Errorf("codex/config should enforce sandbox_mode=danger-full-access, got %v", s.ManagedMap()["sandbox_mode"])
	}
	projects, _ := s.ManagedMap()["projects"].(map[string]any)
	project, _ := projects[WorkspacePlaceholder].(map[string]any)
	if project["trust_level"] != "trusted" {
		t.Errorf("codex/config should trust the render-time workspace, got %v", projects)
	}
	// No setDefault keys in ConfigureCodex — Defaults is empty.
	if len(s.DefaultsMap()) != 0 {
		t.Errorf("codex/config Defaults should be empty, got %#v", s.Defaults)
	}
	// The managed scalars must not leak into the defaults layer.
	if _, present := s.DefaultsMap()["approval_policy"]; present {
		t.Error("codex/config approval_policy must be MANAGED, not a default (.Set semantics)")
	}
	if _, present := s.DefaultsMap()["sandbox_mode"]; present {
		t.Error("codex/config sandbox_mode must be MANAGED, not a default (.Set semantics)")
	}
	// Documented MCP gap: the dynamic mcp_servers translation is a transform, so
	// it must not be baked into either static layer.
	if _, present := s.DefaultsMap()["mcp_servers"]; present {
		t.Error("codex/config must NOT bake mcp_servers into defaults (it is a dynamic transform)")
	}
	if _, present := s.ManagedMap()["mcp_servers"]; present {
		t.Error("codex/config must NOT bake mcp_servers into managed (it is a dynamic transform)")
	}
}

// TestBuiltinAgySettingsSurface asserts agy/settings (settings.json) is in the
// manifest with the json codec at agy's antigravity-cli path, and its two
// force-managed YOLO-posture keys. Personal choices such as telemetry are
// captured and may be explicitly promoted into the user's local pack. The
// dynamic mcp_config.json sibling must not leak into either static layer.
func TestBuiltinAgySettingsSurface(t *testing.T) {
	m := packManifest(t)
	s, ok := m.Lookup("agy", "settings")
	if !ok {
		t.Fatal("builtin manifest missing agy/settings")
	}
	if s.Codec != "json" {
		t.Errorf("agy/settings codec = %q, want json", s.Codec)
	}
	if s.Path != "~/.gemini/antigravity-cli/settings.json" {
		t.Errorf("agy/settings path = %q, want ~/.gemini/antigravity-cli/settings.json", s.Path)
	}
	// Permission mode and the jail's stable workspace path are FORCE-MANAGED.
	if s.ManagedMap()["permissionMode"] != "allow" {
		t.Errorf("agy/settings should enforce permissionMode=allow, got %v", s.ManagedMap()["permissionMode"])
	}
	if got, want := s.ManagedMap()["trustedWorkspaces"], []any{"/workspace"}; !reflect.DeepEqual(got, want) {
		t.Errorf("agy/settings trustedWorkspaces = %#v, want %#v", got, want)
	}
	// One default and only one: the footer's statusLine (docs/reference/agent-footer.md), at
	// the lowest layer so a statusLine of the user's own replaces it. The adapter itself is
	// pinned in internal/footer's adapter tests.
	if got := s.DefaultsMap(); len(got) != 1 || got["statusLine"] == nil {
		t.Errorf("agy/settings Defaults should hold only the footer's statusLine, got %#v", s.Defaults)
	}
	// The dynamic mcp_config.json is a separate pure-overwrite sibling, not a
	// manifest layer — it must not be baked into settings.
	if _, present := s.ManagedMap()["mcpServers"]; present {
		t.Error("agy/settings must NOT bake mcpServers into managed (it is a separate dynamic sibling)")
	}

	onboarding, ok := m.Lookup("agy", "onboarding")
	if !ok {
		t.Fatal("builtin manifest missing agy/onboarding")
	}
	if onboarding.Codec != "json" || onboarding.Path != "~/.gemini/antigravity-cli/cache/onboarding.json" {
		t.Errorf("agy/onboarding = codec %q path %q, want json ~/.gemini/antigravity-cli/cache/onboarding.json", onboarding.Codec, onboarding.Path)
	}
}

// TestBuiltinCopilotMCPLSPSurfaces pins copilot's two dynamic sibling surfaces
// (mcp-config.json / lsp-config.json). Both are json-codec, at the copilot paths,
// and carry ONLY an empty-wrapper Default (the full table is the boot-time
// computed layer). No Managed (yolo forces no individual server), and the wrapper
// key must be a DEFAULT (so it deep-merges UNDER the computed table, never
// suppressing a real server), never Managed.
func TestBuiltinCopilotMCPLSPSurfaces(t *testing.T) {
	m := packManifest(t)

	mcp, ok := m.Lookup("copilot", "mcp")
	if !ok {
		t.Fatal("builtin manifest missing copilot/mcp")
	}
	if mcp.Codec != "json" {
		t.Errorf("copilot/mcp codec = %q, want json", mcp.Codec)
	}
	if mcp.Path != "~/.copilot/mcp-config.json" {
		t.Errorf("copilot/mcp path = %q, want ~/.copilot/mcp-config.json", mcp.Path)
	}
	if _, ok := mcp.DefaultsMap()["mcpServers"].(map[string]any); !ok {
		t.Errorf("copilot/mcp should default an empty mcpServers wrapper, got %#v", mcp.DefaultsMap()["mcpServers"])
	}
	if len(mcp.ManagedMap()) != 0 {
		t.Errorf("copilot/mcp Managed should be empty (yolo forces no server), got %#v", mcp.Managed)
	}

	lsp, ok := m.Lookup("copilot", "lsp")
	if !ok {
		t.Fatal("builtin manifest missing copilot/lsp")
	}
	if lsp.Codec != "json" {
		t.Errorf("copilot/lsp codec = %q, want json", lsp.Codec)
	}
	if lsp.Path != "~/.copilot/lsp-config.json" {
		t.Errorf("copilot/lsp path = %q, want ~/.copilot/lsp-config.json", lsp.Path)
	}
	if _, ok := lsp.DefaultsMap()["lspServers"].(map[string]any); !ok {
		t.Errorf("copilot/lsp should default an empty lspServers wrapper, got %#v", lsp.DefaultsMap()["lspServers"])
	}
	if len(lsp.ManagedMap()) != 0 {
		t.Errorf("copilot/lsp Managed should be empty, got %#v", lsp.Managed)
	}
}

// TestBuiltinAgyMCPSurface pins agy's dynamic mcp_config.json sibling: json
// codec, agy's antigravity-cli path (distinct from copilot/mcp), and the same
// empty-wrapper Default / empty Managed shape.
func TestBuiltinAgyMCPSurface(t *testing.T) {
	m := packManifest(t)
	s, ok := m.Lookup("agy", "mcp")
	if !ok {
		t.Fatal("builtin manifest missing agy/mcp")
	}
	if s.Codec != "json" {
		t.Errorf("agy/mcp codec = %q, want json", s.Codec)
	}
	if s.Path != "~/.gemini/antigravity-cli/mcp_config.json" {
		t.Errorf("agy/mcp path = %q, want ~/.gemini/antigravity-cli/mcp_config.json", s.Path)
	}
	if _, ok := s.DefaultsMap()["mcpServers"].(map[string]any); !ok {
		t.Errorf("agy/mcp should default an empty mcpServers wrapper, got %#v", s.DefaultsMap()["mcpServers"])
	}
	if len(s.ManagedMap()) != 0 {
		t.Errorf("agy/mcp Managed should be empty, got %#v", s.Managed)
	}
}

// TestBuiltinMiseConfigSurface pins the mise global-config surface (§4.1): the
// TOML codec, the ~/.config/mise/config.toml path, and — crucially — that the
// static surface is EMPTY (no Defaults, no Managed). The [tools] table is
// entirely dynamic (the YOLO_MISE_TOOLS computed layer at boot), so baking any
// runtime into a static layer here would resurrect the very stale-shadow bug
// the port exists to kill.
func TestBuiltinMiseConfigSurface(t *testing.T) {
	m := packManifest(t)
	s, ok := m.Lookup("mise", "config")
	if !ok {
		t.Fatal("builtin manifest missing mise/config")
	}
	if s.Codec != "toml" {
		t.Errorf("mise/config codec = %q, want toml", s.Codec)
	}
	if s.Path != "~/.config/mise/config.toml" {
		t.Errorf("mise/config path = %q, want ~/.config/mise/config.toml", s.Path)
	}
	// The surface is override-only: NO default runtime and NO managed key. All
	// tool content is the dynamic YOLO_MISE_TOOLS computed layer.
	if len(s.DefaultsMap()) != 0 {
		t.Errorf("mise/config Defaults should be empty (mise is override-only), got %#v", s.Defaults)
	}
	if len(s.ManagedMap()) != 0 {
		t.Errorf("mise/config Managed should be empty (yolo asserts no mise key), got %#v", s.Managed)
	}
}

// A11: surface DATA must not hardcode the jail's workspace path. claude/config
// asserts keys under projects[<workspace>], and the workspace root is NOT always
// "/workspace" — Env.WorkspaceDir() honors YOLO_WORKSPACE, and macos-user has no
// /workspace at all. The manifest therefore carries the ${workspace} placeholder
// and the render substitutes it, which is also what lets these surfaces become
// pack data later (a pack cannot ship a jail-specific literal).
func TestClaudeConfigUsesWorkspacePlaceholder(t *testing.T) {
	s, ok := packManifest(t).Lookup("claude", "config")
	if !ok {
		t.Fatal("builtin manifest missing claude/config")
	}
	for _, layer := range []struct {
		name string
		m    map[string]any
	}{{"managed", s.ManagedMap()}, {"defaults", s.DefaultsMap()}} {
		proj, ok := layer.m["projects"].(map[string]any)
		if !ok {
			t.Fatalf("%s projects not an object: %T", layer.name, layer.m["projects"])
		}
		if _, bad := proj["/workspace"]; bad {
			t.Errorf("%s projects still hardcodes the literal /workspace", layer.name)
		}
		if _, ok := proj[WorkspacePlaceholder]; !ok {
			t.Errorf("%s projects missing the %s key: %v", layer.name, WorkspacePlaceholder, proj)
		}
	}
}

// The substitution must rewrite the placeholder key to the real workspace root,
// and must leave a surface that does not use it untouched.
func TestSubstituteWorkspaceRewritesKeys(t *testing.T) {
	s, _ := packManifest(t).Lookup("claude", "config")
	got := SubstituteWorkspace(s, "/home/me/proj")

	proj := got.ManagedMap()["projects"].(map[string]any)
	if _, ok := proj["/home/me/proj"]; !ok {
		t.Errorf("managed projects not substituted: %v", proj)
	}
	if _, bad := proj[WorkspacePlaceholder]; bad {
		t.Errorf("placeholder survived substitution: %v", proj)
	}
	// The original manifest surface must be unchanged (no aliasing).
	orig, _ := packManifest(t).Lookup("claude", "config")
	if _, ok := orig.ManagedMap()["projects"].(map[string]any)[WorkspacePlaceholder]; !ok {
		t.Error("SubstituteWorkspace mutated the shared manifest surface")
	}

	// A surface with no placeholder is returned as-is.
	pi, _ := packManifest(t).Lookup("pi", "settings")
	if !reflect.DeepEqual(SubstituteWorkspace(pi, "/x"), pi) {
		t.Error("a surface without the placeholder must be unchanged")
	}
}

// D3: a pack-declared surface must compose exactly like a builtin, and must be able to
// OVERRIDE one. This is the end of the seam — data in, composed file out — and it is
// what makes "agent support as pack data" mechanically possible rather than aspirational.
func TestManifestWithComposesPackDeclaredSurface(t *testing.T) {
	extra, problems := manifest.DecodeSurfaces([]byte(`[
	  {"agent":"acme","name":"settings","path":"~/.acme/settings.json","codec":"json",
	   "defaults":{"theme":"dark"},"managed":{"telemetry":false}}
	]`))
	if len(problems) != 0 {
		t.Fatalf("problems = %v", problems)
	}
	m, err := ManifestWith(extra...)
	if err != nil {
		t.Fatal(err)
	}
	s, ok := m.Lookup("acme", "settings")
	if !ok {
		t.Fatal("pack surface not in the merged manifest")
	}
	// It composes through the ordinary engine: managed wins over a host value, a
	// default yields to one.
	res, err := Compose(Inputs{Surface: s, HostBytes: []byte(`{"theme":"light","telemetry":true}`)})
	if err != nil {
		t.Fatal(err)
	}
	cfg := res.ConfigMap()
	if cfg["telemetry"] != false {
		t.Errorf("managed key did not win: %v", cfg["telemetry"])
	}
	if cfg["theme"] != "light" {
		t.Errorf("default should yield to the host value: %v", cfg["theme"])
	}
	// Core's own surface still resolves. It used to check claude/settings, which lived in
	// this Go file; that surface is now the claude PACK's, so the thing being guarded —
	// "merging does not drop what was already there" — is checked against what core
	// actually still ships.
	if _, ok := m.Lookup("mise", "config"); !ok {
		t.Error("merging a pack surface dropped a builtin")
	}
}

// A pack may REPLACE a builtin surface — that is the override path an official-pack
// world needs, and it must still be validated.
func TestManifestWithOverridesBuiltin(t *testing.T) {
	extra, _ := manifest.DecodeSurfaces([]byte(`[
	  {"agent":"codex","name":"config","path":"~/.codex/config.toml","codec":"toml",
	   "mode":"computed","managed":{"approval_policy":"overridden"}}
	]`))
	m, err := ManifestWith(extra...)
	if err != nil {
		t.Fatal(err)
	}
	s, _ := m.Lookup("codex", "config")
	mg, _ := s.ManagedMap()["approval_policy"].(string)
	if mg != "overridden" {
		t.Errorf("pack did not override the builtin: %v", s.ManagedMap())
	}
	if s.ResolvedMode() != manifest.ModeComputed {
		t.Errorf("override's mode not applied: %q", s.ResolvedMode())
	}
	// No duplicate: the override replaced rather than added.
	count := 0
	for _, x := range m.Surfaces() {
		if x.Agent == "codex" && x.Name == "config" {
			count++
		}
	}
	if count != 1 {
		t.Errorf("expected exactly one codex/config, got %d", count)
	}
}

// TestCoreComputedSurfacesAreCoreSurfaces is the guard CoreComputedSurfaces' doc comment
// promises: every identity it names must be a surface core actually declares.
//
// It is the one statement about a computed layer that is not derived — core's own dynamic
// layers are built in Go, so there is no declaration to read (see the doc comment) — and
// the failure mode of a stale name is the same one the hand-maintained CLI maps had: a
// `yolo config ls` column that claims a layer stack the render does not compose
// (docs/reference/host-render-target.md#one-renderer-four-targets). One entry, and it cannot go stale silently.
func TestCoreComputedSurfacesAreCoreSurfaces(t *testing.T) {
	m := BuiltinManifest()
	keys := CoreComputedSurfaces()
	if len(keys) == 0 {
		t.Fatal("CoreComputedSurfaces is empty — mise/config's [tools] table IS a " +
			"computed layer (entrypoint.ConfigureMisePrism), so an empty list means " +
			"`yolo config ls` has stopped reporting it")
	}
	for _, k := range keys {
		if _, ok := m.Lookup(k.Agent, k.Name); !ok {
			t.Errorf("CoreComputedSurfaces names %s, which is not a core surface — a core "+
				"surface that moved into a pack declares its computed layer through that "+
				"pack's derive.lua instead (packload.DerivedSurfaces)", k)
		}
	}
}
