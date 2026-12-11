package luahook

// Derive registrations and ctx: docs/reference/providers.md

// derive.go is the whole Lua slot: the PRODUCER a pack declares. A mutator
// (transform) half stood beside it in vm.go until
// the transform removal (docs/reference/pack-system.md#oq-lt1) deleted it; vm.go is now the VM and its
// sandbox and nothing else, so there is no other half to be distinct from.
//
// A `derive` runs PRE-merge: it receives the live config tables (mcp_servers,
// lsp_servers) and RETURNS a fresh object — the computed layer that feeds
// Inputs.Computed (packsurfaces.go). It is the one place a pack runs Lua:
// a sandboxed producer of a config value, never an effect
// (docs/reference/pack-system.md §7).
//
// The facilities the producer needs, all added here:
//
//   - the live tables, exposed read-only as ctx.mcp_servers / ctx.lsp_servers.
//     A derive is a pure function of these; it may not mutate them.
//   - a TOMBSTONE sentinel, ctx.tombstone. The computed layer uses Go nil as an
//     RFC-7386 "delete this key" marker (compose.go), and BuildComputed emitted
//     Go nil for a tombstone declaration, a false flag, and a dropped key. But
//     Lua tables CANNOT hold nil as a value — assigning nil deletes the key
//     (marshal.go). So `out.x = nil` in Lua would OMIT x, not tombstone it — a
//     silent behavior change from the DSL. ctx.tombstone is a unique sentinel
//     userdata that survives the round-trip and is decoded back to Go nil ONLY on
//     the derive path, reproducing the DSL's tombstone semantics exactly.
//   - the EMPTY-ARRAY sentinel, ctx.empty_array (see newDeriveSession).
//   - the IN-FULL sentinel, ctx.in_full(t), which wraps a table the derive
//     regenerates in full (CO13, docs/reference/config-ownership.md
//     #co13--how-a-derive-says-it-fills-a-computed-table-in-full--decided). It is the
//     one sentinel that carries a DECLARATION rather than a value: the table decodes to
//     the plain object it always was, and the key it sat under is reported beside the
//     layer (DeriveOutput.InFull) instead of inside it, so no reader of a computed layer
//     has anything new to strip.

import (
	"context"
	"fmt"
	"sort"
	"strings"

	lua "github.com/yuin/gopher-lua"

	"github.com/mschulkind-oss/yolo-jail/internal/mcpsignin"
	"github.com/mschulkind-oss/yolo-jail/internal/modelview"
	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
)

