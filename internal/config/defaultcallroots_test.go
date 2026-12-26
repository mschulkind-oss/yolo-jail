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

// TestDefaultCallRootsNeverAutoRootWrites pins the write boundary: a write-only always scope, an
// on_request-only read, or a never read produces no default root. A read grant beside write tokens
// still admits its root read-only (AR-D3, OQ-AR2); the write tokens never widen it.
func TestDefaultCallRootsNeverAutoRootWrites(t *testing.T) {
	for _, tc := range []struct {
		name  string
		scope ScopedBrokerScope
	}{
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
	if got := out.approvedDefaultRoots["aws"]; len(got) != 1 || got[0].Resource != "s3://demo-bucket/team/" || got[0].Alias != "public" || got[0].Origin != DefaultCallRootOrigin {
		t.Fatalf("compareScope default handoff lost metadata: %+v", got)
	}
	if got := check.ApprovedDefaultRootDetails()["aws"]; len(got) != 1 || got[0].Alias != "public" {
		t.Fatalf("detail handoff lost metadata: %+v", got)
	}
	// A dormant source never exports its defaults, through either handoff (SBP-D26 guard).
	check.Sources[0].Dormant = true
	if got := check.ApprovedDefaultRootDetails()["aws"]; len(got) != 0 {
		t.Fatalf("dormant source exported defaults through details: %+v", got)
	}
	if got := check.ApprovedDefaultRoots()["aws"]; len(got) != 0 {
		t.Fatalf("dormant source exported defaults through ApprovedDefaultRoots: %v", got)
	}
	if got := compareScope(check, scopeRecord{}, sourcesRecord{}).approvedDefaultRoots["aws"]; len(got) != 0 {
		t.Fatalf("dormant source exported defaults through compareScope: %+v", got)
	}
}

func TestDefaultCallRootsRemoteRootsNeverDerive(t *testing.T) {
	remotes := awsDeclaredScope()
	remotes.Roots = "remotes"
	if got := DefaultCallRoots("aws", remotes, []ScopedBrokerScope{userScope("s3://demo-bucket/team/", []string{"read"}, nil)}, nil); len(got) != 0 {
		t.Fatalf("DefaultCallRoots = %+v, want none for a remotes scope", got)
	}
}

// awsReadCellsBroker is an aws-shaped declared-root broker with two read cells and one write cell.
func awsReadCellsBroker() *loopholedecl.CallBroker {
	return &loopholedecl.CallBroker{Source: "aws", Scope: awsDeclaredScope(), Cells: []loopholedecl.CallBrokerCell{
		{Name: "list", Kind: "read"}, {Name: "get", Kind: "read"}, {Name: "put", Kind: "write"},
	}}
}

// TestProjectDefaultCallRootsReadCellsNeverAndPolicyOnly pins AR-D3 against declared read cells:
// an explicit read-cell always token qualifies unless a covering never removes it, mixed read and
// write grants qualify on their read, on_request-only and never-only scopes never produce a default,
// a standing-read resource that fails the root grammar is policy-only and never a root, and
// provenance is kept.
func TestProjectDefaultCallRootsReadCellsNeverAndPolicyOnly(t *testing.T) {
	b := awsReadCellsBroker()
	cases := []struct {
		name  string
		scope ScopedBrokerScope
		want  bool
	}{
		{"explicit read cell survives never on sibling cell", ScopedBrokerScope{Alias: "team", Source: "aws", Resource: "s3://demo-bucket/team/", Layer: "ceiling", Selected: true, Always: []string{"read.list"}, Never: []string{"read.get"}}, true},
		{"explicit read cell survives broad never", ScopedBrokerScope{Alias: "team", Source: "aws", Resource: "s3://demo-bucket/team/", Layer: "ceiling", Selected: true, Always: []string{"read.list"}, Never: []string{"read"}}, true},
		{"mixed read and write grant still admits its read", ScopedBrokerScope{Alias: "team", Source: "aws", Resource: "s3://demo-bucket/team/", Layer: "ceiling", Selected: true, Always: []string{"read", "put"}}, true},
		{"broad read removed by broad never", ScopedBrokerScope{Alias: "team", Source: "aws", Resource: "s3://demo-bucket/team/", Layer: "ceiling", Selected: true, Always: []string{"read"}, Never: []string{"read"}}, false},
		{"broad read removed by every read cell", ScopedBrokerScope{Alias: "team", Source: "aws", Resource: "s3://demo-bucket/team/", Layer: "ceiling", Selected: true, Always: []string{"read"}, Never: []string{"read.list", "read.get"}}, false},
		{"write-only never roots", ScopedBrokerScope{Alias: "team", Source: "aws", Resource: "s3://demo-bucket/team/", Layer: "ceiling", Selected: true, Always: []string{"put"}}, false},
		{"on_request read never roots", ScopedBrokerScope{Alias: "team", Source: "aws", Resource: "s3://demo-bucket/team/", Layer: "ceiling", Selected: true, OnRequest: []string{"read.list"}}, false},
		{"never-only read never roots", ScopedBrokerScope{Alias: "team", Source: "aws", Resource: "s3://demo-bucket/team/", Layer: "ceiling", Selected: true, Never: []string{"read.list"}}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			roots, policy := ProjectDefaultCallRoots("aws", b, []ScopedBrokerScope{tc.scope})
			if (len(roots) == 1) != tc.want || len(policy) != 0 {
				t.Fatalf("ProjectDefaultCallRoots = %+v / %+v, want admitted=%v", roots, policy, tc.want)
			}
		})
	}
	bad := ScopedBrokerScope{Alias: "team", Source: "aws", Resource: "s3://demo-bucket/team/get", Layer: "ceiling", Selected: true, Always: []string{"read.list"}}
	roots, policy := ProjectDefaultCallRoots("aws", b, []ScopedBrokerScope{bad})
	if len(roots) != 0 || len(policy) != 1 || policy[0].Resource != bad.Resource || policy[0].Alias != "team" {
		t.Fatalf("standing read outside the root grammar not policy-only: roots=%+v policy=%+v", roots, policy)
	}
	scope := ScopedBrokerScope{Alias: "team", Source: "aws", Resource: "s3://demo-bucket/team/", Layer: "ceiling", Selected: true,
		Always: []string{"read.list"}, Origins: map[string][]string{"resource": {"/home/u/.config/yolo-jail/config.toml"}, "allow": {"/home/u/.config/yolo-jail/config.toml"}}}
	roots, _ = ProjectDefaultCallRoots("aws", b, []ScopedBrokerScope{scope})
	if len(roots) != 1 || !reflect.DeepEqual(roots[0].Files, []string{"/home/u/.config/yolo-jail/config.toml"}) || roots[0].Origin != DefaultCallRootOrigin || roots[0].Alias != "team" {
		t.Fatalf("provenance not carried: %+v", roots)
	}
	if roots, policy := ProjectDefaultCallRoots("aws", &loopholedecl.CallBroker{Source: "aws", Scope: loopholedecl.CallBrokerScope{Roots: "remotes"}}, []ScopedBrokerScope{scope}); len(roots) != 0 || len(policy) != 0 {
		t.Fatalf("remotes scope derived roots: %+v %+v", roots, policy)
	}
}

