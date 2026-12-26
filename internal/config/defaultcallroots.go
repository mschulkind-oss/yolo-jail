package config

import (
	"slices"
	"sort"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerpolicy"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
)

// DefaultCallRootOrigin tags a root derived from a user [scopes.<alias>] entry, so it stays
// distinct from a workspace-approved [call_roots] entry in disclosure and classifier metadata.
const DefaultCallRootOrigin = "user-default"

// WorkspaceApprovedCallRootOrigin tags a root the workspace approved in [call_roots].
const WorkspaceApprovedCallRootOrigin = "workspace-approved"

// DefaultCallRoot is a read-only admission root derived from a user-scope read scope (OQ-AR1 A).
// Files are the user config files the deriving scope was read from, for disclosure only.
type DefaultCallRoot struct {
	Source, Resource, Alias, Origin string
	Files                           []string
}

// PolicyOnlyReadScope is a user scope with standing read allowance whose resource fails the
// pack's root grammar (AR-D2). It stays a valid policy scope, starts no broker, and is never
// promoted, widened, or repaired into a default root.
type PolicyOnlyReadScope struct {
	Source, Resource, Alias string
	Files                   []string
}

// EffectiveCallRoot is one root in the composed launch list (AR-D4).
type EffectiveCallRoot struct {
	Resource, Origin, Alias string
	Files                   []string
}

// DuplicateDefaultRoot is a user default that exactly matches a workspace-approved root; the
// workspace entry keeps its provenance and the default is only disclosed.
type DuplicateDefaultRoot struct {
	Default  DefaultCallRoot
	Resource string
}

// SuppressedDefaultRoot is a user default covered by a workspace-approved root; it adds no
// admission over CoveredBy and is kept out of the classifier's root list.
type SuppressedDefaultRoot struct {
	Default   DefaultCallRoot
	CoveredBy string
}

// ComposedCallRoots is the composed launch view: effective roots, exact duplicates and suppressed
// defaults, so each can be disclosed by name.
type ComposedCallRoots struct {
	Effective  []EffectiveCallRoot
	Duplicates []DuplicateDefaultRoot
	Suppressed []SuppressedDefaultRoot
}

// ProjectDefaultCallRoots is the pure projection of user-derived default roots for one declared-root
// source (AR-D3). It returns the eligible default roots and, separately, the policy-only read scopes
// whose resource fails the root grammar. A user-layer selected scope has standing read when its
// allow.always grants broad "read" or an explicit "read.<cell>" (write tokens may sit beside it) and
// brokerpolicy.CeilingValue, evaluated across the declared read cells (or broad "read" when none are
// declared), leaves at least one read allowance active. on_request-only, never-only, and write-only
// scopes produce neither. Both results are ordered by (alias, resource) and carry the user config
// files they were read from. It does no I/O and never consults workspace roots.
func ProjectDefaultCallRoots(source string, b *loopholedecl.CallBroker, scopes []ScopedBrokerScope) ([]DefaultCallRoot, []PolicyOnlyReadScope) {
	if b == nil || b.Scope.Roots != "declared" {
		return nil, nil
	}
	var candidates []ScopedBrokerScope
	for _, s := range scopes {
		if s.Selected && s.Source == source && s.Layer == "ceiling" {
			candidates = append(candidates, s)
		}
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].Alias != candidates[j].Alias {
			return candidates[i].Alias < candidates[j].Alias
		}
		return candidates[i].Resource < candidates[j].Resource
	})
	var roots []DefaultCallRoot
	var policyOnly []PolicyOnlyReadScope
	seen := map[string]bool{}
	for _, s := range candidates {
		if seen[s.Resource] || !hasStandingRead(s, b.Cells) {
			continue
		}
		seen[s.Resource] = true
		if !b.Scope.AdmitsRootCandidate(s.Resource) {
			policyOnly = append(policyOnly, PolicyOnlyReadScope{Source: source, Resource: s.Resource, Alias: s.Alias, Files: scopeFiles(s)})
			continue
		}
		roots = append(roots, DefaultCallRoot{Source: source, Resource: s.Resource, Alias: s.Alias, Origin: DefaultCallRootOrigin, Files: scopeFiles(s)})
	}
	return roots, policyOnly
}

// DefaultCallRoots is ProjectDefaultCallRoots for one bare declaration, with exact workspace-approved
// duplicates removed and policy-only scopes dropped. Kept for callers that hold no declaration.
func DefaultCallRoots(source string, scope loopholedecl.CallBrokerScope, scopes []ScopedBrokerScope, workspaceRoots []string) []DefaultCallRoot {
	roots, _ := ProjectDefaultCallRoots(source, &loopholedecl.CallBroker{Source: source, Scope: scope}, scopes)
	var out []DefaultCallRoot
	for _, d := range roots {
		if !slices.Contains(workspaceRoots, d.Resource) {
			out = append(out, d)
		}
	}
	return out
}

