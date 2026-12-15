package ghbroker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/brokeraudit"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerlock"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// workingset.go is what covers a GitHub write before it asks (docs/design/boundary-broker.md
// §5.7, §5.8, §7, BB-D76, BB-D92, BB-D95, BB-D97), checked in the design's order, so an Allow
// once is spent only when nothing lasting covers the write:
//
//  1. a user grant: a `create-pr` or `create-issue` grant the live scope file holds on the
//     repository (or on `*`), while the user's own config still allows its kind, covers that
//     creation; a `runs` grant naming the workflow's file (or `*`) covers its run on the
//     repository's default branch and on no other ref, a re-run of a run of that branch, and
//     the cancel of any run (runs.go); an `approve-run`
//     grant naming the run's triggering actor (or `*`) covers approving a run whose head is the
//     repository itself, never a fork's (approverun.go);
//  2. a working-set entry: a PR or issue in the workspace's working set covers every
//     non-merge write to it (comment, edit, review, ready, close, reopen, and `gh api` writes
//     under its pulls/{n} or issues/{n}), unless one host read of issues/{n} shows it merged,
//     which ends the entry and makes the write ask;
//  3. a timed grant: a human's `yolo approve <id> --for <duration>` on the request's kind and
//     resource, until its clock runs out;
//  4. Allow once, as built (window.go).
//
// A covered write is authorized and dispatched under the store's one transaction lock, the
// live host authority re-read inside it, and a required audit line written before gh runs,
// as the standing path and an Allow once are. What the agent creates under any of them joins
// the working set, by the number gh reports (createdNumber); a merge through the broker ends
// the PR's entry. The scope, the refused commands and the read floor are the classifier's and
// Authority.Classify's, and nothing here reaches past them (BB-P8).

// The audit sets a covered write falls in, as the git source names its own.
const (
	setCreatePR    = GrantCreatePR
	setCreateIssue = GrantCreateIssue
	setWorkingSet  = "working-set"
	setTimed       = "timed-grant"
	setCell        = "cell"
)

// createGrantKind is the user grant kind that covers a creation target, "" for any other.
func createGrantKind(t writeTarget) string {
	switch t.Kind {
	case targetCreatePR:
		return GrantCreatePR
	case targetCreateIssue:
		return GrantCreateIssue
	}
	return ""
}

// userGrantCovers reports whether a user grant covers the write now: for a creation target t,
// the live scope file holds a grant of its kind on the repository or on `*`; for a command a runs
// grant can cover (runsOf), a runs grant naming its workflow or `*` (a dispatch's workflow from
// the argv; named, the workflow read from a re-run's run, or any runs grant on the repository
// for a cancel and for a re-run before its run is read); for a run approval (approveRunOf), an
// approve-run grant naming the actor named or `*` (any approve-run grant on the repository when
// named is "", before the run is read); and the host user's own config still allows that kind
// (BB-D96). Every failure to read either covers nothing. A dispatch's ref and a run's head are
// not read here: coveredWrite checks them (runsCovered, approveRunCovered).
func (b *Broker) repoAllowsKind(repo, kind string) bool {
	kinds, _, notes, err := config.BrokeredGrantKindsForRepoWithNotes(Source, SourceHost+"/"+repo)
	reason := ""
	switch {
	case err != nil:
		reason = "could not read `allow.gh` in user config for " + repo + ": " + err.Error()
	case len(notes) != 0:
		reason = strings.Join(notes, "; ")
	}
	brokerstore.RecordAuthorityNote(b.workspace, b.jailLaunchID(), Source, reason, "run `yolo check` on the host, then retry")
	if err != nil {
		return false
	}
	return slices.Contains(kinds, kind)
}

