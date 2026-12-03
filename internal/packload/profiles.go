package packload

// Profile lowering and option census: docs/reference/providers.md

// profiles.go resolves the PROFILES table a launch feeds its derives: what each
// profile NAME means, as a provider plus the option values that are active under it
// (docs/reference/providers.md — a profile is a NAMED SELECTION OVER A
// PROVIDER, user intent over a surface the provider defines).
//
// The resolution happens HERE, in the host CLI, exactly once per launch, and its output
// is what crosses to the jail as YOLO_PROFILES — the same one-composition rule
// providers.go states for YOLO_PROVIDERS, and for the same reason: the in-jail side
// reads the table verbatim and never re-derives it, so a second implementation of this
// merge has nowhere to live and a first one in the entrypoint would be the drift.
//
// Three inputs make a resolution:
//
//   - the selected packs' shipped `kind: "profile"` declarations — name + provider, the
//     whole kind since OQ-PT8 shrank it (their BODIES went to the `profile:` modifier);
//   - the user's `profiles` config entries, read at USER SCOPE by config.LoadProfiles
//     and handed here already lowered (OQ-CS5 — the same scope rule `packs` follows);
//   - the options the RESOLVED provider declares (OQ-CS4), which are the only schema a
//     profile's values answer to and the only census core applies — the NAMES are checked
//     against the provider's declaration and no VALUE is validated anywhere in core
//     (docs/reference/providers.md §"Profiles and options").

import (
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/agentcfg/luahook"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
)

// UserProfile is one user-declared profile entry: the provider it selects and the
// option values it states — only what it changes, per §5.2's definition.
//
// config.LoadProfiles is this type's producer and the only place a raw JSONC entry
// becomes one, which is what keeps the user scope where the reading happens; packload
// sees the lowered form, never the config file.
type UserProfile struct {
	// Provider is the profile's selection — property 3's MANDATORY declaration. An
	// entry without one is refused by the config layer before it reaches here.
	Provider string

	// Options are the profile's own values, keyed by option NAME. Free strings: core
	// validates no VALUE (docs/reference/providers.md §"Profiles and options") — what an
	// option means is the derive's business, and the only thing core checks is that the
	// NAME is one the provider declares.
	Options map[string]string

	// Via is the profile's `via` (OQ-WG6): the service pack that carries its traffic, ""
	// for the agent's own client. It is a profile FIELD, not an option — the config layer
	// lifts it out of the entry before the options are read.
	Via string

	// EnforceModels is the profile's `enforce_models`, nil when it states none (MM-D5).
	// Another profile FIELD the config layer lifts out, for via's reason.
	EnforceModels *bool

	// Subagents is the profile's `subagents` declaration: what the profile states its
	// child agents run on. Its own profile FIELD, lifted out of the entry by the config
	// layer for via's reason — it is a nested object, not a string option, so it can be
	// neither an option value nor part of the provider-option census.
	Subagents luahook.Subagents
}

// ResolvedProfile is one profile after resolution: the provider it selects and the full
// option map a derive reads as ctx.profile — declared defaults UNDER the profile's own
// values, so a derive never has to know whether a value was stated or inherited.
type ResolvedProfile struct {
	Provider string
	Options  map[string]string
	// Via is the service pack this profile's traffic goes through, "" when the agent uses
	// its own client (OQ-WG6). The user's value wins over the pack-shipped one, the
	// convention every other field of the table follows.
	Via string
	// ViaBase is that service's declared `via_address` (OQ-WG7 (b)), resolved against the
	// packs of THIS launch, "" when Via is empty or the named pack is not among them — the
	// host notch is the ordinary "not among them" case: a service is a jail daemon, so
	// there the agent keeps its own client. A derive never reads this; it reads the
	// per-agent URL built from it (ViaURLFor).
	ViaBase string
	// EnforceModels is the profile's model-list enforcement switch, nil for the default, on
	// (docs/design/model-lists-and-pickers.md MM-D5); the user's value wins over the
	// pack-shipped one. Read it through ModelsEnforced.
	EnforceModels *bool
	// Carrier is the profile's CARRIER (a term coined in carrier.go; wire-bridge-gateway.md
	// WG-I44): the service pack that reaches the profile's provider, which names no address of
	// its own, for an agent with no client of the provider's platform, "" for none. Set only on
	// a profile that names no via, since under a via every agent's traffic goes through that.
	Carrier string
	// CarrierBase is the carrier's declared `via_address`, as ViaBase is the via's.
	CarrierBase string
	// Carried is every agent of THIS launch the carrier carries on this profile, sorted: one a
	// selected pack installs and that declares a protocol, with no client of the provider's
	// platform (AgentBindsPlatform). Read it through ViaFor, never alone.
	Carried []string
	// Subagents is the profile's `subagents` declaration (luahook.Subagents): what its child
	// agents run on, as the user wrote it — an alias or exact id of the profile's provider.
	// UNRESOLVED on purpose: the derive owns what a model name means (OQ-CS4), so it resolves
	// each value through its own agent's ladder. The zero value is no declaration.
	Subagents luahook.Subagents
}

