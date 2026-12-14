package config

import (
	"github.com/mschulkind-oss/yolo-jail/internal/configdoc"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
)

// DiagnosticConfigView restores native env declaration paths for read-only queries.
// It never resolves a setup or opens dotenv files. The view is not a hydration plan:
// cross-selector precedence and file assignments remain in the canonical layers.
// Whole env and explicit env.layers queries keep the actual serialized structure.
// Neither values nor source nodes in the input are changed.
func DiagnosticConfigView(cfg *jsonx.OrderedMap, sources *Sources, steps []configdoc.Step) (*jsonx.OrderedMap, *Sources, bool) {
	if cfg == nil || len(steps) < 2 || steps[0].IsIndex || steps[0].Key != "env" || steps[1].IsIndex || steps[1].Key == "layers" {
		return cfg, sources, false
	}
	env, ok := envTable(cfg)
	if !ok {
		return cfg, sources, false
	}
	raw, present := env.Get("layers")
	if !present {
		return cfg, sources, false
	}
	layers, ok := asList(raw)
	if !ok {
		return cfg, sources, false
	}
	view := jsonx.NewOrderedMap()
	var node *srcNode
	for i, raw := range layers {
		layer, ok := asMap(raw)
		if !ok {
			continue
		}
		view, node = mergeEnvDeclarations(view, layer, node, sources.node().key("env").key("layers").elem(i))
	}
	out := shallowCopyMap(cfg)
	out.Set("env", view)
	root := cloneSourceNode(sources.node())
	if root != nil {
		root.keys = cloneSourceKeys(root.keys)
		if root.keys == nil {
			root.keys = map[string]*srcNode{}
		}
		root.keys["env"] = node
	}
	return out, sourcesOf(root), true
}

// mergeEnvDeclarations folds only declarations at the same native path. Lists
// concatenate so repeated symbolic operations stay visible. Reset values were
// already applied by config composition; their original source nodes remain useful
// for explaining an empty list even when earlier list values were removed.
func mergeEnvDeclarations(base, over *jsonx.OrderedMap, bn, on *srcNode) (*jsonx.OrderedMap, *srcNode) {
	out := shallowCopyMap(base)
	track := bn != nil || on != nil
	var node *srcNode
	if track {
		node = &srcNode{writers: concatWriters(bn.writerList(), on.writerList()), keys: map[string]*srcNode{}}
		if bn != nil {
			node.keys = cloneSourceKeys(bn.keys)
			if node.keys == nil {
				node.keys = map[string]*srcNode{}
			}
		}
	}
	if track && on != nil {
		for key, source := range on.keys {
			if _, present := over.Get(key); !present {
				node.keys[key] = replacedBy(bn.key(key), source)
			}
		}
	}
	for _, key := range over.Keys() {
		value, _ := over.Get(key)
		existing, present := out.Get(key)
		prior := bn.key(key)
		next := on.key(key)
		if bm, ok := asMap(existing); ok {
			if om, ok := asMap(value); ok {
				merged, source := mergeEnvDeclarations(bm, om, prior, next)
				out.Set(key, merged)
				if track {
					node.keys[key] = source
				}
				continue
			}
		}
		if bl, ok := asList(existing); ok {
			if ol, ok := asList(value); ok {
				merged := append(append([]any(nil), bl...), ol...)
				if merged == nil {
					merged = []any{}
				}
				out.Set(key, merged)
				if track {
					source := &srcNode{writers: concatWriters(prior.writerList(), next.writerList())}
					for i := range bl {
						source.elems = append(source.elems, prior.elem(i))
					}
					for i := range ol {
						source.elems = append(source.elems, next.elem(i))
					}
					node.keys[key] = source
				}
				continue
			}
		}
		out.Set(key, jsonx.DeepCopy(value))
		if track {
			if present || prior != nil {
				node.keys[key] = replacedBy(prior, next)
			} else {
				node.keys[key] = next
			}
		}
	}
	return out, node
}
