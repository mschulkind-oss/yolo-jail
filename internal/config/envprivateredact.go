package config

// envprivateredact.go redacts the values of the private env set's inline table, [env.secrets]
// set, wherever a copy of the merged config is written or printed outside the launch itself
// (docs/reference/providers.md#the-two-env-sets-public-and-private: a private value reaches only the agents that claim it, and
// never a file or a line a jail or a log reader can see). Names stay, so a reader still sees
// which names the private set holds; values never do.

import (
	"github.com/mschulkind-oss/yolo-jail/internal/configdoc"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
)

// RedactedEnvValue stands in for a private inline value.
const RedactedEnvValue = "<redacted>"

// RedactPrivateEnvValues replaces every private inline value in unscoped and scoped
// env blocks. The input is unchanged; inactive scoped secrets are private too.
func RedactPrivateEnvValues(cfg *jsonx.OrderedMap) *jsonx.OrderedMap {
	if cfg == nil || len(privateEnvSets(cfg)) == 0 {
		return cfg
	}
	out := jsonx.DeepCopyMap(cfg)
	for _, set := range privateEnvSets(out) {
		for _, k := range set.Keys() {
			set.Set(k, RedactedEnvValue)
		}
	}
	return out
}

func privateEnvSets(cfg *jsonx.OrderedMap) []*jsonx.OrderedMap {
	env, _ := envTable(cfg)
	if env == nil {
		return nil
	}
	var sets []*jsonx.OrderedMap
	collect := func(block *jsonx.OrderedMap) {
		if block == nil {
			return
		}
		secrets, _ := asMap(getOr(block, "secrets", nil))
		if secrets == nil {
			return
		}
		if set, ok := asMap(getOr(secrets, "set", nil)); ok && set.Len() > 0 {
			sets = append(sets, set)
		}
	}
	for _, block := range envBlocks(env, "env", nil) {
		collect(block.table)
	}
	return sets
}

// RedactPrivateEnvSnapshot is the canonical snapshot text of a config with its private inline
// values redacted. Text that is not a JSON object is returned unchanged.
func RedactPrivateEnvSnapshot(text string) string {
	v, err := jsonx.Decode([]byte(text))
	m, ok := v.(*jsonx.OrderedMap)
	if err != nil || !ok {
		return text
	}
	if len(privateEnvSets(m)) == 0 {
		return text
	}
	out, err := SnapshotJSON(RedactPrivateEnvValues(m))
	if err != nil {
		return text
	}
	return out
}

// RedactPrivateEnvAt is value, found at the config path steps, with anything under
// a private env set replaced by RedactedEnvValue, whether scoped or unscoped. A table
// above a private set is redacted recursively.
func RedactPrivateEnvAt(steps []configdoc.Step, value any) any {
	// Identify only the bounded env grammar, not arbitrary public keys called secrets.
	i := 0
	if len(steps) > 0 && steps[0].Key == "env" {
		i = 1
		if len(steps) > i && steps[i].Key == "layers" {
			if len(steps) > i+1 && steps[i+1].IsIndex {
				i += 2
			} else {
				i = -1
			}
		}
		if i >= 0 && len(steps) > i {
			switch steps[i].Key {
			case "container", "guest", "host":
				i++
			case "for":
				i += 2
			}
		}
		if i >= 0 && len(steps) > i+2 && steps[i].Key == "secrets" && steps[i+1].Key == "set" {
			return RedactedEnvValue
		}
	}
	var wrap func(int) any
	wrap = func(i int) any {
		if i == len(steps) {
			return value
		}
		step := steps[i]
		if step.IsIndex {
			list := make([]any, step.Index+1)
			list[step.Index] = wrap(i + 1)
			return list
		}
		m := jsonx.NewOrderedMap()
		m.Set(step.Key, wrap(i+1))
		return m
	}
	if len(steps) == 0 {
		if m, ok := asMap(value); ok {
			return RedactPrivateEnvValues(m)
		}
		return value
	}
	root, ok := asMap(wrap(0))
	if !ok {
		return value
	}
	var got any = RedactPrivateEnvValues(root)
	for _, step := range steps {
		if step.IsIndex {
			list, ok := asList(got)
			if !ok || step.Index >= len(list) {
				return value
			}
			got = list[step.Index]
		} else {
			m, ok := asMap(got)
			if !ok {
				return value
			}
			got, _ = m.Get(step.Key)
		}
	}
	return got
}
