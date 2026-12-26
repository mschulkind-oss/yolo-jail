package awsclassify

import (
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/callbroker"
)

// ce://host-login admits a read from a user-derived default root (OQ-AR2 read admission).
func TestCEAdmitsDefaultReadOnlyRoot(t *testing.T) {
	in := callbroker.CLIInput{Version: protocolVersion, Front: "cli", StdinSHA256: testDigest,
		Argv:                 []string{"ce", "get-cost-and-usage", "--time-period", "Start=2026-01-01,End=2026-02-01", "--granularity", "MONTHLY", "--metrics", "UnblendedCost"},
		DefaultReadOnlyRoots: []string{"ce://host-login"}}
	if ans := Classify(in); ans.Refused != nil || ans.Classification == nil {
		t.Fatalf("default ce://host-login refused a read: %+v", ans)
	}
}

// With YOLO_AWS_FENCE unset, one workspace fence wins over default fences; with two workspace
// fences the selector stays required.
func TestEC2SingleWorkspaceFenceWinsOverDefaultReadOnlyFences(t *testing.T) {
	in := ec2Input([]string{"ec2://bench"}, "ec2", "describe-instances")
	in.DefaultReadOnlyRoots = []string{"ec2://other"}
	if name, root, msg := parseEC2FenceRoot(in); msg != "" || name != "bench" || root != "ec2://bench" {
		t.Fatalf("single workspace fence lost to defaults: %q %q %q", name, root, msg)
	}
	in.Roots = []string{"ec2://bench", "ec2://extra"}
	if _, _, msg := parseEC2FenceRoot(in); msg == "" {
		t.Fatal("two workspace fences chose one without YOLO_AWS_FENCE")
	}
	in.Roots = nil
	in.DefaultReadOnlyRoots = []string{"ec2://other"}
	if name, _, msg := parseEC2FenceRoot(in); msg != "" || name != "other" {
		t.Fatalf("sole default fence not selected: %q %q", name, msg)
	}
	in.AWSFence = "other"
	if _, _, msg := parseEC2FenceRoot(in); msg != "" {
		t.Fatalf("explicit default fence refused: %q", msg)
	}
}

// Workspace CloudWatch roots are consulted before default read-only roots.
func TestCloudWatchPrefersWorkspaceRootsOverDefaultReadOnlyRoots(t *testing.T) {
	root, ok := cwMatchRoot([]string{"cloudwatch://host-login"}, []string{"AWS/Bedrock"})
	if !ok || root != "cloudwatch://host-login" {
		t.Fatalf("workspace host-login not matched: %q %v", root, ok)
	}
	if root, ok := cwMatchRoot(nil, []string{"AWS/Bedrock"}); ok {
		t.Fatalf("default-only namespace matched without a default pass: %q", root)
	}
	in := input([]string{"cloudwatch://host-login"}, "cloudwatch", "get-metric-statistics", "--namespace", "AWS/Bedrock", "--metric-name", "Invocations", "--start-time", "2026-01-01T00:00:00Z", "--end-time", "2026-01-02T00:00:00Z", "--period", "3600", "--statistics", "Sum")
	in.DefaultReadOnlyRoots = []string{"cloudwatch://AWS/Bedrock"}
	if ans := Classify(in); ans.Refused != nil || ans.Classification == nil {
		t.Fatalf("workspace host-login refused CloudWatch read: %+v", ans)
	}
}