func (b *Broker) userGrantCovers(t writeTarget, argv []string, named string) (string, bool) {
	kind := createGrantKind(t)
	a, isRuns := runsOf(argv, t)
	if kind == "" && isRuns {
		kind = GrantRuns
	}
	if _, approve := approveRunOf(argv, t); kind == "" && approve {
		if strings.HasPrefix(named, "fork:") {
			kind = GrantApproveForkRuns
		} else {
			kind = GrantApproveRun
		}
	}
	rel, isRelease := releasesOf(argv, t)
	if kind == "" && isRelease {
		kind = GrantReleases
	}
	if kind == "" && labelsOf(argv, t) {
		kind = GrantLabels
	}
	proj, isProject := projectsOf(argv, t)
	if kind == "" && isProject {
		kind = GrantProjects
	}
	if kind == "" || b.authority == nil {
		return "", false
	}
	f, err := b.authority.live()
	if err != nil {
		return "", false
	}
	held := false
	switch kind {
	case GrantRuns:
		workflow := named
		switch a.Op {
		case runsDispatch:
			workflow = a.Dispatch.Workflow
		case runsCancel:
			workflow = ""
		}
		held = runsGrantHeld(f.Grants, t.Repo, workflow)
	case GrantApproveRun:
		if named == "" {
			if approveRunGrantHeld(f.Grants, t.Repo, "") && b.repoAllowsKind(t.Repo, GrantApproveRun) {
				return GrantApproveRun, true
			}
			if approveForkRunGrantHeld(f.Grants, t.Repo, "") && b.repoAllowsKind(t.Repo, GrantApproveForkRuns) {
				return GrantApproveForkRuns, true
			}
			return "", false
		}
		held = approveRunGrantHeld(f.Grants, t.Repo, named)
	case GrantApproveForkRuns:
		actor := strings.TrimPrefix(named, "fork:")
		held = approveForkRunGrantHeld(f.Grants, t.Repo, actor)
	case GrantReleases:
		mode := rel.Mode
		if named != "" {
			mode = named
		}
		held = releasesGrantHeld(f.Grants, t.Repo, mode)
	case GrantLabels:
		held = labelsGrantHeld(f.Grants, t.Repo)
	case GrantProjects:
		if named != "" {
			allHeld := true
			for _, board := range strings.Split(named, ",") {
				if !projectsGrantHeld(f.Grants, t.Repo, board) {
					allHeld = false
					break
				}
			}
			held = allHeld
		} else {
			held = projectsGrantHeld(f.Grants, t.Repo, proj.Board)
		}
	default:
		for _, g := range f.Grants {
			if g.Kind == kind && grantRepoCovers(g, t.Repo) {
				held = true
			}
		}
	}
	if !held {
		return "", false
	}
	if !b.repoAllowsKind(t.Repo, kind) {
		return "", false
	}
	return kind, true
}

// issueState is what one host read of a repository's issues/{n} says about the number.
type issueState struct {
	PR     bool
	Merged bool
	// Closed is a closed item that was not merged: it leaves the working set (OQ-GW10).
	Closed bool
	// Title and Opener are the item's title and opener's login, from the same read, for the
	// hand-over request's approval line (GW-D82). Neither grants anything.
	Title  string
	Opener string
}

// endReasonOf is why an item's working-set entries end: closed, else merged.
func endReasonOf(closed bool) string {
	if closed {
		return brokerstore.EndClosed
	}
	return brokerstore.EndMerged
}

// readIssue is the one host read the broker makes of t's issues/{n} (§5.7, BB-D97): whether
// the number is a PR, and whether that PR is merged. Routed through factRead so read policy
// and the 4-fact cap apply.
func (b *Broker) readIssue(ctx context.Context, fs *factSession, t writeTarget) (issueState, error) {
	var obj struct {
		Number int    `json:"number"`
		State  string `json:"state"`
		Title  string `json:"title"`
		User   struct {
			Login string `json:"login"`
		} `json:"user"`
		PullRequest *struct {
			MergedAt *string `json:"merged_at"`
		} `json:"pull_request"`
	}
	if err := b.factRead(ctx, fs, t.Repo, "repos/"+t.Repo+"/issues/"+strconv.Itoa(t.Number), &obj); err != nil {
		if isFactLimitErr(err) || isFactWithheldErr(err) {
			return issueState{}, err
		}
		if err.Error() == "unreadable answer" {
			return issueState{}, errors.New("unreadable issue")
		}
		return issueState{}, err
	}
	if obj.Number != t.Number {
		return issueState{}, errors.New("unreadable issue")
	}
	s := issueState{PR: obj.PullRequest != nil}
	s.Merged = s.PR && obj.PullRequest.MergedAt != nil && *obj.PullRequest.MergedAt != ""
	s.Closed = obj.State == "closed" && !s.Merged
	s.Title, s.Opener = obj.Title, obj.User.Login
	return s, nil
}

