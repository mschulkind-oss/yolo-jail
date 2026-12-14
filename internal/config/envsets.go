package config

import (
	"os"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/setup"
)

// EnvPlace is where one hydrated value was set: which set declared it, the config key that
// spelled the entry, and, for a dotenv file, the entry as the loader left it (a `~` entry stays
// `~`, a relative one arrives anchored beside its declaring file). It is what a refusal or a line
// prints to tell the user which file or table to look at (docs/reference/providers.md#SEP-D7); it
// never carries a value.
type EnvPlace struct {
	// Private is the set bit of this place (docs/reference/providers.md#SE-D1): true when
	// `[env.secrets]` declared it.
	Private bool
	// Key is the config key that spelled the entry: "env_sources", "env.sources", "env.files",
	// "env.set", "env.secrets.files" or "env.secrets.set".
	Key string
	// Entry is the dotenv entry as the loader left it; "" for an inline table.
	Entry string
}

// HydratedEnv is what a launch read out of the config's dotenv files and inline tables, with
// the one fact the merge used to drop: which set declared each value
// (docs/reference/providers.md#SE-D1). It replaces the nil-encoded map a launch carried before
// (docs/reference/providers.md#SEP-D1): one ordered value map holding both sets in hydration
// order, the set bit per name, the removals, and per name the places that set its winning value.
//
// The set bit lives in this value, not beside it, because a launch re-composes its channel from
// the hydration it already holds (an attach rekey, the pack-skew path, the grant recomposition):
// a bit carried anywhere else is silently lost there, and every secret becomes public.
//
// A name set in both sets holds the PRIVATE copy in Values, and Places lists the public place
// then the private one; BothSets names it so the caller can refuse (SE-D2).
//
// Every method answers on a nil receiver as an empty hydration.
type HydratedEnv struct {
	values   *jsonx.OrderedMap
	public   map[string]bool
	private  map[string]bool
	pubPlace map[string]EnvPlace
	prvPlace map[string]EnvPlace
	removals []string
}

// NewHydratedEnv returns an empty hydration, for callers (and tests) that build one by hand.
func NewHydratedEnv() *HydratedEnv {
	return &HydratedEnv{
		values:   jsonx.NewOrderedMap(),
		public:   map[string]bool{},
		private:  map[string]bool{},
		pubPlace: map[string]EnvPlace{},
		prvPlace: map[string]EnvPlace{},
	}
}

func (h *HydratedEnv) dropRemoval(name string) {
	for i, r := range h.removals {
		if r == name {
			h.removals = append(h.removals[:i:i], h.removals[i+1:]...)
			return
		}
	}
}

// SetPublic records name as set by the public set at place. A name the private set also holds
// keeps the private copy as its value (SEP-D1); the public place is still recorded.
func (h *HydratedEnv) SetPublic(name, value string, place EnvPlace) {
	place.Private = false
	h.public[name] = true
	h.pubPlace[name] = place
	h.dropRemoval(name)
	if !h.private[name] {
		h.values.Set(name, value)
	}
}

// SetPrivate records name as set by the private set at place; its value wins over a public copy.
func (h *HydratedEnv) SetPrivate(name, value string, place EnvPlace) {
	place.Private = true
	h.private[name] = true
	h.prvPlace[name] = place
	h.dropRemoval(name)
	h.values.Set(name, value)
}

// Remove takes name out of both sets and records it as a removal (SE-D4, SEP-D2).
func (h *HydratedEnv) Remove(name string) {
	delete(h.public, name)
	delete(h.private, name)
	delete(h.pubPlace, name)
	delete(h.prvPlace, name)
	h.values.Delete(name)
	for _, r := range h.removals {
		if r == name {
			return
		}
	}
	h.removals = append(h.removals, name)
}

// Values is every assignment, both sets, in hydration order; never a nil value. The caller must
// not mutate it.
func (h *HydratedEnv) Values() *jsonx.OrderedMap {
	if h == nil || h.values == nil {
		return jsonx.NewOrderedMap()
	}
	return h.values
}

