package config

// mcpservergate.go is the config-change gate's mcp_servers half (GS-D5, OQ-GS2 Option B). A legacy
// sign_in = "once" MCP server a workspace requests under [requests].mcp_servers and the user's
// [allow.mcp_servers].on_request permits is pending until the human approves it at the gate; the
// approval is the host-only record WriteApprovedMCPServers writes. Mirrors authservicegate.go: the
// launch gate and RecordApproval compare and persist through this one outcome.

import (
	"slices"
	"strconv"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
)

const mcpServersGateHeading = "MCP servers this project gets (sign-in once, default-off):"

// mcpServerGateOutcome is what comparing the workspace's on_request mcp_servers requests with the
// approval record found.
type mcpServerGateOutcome struct {
	changed        bool
	approved, next []string
	block, counts  []string
}

// compareMCPServerGrants compares the on_request mcp_servers the workspace requests (wsCfg) with
// the approval record. Only a request or a held approval reads the user's ceiling.
func compareMCPServerGrants(workspace string, wsCfg *jsonx.OrderedMap) (mcpServerGateOutcome, error) {
	var out mcpServerGateOutcome
	approved, err := ReadApprovedMCPServers(workspace)
	if err != nil {
		return out, err
	}
	out.approved = approved
	requested, err := ReadMCPServerRequests(wsCfg)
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
	res, err := ResolveMCPServerGrants(userCfg, wsCfg, nil)
	if err != nil {
		return out, err
	}
	candidates := append([]string(nil), res.Pending...)
	out.next = candidates
	var added, removed []string
	for _, srv := range candidates {
		if !slices.Contains(approved, srv) {
			added = append(added, srv)
		}
	}
	for _, srv := range approved {
		if !slices.Contains(candidates, srv) {
			removed = append(removed, srv)
		}
	}
	out.changed = len(added) > 0
	if len(added)+len(removed) > 0 {
		out.block = []string{mcpServersGateHeading}
		for _, srv := range added {
			out.block = append(out.block, "  + "+srv+" (sign-in once on request, approved for this workspace on your yes)")
		}
		for _, srv := range removed {
			out.block = append(out.block, "  - "+srv+" (revoked: no longer requested or permitted)")
		}
		out.counts = []string{"mcp_servers grants: " + strconv.Itoa(len(added)) + " added, " + strconv.Itoa(len(removed)) + " removed"}
	}
	return out, nil
}

func (o mcpServerGateOutcome) shownBlock() []string { return o.block }

// persist writes the record to hold the workspace's current on_request set, pruning revoked
// servers, only when the record would change.
func (o mcpServerGateOutcome) persist(workspace string) error {
	if slices.Equal(o.next, o.approved) || (len(o.next) == 0 && len(o.approved) == 0) {
		return nil
	}
	return WriteApprovedMCPServers(workspace, o.next)
}
