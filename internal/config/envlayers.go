package config

import (
	"fmt"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/setup"
)

// envBlock is a declared block, not a resolved target. Walking all blocks validates
// and fences inactive paths without opening any of their files.
type envBlock struct {
	table *jsonx.OrderedMap
	key   string
	node  *srcNode
}

func envBlocks(env *jsonx.OrderedMap, key string, node *srcNode) []envBlock {
	if env == nil {
		return nil
	}
	if raw, present := env.Get("layers"); present {
		var out []envBlock
		layers, _ := asList(raw)
		for i, raw := range layers {
			if layer, ok := asMap(raw); ok {
				out = append(out, envLayerBlocks(layer, fmt.Sprintf("%s.layers[%d]", key, i), node.key("layers").elem(i))...)
			}
		}
		return out
	}
	return envLayerBlocks(env, key, node)
}

func envLayerBlocks(env *jsonx.OrderedMap, key string, node *srcNode) []envBlock {
	out := []envBlock{{env, key, node}}
	for _, scope := range []string{"container", "guest", "host"} {
		if block, ok := asMap(getOr(env, scope, nil)); ok {
			out = append(out, envBlock{block, key + "." + scope, node.key(scope)})
		}
	}
	if targets, ok := asMap(getOr(env, "for", nil)); ok {
		for _, name := range targets.Keys() {
			if block, ok := asMap(getOr(targets, name, nil)); ok {
				out = append(out, envBlock{block, key + ".for." + name, node.key("for").key(name)})
			}
		}
	}
	return out
}

func hasEnvBlock(cfg *jsonx.OrderedMap) bool {
	_, present := cfg.Get("env")
	return present
}

// mergeEnvironmentLayers separates ordered env operations from the generic map/list
// merge. The serialized layers are the ownership record: flattening loses precedence.
func mergeEnvironmentLayers(base, over *jsonx.OrderedMap, bn, on *srcNode, clearEmptyLists, crossScope bool, merge func(*jsonx.OrderedMap, *jsonx.OrderedMap, *srcNode, *srcNode) (*jsonx.OrderedMap, *srcNode)) (*jsonx.OrderedMap, *srcNode) {
	if env, ok := envTable(base); ok && invalidEnvLayerGrammar(env) {
		return merge(base, over, bn, on)
	}
	if env, ok := envTable(over); ok && invalidEnvLayerGrammar(env) {
		return merge(base, over, bn, on)
	}
	b, o := shallowCopyMap(base), shallowCopyMap(over)
	var layers []any
	var elems []*srcNode
	appendConfig := func(cfg *jsonx.OrderedMap, node *srcNode) {
		env, ok := envTable(cfg)
		if !ok {
			return
		}
		if raw, ok := env.Get("layers"); ok {
			if list, ok := asList(raw); ok {
				for i, v := range list {
					layers = append(layers, jsonx.DeepCopy(v))
					elems = append(elems, node.key("env").key("layers").elem(i))
				}
				return
			}
		}
		layers = append(layers, jsonx.DeepCopyMap(env))
		elems = append(elems, node.key("env"))
	}
	appendConfig(base, bn)
	if env, ok := envTable(over); ok && clearEmptyLists && !crossScope {
		if raw, present := env.Get("layers"); present {
			if list, ok := asList(raw); ok && len(list) == 0 {
				layers = nil
				elems = nil
			}
		}
	}
	baseCount := len(layers)
	appendConfig(over, on)
	// An empty/null list resets that list at its declared scope, not assignments
	// elsewhere. Keep operations symbolic; never inspect dotenv contents here.
	for i, raw := range layers {
		if i < baseCount {
			continue
		}
		layer, ok := asMap(raw)
		if !ok {
			continue
		}
		for _, block := range envLayerBlocks(layer, "env", nil) {
			for _, field := range []string{"sources", "files", "unset"} {
				v, present := block.table.Get(field)
				list, isList := asList(v)
				if !present || (v != nil && (!clearEmptyLists || !isList || len(list) != 0)) {
					continue
				}
				for j := 0; j < i; j++ {
					if v != nil && crossScope && j < baseCount {
						continue
					}
					prior, _ := asMap(layers[j])
					for _, p := range envLayerBlocks(prior, "env", nil) {
						if p.key == block.key {
							p.table.Delete(field)
							if field == "sources" || field == "files" {
								p.table.Delete("sources")
								p.table.Delete("files")
							}
						}
					}
				}
			}
			if sec, ok := asMap(getOr(block.table, "secrets", nil)); ok {
				v, present := sec.Get("files")
				list, isList := asList(v)
				if present && (v == nil || clearEmptyLists && isList && len(list) == 0) {
					for j := 0; j < i; j++ {
						if v != nil && crossScope && j < baseCount {
							continue
						}
						prior, _ := asMap(layers[j])
						for _, p := range envLayerBlocks(prior, "env", nil) {
							if p.key == block.key {
								if s, ok := asMap(getOr(p.table, "secrets", nil)); ok {
									s.Delete("files")
								}
							}
						}
					}
				}
			}
		}
	}
	b.Delete("env")
	o.Delete("env")
	result, node := merge(b, o, bn, on)
	// A null/scalar override must remain visible to validation, not disappear.
	if v, present := over.Get("env"); present {
		if _, ok := asMap(v); !ok {
			result.Set("env", v)
			if node != nil {
				node.keys["env"] = on.key("env")
			}
			return result, node
		}
	}
	env := jsonx.NewOrderedMap()
	env.Set("layers", layers)
	result.Set("env", env)
	if node != nil {
		node.keys["env"] = &srcNode{writers: concatWriters(bn.key("env").writerList(), on.key("env").writerList()), keys: map[string]*srcNode{"layers": {elems: elems}}}
	}
	return result, node
}

