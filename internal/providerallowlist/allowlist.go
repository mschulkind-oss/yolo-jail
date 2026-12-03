// Package providerallowlist computes the per-launch enforced model set for any host service
// whose pack env contributions declare `served_by` it (docs/reference/model-allowlist.md MA-D2..D4,
// MA-D7, MA-D13, MA-D15).
//
// Core names no cloud or provider brand here: the mapping from a service to the providers it
// serves comes strictly from the selected packs' `env` contributions carrying `served_by`.
package providerallowlist

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

// Version is the schema version of the private per-launch input file.
const Version = "yolo.provider-model-allowlist/1"

// ProducerName is the core-owned `host_daemon.launch_input` producer name (MA-D4).
const ProducerName = "provider-model-allowlist"

// oneMillionSuffix is Claude's [1m] client suffix, trimmed when comparing wire model IDs
// (matching internal/wirebridged/allowlist.go).
const oneMillionSuffix = "[1m]"

// LiftReason identifies the first active reach that lifted credential enforcement (MA-D3).
type LiftReason struct {
	Agent    string `json:"agent"`
	Profile  string `json:"profile"`
	Provider string `json:"provider"`
	// Reason is "enforce_models_off" or "not_narrowed".
	Reason string `json:"reason"`
}

// LaunchInput is the private per-launch JSON document written for a host service declaring
// `launch_input = "provider-model-allowlist"` (MA-D4).
type LaunchInput struct {
	Version  string `json:"version"`
	Service  string `json:"service"`
	Reached  bool   `json:"reached"`
	Enforced bool   `json:"enforced"`
	// Models is the sorted, deduplicated union of wire model IDs across every enforced reach.
	// When Enforced is true and Models is empty, the enforced set is empty (MA-D7: deny every model).
	Models []string `json:"models,omitempty"`
	// Region is the resolved region of the served provider(s), when declared.
	Region string `json:"region,omitempty"`
	// Providers lists the served provider names reached in this launch (sorted).
	Providers []string `json:"providers,omitempty"`
	// Sources names where the enforced model list came from for launch disclosure and `yolo check`
	// (e.g. "providers.bedrock's list", "pack company's only", "pack extra's add").
	Sources []string `json:"sources,omitempty"`
	// LiftedBy names the first agent/profile reach that lifted enforcement when Reached && !Enforced.
	LiftedBy *LiftReason `json:"lifted_by,omitempty"`
	// UnlistedBackgroundAgents names every selected agent reaching a served provider whose pack
	// declares `unlisted_background_models = true` (MA-D15).
	UnlistedBackgroundAgents []string `json:"unlisted_background_agents,omitempty"`
}

// Input holds the already-composed launch tables Compute reads.
type Input struct {
	Service       string
	Packs         []*packload.Pack
	Providers     *jsonx.OrderedMap
	UserProviders *jsonx.OrderedMap
	Resolved      map[string]packload.ResolvedProfile
	// ActiveSets maps agent name -> active profile names (primary first).
	ActiveSets map[string][]string
}

// Compute computes the LaunchInput for in.Service over the composed launch tables.
func Compute(in Input) *LaunchInput {
	out := &LaunchInput{
		Version: Version,
		Service: in.Service,
	}
	if in.Service == "" || in.Providers == nil || len(in.ActiveSets) == 0 {
		return out
	}

	servedPlatforms, servedProfiles := servedTargets(in.Packs, in.Service)
	if len(servedPlatforms) == 0 && len(servedProfiles) == 0 {
		return out
	}

	isServedProvider := func(provName, profileName string) bool {
		if servedProfiles[profileName] {
			return true
		}
		entry := providerEntry(in.Providers, provName)
		if entry == nil {
			return false
		}
		if pl, ok := entry.Get("platform"); ok {
			if s, _ := pl.(string); s != "" && servedPlatforms[s] {
				return true
			}
		}
		return false
	}

	agents := make([]string, 0, len(in.ActiveSets))
	for agent := range in.ActiveSets {
		agents = append(agents, agent)
	}
	sort.Strings(agents)

	reachedProviders := map[string]bool{}
	unlistedBG := map[string]bool{}
	unionIDs := map[string]bool{}
	sourcesSeen := map[string]bool{}
	var sources []string
	addSource := func(s string) {
		if s != "" && !sourcesSeen[s] {
			sourcesSeen[s] = true
			sources = append(sources, s)
		}
	}

	for _, agent := range agents {
		for _, profileName := range in.ActiveSets[agent] {
			if profileName == "" {
				continue
			}
			provName := packload.ProviderFor(in.Resolved, profileName)
			if provName == "" || !isServedProvider(provName, profileName) {
				continue
			}
			out.Reached = true
			reachedProviders[provName] = true
			if sendsUnlisted(in.Packs, agent) {
				unlistedBG[agent] = true
			}
			entry := providerEntry(in.Providers, provName)
			if out.Region == "" && entry != nil {
				if r, ok := entry.Get("region"); ok {
					if s, _ := r.(string); s != "" {
						out.Region = s
					}
				}
			}
			r := in.Resolved[profileName]
			if !packload.ModelsEnforced(r) {
				if out.LiftedBy == nil {
					out.LiftedBy = &LiftReason{
						Agent:    agent,
						Profile:  profileName,
						Provider: provName,
						Reason:   "enforce_models_off",
					}
				}
				continue
			}
			ids, narrowed := narrowedWireIDs(entry)
			if !narrowed {
				if out.LiftedBy == nil {
					out.LiftedBy = &LiftReason{
						Agent:    agent,
						Profile:  profileName,
						Provider: provName,
						Reason:   "not_narrowed",
					}
				}
				continue
			}
			for _, id := range ids {
				unionIDs[id] = true
			}
			for _, src := range providerListSources(provName, in.Packs, in.UserProviders) {
				addSource(src)
			}
		}
	}

	for p := range reachedProviders {
		out.Providers = append(out.Providers, p)
	}
	sort.Strings(out.Providers)

	for a := range unlistedBG {
		out.UnlistedBackgroundAgents = append(out.UnlistedBackgroundAgents, a)
	}
	sort.Strings(out.UnlistedBackgroundAgents)

	if out.Reached && out.LiftedBy == nil {
		out.Enforced = true
		for id := range unionIDs {
			out.Models = append(out.Models, id)
		}
		sort.Strings(out.Models)
		out.Sources = sources
	}
	return out
}