type prReviewState struct {
	Number             int
	Merged             bool
	Closed             bool
	RequestedReviewers []string
}

func (p prReviewState) hasRequestedReviewer(login string) bool {
	for _, r := range p.RequestedReviewers {
		if strings.EqualFold(r, login) {
			return true
		}
	}
	return false
}

func (b *Broker) readPRRequestedReviewers(ctx context.Context, fs *factSession, t writeTarget) (prReviewState, error) {
	var obj struct {
		Number             int    `json:"number"`
		State              string `json:"state"`
		Merged             bool   `json:"merged"`
		RequestedReviewers []struct {
			Login string `json:"login"`
		} `json:"requested_reviewers"`
	}
	if err := b.factRead(ctx, fs, t.Repo, "repos/"+t.Repo+"/pulls/"+strconv.Itoa(t.Number), &obj); err != nil {
		if isFactLimitErr(err) || isFactWithheldErr(err) {
			return prReviewState{}, err
		}
		if err.Error() == "unreadable answer" {
			return prReviewState{}, errors.New("unreadable pull request")
		}
		return prReviewState{}, err
	}
	if obj.Number != t.Number {
		return prReviewState{}, errors.New("unreadable pull request")
	}
	out := prReviewState{
		Number: obj.Number,
		Merged: obj.Merged,
		Closed: obj.State == "closed" && !obj.Merged,
	}
	for _, r := range obj.RequestedReviewers {
		if r.Login != "" {
			out.RequestedReviewers = append(out.RequestedReviewers, r.Login)
		}
	}
	return out, nil
}

func (b *Broker) activeLogin(ctx context.Context, fs *factSession) (string, error) {
	if fs != nil && fs.loginLoaded {
		return fs.login, fs.loginErr
	}
	var login string
	var err error
	if b.runner != nil {
		acct, acctErr := b.runner.ActiveAccount()
		if acctErr != nil {
			err = acctErr
		} else {
			login = acct.Login
		}
	} else {
		raw, rawErr := b.hostReadRaw(ctx, []string{"auth", "status", "--hostname", "github.com", "--active", "--json", "hosts"})
		if rawErr != nil {
			err = rawErr
		} else {
			var doc struct {
				Hosts map[string][]struct {
					Active bool   `json:"active"`
					Login  string `json:"login"`
				} `json:"hosts"`
			}
			if jErr := json.Unmarshal(raw, &doc); jErr != nil {
				err = jErr
			} else {
				for _, e := range doc.Hosts["github.com"] {
					if e.Active {
						login = e.Login
						break
					}
				}
			}
		}
	}
	if fs != nil {
		fs.loginLoaded, fs.login, fs.loginErr = true, login, err
	}
	return login, err
}