// ViaFor is the service agent's traffic on this profile goes through and that service's via
// address: the profile's own `via` when it names one, else its carrier when agent is one the
// carrier carries, else "" and "". It is THE per-agent answer, so a derive's ctx.via_url
// (ViaURLFor), the launch's disclosure and the wire bridge's serve decision cannot disagree
// about which agents a profile sends through a service.
func (r ResolvedProfile) ViaFor(agent string) (via, base string) {
	if r.Via != "" {
		return r.Via, r.ViaBase
	}
	if r.Carrier != "" && agent != "" && slices.Contains(r.Carried, agent) {
		return r.Carrier, r.CarrierBase
	}
	return "", ""
}

// ModelsEnforced reports whether r's switch is on: every refusal yolo installs for a list a
// `models` contribution narrowed refuses a model outside it (claude's allowlist, opencode's
// whitelist). Off, the list only shapes the agents' menus. On unless the profile says false,
// OQ-WG3's ruling ("let's have it even default on enforced").
func ModelsEnforced(r ResolvedProfile) bool {
	return r.EnforceModels == nil || *r.EnforceModels
}

// ViaURLFor is the per-agent URL a via profile puts its agent on (OQ-WG4/WG7 (d)):
// <via_address>/agent/<agent>, "" when the profile routes agent through no service (ViaFor:
// neither its own via nor a carrier that carries agent) or that service is not in the launch.
// One function, so the derive input and the daemon's route table cannot spell the prefix
// differently.
func ViaURLFor(r ResolvedProfile, agent string) string {
	via, base := r.ViaFor(agent)
	if via == "" || base == "" || agent == "" {
		return ""
	}
	return strings.TrimRight(base, "/") + ViaAgentPrefix(agent)
}

// ViaAPIKeyEnvNameFor is the variable an agent on a via route sends as its credential there
// (derive input ctx.via_api_key_env_name): the caller token of the service that serves the
// via address (paths.ServiceCallerTokenEnv, docs/reference/wire-bridge.md WB-D18). "" exactly
// when ViaURLFor is "" — no via, or its service is not in the launch — or when the named pack
// serves no via address among packs.
//
// A NAME, and the service's, never the provider's. The via service holds the provider's key
// and adds it upstream itself; what it demands of the caller is this launch's token. A derive
// splices the name into the config it renders (`${NAME}`, `{env:NAME}`, an env_key), so the
// file stays secret-free and the agent reads the value from its own environment.
func ViaAPIKeyEnvNameFor(packs []*Pack, r ResolvedProfile, agent string) string {
	if ViaURLFor(r, agent) == "" {
		return ""
	}
	via, _ := r.ViaFor(agent)
	for _, p := range packs {
		if p == nil || p.Name != via || p.Decl == nil {
			continue
		}
		for _, svc := range p.Decl.Services() {
			if svc.ViaAddress != "" {
				return paths.ServiceCallerTokenEnv(svc.Name)
			}
		}
	}
	return ""
}

// ViaAgentPrefix is the path prefix one agent's via route is served under.
func ViaAgentPrefix(agent string) string { return "/agent/" + agent }