// ReadFile loads and validates a LaunchInput JSON file.
func ReadFile(path string) (*LaunchInput, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read provider model allowlist input: %w", err)
	}
	return Decode(data)
}

// Decode parses and validates a LaunchInput JSON payload.
func Decode(data []byte) (*LaunchInput, error) {
	var in LaunchInput
	if err := json.Unmarshal(data, &in); err != nil {
		return nil, fmt.Errorf("decode provider model allowlist input: %w", err)
	}
	if in.Version != Version {
		return nil, fmt.Errorf("unsupported provider model allowlist input version %q", in.Version)
	}
	return &in, nil
}

func servedTargets(packs []*packload.Pack, service string) (platforms, profiles map[string]bool) {
	platforms = map[string]bool{}
	profiles = map[string]bool{}
	for _, pk := range packs {
		if pk == nil || pk.Decl == nil {
			continue
		}
		for _, c := range pk.Decl.Contributes {
			if c.ServedBy != service {
				continue
			}
			if c.Platform != "" {
				platforms[c.Platform] = true
			}
			if c.Profile != "" {
				profiles[c.Profile] = true
			}
		}
	}
	return platforms, profiles
}

func sendsUnlisted(packs []*packload.Pack, agent string) bool {
	for _, pk := range packs {
		if pk != nil && pk.Decl != nil && pk.Decl.SendsUnlistedModels(agent) {
			return true
		}
	}
	return false
}

func providerEntry(providers *jsonx.OrderedMap, name string) *jsonx.OrderedMap {
	if providers == nil || name == "" {
		return nil
	}
	v, ok := providers.Get(name)
	if !ok {
		return nil
	}
	m, _ := v.(*jsonx.OrderedMap)
	return m
}

func narrowedWireIDs(entry *jsonx.OrderedMap) ([]string, bool) {
	if entry == nil {
		return nil, false
	}
	if v, _ := entry.Get(packload.ModelsOnlyKey); v != true {
		return nil, false
	}
	seen := map[string]bool{}
	var out []string
	if mv, _ := entry.Get("models"); mv != nil {
		if models, _ := mv.(*jsonx.OrderedMap); models != nil {
			for _, alias := range models.Keys() {
				raw, _ := models.Get(alias)
				s, _ := raw.(string)
				if id := strings.TrimSuffix(strings.TrimSpace(s), oneMillionSuffix); id != "" && !seen[id] {
					seen[id] = true
					out = append(out, id)
				}
			}
		}
	}
	sort.Strings(out)
	return out, true
}

func providerListSources(provName string, packs []*packload.Pack, userProviders *jsonx.OrderedMap) []string {
	var out []string
	if userProviders != nil {
		if raw, ok := userProviders.Get(provName); ok {
			if entry, ok := raw.(*jsonx.OrderedMap); ok {
				_, hasOnly := entry.Get(packload.ModelsOnlyKey)
				_, hasModels := entry.Get("models")
				if hasOnly || hasModels {
					out = append(out, "providers."+provName+"'s list")
				}
			}
		}
	}
	for _, pk := range packs {
		if pk == nil || pk.Decl == nil {
			continue
		}
		for _, c := range pk.Decl.ModelsContributions() {
			if c.Provider != provName {
				continue
			}
			if len(c.Only) > 0 {
				out = append(out, "pack "+pk.Name+"'s only")
			}
			if len(c.Add) > 0 {
				out = append(out, "pack "+pk.Name+"'s add")
			}
		}
	}
	if len(out) == 0 {
		out = append(out, "providers."+provName+"'s list")
	}
	return out
}
