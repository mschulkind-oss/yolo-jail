package ghbroker

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/brokeraudit"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// handover.go is the hand-over request (docs/design/github-write-scopes.md §3, GW-D47, GW-D82,
// OQ-GW9, OQ-GW10): the agent asking, by number, for a PR or an issue to join the working
// set. The jail sends the versioned `working-set-request` wire op; the broker reads the item
// once, computes the cells the item would get, and files a SetWorkingSet request a plain
// `yolo approve r-<id>` answers by adding the item with `By: "human"`.

// OpWorkingSetRequest is the versioned wire op of the hand-over request.
const OpWorkingSetRequest = "working-set-request"

// SetWorkingSet is the set of a hand-over request. Its Argv is a descriptor, never a gh
// command: handoverArgv.
const SetWorkingSet = "working-set"

// handoverArgv is the canonical descriptor of a hand-over of item kind ("pr" or "issue") n of repo.
func handoverArgv(kind, repo string, n int) []string {
	return []string{"working-set", "add", kind, repo + "#" + strconv.Itoa(n)}
}

type handoverItem struct {
	Kind   string
	Repo   string
	Number int
}

const maxWorkingSetBatch = 25

func handoverBatchArgv(items []handoverItem) []string {
	if len(items) == 1 {
		return handoverArgv(items[0].Kind, items[0].Repo, items[0].Number)
	}
	argv := make([]string, 0, 3+len(items))
	argv = append(argv, "working-set", "add", "batch")
	for _, it := range items {
		argv = append(argv, it.Kind+":"+it.Repo+"#"+strconv.Itoa(it.Number))
	}
	return argv
}

// parseHandoverArgv reads a single-item descriptor back; ok is false for anything handoverArgv does not make.
func parseHandoverArgv(argv []string) (kind, repo string, n int, ok bool) {
	if len(argv) != 4 || argv[0] != "working-set" || argv[1] != "add" || (argv[2] != "pr" && argv[2] != "issue") {
		return "", "", 0, false
	}
	r, num, found := strings.Cut(argv[3], "#")
	n, err := strconv.Atoi(num)
	if !found || err != nil || n <= 0 || strconv.Itoa(n) != num || !ValidRepo(r) {
		return "", "", 0, false
	}
	return argv[2], r, n, true
}

// parseHandoverItems reads a single-item or batch hand-over descriptor back.
func parseHandoverItems(argv []string) ([]handoverItem, bool) {
	if kind, repo, n, ok := parseHandoverArgv(argv); ok {
		return []handoverItem{{Kind: kind, Repo: repo, Number: n}}, true
	}
	if len(argv) < 5 || len(argv) > 3+maxWorkingSetBatch || argv[0] != "working-set" || argv[1] != "add" || argv[2] != "batch" {
		return nil, false
	}
	var items []handoverItem
	seen := map[int]bool{}
	firstRepo := ""
	for _, raw := range argv[3:] {
		kind, rest, ok := strings.Cut(raw, ":")
		if !ok || (kind != "pr" && kind != "issue") {
			return nil, false
		}
		repo, num, found := strings.Cut(rest, "#")
		n, err := strconv.Atoi(num)
		if !found || err != nil || n <= 0 || strconv.Itoa(n) != num || !ValidRepo(repo) {
			return nil, false
		}
		if firstRepo == "" {
			firstRepo = repo
		} else if !strings.EqualFold(firstRepo, repo) {
			return nil, false
		}
		if seen[n] {
			return nil, false
		}
		seen[n] = true
		items = append(items, handoverItem{Kind: kind, Repo: firstRepo, Number: n})
	}
	return items, true
}

func effectiveWorkingSetCellsForItems(items []handoverItem) []string {
	var out []string
	for _, it := range items {
		for _, c := range effectiveWorkingSetCells(it.Kind) {
			if !slices.Contains(out, c) {
				out = append(out, c)
			}
		}
	}
	sort.Strings(out)
	return out
}