// DeriveCtx is what a derive function receives: only the inputs the producer is a
// pure function of. It deliberately carries no composed config and no stage
// handle — a derive reads its sources and returns a value, and that is all.
type DeriveCtx struct {
	// Agent / Surface identify which registered derive fn to invoke, matching the
	// (agent, name) surface identity — a derive registers with BOTH, because one
	// agent has several surfaces (claude: config + settings) with different
	// derivations.
	Agent   string
	Surface string
	// ContainerMCPFileStore is true only at a Linux container boot; host rendering
	// retains Codex's native credential store until the user-only host opt-in lands.
	ContainerMCPFileStore bool

	// Env selects the ENV producer instead of a surface derive: when true, Derive
	// invokes the yolo.env(agent, fn) registration — a THIRD registration with a key
	// space of its own, so a pack declaring a real surface named "env" can never
	// collide with the environment composition (the surface loop never sets this, and
	// never sees the env registration at all). The producer returns a flat table of
	// string values; ctx.tombstone in a value is a REMOVAL, decoded to Go nil here
	// exactly as on the surface path.
	Env bool

	// SelectedProvider is the provider the active profile resolved to at this agent's
	// CLI name — the key the env producer reads ctx.providers with. Exposed as
	// ctx.selected_provider; "" when no variant is active.
	SelectedProvider string

	// ProfileName is the variant active at this agent's CLI name, exposed as
	// ctx.profile_name.
	ProfileName string

	// Profile is the ACTIVE profile's resolved option map (the provider-declared defaults
	// with the profile's own values over them — docs/reference/providers.md),
	// exposed as ctx.profile. ALWAYS a table, empty when no profile is active, so a derive
	// can read ctx.profile.model without a nil guard and "no profile" is the same world to
	// it as "a profile with no options". What the options MEAN — which one is the
	// selection surface — is the derive's business (OQ-CS4); the empty map is what carries
	// OQ-CS2's ruling (§5.1) to it: no active profile means the derive writes nothing, so
	// the agent's own choice of model stays untouched.
	Profile map[string]string

	// Saved is the surface file's own top-level STRING values as the file holds them before
	// this render writes it, exposed as ctx.saved (always a table, empty when the file is
	// absent or undecodable, or the call renders no surface). It exists for a selection value
	// computed from the agent's previous choice: claude's saved `model` is written, on a
	// provider change, as the previous model's equivalent on the new provider
	// (docs/design/model-lists-and-pickers.md MM-D43). Strings only, and top level only,
	// because that is all a selection key is; nested tables (claude's `env`) never cross.
	Saved map[string]string

	// SavedTrigger is the selection trigger the surface's selection record holds from the last
	// render (agentcfg.SelectionTriggerKey), exposed as ctx.saved_trigger; "" when none is
	// recorded. A derive whose trigger has parts reads it to tell WHICH part changed: claude's
	// writes the new profile's model when only the profile's `model` moved, and the previous
	// model's equivalent when the provider or route did (model-lists-and-pickers.md MM-D44).
	SavedTrigger string

	// ActiveSet is the agent's whole ACTIVE SET (docs/reference/providers.md §4.3: the
	// ordered list of profiles one agent runs on for one launch, a term that doc coins), exposed
	// as ctx.active_set: one table per entry, in set order, with the entry's profile_name, the
	// provider it resolves to, that provider's platform and the entry's resolved option map
	// (profile). Its FIRST entry is the one SelectedProvider, ProfileName and Profile describe,
	// so a derive written before sets reads a set of one exactly as today, and only an agent
	// whose pack declares `provider_sets` is ever handed more than one entry. Nil is no
	// selection, exposed as an empty list.
	ActiveSet []SetEntry

	// ViaURL is the agent's per-agent route on the service its active profile's `via`
	// names (docs/design/wire-bridge-gateway.md OQ-WG7 (d)), exposed as ctx.via_url; ""
	// when the agent uses its own client. A derive that writes an OpenAI-protocol base URL
	// writes THIS instead of the provider's when it is set; the service forwards to the
	// provider's own endpoint. Per agent, never a composed-table fact: the provider table
	// is jail-wide and `via` is one agent's choice.
	ViaURL string

	// ViaAPIKeyEnvName is the NAME of the variable holding the credential ViaURL demands,
	// exposed as ctx.via_api_key_env_name; "" exactly when ViaURL is. It is the via
	// service's caller token (packload.ViaAPIKeyEnvNameFor, docs/reference/wire-bridge.md
	// WB-D18), never the provider's key: the service adds that upstream itself. A derive
	// that writes ViaURL writes this name as that row's credential reference, in whatever
	// spelling its agent expands (`${NAME}`, `{env:NAME}`, an env_key).
	ViaAPIKeyEnvName string

	// ModelsNotEnforced is the active profile's model-list enforcement switch turned OFF
	// (enforce_models: false; docs/design/model-lists-and-pickers.md MM-D5), exposed as
	// ctx.enforce_models, its negation. The zero value is the default, on, so a caller that
	// resolves no profile, or a build that predates the switch, hands a derive the default.
	// On, a derive renders the refusals its agent offers for a list a `models` contribution
	// narrowed (claude's allowlist, opencode's whitelist); off, the list only shapes menus.
	ModelsNotEnforced bool

	// Subagents is what the active profile DECLARES its child agents run on
	// (`profiles.<name>.subagents`, a profile FIELD the config layer lifts out, like `via`),
	// exposed as ctx.subagents. It is the answer to a question NO derive can infer: the
	// child model is otherwise the profile's own model, which cannot route a different
	// child per parent model, and a reduced-window child cannot be inferred from a
	// sibling — the user writes the child's model down.
	//
	// The zero value is no declaration, exposed as an always-present table
	// (`{ default = <string, "" when none>, roles = { <name> = <model> } }`) so a derive
	// reads it with `type()`/`next()` and no nil guard. On an entrypoint older than this
	// field ctx.subagents is simply absent, which the deriving pack reads the same as none.
	//
	// The values are UNRESOLVED: an alias or an exact id of the profile's provider, the
	// SAME vocabulary the profile's `model` option speaks. Which model an alias names is
	// the derive's business (OQ-CS4), so the derive resolves each value through its own
	// agent's ladder and refuses what that ladder cannot resolve, rather than yolo writing
	// a model the agent rejects.
	Subagents Subagents

	// AgentFiles says this notch writes the AGENT FILES the agent's pack declares (`agent_files`
	// on its program, a term coined in docs/design/model-lists-and-pickers.md MM-D33), exposed as
	// ctx.agent_files. Set on the env producer's call alone, and only where the composition
	// collects them (packload.WithAgentFiles): a jail, whose per-agent env writer puts each beside
	// the agent's env file. The zero value, false, is every other caller: the host notch, which
	// writes none, a surface derive, and `yolo check`. A derive that composes a file's content
	// composes it only when this is set, and otherwise the delivery that needs no file.
	AgentFiles bool

	// RemoteMCPTransports is the set of remote MCP transports this agent pack's derive
	// can render. An absent transport declaration means no remote form is supported.
	RemoteMCPTransports []string

	// MCPHeaderRoute is true where `yolo mcp-auth header` can answer for this agent: a jail whose
	// mcp-auth broker runs, or the host on Linux (docs/design/mcp-auth-sharing.md §9.6, the plan's
	// ID-23). It fills ctx.mcp_one_sign_in (mcpOneSignIn), read before `sign_in` is stripped from
	// ctx.mcp_servers; false leaves that table empty, and every server renders as it would
	// without the one sign-in.
	MCPHeaderRoute bool
	MCPHeaderForm  string
	MCPSource      bool
	MCPSignIn      *mcpsignin.Launch

	// Tables are the live config tables a derive may read, keyed by source name
	// (manifest.SourceMCPServers / SourceLSPServers). Exposed read-only as
	// ctx.<name>. Absent source => an empty table (a jail with no MCP configured
	// and one with an empty table are the same world — matches BuildComputed).
	//
	// ctx.mcp_servers is the one table this layer FILTERS before exposing: capability-
	// driven MCP delivery drops every server the active authentication source already
	// performs the job of (buildDeriveCtxTable). What arrives here is the configured
	// table; what a derive sees is the ELIGIBLE one.
	Tables map[string]map[string]any

	// NativeCapabilities is the capability set of the agent's BUILT-IN authentication
	// source — the first-party login its CLI uses when SelectedProvider is "" — resolved
	// by the caller through packload.NativeCapabilities (bin ownership).
	//
	// It is the only half of the source resolution that needs a field: when a provider IS
	// selected, its capabilities are already in Tables["providers"] under the same
	// `capabilities` key a user's config declares, so the resolver reads what it was
	// handed rather than asking for the same fact twice.
	NativeCapabilities []string

	// BuiltInProviders is what the agent's own pack declares about the providers its program
	// implements itself (packdecl.BuiltInProviders, read through packload.BuiltInProvidersFor
	// by bin ownership, as NativeCapabilities is), keyed by YOLO provider name and exposed as
	// ctx.built_in_providers: for each name the agent has a provider of its own for, a table
	// `{ id = <its own provider id>, api_key_env_name = <the key it reads, when declared>,
	// yolo_list = true <when it runs yolo's list, BuiltInProvider.YoloList> }`,
	// and `false` for a name the agent has built in for another plan with none of its own for
	// this one. A name absent from the table is not built in, and the derive writes its row.
	//
	// THE RULING IT CARRIES (docs/reference/providers.md#bi-oq-3, 2026-10-05): a
	// derive writes no model entry under a name present here, a via row included, and selects
	// the agent's own provider instead; under `false` it writes nothing for the provider, and
	// the launch's profile line says the agent cannot reach it. Nil is no declaration, and an
	// empty table to the derive, so an entrypoint older than the field hands every derive the
	// world before the ruling.
	BuiltInProviders map[string]BuiltInProvider

	// ReadsSharedModels is what the agent's own pack declares about the model file its program
	// reads (packdecl.Contribution.ReadsSharedModels, read through packload.ReadsSharedModels
	// by bin ownership, as BuiltInProviders is), exposed as ctx.reads_shared_models: true when
	// the program reads the shared form, `sharedModels` with rows saying `extends`
	// (docs/design/model-lists-and-pickers.md ML-D11). False, the zero value, asks for every
	// row in full.
	ReadsSharedModels bool

	// UnknownAPI, when non-nil, makes an unknown `yolo.<name>` member TOLERATED
	// instead of fatal, and is the callback that reports each one (once per name per
	// Derive call, whatever a script does with it). Nil — the zero value — is STRICT:
	// reading an unknown member raises a Lua error that names it.
	//
	// The field carries the switch and the reporting channel together on purpose: a
	// tolerated skip that nobody hears is the one outcome the skew rules forbid
	// (packdecl.DecodeTolerant), so there is no way to ask for tolerance without also
	// saying where the note goes.
	//
	// WHY THIS EXISTS. The set of `yolo.*` functions is a VERSION BOUNDARY exactly like
	// the manifest vocabulary is, and it went un-noticed as one until it broke a jail.
	// The in-jail entrypoint executes a derive.lua the HOST staged, and the two halves
	// deploy on different cadences (AGENTS.md, "Build & deploy"), so a host newer than
	// the baked image stages a script calling an API that build has never registered.
	// Adding yolo.env (f55f2109) did precisely that: every jail on a pre-f55f2109 image
	// died at boot with
	//
	//	surface claude/config: derive: lua transform error:
	//	    <string>:51: attempt to call a non-function object
	//
	// — line 51 being packs/claude/derive.lua's `yolo.env("claude", …)`. The failure is
	// worse than it looks in two ways. The whole script is executed to REGISTER its
	// producers, so one unknown call at the top level takes down every surface the
	// script serves, not just the one it belongs to (both claude/config and
	// claude/settings failed, at lines 4 and 26, over a call at line 51). And in the
	// jail the yolo.env registration is INERT anyway — the entrypoint never invokes the
	// env producer (packload/deriveenv.go: host-side only) — so the boot died over an
	// API surface it must EXPOSE but does not USE. Tolerating the read costs the jail
	// nothing it was going to render.
	//
	// STRICT STAYS THE ZERO VALUE so tolerance is something a caller ASKS for at a
	// boundary it can name, the way packdecl.Decode stays strict beside DecodeTolerant.
	// Of the three production readers, one takes it: the host-side env composition
	// (packload.AgentEnv) refuses an unknown member, and both paths that render a
	// SURFACE — the jail's boot loop and `yolo check`'s dry run, which share
	// deriveComputedLayer — tolerate and report it.
	UnknownAPI func(name string)

	// Warn receives the warn-don't-refuse notes a derive helper raises — today one kind,
	// yolo.model_for's missing conventional tier alias (MissingTierAliasNote). Nil drops
	// them, which is right for a reader that renders no warnings of its own because its boot
	// twin reports the same derive (the via-pointer scan, the host env composition, the
	// registration listings). The two paths that render a surface — the jail's boot loop and
	// `yolo check`'s dry run, sharing entrypoint.deriveComputedLayer — set it.
	Warn func(msg string)
}

// Subagents is one profile's `subagents` declaration (DeriveCtx.Subagents): what the
// profile states its child agents run on.
//
// Both halves are free strings in the profile's OWN model vocabulary (an alias or an exact
// id of the profile's provider), never resolved here — see DeriveCtx.Subagents.
type Subagents struct {
	// Default is the model a child agent that names none of its own starts on, as written;
	// "" when the profile states none, which leaves the derive's own child default in place
	// (children inherit the parent session's model).
	Default string
	// Roles maps a subagent ROLE (the name its agent's subagent facility spawns, such as
	// `worker` or `reviewer`) to the model that role runs on, as written. Nil when the
	// profile pins no role.
	Roles map[string]string
}

// BuiltInProvider is the agent's own provider for one yolo provider name (DeriveCtx.BuiltInProviders).
type BuiltInProvider struct {
	// ID is the agent's own provider id, "" when the provider is listed in
	// built_in_providers.unserved (Unserved is true).
	ID string
	// APIKeyEnvName is the variable that provider reads its key from, "" when the declaration
	// names none (the agent reads the name the yolo provider delivers).
	APIKeyEnvName string
	// YoloList is true when the agent runs the provider on its own client but on YOLO'S model
	// list, which its pack renders from yolo's declaration of the provider
	// (packdecl.BuiltInProviders.YoloLists): pi and opencode on openai-codex, whose one list
	// packs/codex-auth declares (docs/design/model-lists-and-pickers.md ML-D1). Core then keeps
	// the provider's tiers and its endpoint on the launch line, as for any catalogued provider.
	YoloList bool
	// Unserved is true when the yolo provider name is listed in built_in_providers.unserved
	// (PR-D2 / OQ-PR7): the agent has a built-in provider of that name for a different plan and
	// none for yolo's, so selecting it is a fatal launch refusal and derives write no row.
	Unserved bool
}

