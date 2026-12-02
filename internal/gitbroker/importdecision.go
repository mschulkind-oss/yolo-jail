package gitbroker

import (
	"errors"
	"fmt"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerpolicy"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
	"github.com/mschulkind-oss/yolo-jail/internal/gitproto"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// ImportAccessRequest describes one import URL and the workspace/approval inputs used by
// DecideImportAccessForWorkspace.
type ImportAccessRequest struct {
	Remote          string
	Workspace       string
	ApprovedRemotes []string
	CurrentRemotes  []string
	ApprovedGrants  []brokerscope.Grant
	CurrentGrants   []brokerscope.Grant
	Now             func() time.Time
}

// DecideImportAccess gives cache readers the broker's local decision for one import URL. It
// intersects approval with current remotes/grants, then applies the same exact URL and
// fetch-policy checks as a fetch request. HTTPS always retains the broker's anonymous-only path
// when authenticated authority is absent; SSH/scp is refused without filing a request.
func DecideImportAccess(remote string, approvedRemotes, currentRemotes []string,
	approvedGrants, currentGrants []brokerscope.Grant) (accessClass string, allowed bool, err error) {
	return DecideImportAccessForWorkspace(ImportAccessRequest{
		Remote:          remote,
		ApprovedRemotes: approvedRemotes,
		CurrentRemotes:  currentRemotes,
		ApprovedGrants:  approvedGrants,
		CurrentGrants:   currentGrants,
	})
}

// DecideImportAccessForWorkspace evaluates import access using the common fetch evaluator and
// any live timed fetch entry for req.Workspace without ever filing a pending request.
func DecideImportAccessForWorkspace(req ImportAccessRequest) (accessClass string, allowed bool, err error) {
	transport, err := transportOf(req.Remote)
	if err != nil {
		return "", false, fmt.Errorf("git broker refused import URL: %w", err)
	}
	if err := rejectURLCredentials(req.Remote); err != nil {
		return "", false, err
	}
	repo, err := gitproto.Identity(req.Remote)
	if err != nil {
		return "", false, err
	}
	scope := brokerscope.File{
		Workspace: req.Workspace,
		Form:      brokerscope.FormRemoteURL,
		Repos:     intersectStrings(req.ApprovedRemotes, req.CurrentRemotes),
		Grants:    intersectReadGrants(req.ApprovedGrants, req.CurrentGrants),
	}
	decision, _, evalErr := evaluateFetchDecision(scope, req.Remote)
	if evalErr != nil {
		if transport == transportHTTPS {
			return ImportAccessAnonymous, true, nil
		}
		return "", false, evalErr
	}
	authenticated := decision == brokerpolicy.Run
	if decision == brokerpolicy.Hold && req.Workspace != "" {
		store := &brokerstore.Store{Dir: paths.BrokerSourceDir(Source), Source: Source, Now: req.Now}
		if live, err := hasLiveTimedFetch(store, req.Workspace, repo); err == nil && live {
			authenticated = true
		}
	}
	if authenticated {
		return ImportAccessAuthenticated, true, nil
	}
	if transport == transportHTTPS {
		return ImportAccessAnonymous, true, nil
	}
	return "", false, errors.New("the git broker refused this SSH import: it needs the exact approved remote URL and the current broad Git read grant")
}
