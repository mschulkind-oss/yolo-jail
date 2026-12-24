package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerpolicy"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
)

// The shipped AWS declaration owns the route: profile selects AWS_PROFILE, the three
// static credential names are unset, and only s3:// scopes are routable (F1, F4, F10).
func TestCurrentBrokerRoutingReadsTheShippedAWSDeclaration(t *testing.T) {
	scopedPolicyFixture(t, `packs = ["aws"]
[contexts.finance]
source = "aws"
profile = "finance-ro"
[contexts.team]
source = "aws"
profile = "team-ro"
[scopes.bucket]
source = "aws"
resource = "s3://a/"
context = "finance"
[scopes.team]
source = "aws"
resource = "s3://a/team/"
context = "team"
`, "")
	routing, err := CurrentBrokerRouting("aws")
	if err != nil {
		t.Fatal(err)
	}
	op := func(ids ...string) brokerpolicy.Operation {
		chain := make([]brokerpolicy.Resource, len(ids))
		for i, id := range ids {
			chain[i] = brokerpolicy.Resource{Type: "object", ID: id}
		}
		return brokerpolicy.Operation{Source: "aws", Kind: brokerpolicy.Read, Cell: "get_objects", Chain: chain}
	}
	if route, ok := routing.Policy.RouteFor(op("s3://a/team/x", "s3://a/team/", "s3://a/")); !ok || route.Context != "team" || route.Scope != "s3://a/team/" {
		t.Fatalf("the longer route must select: %+v %v", route, ok)
	}
	if route, ok := routing.Policy.RouteFor(op("s3://a/other/x", "s3://a/")); !ok || route.Context != "finance" {
		t.Fatalf("the broad route must select: %+v %v", route, ok)
	}
	if _, ok := routing.Policy.RouteFor(op("s3://b/x", "s3://b")); ok {
		t.Fatal("a call under no route has the default context")
	}
	if c := routing.Contexts["finance"]; c.Fields["profile"] != "finance-ro" {
		t.Fatalf("context field lost: %+v", routing.Contexts)
	}
}

func TestCloudWatchBedrockRouteSelectsProfileContext(t *testing.T) {
	scopedPolicyFixture(t, `packs = ["aws"]
[contexts.bedrock]
source = "aws"
profile = "bedrock-ro"
[scopes.bedrock_cw]
source = "aws"
resource = "cloudwatch://AWS/Bedrock"
context = "bedrock"
`, `[call_roots]
aws = ["cloudwatch://AWS/Bedrock"]
`)
	routing, err := CurrentBrokerRouting("aws")
	if err != nil {
		t.Fatalf("cloudwatch route rejected: %v", err)
	}
	op := brokerpolicy.Operation{
		Source: "aws",
		Kind:   brokerpolicy.Read,
		Cell:   "get_metric_statistics",
		Chain: []brokerpolicy.Resource{
			{Type: "cloudwatch_query", ID: "cloudwatch://AWS/Bedrock/get-metric-statistics"},
			{Type: "location", ID: "cloudwatch://AWS/Bedrock"},
		},
	}
	if route, ok := routing.Policy.RouteFor(op); !ok || route.Context != "bedrock" {
		t.Fatalf("cloudwatch://AWS/Bedrock route did not select bedrock context: %+v %v", route, ok)
	}
}

func TestCurrentBrokerRoutingRefusesWhatCheckRefuses(t *testing.T) {
	for _, tc := range []struct{ name, user, want string }{
		{"F10-ec2-route", `packs = ["aws"]
[contexts.finance]
source = "aws"
profile = "finance-ro"
[scopes.ec2]
source = "aws"
resource = "ec2://bench"
context = "finance"
`, "route_anchors"},
		{"F10-undeclared-field", `packs = ["aws"]
[contexts.finance]
source = "aws"
region = "us-east-1"
[scopes.bucket]
source = "aws"
resource = "s3://a/"
context = "finance"
`, "undeclared"},
		{"F15-control", "packs = [\"aws\"]\n[contexts.finance]\nsource = \"aws\"\nprofile = \"a\\nb\"\n[scopes.bucket]\nsource = \"aws\"\nresource = \"s3://a/\"\ncontext = \"finance\"\n", "control"},
		{"F10-source-without-a-context-block", "packs = [\"circleci\"]\n[contexts.team]\nsource = \"circleci\"\nprofile = \"p\"\n", "declares no context block"},
		{"F4-two-routes-at-one-scope", `packs = ["aws"]
[contexts.finance]
source = "aws"
profile = "finance-ro"
[scopes.one]
source = "aws"
resource = "s3://a/"
context = "finance"
[scopes.two]
source = "aws"
resource = "s3://a/"
context = "finance"
`, "same source/resource"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			scopedPolicyFixture(t, tc.user, "")
			if _, err := CurrentBrokerRouting(strings.SplitN(strings.Split(tc.user, "source = \"")[1], "\"", 2)[0]); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error=%v want %s", err, tc.want)
			}
		})
	}
}