// SetEntry is one entry of DeriveCtx.ActiveSet: a profile of the agent's active set, the provider
// it resolves to, and its resolved option map (declared defaults under the profile's own values,
// the table ctx.profile carries for the primary).
type SetEntry struct {
	ProfileName string
	Provider    string
	Profile     map[string]string
	// ModelsNotEnforced is THIS entry's profile's model-list switch turned off
	// (enforce_models: false, MM-D5), exposed as the entry's `enforce_models`, its negation:
	// DeriveCtx.ModelsNotEnforced's field for an entry after the primary. Every entry is live
	// (docs/reference/providers.md AP-P1), so a derive rendering a refusal for a list
	// a `models` contribution narrowed (opencode's whitelist) renders it on that entry's
	// provider by that entry's own switch, never by the primary's. The zero value is the
	// default, on.
	ModelsNotEnforced bool
}

// DeriveVM is the boundary for running a derive producer, mirroring LuaVM. The
// production impl is GopherLuaVM (it satisfies both).
type DeriveVM interface {
	// Derive runs script, invokes the derive fn registered for (ctx.Agent,
	// ctx.Surface), and returns the object it produced — the computed layer.
	// Returns (nil, nil) when the script registers no derive for this surface
	// (the identity: no computed layer). Any Lua error is a non-nil Go error.
	Derive(script string, ctx *DeriveCtx) (map[string]any, error)
}

// DeriveOutput is one producer's whole answer: the computed layer, and the declarations
// the derive made ABOUT that layer through the in-full sentinel.
//
// A struct beside the layer rather than a marker inside it, and that is the point of the
// CO13 ruling that chose a sentinel over a reserved key: a marker inside the layer is a
// new obligation on every reader of it (TakeSelection's call site, the host's table probe,
// `yolo config render`), and a reader that forgets writes a literal key into a user's
// file. The sentinel is stripped here, by the decoder that already strips the other two.
type DeriveOutput struct {
	// Layer is the computed layer, exactly what Derive returns. nil when the script
	// registers no producer for this surface.
	Layer map[string]any

	// InFull are the TOP-LEVEL keys of Layer whose value the derive wrapped in
	// ctx.in_full — the tables it declares it REGENERATES IN FULL, so that an entry under
	// one that it did not produce this run is its own stale output rather than anyone
	// else's. Sorted; nil when the derive declared none.
	//
	// A key a derive produced WITHOUT the wrapper is the other kind, a table it only
	// ASSERTS LEAVES of (claude's `env`): yolo owns the keys it names and nothing else
	// under it. That is the reading the two consumers of this field take for a table not
	// declared in full — the stateful adoption (agentcfg's dropComputedTables, through
	// Inputs.ComputedInFull) and the host's table probe (entrypoint.hostTableKeys) —
	// because of the two ways to guess wrong it is the one that costs correctness rather
	// than data: guessing "in full" wrongly deletes the agent's own entries, while guessing
	// "leaves" wrongly keeps an entry yolo itself wrote on an earlier run.
	//
	// ⚠ NOT every reader of the computed layer consults it. The jail's rmw arm
	// (entrypoint.regenerateManagedTables) still regenerates EVERY object-valued computed
	// key wholesale, declared or not — a residual awaiting a ruling, unobservable for the
	// shipped packs (docs/reference/config-ownership.md, "Built 2026-09-25 —
	// what shipped").
	InFull []string
}

// tombstoneName / emptyArrayName are the globals under which the two VALUE
// sentinels are exposed (as ctx.tombstone / ctx.empty_array), recognized by
// identity when marshalling the derive's return back to Go.
//
// The third sentinel, ctx.in_full, has no global: it is a FUNCTION returning a fresh
// userdata per call (inFullTable), recognized by the Go type it carries rather than by
// one identity, since each wrapped table is a different value.
const (
	tombstoneName  = "yolo_tombstone_sentinel"
	emptyArrayName = "yolo_empty_array_sentinel"
)

// inFullName is the ctx field the in-full sentinel is exposed under — named because the
// error messages spell it and a typo there would send a pack author looking for a
// function that does not exist.
const inFullName = "in_full"

// inFullTable is what ctx.in_full(t) returns: a userdata wrapping the table the derive
// declared it regenerates in full. Unexported, and only buildDeriveCtxTable constructs
// one, so a userdata carrying this type can only have come from the sentinel.
type inFullTable struct{ table *lua.LTable }

// deriveSession is ONE registration run of a derive script: the sandboxed VM, the ctx
// table it exposes, and the producer tables the script's `yolo.derive` / `yolo.env` calls
// filled — stopping short of invoking anything.
//
// It exists because two readers need that state and MUST NOT be able to disagree about
// what a registration is. Derive invokes one producer and marshals its return;
// DeriveRegistrations only lists what registered, which is how `yolo config ls` derives
// its `computed` column (docs/reference/host-render-target.md#one-renderer-four-targets). Sharing the setup is
// the whole point: the column and the boot render then answer "does this surface have a
// computed layer?" from one execution of one script, so the column cannot drift from the
// render the way the hand-maintained Go map it replaced had — that map was missing three
// of the surfaces the shipped packs register.
//
// The caller closes it.
type deriveSession struct {
	L              *lua.LState
	ctxTable       *lua.LTable
	derives        map[deriveKey]*lua.LFunction
	envs           map[string]*lua.LFunction
	mcpAuth        map[string]mcpAuthFunctions
	mcpNativeNames map[string]*lua.LFunction
	sentinel       *lua.LUserData
	emptyArr       *lua.LUserData
	cancel         context.CancelFunc
}

// deriveKey identifies one registered surface producer. Was a function-local type inside
// Derive; package-level now because the session carries the table across two readers.
type deriveKey struct{ agent, surface string }

// close releases the VM. cancel FIRST, then the state, which is the order the two
// deferred statements this replaced ran in.
func (s *deriveSession) close() {
	s.cancel()
	s.L.Close()
}

