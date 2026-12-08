package brokercore

import (
	"context"

	"github.com/mschulkind-oss/yolo-jail/internal/brokeraudit"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
)

// StoreAudit is a request store's required audit hook for a source: each request filed, each
// decision and each grant spent becomes an audit event with `service` set to the source,
// written before the store's transaction commits.
func StoreAudit(log *brokeraudit.Log, service string) func(context.Context, string, brokerstore.Request, brokerstore.Grant) error {
	return func(ctx context.Context, kind string, q brokerstore.Request, g brokerstore.Grant) error {
		outcome := "pending"
		reason := q.Reason
		jail := q.Jail
		if jail == "" {
			jail = g.Jail
		}
		switch kind {
		case "decision":
			outcome = "denied"
			if g.ID != "" {
				outcome = "allowed"
			}
		case "grant-used":
			outcome = "spent-before-dispatch"
			// A grant is held by its workspace, so the jail spending it may not be the one that
			// filed its request (boundary-broker.md BB-D99); the event names the one spending it.
			if g.UsedBy != "" {
				jail = g.UsedBy
			}
		case "grant-ended":
			outcome = "ended"
			if r := g.EndedBy(); r != "" {
				reason = r
			}
		case "working-set-joined":
			outcome = "joined"
		case "working-set-ended":
			outcome = "ended"
			if g.EndReason != "" {
				reason = g.EndReason
			}
		}
		workspace := q.Workspace
		if workspace == "" {
			workspace = g.Workspace
		}
		set := q.Set
		if set == "" {
			set = g.Set
		}
		reqID := q.ID
		if reqID == "" {
			reqID = g.Request
		}
		return log.RequiredContext(ctx, brokeraudit.Event{
			Event:         kind,
			Service:       service,
			Jail:          jail,
			Workspace:     workspace,
			Argv:          q.Argv,
			Repo:          q.Repo,
			CommandDigest: q.Digest,
			StdinDigest:   q.StdinDigest,
			Set:           set,
			Kind:          g.Kind,
			Resource:      g.Resource,
			Reason:        reason,
			Request:       reqID,
			Grant:         g.ID,
			Outcome:       outcome,
		})
	}
}