// hasStandingRead reports whether a user-layer scope grants read standing through the declaration's
// read cells (see ProjectDefaultCallRoots). A write token beside the read grant does not disqualify it.
func hasStandingRead(s ScopedBrokerScope, cells []loopholedecl.CallBrokerCell) bool {
	explicit := slices.ContainsFunc(s.Always, func(token string) bool { return strings.HasPrefix(token, "read.") })
	if !slices.Contains(s.Always, "read") && !explicit {
		return false
	}
	owns := []string{"read"}
	if readCells := readCellNames(cells); len(readCells) > 0 {
		owns = owns[:0]
		for _, name := range readCells {
			owns = append(owns, "read."+name)
		}
	}
	for _, own := range owns {
		shipped := brokerpolicy.Never
		if slices.Contains(s.Always, "read") || slices.Contains(s.Always, own) {
			shipped = brokerpolicy.Always
		}
		if brokerpolicy.CeilingValue(own, "read", s.Always, s.OnRequest, s.Never, shipped) == brokerpolicy.Always {
			return true
		}
	}
	return false
}

func readCellNames(cells []loopholedecl.CallBrokerCell) []string {
	var out []string
	for _, c := range cells {
		if c.Kind == "read" {
			out = append(out, c.Name)
		}
	}
	return out
}

// scopeFiles is the sorted, de-duplicated user config files a scope's resource and allow came from.
func scopeFiles(s ScopedBrokerScope) []string {
	var out []string
	for _, key := range []string{"resource", "resources", "allow"} {
		for _, f := range s.Origins[key] {
			if !slices.Contains(out, f) {
				out = append(out, f)
			}
		}
	}
	sort.Strings(out)
	return out
}

// ComposeCallRoots composes workspace-approved roots with user-derived defaults (AR-D4). An exact
// duplicate keeps workspace provenance. A default covered by a workspace root under the pack's
// matcher (callRootCovers, so bucket spellings are equivalent) is suppressed and names its cover.
// Defaults identical across aliases collapse to one effective root, the first in (alias, resource)
// order, with the declaring files of every alias merged. Pure: no I/O, no policy change.
func ComposeCallRoots(decl *loopholedecl.CallBroker, workspaceApproved []string, defaults []DefaultCallRoot) ComposedCallRoots {
	var out ComposedCallRoots
	var scope loopholedecl.CallBrokerScope
	var matcher brokerpolicy.ScopeMatcher
	matcherOK := false
	if decl != nil {
		scope = decl.Scope
		m, err := brokerpolicy.NewScopeMatcher(scope.Nesting, scope.Separator, scope.Anchors)
		matcher, matcherOK = m, err == nil
	}
	// Order by (alias, resource) before any collapsing so the retained alias never depends on the
	// caller's input order (AR-D4 deterministic dedupe).
	defaults = slices.Clone(defaults)
	sort.SliceStable(defaults, func(i, j int) bool {
		if defaults[i].Alias != defaults[j].Alias {
			return defaults[i].Alias < defaults[j].Alias
		}
		return defaults[i].Resource < defaults[j].Resource
	})
	for _, w := range workspaceApproved {
		out.Effective = append(out.Effective, EffectiveCallRoot{Resource: w, Origin: WorkspaceApprovedCallRootOrigin})
	}
	effectiveDefault := map[string]int{}
	for _, d := range defaults {
		if slices.Contains(workspaceApproved, d.Resource) {
			out.Duplicates = append(out.Duplicates, DuplicateDefaultRoot{Default: d, Resource: d.Resource})
			continue
		}
		covered := ""
		if matcherOK {
			for _, w := range workspaceApproved {
				if callRootCovers(matcher, scope, w, d.Resource) {
					covered = w
					break
				}
			}
		}
		if covered != "" {
			out.Suppressed = append(out.Suppressed, SuppressedDefaultRoot{Default: d, CoveredBy: covered})
			continue
		}
		if i, ok := effectiveDefault[d.Resource]; ok {
			for _, f := range d.Files {
				if !slices.Contains(out.Effective[i].Files, f) {
					out.Effective[i].Files = append(out.Effective[i].Files, f)
				}
			}
			sort.Strings(out.Effective[i].Files)
			continue
		}
		effectiveDefault[d.Resource] = len(out.Effective)
		out.Effective = append(out.Effective, EffectiveCallRoot{Resource: d.Resource, Origin: d.Origin, Alias: d.Alias, Files: slices.Clone(d.Files)})
	}
	return out
}