// newDeriveSession builds the sandbox identically to Run (openSandboxLibs), exposes the
// live tables plus the two sentinels as ctx, and RUNS the script — which is what performs
// the registrations. It invokes no producer.
func newDeriveSession(vm GopherLuaVM, script string, ctx *DeriveCtx) (*deriveSession, error) {
	if ctx == nil {
		return nil, fmt.Errorf("pack script: the derive script got no input")
	}

	// One per-agent context for Lua and Go helpers; never mutate the caller's tables.
	projectedCtx := *ctx
	projectedCtx.Tables = make(map[string]map[string]any, len(ctx.Tables))
	for source, table := range ctx.Tables {
		projectedCtx.Tables[source] = table
	}
	if table := ctx.Tables[sourceProviders]; table != nil {
		projectedCtx.Tables[sourceProviders] = modelview.ProjectProviderTable(table, ctx.Agent).(map[string]any)
	}
	ctx = &projectedCtx

	L := lua.NewState(lua.Options{SkipOpenLibs: true})

	timeout := vm.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	goCtx, cancel := context.WithTimeout(context.Background(), timeout)
	L.SetContext(goCtx)

	s := &deriveSession{
		L:              L,
		cancel:         cancel,
		derives:        map[deriveKey]*lua.LFunction{},
		envs:           map[string]*lua.LFunction{},
		mcpAuth:        map[string]mcpAuthFunctions{},
		mcpNativeNames: map[string]*lua.LFunction{},
	}

	if err := openSandboxLibs(L); err != nil {
		s.close()
		return nil, err
	}

	// The tombstone sentinel: a unique userdata, exposed as ctx.tombstone and
	// recognized by identity when marshalling back to Go nil.
	s.sentinel = L.NewUserData()
	L.SetGlobal(tombstoneName, s.sentinel)

	// The empty-array sentinel. Lua cannot distinguish {} the array from {} the
	// object, and the marshaller decodes an empty table to an empty OBJECT
	// (map[string]any) — so a derive that wants an empty ARRAY (e.g. a defaulted
	// `args = []`, which must render as JSON `[]`, not `{}`) needs a distinct
	// marker. ctx.empty_array is that marker, decoded back to []any{}. A NON-empty
	// array is unambiguous (1..n integer keys) and needs no sentinel.
	s.emptyArr = L.NewUserData()
	L.SetGlobal(emptyArrayName, s.emptyArr)

	// yolo.derive(agent, surface, fn) records fn keyed by (agent, surface).
	yolo := L.NewTable()
	L.SetField(yolo, "derive", L.NewFunction(func(L *lua.LState) int {
		agent := L.CheckString(1)
		surface := L.CheckString(2)
		fn := L.CheckFunction(3)
		s.derives[deriveKey{agent, surface}] = fn
		return 0
	}))
	// yolo.env(agent, fn) records fn keyed by agent ALONE. A separate table, not a
	// surface name: the environment composition is not a surface (nothing renders it
	// to a file), so keying it by (agent, "env") would let a pack's REAL surface named
	// "env" collide with it. Distinct storage is what makes the collision
	// unrepresentable — see DeriveCtx.Env.
	L.SetField(yolo, "env", L.NewFunction(func(L *lua.LState) int {
		agent := L.CheckString(1)
		fn := L.CheckFunction(2)
		s.envs[agent] = fn
		return 0
	}))
	// yolo.briefing(name, fn) belongs to the briefing producer session (briefing.go). A
	// reader that does not compose briefings accepts the registration and drops it, so one
	// derive.lua serves every reader and strict env composition does not refuse it.
	L.SetField(yolo, "briefing", L.NewFunction(func(L *lua.LState) int {
		L.CheckString(1)
		L.CheckFunction(2)
		return 0
	}))
	// yolo.model_for(alias): the one HELPER beside the two registrations (modelfor.go,
	// OQ-XM1). Installed before the guard, which reads the known members off the table.
	installModelFor(L, yolo, ctx)
	installMCPAuth(L, yolo, s)
	installMCPSignIn(L, yolo, s)
	guardUnknownAPI(L, yolo, ctx.UnknownAPI)
	L.SetGlobal("yolo", yolo)

	ctxTable, err := buildDeriveCtxTable(L, ctx, s.sentinel, s.emptyArr)
	if err != nil {
		s.close()
		return nil, err
	}
	s.ctxTable = ctxTable
	L.SetGlobal("ctx", ctxTable)

	if err := L.DoString(script); err != nil {
		s.close()
		return nil, wrapLuaErr(err)
	}
	return s, nil
}

// Derive implements DeriveVM on the same gopher-lua VM as Run. It runs the registration
// script (newDeriveSession), invokes the derive fn registered for (ctx.Agent,
// ctx.Surface), and marshals the returned table back — converting the tombstone sentinel
// to Go nil.
//
// It is DeriveLayer without the declarations, for the callers that consume a layer's
// VALUES only (the env composition, previews). A caller that decides what an adopting or
// host render may claim as yolo's own output needs DeriveLayer's InFull.
func (vm GopherLuaVM) Derive(script string, ctx *DeriveCtx) (map[string]any, error) {
	out, err := vm.DeriveLayer(script, ctx)
	return out.Layer, err
}

// DeriveLayer is Derive plus the declarations the producer made about its layer
// (DeriveOutput.InFull). A zero DeriveOutput and nil error is the identity: no producer
// registered for this surface.
func (vm GopherLuaVM) DeriveLayer(script string, ctx *DeriveCtx) (DeriveOutput, error) {
	s, err := newDeriveSession(vm, script, ctx)
	if err != nil {
		return DeriveOutput{}, err
	}
	defer s.close()

	fn, ok := s.derives[deriveKey{ctx.Agent, ctx.Surface}]
	who := fmt.Sprintf("derive for %s/%s", ctx.Agent, ctx.Surface)
	if ctx.Env {
		fn, ok = s.envs[ctx.Agent]
		who = "env producer for " + ctx.Agent
	}
	if !ok {
		// No derive registered for this surface — the identity (no computed layer).
		// The env spelling lands here the same way: an agent whose pack registered no
		// yolo.env composes no environment.
		return DeriveOutput{}, nil
	}
	if err := s.L.CallByParam(lua.P{Fn: fn, NRet: 1, Protect: true}, s.ctxTable); err != nil {
		return DeriveOutput{}, wrapLuaErr(err)
	}
	ret := s.L.Get(-1)
	s.L.Pop(1)

	tbl, isTable := ret.(*lua.LTable)
	if !isTable {
		return DeriveOutput{}, fmt.Errorf("pack script: %s returned %s, want a table (the computed settings)",
			who, ret.Type())
	}
	out, inFull, err := deriveTableToGo(tbl, s.sentinel, s.emptyArr)
	if err != nil {
		return DeriveOutput{}, err
	}
	return DeriveOutput{Layer: out, InFull: inFull}, nil
}

// DeriveRegistration is one `yolo.derive(agent, surface, fn)` a script performed: which
// surface has a producer, without the producer itself.
//
// A luahook-local type rather than manifest.SurfaceKey on purpose: manifest and luahook
// are siblings neither of which imports the other, and a reporting type is not worth
// being the first edge between them.
// packload maps it to a SurfaceKey, which is where the two vocabularies already meet.
type DeriveRegistration struct {
	// Agent is the first argument of the yolo.derive call.
	Agent string
	// Surface is the second — the per-agent surface name, not a path.
	Surface string
}

// DeriveRegistrations reports which (agent, surface) pairs the script registers a
// producer for, sorted. It is "which surfaces have a computed layer?", answered by
// RUNNING the registrations rather than by a table maintained beside a reader.
//
// The producers are not invoked, so this is safe to call for a surface that does not
// exist and cheap enough for a reporting command: it costs one DoString of the script,
// which is the same work the registration half of Derive already does per surface.
//
// TOLERANT of an unknown `yolo.<name>`, for the reason DeriveCtx.UnknownAPI gives and
// then some: a listing that refused a script written for a newer yolo would report "no
// computed layer" for every surface that script serves — the silent-skip shape
// host-render-target.md §6.2 exists to prevent — and the caller here is a read-mostly
// reporting path with nothing to fail into.
func (vm GopherLuaVM) DeriveRegistrations(script string) ([]DeriveRegistration, error) {
	s, err := newDeriveSession(vm, script, &DeriveCtx{UnknownAPI: func(string) {}})
	if err != nil {
		return nil, err
	}
	defer s.close()

	out := make([]DeriveRegistration, 0, len(s.derives))
	for k := range s.derives {
		out = append(out, DeriveRegistration{Agent: k.agent, Surface: k.surface})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Agent != out[j].Agent {
			return out[i].Agent < out[j].Agent
		}
		return out[i].Surface < out[j].Surface
	})
	return out, nil
}

// EnvRegistrations reports which agents the script registers a `yolo.env(agent, fn)`
// producer for, sorted: DeriveRegistrations' twin for the environment composition, which is
// not a surface and so is not in that listing. The producers are not invoked, and an unknown
// `yolo.<name>` is tolerated, for DeriveRegistrations' reasons.
func (vm GopherLuaVM) EnvRegistrations(script string) ([]string, error) {
	s, err := newDeriveSession(vm, script, &DeriveCtx{UnknownAPI: func(string) {}})
	if err != nil {
		return nil, err
	}
	defer s.close()

	out := make([]string, 0, len(s.envs))
	for agent := range s.envs {
		out = append(out, agent)
	}
	sort.Strings(out)
	return out, nil
}

// guardUnknownAPI installs the `yolo` table's __index, which decides what reading a
// member this build never registered means. It is the ONLY thing standing between a
// pack script written for a newer yolo and gopher-lua's "attempt to call a non-function
// object" — see DeriveCtx.UnknownAPI for the boot that error cost.
//
// __index fires only for MISSING keys: every registered API is a raw field on the table,
// so the guard cannot shadow, intercept or slow down a call that resolves normally.
//
// report == nil is STRICT: raise, naming the member and everything this build does have.
// The list is READ OFF THE TABLE rather than written out here, so an API added tomorrow
// appears in the message without anyone remembering to add it — a hardcoded list would be
// wrong in exactly the situation this message is read in.
//
// report != nil is TOLERANT: the read yields a stub that accepts any arguments and does
// nothing, which is the right answer for a REGISTRATION (the producer is simply never
// registered, and an unregistered producer is already the identity — see Derive's !ok
// branch). Each name is reported at most once however many times the script touches it;
// a script calling an unknown API in a loop is one finding, not a thousand lines.
func guardUnknownAPI(L *lua.LState, yolo *lua.LTable, report func(name string)) {
	var known []string
	yolo.ForEach(func(k, _ lua.LValue) {
		if ks, ok := k.(lua.LString); ok {
			known = append(known, "yolo."+string(ks))
		}
	})
	sort.Strings(known)

	seen := map[string]bool{}
	mt := L.NewTable()
	L.SetField(mt, "__index", L.NewFunction(func(L *lua.LState) int {
		name := L.Get(2).String()
		if report == nil {
			L.RaiseError("yolo.%s is not an API this build of yolo provides (it has: %s) — "+
				"either this derive.lua was written for a newer yolo than the one running it "+
				"(version skew), or the name is a typo", name, strings.Join(known, ", "))
			return 0
		}
		if !seen[name] {
			seen[name] = true
			report(name)
		}
		L.Push(L.NewFunction(func(*lua.LState) int { return 0 }))
		return 1
	}))
	// Locked, like ctx.managed's: a script must not be able to swap the guard out and
	// turn a reported skip back into the opaque failure it replaces.
	L.SetField(mt, "__metatable", lua.LString("locked"))
	L.SetMetatable(yolo, mt)
}

