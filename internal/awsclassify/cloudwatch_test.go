package awsclassify

import (
	"reflect"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/callbroker"
)

func TestCEHourlyGranularityAndISO8601Timestamps(t *testing.T) {
	// Hourly Cost Explorer with ISO-8601 UTC timestamps is admitted on get-cost-and-usage.
	a := Classify(input([]string{"ce://host-login"},
		"ce", "get-cost-and-usage",
		"--time-period", "Start=2026-12-18T00:00:00Z,End=2026-12-18T02:00:00Z",
		"--granularity", "HOURLY",
		"--metrics", "UsageQuantity", "UnblendedCost",
	))
	if a.Refused != nil || a.Classification == nil {
		t.Fatalf("hourly CE query refused: %+v", a)
	}
	want := []string{
		"ce", "get-cost-and-usage",
		"--time-period", "Start=2026-12-18T00:00:00Z,End=2026-12-18T02:00:00Z",
		"--granularity", "HOURLY",
		"--metrics", "UnblendedCost", "UsageQuantity",
		"--output", "json", "--no-paginate",
	}
	if !reflect.DeepEqual(a.Classification.Argv, want) {
		t.Fatalf("argv = %v, want %v", a.Classification.Argv, want)
	}

	// Inverted hourly timestamps must be refused.
	bad := Classify(input([]string{"ce://host-login"},
		"ce", "get-cost-and-usage",
		"--time-period", "Start=2026-12-18T02:00:00Z,End=2026-12-18T02:00:00Z",
		"--granularity", "HOURLY",
		"--metrics", "UnblendedCost",
	))
	if bad.Refused == nil || bad.Refused.Class != "unsupported" {
		t.Fatalf("equal hourly timestamps admitted: %+v", bad)
	}

	// get-cost-forecast still refuses HOURLY.
	fc := Classify(input([]string{"ce://host-login"},
		"ce", "get-cost-forecast",
		"--time-period", "Start=2026-12-18,End=2026-12-19",
		"--granularity", "HOURLY",
		"--metric", "UNBLENDED_COST",
	))
	if fc.Refused == nil || fc.Refused.Class != "unsupported" {
		t.Fatalf("hourly forecast admitted: %+v", fc)
	}
}