// effectiveWorkingSetCells is the `working_set` cells that run unasked on a member item of kind
// ("pr" or "issue"), each as `working_set.<cell>`, sorted. This build reads only the shipped
// defaults (cells.go); the project's own lines are a later slice, and this function is the one
// place they will join.
func effectiveWorkingSetCells(kind string) []string {
	suffix := "_issues"
	if kind == "pr" {
		suffix = "_prs"
	}
	var out []string
	for cell, runs := range shippedWorkingSetCells {
		if runs && strings.HasSuffix(cell, suffix) {
			out = append(out, workingSetCellPath(cell))
		}
	}
	sort.Strings(out)
	return out
}

// HandoverLines is a hand-over request's approval line for a human (§3): what is added, and
// what the agent may then do unasked. Nil for any other request.
func HandoverLines(q brokerstore.Request) []string {
	if q.Set != SetWorkingSet {
		return nil
	}
	items, ok := parseHandoverItems(q.Argv)
	if !ok {
		return nil
	}
	var line string
	if len(items) == 1 {
		it := items[0]
		line = fmt.Sprintf("add %s %s#%d", it.Kind, safe(it.Repo), it.Number)
		if q.About.Title != "" {
			line += " " + safe(q.About.Title)
		}
		line += " to the working set of " + safe(it.Repo)
	} else {
		refs := make([]string, len(items))
		for i, it := range items {
			refs[i] = fmt.Sprintf("%s %s#%d", it.Kind, safe(it.Repo), it.Number)
		}
		line = fmt.Sprintf("add %d items (%s) to the working set of %s", len(items), strings.Join(refs, ", "), safe(items[0].Repo))
	}
	var verbs []string
	for _, c := range q.About.Cells {
		cell := strings.TrimPrefix(c, "working_set.")
		verb, _, _ := strings.Cut(cell, "_")
		if !slices.Contains(verbs, verb) {
			verbs = append(verbs, verb)
		}
	}
	there := "there the agent may, unasked: " + strings.Join(verbs, ", ")
	if len(verbs) == 0 {
		there = "there the agent may do nothing unasked"
	}
	return []string{line, there}
}

// wireNumber is the wire frame's `number` as a positive-int candidate: only a JSON integer.
func wireNumber(s interface{ Get(string) (any, bool) }) (int, bool) {
	v, has := s.Get("number")
	if !has {
		return 0, false
	}
	if fmt.Sprintf("%T", v) != "jsonx.jsonInt" {
		return 0, false
	}
	n, err := strconv.Atoi(fmt.Sprint(v))
	return n, err == nil
}

