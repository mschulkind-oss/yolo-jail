package brokerstore

import (
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/approvalwait"
	"github.com/mschulkind-oss/yolo-jail/internal/jailhistory"
	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
	"github.com/mschulkind-oss/yolo-jail/internal/termsafe"
)

// record.go copies each request's answer to where its workspace's jail can read it
// (internal/approvalwait): every write of a request record publishes it, so a `yolo wait r-<id>`
// wakes when the host answers, and one started after a restart answers from the copy. It also
// holds the refusal of a retry after an Allow once whose window closed unspent.

// publish writes q's jail-readable record when this store publishes them (PublishRecords). A
// failure never fails the transaction: the record is a wake-up hint, and the store stays the
// authority. It is reported through PublishFailed when set.
func (s *Store) publish(q Request) {
	if !s.PublishRecords || q.IsElicitation() {
		return // an elicitation answer goes to its caller, never to a jail-readable file
	}
	rec := approvalwait.Record{ID: q.ID, Source: s.SourceName(), State: q.State,
		Command: termsafe.Visible(shquote.JoinDisplay(summaryArgv(q.Argv))), Filed: q.Filed,
		Expires: q.Expires(), Decided: q.Decided, Used: q.Spent, Lapsed: q.Lapsed,
		Answer: q.Answer, Via: q.Via, Until: q.Until, Jail: termsafe.Visible(q.Jail), Launch: q.Launch, Hook: hookOf(q),
		SpentAt: q.SpentAt, Reason: q.Reason, DenialNote: q.DenialNote}
	if err := approvalwait.Publish(q.Workspace, rec); err != nil && s.PublishFailed != nil {
		s.PublishFailed(q, err)
	}
}

// emitRequestEvent appends one request-lifecycle event to q.Workspace/.yolo/events.jsonl
// (docs/reference/jail-history.md, Event catalogue; JH-D1/JH-D4/JH-D18). Redacted display argv only, never
// full argv or secrets. Only fires when PublishRecords is enabled (matching publish).
func (s *Store) emitRequestEvent(q Request, kind, outcome, reason, next string) {
	if !s.PublishRecords || q.Workspace == "" || q.IsElicitation() {
		return
	}
	jailhistory.AppendBestEffort(q.Workspace, jailhistory.Event{
		Launch:  q.Launch,
		By:      jailhistory.SideHost,
		Kind:    kind,
		ID:      q.ID,
		Source:  s.SourceName(),
		Command: termsafe.Visible(shquote.JoinDisplay(summaryArgv(q.Argv))),
		Answer:  q.Answer,
		Via:     q.Via,
		Outcome: outcome,
		Reason:  reason,
		Next:    next,
	})
}

// hookOf is q's on_request hook as the jail-readable record names it.
func hookOf(q Request) string {
	switch {
	case q.HookFailure != "":
		return approvalwait.HookFailed
	case q.HookRan:
		return approvalwait.HookRan
	}
	return approvalwait.HookNone
}

// requestOf is the request a write("requests", …) carries.
func requestOf(v any) (Request, bool) {
	switch q := v.(type) {
	case Request:
		return q, true
	case *Request:
		return *q, q != nil
	}
	return Request{}, false
}

// LapsedAllowError is a retry of a command the host allowed once whose Allow once expired
// before any command spent it. It is returned once per such request, and the request is
// marked, so the command run again after this refusal files a new request: the human asks
// for it deliberately rather than a retry filing one unnoticed.
type LapsedAllowError struct{ Request string }

func (e *LapsedAllowError) Error() string {
	return fmt.Sprintf("request %s was allowed, but its window closed before the command ran", e.Request)
}

// IsLapsedAllow reports whether err is a *LapsedAllowError, and its request.
func IsLapsedAllow(err error) (string, bool) {
	var lapsed *LapsedAllowError
	if errors.As(err, &lapsed) {
		return lapsed.Request, true
	}
	return "", false
}

// lapsedIn marks and returns the request of input's workspace, set and command that the host
// allowed once and whose every grant expired unspent, if it has not been reported yet.
func lapsedRequestIn(r *records, input Request, now time.Time) string {
	for _, q := range r.requests {
		if q.State != "allowed" || q.Lapsed || q.Spent || q.Set != input.Set || q.Digest != input.Digest || !SameWorkspace(q.Workspace, input.Workspace) {
			continue
		}
		grants, lapsed := 0, true
		for _, g := range r.grants {
			if g.Request != q.ID {
				continue
			}
			grants++
			expired := g.EndedBy() == EndExpired || (g.Ended.IsZero() && !now.Before(g.Expires))
			if g.Digest == "" || !expired || g.Uses != g.Issued {
				lapsed = false
			}
		}
		if grants > 0 && lapsed {
			return q.ID
		}
	}
	return ""
}

// lapsedIn consumes only the first refusal; inspection calls lapsedRequestIn without writing.
func (s *Store) lapsedIn(r *records, input Request, now time.Time) (Request, bool, error) {
	id := lapsedRequestIn(r, input, now)
	for i := range r.requests {
		q := &r.requests[i]
		if q.ID != id {
			continue
		}
		q.Lapsed = true
		if err := s.write("requests", q.ID, q); err != nil {
			return Request{}, false, err
		}
		s.emitRequestEvent(*q, jailhistory.KindRequestLapsed, "", "", "run the command again to file a new request")
		return *q, true, nil
	}
	return Request{}, false, nil
}

// authorityNoted keeps the last reason recorded per workspace and source, so a broker that
// re-reads config on every call writes one history line per distinct cause, not one per call.
var authorityNoted sync.Map

// RecordAuthorityNote records in the workspace's `yolo history` that a broker withheld standing
// authority, or fell back to older config, and why: the exact error, so an operator can
// diagnose a past approval prompt after the transient clears. A repeat of the last reason for
// the same workspace and source is not written again; a recovery (empty reason) re-arms it.
func RecordAuthorityNote(workspace, launch, source, reason, next string) {
	if workspace == "" {
		return
	}
	key := workspace + "\x00" + source
	if reason == "" {
		authorityNoted.Delete(key)
		return
	}
	if prev, ok := authorityNoted.Load(key); ok && prev == reason {
		return
	}
	authorityNoted.Store(key, reason)
	jailhistory.AppendBestEffort(workspace, jailhistory.Event{
		Launch:  launch,
		By:      jailhistory.SideHost,
		Kind:    jailhistory.KindCallRefused,
		Source:  source,
		Command: "standing authority",
		Reason:  termsafe.Visible(reason),
		Next:    next,
	})
}
