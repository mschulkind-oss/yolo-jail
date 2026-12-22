// Package storagetiers is the pure model of storage tiers (docs/design/storage-tiers.md): the
// trusted declarations (named tier roots and default rules), the per-workspace rule merge, the
// part classification (shared link versus jail-only bind), and the mount plan. Admitting a tier (its disk
// and host probes) is outside this package. The pure parts take already-decoded values, so they
// are testable without a filesystem.
package storagetiers

import (
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/perside"
)

// WorkspaceTier is the reserved tier name: wherever the workspace itself lives. A part on it is
// an ordinary directory and gets no mount.
const WorkspaceTier = "workspace"

// tierNameRe is BS-decl "Names": [a-z][a-z0-9-]{0,31}.
var tierNameRe = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)

// ValidTierName returns "" for a usable tier name, else the reason it is refused.
func ValidTierName(name string) string {
	if name == WorkspaceTier {
		return "`workspace` is reserved for the workspace's own disk"
	}
	if !tierNameRe.MatchString(name) {
		return "a tier name is lowercase letters, digits and '-', starts with a letter, and is at most 32 characters"
	}
	return ""
}

// ValidRootPath returns "" for an usable tier root (already ~-expanded): absolute, clean, with no
// ':' (Podman reads it as a mount option separator) and not the filesystem root.
func ValidRootPath(root string) string {
	if root == "" {
		return "the root is empty"
	}
	if !filepath.IsAbs(root) {
		return fmt.Sprintf("the root must be an absolute path (got %q); a leading ~/ is expanded first", root)
	}
	if strings.ContainsRune(root, ':') {
		return "the root must not contain ':' because Podman reads it as a mount option separator"
	}
	if filepath.Clean(root) != root {
		return fmt.Sprintf("the root must be clean (write %q)", filepath.Clean(root))
	}
	if root == "/" {
		return "the root must not be the filesystem root"
	}
	return ""
}

// ValidPartRel returns "" for a workspace-relative part path that may be a part (design §4.2,
// BS-D9): a literal sub-path, clean, not under .git, not .yolo or .yolo/home, and under .yolo only
// as .yolo/durable/<sub>. Shadow-set validity (no "..", no template) is perside.ValidRel's rule.
func ValidPartRel(rel string) string {
	if !perside.ValidRel(rel) {
		return fmt.Sprintf("%q is not a workspace sub-path (no absolute path, '..', or template)", rel)
	}
	if filepath.Clean(rel) != rel || strings.HasSuffix(rel, "/") {
		return fmt.Sprintf("%q must be written without a trailing or doubled slash (write %q)", rel, filepath.Clean(rel))
	}
	parts := strings.Split(rel, "/")
	switch {
	case parts[0] == ".git":
		return ".git and everything under it cannot be a part (repository internals)"
	case parts[0] == ".yolo":
		if len(parts) >= 3 && parts[1] == "durable" {
			return ""
		}
		return ".yolo, .yolo/home and everything else under .yolo cannot be a part; only .yolo/durable/<sub> can"
	}
	return ""
}

// Declarations is the trusted user-scope tier configuration: named roots and default rules.
type Declarations struct {
	Roots    map[string]string // tier name -> absolute root
	Defaults map[string]string // workspace-relative part -> tier name or "workspace"
}

// ParseRoots validates the storage_tiers table. Every entry is a problem string; accepted
// entries are returned. Overlapping roots are refused.
func ParseRoots(raw map[string]string) (map[string]string, []string) {
	out := map[string]string{}
	var problems []string
	for _, name := range sortedKeys(raw) {
		root := raw[name]
		if msg := ValidTierName(name); msg != "" {
			problems = append(problems, fmt.Sprintf("storage_tiers.%s: %s", name, msg))
			continue
		}
		if msg := ValidRootPath(root); msg != "" {
			problems = append(problems, fmt.Sprintf("storage_tiers.%s: %s", name, msg))
			continue
		}
		out[name] = root
	}
	names := sortedKeys(out)
	for i := range names {
		for j := i + 1; j < len(names); j++ {
			a, b := out[names[i]], out[names[j]]
			if within(a, b) || within(b, a) {
				problems = append(problems, fmt.Sprintf("storage_tiers.%s (%s) and storage_tiers.%s (%s) overlap; each tier root needs its own disk",
					names[i], a, names[j], b))
				delete(out, names[j])
			}
		}
	}
	return out, problems
}

// ParseDefaults validates storage_tier_defaults against the accepted roots: each key is a valid
// part path, each value a declared tier or "workspace", and no default is an ancestor or
// descendant of another (one placement per byte).
func ParseDefaults(raw map[string]string, roots map[string]string) (map[string]string, []string) {
	out := map[string]string{}
	var problems []string
	for _, rel := range sortedKeys(raw) {
		tier := raw[rel]
		if msg := ValidPartRel(rel); msg != "" {
			problems = append(problems, fmt.Sprintf("storage_tier_defaults.%s: %s", rel, msg))
			continue
		}
		if tier != WorkspaceTier {
			if _, ok := roots[tier]; !ok {
				problems = append(problems, fmt.Sprintf("storage_tier_defaults.%s: unknown tier %q; declare it in storage_tiers or use %q", rel, tier, WorkspaceTier))
				continue
			}
		}
		out[rel] = tier
	}
	problems = append(problems, nestedProblems("storage_tier_defaults", out)...)
	return out, problems
}

