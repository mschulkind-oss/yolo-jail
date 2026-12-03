package packdecl

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonptr"
)

// HookWorkspaceVerdict is the workspace-scope admission verdict for one hook in KnownHooks
// (docs/reference/workspace-packs.md WP-D1, "Per-kind and per-instance verdicts"). Its zero value
// is Admitted=false (refused), so any hook added to KnownHooks later defaults to refused until its
// author argues an admission.
type HookWorkspaceVerdict struct {
	Admitted bool
	Reason   string
}

var hookWorkspaceVerdicts = map[string]HookWorkspaceVerdict{
	"per_jail_history": {
		Admitted: true,
		Reason:   "keeps command history inside this workspace's jail",
	},
	"unshare_directory": {
		Admitted: true,
		Reason:   "keeps a directory isolated inside this workspace's jail",
	},
	HookBootCheck: {
		Admitted: true,
		Reason:   "runs a pack-delivered script inside the jail once at boot",
	},
	"shared_credentials": {
		Admitted: false,
		Reason:   "writes a machine-wide credential store every other workspace reads",
	},
	"shared_directory": {
		Admitted: false,
		Reason:   "writes a machine-wide directory every other workspace reads",
	},
}

// HookWorkspaceVerdictOf returns the workspace verdict for a hook name. An unknown hook returns
// the zero value (Admitted=false, refused).
func HookWorkspaceVerdictOf(hook string) HookWorkspaceVerdict {
	if v, ok := hookWorkspaceVerdicts[hook]; ok {
		return v
	}
	return HookWorkspaceVerdict{
		Admitted: false,
		Reason:   "hook has no workspace admission verdict (defaults to refused)",
	}
}

// WorkspaceProblem is one reason a pack manifest cannot be selected at workspace scope.
type WorkspaceProblem struct {
	// What names the refused kind, hook, or pack-level field (e.g. `kind "loophole"`,
	// `state (scope "machine")`, `host_keychain_env`).
	What string
	// Reason explains why it is refused at workspace scope.
	Reason string
}

func (p WorkspaceProblem) String() string {
	if p.Reason == "" {
		return p.What
	}
	return p.What + ": " + p.Reason
}

// ProviderKeyIndex indexes all credential-steering provider keys and env vars declared by a set
// of manifests, so CheckWorkspaceAdmission can refuse any workspace-selected pack that writes one
// (docs/reference/workspace-packs.md, "Per-instance and pack-level checks" check 5).
type ProviderKeyIndex struct {
	bySurface map[string][]string // surface -> sorted unique RFC 6901 JSON pointers
	envVars   map[string]bool     // env var names from ProviderEnv
}

// BuildProviderKeyIndex builds a ProviderKeyIndex from the given manifests.
func BuildProviderKeyIndex(manifests []*Manifest) *ProviderKeyIndex {
	idx := &ProviderKeyIndex{
		bySurface: map[string][]string{},
		envVars:   map[string]bool{},
	}
	seenPtr := map[string]map[string]bool{}
	for _, m := range manifests {
		if m == nil {
			continue
		}
		seenBin := map[string]bool{}
		for _, c := range m.Contributions() {
			if !c.Provides() || seenBin[c.Bin] {
				continue
			}
			seenBin[c.Bin] = true
			for _, pk := range m.ProviderKeys(c.Bin) {
				if pk.Surface == "" || pk.Pointer == "" {
					continue
				}
				if seenPtr[pk.Surface] == nil {
					seenPtr[pk.Surface] = map[string]bool{}
				}
				if !seenPtr[pk.Surface][pk.Pointer] {
					seenPtr[pk.Surface][pk.Pointer] = true
					idx.bySurface[pk.Surface] = append(idx.bySurface[pk.Surface], pk.Pointer)
				}
				if steps, err := jsonptr.Parse(pk.Pointer); err == nil && len(steps) == 2 && steps[0] == "env" && steps[1] != "" {
					idx.envVars[steps[1]] = true
				}
			}
			for _, ev := range m.ProviderEnv(c.Bin) {
				if ev.Name != "" {
					idx.envVars[ev.Name] = true
				}
			}
		}
	}
	for s := range idx.bySurface {
		sort.Strings(idx.bySurface[s])
	}
	return idx
}