// buildDeriveCtxTable exposes the derive inputs: the three sentinels
// (ctx.tombstone, ctx.empty_array, ctx.in_full), ctx.agent / ctx.surface, the resolved
// selection (ctx.selected_provider, ctx.profile_name, ctx.subagents and the rest of the
// profile's fields), and one read-only table per live source (ctx.mcp_servers,
// ctx.lsp_servers).
func buildDeriveCtxTable(L *lua.LState, ctx *DeriveCtx, sentinel, emptyArr *lua.LUserData) (*lua.LTable, error) {
	t := L.NewTable()
	L.SetField(t, "tombstone", sentinel)
	L.SetField(t, "empty_array", emptyArr)
	// ctx.in_full(t): declare that t is a table this derive REGENERATES IN FULL (CO13). It
	// wraps rather than marks, so the declaration travels with the value to wherever the
	// derive puts it and the decoder can refuse it anywhere but a top-level key. Anything
	// but a table is refused at the call, where the line number still points at the mistake.
	L.SetField(t, inFullName, L.NewFunction(func(L *lua.LState) int {
		tbl := L.CheckTable(1)
		ud := L.NewUserData()
		ud.Value = inFullTable{table: tbl}
		L.Push(ud)
		return 1
	}))
	L.SetField(t, "agent", lua.LString(ctx.Agent))
	L.SetField(t, "surface", lua.LString(ctx.Surface))
	L.SetField(t, "container_mcp_file_store", lua.LBool(ctx.ContainerMCPFileStore))
	L.SetField(t, "selected_provider", lua.LString(ctx.SelectedProvider))
	// ctx.selected_platform: what service the selected provider IS (OQ-BR2, ruled 2026-09-29),
	// the `platform` its composed row carries — "" when no provider is selected, when the
	// table holds no row for it, or when the row declares none. READ OFF THE ROW, never a
	// field of its own, for the reason sourceCapabilities reads capabilities there: the row is
	// the one statement of the provider (pack default under user override), so the derive
	// cannot be told a platform the table it also holds contradicts.
	L.SetField(t, "selected_platform", lua.LString(selectedPlatform(ctx)))
	L.SetField(t, "profile_name", lua.LString(ctx.ProfileName))
	// ctx.subagents, always a table (DeriveCtx.Subagents), `{ default = <string>,
	// roles = { <name> = <model> } }`, with `default` always present ("" for none) and
	// `roles` always a table. A derive reads the declaration defensively anyway, so a ctx
	// from a build older than the field reads the same as a profile that declares none.
	subagents := L.NewTable()
	L.SetField(subagents, "default", lua.LString(ctx.Subagents.Default))
	roles := L.NewTable()
	for _, name := range sortedStringKeys(ctx.Subagents.Roles) {
		L.SetField(roles, name, lua.LString(ctx.Subagents.Roles[name]))
	}
	L.SetField(subagents, "roles", roles)
	L.SetField(t, "subagents", subagents)
	L.SetField(t, "via_url", lua.LString(ctx.ViaURL))
	L.SetField(t, "via_api_key_env_name", lua.LString(ctx.ViaAPIKeyEnvName))
	L.SetField(t, "enforce_models", lua.LBool(!ctx.ModelsNotEnforced))
	L.SetField(t, "agent_files", lua.LBool(ctx.AgentFiles))
	// ctx.profile, always a table. Keys are sorted because a Go map has no order and a
	// derive that iterates it must not see a different order between runs.
	profile := L.NewTable()
	for _, k := range sortedStringKeys(ctx.Profile) {
		L.SetField(profile, k, lua.LString(ctx.Profile[k]))
	}
	L.SetField(t, "profile", profile)
	// ctx.saved, always a table (DeriveCtx.Saved): the surface file's own top-level string
	// values before this render. Keys sorted for the reason ctx.profile's are.
	saved := L.NewTable()
	for _, k := range sortedStringKeys(ctx.Saved) {
		L.SetField(saved, k, lua.LString(ctx.Saved[k]))
	}
	L.SetField(t, "saved", saved)
	L.SetField(t, "saved_trigger", lua.LString(ctx.SavedTrigger))
	// ctx.active_set, always a list: one table per entry of the agent's active set, in order,
	// each with the fields ctx carries for the primary (profile_name, the selected provider as
	// `provider`, its row's `platform`, the option map as `profile`, and its profile's
	// `enforce_models`), so a set-capable derive reads every entry the one way it reads the
	// first.
	set := L.NewTable()
	for i, e := range ctx.ActiveSet {
		entry := L.NewTable()
		L.SetField(entry, "profile_name", lua.LString(e.ProfileName))
		L.SetField(entry, "provider", lua.LString(e.Provider))
		L.SetField(entry, "platform", lua.LString(providerPlatform(ctx, e.Provider)))
		opts := L.NewTable()
		for _, k := range sortedStringKeys(e.Profile) {
			L.SetField(opts, k, lua.LString(e.Profile[k]))
		}
		L.SetField(entry, "profile", opts)
		L.SetField(entry, "enforce_models", lua.LBool(!e.ModelsNotEnforced))
		set.RawSetInt(i+1, entry)
	}
	L.SetField(t, "active_set", set)
	// ctx.built_in_providers, always a table (DeriveCtx.BuiltInProviders): a yolo provider name
	// → `{ id, api_key_env_name }` for the agent's own provider for it, or `false` where the agent
	// has none for that name's plan. Keys sorted for the reason ctx.profile's are.
	builtIn := L.NewTable()
	names := make([]string, 0, len(ctx.BuiltInProviders))
	for name := range ctx.BuiltInProviders {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		b := ctx.BuiltInProviders[name]
		if b.ID == "" {
			L.SetField(builtIn, name, lua.LFalse)
			continue
		}
		own := L.NewTable()
		L.SetField(own, "id", lua.LString(b.ID))
		if b.APIKeyEnvName != "" {
			L.SetField(own, "api_key_env_name", lua.LString(b.APIKeyEnvName))
		}
		if b.YoloList {
			L.SetField(own, "yolo_list", lua.LTrue)
		}
		L.SetField(builtIn, name, own)
	}
	L.SetField(t, "built_in_providers", builtIn)
	// ctx.reads_shared_models, always a boolean (DeriveCtx.ReadsSharedModels).
	L.SetField(t, "reads_shared_models", lua.LBool(ctx.ReadsSharedModels))
	have := sourceCapabilities(ctx)
	for _, src := range knownDeriveSources {
		table := ctx.Tables[src]
		if table == nil {
			table = map[string]any{}
		}
		if src == sourceMCPServers {
			eligible := precedenceMCPServers(
				eligibleMCPServers(
					eligibleRemoteMCPServers(
						eligiblePlatformMCPServers(table, selectedPlatform(ctx)),
						ctx.RemoteMCPTransports,
					),
					have,
				),
			)
			// Read before withoutProvidesKey strips `sign_in` (DeriveCtx.MCPHeaderRoute).
			oneSignIn, err := goToLua(L, mcpOneSignIn(eligible, ctx))
			if err != nil {
				return nil, fmt.Errorf("pack script: cannot pass ctx.mcp_one_sign_in to the script: %w", err)
			}
			L.SetField(t, "mcp_one_sign_in", oneSignIn)
			table = withoutProvidesKey(eligible)
		}
		lv, err := goToLua(L, table)
		if err != nil {
			return nil, fmt.Errorf("pack script: cannot pass ctx.%s to the script: %w", src, err)
		}
		if src == sourceProviders {
			if lt, ok := lv.(*lua.LTable); ok {
				markModelFactTombstones(L, lt, table, sentinel)
			}
		}
		L.SetField(t, src, lv)
	}
	return t, nil
}