// ViaServiceAddress returns the `via_address` of the service the named pack declares,
// and whether the pack is among packs at all. "" with true means the pack is present
// but serves no via route — a launch that selects a profile naming it is refused
// (ResolveVias).
func ViaServiceAddress(packs []*Pack, pack string) (string, bool) {
	for _, p := range packs {
		if p == nil || p.Name != pack {
			continue
		}
		for _, svc := range p.Decl.Services() {
			if svc.ViaAddress != "" {
				return svc.ViaAddress, true
			}
		}
		return "", true
	}
	return "", false
}

// ResolveProfiles returns the resolved table for a launch: every profile name anything
// declares — a selected pack's kind:profile OR the user's `profiles` entry — mapped to
// its ResolvedProfile.
//
// THE TABLE IS THE WHOLE DECLARED SET, not just the names this launch activates. The
// activation decision (which profile is active for a given agent) is made per surface
// downstream, from YOLO_USE_PROFILES; shipping only the active names would make the
// table's contents depend on a value that arrives separately, and the jail side would
// then have to refuse a lookup this side already knew the answer to.
//
// Merge order, per name, bottom to top (the providers convention, pack under user):
//
//  1. the resolved provider's DECLARED DEFAULTS — every option the provider declares
//     that carries a default value. A declared option with NO default (the null
//     spelling — docs/reference/providers.md §"How the table composes", the options-map
//     carve-out) composes nothing here, so a profile that does not set it reaches the
//     derive as nothing, which is exactly what "declared, no default" promises;
//  2. the pack-shipped profile's own values — none exist today, because the kind
//     declares a selection (name + provider) and no option values; the layer is here so
//     the merge has one shape should a shipped profile ever carry one;
//  3. the user's own values — the intent the definition puts on top.
//
// ONE refusal, fatal, because a launch that silently mis-composes a profile is
// indistinguishable from a working one:
//
//   - an option NAME the resolved provider does not declare (the census, and core's only
//     check on an option — docs/reference/providers.md §"Profiles and options"): the
//     provider owns the schema, so the refusal names what it accepts. Asked only when the
//     provider DECLARES at least one option — a provider with no `options` imposes no
//     census, or every profile over today's shipped providers would be refused on sight.
//
// Every name resolves to a provider, and that is property 3 rather than luck: the
// manifest schema refuses a kind:profile with no `provider`, and the config layer
// refuses a `profiles` entry with none (config.checkProfileEntry), so there is no
// providerless case to skip — the pre-shrink version of this function carried one, for
// a body-only declaration the schema no longer allows.
//
// A name both sides declare is the §5.2 "customize the pack's own profile" case: the
// user's entry wins per option key, and keeps the pack's provider when it states none.
// A name only a pack declares resolves to the pack's provider plus that provider's
// defaults — the shipped profile is a DEFAULT a user overrides, never a second schema.
//
// providers is the COMPOSED table (ComposeProviders' output, the same object the launch
// relays as YOLO_PROVIDERS), and the declared-options census is read off it rather than
// off the manifests — see providerOptions for why the two cannot be allowed to differ.
// The call sites compose before they resolve, so both notches hand the one table their
// derives see and neither can resolve a profile against a provider surface the launch is
// not carrying.
func ResolveProfiles(packs []*Pack, user map[string]UserProfile,
	providers *jsonx.OrderedMap) (map[string]ResolvedProfile, error) {
	shipped := packShippedProfiles(packs)
	options := providerOptions(providers)

	names := make([]string, 0, len(shipped)+len(user))
	for name := range shipped {
		names = append(names, name)
	}
	for name := range user {
		if _, dup := shipped[name]; !dup {
			names = append(names, name)
		}
	}
	sort.Strings(names)

	out := make(map[string]ResolvedProfile, len(names))
	var problems []string
	for _, name := range names {
		userProf, fromUser := user[name]
		packProf := shipped[name]

		provider := packProf.Provider
		if fromUser && userProf.Provider != "" {
			provider = userProf.Provider
		}
		if provider == "" {
			// Unreachable through a launch, which is the point of naming it: the
			// manifest schema refuses a kind:profile with no provider and the config
			// layer refuses a user entry with none, so this only fires for a caller
			// that built its own table. A profile resolving to NO provider is not an
			// empty answer — it is a selection of nothing, which is exactly what an
			// entry in this table must never quietly be.
			problems = append(problems, fmt.Sprintf(
				"profile %q names no provider — a profile is a selection over a provider, "+
					"so it declares nothing without one", name))
			continue
		}

		declared := options[provider]
		opts := make(map[string]string, len(declared)+len(userProf.Options))
		for _, key := range sortedOptionNames(declared) {
			if d := declared[key]; d.Defaulted {
				opts[key] = d.Value
			}
		}
		for _, key := range sortedMapKeys(userProf.Options) {
			if _, ok := declared[key]; !ok && len(declared) > 0 {
				problems = append(problems, undeclaredOptionMessage(name, provider, key, declared))
				continue
			}
			opts[key] = userProf.Options[key]
		}
		via := packProf.Via
		if fromUser && userProf.Via != "" {
			via = userProf.Via
		}
		viaBase := ""
		if via != "" {
			viaBase, _ = ViaServiceAddress(packs, via)
		}
		enforce := packProf.EnforceModels
		if fromUser && userProf.EnforceModels != nil {
			enforce = userProf.EnforceModels
		}
		r := ResolvedProfile{Provider: provider, Options: opts, Via: via, ViaBase: viaBase,
			EnforceModels: enforce, Subagents: userProf.Subagents}
		if via == "" {
			r.Carrier, r.CarrierBase, r.Carried = carrierFor(packs, providerEntry(providers, provider))
		}
		out[name] = r
	}
	if len(problems) > 0 {
		return nil, fmt.Errorf("profiles: %s", strings.Join(problems, "\nprofiles: "))
	}
	return out, nil
}

