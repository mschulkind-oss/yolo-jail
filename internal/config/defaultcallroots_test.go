package config

import (
	"reflect"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
)

// awsDeclaredScope is the aws pack's declared-root scope with the root_patterns AR-D2 adds.
func awsDeclaredScope() loopholedecl.CallBrokerScope {
	return loopholedecl.CallBrokerScope{
		Roots:     "declared",
		Nesting:   "segment",
		Separator: "/",
		Anchors:   []string{"s3://", "ce://", "ec2://", "cloudwatch://"},
		RootPatterns: []string{
			"^s3://[a-z0-9][a-z0-9.-]{1,61}[a-z0-9](/([A-Za-z0-9._-]+/)*)?$",
			"^ce://host-login$",
		},
	}
}

// userScope is a selected user-layer ("ceiling") scope on the aws source.
func userScope(resource string, always, never []string) ScopedBrokerScope {
	return ScopedBrokerScope{Alias: "team", Source: "aws", Resource: resource, Layer: "ceiling", Selected: true, Always: always, Never: never}
}

// TestDefaultCallRootsAdmitReadOnlyUserScopeWithoutWorkspaceRoots pins the headline case: a
// user-scope read-only always scope on a valid root is a default root, with no workspace root.
func TestDefaultCallRootsAdmitReadOnlyUserScopeWithoutWorkspaceRoots(t *testing.T) {
	got := DefaultCallRoots("aws", awsDeclaredScope(),
		[]ScopedBrokerScope{userScope("s3://demo-bucket/team/", []string{"read"}, nil)}, nil)
	want := []DefaultCallRoot{{Source: "aws", Resource: "s3://demo-bucket/team/", Alias: "team", Origin: DefaultCallRootOrigin}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("DefaultCallRoots = %+v, want %+v", got, want)
	}
}

// TestDefaultCallRootsNeverAutoRootWrites pins the write boundary: any write token in always, an
// on_request-only read, or a never read produces no default root.
func TestDefaultCallRootsNeverAutoRootWrites(t *testing.T) {
	for _, tc := range []struct {
		name  string
		scope ScopedBrokerScope
	}{
		{"write token alongside read", userScope("s3://demo-bucket/team/", []string{"read", "put_objects"}, nil)},
		{"write token only", userScope("s3://demo-bucket/team/", []string{"put_objects"}, nil)},
		{"read only on request", ScopedBrokerScope{Alias: "team", Source: "aws", Resource: "s3://demo-bucket/team/", Layer: "ceiling", Selected: true, OnRequest: []string{"read"}}},
		{"read also never", userScope("s3://demo-bucket/team/", []string{"read"}, []string{"read"})},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := DefaultCallRoots("aws", awsDeclaredScope(), []ScopedBrokerScope{tc.scope}, nil); len(got) != 0 {
				t.Fatalf("DefaultCallRoots = %+v, want no default root", got)
			}
		})
	}
}

// TestDefaultCallRootsRequireRootGrammarAndSelectedUserLayer: a resource the pack's root_patterns
// refuses stays policy-only, and workspace-layer or unselected scopes never become defaults.
func TestDefaultCallRootsRequireRootGrammarAndSelectedUserLayer(t *testing.T) {
	workspaceLayer := userScope("s3://demo-bucket/team/", []string{"read"}, nil)
	workspaceLayer.Layer = "ask"
	unselected := userScope("s3://demo-bucket/team/", []string{"read"}, nil)
	unselected.Selected = false
	scopes := []ScopedBrokerScope{
		userScope("s3://demo-bucket/team", []string{"read"}, nil),
		userScope("ce://host-login/get-tags", []string{"read"}, nil),
		workspaceLayer,
		unselected,
	}
	if got := DefaultCallRoots("aws", awsDeclaredScope(), scopes, nil); len(got) != 0 {
		t.Fatalf("DefaultCallRoots = %+v, want none", got)
	}
}

// TestDefaultCallRootsWorkspaceRootTakesPrecedence: a user default equal to an explicit
// workspace-approved root is suppressed, so the workspace provenance is kept.
func TestDefaultCallRootsWorkspaceRootTakesPrecedence(t *testing.T) {
	got := DefaultCallRoots("aws", awsDeclaredScope(),
		[]ScopedBrokerScope{userScope("s3://demo-bucket/team/", []string{"read"}, nil)},
		[]string{"s3://demo-bucket/team/"})
	if len(got) != 0 {
		t.Fatalf("DefaultCallRoots = %+v, want the workspace-approved root to suppress the default", got)
	}
}

// TestDefaultCallRootsRemoteRootsNeverDerive: a remotes-derived source never takes user defaults.
func TestDefaultCallRootsRemoteRootsNeverDerive(t *testing.T) {
	remotes := awsDeclaredScope()
	remotes.Roots = "remotes"
	if got := DefaultCallRoots("aws", remotes, []ScopedBrokerScope{userScope("s3://demo-bucket/team/", []string{"read"}, nil)}, nil); len(got) != 0 {
		t.Fatalf("DefaultCallRoots = %+v, want none for a remotes scope", got)
	}
}
