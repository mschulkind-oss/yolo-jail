package packdecl

// advisoryminversion.go is `advisory_min_versions`: per program, a soft minimum version
// host-side `yolo check` warns below (docs/reference/mcp-configuration.md MC-D1). Unlike
// `node_floor` or `version_compatibility`, it never refuses a launch or apply; `yolo check` at
// the host compares the installed copy's version numerically (CompareVersions) and warns naming
// both versions, the declared reason, and the one update command.
//
// PACK-WIDE AND KEYED BY BIN, for update_probes' and host_keychain_env's reason: a new field on
// a `program` contribution makes an older yolo's tolerant reader skip the whole program, while
// it ignores an unknown top-level key.

import (
	"fmt"
	"sort"
	"strings"
)

// validateAdvisoryMinVersions reports every problem with `advisory_min_versions`: each key
// names a non-fork program declared by this pack, each version is comparable in ValidNodeFloor
// grammar, and each entry carries a non-empty human-readable reason.
func (m *Manifest) validateAdvisoryMinVersions() []string {
	var problems []string
	bins := make([]string, 0, len(m.AdvisoryMinVersionByBin))
	for bin := range m.AdvisoryMinVersionByBin {
		bins = append(bins, bin)
	}
	sort.Strings(bins)
	for _, bin := range bins {
		label := fmt.Sprintf("advisory_min_versions[%q]", bin)
		var owner *Contribution
		for _, c := range m.Contributions() {
			if bin != "" && c.Provides() && c.Bin == bin && !c.IsFork() {
				c := c
				owner = &c
				break
			}
		}
		if owner == nil {
			problems = append(problems, label+": must name a non-fork program declared by this pack; move the entry to the owning pack")
		}
		amv := m.AdvisoryMinVersionByBin[bin]
		if strings.TrimSpace(amv.Version) == "" {
			problems = append(problems, label+".version: required — give one to three dot-separated numbers (e.g. \"0.99.0\")")
		} else if !ValidNodeFloor(amv.Version) {
			problems = append(problems, fmt.Sprintf("%s.version: %q is not a usable version — give one to three dot-separated numbers (e.g. \"0.99.0\"), with no prerelease or build suffix", label, amv.Version))
		}
		if strings.TrimSpace(amv.Reason) == "" {
			problems = append(problems, label+".reason: required — explain why copies older than the advisory minimum are warned on")
		}
	}
	return problems
}
