package run

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
)

// TestKeeperPlanPreservesDefaultCallRootAliases pins that a keeper handoff keeps each default's
// alias and origin, so the disclosure and the live apply name the same user [scopes.<alias>].
func TestKeeperPlanPreservesDefaultCallRootAliases(t *testing.T) {
	want := map[string][]config.DefaultCallRoot{"aws": {
		{Source: "aws", Resource: "s3://public/", Alias: "public", Origin: "user"},
		{Source: "aws", Resource: "s3://docs/", Alias: "docs", Origin: "user"},
	}}
	data, err := json.Marshal(keeperPlan{ApprovedDefaultRoots: want})
	if err != nil {
		t.Fatal(err)
	}
	var got keeperPlan
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.ApprovedDefaultRoots, want) {
		t.Fatalf("aliases lost across the keeper plan: got %v, want %v", got.ApprovedDefaultRoots, want)
	}
}