// markModelFactTombstones sets ctx.tombstone in lt wherever the providers table holds a null
// model FACT: under `model_options.<alias>.<fact>` and `model_shared.<name>.<fact>`. A null there
// is a tombstone (docs/design/model-lists-and-pickers.md ML-D10), "this model has no such fact",
// and a Lua table cannot hold nil, so goToLua alone would make it an absent key, which means the
// opposite: inherit. Nowhere else in the table is a null touched: a null option default, for one,
// still reads as absent, as every derive was written to expect.
func markModelFactTombstones(L *lua.LState, lt *lua.LTable, providers map[string]any, sentinel *lua.LUserData) {
	for name, pv := range providers {
		entry, ok := pv.(map[string]any)
		if !ok {
			continue
		}
		lentry, ok := lt.RawGetString(name).(*lua.LTable)
		if !ok {
			continue
		}
		for _, key := range []string{"model_options", "model_shared"} {
			byAlias, ok := entry[key].(map[string]any)
			if !ok {
				continue
			}
			for alias, fv := range byAlias {
				facts, ok := fv.(map[string]any)
				if !ok {
					continue
				}
				for fact, v := range facts {
					if v != nil {
						continue
					}
					group, _ := lentry.RawGetString(key).(*lua.LTable)
					if group == nil {
						group = L.NewTable()
						lentry.RawSetString(key, group)
					}
					row, _ := group.RawGetString(alias).(*lua.LTable)
					if row == nil {
						row = L.NewTable()
						group.RawSetString(alias, row)
					}
					row.RawSetString(fact, sentinel)
				}
			}
		}
	}
}

// selectedPlatform is the `platform` of the selected provider's row in ctx's providers table,
// "" when there is no selection, no row, or no platform on it (a non-string value included:
// the config validator refuses one, and a derive must not be handed a value it cannot compare).
func selectedPlatform(ctx *DeriveCtx) string {
	return providerPlatform(ctx, ctx.SelectedProvider)
}

// providerPlatform is the `platform` of provider's row in ctx's providers table, "" for no
// provider, no row, or no string platform on it: selectedPlatform's rule for any provider, which
// ctx.active_set reads for each entry.
func providerPlatform(ctx *DeriveCtx, provider string) string {
	if provider == "" {
		return ""
	}
	row, ok := ctx.Tables[sourceProviders][provider].(map[string]any)
	if !ok {
		return ""
	}
	s, _ := row["platform"].(string)
	return s
}

// sourceCapabilities resolves the ACTIVE authentication source's capability set —
// mcp-configuration.md's capability-driven MCP delivery ("if the active agent/mode already has capability C") — as a
// set, for eligibleMCPServers to ask membership of.
//
// An authentication source (docs/reference/mcp-configuration.md#authentication-source)
// is the credential-and-endpoint mode this render's agent runs under. There are exactly
// two, and the selection is what tells them apart rather than the agent's name:
//
//   - a SELECTED PROVIDER, whose capabilities are a field of its row in the composed
//     providers table — pack default under user override, one key, already in ctx;
//   - the agent's BUILT-IN login, when no profile selects a provider at its CLI name.
//     It has no row to carry anything, which is why NativeCapabilities exists.
//
// A selected provider that the composed table has no row for resolves to the EMPTY set,
// not to the built-in one. The two are different sources — an absent row means the
// launcher composed nothing for that name, never that the agent fell back to its own
// login — and silently substituting the agent's capabilities there would suppress an MCP
// server on a source that never claimed to replace it.
func sourceCapabilities(ctx *DeriveCtx) map[string]bool {
	names := ctx.NativeCapabilities
	if ctx.SelectedProvider != "" {
		names = nil
		if entry, ok := ctx.Tables[sourceProviders][ctx.SelectedProvider].(map[string]any); ok {
			if list, ok := entry["capabilities"].([]any); ok {
				for _, v := range list {
					if s, ok := v.(string); ok {
						names = append(names, s)
					}
				}
			}
		}
	}
	have := make(map[string]bool, len(names))
	for _, n := range names {
		if n != "" {
			have[n] = true
		}
	}
	return have
}

// eligibleRemoteMCPServers removes remote entries whose transport is not supported by the
// receiving pack. Local stdio entries are untouched.
func eligibleRemoteMCPServers(servers map[string]any, transports []string) map[string]any {
	withheld := withheldRemoteMCPServers(servers, transports)
	if len(withheld) == 0 {
		return servers
	}
	out := make(map[string]any, len(servers))
	for name, server := range servers {
		if _, drop := withheld[name]; !drop {
			out[name] = server
		}
	}
	return out
}

// withheldRemoteMCPServers is the transport-eligibility rule, keyed by server name and
// carrying the transport the receiving derive cannot render.
func withheldRemoteMCPServers(servers map[string]any, transports []string) map[string]string {
	if len(servers) == 0 {
		return nil
	}
	allowed := make(map[string]bool, len(transports))
	for _, transport := range transports {
		allowed[transport] = true
	}
	var out map[string]string
	for name, raw := range servers {
		server, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if _, remote := server["url"].(string); !remote {
			continue
		}
		transport, ok := server["transport"].(string)
		if !ok || transport == "" {
			transport = "http"
		}
		if !allowed[transport] {
			if out == nil {
				out = make(map[string]string)
			}
			out[name] = transport
		}
	}
	return out
}

// WithheldRemoteMCPServers reports what the derive's transport boundary withheld from ctx.
func WithheldRemoteMCPServers(ctx *DeriveCtx) map[string]string {
	if ctx == nil {
		return nil
	}
	return withheldRemoteMCPServers(ctx.Tables[sourceMCPServers], ctx.RemoteMCPTransports)
}

// eligiblePlatformMCPServers enforces a pack-contributed `[[mcp]]` entry's `platform` gate
// (docs/reference/mcp-configuration.md, OQ-BR22): an entry that declares `platform` is delivered
// only when the render target's selected provider declares that exact platform. Entries with no
// `platform` pass unconditionally.
func eligiblePlatformMCPServers(servers map[string]any, platform string) map[string]any {
	withheld := platformWithheldMCPServers(servers, platform)
	if len(withheld) == 0 {
		return servers
	}
	out := make(map[string]any, len(servers))
	for name, v := range servers {
		if _, gone := withheld[name]; !gone {
			out[name] = v
		}
	}
	return out
}

func platformWithheldMCPServers(servers map[string]any, platform string) map[string]string {
	if len(servers) == 0 {
		return nil
	}
	var out map[string]string
	for name, v := range servers {
		cfg, ok := v.(map[string]any)
		if !ok {
			continue
		}
		if req, ok := cfg["platform"].(string); ok && req != "" && req != platform {
			if out == nil {
				out = map[string]string{}
			}
			out[name] = req
		}
	}
	return out
}

// PlatformWithheldMCPServers returns the MCP servers excluded by their `platform` gate for ctx,
// mapped to the platform each requires. nil when nothing is excluded.
func PlatformWithheldMCPServers(ctx *DeriveCtx) map[string]string {
	if ctx == nil {
		return nil
	}
	return platformWithheldMCPServers(ctx.Tables[sourceMCPServers], selectedPlatform(ctx))
}

// precedenceMCPServers applies BWS-D3 (docs/reference/mcp-configuration.md): on any render target
// where a platform-gated `[[mcp]]` entry declaring `provides = "<cap>"` survives into the table,
// any non-platform-gated MCP server declaring the same `provides` is dropped for that render target.
func precedenceMCPServers(servers map[string]any) map[string]any {
	superseded := supersededMCPServers(servers)
	if len(superseded) == 0 {
		return servers
	}
	out := make(map[string]any, len(servers))
	for name, v := range servers {
		if _, gone := superseded[name]; !gone {
			out[name] = v
		}
	}
	return out
}

