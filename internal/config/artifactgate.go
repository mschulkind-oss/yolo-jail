package config

// artifactgate.go is the config-change gate's private-artifact half (SDA-D2). It mirrors
// mcpservergate.go: the launch gate and RecordApproval compare and persist through one outcome.

import (
	"slices"
	"strconv"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
)

const artifactsGateHeading = "Private shared artifacts this project gets (host-only, default-off):"

// artifactGateOutcome is what comparing the workspace's on_request artifact requests with the
// approval record found.
type artifactGateOutcome struct {
	changed        bool
	approved, next []string
	block, counts  []string
}

// compareArtifactGrants compares the on_request artifacts the workspace requests (wsCfg) with the
// approval record. Only a request or a held approval reads the user's ceiling.
func compareArtifactGrants(workspace string, wsCfg *jsonx.OrderedMap) (artifactGateOutcome, error) {
	var out artifactGateOutcome
	approved, err := ReadApprovedArtifacts(workspace)
	if err != nil {
		return out, err
	}
	out.approved = approved
	requested, err := ReadArtifactRequests(wsCfg)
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
	res, err := ResolveArtifactGrants(userCfg, wsCfg, nil)
	if err != nil {
		return out, err
	}
	candidates := append([]string(nil), res.Pending...)
	out.next = candidates
	var added, removed []string
	for _, k := range candidates {
		if !slices.Contains(approved, k) {
			added = append(added, k)
		}
	}
	for _, k := range approved {
		if !slices.Contains(candidates, k) {
			removed = append(removed, k)
		}
	}
	out.changed = len(added) > 0
	if len(added)+len(removed) > 0 {
		out.block = []string{artifactsGateHeading}
		for _, k := range added {
			out.block = append(out.block, "  + "+k+" (private artifact on request, approved for this workspace on your yes)")
		}
		for _, k := range removed {
			out.block = append(out.block, "  - "+k+" (revoked: no longer requested or permitted)")
		}
		out.counts = []string{"artifacts grants: " + strconv.Itoa(len(added)) + " added, " + strconv.Itoa(len(removed)) + " removed"}
	}
	return out, nil
}

func (o artifactGateOutcome) shownBlock() []string { return o.block }

// persist writes the record to hold the workspace's current on_request set, pruning revoked
// artifacts, only when the record would change.
func (o artifactGateOutcome) persist(workspace string) error {
	if slices.Equal(o.next, o.approved) || (len(o.next) == 0 && len(o.approved) == 0) {
		return nil
	}
	return WriteApprovedArtifacts(workspace, o.next)
}
