package cli

import (
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/changetiming"
	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
)

// TestDriftReadsTheLiveBrokerAsksTagAndNoProof pins c5 for `yolo config drift`: a workspace scopes
// change is at the next restart without the live-broker-asks tag, and drift reads only the frozen
// tags, never a snapshot or a proof, so it cannot say applied now for a scopes change.
func TestDriftReadsTheLiveBrokerAsksTagAndNoProof(t *testing.T) {
	without := driftTimingContext("podman", true, nil)
	if without.LiveBrokerAsks || without.LiveScope {
		t.Fatalf("a jail without the tag must not claim live on_request or proved scope: %+v", without)
	}
	with := driftTimingContext("podman", true, []string{run.DriftLiveBrokerAsksTag})
	if !with.LiveBrokerAsks {
		t.Fatal("the live-broker-asks tag must reach the drift timing context")
	}
	if row, err := changetiming.Classify("on_request", without); err != nil || row.Outcome != changetiming.AtNextRestart {
		t.Errorf("on_request without the tag = %v, %v; want at next restart", row.Outcome, err)
	}
	if row, err := changetiming.Classify("on_request", with); err != nil || row.Outcome != changetiming.AppliedNow {
		t.Errorf("on_request with the tag = %v, %v; want applied now", row.Outcome, err)
	}
	if row, err := changetiming.Classify("scopes", without); err != nil || row.Outcome != changetiming.AtNextRestart {
		t.Errorf("scopes without proof = %v, %v; want at next restart", row.Outcome, err)
	}
	if row, err := changetiming.Classify("scopes", with); err != nil || row.Outcome != changetiming.AtNextRestart {
		t.Errorf("scopes with the tag but no proof = %v, %v; want at next restart", row.Outcome, err)
	}
}
