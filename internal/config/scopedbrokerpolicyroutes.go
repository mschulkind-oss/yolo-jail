package config

import (
	"errors"
	"fmt"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerpolicy"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
)

// BrokerRouting is one source's routes and execution contexts as the user's host
// config states them now. It carries identity metadata and nonsecret declared field
// values only: no environment is built here and nothing it holds grants authority.
type BrokerRouting struct {
	// Policy holds the user's routes under the source's own scope matcher. It is
	// consulted through RouteFor alone; its rules are not the live decision.
	Policy   brokerpolicy.Policy
	Contexts map[string]BrokerExecutionContext
}

// CurrentBrokerRouting reads the host user config afresh, resolves it through the same
// load path as `yolo config check` (selected declarations, route anchors, declared
// fields, value bounds) and returns the routes and contexts of source. The workspace is
// not read: a workspace cannot write a route or a context. Any load error is returned
// whole, so a broken route or context is a failed call and never a default-context run.
func CurrentBrokerRouting(source string) (BrokerRouting, error) {
	_, routing, err := currentBrokerPolicy(source, jsonx.NewOrderedMap())
	return routing, err
}

// CurrentSnapshotPolicy is the live decision seam of a policy-snapshot launch. The
// workspace layer is materialized in memory from the gate-approved asks alone (no
// mutable workspace config is read), resolved with ONE fresh host user-scope read, and
// both the decision leaf and the routing come from that same generation. No grammar is
// added: the asks are rewritten into the `requests.<source>` and `scopes.<alias>` tables
// the shipped resolver already reads.
func CurrentSnapshotPolicy(source string, asks brokerscope.WorkspaceAsks) (brokerpolicy.Policy, BrokerRouting, error) {
	workspace, err := snapshotWorkspace(source, asks)
	if err != nil {
		return brokerpolicy.Policy{}, BrokerRouting{}, err
	}
	policy, routing, err := currentBrokerPolicy(source, workspace)
	return policy, routing, err
}

func snapshotWorkspace(source string, asks brokerscope.WorkspaceAsks) (*jsonx.OrderedMap, error) {
	requests := jsonx.NewOrderedMap()
	if len(asks.Requests) != 0 {
		decoded, err := jsonx.Decode(asks.Requests)
		if err != nil {
			return nil, errors.New("the requests this jail started with are invalid. Stop this jail and launch it again")
		}
		block, ok := decoded.(*jsonx.OrderedMap)
		if !ok {
			return nil, errors.New("the requests this jail started with are not a table. Stop this jail and launch it again")
		}
		requests = block
	}
	if _, has := requests.Get("read"); !has {
		switch asks.SourceRead {
		case "true":
			requests.Set("read", true)
		case "false":
			requests.Set("read", false)
		case "ask":
			requests.Set("read", "ask")
		}
	}
	workspace := jsonx.NewOrderedMap()
	sources := jsonx.NewOrderedMap()
	sources.Set(source, requests)
	workspace.Set("requests", sources)
	if len(asks.Scopes) != 0 {
		scopes := jsonx.NewOrderedMap()
		for _, sc := range asks.Scopes {
			entry := jsonx.NewOrderedMap()
			entry.Set("source", source)
			entry.Set("resource", sc.Resource)
			decoded, err := jsonx.Decode(sc.Requests)
			if err != nil {
				return nil, errors.New("the scope requests this jail started with are invalid. Stop this jail and launch it again")
			}
			if m, ok := decoded.(*jsonx.OrderedMap); ok && len(m.Keys()) != 0 {
				entry.Set("requests", m)
			}
			scopes.Set(sc.Alias, entry)
		}
		workspace.Set("scopes", scopes)
	}
	return workspace, nil
}

// resolveCurrentBrokerAllowance resolves the host allowance for one broker's live reload. An
// `allow.<name>` table that names no declared broker or pack, other than source itself, cannot
// grant source anything, so it is dropped from this resolution and left to `yolo config check`,
// which still refuses it. source's own unknown table is still refused.
func resolveCurrentBrokerAllowance(source string, input ReadableAllowanceInput, sources *Sources) (ReadableAllowancePlan, error) {
	for {
		input.UserOrigins = readableUserOrigins(input.User, sources)
		plan, err := ResolveReadableAllowance(input)
		var unknown *undeclaredAllowNameError
		if !errors.As(err, &unknown) || unknown.Name == source {
			return plan, err
		}
		user := shallowCopyMap(input.User)
		allow := shallowCopyMap(mapOrNil(readableValue(user, "allow")))
		allow.Delete(unknown.Name)
		user.Set("allow", allow)
		input.User = user
	}
}

func currentBrokerPolicy(source string, workspace *jsonx.OrderedMap) (brokerpolicy.Policy, BrokerRouting, error) {
	user, sources, err := LoadReadableUserScopeConfigWithSources(true, func(string) {})
	if err != nil {
		return brokerpolicy.Policy{}, BrokerRouting{}, fmt.Errorf("yolo could not read your user config on the host (%w). Run `yolo config check`, then launch again", err)
	}
	packs, _, _, complete := UserScopeSelectedPacksWithNotes()
	if !complete {
		return brokerpolicy.Policy{}, BrokerRouting{}, errors.New("yolo could not read the list of selected packs completely. Run `yolo check`, then launch again")
	}
	declarations, settings, err := ReadableDeclarationsForPacks(packs)
	if err != nil {
		return brokerpolicy.Policy{}, BrokerRouting{}, fmt.Errorf("yolo could not read a selected pack (%w). Run `yolo check`, then launch again", err)
	}
	selected := make([]string, 0, len(packs))
	for _, pack := range packs {
		selected = append(selected, pack.Name)
	}
	plan, err := resolveCurrentBrokerAllowance(source, ReadableAllowanceInput{User: user, Workspace: workspace, SelectedPacks: selected,
		Declarations: declarations, PackSettings: settings, WorkspaceOrigins: map[string][]string{}}, sources)
	if err != nil {
		return brokerpolicy.Policy{}, BrokerRouting{}, fmt.Errorf("yolo could not load the host routes or contexts (%w). Run `yolo check`, then launch again", err)
	}
	policy, ok := plan.OperationPolicies[source]
	if !ok {
		return brokerpolicy.Policy{}, BrokerRouting{}, fmt.Errorf("source %s has no policy loaded. Run `yolo check`, then launch again", source)
	}
	routing := BrokerRouting{Policy: policy, Contexts: map[string]BrokerExecutionContext{}}
	for _, c := range plan.Contexts {
		if c.Source == source && c.Selected {
			routing.Contexts[c.Name] = c
		}
	}
	return policy, routing, nil
}