// PublicValues is the public set's assignments alone, in hydration order: what every process may
// receive from config (docs/reference/providers.md#the-two-env-sets-public-and-private row 1, before a provider's claim narrows it).
func (h *HydratedEnv) PublicValues() *jsonx.OrderedMap {
	out := jsonx.NewOrderedMap()
	if h == nil {
		return out
	}
	for _, k := range h.values.Keys() {
		if h.private[k] {
			continue
		}
		v, _ := h.values.Get(k)
		out.Set(k, v)
	}
	return out
}

// IsPrivate reports whether the private set holds name.
func (h *HydratedEnv) IsPrivate(name string) bool {
	return h != nil && h.private[name]
}

// Private is the set bit for every private name, as a copy; nil on a nil receiver.
func (h *HydratedEnv) Private() map[string]bool {
	if h == nil {
		return nil
	}
	out := make(map[string]bool, len(h.private))
	for k, v := range h.private {
		if v {
			out[k] = true
		}
	}
	return out
}

// Removals is the names the config removes, in order: each `[env] unset` name and each legacy
// inline null no later entry cancelled.
func (h *HydratedEnv) Removals() []string {
	if h == nil {
		return nil
	}
	return append([]string(nil), h.removals...)
}

// Places is where name's winning value was set: one place, or two for a name in both sets (the
// public place first).
func (h *HydratedEnv) Places(name string) []EnvPlace {
	if h == nil {
		return nil
	}
	var out []EnvPlace
	if h.public[name] {
		out = append(out, h.pubPlace[name])
	}
	if h.private[name] {
		out = append(out, h.prvPlace[name])
	}
	return out
}

// BothSets names every name holding a value in both sets after removals, in hydration order
// (SEP-D3): the both-sets refusal's input (SE-D2).
func (h *HydratedEnv) BothSets() []string {
	if h == nil {
		return nil
	}
	var out []string
	for _, k := range h.values.Keys() {
		if h.public[k] && h.private[k] {
			out = append(out, k)
		}
	}
	return out
}

// ResolveEnv is the compatibility reader for unscoped operations. Production
// launch consumers pass their resolved setup to ResolveEnvForSetup.
func ResolveEnv(workspace string, cfg *jsonx.OrderedMap, warn Warn) *HydratedEnv {
	return ResolveEnvForSetup(workspace, cfg, setup.Setup{}, warn)
}

// ResolveEnvForSetup hydrates active blocks in layer order, then unscoped, class,
// confinement and exact-setup order within each layer. Removals affect both sets;
// later assignments cancel removals. Inactive files are never opened.
func ResolveEnvForSetup(workspace string, cfg *jsonx.OrderedMap, selected setup.Setup, warn Warn) *HydratedEnv {
	if warn == nil {
		warn = func(string) {}
	}
	h := NewHydratedEnv()
	for _, e := range selectedEnvEntries(cfg, selected) {
		place := EnvPlace{Private: e.private, Key: e.key}
		values, inline := asMap(e.value)
		if !inline {
			path, ok := asStr(e.value)
			if !ok {
				continue
			}
			place.Entry = path
			resolved := ResolveEnvSourcePath(path, workspace)
			data, err := os.ReadFile(resolved)
			if err != nil {
				if os.IsNotExist(err) {
					warn("dotenv file not found, skipping: " + path + " (resolved to " + resolved + ")")
				} else {
					warn("dotenv file unreadable, skipping: " + path + ": " + err.Error())
				}
				continue
			}
			values = ParseDotenv(string(data))
		}
		for _, name := range values.Keys() {
			value, _ := values.Get(name)
			if value == nil {
				if !e.private {
					h.Remove(name)
				}
				continue
			}
			v, ok := asStr(value)
			if !ok {
				continue
			}
			if e.private {
				h.SetPrivate(name, v, place)
			} else {
				h.SetPublic(name, v, place)
			}
		}
	}
	return h
}
