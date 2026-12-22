package config

import "github.com/mschulkind-oss/yolo-jail/internal/jsonx"

// PackPolicyDecision reads the shared boolean policy: whether the governing packs are allowed.
// packs are in precedence order (for a tree, its owning agent pack, then its contributing pack):
// the first one with a valid entry of its own decides, then "*", then the open default (true).
// A non-boolean value is not a setting, so it is treated as absent; validation refuses such values.
// This is the common reader for host_floor, agent_updates and workspace_packs; see
// docs/reference/host-agent-environment.md and docs/reference/program-delivery/evergreen-and-updates.md.
// Moving the read here lets configuration validation use the production rule
// without importing entrypoint, which already depends on config.
func PackPolicyDecision(wire string, packs ...string) bool {
	if wire == "" {
		return true
	}
	decoded, err := jsonx.Decode([]byte(wire))
	if err != nil {
		return true
	}
	if m, ok := decoded.(*jsonx.OrderedMap); ok {
		for _, key := range append(append([]string(nil), packs...), "*") {
			if key == "" {
				continue
			}
			if v, present := m.Get(key); present {
				if allowed, ok := packPolicyBool(v); ok {
					return allowed
				}
			}
		}
		return true
	}
	if allowed, ok := packPolicyBool(decoded); ok {
		return allowed
	}
	// A shape nobody ruled on — a list, a number, a string. The host validator refuses it;
	// if one reaches here the launch has already been reported on, and freezing every agent
	// over it would be the wrong direction to fail in.
	return true
}

// packPolicyBool reads one value, reporting whether it is a boolean setting at all. Anything
// else (null, a number, a string) is not, so a map entry holding it is treated as absent and
// "*" still applies.
func packPolicyBool(v any) (allowed bool, ok bool) {
	t, isBool := v.(bool)
	return t, isBool
}