// coveredWrite runs the write when a user grant, a working-set entry or a timed grant covers
// it, and reports its exit code, a message for the agent, and true. False means nothing
// lasting covers it, and the write goes on to Allow once or a request.
func (b *Broker) coveredWrite(ctx context.Context, fs *factSession, req Request, jail string, d Decision, t writeTarget,
	stdout, stderr func([]byte), ev *brokeraudit.Event, facts *writeDecisionFacts) (int, string, bool) {
	if b.store == nil || b.authority == nil || b.audit == nil {
		return 0, "", false
	}
	if jail != paths.JailShortHash(b.authority.scope.Container) || b.startID != b.authority.start {
		return 0, "", false
	}
	// gate re-reads the live host authority inside the transaction: the scope, the read floor,
	// the refusals and the user's sets all still admit this exact command as a write of the
	// same kind on the same resource.
	gate := func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		current, _, err := b.authority.Classify(req.Argv, req.Repo)
		if err != nil {
			return err
		}
		if current.Outcome != OutcomeWindowed || !slices.Equal(current.Argv, d.Argv) || targetOf(current.Argv, current.Repos) != t {
			return errors.New("what this command would change is different now from when it was checked; run the command again")
		}
		return nil
	}
	code := ExitTempFail
	var captured bytes.Buffer
	// runs is the decision that runs: d itself, except for a dispatch a runs grant covers, whose ref is pinned to the full default branch ref the broker checked.
	runs := d
	run := func(set, by string) error {
		if err := b.audit.RequiredContext(ctx, brokeraudit.Event{Event: "covered-authorized", Service: Source, Jail: jail,
			Workspace: b.workspace, Argv: runs.Argv, Repo: strings.Join(d.Repos, ","), Set: set, Cell: ev.Cell, Grant: by,
			Outcome: "authorized-before-dispatch"}); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		ev.Set, ev.Grant = set, by
		code = b.dispatch(ctx, req, runs, captureInto(&captured, stdout), stderr, ev)
		return nil
	}
	finish := func(err error, by string) (int, string, bool) {
		if err != nil {
			return ExitUnavailable, "The broker could not check or record this write (" + err.Error() + "), so nothing ran. Run the command again; if it fails again, ask the human to run `yolo check` on the host.", true
		}
		if code == ghExitAuth {
			return ExitUnavailable, noHostLogin, true
		}
		b.afterWrite(t, d.Argv, code, captured.Bytes(), by, stderr)
		return code, "", true
	}

	// 1. A user grant. A runs grant covers a dispatch on the default branch alone, read by the
	// broker's own host read, and a re-run of a run whose head is that branch of the repository
	// itself; anything else asks like any repository write (runsCovered). A covered dispatch is
	// sent as refs/heads/<default>, so what runs is the branch that was checked.
	// An approve-run grant covers approving a run only once the broker's own read of the run
	// shows a granted actor triggered it from the repository itself (approveRunCovered).
	kind, ok := "", false
	actor := ""
	dispatchRef := ""
	if facts != nil {
		kind, ok, actor, dispatchRef = facts.userKind, facts.userGrant, facts.actor, facts.dispatchRef
	} else {
		kind, ok = b.userGrantCovers(t, d.Argv, "")
	}
	if ok && (kind == GrantApproveRun || kind == GrantApproveForkRuns) && facts == nil {
		var factErr error
		kind, actor, ok, factErr = b.approveRunCovered(ctx, fs, t, d.Argv, stderr)
		if isFactLimitErr(factErr) {
			return ExitNoPerm, factErr.Error(), true
		}
	}
	if ok && kind == GrantRuns {
		if facts != nil && facts.runsTried {
			if facts.pinned == nil {
				ok = false
			} else {
				runs.Argv = facts.pinned
			}
		} else {
			var argv []string
			var factErr error
			argv, actor, dispatchRef, ok, factErr = b.runsCovered(ctx, fs, t, d.Argv, stderr)
			if isFactLimitErr(factErr) {
				return ExitNoPerm, factErr.Error(), true
			}
			if ok {
				runs.Argv = argv
			}
		}
	}
	if ok && kind == GrantReleases {
		if facts != nil && facts.releasesTried {
			if facts.pinned == nil {
				ok = false
			} else {
				runs.Argv = facts.pinned
			}
		} else {
			var argv []string
			var factErr error
			argv, actor, ok, factErr = b.releasesCovered(ctx, fs, t, d.Argv, stderr)
			if isFactLimitErr(factErr) {
				return ExitNoPerm, factErr.Error(), true
			}
			if ok {
				runs.Argv = argv
			}
		}
	}
	if ok && kind == GrantProjects && facts == nil {
		var factErr error
		actor, ok, factErr = b.projectsCovered(ctx, fs, t, d.Argv, stderr)
		if isFactLimitErr(factErr) {
			return ExitNoPerm, factErr.Error(), true
		}
	}
	if ok {
		if afterGrantLook != nil {
			afterGrantLook()
		}
		err := brokerlock.WithTransactionContext(ctx, b.store.Dir, func() error {
			if err := gate(); err != nil {
				return err
			}
			if _, still := b.userGrantCovers(t, d.Argv, actor); !still {
				return errors.New("this workspace's " + kind + " grant no longer holds")
			}
			if dispatchRef != "" && !b.dispatchRefCovers(t.Repo, dispatchRef) {
				return errors.New("this workspace's " + GrantDispatchRefs + " grant no longer holds")
			}
			return run(kind, kind)
		})
		return finish(err, kind)
	}

	if facts != nil && facts.timedWithheldEntry.ID != "" {
		e := facts.timedWithheldEntry
		err := brokerlock.WithTransactionContext(ctx, b.store.Dir, func() error {
			if err := gate(); err != nil {
				return err
			}
			_, _, working, now, err := b.store.InspectContext(ctx)
			if err != nil {
				return err
			}
			cellName := facts.cell
			if cellName == "" {
				cellName = withheldCellOf(t)
			}
			if _, still := b.timedWithheldWriteCovers(working, now, t.Repo, cellName); !still {
				return errors.New("timed grant no longer covers this write")
			}
			return run(setTimed, e.ID)
		})
		return finish(err, e.ID)
	}
	// An `all` cell that runs (§4 step 3), for an item outside the working set: no entry to spend,
	// so the live cell is re-read inside the transaction, and the audit names its path.
	if facts != nil && facts.cellRuns {
		res := facts.res
		err := brokerlock.WithTransactionContext(ctx, b.store.Dir, func() error {
			if err := gate(); err != nil {
				return err
			}
			if cur := b.cellResolution(t.Repo, res.Table, res.Cell); !cur.runs() {
				return errors.New("this workspace's " + res.path() + " cell no longer holds")
			}
			ev.Cell = res.path()
			return run(setCell, res.path())
		})
		return finish(err, res.path())
	}
	// 2 and 3. A working-set entry or a timed grant on the resource.
	kinds, resource := t.coveringKinds(), t.resource()
	if len(kinds) == 0 || resource == "" {
		return 0, "", false
	}
	cell := ""
	var res cellRes
	if facts != nil {
		if !facts.workingFound || facts.failed != "" || facts.merged || facts.withheldFact {
			return 0, "", false
		}
		cell, res = facts.cell, facts.res
	} else if _, live, err := b.store.LiveWorkingKind(b.workspace, t.storeRepo(), resource, kinds...); err != nil || !live {
		return 0, "", false
	}
	if facts == nil && t.Verb != "" && t.Kind != targetMerge {
		state, err := b.readIssue(ctx, fs, t)
		if err != nil {
			if isFactLimitErr(err) {
				return ExitNoPerm, err.Error(), true
			}
			if isFactWithheldErr(err) {
				return 0, "", false
			}
			stderr([]byte("github-broker: could not read whether " + t.describe() + " is still open (" + err.Error() +
				"), so yolo cannot tell whether this workspace may still write to it without asking. This write needs the human's approval.\n"))
			return 0, "", false
		}
		if state.Merged {
			// A PR leaves the working set on merge (BB-D97), and the write asks.
			_, _ = b.store.EndWorkingResource(b.workspace, t.storeRepo(), resource, brokerstore.EndMerged,
				mergedEndKinds()...)
			stderr([]byte("github-broker: " + t.describe() + " is merged, so writes to it now need the human's approval again.\n"))
			return 0, "", false
		}
		if state.Closed {
			// An item leaves the working set on close as on merge (OQ-GW10), and the write asks.
			_, _ = b.store.EndWorkingResource(b.workspace, t.storeRepo(), resource, brokerstore.EndClosed,
				mergedEndKinds()...)
			stderr([]byte("github-broker: " + t.describe() + " is closed, so writes to it now need the human's approval again.\n"))
			return 0, "", false
		}
		cell = cellOf(t, state.PR)
	}
	if facts == nil && t.Kind == targetMerge {
		cell = cellOf(t, true)
	}
	if facts == nil && cell != "" {
		_, _, working, now, err := b.store.InspectContext(ctx)
		if err != nil {
			return 0, "", false
		}
		res = b.cellResolution(t.Repo, tableFor(isMember(working, now, b.workspace, t)), cell)
		if res.Value == cellFalse {
			return 0, "", false
		}
	}
	by := ""
	e, covered, err := b.store.DispatchWorkingMatchContext(ctx, b.workspace, t.storeRepo(), resource, kinds,
		func(e brokerstore.WorkingEntry) bool { return entryCovers(e, t, res) },
		func(brokerstore.WorkingEntry) error { return gate() },
		func(e brokerstore.WorkingEntry) error {
			set := setWorkingSet
			if e.Timed() {
				set = setTimed
			} else if cell != "" {
				ev.Cell = workingSetCellPath(cell)
			}
			by = e.ID
			return run(set, e.ID)
		})
	if !covered && err == nil {
		// Revoked or expired between the look and the transaction: nothing ran.
		return 0, "", false
	}
	if by == "" {
		by = e.ID
	}
	return finish(err, by)
}

