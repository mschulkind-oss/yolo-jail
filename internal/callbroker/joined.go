package callbroker

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/brokeraudit"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerpolicy"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// executionForClassifier is the output of an allowed call, bounded to the
// classifier's 64 KiB limit per stream, as valid UTF-8.
func executionForClassifier(result CLIResult) *ExecutionOutput {
	clip := func(b []byte) (string, bool) {
		truncated := len(b) > classifierLimit/4
		if truncated {
			b = b[:classifierLimit/4]
		}
		return strings.ToValidUTF8(string(b), "�"), truncated
	}
	out, outCut := clip(result.Stdout)
	errText, errCut := clip(result.Stderr)
	return &ExecutionOutput{ExitCode: result.ExitCode, Stdout: out, Stderr: errText, Truncated: outCut || errCut}
}

// ExtractCLIJoined asks the checksum-verified classifier, once and after an allowed call ran,
// which resource that call created. Only a `joined` answer is accepted, and every joined
// resource is checked against the declaration: its cell was executed and has a
// joins_working_set rule, its chain is declared, leaf first, linked by declared parents and
// rooted in an approved scope root, and a rule that pins a resource type names the leaf.
// The classifier sees the bounded output and never a credential. Any failure is an error and
// joins nothing.
func (c Classifier) ExtractCLIJoined(ctx context.Context, canonical Classification, lookupFacts []LookupFact, result CLIResult, joins []loopholedecl.CallBrokerJoin) ([]JoinedResource, error) {
	if c.Source == "" || len(c.Argv) == 0 || len(canonical.Argv) == 0 || len(canonical.Writes) == 0 {
		return nil, errors.New("call broker extraction needs a selected declaration and an executed write")
	}
	executed := map[string]bool{}
	for _, w := range canonical.Writes {
		executed[w.Cell] = true
	}
	input := CLIInput{Version: typedClassifierVersion, Front: "cli", Argv: slices.Clone(canonical.Argv),
		StdinSHA256: canonical.StdinSHA256, Roots: slices.Clone(c.Roots), DefaultReadOnlyRoots: nil, Facts: slices.Clone(lookupFacts),
		Execution: executionForClassifier(result), AWSFence: awsFenceSelectorOf(ctx)}
	ctx, cancel := context.WithTimeout(ctx, classificationBudget)
	defer cancel()
	answer, err := c.invoke(ctx, input)
	if err != nil {
		return nil, fmt.Errorf("call broker %s extraction failed: %w", c.Source, err)
	}
	if !compatibleClassifierVersion(answer.Version, input.Version) {
		return nil, errors.New("extraction answered an unknown classifier protocol version")
	}
	if len(answer.Joined) == 0 || answer.Classification != nil || len(answer.Lookups) != 0 || answer.Refused != nil || answer.Local {
		return nil, errors.New("extraction must answer only joined resources")
	}
	for _, joined := range answer.Joined {
		if !executed[joined.Cell] {
			return nil, errors.New("extraction joined a cell this call did not execute")
		}
		rule := slices.IndexFunc(joins, func(j loopholedecl.CallBrokerJoin) bool { return j.Cell == joined.Cell })
		if rule < 0 {
			return nil, errors.New("extraction joined a cell with no joins_working_set rule")
		}
		if err := c.validateChain(joined.Chain); err != nil {
			return nil, fmt.Errorf("extraction chain rejected: %w", err)
		}
		if len(joined.Chain) == 0 || !slices.Contains(c.Roots, joined.Chain[len(joined.Chain)-1].ID) {
			return nil, errors.New("extraction chain is not rooted in a workspace-approved root")
		}
		if pin := joins[rule].Resource; pin != "" && joined.Chain[0].Type != pin {
			return nil, errors.New("extraction joined a leaf of a different resource type than the rule pins")
		}
	}
	return answer.Joined, nil
}

// validateWriteFacts bounds a write's follows facts to the names a declared follows rule
// reads, with plain values.
func (c Classifier) validateWriteFacts(write Write) error {
	for name, value := range write.Facts {
		if value == "" || len(value) > 512 || strings.ContainsAny(value, "\x00\r\n") ||
			!slices.ContainsFunc(c.Joins, func(j loopholedecl.CallBrokerJoin) bool { return j.FollowSource != "" && j.FollowFact == name }) {
			return errors.New("the pack gave a detail about this write that yolo cannot use, so nothing ran. This is a bug in the pack: report it to the pack's author")
		}
	}
	return nil
}

