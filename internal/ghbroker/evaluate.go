package ghbroker

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
)

type evaluation struct {
	Schema        string       `json:"schema"`
	Source        string       `json:"source"`
	Call          accessCall   `json:"call"`
	CommandDigest string       `json:"command_digest"`
	InputsDigest  string       `json:"inputs_digest,omitempty"`
	Facts         []accessFact `json:"facts"`
	CoveredBy     string       `json:"covered_by"`
	Next          []accessNext `json:"next"`
	RequestID     string       `json:"request_id,omitempty"`
	ReliesOnUntil *time.Time   `json:"relies_on_until"`
	Verdict       string       `json:"verdict"`
	Rule          string       `json:"rule"`
	Canonical     []string     `json:"canonical"`
	facts         writeDecisionFacts
	message       string
	endMerged     bool
	endClosed     bool
}

type writeDecisionFacts struct {
	coveredBy          string
	failed             string
	merged             bool
	mergedItem         bool
	closedItem         bool
	limit              string
	lapsed             string
	pinned             []string
	userKind           string
	userGrant          bool
	actor              string
	dispatchRef        string
	runsTried          bool
	releasesTried      bool
	workingFound       bool
	workingEntry       brokerstore.WorkingEntry
	reliesOnUntil      time.Time
	issueRead          bool
	issueState         issueState
	cell               string  // the write's cell, once the item was read (§1); "" before or for none
	res                cellRes // the table's value for the cell (§4 steps 2 and 3), once the cell is known
	cellRuns           bool    // the `all` table's cell runs the write, with no working-set entry
	message            string
	unavailable        bool
	withheldFact       bool
	limitExceeded      bool
	refused            bool
	candidates         []string
	boundOutcome       boundFactOutcome
	boundReadAsk       bool
	timedWithheldEntry brokerstore.WorkingEntry
	role               string
}

func withheldCellOf(t writeTarget) string {
	switch t.Kind {
	case targetPR:
		if cell := cellOf(t, true); cell != "" {
			return cell
		}
	case targetIssue:
		if cell := cellOf(t, false); cell != "" {
			return cell
		}
	case targetIssueOrPR:
		if cell := cellOf(t, false); cell != "" {
			return cell
		}
	case targetMerge:
		return "merge_prs"
	case targetCreatePR:
		return "create_pr"
	case targetCreateIssue:
		return "create_issue"
	}
	return "write"
}

