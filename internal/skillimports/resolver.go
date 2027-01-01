package skillimports

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/gitbroker"
	"github.com/mschulkind-oss/yolo-jail/internal/gitproto"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
)

// Authority is a read-only snapshot of approval and current config authority. Resolve intersects
// these inputs again before starting the existing Git broker, so the caller cannot add scope or
// a grant by passing a remote in an import declaration.
type Authority struct {
	Workspace       string
	ApprovedRemotes []string
	CurrentRemotes  []string
	ApprovedGrants  []brokerscope.Grant
	CurrentGrants   []brokerscope.Grant
	Now             func() time.Time
}

// AuthorityFromWorkspace narrows the approval snapshot supplied by a launch or host command
// against the workspace's current remote URLs and current user-wide Git read grant. A failed
// remote read yields an empty current scope, never a wider one.
func AuthorityFromWorkspace(workspace string, approvedRemotes []string, approvedGrants []brokerscope.Grant) Authority {
	read := brokerscope.ReadAllRemotes(workspace)
	var current []string
	if read.Problem == "" {
		for _, remote := range read.Remotes {
			current = append(current, remote.Repo)
		}
	}
	return Authority{
		Workspace:       workspace,
		ApprovedRemotes: append([]string(nil), approvedRemotes...), CurrentRemotes: current,
		ApprovedGrants: append([]brokerscope.Grant(nil), approvedGrants...),
		CurrentGrants:  config.BrokeredUserGrants("git"),
	}
}

// Resolve is an explicit refresh operation. It always uses the filtered host Git broker and
// blocks on the workspace writer lock; launch cache policy is handled by ResolveLaunch.
func (s *Store) Resolve(ctx context.Context, entry config.SkillImport, authority Authority) (Resolution, error) {
	return s.resolveWithFetcher(ctx, entry, authority, gitbroker.FetchImport)
}

func (s *Store) resolveWithFetcher(ctx context.Context, entry config.SkillImport, authority Authority,
	fetch func(context.Context, gitbroker.ImportFetchRequest) (gitbroker.ImportFetchResult, error)) (Resolution, error) {
	if err := validateResolveEntry(entry); err != nil {
		return Resolution{}, err
	}
	if fetch == nil {
		return Resolution{}, errors.New("git broker fetcher is required")
	}
	if _, allowed, err := gitbroker.DecideImportAccessForWorkspace(s.importAccessRequest(entry.Git, authority)); err != nil || !allowed {
		if err != nil {
			return Resolution{}, err
		}
		return Resolution{}, errors.New("the git broker refused this import")
	}
	var record Resolution
	err := s.WithLock(func() error {
		var err error
		record, err = s.fetchAndRecord(ctx, entry, authority, fetch, false)
		return err
	})
	if err != nil {
		return Resolution{}, err
	}
	return record, nil
}

// LaunchSelection is one fresh launch's resolution of one workspace import together with the one
// current access decision that resolution made. The launch's projection reads the record it
// selected and that decision (ProjectSelected, InspectSelected): nothing decides access again and
// the record is not re-read. Access and Allowed are set whenever the decision was made; Resolution
// and Warning are set when a usable record was selected, and Err names why none was.
type LaunchSelection struct {
	Access     string
	Allowed    bool
	Resolution Resolution
	Warning    string
	Err        error
}

// ImportFetch is the brokered fetch a launch's selection makes. Production code leaves it as the
// Git broker's FetchImport; a test in another package swaps it to observe or refuse the remote.
var ImportFetch = gitbroker.FetchImport

// SelectLaunch is ResolveLaunch for a caller that projects the selection: the same refresh policy,
// and the access decision it made comes back with the record instead of being made a second time.
func (s *Store) SelectLaunch(ctx context.Context, entry config.SkillImport, authority Authority, now time.Time) (LaunchSelection, error) {
	return s.selectLaunchWithFetcher(ctx, entry, authority, now, ImportFetch)
}