// CheckWorkspaceAdmission evaluates m against WP-D1's per-kind, per-instance, and pack-level
// workspace rules (docs/reference/workspace-packs.md, "Per-kind and per-instance verdicts"). An
// empty slice means the manifest is admitted at workspace scope. pk may be nil when no selected
// pack declares provider_keys.
func CheckWorkspaceAdmission(m *Manifest, pk *ProviderKeyIndex) []WorkspaceProblem {
	if m == nil {
		return nil
	}
	var problems []WorkspaceProblem
	seen := map[string]bool{}
	add := func(what, reason string) {
		p := WorkspaceProblem{What: what, Reason: reason}
		key := p.String()
		if seen[key] {
			return
		}
		seen[key] = true
		problems = append(problems, p)
	}

	// Check 7: pack-level host_keychain_env.
	if len(m.HostKeychainEnvByBin) > 0 {
		add("host_keychain_env", "reads an item from the host macOS Keychain into the sandbox environment")
	}

	// Per-contribution kind & instance checks.
	for _, c := range m.Contributions() {
		fp, known := FootprintOf(c.Kind)
		if !known {
			add(fmt.Sprintf("kind %q", c.Kind), "unknown kind (defaults to refused)")
			continue
		}
		if !fp.WorkspaceAdmitted {
			reason := fp.WorkspaceReason
			if reason == "" {
				reason = "refused at workspace scope"
			}
			add(fmt.Sprintf("kind %q", c.Kind), reason)
			continue
		}
		switch c.Kind {
		case KindState:
			// Check 1: workspace scope only ("" defaults to workspace).
			if c.Scope != "" && c.Scope != "workspace" {
				add(fmt.Sprintf("state %q (scope %q)", c.At, c.Scope), "machine-scope state crosses workspaces")
			}
		case KindHook:
			// Check 2: hook must be explicitly admitted.
			hv := HookWorkspaceVerdictOf(c.Hook)
			if !hv.Admitted {
				add(fmt.Sprintf("hook %q", c.Hook), hv.Reason)
			}
		case KindProgram:
			// Check 3: via = "brew" is refused (PT-D10, WP-D1).
			if c.Via == ViaBrew {
				add(fmt.Sprintf("program %q (via %q)", c.Bin, c.Via), "makes the host run brew")
			}
		case KindService:
			// Check 4: host_daemon is refused.
			if c.HostDaemon != nil {
				add(fmt.Sprintf("service %q (host_daemon)", c.Name), "spawns a host process outside the sandbox")
			}
		case KindFiles:
			// Check 6: patched extension is refused.
			if c.IsPatchedExtension() {
				add(fmt.Sprintf("files %q (patched extension)", c.At), "puts a host-driven fetch and build into the launch")
			}
		case KindEnv:
			// Check 5 (env): refuse writing a provider_keys env var.
			if pk != nil && len(pk.envVars) > 0 {
				var vars []string
				for k := range c.Vars {
					if pk.envVars[k] {
						vars = append(vars, k)
					}
				}
				sort.Strings(vars)
				for _, k := range vars {
					add(fmt.Sprintf("env %q", k), "sets a credential-steering provider_keys variable")
				}
			}
		case KindConfig:
			// Check 5 (config): refuse writing a provider_keys pointer in surface defaults/managed/seed.
			if pk != nil && len(c.Raw) > 0 {
				checkConfigSurfaceProviderKeys(c.Raw, pk, add)
			}
		case KindConfigOverlay:
			// Check 5 (config-overlay): refuse writing a provider_keys pointer on target surface.
			if pk != nil && len(c.Raw) > 0 {
				checkRawJSONProviderKeys("config-overlay", c.Surface, c.Raw, pk, add)
			}
		case KindConfigList:
			// Check 5 (config-list): refuse targeting a provider_keys pointer on target surface.
			if pk != nil && c.Surface != "" && c.Path != "" {
				for _, ptr := range pk.bySurface[c.Surface] {
					if pointersOverlap(c.Path, ptr) {
						add(fmt.Sprintf("config-list %s %s", c.Surface, c.Path),
							fmt.Sprintf("writes credential-steering provider_keys pointer %s", ptr))
					}
				}
			}
		case KindAutonomy:
			// Check 5 (autonomy): refuse posture config or posture list writing a provider_keys pointer.
			if pk != nil {
				for _, half := range []struct {
					name string
					p    *AutonomyPosture
				}{{"autonomous", c.Autonomous}, {"guarded", c.Guarded}} {
					if half.p == nil {
						continue
					}
					if len(half.p.Config) > 0 {
						var entries []json.RawMessage
						if err := json.Unmarshal(half.p.Config, &entries); err == nil {
							for _, entry := range entries {
								checkAutonomyConfigProviderKeys(half.name, entry, pk, add)
							}
						}
					}
					for _, l := range half.p.Lists {
						for _, ptr := range pk.bySurface[l.Surface] {
							if pointersOverlap(l.Path, ptr) {
								add(fmt.Sprintf("autonomy.%s.lists %s %s", half.name, l.Surface, l.Path),
									fmt.Sprintf("writes credential-steering provider_keys pointer %s", ptr))
							}
						}
					}
				}
			}
		}
	}

	return problems
}