// ProviderFor returns the provider the named profile selects, read off a RESOLVED table —
// ResolveProfiles' output, the one place a profile name means a provider, user
// declarations included.
//
// It is the whole of the selection resolution, and BOTH derive paths answer through it:
// the env path (AgentEnv's ctx.selected_provider) and the surface path (the entrypoint's
// surfaceSelectionFor, reading the same table after it crosses as YOLO_PROFILES). Reading
// the pack manifests here instead was the defect: a name only the USER declares is in no
// manifest, so a manifest walk fell back to the bare name, and the bare name is a provider
// that does not exist — the profile was accepted (OQ-CS6 sees user declarations), its
// option map crossed, and the selection still wrote nothing. A manifest walk is also where
// the two sources can disagree: a user re-pointing a PACK-declared profile at another
// provider (the §5.2 customize case) resolves here to the user's provider, which no
// manifest holds.
//
// Empty when the table does not hold the name. A SELECTED name is always in it — the
// launcher resolves before it emits, and OQ-CS6 refuses a name nothing declares — so an
// empty answer means only "no profile is active at this CLI name" or "no table crossed",
// which are the same signal downstream: the derive writes nothing (OQ-CS2).
func ProviderFor(resolved map[string]ResolvedProfile, profile string) string {
	if r, ok := resolved[profile]; ok {
		return r.Provider
	}
	return ""
}

// packShippedProfiles returns every `kind: "profile"` the selected packs declare, keyed
// by name, the LATER declaration in delivery order holding a name two packs ship — the one
// rule for a duplicated sole-owned claim (laterWins, notch-convergence NC-D59), which
// ComposeProviders applies to a provider name too. It was first wins until 2026-09-28. A name
// claimed across packs is not refused here: the selector fold downstream already had to pick
// one, and this pass is the one that can least afford a rule of its own.
func packShippedProfiles(packs []*Pack) map[string]packdecl.ProfileContribution {
	var all []packdecl.ProfileContribution
	for _, p := range packs {
		all = append(all, p.Decl.SelectionProfiles()...)
	}
	holds := laterWins(len(all), func(i int) string { return all[i].Name })
	out := map[string]packdecl.ProfileContribution{}
	for i, prof := range all {
		if holds[i] {
			out[prof.Name] = prof
		}
	}
	return out
}