func supersededMCPServers(servers map[string]any) map[string]string {
	if len(servers) < 2 {
		return nil
	}
	// Collect deterministic platform-gated winners per `provides` capability.
	names := make([]string, 0, len(servers))
	for name := range servers {
		names = append(names, name)
	}
	sort.Strings(names)

	winners := map[string]string{} // provides -> platform-gated server name
	for _, name := range names {
		cfg, ok := servers[name].(map[string]any)
		if !ok {
			continue
		}
		plat, _ := cfg["platform"].(string)
		prov, _ := cfg["provides"].(string)
		if plat != "" && prov != "" {
			if _, exists := winners[prov]; !exists {
				winners[prov] = name
			}
		}
	}
	if len(winners) == 0 {
		return nil
	}
	var out map[string]string
	for _, name := range names {
		cfg, ok := servers[name].(map[string]any)
		if !ok {
			continue
		}
		plat, _ := cfg["platform"].(string)
		prov, _ := cfg["provides"].(string)
		if plat != "" || prov == "" {
			continue
		}
		if winner, ok := winners[prov]; ok {
			if out == nil {
				out = map[string]string{}
			}
			out[name] = winner
		}
	}
	return out
}

// SupersededMCPServers returns the non-platform-gated MCP servers dropped by BWS-D3 for ctx
// because a platform-gated preset providing the same capability survived, mapped from dropped
// server name to superseding preset name. nil when nothing is superseded.
func SupersededMCPServers(ctx *DeriveCtx) map[string]string {
	if ctx == nil {
		return nil
	}
	eligible := eligibleMCPServers(
		eligibleRemoteMCPServers(
			eligiblePlatformMCPServers(ctx.Tables[sourceMCPServers], selectedPlatform(ctx)),
			ctx.RemoteMCPTransports,
		),
		sourceCapabilities(ctx),
	)
	return supersededMCPServers(eligible)
}

// DeliveredPlatformMCPServers returns the platform-gated MCP servers that survive into ctx's
// rendered table, mapped from server name to its declared platform. nil when none survive.
func DeliveredPlatformMCPServers(ctx *DeriveCtx) map[string]string {
	if ctx == nil {
		return nil
	}
	eligible := precedenceMCPServers(
		eligibleMCPServers(
			eligibleRemoteMCPServers(
				eligiblePlatformMCPServers(ctx.Tables[sourceMCPServers], selectedPlatform(ctx)),
				ctx.RemoteMCPTransports,
			),
			sourceCapabilities(ctx),
		),
	)
	var out map[string]string
	for name, v := range eligible {
		cfg, ok := v.(map[string]any)
		if !ok {
			continue
		}
		if plat, _ := cfg["platform"].(string); plat != "" {
			if out == nil {
				out = map[string]string{}
			}
			out[name] = plat
		}
	}
	return out
}

// eligibleMCPServers is capability-driven MCP delivery: the configured servers minus the
// ones whose declared job the active source already does.
//
// THE RULE IS THE SERVER'S `provides` AGAINST THE SOURCE'S CAPABILITIES, and nothing
// else. A server with no `provides` is not making a claim this rule can answer, so it
// passes; a server providing a capability the source does not declare passes; only the
// exact-name match is dropped. That is what makes it generic — the same resolver
// suppresses a future `code_search` server for a source that declares `code_search`,
// with no edit here and none in any pack.
//
// It sits at the ctx boundary rather than in each agent's derive because this is the one
// place BOTH production callers pass through (packsurfaces.go's surface render and
// packload's env composition), so no agent can opt out and no agent has to opt in. The
// per-agent `provides == "web_search"` branches this replaced were the opt-in shape, and
// one of them had drifted: claude's suppressed web search for every profile that was not
// bedrock or codex, so a Kilo launch — a source with no native search — lost its search
// MCP because of the agent it was running under.
//
// Returns the input unchanged when the source declares nothing, which is the overwhelming
// case (no provider capabilities, no built-in declaration) and keeps the render
// byte-identical for it.
func eligibleMCPServers(servers map[string]any, have map[string]bool) map[string]any {
	withheld := withheldMCPServers(servers, have)
	if len(withheld) == 0 {
		return servers
	}
	out := make(map[string]any, len(servers))
	for name, v := range servers {
		if _, gone := withheld[name]; !gone {
			out[name] = v
		}
	}
	return out
}

// withheldMCPServers is THE RULE eligibleMCPServers applies, stated once: each configured
// server whose `provides` names a capability in have, mapped to that capability. nil when
// nothing is withheld.
func withheldMCPServers(servers map[string]any, have map[string]bool) map[string]string {
	if len(have) == 0 || len(servers) == 0 {
		return nil
	}
	var out map[string]string
	for name, v := range servers {
		cfg, ok := v.(map[string]any)
		if !ok {
			continue
		}
		if provides, ok := cfg["provides"].(string); ok && have[provides] {
			if out == nil {
				out = map[string]string{}
			}
			out[name] = provides
		}
	}
	return out
}

// WithheldMCPServers is what capability-driven MCP delivery takes out of ctx.mcp_servers
// before a derive runs over ctx: each server ctx's table declares whose `provides` the active
// source performs itself (sourceCapabilities), mapped to that capability. nil when nothing is.
//
// It reads the same three inputs the ctx boundary does — the configured table, the selected
// provider's row and the agent's native capabilities — through the same rule
// (withheldMCPServers), so it cannot name a server the derive was handed, or miss one it was
// not. Its reader is the jail boot's drop notice (entrypoint.noteDroppedManagedEntries), which
// has to tell a server the boundary withheld, and that IS declared, from an entry no config
// declares: the two need different remedies.
func WithheldMCPServers(ctx *DeriveCtx) map[string]string {
	if ctx == nil {
		return nil
	}
	return withheldMCPServers(
		eligiblePlatformMCPServers(ctx.Tables[sourceMCPServers], selectedPlatform(ctx)),
		sourceCapabilities(ctx),
	)
}

// MCPHeaderCommand is the command an agent runs for a one-sign-in server's Authorization header
// value (`yolo mcp-auth header <name>`, docs/design/mcp-auth-sharing.md §9.6): its stdout is the
// whole `Bearer <token>` value.
func MCPHeaderCommand(name string) string {
	return "yolo mcp-auth header " + shquote.Quote(name)
}

// mcpOneSignIn exposes commands only for approved shared-header consumers.
// Frozen native facts stay out of Lua's public server tables; no client ID is borrowed.
func mcpOneSignIn(servers map[string]any, ctx *DeriveCtx) map[string]any {
	out := map[string]any{}
	for name, v := range servers {
		cfg, ok := v.(map[string]any)
		if !ok || cfg["sign_in"] != "once" {
			continue
		}
		if url, _ := cfg["url"].(string); url == "" {
			continue
		}
		approved, reason := mcpsignin.HeaderRoute(ctx.MCPSignIn, name, ctx.Agent, ctx.MCPHeaderForm, ctx.MCPSource, ctx.MCPHeaderRoute)
		if !approved {
			if ctx.Warn != nil {
				ctx.Warn(name + ": native plain MCP configuration (" + reason + "); run yolo mcp-auth status " + shquote.Quote(name) + " for the next step")
			}
			continue
		}
		out[name] = map[string]any{"header_command": MCPHeaderCommand(name), "header_json_command": MCPHeaderCommand(name) + " --format json"}
	}
	return out
}

// withoutProvidesKey removes `provides` from every surviving MCP entry on the way out to
// a derive. The key is YOLO'S OWN vocabulary — the capability claim eligibleMCPServers
// answers just above — and an agent has no use for it, but four shipped packs (agy,
// claude, copilot, pi) copy an entry VERBATIM into the agent's own config file
// (`servers[name] = cfg`, or `return ctx.mcp_servers` whole), so a key left here lands in
// ~/.claude.json and its three siblings. codex and opencode rebuild the entry field by
// field and never carried it, which is why the leak looked like one agent's bug.
//
// It runs UNCONDITIONALLY, outside eligibleMCPServers, and both halves of that matter.
// Outside, because that filter returns its input unchanged when the source declares
// nothing — the overwhelming case, and exactly the case where the key leaks. And it
// removes a KEY from the survivors only: which servers are DELIVERED is the filter's
// decision alone, and this function has no way to change it.
//
// It sits at this boundary for the reason the filter's comment gives: one place both
// production callers pass through, so no agent can opt out and no agent has to opt in.
//
// ⚠ NOT beside the `requires_env` strip in entrypoint's LoadMCPServers, which is the
// obvious structural precedent and the wrong seat for this key. LoadMCPServers runs
// UPSTREAM of the derive, so a `provides` stripped there is gone before
// eligibleMCPServers can read it, and capability-driven MCP delivery degrades to a
// no-op — SILENTLY, with every existing test green, because a server with no `provides`
// is documented above as not making a claim the rule can answer. So two of the MCP entry
// keys are stripped at two different layers, deliberately: `requires_env` gates
// DELIVERY and has to go before the derive, `provides` FEEDS the filter and has to go
// after it. Do not unify them.
//
// Entries are COPIED rather than edited: the map handed in is the live config table the
// caller reuses across every surface it renders.
//
// `sign_in` (MA-D11, docs/design/mcp-auth-sharing.md) is stripped here for the same reason
// and at the same seat: it is the user's sharing decision, read by the launcher from the
// user-only composition, and no agent's config has a field for it.
func withoutProvidesKey(servers map[string]any) map[string]any {
	out := make(map[string]any, len(servers))
	for name, v := range servers {
		cfg, isMap := v.(map[string]any)
		if !isMap {
			out[name] = v
			continue
		}
		_, hasProvides := cfg["provides"]
		_, hasSignIn := cfg["sign_in"]
		_, hasPlatform := cfg["platform"]
		if !hasProvides && !hasSignIn && !hasPlatform {
			out[name] = v
			continue
		}
		stripped := make(map[string]any, len(cfg))
		for k, kv := range cfg {
			if k == "provides" || k == "sign_in" || k == "platform" {
				continue
			}
			stripped[k] = kv
		}
		out[name] = stripped
	}
	return out
}