func TestCloudWatchBedrockFencingAndOperations(t *testing.T) {
	// 1. get-metric-statistics fenced to cloudwatch://AWS/Bedrock.
	req := input([]string{"cloudwatch://AWS/Bedrock"},
		"cloudwatch", "get-metric-statistics",
		"--namespace", "AWS/Bedrock",
		"--metric-name", "InputTokenCount",
		"--start-time", "2026-12-18T00:00:00Z",
		"--end-time", "2026-12-18T01:00:00Z",
		"--period", "300",
		"--statistics", "Sum",
		"--dimensions", "Name=ModelId,Value=global.anthropic.claude-opus-4-6-v1",
	)
	req.Version = typedProtocolVersion
	a := Classify(req)
	if a.Refused != nil || a.Classification == nil {
		t.Fatalf("bedrock get-metric-statistics refused: %+v", a)
	}
	if a.Classification.ReadDescriptors[0].Cell != "get_metric_statistics" {
		t.Fatalf("cell = %q, want get_metric_statistics", a.Classification.ReadDescriptors[0].Cell)
	}
	wantChain := []callbroker.Resource{
		{Type: "cloudwatch_query", ID: "cloudwatch://AWS/Bedrock/get-metric-statistics"},
		{Type: "location", ID: "cloudwatch://AWS/Bedrock"},
	}
	if !reflect.DeepEqual(a.Classification.Reads[0], wantChain) {
		t.Fatalf("chain = %+v, want %+v", a.Classification.Reads[0], wantChain)
	}

	// Wrong namespace under AWS/Bedrock fence must be refused with class=scope.
	otherNS := Classify(input([]string{"cloudwatch://AWS/Bedrock"},
		"cloudwatch", "get-metric-statistics",
		"--namespace", "AWS/EC2",
		"--metric-name", "CPUUtilization",
		"--start-time", "2026-12-18T00:00:00Z",
		"--end-time", "2026-12-18T01:00:00Z",
		"--period", "300",
		"--statistics", "Average",
	))
	if otherNS.Refused == nil || otherNS.Refused.Class != "scope" {
		t.Fatalf("cross-namespace query admitted: %+v", otherNS)
	}

	// 2. get-metric-data with AWS/Bedrock namespace works under cloudwatch://AWS/Bedrock.
	queries := `[{"Id":"q1","MetricStat":{"Metric":{"Namespace":"AWS/Bedrock","MetricName":"OutputTokenCount","Dimensions":[{"Name":"ModelId","Value":"m1"}]},"Period":60,"Stat":"Sum"}}]`
	mdReq := input([]string{"cloudwatch://AWS/Bedrock"},
		"cloudwatch", "get-metric-data",
		"--metric-data-queries", queries,
		"--start-time", "2026-12-18T00:00:00Z",
		"--end-time", "2026-12-18T01:00:00Z",
	)
	mdReq.Version = typedProtocolVersion
	md := Classify(mdReq)
	if md.Refused != nil || md.Classification == nil {
		t.Fatalf("bedrock get-metric-data refused: %+v", md)
	}
	if md.Classification.ReadDescriptors[0].Cell != "get_metric_data" {
		t.Fatalf("cell = %q, want get_metric_data", md.Classification.ReadDescriptors[0].Cell)
	}

	// AccountId in MetricDataQueries must be refused (no cross-account escape).
	acct := Classify(input([]string{"cloudwatch://host-login"},
		"cloudwatch", "get-metric-data",
		"--metric-data-queries", `[{"Id":"q1","AccountId":"123456789012","MetricStat":{"Metric":{"Namespace":"AWS/Bedrock","MetricName":"Invocations"},"Period":60,"Stat":"Sum"}}]`,
		"--start-time", "2026-12-18T00:00:00Z",
		"--end-time", "2026-12-18T01:00:00Z",
	))
	if acct.Refused == nil || acct.Refused.Class != "unsupported" {
		t.Fatalf("AccountId query admitted: %+v", acct)
	}

	// 3. list-metrics with --namespace AWS/Bedrock allowed under fence; without --namespace requires host-login.
	lmFenced := Classify(input([]string{"cloudwatch://AWS/Bedrock"}, "cloudwatch", "list-metrics", "--namespace", "AWS/Bedrock"))
	if lmFenced.Refused != nil || lmFenced.Classification == nil {
		t.Fatalf("fenced list-metrics refused: %+v", lmFenced)
	}
	lmUnfenced := Classify(input([]string{"cloudwatch://AWS/Bedrock"}, "cloudwatch", "list-metrics"))
	if lmUnfenced.Refused == nil || lmUnfenced.Refused.Class != "scope" {
		t.Fatalf("unscoped list-metrics admitted under namespace fence: %+v", lmUnfenced)
	}
	lmHost := Classify(input([]string{"cloudwatch://host-login"}, "cloudwatch", "list-metrics"))
	if lmHost.Refused != nil || lmHost.Classification == nil {
		t.Fatalf("host-login list-metrics refused: %+v", lmHost)
	}

	// 4. Credential/region/endpoint flags and mutating CloudWatch ops stay refused.
	for _, argv := range [][]string{
		{"cloudwatch", "list-metrics", "--profile", "other"},
		{"cloudwatch", "list-metrics", "--region", "us-west-2"},
		{"cloudwatch", "list-metrics", "--endpoint-url", "https://evil.example"},
	} {
		r := Classify(input([]string{"cloudwatch://host-login"}, argv...))
		if r.Refused == nil || r.Refused.Class != "credential" {
			t.Fatalf("credential flag %v not refused as credential: %+v", argv, r)
		}
	}
	mut := Classify(input([]string{"cloudwatch://host-login"}, "cloudwatch", "put-metric-data", "--namespace", "AWS/Bedrock"))
	if mut.Refused == nil || mut.Refused.Class != "unsupported" {
		t.Fatalf("put-metric-data admitted: %+v", mut)
	}
	if !strings.Contains(mut.Refused.NextStep, "get-metric-statistics") {
		t.Fatalf("unexpected next step: %q", mut.Refused.NextStep)
	}
}