func selectedEnvEntries(cfg *jsonx.OrderedMap, selected setup.Setup) []envEntry {
	var out []envEntry
	for _, v := range getListOrNilFalsy(cfg, "env_sources") {
		out = append(out, envEntry{key: "env_sources", value: v})
	}
	for _, block := range selectedEnvBlocks(cfg, selected) {
		wrapper := jsonx.NewOrderedMap()
		wrapper.Set("env", block.table)
		for _, e := range plainEnvEntries(wrapper) {
			e.key = block.key + e.key[len("env"):]
			out = append(out, e)
		}
	}
	return out
}

func selectedEnvBlocks(cfg *jsonx.OrderedMap, selected setup.Setup) []envBlock {
	var out []envBlock
	env, ok := envTable(cfg)
	if !ok {
		return out
	}
	layers := []any{env}
	prefixes := []string{"env"}
	if raw, present := env.Get("layers"); present {
		layers, _ = asList(raw)
		prefixes = nil
		for i := range layers {
			prefixes = append(prefixes, fmt.Sprintf("env.layers[%d]", i))
		}
	}
	class := ""
	switch selected.Kind() {
	case setup.KindJail:
		class = "container"
	case setup.KindGuest:
		class = "guest"
	case setup.KindHost:
		class = "host"
	}
	for i, raw := range layers {
		layer, ok := asMap(raw)
		if !ok {
			continue
		}
		blocks := []envBlock{{layer, prefixes[i], nil}}
		if class != "" {
			if b, ok := asMap(getOr(layer, class, nil)); ok {
				blocks = append(blocks, envBlock{b, prefixes[i] + "." + class, nil})
			}
		}
		if targets, ok := asMap(getOr(layer, "for", nil)); ok {
			names := []string{string(selected.Confinement)}
			if selected.Name != names[0] {
				names = append(names, selected.Name)
			}
			for _, name := range names {
				if name != "" {
					if b, ok := asMap(getOr(targets, name, nil)); ok {
						blocks = append(blocks, envBlock{b, prefixes[i] + ".for." + name, nil})
					}
				}
			}
		}
		out = append(out, blocks...)
	}
	return out
}

// FilterEnvSourceFiles narrows file entries at every scope without reading them.
// Inline operations, order and input ownership are unchanged.
func FilterEnvSourceFiles(cfg *jsonx.OrderedMap, keep func(key, path string) bool) *jsonx.OrderedMap {
	out := jsonx.DeepCopyMap(cfg)
	filter := func(table *jsonx.OrderedMap, key, label string) {
		raw, present := table.Get(key)
		if !present {
			return
		}
		list, ok := asList(raw)
		if !ok {
			return
		}
		kept := make([]any, 0, len(list))
		for _, v := range list {
			if path, ok := asStr(v); ok && !keep(label, path) {
				continue
			}
			kept = append(kept, v)
		}
		table.Set(key, kept)
	}
	filter(out, "env_sources", "env_sources")
	env, _ := envTable(out)
	for _, block := range envBlocks(env, "env", nil) {
		for _, key := range []string{"sources", "files"} {
			filter(block.table, key, block.key+"."+key)
		}
		if sec, ok := asMap(getOr(block.table, "secrets", nil)); ok {
			filter(sec, "files", block.key+".secrets.files")
		}
	}
	return out
}

// declaredEnvEntries is a static census, never a hydration plan: sealing and path
// fences must conservatively inspect inactive declarations without opening files.
func declaredEnvEntries(cfg *jsonx.OrderedMap) []envEntry {
	var out []envEntry
	for _, v := range getListOrNilFalsy(cfg, "env_sources") {
		out = append(out, envEntry{key: "env_sources", value: v})
	}
	env, _ := envTable(cfg)
	for _, block := range envBlocks(env, "env", nil) {
		wrapper := jsonx.NewOrderedMap()
		wrapper.Set("env", block.table)
		out = append(out, plainEnvEntries(wrapper)...)
	}
	return out
}

// DeclaredEnvNames lists inline names at every scope, including private names and
// removals. It is for conservative runtime-identity checks, not env delivery.
func DeclaredEnvNames(cfg *jsonx.OrderedMap) []string {
	var names []string
	seen := map[string]bool{}
	for _, e := range declaredEnvEntries(cfg) {
		if values, ok := asMap(e.value); ok {
			for _, name := range values.Keys() {
				if !seen[name] {
					seen[name] = true
					names = append(names, name)
				}
			}
		}
	}
	return names
}

func invalidEnvLayerGrammar(env *jsonx.OrderedMap) bool {
	raw, present := env.Get("layers")
	if !present {
		return false
	}
	if env.Len() != 1 {
		return true
	}
	layers, ok := asList(raw)
	if !ok {
		return false
	}
	for _, raw := range layers {
		if layer, ok := asMap(raw); ok {
			if _, recursive := layer.Get("layers"); recursive {
				return true
			}
		}
	}
	return false
}
