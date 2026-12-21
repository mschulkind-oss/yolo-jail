package config

// authservicegate.go is the config-change gate's auth_services half (OQ-GS2, generalized-service-
// sign-in.md §6). A service a workspace requests under [requests].auth_services and the user's
// [allow.auth_services].on_request permits is pending until the human approves it at the gate; the
// approval is the host-only record WriteApprovedAuthServices writes. Both the launch gate
// (prepareConfigAndScope, via ApproveWorkspaceRead / ApproveConfigAndScope) and the record-only
// writer (recordApproval, via RecordApproval) compare and persist through this one outcome, so the
// two cannot drift.

import (
	"slices"
	"strconv"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
)

// authServicesGateHeading is the block's first line at the config-change gate.
const authServicesGateHeading = "Auth services this project gets (host-only sign-in, default-off):"

// authServiceGateOutcome is what comparing the workspace's on_request auth_services requests with
// the approval record found.
type authServiceGateOutcome struct {
	// changed: a service the workspace now requests is not yet approved. Only that asks; a revoked
	// approval is pruned silently (persist), and shown when the gate asks anyway.
	changed bool
	// approved is the record as it was; next is the set the record holds after this gate.
	approved, next []string
	// block and counts are the rows the gate shows for the change.
	block, counts []string
}

// compareAuthServiceGrants compares the on_request auth_services the workspace requests (wsCfg)
// against the approval record. Only when the workspace requests a service, or holds an approval,
// does it read the user's ceiling.
func compareAuthServiceGrants(workspace string, wsCfg *jsonx.OrderedMap) (authServiceGateOutcome, error) {
	var out authServiceGateOutcome
	approved, err := ReadApprovedAuthServices(workspace)
	if err != nil {
		return out, err
	}
	out.approved = approved
	requested, err := ReadAuthServiceRequests(wsCfg)
	if err != nil {
		return out, err
	}
	if len(requested) == 0 && len(approved) == 0 {
		return out, nil
	}
	userCfg, err := UserScopeConfig(false, func(string) {})
	if err != nil {
		return out, err
	}
	// With no approval in hand every on_request request is pending: that is the candidate set.
	res, err := ResolveAuthServiceGrants(userCfg, wsCfg, nil)
	if err != nil {
		return out, err
	}
	candidates := append([]string(nil), res.Pending...)
	out.next = candidates
	var added, removed []string
	for _, svc := range candidates {
		if !slices.Contains(approved, svc) {
			added = append(added, svc)
		}
	}
	for _, svc := range approved {
		if !slices.Contains(candidates, svc) {
			removed = append(removed, svc)
		}
	}
	out.changed = len(added) > 0
	if len(added)+len(removed) > 0 {
		out.block = []string{authServicesGateHeading}
		for _, svc := range added {
			out.block = append(out.block, "  + "+svc+" (sign-in on request, approved for this workspace on your yes)")
		}
		for _, svc := range removed {
			out.block = append(out.block, "  - "+svc+" (revoked: no longer requested or permitted)")
		}
		out.counts = []string{"auth_services grants: " + strconv.Itoa(len(added)) + " added, " + strconv.Itoa(len(removed)) + " removed"}
	}
	return out, nil
}

// shownBlock is the rows the gate shows when it asks.
func (o authServiceGateOutcome) shownBlock() []string { return o.block }

// persist writes the record to hold the workspace's current on_request set, pruning revoked
// services, only when the record would change. A workspace with no request and no approval gains
// no record.
func (o authServiceGateOutcome) persist(workspace string) error {
	if slices.Equal(o.next, o.approved) || (len(o.next) == 0 && len(o.approved) == 0) {
		return nil
	}
	return WriteApprovedAuthServices(workspace, o.next)
}