// nestedProblems reports every pair of rules where one part path is the ancestor of the other.
func nestedProblems(label string, rules map[string]string) []string {
	var problems []string
	keys := sortedKeys(rules)
	for i := range keys {
		for j := i + 1; j < len(keys); j++ {
			if within(keys[i], keys[j]) || within(keys[j], keys[i]) {
				problems = append(problems, fmt.Sprintf("%s.%s and %s.%s overlap; one placement per path",
					label, keys[i], label, keys[j]))
			}
		}
	}
	return problems
}

// within reports whether child is parent or lies beneath it, on path-component boundaries.
func within(parent, child string) bool {
	return child == parent || strings.HasPrefix(child, parent+"/")
}

// Rule is one effective rule: a literal part path and the tier it lands on.
type Rule struct {
	Rel  string
	Tier string
}

// Part is a rule with its classification. JailOnly parts are per-side paths (perside is the
// authority); every other part is shared, one copy used by host and jail through a link.
type Part struct {
	Rule
	JailOnly bool
}

// Plan is the effective answer for one workspace: its parts, and every problem that caused a
// rule to be reported and skipped. Launch mounts, links and briefing consume only this.
type Plan struct {
	Parts    []Part
	Problems []string
}

// EffectivePlan merges defaults with per-workspace overrides once. An override replaces the
// default for the same path, whatever its tier. Each winning rule is then checked, whichever
// source it came from:
//   - a rule on an external tier whose path holds tracked files (tracked reports this, design
//     §4.2) is reported and skipped for this workspace;
//   - a rule on an external tier that is an ancestor or descendant of another external rule is
//     reported and skipped (one placement per byte; §4.1). An override that conflicts with a
//     default wins and the default is skipped.
//
// A `workspace` override disables external placement for its path: it is kept as a part on the
// workspace's own disk, and it does not take part in the overlap checks, so it never conflicts
// with an ancestor or descendant default. shadowCandidates is perside.ShadowCandidates for the
// workspace: a part at one of those paths is jail-only.
func EffectivePlan(defaults map[string]string, overrides []Rule, shadowCandidates []string, tracked func(rel string) bool) Plan {
	var plan Plan
	shadow := map[string]bool{}
	for _, r := range shadowCandidates {
		// Only a valid workspace sub-path can be a part; perside.ValidRel is the per-side authority.
		if perside.ValidRel(r) {
			shadow[r] = true
		}
	}
	win := map[string]Rule{}
	fromOverride := map[string]bool{}
	for _, rel := range sortedKeys(defaults) {
		if msg := ValidPartRel(rel); msg != "" {
			plan.Problems = append(plan.Problems, fmt.Sprintf("storage_tier_defaults.%s: %s", rel, msg))
			continue
		}
		win[rel] = Rule{Rel: rel, Tier: defaults[rel]}
	}
	for _, o := range overrides {
		if msg := ValidPartRel(o.Rel); msg != "" {
			plan.Problems = append(plan.Problems, fmt.Sprintf("storage_tier_rules.%s: %s", o.Rel, msg))
			continue
		}
		win[o.Rel] = o // the override wins for the same path
		fromOverride[o.Rel] = true
	}
	keys := sortedKeys(win)
	// Tracked-content check on every winning external rule, default or override.
	active := map[string]bool{}
	for _, rel := range keys {
		if win[rel].Tier == WorkspaceTier {
			active[rel] = true
			continue
		}
		if tracked != nil && tracked(rel) {
			label := "storage_tier_defaults"
			if fromOverride[rel] {
				label = "storage_tier_rules"
			}
			plan.Problems = append(plan.Problems, fmt.Sprintf("%s.%s is not applied here: tracked files lie under it", label, rel))
			continue
		}
		active[rel] = true
	}
	// Ancestor/descendant conflicts among external rules only.
	var external []string
	for _, rel := range keys {
		if active[rel] && win[rel].Tier != WorkspaceTier {
			external = append(external, rel)
		}
	}
	skip := map[string]bool{}
	for i := range external {
		for j := i + 1; j < len(external); j++ {
			a, b := external[i], external[j]
			if !within(a, b) && !within(b, a) {
				continue
			}
			switch {
			case fromOverride[a] && !fromOverride[b]:
				skip[b] = true
			case fromOverride[b] && !fromOverride[a]:
				skip[a] = true
			default:
				skip[a], skip[b] = true, true
			}
			plan.Problems = append(plan.Problems, fmt.Sprintf("%s and %s overlap; set the ancestor to %q to resolve it", a, b, WorkspaceTier))
		}
	}
	for _, rel := range keys {
		if !active[rel] || skip[rel] {
			continue
		}
		plan.Parts = append(plan.Parts, Part{Rule: win[rel], JailOnly: shadow[rel]})
	}
	return plan
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