// SelectUnchanged is the fresh launch's unchanged-selection step, run before SelectLaunch when
// the launch does not update. It makes the one current access decision, reads the matching record
// once, and checks that its commit is stored and its access class still allowed. A pinned rev or
// a tag with such a record is selected without contacting any remote. A branch with such a record
// is asked once, outside the store lock and under the launch-check deadline, whether it still
// names that commit: if so it is selected; if the check fails or times out the recorded commit is
// kept with the usual warning and the remote is not asked again. It reports ok=false when the
// record is missing or unusable or the branch moved, and the caller then runs SelectLaunch. Either
// way nothing is written and no store lock is taken, and no object is fetched.
func (s *Store) SelectUnchanged(ctx context.Context, entry config.SkillImport, authority Authority) (LaunchSelection, bool, error) {
	if validateEntry(entry) != nil || ImportFetch == nil {
		return LaunchSelection{}, false, nil // SelectLaunch reports the same refusal
	}
	decision := s.decideLaunchAccess(entry, authority)
	sel := LaunchSelection{Access: decision.access, Allowed: decision.allowed}
	if decision.err != nil {
		sel.Err = decision.err
		return sel, true, decision.err
	}
	if !decision.allowed {
		sel.Err = errors.New("the git broker refused this import")
		return sel, true, sel.Err
	}
	current, currentOK := s.Resolution(entry.Handle, entry)
	if !currentOK || !s.HasCommit(current.Commit) || !cacheAccessAllows(current.AccessClass, decision.access) {
		return LaunchSelection{}, false, nil
	}
	if !refreshDue(entry, current) {
		sel.Resolution = current
		return sel, true, nil
	}
	checkCtx, cancel := s.launchCheckContext(ctx)
	defer cancel()
	checked, checkErr := ImportFetch(checkCtx, s.importRequest(entry, authority, current.Commit, true))
	if checkErr == nil && checked.Unchanged && strings.EqualFold(checked.Commit, current.Commit) {
		sel.Resolution = current
		return sel, true, nil
	}
	if checkErr == nil {
		return LaunchSelection{}, false, nil // moved: SelectLaunch lists again under the lock and fetches
	}
	if entry.Rev == "" && !current.ResolvedAt.IsZero() {
		sel.Resolution = current
		sel.Warning = "the Git broker could not refresh this branch; the last usable commit is staged"
		return sel, true, nil
	}
	return LaunchSelection{}, false, nil
}

// ResolveLaunch refreshes a fresh launch's selection only when its record/store/access state
// requires it. Attach callers never use this method. The returned warning describes a failed
// branch refresh for which the old, still-usable commit was retained.
func (s *Store) ResolveLaunch(ctx context.Context, entry config.SkillImport, authority Authority, now time.Time) (Resolution, string, error) {
	sel, err := s.SelectLaunch(ctx, entry, authority, now)
	return sel.Resolution, sel.Warning, err
}

func (s *Store) resolveLaunchWithFetcher(ctx context.Context, entry config.SkillImport, authority Authority, now time.Time,
	fetch func(context.Context, gitbroker.ImportFetchRequest) (gitbroker.ImportFetchResult, error)) (Resolution, string, error) {
	sel, err := s.selectLaunchWithFetcher(ctx, entry, authority, now, fetch)
	return sel.Resolution, sel.Warning, err
}

func (s *Store) selectLaunchWithFetcher(ctx context.Context, entry config.SkillImport, authority Authority, now time.Time,
	fetch func(context.Context, gitbroker.ImportFetchRequest) (gitbroker.ImportFetchResult, error)) (LaunchSelection, error) {
	if err := validateEntry(entry); err != nil {
		return LaunchSelection{}, err
	}
	if fetch == nil {
		return LaunchSelection{}, errors.New("git broker fetcher is required")
	}
	decision := s.decideLaunchAccess(entry, authority)
	return s.selectLaunchDecided(ctx, entry, authority, fetch, decision)
}

// importDecision is one current access decision for an import: the access class and whether the
// broker allows the import at all, or the error that kept it from deciding.
type importDecision struct {
	access  string
	allowed bool
	err     error
}

func (s *Store) decideLaunchAccess(entry config.SkillImport, authority Authority) importDecision {
	access, allowed, err := gitbroker.DecideImportAccessForWorkspace(s.importAccessRequest(entry.Git, authority))
	return importDecision{access: access, allowed: allowed, err: err}
}

