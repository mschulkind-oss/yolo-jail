package ghbroker

import (
	"errors"
	"fmt"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/brokeraudit"
	"github.com/mschulkind-oss/yolo-jail/internal/brokercore"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// approvalstore.go is the GitHub source's store as a host front end opens it
// (docs/design/boundary-broker.md §6.4, §7, BB-D79, BB-D80, BB-D92): its revalidation is
// ApprovalAuthority, every request, decision and spent grant is audited, and its per-resource
// answers are RequestEntries: `yolo approve <id> --for <duration>` allows the request's kind of
// write on its resource for that long, a working-set record rather than a command grant.

// ApprovalStore is the GitHub source's host store as `yolo approve` opens it.
func ApprovalStore() *brokerstore.Store {
	return &brokerstore.Store{Dir: paths.BrokerSourceDir(Source), Source: Source, Revalidate: ApprovalAuthority, PublishRecords: true,
		Entries: RequestEntries, NativeTimedPolicy: true, TimedLimit: approvalTimedLimit, Audit: StoreAudit(brokeraudit.Open(paths.BrokerAuditLog(), nil))}
}

func approvalTimedLimit(q brokerstore.Request) (brokerstore.TimedBound, error) {
	return brokercore.SelectedTimedLimit(Source, q)
}

// RequestEntries is the working-set entries `yolo approve <id> --for <duration>` records for
// GitHub request q: one timed entry, on the request's resource, of the request's kind (§5.7).
// The target is read again from the request's canonical argv, the same parse the broker filed
// it by. A write naming no PR or issue number the broker can read takes Allow once alone, since
// a timed grant on it would cover the whole repository's writes.
func RequestEntries(q brokerstore.Request) ([]brokerstore.WorkingEntry, error) {
	if q.HasScopedRoles() {
		return brokerstore.OperationEntries(q)
	}
	if q.Set == SetWorkingSet {
		items, ok := parseHandoverItems(q.Argv)
		if !ok {
			return nil, errors.New("this request is damaged, so no approval can cover it; deny it and have the agent request it again")
		}
		out := make([]brokerstore.WorkingEntry, 0, len(items))
		for _, it := range items {
			t := writeTarget{Repo: it.Repo, Number: it.Number}
			e := brokerstore.WorkingEntry{Workspace: q.Workspace, Repo: t.storeRepo(), Resource: t.resource(), By: "human", Kind: brokerstore.WorkingIssue}
			if it.Kind == "pr" {
				e.Kind = brokerstore.WorkingPR
			}
			out = append(out, e)
		}
		return out, nil
	}
	if q.Set != SetReadWrite {
		return nil, errors.New("the request is not a GitHub write request")
	}
	t := targetOf(q.Argv, strings.Split(q.Repo, ","))
	e := brokerstore.WorkingEntry{Workspace: q.Workspace, Repo: t.storeRepo(), Resource: t.resource(), By: "human"}
	once := fmt.Sprintf("`yolo approve %s` to allow it once", q.ID)
	switch t.Kind {
	case targetPR, targetIssue, targetIssueOrPR, targetMerge:
		if t.Verb == "" {
			return nil, fmt.Errorf("--for is not available for this request: it is no write a cell covers. Next: run %s", once)
		}
		// A timed answer covers the request's cell on its item and no other cell (GW-D10).
		// An issues/{n} write is a PR's or an issue's, and the argv cannot say which, so it
		// records both cells: the item is one of them.
		var out []brokerstore.WorkingEntry
		for _, cell := range timedCells(t) {
			c := e
			c.Kind = brokerstore.CellKind(cell)
			out = append(out, c)
		}
		return out, nil
	case targetCreatePR, targetCreateIssue:
		e.Kind = brokerstore.WorkingCreatePR
		if t.Kind == targetCreateIssue {
			e.Kind = brokerstore.WorkingCreateIssue
		}
	case targetRepo:
		if t.Repo == "" {
			return nil, fmt.Errorf("--for is not available for this request: it names no single repository. Next: run %s", once)
		}
		e.Kind = brokerstore.WorkingRepo
	default:
		return nil, fmt.Errorf("--for is not available for this request: it names no PR or issue by number, "+
			"so the broker cannot tell which one it writes. Next: run %s, or have the agent name the PR or issue by number "+
			"and run the command again", once)
	}
	return []brokerstore.WorkingEntry{e}, nil
}

// timedCells are the cells a timed answer on t records: one, or both of a verb's PR and issue
// cells when the argv does not say which the item is.
func timedCells(t writeTarget) []string {
	switch t.Kind {
	case targetPR, targetMerge:
		return []string{cellOf(t, true)}
	case targetIssue:
		return []string{cellOf(t, false)}
	}
	return []string{cellOf(t, true), cellOf(t, false)}
}

// DescribeEntry is a GitHub working-set entry for a human: "PR github.com/o/r#32", "merges of
// github.com/o/r#32", "PR creation in github.com/o/r".
func DescribeEntry(e brokerstore.WorkingEntry) string {
	if cell, ok := strings.CutPrefix(e.Kind, brokerstore.WorkingCellPrefix); ok && brokerstore.IsCellKind(e.Kind) {
		return cell + " on " + e.Repo + e.Resource
	}
	switch e.Kind {
	case brokerstore.WorkingPR:
		return "PR " + e.Repo + e.Resource
	case brokerstore.WorkingIssue:
		return "issue " + e.Repo + e.Resource
	case brokerstore.WorkingMerge:
		return "merges of " + e.Repo + e.Resource
	case brokerstore.WorkingApprove:
		return "approvals of PR " + e.Repo + e.Resource
	case brokerstore.WorkingCreatePR:
		return "PR creation in " + e.Repo
	case brokerstore.WorkingCreateIssue:
		return "issue creation in " + e.Repo
	case brokerstore.WorkingRepo:
		return "repository-level writes to " + e.Repo
	}
	return e.Kind + " " + e.Repo + " " + e.Resource
}