// afterGrantLook, nil outside tests, runs between the look at a user grant and the
// transaction that re-checks it, where a test withdraws the grant.
var afterGrantLook func()

// captureInto is stdout, also copied into buf up to 64 KiB: enough for gh's report of a
// creation, and a longer one is not read (createdNumber fails on it).
func captureInto(buf *bytes.Buffer, stdout func([]byte)) func([]byte) {
	return func(p []byte) {
		stdout(p)
		if buf.Len() < 64<<10 {
			buf.Write(p)
		}
	}
}

// afterWrite updates the working set from a write that ran and exited 0: a creation joins it
// by the number gh reported, by what covered the creation (`create-pr`, a timed grant's w-id,
// or an Allow once's g-id); a merge through the broker ends the PR's entries (BB-D97). It runs
// outside the store's lock.
func (b *Broker) afterWrite(t writeTarget, argv []string, code int, out []byte, by string, stderr func([]byte)) {
	if code != 0 || b.store == nil {
		return
	}
	say := func(msg string) { stderr([]byte("github-broker: " + msg + "\n")) }
	switch t.Kind {
	case targetCreatePR, targetCreateIssue:
		if p, err := parseArgv(argv); err == nil && p.has("dry-run") {
			return
		}
		what, kind := "PR", brokerstore.WorkingPR
		if t.Kind == targetCreateIssue {
			what, kind = "issue", brokerstore.WorkingIssue
		}
		n := createdNumber(t, argv, out)
		if n == 0 {
			say("could not read the new " + what + "'s number from gh's output, so yolo did not record it " +
				"in the list of items it may write to without asking. The next write to it needs the human's approval, which they give with `yolo approve <id>` (once) or `yolo approve <id> --for 15m` on the host.")
			return
		}
		e, _, err := b.store.AddWorking(brokerstore.WorkingEntry{Workspace: b.workspace, Repo: t.storeRepo(), Kind: kind,
			Resource: "#" + strconv.Itoa(n), By: by})
		if err != nil {
			say(fmt.Sprintf("%s %s#%d was created, but yolo could not record it as this workspace's (%v). "+
				"The next write to it will need the human's approval.", what, t.Repo, n, err))
			return
		}
		next := "comments, edits, reviews that do not approve, and closing it run unasked. An approval or a merge still needs the human's approval."
		if kind == brokerstore.WorkingIssue {
			next = "comments, edits and closing it run unasked."
		}
		say(fmt.Sprintf("%s %s#%d (%s) is now one this workspace may write to without asking: %s", what, t.Repo, n, e.ID, next))
	case targetPR, targetIssue:
		// A close through the broker ends the item's entries (OQ-GW10); a reopen asks once.
		if p, err := parseArgv(argv); err == nil && (p.cmd.path == "pr close" || p.cmd.path == "issue close") && !p.has("help") {
			if _, err := b.store.EndWorkingResource(b.workspace, t.storeRepo(), t.resource(), brokerstore.EndClosed,
				mergedEndKinds()...); err != nil {
				say("the close ran, but yolo could not end this workspace's permission to write to " + t.describe() + " without asking (" + err.Error() +
					"). The next write to it will check again and need the human's approval.")
			}
		}
	case targetMerge:
		if p, err := parseArgv(argv); err == nil && (p.has("auto") || p.has("disable-auto")) {
			// Auto-merge only arms or disarms a later merge; the next write reads whether it happened.
			return
		}
		if _, err := b.store.EndWorkingResource(b.workspace, t.storeRepo(), t.resource(), brokerstore.EndMerged,
			mergedEndKinds()...); err != nil {
			say("the merge ran, but yolo could not end this workspace's permission to write to " + t.describe() + " without asking (" + err.Error() +
				"). The next write to it will check again and need the human's approval.")
		}
	}
}
