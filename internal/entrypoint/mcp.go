package entrypoint

import (
	"sort"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

// (empty) merged with the dict in YOLO_LSP_SERVERS. Returns an OrderedMap so
// insertion order (defaults then overrides) is preserved for byte-parity.
func LoadLSPServers(e *Env) *jsonx.OrderedMap {
	servers := jsonx.NewOrderedMap() // DEFAULT_LSP_SERVERS == {}
	extraJSON := e.Getenv("YOLO_LSP_SERVERS")
	if extraJSON == "" {
		return servers
	}
	decoded, err := jsonx.Decode([]byte(extraJSON))
	if err != nil {
		return servers
	}
	extra, ok := decoded.(*jsonx.OrderedMap)
	if !ok {
		return servers
	}
	for _, k := range extra.Keys() {
		v, _ := extra.Get(k)
		// A server written "off" (or a legacy null) is a removal, not a server (RC-D52): no
		// renderer or derive is handed it.
		if _, isMap := v.(*jsonx.OrderedMap); !isMap {
			continue
		}
		servers.Set(k, v)
	}
	return servers
}

// ${VAR} INTERPOLATION WAS REMOVED (2026-08-03), deliberately and by ruling. Do not add it
// back as a convenience; the reason is structural, not stylistic.
//
// yolo used to expand ${VAR} in an MCP server's `env`, `headers`, and `url` against e.Vars
// (hydrated from env_sources at boot). Two independent reasons it was wrong:
//
//  1. THE VALUE HAD NO LAYER. Every other value in a rendered surface has a provenance
//     answer — defaults / host / config-overlay:<pack> / managed / computed / retired:<layer>
//     — and the whole host-render story depends on being able to ask "who set this key?".
//     An interpolated secret entered the file without passing through any layer, so
//     `config diff` could not attribute it and the orphan-key prune could not tell yolo's
//     output from the user's. It was a value sneaking in the side door.
//  2. IT SOURCED CONFIG CONTENT FROM PROCESS ENV AT RENDER TIME. env_sources is a
//     jail-PROVISIONING input (what the container's environment contains). Using it as a
//     rendering input made the bytes written to a config file depend on the ambient
//     environment of whoever ran the render — the one input the confinement model
//     deliberately does not treat as configuration.
//
// It was also unnecessary, which is what made the tradeoff one-sided. hydrateEnvFromUserEnvFile
// does os.Setenv for every env_sources var before any generator runs (boot.go), so those
// variables are already in the environment of every process the entrypoint spawns — verified:
// a non-interactive `sh -c` and a bare execve'd python both see them, `env -i` clears them
// (proving process-env inheritance rather than a sourced rc file), and boot-time daemons carry
// them in /proc/<pid>/environ. So the consuming agent can resolve ${VAR} itself. yolo resolving
// first bought nothing and wrote a plaintext secret into a config file it does not own.
//
// Consequence to expect: yolo writes the literal ${VAR} and the consumer resolves it or does
// not. If it does not, that is the consumer's decision to own, not a gap for yolo to paper
// over. If a real need for declared secret references appears, the honest form is a LAYER with
// provenance resolved at launch — not a string substitution during render.

// LoadMCPServers is YOLO_MCP_SERVERS — the composed table, the selected packs' `mcp`
// entries under the user's own (additions, overrides, null-removals) — then requires_env
// gating. Core names no server of its own: the `mcp_presets` key that did retired 2026-10-23
// (docs/reference/mcp-configuration.md, the retired mcp_presets key).
// Returns an OrderedMap whose key order follows insertion order.
//
// NO ${VAR} INTERPOLATION HAPPENS HERE. This line used to claim it did; the
// interpolation was REMOVED on 2026-08-03 by ruling, and the file header (see
// the block at the top of this file) says why and why not to add it back.
// yolo writes the literal ${VAR} and the consuming agent resolves it.
func (e *Env) LoadMCPServers() *jsonx.OrderedMap {
	servers, skipped := e.mcpServersWith(e.Lookup)
	platforms := activePlatforms(e)
	for _, s := range skipped {
		e.reportMCPSkip(s, platforms)
	}
	return servers
}

// mcpSkip is one server the requires_env gate removed, and the variables it lacked.
type mcpSkip struct {
	name     string
	missing  []string
	platform string
}

func (e *Env) reportMCPSkip(s mcpSkip, platforms map[string]bool) {
	if s.platform != "" && !platforms[s.platform] {
		e.note(s.notice())
		return
	}
	e.warn(s.notice())
}

func (s mcpSkip) notice() string {
	return "Warning: yolo left out the MCP server '" + s.name + "', because " +
		strings.Join(s.missing, ", ") + " is not set. Put the variable in a dotenv file, " +
		"add it with `yolo config add env.files <file> --user`, and launch again " +
		"(or disable it with `yolo config set mcp_servers." + s.name + " off --user`)."
}

// mcpServersWith is LoadMCPServers with the requires_env gate asking lookup rather than the
// boot's environment, returning what it removed instead of warning. The per-agent tables
// (mcpTablesFor) ask a lookup that also sees one agent's own env file.
func (e *Env) mcpServersWith(lookup func(string) (string, bool)) (*jsonx.OrderedMap, []mcpSkip) {
	servers := jsonx.NewOrderedMap()

	// The composed servers (additions; a null is a removal with nothing left to remove).
	if extraJSON := e.Getenv("YOLO_MCP_SERVERS"); extraJSON != "" {
		if decoded, err := jsonx.Decode([]byte(extraJSON)); err == nil {
			if extra, ok := decoded.(*jsonx.OrderedMap); ok {
				for _, name := range extra.Keys() {
					cfg, _ := extra.Get(name)
					if cfg == nil {
						servers.Delete(name)
					} else if _, isMap := cfg.(*jsonx.OrderedMap); isMap {
						servers.Set(name, cfg)
					}
				}
			}
		}
	}

	// Conditional loading: requires_env gate. Iterate a snapshot of the keys,
	// mutating servers as we go.
	var skipped []mcpSkip
	for _, name := range append([]string(nil), servers.Keys()...) {
		v, _ := servers.Get(name)
		cfg, ok := v.(*jsonx.OrderedMap)
		if !ok {
			continue
		}
		reqVal, has := cfg.Get("requires_env")
		if !has {
			continue
		}
		required, ok := reqVal.([]any)
		if !ok {
			continue
		}
		var missing []string
		for _, rv := range required {
			if s, isStr := rv.(string); isStr {
				if val, present := lookup(s); !present || val == "" {
					missing = append(missing, s)
				}
			}
		}
		if len(missing) > 0 {
			var platform string
			if p, hasPlat := cfg.Get("platform"); hasPlat {
				if ps, ok := p.(string); ok {
					platform = ps
				}
			}
			skipped = append(skipped, mcpSkip{name: name, missing: missing, platform: platform})
			servers.Delete(name)
		} else {
			// Strip requires_env, preserving other keys' order.
			stripped := jsonx.NewOrderedMap()
			for _, k := range cfg.Keys() {
				if k == "requires_env" {
					continue
				}
				kv, _ := cfg.Get(k)
				stripped.Set(k, kv)
			}
			servers.Set(name, stripped)
		}
	}

	return servers, skipped
}

// mcpTables is the MCP server table each surface renders: the jail-wide one, and, for each
// agent the credential gate wrote an env file for, that agent's own.
type mcpTables struct {
	shared   *jsonx.OrderedMap
	perAgent map[string]*jsonx.OrderedMap
}

// loadMCPTables evaluates requires_env PER AGENT (providers.md, OQ-CN6).
//
// WHY PER AGENT. A server's `requires_env` names the variables its entry needs, and yolo
// writes the entry's ${VAR} references literally for the consuming agent to resolve from ITS
// environment (no interpolation, above). Since the credential gate, a provider-claimed
// variable (ZAI_API_KEY, the AWS pair) reaches only the agent that selected that provider, in
// ~/.config/yolo-agent-env/<agent>.sh, and never the boot's environment — so a jail-wide gate
// skipped such a server on every launch, even for the agent that holds the key. The gate now
// asks, for each agent with a file, the boot's environment plus that file: the server is
// written into that agent's config and no other, which is exactly the set of agents whose
// process can resolve it.
//
// ONE NOTICE PER SERVER, jail-wide: skipped everywhere keeps the old line; configured for
// some agents only names them.
//
// "The boot's environment" is scopedMCPView's, not e's own, and on the container the two are
// the same. On macos-user the bootstrap also hydrated the session env file, which is the
// LAUNCHED agent's environment and so carries that agent's scoped values too; the view is the
// shared composition the container's boot environment holds, rebuilt from the per-agent files,
// so a scoped value reaches the agents whose file sets it and no other, and a shared one every
// agent.
func loadMCPTables(e *Env) mcpTables {
	view := scopedMCPView(e)
	shared, skipped := e.mcpServersWith(view.Lookup)
	t := mcpTables{shared: shared, perAgent: map[string]*jsonx.OrderedMap{}}
	e.recordMCPGated("", skipped)
	agents := agentsWithEnvFiles(e)
	for _, agent := range agents {
		own, ownSkipped := e.mcpServersWith(agentEnvLookup(view, agent))
		t.perAgent[agent] = own
		e.recordMCPGated(agent, ownSkipped)
	}
	e.recordMCPGatedReach(t, agents)
	platforms := activePlatforms(e)
	for _, s := range skipped {
		var got []string
		for _, agent := range agents {
			if _, ok := t.perAgent[agent].Get(s.name); ok {
				got = append(got, agent)
			}
		}
		if len(got) == 0 {
			e.reportMCPSkip(s, platforms)
			continue
		}
		e.warn("Note: only " + strings.Join(got, ", ") + " gets the MCP server '" + s.name +
			"', because only its provider sets " + strings.Join(s.missing, ", ") + ".")
	}
	return t
}

// activePlatforms returns the set of provider `platform` values used by any active agent
// profile (primary or active set) in YOLO_USE_PROFILES / YOLO_PROFILES / YOLO_PROVIDERS.
func activePlatforms(e *Env) map[string]bool {
	out := map[string]bool{}
	useProfiles := e.LoadUseProfiles()
	if useProfiles.Len() == 0 {
		return out
	}
	resolved := e.LoadProfiles()
	providers := e.LoadProviders()
	addProfile := func(profile string) {
		if profile == "" {
			return
		}
		provider := packload.ProviderFor(resolved, profile)
		if provider == "" {
			return
		}
		raw, ok := providers.Get(provider)
		if !ok {
			return
		}
		row, ok := raw.(*jsonx.OrderedMap)
		if !ok {
			return
		}
		if plat, has := row.Get("platform"); has {
			if ps, ok := plat.(string); ok && ps != "" {
				out[ps] = true
			}
		}
	}
	for _, profile := range packload.ProfileTable(useProfiles) {
		addProfile(profile)
	}
	for _, set := range packload.ProfileSets(useProfiles) {
		for _, profile := range set {
			addProfile(profile)
		}
	}
	return out
}

// recordMCPGated records the servers the requires_env gate removed from agent's table ("" for
// the jail-wide one, which every agent without an env file of its own renders), for the boot's
// drop notice (noteDroppedManagedEntries). A table that lost nothing clears its record, so a
// stale one never speaks for this render.
func (e *Env) recordMCPGated(agent string, skipped []mcpSkip) {
	if e.mcpGated == nil {
		e.mcpGated = map[string]map[string][]string{}
	}
	if len(skipped) == 0 {
		delete(e.mcpGated, agent)
		return
	}
	gated := make(map[string][]string, len(skipped))
	for _, s := range skipped {
		gated[s.name] = s.missing
	}
	e.mcpGated[agent] = gated
}

// recordMCPGatedReach records, for each server the requires_env gate removed from any table,
// the agents whose own table kept it: those whose env file (the credential gate's, written for a
// selected profile) delivers what it needs. The drop notice reads it (noteGatedMCPEntries) so an
// agent that lost such a server is told the step that delivers it is a profile selection, not
// `env_sources`, where the value already is. Reset on every call, like recordMCPGated.
func (e *Env) recordMCPGatedReach(t mcpTables, agents []string) {
	e.mcpGatedReach = nil
	for _, gated := range e.mcpGated {
		for name := range gated {
			if _, done := e.mcpGatedReach[name]; done {
				continue
			}
			var got []string
			for _, agent := range agents {
				if _, ok := t.perAgent[agent].Get(name); ok {
					got = append(got, agent)
				}
			}
			if len(got) == 0 {
				continue
			}
			if e.mcpGatedReach == nil {
				e.mcpGatedReach = map[string][]string{}
			}
			e.mcpGatedReach[name] = got
		}
	}
}

// mcpGatedFor is what the requires_env gate removed from the table agent's surfaces render:
// agent's own when the credential gate wrote it an env file (tablesForAgent swaps that table
// in), the jail-wide one otherwise.
func (e *Env) mcpGatedFor(agent string) map[string][]string {
	if own, ok := e.mcpGated[agent]; ok {
		return own
	}
	for _, a := range agentsWithEnvFiles(e) {
		if a == agent {
			return nil // its own table lost nothing
		}
	}
	return e.mcpGated[""]
}

// scopedMCPView is the environment loadMCPTables asks, for the jail-wide table and under each
// agent's own file: e itself, except on the macos-user bootstrap, which hydrated a session env
// file (e.sessionEnvKeys). That file is the LAUNCHED agent's environment: the shared
// composition a container's boot environment holds, plus everything the credential gate scoped
// to that agent, which is also written to that agent's own env file (the launch writes every
// profiled agent's file before the bootstrap runs). The view is the shared composition alone,
// rebuilt from the files, so every table is the container's:
//
//   - A session key no agent's file names is the shared composition's, and stays.
//   - A session key some agent's file names stays only where the files show the shared
//     composition sets it, at the value it sets there (sharedValueInAgentFiles), and otherwise
//     leaves the view: the session's value may be the launched agent's own. Each agent's table
//     then asks its own file over the view, as its launcher will.
//
// Leaving a key out can only withhold a server, from the agents whose own file does not set
// the key, never grant one. It would withhold wrongly in one shape alone, where every value the
// files' `case` lines list for the key is also some other agent's own, which needs two or more
// profiles to set the key to the shared value itself, and the writer gives no agent a line for a
// name whose winner it shares with every process (sharedValueInAgentFiles says why). Both rules
// read the files the launch wrote, and that writer is best-effort: a profiled agent's file it
// failed to write leaves that agent's values looking shared. The view is a separate Env
// holding only what agentEnvLookup and Lookup read (the home and the variables), so nothing the
// gate does writes through it.
func scopedMCPView(e *Env) *Env {
	if len(e.sessionEnvKeys) == 0 {
		return e
	}
	files := map[string][]agentEnvLine{}
	for _, agent := range agentsWithEnvFiles(e) {
		files[agent] = readAgentEnvFile(e.Home, agent)
	}
	var vars map[string]string
	for k := range e.sessionEnvKeys {
		shared, named := sharedValueInAgentFiles(files, k)
		if !named {
			continue
		}
		if vars == nil {
			vars = make(map[string]string, len(e.Vars))
			for vk, vv := range e.Vars {
				vars[vk] = vv
			}
		}
		if shared != "" {
			vars[k] = shared
		} else {
			delete(vars, k)
		}
	}
	if vars == nil {
		return e
	}
	return &Env{Home: e.Home, Vars: vars}
}

// sharedValueInAgentFiles is the value the shared composition sets key to, as the per-agent
// env files show it, and whether any file names key at all ("" and true: named, and not shown
// to be shared).
//
// It reads the writer's `case` line (agentEnvLine). The writer gives a composed value that form
// when yolo set its name elsewhere this entry, and the line lists every value set there
// (internal/cli/run's inheritedValues): the shared composition's, and the value each OTHER
// agent's profile composes, which that agent's own file sets when it differs from the shared
// one. (Its third source, a running container's environment on an attach, is never one here:
// this view is the macos-user bootstrap's.) No agent's file sets key to the shared
// composition's value, because the writer gives a name whose winner an agent shares with every
// process no line in that agent's file (notch-convergence NC-D72). So a listed value that no
// other agent's file sets key to is the shared composition's. A def-form line says yolo set the
// name nowhere else, and a claimed env_sources value is never shared, so neither shows a shared
// value. Where every listed value is also another agent's own, the shared value cannot be told
// from theirs, and none is returned; the writer no longer produces such a pair, since it took
// two profiles setting the key to the shared value itself.
func sharedValueInAgentFiles(files map[string][]agentEnvLine, key string) (string, bool) {
	agents := make([]string, 0, len(files))
	for agent := range files {
		agents = append(agents, agent)
	}
	sort.Strings(agents)
	named := false
	setBy := map[string]map[string]bool{} // value → agents whose file sets key to it
	for _, agent := range agents {
		for _, l := range files[agent] {
			if l.key != key {
				continue
			}
			named = true
			if !l.unset {
				if setBy[l.value] == nil {
					setBy[l.value] = map[string]bool{}
				}
				setBy[l.value][agent] = true
			}
		}
	}
	for _, agent := range agents {
		for _, l := range files[agent] {
			if l.key != key || !l.cased {
				continue
			}
			for _, v := range l.guard {
				if v != "" && !setByAnother(setBy[v], agent) {
					return v, true
				}
			}
		}
	}
	return "", named
}

// setByAnother reports whether an agent other than agent is in by.
func setByAnother(by map[string]bool, agent string) bool {
	for other := range by {
		if other != agent {
			return true
		}
	}
	return false
}

// contains reports whether list holds s.
func contains(list []string, s string) bool {
	for _, item := range list {
		if item == s {
			return true
		}
	}
	return false
}

// MCPServersAt is the mcp_servers table a launch whose packs are staged at packRoot renders into
// home: packload.ComposeMCPServers over the staged tree's packs, in the launch's order, under
// user (the config's own `mcp_servers`). The macos-user plan builder asks it of the host-side
// staged tree it copies into the sandbox (macosuser's bootstrap env), reading that tree strictly
// as DeclaredNodeFloorsAt does, since this binary staged it. An empty packRoot is a launch that
// staged no packs: the user's table alone.
func MCPServersAt(packRoot string, user *jsonx.OrderedMap, home string) (*jsonx.OrderedMap, error) {
	if packRoot == "" {
		return packload.ComposeMCPServers(user, nil, home), nil
	}
	packs, err := loadPackRoot(&Env{}, packRoot)
	if err != nil {
		return nil, err
	}
	return packload.ComposeMCPServers(user, packs, home), nil
}