// providerOptions returns each provider's DECLARED options, read off the COMPOSED table
// rather than off the manifests — keyed by provider name, one entry per provider the
// table holds.
//
// The composed table, not the manifest walk, because the census has to measure the same
// surface the profile's defaults come from. The table is the user's `providers` entries
// composed OVER the packs' shipped facts, per field — so a user who re-points a provider
// (or drops it with a null, or declares one no pack ships) changes what it declares, and
// a census taken from the manifests would keep measuring the provider the user just
// overrode: the option the user un-defaulted would still be accepted with its pack
// default, and an option the user's own entry declared would be refused as undeclared.
// Reading the composition is what makes a provider's option surface a fact like every
// other provider fact — overridable per field, pack under user.
//
// A value that is neither a string nor a null is skipped rather than lowered: both
// producers refuse that shape (packdecl's decoder for a manifest,
// config.validateProviderOptions for a config entry), so it cannot reach a launch, and
// inventing a declaration for it — even the defaultless one — would widen the census to
// admit option names nothing checked. Skipping keeps the census the narrow of the two
// readings.
func providerOptions(providers *jsonx.OrderedMap) map[string]map[string]packdecl.OptionDefault {
	out := map[string]map[string]packdecl.OptionDefault{}
	if providers == nil {
		return out
	}
	for _, name := range providers.Keys() {
		entry := providerEntry(providers, name)
		if entry == nil {
			continue
		}
		declared := map[string]packdecl.OptionDefault{}
		if raw, ok := entry.Get(optionsKey); ok {
			if opts, isMap := raw.(*jsonx.OrderedMap); isMap {
				for _, opt := range opts.Keys() {
					v, _ := opts.Get(opt)
					if d, legal := packdecl.OptionDefaultFromValue(v); legal {
						declared[opt] = d
					}
				}
			}
		}
		out[name] = declared
	}
	return out
}

// undeclaredOptionMessage is the census refusal, and the ONE message for it
// (docs/reference/providers.md §"Profiles and options": a profile naming an option the
// provider does not declare is refused, naming what it does accept — the NAME census is
// the whole of core's check, no value is ever validated): the option, the provider that
// does not have it, and what the provider does accept. A provider that declares nothing
// never reaches here — see ResolveProfiles.
func undeclaredOptionMessage(profile, provider, key string, declared map[string]packdecl.OptionDefault) string {
	return fmt.Sprintf("profile %q: option %q is not declared by provider %q "+
		"(declared: %s) — a profile states only what its provider's options define",
		profile, key, provider, strings.Join(sortedOptionNames(declared), ", "))
}