// evaluateWrite gathers all pre-effect host facts before the pure decision. It performs no
// request filing, grant spend, working-set update or proposed write.
func (b *Broker) evaluateWrite(ctx context.Context, fs *factSession, req Request, jail string, d Decision, policy brokerstore.Policy) evaluation {
	facts := writeDecisionFacts{}
	t := targetOf(d.Argv, d.Repos)
	if b.delivery == nil || !b.delivery.Ready() || b.authority == nil || b.store == nil ||
		b.store.Audit == nil || (b.runner == nil && b.execute == nil) {
		facts.failed = "the broker cannot file a request, record it or run gh right now"
		facts.unavailable = true
	}
	var requests []brokerstore.Request
	var grants []brokerstore.Grant
	var working []brokerstore.WorkingEntry
	var now time.Time
	var exactGrant brokerstore.Grant
	var exactEligible bool
	var exactEligibilityErr error
	var coveringGrant brokerstore.Grant
	var hasCoveringGrant bool
	var coveringGrantErr error
	var q brokerstore.Request
	if b.store != nil {
		sum := sha256.Sum256(req.Stdin)
		launchID := ""
		if b.authority != nil {
			launchID = b.authority.scope.LaunchID
		}
		q = brokerstore.Request{Jail: jail, Start: b.startID, Workspace: b.workspace, LaunchID: launchID, Launch: b.jailLaunchID(),
			Argv: d.Argv, Repo: strings.Join(d.Repos, ","), Set: d.Set, Policy: policy, StdinDigest: hex.EncodeToString(sum[:])}
		q.Digest = brokerstore.CommandDigest(q)
		view, err := b.store.InspectExactGrantContext(ctx, q, b.exactGrantGate(ctx, q))
		if err != nil {
			facts.failed = "could not read broker standing: " + err.Error()
			facts.unavailable = true
		} else {
			requests, grants, working, now = view.Requests, view.Grants, view.Working, view.Now
			exactGrant, exactEligible, exactEligibilityErr = view.Grant, view.Eligible, view.EligibilityErr
			coveringGrant, hasCoveringGrant, coveringGrantErr = view.CoveringGrant, view.HasCoveringGrant, view.CoveringErr
			kind, grant := b.userGrantCovers(t, d.Argv, "")
			facts.userKind, facts.userGrant = kind, grant
			if grant && (kind == GrantApproveRun || kind == GrantApproveForkRuns) {
				var message bytes.Buffer
				resolvedKind, actor, covered, factErr := b.approveRunCovered(ctx, fs, t, d.Argv, func(p []byte) { message.Write(p) })
				facts.message = message.String()
				if isFactLimitErr(factErr) {
					facts.limitExceeded = true
					facts.failed = factErr.Error()
					grant = false
				} else if isFactWithheldErr(factErr) {
					facts.withheldFact = true
					facts.role = brokerstore.RoleWithheldWrite
					grant = false
				} else {
					grant = covered && actor != ""
					facts.actor, facts.userGrant = actor, grant
					if grant {
						kind = resolvedKind
						facts.userKind = kind
						_, grant = b.userGrantCovers(t, d.Argv, actor)
						facts.userGrant = grant
					}
				}
			}
			if grant && kind == GrantRuns {
				facts.runsTried = true
				var message bytes.Buffer
				argv, named, dispatchRef, covered, factErr := b.runsCovered(ctx, fs, t, d.Argv, func(p []byte) { message.Write(p) })
				facts.message = message.String()
				if isFactLimitErr(factErr) {
					facts.limitExceeded = true
					facts.failed = factErr.Error()
					grant = false
				} else if isFactWithheldErr(factErr) {
					facts.withheldFact = true
					facts.role = brokerstore.RoleWithheldWrite
					grant = false
				} else {
					if covered {
						// actor carries what the transaction re-checks the grant against: for a
						// runs grant, the workflow a re-run's run was read to be.
						facts.pinned, facts.actor, facts.dispatchRef = argv, named, dispatchRef
					}
					grant = covered
					facts.userGrant = grant
				}
			}
			if grant && kind == GrantReleases {
				facts.releasesTried = true
				var message bytes.Buffer
				argv, mode, covered, factErr := b.releasesCovered(ctx, fs, t, d.Argv, func(p []byte) { message.Write(p) })
				facts.message = message.String()
				if isFactLimitErr(factErr) {
					facts.limitExceeded = true
					facts.failed = factErr.Error()
					grant = false
				} else if isFactWithheldErr(factErr) {
					facts.withheldFact = true
					facts.role = brokerstore.RoleWithheldWrite
					grant = false
				} else {
					if covered {
						facts.pinned, facts.actor = argv, mode
					}
					grant = covered
					facts.userGrant = grant
				}
			}
			if grant && kind == GrantProjects {
				var message bytes.Buffer
				board, covered, factErr := b.projectsCovered(ctx, fs, t, d.Argv, func(p []byte) { message.Write(p) })
				facts.message = message.String()
				if isFactLimitErr(factErr) {
					facts.limitExceeded = true
					facts.failed = factErr.Error()
					grant = false
				} else if isFactWithheldErr(factErr) {
					facts.withheldFact = true
					facts.role = brokerstore.RoleWithheldWrite
					grant = false
				} else {
					grant = covered && board != ""
					facts.actor, facts.userGrant = board, grant
					if grant {
						_, grant = b.userGrantCovers(t, d.Argv, board)
						facts.userGrant = grant
					}
				}
			}
			if grant {
				facts.coveredBy = kind
			}
			if b.livePolicy != nil && facts.coveredBy == "" && !facts.limitExceeded {
				if pol, polErr := b.livePolicy(t.Repo); polErr == nil {
					if res, ok := b.evaluateInjectedCandidates(ctx, pol, t.Repo, working, now); ok {
						switch res.Outcome {
						case boundRefuse:
							facts.refused = true
							facts.failed = res.RefuseRule
							facts.candidates = res.Refused
						case boundRunNoFact:
							facts.coveredBy = "standing policy"
							facts.candidates = res.Keep
						case boundAskNoFact:
							facts.withheldFact = true
							facts.role = brokerstore.RoleWithheldWrite
							facts.candidates = res.Keep
							facts.boundOutcome = boundAskNoFact
						case boundAskWithFact:
							facts.withheldFact = true
							facts.role = brokerstore.RoleWithheldWrite
							facts.candidates = res.Keep
							facts.boundOutcome = boundAskWithFact
							facts.boundReadAsk = true
						}
					}
				}
			}
			if facts.coveredBy == "" && !facts.limitExceeded && !facts.refused {
				if timedEntry, ok := b.timedWithheldWriteCovers(working, now, t.Repo, withheldCellOf(t)); ok {
					facts.timedWithheldEntry = timedEntry
					facts.coveredBy = timedEntry.ID
					facts.reliesOnUntil = timedEntry.Expires
				}
			}
			kinds, resource := t.coveringKinds(), t.resource()
			open := facts.coveredBy == "" && !facts.limitExceeded && !facts.refused && facts.boundOutcome == "" && len(kinds) > 0 && resource != ""
			if open {
				matching := workingMatches(working, now, b.workspace, t, kinds, resource)
				stop := false
				if cellTarget(t) {
					stop = b.resolveWriteCell(ctx, fs, t, working, now, matching, &facts)
				}
				if !stop {
					for _, e := range matching {
						if !entryCovers(e, t, facts.res) {
							// A working-set member whose cell does not run: a timed entry on the
							// same item may still cover the write, so the search goes on.
							continue
						}
						facts.workingFound, facts.workingEntry = true, e
						facts.message = ""
						if e.Timed() {
							facts.coveredBy = e.ID
							facts.reliesOnUntil = e.Expires
						} else {
							facts.coveredBy = "working-set " + e.ID
						}
						break
					}
					if facts.coveredBy == "" && facts.cell != "" {
						if (facts.res.Table == tableAll || facts.res.Table == tableReviewRequested) && facts.res.runs() {
							// §4 step 3: `all.X = true` or `review_requested.X = true` runs a write on an item outside the working set.
							facts.cellRuns = true
							facts.coveredBy = "cell " + facts.res.path()
						} else if facts.message == "" && !facts.res.runs() {
							facts.message = cellStopMessage(t, facts.res)
						}
					}
				}
			}
			if facts.coveredBy == "" && facts.failed == "" {
				if exactEligible {
					facts.coveredBy = "Allow once " + exactGrant.ID
					facts.reliesOnUntil = exactGrant.Expires
				} else if hasCoveringGrant {
					facts.coveredBy = "grant " + coveringGrant.ID
					facts.reliesOnUntil = coveringGrant.Expires
				} else if exactEligibilityErr != nil || coveringGrantErr != nil {
					facts.failed, facts.unavailable = "could not validate a live approval grant", true
				}
			}
			if facts.coveredBy == "" && facts.failed == "" {
				for _, r := range requests {
					if r.State != "allowed" || r.Lapsed || r.Spent || r.Set != d.Set || r.Digest != q.Digest ||
						!brokerstore.SameWorkspace(r.Workspace, b.workspace) {
						continue
					}
					grantCount, expiredUnspent := 0, true
					for _, g := range grants {
						if g.Request != r.ID {
							continue
						}
						grantCount++
						if g.Digest == "" || g.Uses != g.Issued || !g.Ended.IsZero() && g.EndedBy() != brokerstore.EndExpired ||
							g.Ended.IsZero() && now.Before(g.Expires) {
							expiredUnspent = false
						}
					}
					if grantCount > 0 && expiredUnspent {
						facts.lapsed = "request " + r.ID + " was allowed, but its exact grant expired before the command ran"
						break
					}
				}
			}
			if facts.coveredBy == "" && facts.failed == "" && facts.lapsed == "" {
				var pending []string
				var cooldown string
				joined := false
				for _, r := range requests {
					pendingNow := r.State == "pending" && now.Before(r.Expires())
					effectiveState, decided := r.State, r.Decided
					if r.State == "pending" && !pendingNow {
						effectiveState, decided = "expired", r.Expires()
					}
					if r.Jail == jail && r.Start == b.startID && r.Set == d.Set && r.Digest == q.Digest && pendingNow {
						joined = true
					}
					if r.Jail == jail && pendingNow {
						pending = append(pending, r.ID)
					}
					if r.Jail == jail && r.Digest == q.Digest && (effectiveState == "denied" || effectiveState == "expired") && now.Before(decided.Add(10*time.Minute)) {
						cooldown = "denial cooldown after " + r.ID
					}
				}
				if !joined {
					facts.limit = cooldown
					if len(pending) >= 3 {
						facts.limit = "pending request limit reached"
					}
				}
			}
		}
	}
	v := decideWrite(d, facts)
	v.facts, v.message = facts, facts.message
	return v
}

