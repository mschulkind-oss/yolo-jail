package run

import (
	"reflect"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
)

// TestLaunchSuppressesNestedUserDefaultUnderWorkspaceRoot pins AR-D4: a user default nested
// under a workspace-approved root is suppressed, so it contributes no read-only root.
func TestLaunchSuppressesNestedUserDefaultUnderWorkspaceRoot(t *testing.T) {
	decl := &loopholedecl.CallBroker{Source: "aws", Front: "cli", Program: "aws",
		Scope: loopholedecl.CallBrokerScope{Nesting: "segment", Separator: "/", Anchors: []string{"s3://"}}}
	got := composeDefaultReadOnlyRoots(decl, []string{"s3://ws/"},
		[]config.DefaultCallRoot{{Resource: "s3://ws/logs/", Alias: "logs"}, {Resource: "s3://pub/", Alias: "pub"}})
	if !reflect.DeepEqual(got, []string{"s3://pub/"}) {
		t.Fatalf("read-only roots = %v; a nested default under a workspace root must be suppressed", got)
	}
}
