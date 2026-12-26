package config

import (
	"fmt"
	"slices"
	"sort"

	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

// ScopedPolicyInspection is the read-only view of authored scoped broker policy that `yolo config
// why`, `yolo check` and the approval summaries render. It carries names, rules and file
// provenance only: a context's field VALUES (an AWS profile, a provider account) are never
// copied into it, so no renderer can leak them.
type ScopedPolicyInspection struct {
	Scopes   []ScopedPolicyScope
	Contexts []ScopedPolicyContext
	// Inert names every scope or context whose source is not selected, with the next step.
	Inert []string
	// Requests are the workspace's scoped asks with their status; a skipped one is a withdrawal.
	Requests []ReadableRequestResult
	// Unimplemented is, by selected source, the capabilities its declaration lists but nothing
	// executes yet (ReadableBrokerPolicy.PendingCapabilities).
	Unimplemented map[string][]string
	// WritesRemain names each ask whose read is withdrawn (false or absent) while a write cell is
	// still requested: removing a read does not remove the write ask.
	WritesRemain []ScopedPolicyWrites
	// DefaultRoots are the user-derived default call roots of each selected declared-root source,
	// composed with the workspace's [brokered.<source>.roots] (AR-D4): active admissions, defaults
	// suppressed by a covering workspace root, and defaults that exactly duplicate one.
	DefaultRoots []ScopedPolicyDefaultRoot
	// PolicyOnly are the user allow.always read scopes that are never a default root (AR-D2/AR-D3).
	PolicyOnly []ScopedPolicyOnly
}

// Status values of ScopedPolicyDefaultRoot.
const (
	DefaultRootActive     = "active"
	DefaultRootSuppressed = "suppressed"
	DefaultRootDuplicate  = "duplicate"
)

// ScopedPolicyDefaultRoot is one user-derived default root and how composition resolved it.
type ScopedPolicyDefaultRoot struct {
	Source, Alias, Resource string
	// Files are the user config files (with line:column where known) the declaring scope was read from.
	Files []string
	// Status is DefaultRootActive, DefaultRootSuppressed or DefaultRootDuplicate.
	Status string
	// CoveredBy names the workspace-approved root that suppresses a suppressed default.
	CoveredBy string
}

// ScopedPolicyOnly is a user allow.always read scope that stays a policy scope, not a root.
type ScopedPolicyOnly struct {
	Source, Alias, Resource string
	Files                   []string
	Reason                  string
}

// ScopedPolicyScope is one authored scope: source, rule words and the context name, no values.
type ScopedPolicyScope struct {
	Alias, Source, Resource string
	// Layer is "ceiling" (user scope: what a project may be given) or "ask" (workspace scope).
	Layer    string
	Selected bool
	Context  string
	Always   []string
	OnReq    []string
	Never    []string
	// Read is the broad read word of an ask ("true", "false", "ask") or "" when none is written.
	Read string
	// Writes is "<table>.<cell>=<word>" for every write ask, sorted.
	Writes []string
	// Files is every file that wrote a field, by field name.
	Files map[string][]string
}

// ScopedPolicyContext is one declared execution context: name, source and its field NAMES.
type ScopedPolicyContext struct {
	Name, Source string
	Selected     bool
	Fields       []string
	Files        map[string][]string
}

// ScopedPolicyWrites is one ask whose writes outlive its read.
type ScopedPolicyWrites struct {
	Alias, Source, Resource string
	Writes                  []string
}

// InspectScopedPolicy resolves the workspace's scoped broker policy the way the launch's gate
// does, over the user-selected packs, and describes it. An error is a config the gate would
// refuse, whose own message names the fix.
func InspectScopedPolicy(workspace string) (ScopedPolicyInspection, error) {
	var out ScopedPolicyInspection
	user, userSources, err := LoadReadableUserScopeConfigWithSources(true, func(string) {})
	if err != nil {
		return out, fmt.Errorf("cannot read the user config: %w", err)
	}
	read, err := ReadWorkspaceForGate(workspace)
	if err != nil {
		return out, fmt.Errorf("cannot read the workspace config: %w", err)
	}
	packs := nonNilPacks(func() []*packload.Pack { p, _ := resolveSelectedPacks(); return p }())
	declarations, settings, err := ReadableDeclarationsForPacks(packs)
	if err != nil {
		return out, fmt.Errorf("selected broker declarations could not be read: %w", err)
	}
	selected := make([]string, 0, len(packs))
	for _, p := range packs {
		selected = append(selected, p.Name)
	}
	plan, _, _, err := resolveGateReadableAllowance(workspace, user, userSources, read, selected, declarations, settings)
	if err != nil {
		return out, err
	}
	out = inspectPlan(plan, declarations)
	out.DefaultRoots, out.PolicyOnly = inspectDefaultRoots(plan.Scopes, declarations, read, userSources)
	return out, nil
}

// scopeProvenance names where a user [scopes.<alias>] entry was written, as path:line:column, when
// the user config's sources locate it; otherwise it falls back to the files the scope was read from.
func scopeProvenance(sources *Sources, alias, resource string, files []string) []string {
	for _, p := range []string{"config.scopes." + alias + ".resource", "config.scopes." + alias + ".source"} {
		if locs := sources.Locations(p); len(locs) > 0 {
			return locs
		}
	}
	return slices.Clone(files)
}

// inspectDefaultRoots composes each selected declared-root source's user-derived defaults with the
// workspace's approved roots. It is pure: it reuses the gate's projection and composition, so it
// never invokes a pack classifier or the host's aws.
func inspectDefaultRoots(scopes []ScopedBrokerScope, declarations []ReadableBrokerDeclaration, read *WorkspaceRead, userSources *Sources) ([]ScopedPolicyDefaultRoot, []ScopedPolicyOnly) {
	var roots []ScopedPolicyDefaultRoot
	var policy []ScopedPolicyOnly
	for _, d := range declarations {
		b := d.CallBroker
		if b == nil || b.Scope.Roots != "declared" {
			continue
		}
		source := b.Source
		defaults, policyOnly := ProjectDefaultCallRoots(source, b, scopes)
		var approved []string
		for _, e := range read.CallRoots(source) {
			approved = append(approved, e.Repo)
		}
		composed := ComposeCallRoots(b, approved, defaults)
		for _, e := range composed.Effective {
			if e.Origin == DefaultCallRootOrigin {
				roots = append(roots, ScopedPolicyDefaultRoot{Source: source, Alias: e.Alias, Resource: e.Resource, Files: scopeProvenance(userSources, e.Alias, e.Resource, e.Files), Status: DefaultRootActive})
			}
		}
		for _, sup := range composed.Suppressed {
			roots = append(roots, ScopedPolicyDefaultRoot{Source: source, Alias: sup.Default.Alias, Resource: sup.Default.Resource, Files: scopeProvenance(userSources, sup.Default.Alias, sup.Default.Resource, sup.Default.Files), Status: DefaultRootSuppressed, CoveredBy: sup.CoveredBy})
		}
		for _, dup := range composed.Duplicates {
			roots = append(roots, ScopedPolicyDefaultRoot{Source: source, Alias: dup.Default.Alias, Resource: dup.Resource, Files: scopeProvenance(userSources, dup.Default.Alias, dup.Default.Resource, dup.Default.Files), Status: DefaultRootDuplicate})
		}
		for _, p := range policyOnly {
			policy = append(policy, ScopedPolicyOnly{Source: source, Alias: p.Alias, Resource: p.Resource, Files: scopeProvenance(userSources, p.Alias, p.Resource, p.Files),
				Reason: "outside the root grammar of " + source + ", so it is policy only and never a default root"})
		}
	}
	return roots, policy
}

func inspectPlan(plan ReadableAllowancePlan, declarations []ReadableBrokerDeclaration) ScopedPolicyInspection {
	out := ScopedPolicyInspection{Requests: plan.ScopedRequests, Unimplemented: map[string][]string{}}
	for _, d := range declarations {
		if len(d.PendingCapabilities) != 0 {
			out.Unimplemented[d.Brokered.Source] = slices.Sorted(slices.Values(d.PendingCapabilities))
		}
	}
	for _, scope := range plan.Scopes {
		s := ScopedPolicyScope{Alias: scope.Alias, Source: scope.Source, Resource: scope.Resource, Layer: scope.Layer,
			Selected: scope.Selected, Context: scope.Context, Always: scope.Always, OnReq: scope.OnRequest,
			Never: scope.Never, Read: scope.Reads[""], Files: scope.Origins}
		for table, cells := range scope.Tables {
			for cell, word := range cells {
				s.Writes = append(s.Writes, table+"."+cell+"="+word)
			}
		}
		sort.Strings(s.Writes)
		if !scope.Selected {
			out.Inert = append(out.Inert, fmt.Sprintf("scopes.%s (%s %s) is inert: its source is not selected", scope.Alias, scope.Source, scope.Resource))
		}
		if scope.Layer == "ask" && scope.Selected && len(s.Writes) != 0 && (s.Read == "" || s.Read == "false") && !anyReadAsk(scope) {
			out.WritesRemain = append(out.WritesRemain, ScopedPolicyWrites{Alias: s.Alias, Source: s.Source, Resource: s.Resource, Writes: s.Writes})
		}
		out.Scopes = append(out.Scopes, s)
	}
	for _, c := range plan.Contexts {
		fields := make([]string, 0, len(c.Fields))
		for name := range c.Fields {
			fields = append(fields, name)
		}
		sort.Strings(fields)
		out.Contexts = append(out.Contexts, ScopedPolicyContext{Name: c.Name, Source: c.Source, Selected: c.Selected, Fields: fields, Files: c.Origins})
		if !c.Selected {
			out.Inert = append(out.Inert, fmt.Sprintf("contexts.%s (%s) is inert: its source is not selected", c.Name, c.Source))
		}
	}
	return out
}

func anyReadAsk(scope ScopedBrokerScope) bool {
	for cell, word := range scope.Reads {
		if cell != "" && (word == "true" || word == "ask") {
			return true
		}
	}
	return false
}
