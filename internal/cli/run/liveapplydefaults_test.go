package run

import (
	"reflect"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
)

// TestLiveApplyPreservesAndSuppressesDefaultCallRoots pins c5's composition as the live apply
// uses it: a user default disjoint from the approved repositories is kept, and one nested under
// an approved repository is dropped (AR-D4), so the /2 write never holds an overlapping pair.
func TestLiveApplyPreservesAndSuppressesDefaultCallRoots(t *testing.T) {
	decl := &loopholedecl.CallBroker{Source: "aws", Front: "cli", Program: "aws",
		Scope: loopholedecl.CallBrokerScope{Nesting: "segment", Separator: "/", Anchors: []string{"s3://"}}}
	got := composeDefaultReadOnlyRoots(decl, []string{"s3://ws/"}, []config.DefaultCallRoot{
		{Resource: "s3://ws/docs/", Alias: "docs"},
		{Resource: "s3://pub/", Alias: "public"},
	})
	if !reflect.DeepEqual(got, []string{"s3://pub/"}) {
		t.Fatalf("composed defaults = %v; want only the disjoint s3://pub/", got)
	}
}
