package gitbroker

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/approvalwait"
	"github.com/mschulkind-oss/yolo-jail/internal/brokercore"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerpolicy"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/gitproto"
)

const fetchWait = 30 * time.Second

func fetchTimedResource(repo string) (string, error) {
	return brokerstore.OperationResourceKey(
		brokerstore.RoleRead,
		brokerstore.CallResourceKey([]brokerstore.CallResource{{Type: "repo", ID: repo}}),
		"",
	)
}

func hasLiveTimedFetch(store *brokerstore.Store, workspace, repo string) (bool, error) {
	if store == nil || workspace == "" || repo == "" {
		return false, nil
	}
	resource, err := fetchTimedResource(repo)
	if err != nil {
		return false, err
	}
	_, live, err := store.LiveWorkingKind(workspace, repo, resource, brokerstore.WorkingCallPrefix+ReadCapability)
	return live, err
}

func evaluateFetchDecision(f brokerscope.File, remoteURL string) (brokerpolicy.Decision, string, error) {
	if !scopeContains(f, remoteURL) {
		return brokerpolicy.Refuse, outOfScope(remoteURL, f), nil
	}
	repo, err := gitproto.Identity(remoteURL)
	if err != nil {
		return brokerpolicy.Refuse, err.Error(), nil
	}
	var snapshotPtr *brokerscope.PolicySnapshot
	if f.PolicySnapshot != nil {
		snap, err := brokerscope.ReadPolicy(f, f.PolicySnapshot.DeclarationHash, f.PolicySnapshot.InputDigest)
		if err != nil {
			return brokerpolicy.Refuse, "", err
		}
		snapshotPtr = &snap
	}
	policy, err := config.NativeFetchPolicyRules(Source, ReadCapability, f.Workspace, snapshotPtr, f.Grants, repo)
	if err != nil {
		return brokerpolicy.Refuse, "", err
	}
	decision := policy.Decide([]brokerpolicy.Operation{{
		Source: Source,
		Cell:   ReadCapability,
		Kind:   brokerpolicy.Read,
		Chain:  []brokerpolicy.Resource{{Type: "repo", ID: repo}},
	}}, f.Workspace, nil)
	if decision.Decision == brokerpolicy.Refuse {
		return brokerpolicy.Refuse, config.BrokerNoReadRefusal(Source, ReadCapability, remoteURL, f.LiveScope), nil
	}
	return decision.Decision, "", nil
}

func (b *Broker) fetchCredentialAllowed(ctx context.Context, remoteURL string, needCredential bool, onceAuthorized *bool) (bool, string, error) {
	live, err := brokercore.Live(Source, b.scopeFile, b.bound, b.start)
	if err != nil {
		return false, "", err
	}
	if b.importAnonymous {
		return false, "anonymous import", nil
	}
	if scopeContains(live, remoteURL) {
		if err := brokerscope.ValidateCurrentWithMatcher(b.scopeFile, b.bound, remoteURL, equivalentEndpoint); err != nil {
			return false, "", err
		}
	}
	decision, denial, err := evaluateFetchDecision(live, remoteURL)
	if err != nil {
		return false, "", err
	}
	repo, _ := gitproto.Identity(remoteURL)
	switch decision {
	case brokerpolicy.Refuse:
		return false, denial, nil
	case brokerpolicy.Run:
		return true, "", nil
	case brokerpolicy.Hold:
		if onceAuthorized != nil && *onceAuthorized {
			return true, "", nil
		}
		if liveTimed, err := hasLiveTimedFetch(b.store, b.bound.Workspace, repo); err == nil && liveTimed {
			return true, "", nil
		}
		if !needCredential || b.importNoAsk || b.store == nil {
			return false, config.BrokerNoReadRefusal(Source, ReadCapability, remoteURL, live.LiveScope), nil
		}
		return b.askForFetch(ctx, remoteURL, repo, onceAuthorized)
	default:
		return false, denial, nil
	}
}

func (b *Broker) askForFetch(ctx context.Context, remoteURL, repo string, onceAuthorized *bool) (bool, string, error) {
	q := b.fetchRequest(remoteURL, repo)
	gate := func(parent brokerstore.Request) (brokerstore.Policy, error) {
		if err := ctx.Err(); err != nil {
			return brokerstore.Policy{}, err
		}
		if !brokerstore.SameWorkspace(parent.Workspace, q.Workspace) {
			return brokerstore.Policy{}, errors.New("the approval belongs to another workspace")
		}
		held := parent
		held.Jail, held.Start, held.LaunchID, held.Workspace = q.Jail, q.Start, q.LaunchID, q.Workspace
		if _, err := b.revalidate(held); err != nil {
			return brokerstore.Policy{}, fmt.Errorf("the grant's own request no longer passes this launch's scope: %w", err)
		}
		return b.revalidate(q)
	}
	_, ok, filed, err := b.store.SpendExactOrFileContext(ctx, q, gate, nil)
	var filing *brokerstore.FilingError
	switch {
	case errors.As(err, &filing):
		return false, filingRefusal(filing.Err).next, nil
	case err != nil:
		return false, storeRefusal(err).next, nil
	case ok:
		if onceAuthorized != nil {
			*onceAuthorized = true
		}
		return true, "", nil
	}
	fmt.Fprintf(b.log, "%s: request %s is pending; run `yolo approve %s` on the host\n", Name, filed.ID, filed.ID)
	status, waitErr := b.waitStatusWithLimit(ctx, q.Jail, filed.ID, fetchWait)
	switch {
	case waitErr != nil || status.State == "pending":
		return false, fmt.Sprintf("fetch needs approval (request %s is pending; run `yolo approve %s` on the host)", filed.ID, filed.ID), nil
	case status.State != "allowed":
		return false, answeredRefusal(filed.ID, status.State).next, nil
	}
	if status.Answer == approvalwait.AnswerFor {
		live, err := brokercore.Live(Source, b.scopeFile, b.bound, b.start)
		if err != nil {
			return false, "", err
		}
		if err := brokerscope.ValidateCurrentWithMatcher(b.scopeFile, b.bound, remoteURL, equivalentEndpoint); err != nil {
			return false, "", err
		}
		decision, denial, err := evaluateFetchDecision(live, remoteURL)
		if err != nil {
			return false, "", err
		}
		if decision == brokerpolicy.Refuse {
			return false, denial, nil
		}
		if decision == brokerpolicy.Run {
			return true, "", nil
		}
		if liveTimed, err := hasLiveTimedFetch(b.store, b.bound.Workspace, repo); err == nil && liveTimed {
			return true, "", nil
		}
		return false, answeredRefusal(filed.ID, "allowed").next, nil
	}
	if _, ok, err := b.store.ConsumeExactDispatchContext(ctx, q.Workspace, q.Jail, setFetch, q.Digest, gate, nil); err != nil {
		return false, storeRefusal(err).next, nil
	} else if ok {
		if onceAuthorized != nil {
			*onceAuthorized = true
		}
		return true, "", nil
	}
	return false, answeredRefusal(filed.ID, "allowed").next, nil
}
