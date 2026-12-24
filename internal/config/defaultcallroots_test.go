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
func TestDefaultCallRootsGatePlanUsesReadOnlyAWSUserScopeWithoutWorkspaceEntry(t *testing.T) {
	input, _ := scopedPolicyFixture(t, `packs = ["aws"]
[scopes.public]
source = "aws"
resource = "s3://demo-bucket/team/"
[scopes.public.allow]
always = ["read"]
`, ``)
	var declaration *loopholedecl.CallBroker
	for _, d := range input.Declarations {
		if d.CallBroker != nil && d.CallBroker.Source == "aws" {
			declaration = d.CallBroker
		}
	}
	if declaration == nil {
		t.Fatal("selected AWS declaration missing")
	}
	selected := []ReadablePackDeclaration{{Pack: "aws", Loophole: "aws", CallBroker: declaration}}
	scopes, err := GateReadableScopes("", &WorkspaceRead{Config: input.Workspace}, selected,
		[]ReadableBrokerDeclaration{readableCallBrokerDeclaration("aws", "aws", declaration, nil)})
	if err != nil {
		t.Fatal(err)
	}
	beforeWorkspace, err := SnapshotJSON(input.Workspace)
	if err != nil {
		t.Fatal(err)
	}
	check := WithCallBrokerDeclarations(nil, "", []SelectedCallBrokerScope{{Source: "aws", Label: "aws", Pack: "aws", Declaration: declaration}}, &WorkspaceRead{Config: input.Workspace}, scopes)
	afterWorkspace, err := SnapshotJSON(input.Workspace)
	if err != nil || afterWorkspace != beforeWorkspace {
		t.Fatalf("default roots mutated workspace config: before=%s after=%s err=%v", beforeWorkspace, afterWorkspace, err)
	}
	if check == nil || len(check.Sources) != 1 || !reflect.DeepEqual(check.ApprovedDefaultRoots(), map[string][]string{"aws": {"s3://demo-bucket/team/"}}) {
		t.Fatalf("default roots did not reach scope check: %+v", check)
	}
	if len(check.Sources[0].Entry) != 0 {
		t.Fatalf("default roots leaked into authored entry: %+v", check.Sources[0].Entry)
	}
	out := compareScope(check, scopeRecord{}, sourcesRecord{})
	if got := out.next["aws"]; len(got) != 0 {
		t.Fatalf("default roots were persisted in .scope.json authority: %v", got)
	}
	if got := out.approvedDefaultRoots["aws"]; !reflect.DeepEqual(got, []string{"s3://demo-bucket/team/"}) {
		t.Fatalf("compareScope default handoff = %v", got)
	}
}

func TestDefaultCallRootsRemoteRootsNeverDerive(t *testing.T) {
	remotes := awsDeclaredScope()
	remotes.Roots = "remotes"
	if got := DefaultCallRoots("aws", remotes, []ScopedBrokerScope{userScope("s3://demo-bucket/team/", []string{"read"}, nil)}, nil); len(got) != 0 {
		t.Fatalf("DefaultCallRoots = %+v, want none for a remotes scope", got)
	}
}