// followMembers are the working-set memberships a live follows match gives a write: the
// write's leaf, as if it were in this source's own working set for this call. They are
// derived per call, held in memory, and never stored.
func followMembers(call Classification, workspace, source string) []brokerpolicy.Membership {
	var out []brokerpolicy.Membership
	for _, w := range call.Writes {
		if w.followed && len(w.Chain) != 0 {
			out = append(out, brokerpolicy.Membership{Workspace: brokerstore.ResolveWorkspace(workspace), Source: source,
				Type: w.Chain[0].Type, ID: w.Chain[0].ID, Live: true})
		}
	}
	return out
}

// applyFollows evaluates each declared cross-source `follows = { source, fact }` against the
// followed source's workspace working set, live, on every decision of the call. It runs only
// after a lookup succeeded during classification, reads only the followed source's `working/`
// records for this workspace (never its grants, never a copy into this source's store), and
// treats an unreadable followed store as no match, which leaves the stricter `all` table.
func (h *CLIHandler) applyFollows(ctx context.Context, call *Classification, workspace string) {
	cached := map[string][]brokerstore.WorkingEntry{}
	for i := range call.Writes {
		w := &call.Writes[i]
		w.followed = false
		if !call.factsRead || len(w.Facts) == 0 {
			continue
		}
		for _, rule := range h.input.Joins {
			value, ok := w.Facts[rule.FollowFact]
			if rule.FollowSource == "" || !ok {
				continue
			}
			entries, seen := cached[rule.FollowSource]
			if !seen {
				root := h.followRoot
				if root == "" {
					root = paths.BrokerDir()
				}
				var err error
				entries, _, err = brokerstore.InspectWorkingSetContext(ctx, filepath.Join(root, rule.FollowSource), workspace)
				if err != nil {
					entries = nil
				}
				cached[rule.FollowSource] = entries
			}
			if slices.ContainsFunc(entries, func(e brokerstore.WorkingEntry) bool {
				return brokerstore.ResourceKindType(e.Kind) == rule.FollowFact && e.Resource == value
			}) {
				w.followed = true
			}
		}
	}
}

// joinCreated is the creation extraction: after an allowed write exited 0, and only when an
// executed cell has a joins_working_set rule, the classifier names the resource it created and
// core records it as a lasting working-set entry of this workspace. Any failure records
// nothing, audits, and leaves the executed result untouched.
func (h *CLIHandler) joinCreated(ctx context.Context, q brokerstore.Request, call Classification, result CLIResult) {
	if result.ExitCode != 0 {
		return
	}
	matches := false
	for _, w := range call.Writes {
		matches = matches || len(w.Candidates) == 0 && slices.ContainsFunc(h.input.Joins, func(j loopholedecl.CallBrokerJoin) bool { return j.Cell != "" && j.Cell == w.Cell })
	}
	if !matches {
		return
	}
	event := func(name, outcome, reason string) {
		h.audit.Append(brokeraudit.Event{Event: name, Service: h.input.Source, Jail: q.Jail, Set: "write", Outcome: outcome, Reason: reason, CommandDigest: q.Digest})
	}
	classifier := h.classifier
	// Creation extraction admits workspace-approved roots only (OQ-AR2): a stale launch-time
	// default must never join a working set.
	classifier.DefaultReadOnlyRoots = nil
	if h.start != "" {
		sf, _, err := h.currentAuthority()
		if err != nil {
			event("working-set-extract-failed", "refused", "authority-unavailable")
			return
		}
		classifier.Roots = slices.Clone(sf.Repos)
	}
	joined, err := classifier.ExtractCLIJoined(ctx, call, call.facts, result, h.input.Joins)
	if err != nil {
		event("working-set-extract-failed", "refused", "extraction-rejected")
		return
	}
	for _, j := range joined {
		leaf := j.Chain[0]
		if _, _, err := h.store.AddWorking(brokerstore.WorkingEntry{Workspace: q.Workspace, Repo: h.input.Source,
			Kind: brokerstore.WorkingResourcePrefix + leaf.Type, Resource: leaf.ID, By: "cell:" + j.Cell}); err != nil {
			event("working-set-extract-failed", "refused", "store-failed")
			return
		}
		event("working-set-joined", "joined", "")
	}
}
