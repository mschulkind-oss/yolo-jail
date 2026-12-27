package check

import (
	"bytes"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
)

// `yolo check --accept-config-changes` shows the skipped broker requests beside the changes it
// records, under the call-broker noun when the change is a call broker's (BSP-D4).
func TestCheckApprovalOutputNamesSkippedRequestsAndTheBrokerNoun(t *testing.T) {
	var buf bytes.Buffer
	r := &reporter{w: &buf}
	printRecordedGateChanges(r, config.ChangeReport{
		ScopeChanged: true,
		NonRepoScope: true,
		ScopeChanges: &config.ScopeChangeSet{Brokers: []config.BrokerScopeChange{{Label: "aws-broker", ResourceKind: "resources", FirstApproval: true}}, SkippedRequests: []string{
			"This project asks for these, and your config does not allow them:",
			"  – runs release-request.yml",
		}},
	})
	out := buf.String()
	if !strings.Contains(out, "Broker scope changed since the last approval") {
		t.Fatalf("the approval output does not name the broker scope:\n%s", out)
	}
	if strings.Contains(out, "Repository scope") || strings.Contains(out, "repository scope") {
		t.Fatalf("a call-broker change is named as repository scope:\n%s", out)
	}
	if !strings.Contains(out, "This project asks for these") || !strings.Contains(out, "runs release-request.yml") {
		t.Fatalf("the skipped requests are missing from the approval output:\n%s", out)
	}
}