func wireNumbers(s interface{ Get(string) (any, bool) }) ([]int, string) {
	v, has := s.Get("numbers")
	if !has {
		return nil, "working-set-request requires positive numbers"
	}
	list, ok := v.([]any)
	if !ok || len(list) == 0 {
		return nil, "working-set-request requires a non-empty numbers list"
	}
	if len(list) > maxWorkingSetBatch {
		return nil, fmt.Sprintf("working-set-request batch is limited to %d items; split it into smaller batches", maxWorkingSetBatch)
	}
	out := make([]int, 0, len(list))
	seen := map[int]bool{}
	for _, elem := range list {
		if fmt.Sprintf("%T", elem) != "jsonx.jsonInt" {
			return nil, "working-set-request requires positive integer numbers"
		}
		n, err := strconv.Atoi(fmt.Sprint(elem))
		if err != nil || n <= 0 {
			return nil, "working-set-request requires positive integer numbers"
		}
		if !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	return out, ""
}

// handoverRepo resolves the request's repository against the live scope: a named one must be
// in scope; a bare number is accepted only when the launch scope is one repository (GW-D65).
func handoverRepo(f brokerscope.File, named string) (string, error) {
	repos := append(append([]string(nil), f.Repos...), f.Widened...)
	scope := NewScope(repos)
	if named != "" {
		if !ValidRepo(named) {
			return "", fmt.Errorf("%q is not an <owner>/<repo>. Next: run `yolo request github working-set <owner>/<repo>#<n>`", named)
		}
		if !scope.Contains(named) {
			return "", fmt.Errorf("%s is outside this jail's repository scope (%s). Next: name an item of a repository in scope", named, scope.describe())
		}
		return named, nil
	}
	var distinct []string
	for _, r := range repos {
		if !slices.ContainsFunc(distinct, func(d string) bool { return strings.EqualFold(d, r) }) {
			distinct = append(distinct, r)
		}
	}
	if len(distinct) != 1 {
		return "", errors.New("this workspace names more than one repository, so a bare number is ambiguous. " +
			"Next: run `yolo request github working-set <owner>/<repo>#<n>`")
	}
	return distinct[0], nil
}

// revalidateHandover is Authority.Revalidate for a SetWorkingSet request (GW-D82): holder
// already checked; the descriptor is canonical, its repository is still in scope, and the
// effective cells are the ones the request showed.
func (a *Authority) revalidateHandover(q brokerstore.Request) (brokerstore.Policy, error) {
	p := brokerstore.Policy{Window: brokerstore.TimedGrantDefault, MaxWindow: 12 * time.Hour, Uses: 1}
	items, ok := parseHandoverItems(q.Argv)
	if !ok || q.Repo != items[0].Repo {
		return p, errors.New("the working-set request is malformed; refile it")
	}
	repo := items[0].Repo
	f, err := a.live()
	if err != nil {
		return p, err
	}
	if !NewScope(append(append([]string(nil), f.Repos...), f.Widened...)).Contains(repo) {
		return p, fmt.Errorf("%s is no longer in this jail's repository scope; refile after widening it", repo)
	}
	if !slices.Equal(effectiveWorkingSetCellsForItems(items), q.About.Cells) {
		return p, errors.New("the working_set cells changed since the request was filed; refile it")
	}
	return p, nil
}

// serveWorkingSetRequest answers one hand-over request: it reads the item once, refuses one
// that is closed, merged or unreadable, reports one already in the working set, and otherwise
// files the request and delivers the host notice.
func (b *Broker) serveWorkingSetRequest(ctx context.Context, req Request, jail string, stdout, stderr func([]byte), ev *brokeraudit.Event) int {
	ev.Event, ev.Set, ev.Outcome = "working-set-request", SetWorkingSet, "refused"
	refuse := func(code int, msg string) int {
		ev.Reason = msg
		stderr([]byte("github-broker: " + msg + "\n"))
		return code
	}
	if b.authority == nil || b.store == nil || b.store.Audit == nil || b.delivery == nil || !b.delivery.Ready() {
		return refuse(ExitUnavailable, "request filing, host authority, audit or notice delivery is unavailable; run `yolo check` on the host")
	}
	if b.holder(jail) != paths.JailShortHash(b.authority.scope.Container) {
		return refuse(ExitUnavailable, "this endpoint does not serve the asserted jail")
	}
	f, err := b.authority.live()
	if err != nil {
		return refuse(ExitUnavailable, err.Error())
	}
	repo, err := handoverRepo(f, req.Repo)
	if err != nil {
		return refuse(ExitUsage, err.Error())
	}
	numbers := req.Numbers
	if len(numbers) == 0 {
		numbers = []int{req.Number}
	}
	snap, err := b.store.Snapshot()
	if err != nil {
		return refuse(ExitUnavailable, err.Error())
	}
	var toAdd []handoverItem
	var firstTitle string
	var firstWhat string
	var existingID string
	for _, num := range numbers {
		t := writeTarget{Kind: targetIssueOrPR, Repo: repo, Number: num}
		state, err := b.readIssue(ctx, b.newFactSession(), t)
		if err != nil {
			return refuse(ExitTempFail, fmt.Sprintf("could not read %s#%d (%s), so nothing was requested. Next: run the command again", repo, num, safe(err.Error())))
		}
		kind, what := "issue", "issue"
		if state.PR {
			kind, what = "pr", "PR"
		}
		switch {
		case state.Merged:
			return refuse(ExitUsage, fmt.Sprintf("%s %s#%d is merged, so it cannot join the working set. Next: ask the user for the next item", what, repo, num))
		case state.Closed:
			return refuse(ExitUsage, fmt.Sprintf("%s %s#%d is closed, so it cannot join the working set. Next: ask the user to reopen it, then request it again", what, repo, num))
		}
		already := ""
		for _, w := range snap.Working {
			if w.Live() && !w.Timed() && w.Workspace == b.workspace && w.Repo == t.storeRepo() && w.Resource == t.resource() &&
				(w.Kind == brokerstore.WorkingPR || w.Kind == brokerstore.WorkingIssue) {
				already = w.ID
				break
			}
		}
		if already != "" {
			existingID = already
			continue
		}
		toAdd = append(toAdd, handoverItem{Kind: kind, Repo: repo, Number: num})
		if len(toAdd) == 1 {
			firstWhat = what
			if state.Title != "" {
				firstTitle = strconv.Quote(clip(state.Title, 120))
				if state.Opener != "" {
					firstTitle += " (opened by " + clip(state.Opener, 40) + ")"
				}
			}
		}
	}
	if len(toAdd) == 0 {
		ev.Outcome = "ran"
		if len(numbers) == 1 {
			what := "issue"
			if firstWhat != "" {
				what = firstWhat
			} else if len(existingID) > 0 {
				for _, w := range snap.Working {
					if w.ID == existingID && w.Kind == brokerstore.WorkingPR {
						what = "PR"
						break
					}
				}
			}
			stdout([]byte(fmt.Sprintf("%s %s#%d is already in this workspace's working set (%s); nothing to request\n", what, repo, numbers[0], existingID)))
		} else {
			stdout([]byte(fmt.Sprintf("all %d items in %s are already in this workspace's working set; nothing to request\n", len(numbers), repo)))
		}
		return 0
	}
	target := fmt.Sprintf("%s %s#%d", firstWhat, repo, toAdd[0].Number)
	headline := fmt.Sprintf("add %s %s#%d to the working set", firstWhat, repo, toAdd[0].Number)
	title := firstTitle
	if len(toAdd) > 1 {
		nums := make([]string, len(toAdd))
		for i, it := range toAdd {
			nums[i] = "#" + strconv.Itoa(it.Number)
		}
		target = fmt.Sprintf("%d items in %s (%s)", len(toAdd), repo, strings.Join(nums, ", "))
		headline = fmt.Sprintf("add %s to the working set", target)
		title = ""
	}
	sum := sha256.Sum256(nil)
	q := brokerstore.Request{Jail: b.holder(jail), Start: b.startID, Workspace: b.workspace, LaunchID: b.authority.scope.LaunchID, Launch: b.jailLaunchID(),
		Argv: handoverBatchArgv(toAdd), Repo: repo, Set: SetWorkingSet,
		Policy:      brokerstore.Policy{Window: brokerstore.TimedGrantDefault, MaxWindow: 12 * time.Hour, Uses: 1},
		StdinDigest: hex.EncodeToString(sum[:]),
		About: brokerstore.About{Action: brokerstore.ActionWorkingSet, Target: target,
			Headline: headline, Title: title, Cells: effectiveWorkingSetCellsForItems(toAdd)}}
	q.Digest = brokerstore.CommandDigest(q)
	filed, err := b.store.FileContext(ctx, q)
	if err != nil {
		return refuse(ExitUnavailable, "could not file the request: "+safe(err.Error()))
	}
	if err := b.delivery.Request(ctx, filed); err != nil {
		fmt.Fprintf(b.log, "github-broker: filed request %s but host notice failed: %v\n", filed.ID, err)
	}
	ev.Outcome, ev.Request = "needs-approval", filed.ID
	for _, line := range HandoverLines(filed) {
		stdout([]byte(line + "\n"))
	}
	stdout([]byte(fmt.Sprintf("filed %s; the user answers `yolo approve %s` on the host (or `--deny`)\nNext: run `yolo wait %s`\n", filed.ID, filed.ID, filed.ID)))
	return 0
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