// selectLaunchDecided is the locked selection for an import whose access was decided once by the
// caller, so the selection it returns carries that decision.
func (s *Store) selectLaunchDecided(ctx context.Context, entry config.SkillImport, authority Authority,
	fetch func(context.Context, gitbroker.ImportFetchRequest) (gitbroker.ImportFetchResult, error), decision importDecision) (LaunchSelection, error) {
	access, allowed, err := decision.access, decision.allowed, decision.err
	sel := LaunchSelection{Access: access, Allowed: allowed}
	finish := func(record Resolution, warning string, err error) (LaunchSelection, error) {
		sel.Resolution, sel.Warning, sel.Err = record, warning, err
		return sel, err
	}
	if err != nil {
		return finish(Resolution{}, "", err)
	}
	if !allowed {
		return finish(Resolution{}, "", errors.New("the git broker refused this import"))
	}
	current, currentOK := s.Resolution(entry.Handle, entry)
	usable := currentOK && s.HasCommit(current.Commit) && cacheAccessAllows(current.AccessClass, access)
	if usable && !refreshDue(entry, current) {
		return finish(current, "", nil)
	}

	// A launch with a current usable record does not queue behind a refresh it does not own.
	if usable && refreshDue(entry, current) {
		var refreshWarning string
		locked, err := s.TryWithLock(func() error {
			current, currentOK = s.Resolution(entry.Handle, entry)
			usable = currentOK && s.HasCommit(current.Commit) && cacheAccessAllows(current.AccessClass, access)
			if usable && !refreshDue(entry, current) {
				return nil
			}
			fresh, fetchErr := s.launchCheck(ctx, entry, authority, fetch)
			if fetchErr == nil {
				current, usable = fresh, true
				return nil
			}
			if usable && entry.Rev == "" && !current.ResolvedAt.IsZero() {
				refreshWarning = "the Git broker could not refresh this branch; the last usable commit is staged"
				return nil // fetchAndRecord does not mutate the previous record on failure
			}
			return fetchErr
		})
		if err != nil {
			return finish(Resolution{}, "", err)
		}
		if !locked {
			return finish(current, "", nil)
		}
		if usable {
			return finish(current, refreshWarning, nil)
		}
		return finish(Resolution{}, "", errors.New("no usable import resolution is available"))
	}

	// No usable content (including an authenticated record under anonymous-only access) waits
	// for an in-flight writer, then consumes its record or makes one attempt itself.
	var warning string
	err = s.WithLock(func() error {
		current, currentOK = s.Resolution(entry.Handle, entry)
		usable = currentOK && s.HasCommit(current.Commit) && cacheAccessAllows(current.AccessClass, access)
		if usable && !refreshDue(entry, current) {
			return nil
		}
		fresh, fetchErr := s.fetchAndRecord(ctx, entry, authority, fetch, false)
		if fetchErr == nil {
			current, usable = fresh, true
			return nil
		}
		if usable && entry.Rev == "" {
			warning = "the Git broker could not refresh this branch; the last usable commit is staged"
			return nil
		}
		return fetchErr
	})
	if err != nil {
		return finish(Resolution{}, "", err)
	}
	if !usable {
		return finish(Resolution{}, "", errors.New("no usable import resolution is available"))
	}
	return finish(current, warning, nil)
}

// FetchForCommand prepares a resolution while the command owns the whole config/record
// transaction. Publication is the caller's final step, after its targeted config edit succeeds.
func (s *Store) FetchForCommand(ctx context.Context, entry config.SkillImport, authority Authority) (Resolution, error) {
	if s.commandLock == nil {
		return Resolution{}, errors.New("skill command transaction lock is required")
	}
	if err := validateResolveEntry(entry); err != nil {
		return Resolution{}, err
	}
	record, _, err := s.fetchResolution(ctx, entry, authority, gitbroker.FetchImport, "")
	return record, err
}

func (s *Store) fetchAndRecord(ctx context.Context, entry config.SkillImport, authority Authority,
	fetch func(context.Context, gitbroker.ImportFetchRequest) (gitbroker.ImportFetchResult, error), cheapCheck bool) (Resolution, error) {
	previous, hadPrevious := s.Resolution(entry.Handle, entry)
	unchangedIf := ""
	if cheapCheck && hadPrevious {
		unchangedIf = previous.Commit
	}
	record, unchanged, err := s.fetchResolution(ctx, entry, authority, fetch, unchangedIf)
	if err != nil {
		return Resolution{}, err
	}
	if unchanged {
		// The ref still names the recorded commit and nothing was fetched: the record, its
		// ResolvedAt included (when this commit was resolved), stays exactly as written.
		return previous, nil
	}
	if err := s.WriteResolution(record); err != nil {
		return Resolution{}, err
	}
	if !hadPrevious {
		record.Change = &ResolutionChange{}
	} else if previous.Commit != record.Commit {
		record.Change = &ResolutionChange{PreviousCommit: previous.Commit}
	}
	return record, nil
}

