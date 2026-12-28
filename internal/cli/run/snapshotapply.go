package run

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerlock"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// verifySnapshotConsumer is the apply's proof, taken under the source lock, that the
// running daemon of this scope file reads policy snapshots: the daemon-authored proof is
// present, private, bound to this launch's immutable declaration and input, and names the
// live lease and process. The launcher never asserts consumption; a launch without the
// proof, or whose daemon is gone, is not consuming and keeps its old policy.
func verifySnapshotConsumer(sf brokerscope.File) error {
	ref := sf.PolicySnapshot
	if ref == nil {
		return errors.New("scope carries no policy snapshot")
	}
	if _, err := brokerscope.ReadSnapshotConsumerLocked(sf, ref.DeclarationHash, ref.InputDigest); err != nil {
		return fmt.Errorf("no verified snapshot-consuming daemon: %w", err)
	}
	return nil
}

// blockIncompleteSnapshotApply holds back the legacy roots/grant writers for every source
// whose live scope carries a policy snapshot. A source whose every live file has a verified
// consuming daemon is instead applied atomically (applySnapshotScope: one sidecar, one
// scope commit); any other snapshot source keeps its old authority, unwritten, with the
// stop-and-relaunch step. An apply that cannot read enough to decide stays the legacy
// plan's own disposition.
func (o *Options) blockIncompleteSnapshotApply(run *applyRun, scope *config.ScopeCheck, plan []applyChange) []applyChange {
	if !run.mode.running || run.mode.unknown {
		return plan
	}
	ctx, cancel := context.WithTimeout(context.Background(), applyStepDeadline)
	defer cancel()
	blocked := map[string]string{}
	reasons := map[string]string{}
	packs := map[string]string{}
	type verifiedSource struct {
		lp    *loopholes.Loophole
		files []liveScopeFile
	}
	verified := map[string]verifiedSource{}
	capturedAsks := false
	for _, lp := range loopholes.NewHostSet(loopholes.LaunchBlock(run.cfg)).All() {
		if lp.CallBroker == nil {
			continue
		}
		source := lp.CallBroker.Source
		files, err := liveScopeFilesSeam(ctx, source, run.cname, o.Workspace)
		if err != nil {
			continue // Existing discovery-error dispositions remain the legacy plan's.
		}
		snapshots := false
		for _, file := range files {
			if file.File.PolicySnapshot != nil {
				snapshots = true
			}
		}
		if !snapshots {
			continue
		}
		var why error
		changed := false
		err = brokerlock.WithTransactionContext(ctx, paths.BrokerSourceDir(source), func() error {
			for _, file := range files {
				sf, err := brokerscope.ReadFile(file.Path)
				if err != nil {
					return err
				}
				if err := verifySnapshotConsumer(sf); err != nil {
					return err
				}
				if !capturedAsks {
					// The gate's proposed read, before approval; it supplies no live authority.
					if err := o.captureCallBrokerDelivered(run.cfg, run.current); err != nil {
						o.callBrokerDelivered = nil
					}
					capturedAsks = true
				}
				current, err := brokerscope.ReadPolicy(sf, sf.PolicySnapshot.DeclarationHash, sf.PolicySnapshot.InputDigest)
				if err != nil {
					return err
				}
				proposed, err := o.proposedSnapshotFromGate(scope, lp.CallBroker, lp.Name, current)
				if err != nil {
					return err
				}
				if !sameSnapshotAuthority(current, proposed) {
					changed = true
				}
			}
			return nil
		})
		why = err
		if why != nil {
			blocked[source] = lp.Name
			packs[lp.Pack] = source
			reasons[source] = "snapshot apply is not active for this source (" + why.Error() + "); no authority or ancillary grant writes were performed; stop this jail with `yolo stop` and relaunch"
			continue
		}
		if changed {
			verified[source] = verifiedSource{lp: lp, files: files}
		}
	}
	// A verified source whose roots or asks changed gets one atomic snapshot step, unless
	// the legacy plan already holds a scope step for it (applySnapshotScope serves both).
	var verifiedSources []string
	for source := range verified {
		verifiedSources = append(verifiedSources, source)
	}
	sort.Strings(verifiedSources)
	for _, source := range verifiedSources {
		v := verified[source]
		if slices.ContainsFunc(plan, func(c applyChange) bool { return c.kind == changeScope && c.scope.source == source }) {
			continue
		}
		plan = append(plan, applyChange{kind: changeScope, sign: "~", label: v.lp.Name + " complete policy", key: "brokered", outcome: outcomeAppliedNow,
			scope: scopeDelta{label: v.lp.Name, source: source, files: v.files}})
	}
	if len(blocked) == 0 {
		return plan
	}
	// A blocked source holds back every scope key too (the sources cannot be told apart here): each
	// key stays at the next restart with the reason, and its scope file keeps its bytes.
	var blockedSources []string
	for source := range blocked {
		blockedSources = append(blockedSources, source)
	}
	sort.Strings(blockedSources)
	for i := range plan {
		c := &plan[i]
		if c.kind == changeKey && scopeKeys[c.key] {
			c.outcome, c.reason = outcomeNextRestart, reasons[blockedSources[0]]+" (for "+c.key+")"
		}
	}
	for i := range plan {
		c := &plan[i]
		source := c.scope.source
		if c.grant.lp != nil && c.grant.lp.CallBroker != nil {
			source = c.grant.lp.CallBroker.Source
		}
		_, affected := blocked[source]
		if !affected && c.key == "requests" {
			for candidate := range blocked {
				if snapshotRequestLabel(c.label, candidate) {
					affected = true
				}
			}
			for pack := range packs {
				if snapshotRequestLabel(c.label, pack) {
					affected = true
				}
			}
		}
		if affected {
			c.outcome, c.reason = outcomeSnapshotPending, reasons[source]
			if c.reason == "" {
				c.reason = snapshotPendingReason
			}
		}
	}
	// Even a no-op must not claim a consuming source was applied from legacy files.
	var sources []string
	for source := range blocked {
		sources = append(sources, source)
	}
	sort.Strings(sources)
	for _, source := range sources {
		plan = append(plan, applyChange{kind: changeKey, sign: "~", label: blocked[source] + " complete policy", scope: scopeDelta{source: source}, outcome: outcomeSnapshotPending, reason: reasons[source]})
	}
	return plan
}