// workingMatches are the live entries of kinds on t's resource in this workspace.
func workingMatches(working []brokerstore.WorkingEntry, now time.Time, workspace string, t writeTarget, kinds []string, resource string) []brokerstore.WorkingEntry {
	var out []brokerstore.WorkingEntry
	for _, e := range working {
		if e.LiveAt(now) && e.Workspace == workspace && e.Repo == t.storeRepo() && e.Resource == resource && contains(kinds, e.Kind) {
			out = append(out, e)
		}
	}
	return out
}

// resolveWriteCell reads what the one state read of the item and the cell tables say about a
// write t that a cell governs (§4 steps 1 to 3), into facts: the cell, the table it reads and
// that table's value. It reports true when the search must stop: a read over its limit or
// withheld, an item that is merged, an entry whose state could not be read, or a cell set to
// false, which refuses the write and files nothing (§4 step 3). The read is made when an entry
// is on the item (whether it merged ends it) or when the argv does not say PR or issue.
func (b *Broker) resolveWriteCell(ctx context.Context, fs *factSession, t writeTarget, working []brokerstore.WorkingEntry, now time.Time,
	matching []brokerstore.WorkingEntry, facts *writeDecisionFacts) bool {
	cell := ""
	switch t.Kind {
	case targetMerge:
		cell = cellOf(t, true)
	case targetPR:
		cell = cellOf(t, true)
	case targetIssue:
		cell = cellOf(t, false)
	}
	if t.Kind != targetMerge && (len(matching) > 0 || t.Kind == targetIssueOrPR) {
		state, readErr := b.readIssue(ctx, fs, t)
		switch {
		case isFactLimitErr(readErr):
			facts.limitExceeded = true
			facts.failed = readErr.Error()
			return true
		case isFactWithheldErr(readErr):
			if len(matching) == 0 {
				return false
			}
			// Withheld fact: treat working-set item as nonmember and send no provider read.
			facts.withheldFact = true
			facts.role = brokerstore.RoleWithheldWrite
			facts.workingFound = false
			return true
		}
		facts.issueRead, facts.issueState = true, state
		if readErr != nil {
			if len(matching) == 0 {
				// Unreadable: the write asks as a repository write (§4 step 1).
				return false
			}
			facts.workingFound, facts.workingEntry = true, matching[0]
			facts.failed = "could not read issue state: " + readErr.Error()
			facts.message = "github-broker: could not read whether " + t.describe() + " is still open (" + readErr.Error() + "), so yolo cannot tell whether this workspace may still write to it without asking. This write needs the human's approval.\n"
			return true
		}
		if len(matching) > 0 && state.Merged {
			facts.workingFound, facts.workingEntry = true, matching[0]
			facts.merged, facts.mergedItem = true, true
			facts.message = "github-broker: " + t.describe() + " is merged, so writes to it now need the human's approval again.\n"
			return true
		}
		if len(matching) > 0 && state.Closed {
			// An item leaves the working set on close as on merge (OQ-GW10), and the write asks.
			facts.workingFound, facts.workingEntry = true, matching[0]
			facts.merged, facts.closedItem = true, true
			facts.message = "github-broker: " + t.describe() + " is closed, so writes to it now need the human's approval again.\n"
			return true
		}
		cell = cellOf(t, state.PR)
	}
	facts.cell = cell
	member := isMember(working, now, b.workspace, t)
	if !member && isReviewRequestedCell(cell) {
		rrRes := b.cellResolution(t.Repo, tableReviewRequested, cell)
		if rrRes.Value != "" {
			prState, prErr := b.readPRRequestedReviewers(ctx, fs, t)
			switch {
			case isFactLimitErr(prErr):
				facts.limitExceeded = true
				facts.failed = prErr.Error()
				return true
			case isFactWithheldErr(prErr):
				facts.withheldFact = true
				facts.role = brokerstore.RoleWithheldWrite
				return true
			case prErr == nil && !prState.Merged && !prState.Closed:
				login, loginErr := b.activeLogin(ctx, fs)
				if loginErr == nil && login != "" && prState.hasRequestedReviewer(login) {
					facts.res = rrRes
					if facts.res.Value == cellFalse {
						facts.refused = true
						facts.failed = strings.TrimRight(cellRefusedMessage(t, facts.res), "\n")
						return true
					}
					return false
				}
			}
		}
	}
	facts.res = b.cellResolution(t.Repo, tableFor(member), cell)
	if facts.res.Value == cellFalse {
		facts.refused = true
		facts.failed = strings.TrimRight(cellRefusedMessage(t, facts.res), "\n")
		return true
	}
	return false
}

