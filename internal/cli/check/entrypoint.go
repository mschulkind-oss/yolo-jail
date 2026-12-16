package check

import (
	"os"
	"path/filepath"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/tomlx"
)

// runEntrypointPreflight runs the Go entrypoint generators in a temp home with
// the same YOLO_* environment the real jail boot uses. Returns "" on success, or
// the error detail on failure.
func (o *Options) runEntrypointPreflight(r *reporter, _, workspace string, merged *jsonx.OrderedMap) string {
	tmp, err := paths.MkdirTemp("yolo-check-")
	if err != nil {
		return "could not create temp home: " + err.Error()
	}
	defer os.RemoveAll(tmp)

	normalizedBlocked := securitySection(merged)
	blockedJSON := jsonDump(config.NormalizeBlockedTools(normalizedBlocked))
	miseJSON := jsonDump(config.MergeMiseTools(merged))
	lspJSON := jsonDumpOrEmptyObj(mapOrNil(merged, "lsp_servers"))
	mcpJSON := jsonDumpOrEmptyObj(mapOrNil(merged, "mcp_servers"))

	workspaceResolved := workspace
	if r, e := filepath.Abs(workspace); e == nil {
		workspaceResolved = r
	}

	vars := map[string]string{
		"JAIL_HOME":         tmp,
		"HOME":              tmp,
		"NPM_CONFIG_PREFIX": filepath.Join(tmp, ".npm-global"),
		"GOPATH":            filepath.Join(tmp, "go"),
		"MISE_DATA_DIR":     "/mise",
		"YOLO_HOST_DIR":     workspaceResolved,
		"YOLO_BLOCK_CONFIG": blockedJSON,
		"YOLO_MISE_TOOLS":   miseJSON,
		"YOLO_LSP_SERVERS":  lspJSON,
		"YOLO_MCP_SERVERS":  mcpJSON,
		// The same `agent_updates` policy the run pipeline emits. Without it the preflight
		// renders launchers under a policy the boot does not have — every one of them with
		// its update branch enabled, on a machine that froze them.
		entrypoint.AgentUpdatesEnv: config.AgentUpdatesWire(),
		// Point prism writers' §5 sidecars (<workspace>/.yolo/prism/) at the temp
		// home, not the real workspace — the preflight is a dry run and must not
		// touch the live workspace. agy (born on the prism) is the first writer
		// here that emits sidecars.
		"YOLO_WORKSPACE": filepath.Join(tmp, "workspace"),
	}

	// env_sources overrides (resolved against the workspace). A missing or unreadable
	// file is a GRADED [WARN] row the summary counts (r.configWarn), not the ungraded
	// "Warning:" line this used to emit: an env_sources entry naming a file that is not
	// on this machine is the measured case in
	// docs/reference/stringly-typed-references-principle.md where five printed warnings sat
	// under a summary saying two. It stays a warning, never a failure — §8's non-goal:
	// a host file absent here is portability, not a typo.
	//
	// The public set only (docs/reference/providers.md#the-two-env-sets-public-and-private): a private value never enters the boot
	// environment, which every process inherits.
	choice, _ := o.checkSetup(merged)
	resolvedEnv := config.ResolveEnvForSetup(workspace, merged, choice.Setup, r.configWarn).PublicValues()
	for _, k := range resolvedEnv.Keys() {
		v, _ := resolvedEnv.Get(k)
		vars[k] = asString(v)
	}

	e := entrypoint.NewEnv(vars)

	// IN BOOT'S ORDER, AND COMPLETE — both halves matter, and this list was neither.
	// The preflight's whole claim is "what the real boot would generate", so a
	// generator missing here makes `yolo check` report on a jail that differs from the
	// one that boots. It omitted GeneratePackageManagerLaunchers for as long as that
	// step has existed and DeliverLaunchFlags from the day it landed (2026-09-13) —
	// silently, because a shorter list cannot fail. All three of the launcher-dir
	// generators are here now; TestThePreflightRunsEveryBootGenerator is what notices
	// the next one.
	generators := []func(*entrypoint.Env) error{
		entrypoint.GenerateShims,
		entrypoint.GenerateAgentLaunchers,
		entrypoint.GeneratePackageManagerLaunchers,
		entrypoint.DeliverLaunchFlags,
		entrypoint.GenerateBashrc,
		entrypoint.GenerateBootstrapScript,
		entrypoint.GenerateVenvPrecreateScript,
		entrypoint.ConfigureMisePrism,
		entrypoint.GenerateMCPWrappers,
		entrypoint.LinkContextDir,
	}
	for _, gen := range generators {
		if err := gen(e); err != nil {
			return err.Error()
		}
	}

	// Render EVERY embedded pack's surfaces, then parse each one back.
	//
	// Was two agent-keyed maps: which writer to call per agent, and which files to parse
	// per agent. Both are now derivable from the pack's own declarations — the surface
	// says where it writes and in which codec — so the preflight covers a pack it has
	// never heard of, which is the point of the whole transition. These write §5 sidecars
	// under YOLO_WORKSPACE, pointed at the temp home above so the dry run never touches
	// the live workspace.
	for _, name := range entrypoint.EmbeddedPackNames() {
		if err := entrypoint.ConfigurePackByName(e, name); err != nil {
			return err.Error()
		}
	}
	for _, sf := range entrypoint.EmbeddedPackSurfaces(e) {
		if sf.Unrendered {
			// yolo does not write it, so there is nothing to parse. Reading it would
			// report a missing file for a surface behaving exactly as declared.
			continue
		}
		data, err := os.ReadFile(sf.Path)
		if err != nil {
			return sf.Label + ": " + err.Error()
		}
		switch sf.Codec {
		case "toml":
			if err := parseToml(data); err != nil {
				return sf.Label + " config parse error: " + err.Error()
			}
		case "json":
			if _, err := jsonx.Decode(data); err != nil {
				return sf.Label + " config parse error: " + err.Error()
			}
		}
	}

	// The mise global config renders unconditionally (it is not agent-gated), so
	// validate its TOML separately from the per-agent outputs.
	miseCfg := filepath.Join(e.MiseConfigDir(), "config.toml")
	if data, err := os.ReadFile(miseCfg); err != nil {
		return "mise: " + err.Error()
	} else if err := parseToml(data); err != nil {
		return "mise config parse error: " + err.Error()
	} else if o.observeMisePreflight != nil {
		o.observeMisePreflight(append([]byte(nil), data...))
	}

	return ""
}

func securitySection(merged *jsonx.OrderedMap) *jsonx.OrderedMap {
	if v, _ := merged.Get("security"); v != nil {
		if m, ok := v.(*jsonx.OrderedMap); ok {
			return m
		}
	}
	return nil
}

func mapOrNil(m *jsonx.OrderedMap, key string) *jsonx.OrderedMap {
	if v, _ := m.Get(key); v != nil {
		if mm, ok := v.(*jsonx.OrderedMap); ok {
			return mm
		}
	}
	return nil
}

// jsonDump and its wrapper render the preflight's env wires, which are built from
// types jsonx encodes: an encode error is a bug, so they panic rather than return "".
func jsonDump(v any) string { return jsonx.MustDumpsCompact(v) }

func jsonDumpOrEmptyObj(m *jsonx.OrderedMap) string {
	if m == nil {
		return "{}"
	}
	return jsonx.MustDumpsCompact(m)
}

// parseToml is a minimal TOML validity check — the codex config.toml is simple
// enough that checking for decode errors via the tomlx package suffices.
func parseToml(data []byte) error {
	_, err := tomlx.Decode(data)
	return err
}