const snapshotPendingReason = "snapshot apply is not active for this source; no authority or ancillary grant writes were performed; stop this jail with `yolo stop` and relaunch"

// sameSnapshotAuthority compares what an apply may change: roots, model and every ask.
func sameSnapshotAuthority(a, b brokerscope.PolicySnapshot) bool {
	return a.Model == b.Model && slices.Equal(a.Roots, b.Roots) && slices.Equal(a.DefaultReadOnlyRoots, b.DefaultReadOnlyRoots) && a.Asks.SourceRead == b.Asks.SourceRead &&
		sameDeliveredJSON(a.Asks.Requests, b.Asks.Requests) && len(a.Asks.Scopes) == len(b.Asks.Scopes) &&
		slices.EqualFunc(a.Asks.Scopes, b.Asks.Scopes, func(x, y brokerscope.WorkspaceAskScope) bool {
			return x.Alias == y.Alias && x.Resource == y.Resource && sameDeliveredJSON(x.Requests, y.Requests)
		})
}

// proposedSnapshot is the replacement the gate approved for loophole, built over current:
// the approved roots and the approved complete asks, with the sequence advanced. A gate
// result that is unknown is an error, never a copy of the old asks. It is the write's input
// (applySnapshotScope, publishCallBrokerPolicy) and reads the approval, which exists only after
// the person answers.
func (o *Options) proposedSnapshot(decl *loopholedecl.CallBroker, loophole string, current brokerscope.PolicySnapshot) (brokerscope.PolicySnapshot, error) {
	approved, ok := o.approvedScopes[loophole]
	if !ok {
		return current, errors.New("no repository scope was approved for " + loophole + " in this apply")
	}
	roots := make([]string, len(approved))
	for i, r := range approved {
		roots[i] = r.Repo
	}
	return o.snapshotFor(decl, loophole, roots, o.approvedDefaultRoots[loophole], current)
}

// proposedSnapshotFromGate is the snapshot the gate proposes for loophole, built over current,
// for the preview of `yolo config apply`, which runs before any answer. Its roots and default
// roots come from scope, the gate's own check, never from the approval; a nil scope, or one that
// holds no source for loophole, is an error, so the preview holds the source back.
func (o *Options) proposedSnapshotFromGate(scope *config.ScopeCheck, decl *loopholedecl.CallBroker, loophole string, current brokerscope.PolicySnapshot) (brokerscope.PolicySnapshot, error) {
	roots, defaults, err := gateProposalRoots(scope, loophole)
	if err != nil {
		return current, err
	}
	return o.snapshotFor(decl, loophole, roots, defaults, current)
}

// gateProposalRoots is the roots and default read-only roots the gate proposes for loophole in
// scope: the source's repositories, none when it is dormant, and its composed defaults.
func gateProposalRoots(scope *config.ScopeCheck, loophole string) ([]string, []config.DefaultCallRoot, error) {
	if scope == nil {
		return nil, nil, errors.New("no gate scope check for " + loophole + "; nothing is proposed")
	}
	for _, source := range scope.ExecutableSources() {
		if source.Label != loophole {
			continue
		}
		var roots []string
		if !source.Dormant {
			roots = source.Repos()
		}
		return roots, scope.ApprovedDefaultRootDetails()[loophole], nil
	}
	return nil, nil, errors.New("the gate proposes no scope for " + loophole)
}