func contains(values []string, value string) bool {
	for _, candidate := range values {
		if candidate == value {
			return true
		}
	}
	return false
}

// decideWrite is the pure write verdict over classification, standing and pre-read facts.
func decideWrite(d Decision, facts writeDecisionFacts) evaluation {
	out := evaluation{Verdict: "asks", Rule: "no lasting grant covers this write", Canonical: d.Argv}
	if facts.pinned != nil {
		out.Canonical = facts.pinned
	}
	switch d.Outcome {
	case OutcomeRefused, OutcomeOutOfScope:
		out.Verdict, out.Rule = "refused", d.Reason
		return out
	}
	if facts.unavailable || facts.limitExceeded || facts.refused {
		out.Verdict, out.Rule = "refused", facts.failed
		return out
	}
	if facts.coveredBy != "" {
		out.Verdict, out.Rule = "runs", facts.coveredBy
		return out
	}
	if facts.lapsed != "" {
		out.Verdict, out.Rule = "refused", facts.lapsed
		return out
	}
	if facts.failed != "" {
		out.Rule = facts.failed + "; this write needs the human's approval"
		return out
	}
	if facts.merged {
		out.Rule = "the item is merged"
		if facts.closedItem {
			out.Rule = "the item is closed"
			out.endClosed = true
		}
		out.endMerged = facts.mergedItem && !facts.closedItem
		return out
	}
	if facts.limit != "" {
		out.Verdict, out.Rule = "refused", facts.limit
	}
	return out
}