// F8: a workspace file cannot write a route or a context: the load refuses it, naming the
// user config. CurrentBrokerRouting also never reads the workspace.
func TestWorkspaceCannotWriteARouteOrContext(t *testing.T) {
	scopedPolicyFixture(t, "packs = [\"aws\"]\n[contexts.finance]\nsource = \"aws\"\nprofile = \"finance-ro\"\n", "")
	for name, project := range map[string]string{
		"route":   "[scopes.team]\nsource = \"aws\"\nresource = \"s3://a/\"\ncontext = \"finance\"\n",
		"context": "[contexts.finance]\nsource = \"aws\"\nprofile = \"workspace-chosen\"\n",
	} {
		t.Run(name, func(t *testing.T) {
			workspace := t.TempDir()
			if err := os.WriteFile(filepath.Join(workspace, WorkspaceTOMLConfigName), []byte(project), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := LoadReadableConfig(workspace, true, func(string) {}); err == nil || !strings.Contains(err.Error(), "user") {
				t.Fatalf("a workspace %s loaded: %v", name, err)
			}
		})
	}
	routing, err := CurrentBrokerRouting("aws")
	if err != nil {
		t.Fatal(err)
	}
	op := brokerpolicy.Operation{Source: "aws", Kind: brokerpolicy.Read, Cell: "get_objects", Chain: []brokerpolicy.Resource{{Type: "object", ID: "s3://a/x"}, {Type: "location", ID: "s3://a"}}}
	if _, routed := routing.Policy.RouteFor(op); routed {
		t.Fatal("a route selected without any user route")
	}
}

// The snapshot seam materializes the gate-approved asks in memory and resolves them with
// one fresh host read: a scoped read ask of false under s3://a/ refuses a read there,
// leaves a read elsewhere alone, and the routing returned is the same generation's.
func TestCurrentSnapshotPolicyMaterializesScopedAsksWithoutWorkspaceConfig(t *testing.T) {
	scopedPolicyFixture(t, `packs = ["aws"]
[allow.aws]
always = ["read"]
[contexts.finance]
source = "aws"
profile = "finance-ro"
[scopes.bucket]
source = "aws"
resource = "s3://a/"
context = "finance"
`, "")
	asks := brokerscope.WorkspaceAsks{SourceRead: "true", Requests: json.RawMessage(`{}`), Scopes: []brokerscope.WorkspaceAskScope{
		{Alias: "denied", Resource: "s3://a/secret/", Requests: json.RawMessage(`{"read":false}`)},
	}}
	policy, routing, err := CurrentSnapshotPolicy("aws", asks)
	if err != nil {
		t.Fatal(err)
	}
	read := func(ids ...string) brokerpolicy.Operation {
		chain := make([]brokerpolicy.Resource, len(ids))
		for i, id := range ids {
			chain[i] = brokerpolicy.Resource{Type: "object", ID: id}
		}
		return brokerpolicy.Operation{Source: "aws", Kind: brokerpolicy.Read, Cell: "get_objects", Chain: chain}
	}
	if got := policy.Decide([]brokerpolicy.Operation{read("s3://a/secret/x", "s3://a/secret/", "s3://a/")}, "w", nil).Decision; got != brokerpolicy.Refuse {
		t.Fatalf("the scoped ask must refuse the read under its resource, got %v", got)
	}
	if got := policy.Decide([]brokerpolicy.Operation{read("s3://a/open/x", "s3://a/")}, "w", nil).Decision; got != brokerpolicy.Run {
		t.Fatalf("a read outside the scoped ask must run, got %v", got)
	}
	if routing.Contexts["finance"].Fields["profile"] != "finance-ro" {
		t.Fatalf("routing must come from the same generation: %+v", routing.Contexts)
	}
	if _, _, err := CurrentSnapshotPolicy("aws", brokerscope.WorkspaceAsks{SourceRead: "true", Requests: json.RawMessage(`[]`)}); err == nil {
		t.Fatal("a non-table requests block must be refused")
	}
}

func TestAWSCostExplorerScopeRoutesNamedProfileContext(t *testing.T) {
	scopedPolicyFixture(t, `packs = ["aws"]
[contexts.billing]
source = "aws"
profile = "billing-ro"
[scopes.ce]
source = "aws"
resource = "ce://host-login"
context = "billing"
allow.always = ["read"]
`, "")
	_, routing, err := CurrentSnapshotPolicy("aws", brokerscope.WorkspaceAsks{SourceRead: "true", Requests: json.RawMessage(`{}`)})
	if err != nil {
		t.Fatalf("ce://host-login with named AWS profile context must be accepted: %v", err)
	}
	if routing.Contexts["billing"].Fields["profile"] != "billing-ro" {
		t.Fatalf("expected billing context profile=billing-ro, got %+v", routing.Contexts)
	}
}

// A host table for a subsystem this binary does not know (a newer yolo's, or an older one's
// after a downgrade) names no broker here, so it cannot widen the aws route. The live
// per-broker reload skips it rather than refusing every aws call.
func TestCurrentBrokerRoutingIgnoresUnrelatedUnknownAllowTable(t *testing.T) {
	scopedPolicyFixture(t, `packs = ["aws"]
[allow.future_subsystem]
on_request = ["foo"]
[contexts.finance]
source = "aws"
profile = "finance-ro"
`, "")
	routing, err := CurrentBrokerRouting("aws")
	if err != nil {
		t.Fatalf("an unrelated unknown allow table must not refuse the aws reload: %v", err)
	}
	if routing.Contexts["finance"].Fields["profile"] != "finance-ro" {
		t.Fatalf("routing must still load: %+v", routing.Contexts)
	}
}

// The live reload still refuses an unknown table for the source it routes: an allowance that
// names aws while no selected pack declares aws must not be dropped from aws's own resolution.
func TestCurrentBrokerRoutingRefusesUnknownAllowTableForItsOwnSource(t *testing.T) {
	scopedPolicyFixture(t, `packs = ["git"]
[allow.aws]
on_request = ["read"]
`, "")
	if _, err := CurrentBrokerRouting("aws"); err == nil || !strings.Contains(err.Error(), "allow.aws names no declared broker source or pack") {
		t.Fatalf("an undeclared allow.aws for the routed source must stay refused, got %v", err)
	}
}
