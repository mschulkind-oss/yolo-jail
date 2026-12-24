package config

import (
	"slices"

	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
)

// DefaultCallRootOrigin tags a root derived from a user [scopes.<alias>] entry, so it stays
// distinct from a workspace-approved [call_roots] entry in disclosure and classifier metadata.
const DefaultCallRootOrigin = "user-default"

// DefaultCallRoot is a read-only admission root derived from a user-scope read scope (OQ-AR1 A).
type DefaultCallRoot struct {
	Source, Resource, Alias, Origin string
}

// DefaultCallRoots is the pure projection of user-derived default roots for one declared-root
// source. A user-layer selected scope contributes its resource only when its allow.always is a
// read-only read grant (every token is "read"), its never does not withhold read, the resource
// passes the pack's offline root grammar, and no workspace-approved root names the same resource.
// Write tokens, on_request reads, and non-root resources never produce a default. It does no I/O.
func DefaultCallRoots(source string, scope loopholedecl.CallBrokerScope, scopes []ScopedBrokerScope, workspaceRoots []string) []DefaultCallRoot {
	if scope.Roots != "declared" {
		return nil
	}
	var out []DefaultCallRoot
	seen := map[string]bool{}
	for _, s := range scopes {
		if !s.Selected || s.Source != source || s.Layer != "ceiling" || seen[s.Resource] {
			continue
		}
		if !readOnlyAlways(s.Always) || slices.Contains(s.Never, "read") {
			continue
		}
		if !scope.AdmitsRootCandidate(s.Resource) || slices.Contains(workspaceRoots, s.Resource) {
			continue
		}
		seen[s.Resource] = true
		out = append(out, DefaultCallRoot{Source: source, Resource: s.Resource, Alias: s.Alias, Origin: DefaultCallRootOrigin})
	}
	return out
}

// readOnlyAlways reports whether always grants read and nothing else.
func readOnlyAlways(always []string) bool {
	return slices.Contains(always, "read") && !slices.ContainsFunc(always, func(token string) bool { return token != "read" })
}