func writeEvaluationJSON(v evaluation) []byte {
	data, _ := json.Marshal(v)
	return append(data, '\n')
}

type ghInputsEnvelope struct {
	Holder            string
	Outcome           Outcome
	Set               string
	Path              string
	Argv              []string
	Repos             []string
	Reason            string
	StdinDigest       string
	ScopeLive         bool
	ScopeGrants       []string
	Policy            brokerstore.Policy
	RunnerAvailable   bool
	AuthStatusInvalid bool
	CoveredBy         string
	Failed            string
	Unavailable       bool
	Merged            bool
	MergedItem        bool
	Limit             string
	Lapsed            string
	Pinned            []string
	UserKind          string
	UserGrant         bool
	Actor             string
	RunsTried         bool
	WorkingFound      bool
	WorkingID         string
	WorkingKind       string
	WorkingResource   string
	WorkingExpires    int64
	ReliesOnUntil     int64
	IssueRead         bool
	IssueMerged       bool
	IssueClosed       bool `json:",omitempty"`
	IssuePR           bool
	Cell              string
	CellTable         string
	CellValue         string
}

func ghInputsDigest(holder string, d Decision, policy brokerstore.Policy, scope Scope, stdin []byte, runnerAvailable, authStatusInvalid bool, facts writeDecisionFacts) string {
	sum := sha256.Sum256(stdin)
	grants := make([]string, 0, len(scope.grants))
	for _, g := range scope.grants {
		grants = append(grants, g.Kind+":"+g.Repo+":"+g.Branch+":"+g.Tag+":"+g.Workflow+":"+g.Actor)
	}
	var workingExpires, reliesOnUntil int64
	if !facts.workingEntry.Expires.IsZero() {
		workingExpires = facts.workingEntry.Expires.UTC().UnixNano()
	}
	if !facts.reliesOnUntil.IsZero() {
		reliesOnUntil = facts.reliesOnUntil.UTC().UnixNano()
	}
	env := ghInputsEnvelope{
		Holder:            holder,
		Outcome:           d.Outcome,
		Set:               d.Set,
		Path:              d.Path,
		Argv:              d.Argv,
		Repos:             d.Repos,
		Reason:            d.Reason,
		StdinDigest:       hex.EncodeToString(sum[:]),
		ScopeLive:         scope.live,
		ScopeGrants:       grants,
		Policy:            policy,
		RunnerAvailable:   runnerAvailable,
		AuthStatusInvalid: authStatusInvalid,
		CoveredBy:         facts.coveredBy,
		Failed:            facts.failed,
		Unavailable:       facts.unavailable,
		Merged:            facts.merged,
		MergedItem:        facts.mergedItem,
		Limit:             facts.limit,
		Lapsed:            facts.lapsed,
		Pinned:            facts.pinned,
		UserKind:          facts.userKind,
		UserGrant:         facts.userGrant,
		Actor:             facts.actor,
		RunsTried:         facts.runsTried,
		WorkingFound:      facts.workingFound,
		WorkingID:         facts.workingEntry.ID,
		WorkingKind:       facts.workingEntry.Kind,
		WorkingResource:   facts.workingEntry.Resource,
		WorkingExpires:    workingExpires,
		ReliesOnUntil:     reliesOnUntil,
		IssueRead:         facts.issueRead,
		IssueMerged:       facts.issueState.Merged,
		IssueClosed:       facts.issueState.Closed,
		IssuePR:           facts.issueState.PR,
		Cell:              facts.cell,
		CellTable:         facts.res.Table,
		CellValue:         facts.res.Value,
	}
	raw, _ := json.Marshal(env)
	h := sha256.Sum256(raw)
	return hex.EncodeToString(h[:])
}