func checkConfigSurfaceProviderKeys(raw json.RawMessage, pk *ProviderKeyIndex, add func(string, string)) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		return
	}
	var agent, name string
	_ = json.Unmarshal(obj["agent"], &agent)
	_ = json.Unmarshal(obj["name"], &name)
	surface := agent + "/" + name
	if agent == "" || name == "" || len(pk.bySurface[surface]) == 0 {
		return
	}
	for _, field := range []string{"defaults", "managed", "seed", "overlay"} {
		if body, ok := obj[field]; ok && len(body) > 0 {
			checkRawJSONProviderKeys("config."+field, surface, body, pk, add)
		}
	}
}

func checkAutonomyConfigProviderKeys(posture string, raw json.RawMessage, pk *ProviderKeyIndex, add func(string, string)) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		return
	}
	var agent, name string
	_ = json.Unmarshal(obj["agent"], &agent)
	_ = json.Unmarshal(obj["name"], &name)
	surface := agent + "/" + name
	if agent == "" || name == "" || len(pk.bySurface[surface]) == 0 {
		return
	}
	for _, field := range []string{"defaults", "managed", "seed", "overlay", "values", "config"} {
		if body, ok := obj[field]; ok && len(body) > 0 {
			checkRawJSONProviderKeys("autonomy."+posture+"."+field, surface, body, pk, add)
		}
	}
}

func checkRawJSONProviderKeys(label, surface string, raw json.RawMessage, pk *ProviderKeyIndex, add func(string, string)) {
	ptrs := pk.bySurface[surface]
	if len(ptrs) == 0 {
		return
	}
	var tree any
	if err := json.Unmarshal(raw, &tree); err != nil {
		return
	}
	for _, ptr := range ptrs {
		if jsonTreeWritesPointer(tree, ptr) {
			add(fmt.Sprintf("%s %s %s", label, surface, ptr),
				"writes a credential-steering provider_keys pointer")
		}
	}
}

// jsonTreeWritesPointer reports whether a decoded JSON object writes the value at ptr (or a
// descendant of it).
func jsonTreeWritesPointer(tree any, ptr string) bool {
	steps, err := jsonptr.Parse(ptr)
	if err != nil || len(steps) == 0 {
		return false
	}
	cur := tree
	for _, step := range steps {
		m, ok := cur.(map[string]any)
		if !ok {
			return false
		}
		next, exists := m[step]
		if !exists {
			return false
		}
		cur = next
	}
	return true
}

// pointersOverlap reports whether two RFC 6901 JSON pointers name the same node or one is an
// ancestor of the other.
func pointersOverlap(a, b string) bool {
	sa, errA := jsonptr.Parse(a)
	sb, errB := jsonptr.Parse(b)
	if errA != nil || errB != nil || len(sa) == 0 || len(sb) == 0 {
		return a == b
	}
	n := len(sa)
	if len(sb) < n {
		n = len(sb)
	}
	for i := 0; i < n; i++ {
		if sa[i] != sb[i] {
			return false
		}
	}
	return true
}

// FormatWorkspaceProblems renders problems as a compact, comma-separated summary.
func FormatWorkspaceProblems(problems []WorkspaceProblem) string {
	if len(problems) == 0 {
		return ""
	}
	parts := make([]string, len(problems))
	for i, p := range problems {
		parts[i] = p.String()
	}
	return strings.Join(parts, "; ")
}