// snapshotFor is the complete snapshot for loophole's roots and defaults over current: the
// gate's captured asks, the model the gate chose, and the sequence advanced.
func (o *Options) snapshotFor(decl *loopholedecl.CallBroker, loophole string, roots []string, defaults []config.DefaultCallRoot, current brokerscope.PolicySnapshot) (brokerscope.PolicySnapshot, error) {
	delivered, ok := o.callBrokerDelivered[loophole]
	if !ok {
		return current, errors.New("complete proposed gate asks unknown")
	}
	asks, err := workspaceAsksFromDelivered(delivered)
	if err != nil {
		return current, err
	}
	next := current
	next.Sequence = current.Sequence + 1
	next.Model = delivered.Model
	next.Roots = append([]string{}, roots...)
	next.DefaultReadOnlyRoots = composeDefaultReadOnlyRoots(decl, next.Roots, defaults)
	next.Asks = asks
	return next, nil
}

// workspaceAsksFromDelivered rewrites the gate's captured asks (the source request block,
// the pack's read word, the request-layer scopes) as the complete snapshot asks.
func workspaceAsksFromDelivered(d brokerscope.DeliveredAsks) (brokerscope.WorkspaceAsks, error) {
	asks := brokerscope.WorkspaceAsks{SourceRead: "absent", Requests: json.RawMessage(`{}`), Scopes: []brokerscope.WorkspaceAskScope{}}
	var captured map[string]json.RawMessage
	if err := json.Unmarshal(d.Requests, &captured); err != nil {
		return asks, errors.New("gate source requests are unreadable")
	}
	word := func(raw json.RawMessage) string {
		var v any
		if json.Unmarshal(raw, &v) != nil {
			return ""
		}
		switch v := v.(type) {
		case bool:
			return strconv.FormatBool(v)
		case string:
			if v == "ask" {
				return v
			}
		}
		return ""
	}
	if w := word(captured["pack_read"]); w != "" {
		asks.SourceRead = w
	}
	var source map[string]json.RawMessage
	if raw, ok := captured["source"]; ok && json.Unmarshal(raw, &source) == nil && source != nil {
		asks.Requests = raw
		if w := word(source["read"]); w != "" {
			asks.SourceRead = w
		}
	}
	var scopes map[string]json.RawMessage
	if err := json.Unmarshal(d.Scopes, &scopes); err != nil {
		return asks, errors.New("gate scoped asks are unreadable")
	}
	aliases := make([]string, 0, len(scopes))
	for alias := range scopes {
		aliases = append(aliases, alias)
	}
	sort.Strings(aliases)
	for _, alias := range aliases {
		var scope struct {
			Resource string          `json:"resource"`
			Requests json.RawMessage `json:"requests"`
		}
		if err := json.Unmarshal(scopes[alias], &scope); err != nil || scope.Resource == "" {
			return asks, errors.New("gate scoped ask " + alias + " has no resource")
		}
		if len(scope.Requests) == 0 {
			scope.Requests = json.RawMessage(`{}`)
		}
		asks.Scopes = append(asks.Scopes, brokerscope.WorkspaceAskScope{Alias: alias, Resource: scope.Resource, Requests: scope.Requests})
	}
	return asks, nil
}

// replacePolicySeam is the snapshot write of applySnapshotScope; a test swaps it to make the scope
// step fail while it runs with an error that is not an older-build refusal.
var replacePolicySeam = brokerscope.ReplaceAccessPolicyContext

// applySnapshotScope is the atomic apply of one snapshot scope file: under the source lock
// it re-proves the consuming daemon, reads the committed snapshot as it is now, prepares the
// approved replacement's sidecar and commits locator and roots in one scope write.
func (o *Options) applySnapshotScope(ctx context.Context, decl *loopholedecl.CallBroker, loophole string, f liveScopeFile) error {
	return replacePolicySeam(ctx, f.Path, f.File, o.approvedRemotes[loophole], func(live brokerscope.File) (brokerscope.PolicySnapshot, error) {
		if err := verifySnapshotConsumer(live); err != nil {
			return brokerscope.PolicySnapshot{}, &olderAskRefusal{errors.New("started under an older yolo build; cannot update live")}
		}
		current, err := brokerscope.ReadPolicy(live, live.PolicySnapshot.DeclarationHash, live.PolicySnapshot.InputDigest)
		if err != nil {
			return brokerscope.PolicySnapshot{}, err
		}
		return o.proposedSnapshot(decl, loophole, current)
	})
}

func snapshotRequestLabel(label, source string) bool {
	for _, path := range strings.Split(label, ", ") {
		if path == "requests."+source || path == "requests.\""+source+"\"" {
			return true
		}
	}
	return false
}

// callBrokerDeclaration is the loophole's call-broker declaration from the host set the apply
// already reads, nil when the name has none. A nil declaration composes with no suppression
// (config.ComposeCallRoots treats a nil decl as having no matcher).
func callBrokerDeclaration(cfg *jsonx.OrderedMap, name string) *loopholedecl.CallBroker {
	for _, lp := range loopholes.NewHostSet(loopholes.LaunchBlock(cfg)).All() {
		if lp.Name == name {
			return lp.CallBroker
		}
	}
	return nil
}
