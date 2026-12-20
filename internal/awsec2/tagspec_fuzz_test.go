package awsec2

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"
)

func FuzzTagSpecifications(f *testing.F) {
	f.Fuzz(func(t *testing.T, raw string) {
		fence := testFence()
		args, caller, err := takeTagSpecifications([]string{"ec2", "run-instances", "--tag-specifications=" + raw}, fence)
		if err != nil {
			return
		}
		if !reflect.DeepEqual(args, []string{"ec2", "run-instances"}) {
			t.Fatalf("caller flag survived: %q", args)
		}
		mandatory := MandatoryTags(fence, time.Date(2026, 12, 17, 22, 0, 0, 0, time.UTC))
		result, err := withMandatoryTagSpecifications(args, caller, []string{"instance", "volume"}, mandatory)
		if err != nil {
			return
		} // Duplicate caller tag keys are refused.
		got := mergedTagSpecs(t, result.Argv)
		for _, resource := range []string{"instance", "volume"} {
			for _, tag := range mandatory {
				if got[resource][tag.Key] != tag.Value {
					t.Fatalf("mandatory tag lost: %v", got)
				}
			}
		}
		for _, spec := range caller {
			for _, tag := range spec.Tags {
				if tag.Key == "ExpiresAt" {
					t.Fatal("caller TTL tag accepted")
				}
				if _, reserved := fence.Tags[tag.Key]; reserved {
					t.Fatal("caller ownership tag accepted")
				}
				if got[spec.ResourceType][tag.Key] != tag.Value {
					t.Fatalf("caller tag changed: %v", got)
				}
			}
		}
		encoded, err := json.Marshal(caller)
		if err != nil {
			t.Fatal(err)
		}
		roundTrip, err := parseTagSpecifications(string(encoded))
		if err != nil || !reflect.DeepEqual(caller, roundTrip) {
			t.Fatalf("tag specification round trip changed: %q -> %q, %v", caller, roundTrip, err)
		}
	})
}