// TestComposeCallRootsNestedSuppressionAndBucketEquivalence pins AR-D4: an exact duplicate keeps
// workspace provenance, a user default covered by a workspace ancestor is suppressed with its cover
// named, bucket spellings are equivalent, a broader default over a narrower workspace root stays
// effective, and identical defaults across aliases collapse to one effective root.
func TestComposeCallRootsNestedSuppressionAndBucketEquivalence(t *testing.T) {
	b := awsReadCellsBroker()
	defaults := []DefaultCallRoot{
		{Source: "aws", Resource: "s3://demo-bucket/team/", Alias: "team", Origin: DefaultCallRootOrigin},
		{Source: "aws", Resource: "s3://other/", Alias: "other", Origin: DefaultCallRootOrigin},
		{Source: "aws", Resource: "s3://bkt", Alias: "bkt", Origin: DefaultCallRootOrigin},
		{Source: "aws", Resource: "s3://wide/", Alias: "wide", Origin: DefaultCallRootOrigin},
		{Source: "aws", Resource: "s3://free/", Alias: "free-a", Origin: DefaultCallRootOrigin, Files: []string{"/a.toml"}},
		{Source: "aws", Resource: "s3://free/", Alias: "free-b", Origin: DefaultCallRootOrigin, Files: []string{"/b.toml"}},
	}
	workspace := []string{"s3://demo-bucket/", "s3://other/", "s3://bkt/", "s3://wide/team/"}
	got := ComposeCallRoots(b, workspace, defaults)
	var effective []string
	for _, r := range got.Effective {
		effective = append(effective, r.Resource+"="+r.Origin)
	}
	wantEffective := []string{"s3://demo-bucket/=" + WorkspaceApprovedCallRootOrigin, "s3://other/=" + WorkspaceApprovedCallRootOrigin,
		"s3://bkt/=" + WorkspaceApprovedCallRootOrigin, "s3://wide/team/=" + WorkspaceApprovedCallRootOrigin,
		"s3://free/=" + DefaultCallRootOrigin, "s3://wide/=" + DefaultCallRootOrigin}
	if !reflect.DeepEqual(effective, wantEffective) {
		t.Fatalf("effective roots = %v, want %v", effective, wantEffective)
	}
	if free := got.Effective[len(got.Effective)-2]; free.Resource != "s3://free/" || free.Alias != "free-a" || !reflect.DeepEqual(free.Files, []string{"/a.toml", "/b.toml"}) {
		t.Fatalf("cross-alias default not collapsed with merged files: %+v", free)
	}
	if len(got.Duplicates) != 1 || got.Duplicates[0].Default.Resource != "s3://other/" {
		t.Fatalf("exact duplicate not recorded: %+v", got.Duplicates)
	}
	if len(got.Suppressed) != 2 || got.Suppressed[0].Default.Resource != "s3://bkt" || got.Suppressed[0].CoveredBy != "s3://bkt/" ||
		got.Suppressed[1].Default.Resource != "s3://demo-bucket/team/" || got.Suppressed[1].CoveredBy != "s3://demo-bucket/" {
		t.Fatalf("suppression not named: %+v", got.Suppressed)
	}
}

// TestComposeCallRootsAliasIsInputOrderIndependent pins AR-D4's deterministic dedupe: the alias
// retained for a default declared under several aliases is the first in (alias, resource) order,
// whichever order the defaults arrive in.
func TestComposeCallRootsAliasIsInputOrderIndependent(t *testing.T) {
	b := awsReadCellsBroker()
	forward := []DefaultCallRoot{
		{Source: "aws", Resource: "s3://free/", Alias: "free-a", Origin: DefaultCallRootOrigin, Files: []string{"/a.toml"}},
		{Source: "aws", Resource: "s3://free/", Alias: "free-b", Origin: DefaultCallRootOrigin, Files: []string{"/b.toml"}},
	}
	reversed := []DefaultCallRoot{forward[1], forward[0]}
	gotF := ComposeCallRoots(b, nil, forward)
	gotR := ComposeCallRoots(b, nil, reversed)
	if !reflect.DeepEqual(gotF, gotR) {
		t.Fatalf("composition depends on input order:\nforward  %+v\nreversed %+v", gotF, gotR)
	}
	if len(gotR.Effective) != 1 || gotR.Effective[0].Alias != "free-a" {
		t.Fatalf("retained alias = %+v, want free-a", gotR.Effective)
	}
}
