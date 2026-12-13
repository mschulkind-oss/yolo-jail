package callbroker

import (
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerpolicy"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
)

func TestSelectRoutedContextDefaultRouteRespectsRouteAnchors(t *testing.T) {
	matcher, err := brokerpolicy.NewScopeMatcher("segment", "/", []string{"s3://", "ce://"})
	if err != nil {
		t.Fatal(err)
	}
	policy, err := brokerpolicy.NewPolicy(
		"aws",
		matcher,
		[]brokerpolicy.Cell{
			{Name: "get_objects", Kind: brokerpolicy.Read},
			{Name: "get_cost_and_usage", Kind: brokerpolicy.Read},
		},
		true, false, nil, nil,
		[]brokerpolicy.Route{{Source: "aws", Scope: "", Context: "work", Origin: "allow.aws.context"}},
	)
	if err != nil {
		t.Fatal(err)
	}
	declared := &loopholedecl.CallBrokerContext{
		Fields:       map[string]string{"profile": "AWS_PROFILE"},
		Unset:        []string{"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN"},
		RouteAnchors: []string{"s3://"},
	}
	routing := config.BrokerRouting{
		Policy: policy,
		Contexts: map[string]config.BrokerExecutionContext{
			"work": {Name: "work", Source: "aws", Selected: true, Fields: map[string]string{"profile": "work-ro"}},
		},
	}

	s3Op := brokerpolicy.Operation{
		Source: "aws", Kind: brokerpolicy.Read, Cell: "get_objects",
		Chain: []brokerpolicy.Resource{{Type: "object", ID: "s3://acme/file.txt"}, {Type: "location", ID: "s3://acme/"}},
	}
	rc, err := selectRoutedContext("aws", "decl-hash", declared, routing, []brokerpolicy.Operation{s3Op})
	if err != nil || rc == nil || rc.Name != "work" {
		t.Fatalf("S3 op with default route = %+v, %v; want work", rc, err)
	}

	ceOp := brokerpolicy.Operation{
		Source: "aws", Kind: brokerpolicy.Read, Cell: "get_cost_and_usage",
		Chain: []brokerpolicy.Resource{{Type: "location", ID: "ce://host-login"}},
	}
	ceRC, err := selectRoutedContext("aws", "decl-hash", declared, routing, []brokerpolicy.Operation{ceOp})
	if err != nil || ceRC != nil {
		t.Fatalf("CE op outside route_anchors must stay in default context, got %+v, %v", ceRC, err)
	}
}
