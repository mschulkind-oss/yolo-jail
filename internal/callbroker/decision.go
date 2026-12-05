package callbroker

import (
	"crypto/sha256"
	"fmt"
	"slices"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
)

// Verdict describes the same classified call in evaluate and act mode. It is not
// permission to dispatch: act must check live authority at its effect boundary.
type Verdict struct {
	Verdict   string `json:"verdict"`
	Rule      string `json:"rule"`
	Next      string `json:"next,omitempty"`
	Digest    string `json:"digest,omitempty"`
	RequestID string `json:"request_id,omitempty"`
}

func callRequest(source, workspace, jail, start, launch string, c Classification, stdin []byte) brokerstore.Request {
	q := brokerstore.Request{Workspace: workspace, Jail: jail, Start: start, LaunchID: launch,
		Set: source, Repo: source, Argv: slices.Clone(c.Argv), StdinDigest: fmt.Sprintf("%x", sha256.Sum256(stdin))}
	for _, write := range c.Writes {
		item := brokerstore.CallWrite{Cell: write.Cell}
		if len(write.Candidates) != 0 {
			// A withheld lookup left several cells; bundleSubjects narrows them to the ones not refused.
			item = brokerstore.CallWrite{Cell: write.Candidates[0], Role: brokerstore.RoleWithheldWrite, Candidates: slices.Clone(write.Candidates)}
		}
		for _, resource := range write.Chain {
			item.Chain = append(item.Chain, brokerstore.CallResource{Type: resource.Type, ID: resource.ID})
		}
		q.CallWrites = append(q.CallWrites, item)
	}
	q.Digest = brokerstore.CommandDigest(q)
	return q
}

// decideCall is pure. Every classified write must run; one refused write
// refuses the whole call, otherwise any asking write makes the whole call ask.
// An absent policy is not an implicit grant. EffectiveCells must be the frozen
// gate result, never reconstructed from mutable workspace config at call time.
func decideCall(call Classification, cells map[string]config.CallBrokerCellPolicy, working []brokerstore.WorkingEntry, workspace, source string, now time.Time) Verdict {
	if len(call.Reads)+len(call.Writes) == 0 {
		return Verdict{Verdict: "refused", Rule: "the pack found nothing this command would change", Next: "The pack found nothing this command would change, so nothing ran. This is a bug in the pack: report it to the pack's author. Running it again will fail the same way."}
	}
	if len(call.Writes) == 0 {
		return Verdict{Verdict: "runs", Rule: "standing read"}
	}
	out := Verdict{Verdict: "runs", Rule: "every write is covered"}
	for _, write := range call.Writes {
		policy, ok := cells[write.Cell]
		if !ok || len(write.Chain) == 0 {
			return Verdict{Verdict: "refused", Rule: "the pack names a write or resource it does not declare", Next: "The pack names a write or resource it does not declare, so nothing ran. This is a bug in the pack: report it to the pack's author. Running it again will fail the same way."}
		}
		table := selectedWriteTable(write, working, workspace, source, now)
		timed := false
		chain := make([]brokerstore.CallResource, len(write.Chain))
		for i, resource := range write.Chain {
			chain[i] = brokerstore.CallResource{Type: resource.Type, ID: resource.ID}
		}
		for _, entry := range working {
			if !entry.LiveAt(now) || !brokerstore.SameWorkspace(entry.Workspace, workspace) || entry.Repo != source {
				continue
			}
			// A human's timed answer (BX-D17) covers exactly its cell on its whole chain; it
			// answers an ask and never overrides a table that refuses.
			if brokerstore.IsCallKind(entry.Kind) {
				if entry.Timed() && entry.Kind == brokerstore.WorkingCallPrefix+write.Cell && entry.Resource == brokerstore.CallResourceKey(chain) {
					timed = true
				}
				continue
			}
		}
		setting, ok := policy.Tables[table]
		if !ok || setting.Decision == "refuse" || setting.Request == "false" {
			return Verdict{Verdict: "refused", Rule: "this pack does not allow this change", Next: "This pack does not allow this change, so nothing ran. If the project should allow it, run the yolo request command for it, then ask the human to run yolo config apply on the host."}
		}
		if (setting.Decision != "run" || setting.Request == "ask") && !timed {
			out = Verdict{Verdict: "asks", Rule: "this change needs the human's approval", Next: "This change needs the human's approval. Ask the human to do this on the host."}
		}
	}
	return out
}