// DeclaredProfileNames returns every profile name this launch could activate: the
// selected packs' kind:profile names plus the user's own entries.
//
// It is the OQ-CS6 check's source of truth — declaration is MANDATORY, so a name in
// profile or on -p that answers to neither is a reportable error, not a silent
// no-op — and it is a FUNCTION rather than a private set so the launch pre-flight and
// the host notch cannot grow different ideas of what "declared" means.
func DeclaredProfileNames(packs []*Pack, user map[string]UserProfile) []string {
	shipped := packShippedProfiles(packs)
	out := make([]string, 0, len(shipped)+len(user))
	for name := range shipped {
		out = append(out, name)
	}
	for name := range user {
		if _, dup := shipped[name]; !dup {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

// ShippedProfileDeclarers returns, sorted, the names of the packs in universe (the caller passes
// the shipped set, Embedded()) whose manifest declares a profile named name, or a provider with an
// alias or a variant named name (packdecl.Manifest.SelectionProfiles, RC-D69): not a bare
// provider id, which a built-in name answers better (`-p pi=anthropic` names `claude`). It is the hint
// UndeclaredProfileMessage gives when a name is undeclared only because the pack shipping it is
// not selected: `-p pi=copilot` with pi alone (BI-D14). It reads manifests only, and
// reserves nothing.
func ShippedProfileDeclarers(name string, universe []*Pack) []string {
	var out []string
	for _, p := range universe {
		if p == nil || p.Decl == nil {
			continue
		}
		for _, prof := range p.Decl.SelectionProfiles() {
			if prof.Name == name {
				out = append(out, p.Name)
				break
			}
		}
	}
	sort.Strings(out)
	return out
}

// UndeclaredProfileMessage explains a selected name nothing declares, listing what IS
// declared — the same shape unknownProfileCLIMessage and unknownEmbeddedMessage take,
// because a typo is the likely cause and the real list is the whole fix. When a pack yolo
// ships declares the name (shippedBy, from ShippedProfileDeclarers), the message names adding
// it instead, since then the name is right and the selection is what is missing.
func UndeclaredProfileMessage(name string, declared, shippedBy []string) string {
	have := "none"
	if len(declared) > 0 {
		have = strings.Join(declared, ", ")
	}
	msg := fmt.Sprintf("no profile named %q is declared — a profile name must be declared "+
		"by a selected pack's manifest or by your config's `profiles` key (declared: %s)",
		name, have)
	if len(shippedBy) > 0 {
		commands := make([]string, len(shippedBy))
		for i, p := range shippedBy {
			commands[i] = PackAddCommand(p)
		}
		msg += fmt.Sprintf("; the %s pack yolo ships declares it: run %s",
			strings.Join(shippedBy, " or "), strings.Join(commands, " or "))
	}
	return msg
}

// PackAddCommand is the step that selects a pack, in backquotes: `yolo pack add <name>`, the verb
// that writes it into the user config's `packs` list (docs/reference/config/editing.md).
func PackAddCommand(pack string) string {
	return "`yolo pack add " + shquote.Quote(pack) + "`"
}

// UndeclaredProfileHelp is THE refusal body for a selected profile name nothing declares, the one
// every notch and `yolo check` print (docs/reference/providers.md, Enabling providers): selected is
// the launch's packs and universe the shipped set (the caller passes Embedded()). It reads
// manifests only, to word the message, and reserves nothing. In order of what it says:
//
//   - a name a shipped pack's `formerly` records as one of its profiles' former names: the new
//     name, and the pack to add when it is not selected (OQ-PE3);
//   - a name a shipped pack declares as a profile: that pack (ShippedProfileDeclarers);
//   - a name a selected agent has built in (its `built_in_providers.names`): the profile a
//     shipped pack declares over a provider of that name when one does, else the two-line
//     declaration typed out (OQ-PE4);
//   - otherwise the list of what is declared, since a typo is then the likely cause.
func UndeclaredProfileHelp(name string, declared []string, selected, universe []*Pack) string {
	if now, pack, ok := RenamedProfile(name, universe); ok {
		msg := fmt.Sprintf("no profile named %q is declared — it was renamed %q, which the %s pack "+
			"declares: select %q instead", name, now, pack, now)
		if !slices.Contains(declared, now) {
			msg += ", and run " + PackAddCommand(pack)
		}
		return msg
	}
	if shippedBy := ShippedProfileDeclarers(name, universe); len(shippedBy) > 0 {
		return UndeclaredProfileMessage(name, declared, shippedBy)
	}
	agents := agentsWithBuiltIn(selected, name)
	if len(agents) == 0 {
		return UndeclaredProfileMessage(name, declared, nil)
	}
	have := "none"
	if len(declared) > 0 {
		have = strings.Join(declared, ", ")
	}
	who := strings.Join(agents, " and ")
	verb := "has"
	if len(agents) > 1 {
		verb = "have"
	}
	if profile, pack, ok := shippedProfileOver(name, universe); ok {
		msg := fmt.Sprintf("no profile named %q is declared — %s %s %s built in, and the %s pack "+
			"yolo ships declares it as the profile %q: select %q instead", name, who, verb, name,
			pack, profile, profile)
		if !slices.Contains(declared, profile) {
			msg += ", and run " + PackAddCommand(pack)
		}
		return msg + " (declared: " + have + ")"
	}
	userConfig := paths.UserConfigDisplayPath()
	if filepath.Ext(userConfig) != ".toml" {
		// A legacy JSONC user config: the edit verbs cannot write its `profiles` key, and a
		// migration refuses while this name is undeclared, so the two entries are typed out.
		return fmt.Sprintf("no profile named %q is declared — %s %s %s built in, so add these two "+
			"entries to your user config (%s):\n"+
			"  \"providers\": {%q: {\"platform\": %q}},\n"+
			"  \"profiles\": {%q: {\"provider\": %q}}\n"+
			"(declared: %s)", name, who, verb, name, userConfig, name, name, name, name, have)
	}
	// A TOML user config (or none yet): one command declares the provider, and one per agent
	// selects it through `active_provider`, which is what makes a user-declared provider selectable.
	selectFor := "the agent"
	if len(agents) > 1 {
		selectFor = "each agent that should use it"
	}
	q := shquote.Quote(name)
	var b strings.Builder
	fmt.Fprintf(&b, "no profile named %q is declared — %s %s %s built in, so add it to your user "+
		"config (%s) as a provider and select it for %s:\n", name, who, verb, name, userConfig, selectFor)
	fmt.Fprintf(&b, "  yolo config set providers.%s.platform %s --user\n", name, q)
	for _, agent := range agents {
		fmt.Fprintf(&b, "  yolo config set active_provider.%s %s --user\n", agent, q)
	}
	fmt.Fprintf(&b, "(declared: %s)", have)
	return b.String()
}

// RenamedProfile is the profile a shipped pack's `formerly` record says old was renamed to, and
// that pack's name, when one does (packdecl.Formerly).
func RenamedProfile(old string, universe []*Pack) (now, pack string, ok bool) {
	for _, p := range universe {
		if p == nil || p.Decl == nil || p.Decl.FormerNames() == nil {
			continue
		}
		if n, has := p.Decl.FormerNames().FormerSelectionNames()[old]; has && n != "" {
			return n, p.Name, true
		}
	}
	return "", "", false
}

// RenamedPack is the shipped pack whose `formerly` record names old as one of its former names
// (packdecl.Formerly), so a `packs` entry still naming old is refused naming it.
func RenamedPack(old string, universe []*Pack) (string, bool) {
	for _, p := range universe {
		if p == nil || p.Decl == nil || p.Decl.FormerNames() == nil {
			continue
		}
		if slices.Contains(p.Decl.FormerNames().Packs, old) {
			return p.Name, true
		}
	}
	return "", false
}

// agentsWithBuiltIn is, sorted, every program bin a selected pack installs whose
// `built_in_providers.names` lists name.
func agentsWithBuiltIn(selected []*Pack, name string) []string {
	var out []string
	for _, p := range selected {
		if p == nil || p.Decl == nil {
			continue
		}
		for _, c := range p.Decl.Contributions() {
			if c.Kind != packdecl.KindProgram || c.Bin == "" || c.BuiltInProviders == nil {
				continue
			}
			if slices.Contains(c.BuiltInProviders.Names, name) && !slices.Contains(out, c.Bin) {
				out = append(out, c.Bin)
			}
		}
	}
	sort.Strings(out)
	return out
}

// shippedProfileOver is the first profile, in pack order, a shipped pack declares over a provider
// named provider that the same pack ships, with that pack's name.
func shippedProfileOver(provider string, universe []*Pack) (profile, pack string, ok bool) {
	for _, p := range universe {
		if p == nil || p.Decl == nil {
			continue
		}
		ships := false
		for _, prov := range p.Decl.Providers() {
			if prov.Name == provider {
				ships = true
				break
			}
		}
		if !ships {
			continue
		}
		for _, prof := range p.Decl.Profiles() {
			if prof.Provider == provider {
				return prof.Name, p.Name, true
			}
		}
		// The provider's own alias: what a profile that only renamed it became (RC-D69).
		for _, prov := range p.Decl.Providers() {
			if prov.Name == provider && len(prov.Aliases) != 0 {
				return prov.Aliases[0], p.Name, true
			}
		}
	}
	return "", "", false
}

// WireViaKey and WireViaBaseKey are ProfilesWireTable's reserved keys for a profile's
// via pair; LoadProfiles (internal/entrypoint) reads them back into the fields.
const (
	WireViaKey     = "_via"
	WireViaBaseKey = "_via_base"
	// WireEnforceModelsKey carries a profile's enforce_models, as "true" or "false", only
	// when the profile states one; absent is the default, on.
	WireEnforceModelsKey = "_enforce_models"
	// WireCarrierKey, WireCarrierBaseKey and WireCarriedKey carry a profile's carrier
	// (ResolvedProfile.Carrier, CarrierBase, Carried), the last as its agents joined by commas,
	// since every value of the flat object is a string; only when the profile has a carrier
	// that carries some agent.
	WireCarrierKey     = "_carrier"
	WireCarrierBaseKey = "_carrier_base"
	WireCarriedKey     = "_carried"
	// WireSubagentsKey carries a profile's `subagents` declaration
	// (ResolvedProfile.Subagents) as a NESTED object — the one reserved profile value that is
	// not a string, since it holds a default and a map of roles. Only when the profile
	// declares one, and lifted out of the options exactly as the reserved keys above are, so
	// it can never be mistaken for a provider option.
	WireSubagentsKey = "_subagents"
)

// ProfilesWireTable renders the resolved table as the object that travels in
// YOLO_PROFILES: profile name → {provider, <options in sorted order>}. Deterministic by
// construction — a Go map has no order, and this is an env var the jail parses — so an
// unchanged resolution yields byte-identical argv.
func ProfilesWireTable(resolved map[string]ResolvedProfile) *jsonx.OrderedMap {
	names := make([]string, 0, len(resolved))
	for name := range resolved {
		names = append(names, name)
	}
	sort.Strings(names)
	out := jsonx.NewOrderedMap()
	for _, name := range names {
		r := resolved[name]
		entry := jsonx.NewOrderedMap()
		entry.Set("provider", r.Provider)
		for _, key := range sortedMapKeys(r.Options) {
			entry.Set(key, r.Options[key])
		}
		// The via pair rides under RESERVED keys, beside the options in one flat object: a
		// provider option named "via" is legal vocabulary, so the plain spelling could
		// collide, and an older entrypoint reads an unknown key as one more option, which no
		// derive asks for (the skew is harmless).
		if r.Via != "" {
			entry.Set(WireViaKey, r.Via)
			if r.ViaBase != "" {
				entry.Set(WireViaBaseKey, r.ViaBase)
			}
		}
		// The switch rides a reserved key for via's reason; an older entrypoint reads it as one
		// more option no derive asks for, and its derives see the default, on.
		if r.EnforceModels != nil {
			entry.Set(WireEnforceModelsKey, strconv.FormatBool(*r.EnforceModels))
		}
		// The carrier rides reserved keys for via's reason. An older entrypoint reads them as
		// options no derive asks for, and carries nobody, as it did before the carrier existed.
		if r.Carrier != "" && len(r.Carried) > 0 {
			entry.Set(WireCarrierKey, r.Carrier)
			if r.CarrierBase != "" {
				entry.Set(WireCarrierBaseKey, r.CarrierBase)
			}
			entry.Set(WireCarriedKey, strings.Join(r.Carried, ","))
		}
		// The subagents declaration rides its reserved key as a nested object; an older
		// entrypoint skips a value that is not a string, which leaves it with the world
		// before the declaration (no ctx.subagents), as it has.
		if r.Subagents.Default != "" || len(r.Subagents.Roles) > 0 {
			entry.Set(WireSubagentsKey, subagentsWireValue(r.Subagents))
		}
		out.Set(name, entry)
	}
	return out
}

// subagentsWireValue renders a profile's `subagents` declaration as the nested object
// ProfilesWireTable carries under WireSubagentsKey. Deterministic (sortedMapKeys), and it
// omits a half the profile does not state, so the wire form names exactly what was declared.
func subagentsWireValue(s luahook.Subagents) *jsonx.OrderedMap {
	out := jsonx.NewOrderedMap()
	if s.Default != "" {
		out.Set("default", s.Default)
	}
	if len(s.Roles) > 0 {
		roles := jsonx.NewOrderedMap()
		for _, role := range sortedMapKeys(s.Roles) {
			roles.Set(role, s.Roles[role])
		}
		out.Set("roles", roles)
	}
	return out
}

// sortedOptionNames returns a declared-options map's keys sorted.
func sortedOptionNames(m map[string]packdecl.OptionDefault) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// DeclaresProfile reports whether any of packs ships a profile named name, the question a reader
// asks to learn whether a selected profile could live in a pack it could not read.
func DeclaresProfile(packs []*Pack, name string) bool {
	_, ok := packShippedProfiles(packs)[name]
	return ok
}