// sortedStringKeys returns a string map's keys sorted — a Go map has no order, and the
// ctx table a derive reads must not reshuffle between runs.
func sortedStringKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// knownDeriveSources are the live-table names exposed to a derive as ctx.<name>.
// Kept in step with manifest's Source* constants by the caller (which builds the
// Tables map from exactly these); listed here so a derive always sees every
// source as at least an empty table, never a nil index.
var knownDeriveSources = []string{sourceMCPServers, "lsp_servers", sourceProviders, "use_profiles"}

// The two source names this file reads by hand — the table it FILTERS and the table it
// resolves the filter's input from. Named because the strings appear twice each and a
// typo in one of them would silently disable capability-driven MCP delivery rather than
// fail: an unknown key reads as an absent table, which is the "source declares nothing"
// answer.
const (
	sourceMCPServers = "mcp_servers"
	sourceProviders  = "providers"
)

// deriveTableToGo is luaTableToGo specialized for the derive return: a value
// equal to the tombstone sentinel decodes to Go nil (the RFC-7386 delete marker
// the computed layer uses) instead of being dropped, and the empty-array sentinel
// decodes to []any{} instead of the ambiguous empty {}.
//
// A top-level value wrapped in ctx.in_full decodes to the plain object it wraps, and its
// key is returned in inFull (sorted) — the declaration leaves the layer here, so nothing
// downstream ever sees the wrapper.
func deriveTableToGo(tbl *lua.LTable, sentinel, emptyArr *lua.LUserData) (map[string]any, []string, error) {
	out := map[string]any{}
	var inFull []string
	var iterErr error
	tbl.ForEach(func(k, v lua.LValue) {
		if iterErr != nil {
			return
		}
		ks, ok := k.(lua.LString)
		if !ok {
			// The computed layer is always object-rooted; a non-string top-level key
			// is a derive bug worth surfacing rather than silently coercing.
			iterErr = fmt.Errorf("pack script: derive produced a non-string top-level key %s", k.Type())
			return
		}
		if wrapped, isInFull := inFullOf(v); isInFull {
			obj, err := decodeInFull(string(ks), wrapped, sentinel, emptyArr)
			if err != nil {
				iterErr = err
				return
			}
			out[string(ks)] = obj
			inFull = append(inFull, string(ks))
			return
		}
		gv, err := deriveValueToGo(v, sentinel, emptyArr)
		if err != nil {
			iterErr = err
			return
		}
		out[string(ks)] = gv
	})
	sort.Strings(inFull)
	return out, inFull, iterErr
}

// inFullOf reports whether v is a ctx.in_full wrapper, and the table it wraps.
func inFullOf(v lua.LValue) (*lua.LTable, bool) {
	ud, ok := v.(*lua.LUserData)
	if !ok {
		return nil, false
	}
	w, ok := ud.Value.(inFullTable)
	if !ok {
		return nil, false
	}
	return w.table, true
}

// decodeInFull decodes the table a top-level ctx.in_full wrapped, refusing one that is not
// an OBJECT. "Regenerated in full" is a claim about a table's ENTRIES, and every consumer
// keys it on an object: an array has no entries to call stale, and the one ambiguous shape
// — an empty table — decodes to an empty object here exactly as it does unwrapped, so
// `ctx.in_full({})` means "yolo regenerates this table and has nothing in it this run".
func decodeInFull(key string, tbl *lua.LTable, sentinel, emptyArr *lua.LUserData) (map[string]any, error) {
	gv, err := deriveNestedTableToGo(tbl, sentinel, emptyArr)
	if err != nil {
		return nil, err
	}
	obj, isObj := gv.(map[string]any)
	if !isObj {
		return nil, fmt.Errorf("pack script: derive wrapped %q in ctx.%s, which is a table "+
			"of named entries yolo regenerates in full. It holds %s, not a table", key, inFullName, describeGoValue(gv))
	}
	return obj, nil
}

// deriveValueToGo converts one Lua value, mapping the tombstone sentinel to Go
// nil and the empty-array sentinel to []any{}, and recursing into tables so a
// nested sentinel (a false flag under enabledPlugins; a defaulted args=[]) is
// preserved.
//
// It is never handed a TOP-LEVEL value's in-full wrapper (deriveTableToGo takes those
// first), so one arriving here is nested — and refused, because both consumers of the
// declaration (agentcfg's adoption drop, the host's table probe) are keyed on a top-level
// key. Honoring it silently at the wrong depth is the one reading worse than refusing.
func deriveValueToGo(v lua.LValue, sentinel, emptyArr *lua.LUserData) (any, error) {
	if ud, ok := v.(*lua.LUserData); ok {
		if _, isInFull := ud.Value.(inFullTable); isInFull {
			return nil, fmt.Errorf("pack script: derive used ctx.%s below the top level of the "+
				"computed settings. It is only for top-level keys, so a nested one would be ignored", inFullName)
		}
		switch ud {
		case sentinel:
			return nil, nil // the tombstone: an explicit RFC-7386 delete
		case emptyArr:
			return []any{}, nil // a distinctly-typed empty array (JSON [], not {})
		default:
			return nil, fmt.Errorf("pack script: derive produced a value yolo cannot write to a config file")
		}
	}
	tbl, ok := v.(*lua.LTable)
	if !ok {
		return luaToGo(v)
	}
	return deriveNestedTableToGo(tbl, sentinel, emptyArr)
}

// deriveNestedTableToGo mirrors luaTableToGo's array/object discrimination while
// honoring the sentinels in values. A sentinel cannot appear as an array ELEMENT
// (the config model never puts nulls/empty-arrays inside arrays — marshal.go), so
// array elements go through the normal luaToGo; object values go through
// deriveValueToGo.
func deriveNestedTableToGo(tbl *lua.LTable, sentinel, emptyArr *lua.LUserData) (any, error) {
	strKeys := map[string]lua.LValue{}
	intKeys := map[int]lua.LValue{}
	otherKey := false
	tbl.ForEach(func(k, val lua.LValue) {
		switch key := k.(type) {
		case lua.LString:
			strKeys[string(key)] = val
		case lua.LNumber:
			f := float64(key)
			if i := int(f); float64(i) == f {
				intKeys[i] = val
			} else {
				otherKey = true
			}
		default:
			otherKey = true
		}
	})
	if len(strKeys) == 0 && !otherKey && len(intKeys) > 0 && contiguousFrom1(intKeys) {
		outArr := make([]any, len(intKeys))
		for i := 1; i <= len(intKeys); i++ {
			// An element is never itself a sentinel, but an object inside it may hold one as a
			// value: pi's models.json `models` is an array of rows whose `thinkingLevelMap` says a
			// level is unsupported with a JSON null.
			if ud, isUserdata := intKeys[i].(*lua.LUserData); isUserdata && (ud == sentinel || ud == emptyArr) {
				return nil, fmt.Errorf("pack script: derive put a null marker directly in a list; " +
					"a null marker must be the value of a key")
			}
			gv, err := deriveValueToGo(intKeys[i], sentinel, emptyArr)
			if err != nil {
				return nil, err
			}
			outArr[i-1] = gv
		}
		return outArr, nil
	}
	outObj := map[string]any{}
	for k, val := range strKeys {
		gv, err := deriveValueToGo(val, sentinel, emptyArr)
		if err != nil {
			return nil, err
		}
		outObj[k] = gv
	}
	return outObj, nil
}
