package callbroker

import (
	"context"

	"github.com/mschulkind-oss/yolo-jail/internal/brokeraudit"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
)

// StoreAudit records only identifiers and the digest of a classified pack call.
// Neither original/canonical argv nor resource facts, roots, stdin, host paths
// or environment belong in a pack's required authorization audit.
func StoreAudit(log *brokeraudit.Log, source string) func(context.Context, string, brokerstore.Request, brokerstore.Grant) error {
	return func(ctx context.Context, kind string, q brokerstore.Request, g brokerstore.Grant) error {
		if kind == "working-set-joined" {
			// callbroker/joined.go emits working-set-joined with the triggering call's digest.
			return nil
		}
		outcome := "pending"
		reason := q.Reason
		switch kind {
		case "decision":
			outcome = "denied"
			if g.ID != "" {
				outcome = "allowed"
			}
		case "grant-used":
			outcome = "spent-before-dispatch"
		case "grant-ended":
			outcome = "ended"
			if r := g.EndedBy(); r != "" {
				reason = r
			}
		case "working-set-ended":
			outcome = "ended"
			if g.EndReason != "" {
				reason = g.EndReason
			}
		}
		jail := q.Jail
		if g.UsedBy != "" {
			jail = g.UsedBy
		}
		return log.RequiredContext(ctx, brokeraudit.Event{Event: kind, Service: source, Jail: jail,
			Set: "write", Outcome: outcome, Reason: reason, CommandDigest: q.Digest, Request: q.ID, Grant: g.ID})
	}
}