func (s *Store) fetchResolution(ctx context.Context, entry config.SkillImport, authority Authority,
	fetch func(context.Context, gitbroker.ImportFetchRequest) (gitbroker.ImportFetchResult, error), unchangedIf string) (Resolution, bool, error) {
	fetched, err := fetch(ctx, s.importRequest(entry, authority, unchangedIf, false))
	if err != nil {
		return Resolution{}, false, err
	}
	if fetched.Unchanged {
		if unchangedIf == "" || !strings.EqualFold(fetched.Commit, unchangedIf) {
			return Resolution{}, false, errors.New("the git broker reported an unchanged import that was not asked about")
		}
		return Resolution{}, true, nil
	}
	repo, err := gitproto.Identity(entry.Git)
	if err != nil {
		return Resolution{}, false, err
	}
	ref := entry.Ref
	if ref == "" && entry.Rev == "" {
		switch {
		case strings.HasPrefix(fetched.ResolvedRef, "refs/heads/"):
			ref = strings.TrimPrefix(fetched.ResolvedRef, "refs/heads/")
		case strings.HasPrefix(fetched.ResolvedRef, "refs/tags/"):
			ref = strings.TrimPrefix(fetched.ResolvedRef, "refs/tags/")
		}
	}
	record := Resolution{
		Version: resolutionVersion, Handle: entry.Handle, Git: entry.Git, Rev: entry.Rev, Ref: ref,
		ResolvedRef: fetched.ResolvedRef, Repo: repo, Commit: fetched.Commit,
		AccessClass: fetched.AccessClass, ResolvedAt: time.Now().UTC(),
	}
	return record, false, nil
}

// importRequest is the brokered fetch request for one import under authority. listOnly asks for the
// one ref listing alone (unchangedIf names the commit the caller holds).
func (s *Store) importRequest(entry config.SkillImport, authority Authority, unchangedIf string, listOnly bool) gitbroker.ImportFetchRequest {
	return gitbroker.ImportFetchRequest{
		Workspace: s.workspace, URL: entry.Git, Revision: entry.Rev, Ref: entry.Ref, UnchangedIf: unchangedIf,
		ListOnly: listOnly, StoreDir: s.ObjectDirectory(),
		ApprovedRemotes: authority.ApprovedRemotes, CurrentRemotes: authority.CurrentRemotes,
		ApprovedGrants: authority.ApprovedGrants, CurrentGrants: authority.CurrentGrants, Now: authority.Now,
	}
}

func validateResolveEntry(entry config.SkillImport) error {
	if !validHandle(entry.Handle) || entry.Git == "" || entry.Rev != "" && !validObjectID(entry.Rev) ||
		entry.Ref != "" && !validImportRef(entry.Ref) {
		return errors.New("a valid skill import declaration is required")
	}
	if _, err := gitproto.Identity(entry.Git); err != nil {
		return errors.New("a valid broker-supported Git URL is required")
	}
	return nil
}

func validateEntry(entry config.SkillImport) error {
	if err := validateResolveEntry(entry); err != nil || entry.Rev == "" && entry.Ref == "" {
		return errors.New("a valid skill import declaration is required")
	}
	return nil
}

func (s *Store) importAccessRequest(remote string, authority Authority) gitbroker.ImportAccessRequest {
	workspace := authority.Workspace
	if workspace == "" {
		workspace = s.workspace
	}
	return gitbroker.ImportAccessRequest{
		Remote:          remote,
		Workspace:       workspace,
		ApprovedRemotes: authority.ApprovedRemotes,
		CurrentRemotes:  authority.CurrentRemotes,
		ApprovedGrants:  authority.ApprovedGrants,
		CurrentGrants:   authority.CurrentGrants,
		Now:             authority.Now,
	}
}

func cacheAccessAllows(stored, current string) bool {
	if stored == AccessAnonymous {
		return current == AccessAnonymous || current == AccessAuthenticated
	}
	return stored == AccessAuthenticated && current == AccessAuthenticated
}

// refreshDue reports whether a fresh launch checks the record: every branch import is checked at
// every fresh launch (docs/reference/local-pack-clones.md#LPC-D16), with no age throttle. A pinned
// rev and a tag never move, so they never refresh. The transport is the git broker's fetch:
// the check is FetchImport with UnchangedIf set to the recorded commit, so an unmoved branch costs
// one ref listing and a moved one fetches, under the pack-check deadline.
func refreshDue(entry config.SkillImport, record Resolution) bool {
	return entry.Rev == "" && strings.HasPrefix(record.ResolvedRef, "refs/heads/")
}

// launchCheck runs one brokered moved-or-fetch under the launch's check deadline.
func (s *Store) launchCheck(ctx context.Context, entry config.SkillImport, authority Authority,
	fetch func(context.Context, gitbroker.ImportFetchRequest) (gitbroker.ImportFetchResult, error)) (Resolution, error) {
	ctx, cancel := s.launchCheckContext(ctx)
	defer cancel()
	return s.fetchAndRecord(ctx, entry, authority, fetch, true)
}

// launchCheckContext bounds one launch's brokered check by the launch-check deadline.
func (s *Store) launchCheckContext(ctx context.Context) (context.Context, context.CancelFunc) {
	deadline := s.refreshDeadline
	if deadline <= 0 {
		deadline = packsrc.LaunchCheckPolicy().Deadline
	}
	return context.WithTimeout(ctx, deadline)
}
