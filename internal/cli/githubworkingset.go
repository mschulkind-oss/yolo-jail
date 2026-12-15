package cli

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/ghbroker"
	"github.com/mschulkind-oss/yolo-jail/internal/termsafe"
)

// githubworkingset.go is the working set's verbs (docs/design/github-write-scopes.md §3,
// GW-D82, OQ-GW9, OQ-GW10): the agent's `yolo request github working-set <n>`, the host's
// `yolo github working-set [remove <n>]`, and the plain `yolo approve r-<id>` that answers a
// hand-over request.

const githubUsage = `usage: yolo github working-set
       yolo github working-set remove <n> | <owner>/<repo>#<n> [--workspace <path>]

On the host: list the PRs and issues the agent may write to unasked, with how each entered
(created under a grant, or handed over by your plain ` + "`yolo approve r-<id>`" + `), or take one out.
An item also leaves when it merges or closes; nothing expires.

Shipped defaults (the working_set cells): comments and edits on those items (comment_prs,
comment_issues, edit_prs, edit_issues) run unasked; approvals and merges (approve_prs, merge_prs)
ask unless configured. The all.* cells ship absent and ask. Set one with
` + "`yolo request github <table>.<cell>`" + `; ` + "`yolo config why requests.github.<table>.<cell>`" + ` shows what applies.

Examples:
  yolo github working-set
  yolo github working-set remove 42
  yolo github working-set remove org/repo#42`

// workingSetItem parses "<n>", "#<n>" or "<owner>/<repo>#<n>" (GW-D65): repo is "" for a bare number.
var workingSetItemRE = regexp.MustCompile(`^(?:([A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+))?#?([0-9]+)$`)

func parseWorkingSetItem(s string) (repo string, n int, ok bool) {
	if strings.Contains(s, "/") && !strings.Contains(s, "#") {
		return "", 0, false
	}
	m := workingSetItemRE.FindStringSubmatch(s)
	if m == nil {
		return "", 0, false
	}
	n, err := strconv.Atoi(m[2])
	if err != nil || n <= 0 {
		return "", 0, false
	}
	if m[1] == "" && strings.Contains(s, "/") {
		return "", 0, false
	}
	return m[1], n, true
}

// Seams a test replaces: where the verb is run, and the call to the broker.
var (
	requestInJail             = config.InJail
	workingSetRequestFwd      = ghbroker.ForwardWorkingSetRequest
	workingSetBatchRequestFwd = ghbroker.ForwardWorkingSetBatchRequest
	workingSetRequestUsage    = "usage: yolo request github working-set <n> | <owner>/<repo>#<n> [...]"
)

// requestWorkingSet is `yolo request github working-set <item>...`, run in a jail.
func requestWorkingSet(args []string, dryRun bool, out, errw io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(errw, workingSetRequestUsage)
		return 2
	}
	var repo string
	hasBare := false
	hasRepo := false
	numbers := make([]int, 0, len(args))
	seen := map[int]bool{}
	for _, arg := range args {
		r, n, ok := parseWorkingSetItem(arg)
		if !ok {
			fmt.Fprintf(errw, "yolo request: %q is not an item. Next: name it by number, or as <owner>/<repo>#<n>.\n%s\n", termsafe.Visible(arg), workingSetRequestUsage)
			return 2
		}
		if r == "" {
			hasBare = true
		} else {
			if hasRepo && !strings.EqualFold(repo, r) {
				fmt.Fprintf(errw, "yolo request: a working-set batch covers one repository at a time (%s vs %s). Next: request each repository's items in its own batch.\n", termsafe.Visible(repo), termsafe.Visible(r))
				return 2
			}
			repo = r
			hasRepo = true
		}
		if !seen[n] {
			seen[n] = true
			numbers = append(numbers, n)
		}
	}
	if hasBare && hasRepo {
		fmt.Fprintf(errw, "yolo request: mix of bare item numbers and <owner>/<repo>#<n> in one batch. Next: name all items as bare numbers or all as %s#<n>.\n", termsafe.Visible(repo))
		return 2
	}
	if !requestInJail() {
		fmt.Fprintln(errw, "yolo request: a working-set request is the agent's, filed from inside a jail. "+
			"Next: on the host, add an item by letting the agent request it, or create it under a create_pr or create_issue grant.")
		return 1
	}
	if dryRun {
		if len(numbers) == 1 {
			fmt.Fprintf(out, "would ask the github-broker to add %s to this workspace's working set\n", termsafe.Visible(args[0]))
		} else {
			fmt.Fprintf(out, "would ask the github-broker to add %d items (%s) to this workspace's working set\n", len(numbers), termsafe.Visible(strings.Join(args, ", ")))
		}
		return 0
	}
	if len(numbers) == 1 {
		return workingSetRequestFwd(repo, numbers[0], ghbroker.ForwardEnv{Getenv: os.Getenv, Stdout: out, Stderr: errw})
	}
	return workingSetBatchRequestFwd(repo, numbers, ghbroker.ForwardEnv{Getenv: os.Getenv, Stdout: out, Stderr: errw})
}

// pendingRequestIn finds pending request id across the stores and the store holding it.
func pendingRequestIn(stores []*brokerstore.Store, id string) (brokerstore.Request, *brokerstore.Store, bool, error) {
	for _, s := range stores {
		snap, err := s.Snapshot()
		if err != nil {
			return brokerstore.Request{}, nil, false, err
		}
		for _, q := range snap.Requests {
			if q.ID == id && q.State == "pending" {
				return q, s, true, nil
			}
		}
	}
	return brokerstore.Request{}, nil, false, nil
}

// approveWorkingSetHandover answers a hand-over request: a plain approve adds the item, once
// the store has revalidated the holder, the scope and the unchanged cells (GW-D82).
func approveWorkingSetHandover(s *brokerstore.Store, q brokerstore.Request, d brokerstore.Decision, out, errs io.Writer) int {
	entries, err := s.DecideWorking(q.ID, brokerstore.Decision{Add: true, Via: d.Via})
	if err != nil {
		return approveFailure(err, errs)
	}
	if len(entries) == 1 {
		e := entries[0]
		e.Repo = strings.TrimPrefix(e.Repo, ghbroker.SourceHost+"/")
		writeApproveOutcome(out, "Added "+termsafe.Visible(q.ID)+": "+termsafe.Visible(ghbroker.DescribeEntry(e))+" joined the working set.",
			[]approveFact{{"For", whoFor(entries[0].Workspace)}, {"Lasts", "until it merges or closes, or `yolo github working-set remove " + strconv.Itoa(workingSetNumber(entries[0].Resource)) + "`"}},
			entryIDs(entries)...)
		return 0
	}
	repo := strings.TrimPrefix(entries[0].Repo, ghbroker.SourceHost+"/")
	nums := make([]string, len(entries))
	for i, e := range entries {
		nums[i] = e.Resource
	}
	writeApproveOutcome(out, fmt.Sprintf("Added %s: %d items (%s %s) joined the working set.",
		termsafe.Visible(q.ID), len(entries), termsafe.Visible(repo), termsafe.Visible(strings.Join(nums, ", "))),
		[]approveFact{{"For", whoFor(entries[0].Workspace)}, {"Lasts", "until each merges or closes, or `yolo github working-set remove <n>`"}},
		entryIDs(entries)...)
	return 0
}

func workingSetNumber(resource string) int {
	n, _ := strconv.Atoi(strings.TrimPrefix(resource, "#"))
	return n
}

// refuseHandoverFor is `--for` on a hand-over request: it takes the plain answer alone.
func refuseHandoverFor(id string, errs io.Writer) int {
	fmt.Fprintf(errs, "yolo approve: --for is not available for a working-set request: it adds the item until it merges or closes. "+
		"Nothing was decided. Next: run `yolo approve %s` to add it, or `yolo approve %s --deny`.\n", termsafe.Visible(id), termsafe.Visible(id))
	return approveExitPolicy
}

// printHandoverRequest prints a hand-over request's approval line under its listing row.
func printHandoverRequest(out io.Writer, r brokerstore.Request) {
	for _, line := range ghbroker.HandoverLines(r) {
		fmt.Fprintf(out, "    %s\n", line)
	}
}

// workingSetMembers is the live, lasting PR and issue entries of s, the working set proper.
func workingSetMembers(s *brokerstore.Store) ([]brokerstore.WorkingEntry, error) {
	snap, err := s.Snapshot()
	if err != nil {
		return nil, err
	}
	var out []brokerstore.WorkingEntry
	for _, e := range snap.Working {
		if e.LiveAt(time.Now()) && !e.Timed() && (e.Kind == brokerstore.WorkingPR || e.Kind == brokerstore.WorkingIssue) {
			out = append(out, e)
		}
	}
	return out, nil
}

// workingSetOrigin is how an entry entered, in words.
func workingSetOrigin(e brokerstore.WorkingEntry) string {
	switch {
	case e.By == "human":
		return "handed over (approved by you)"
	case e.By == "create-pr" || e.By == "create-issue":
		return "created by the agent under a " + e.By + " grant"
	case e.By == "":
		return "unknown"
	}
	return "created by the agent, by " + e.By
}

func runGithub(args []string) int {
	if answerHelp("github", args, os.Stdout) {
		return 0
	}
	if config.InJail() {
		fmt.Fprintln(os.Stderr, "yolo github: the working set is the host's to list and change. Next: run it on the host, or `yolo request github working-set <n>` to ask for an item.")
		return 1
	}
	return githubWorkingSetRun(args[1:], ghbroker.ApprovalStore(), configEditWorkspace(), os.Stdout, os.Stderr)
}

// githubWorkingSetRun is `yolo github <args>` against store s, with workspace the default for remove.
func githubWorkingSetRun(args []string, s *brokerstore.Store, workspace string, out, errs io.Writer) int {
	if len(args) == 0 || args[0] != "working-set" {
		fmt.Fprintln(errs, githubUsage)
		return 2
	}
	args = args[1:]
	if len(args) == 0 {
		members, err := workingSetMembers(s)
		if err != nil {
			fmt.Fprintf(errs, "yolo github: %v\n", err)
			return 1
		}
		if len(members) == 0 {
			fmt.Fprintln(out, "The working set is empty. An item joins when the agent creates it under a grant, or when you answer its `yolo request github working-set <n>` with `yolo approve r-<id>`.")
			return 0
		}
		for _, e := range members {
			repo := strings.TrimPrefix(e.Repo, ghbroker.SourceHost+"/")
			fmt.Fprintf(out, "%s  %s %s%s  [%s]  %s  since %s\n", termsafe.Visible(e.ID), termsafe.Visible(e.Kind), termsafe.Visible(repo), termsafe.Visible(e.Resource),
				termsafe.Visible(e.Workspace), workingSetOrigin(e), e.Added.Format(time.RFC3339))
		}
		return 0
	}
	if args[0] != "remove" {
		fmt.Fprintln(errs, githubUsage)
		return 2
	}
	var item string
	for i := 1; i < len(args); i++ {
		switch {
		case args[i] == "--workspace" && i+1 < len(args):
			workspace = args[i+1]
			i++
		case strings.HasPrefix(args[i], "-") || item != "":
			fmt.Fprintln(errs, githubUsage)
			return 2
		default:
			item = args[i]
		}
	}
	repo, n, ok := parseWorkingSetItem(item)
	if !ok {
		fmt.Fprintln(errs, githubUsage)
		return 2
	}
	members, err := workingSetMembers(s)
	if err != nil {
		fmt.Fprintf(errs, "yolo github: %v\n", err)
		return 1
	}
	forms := []string{}
	if workspace != "" {
		abs, _ := filepath.Abs(workspace)
		forms = append(forms, filepath.Clean(abs))
		if real, err := filepath.EvalSymlinks(abs); err == nil {
			forms = append(forms, real)
		}
	}
	var hit []brokerstore.WorkingEntry
	repos := map[string]bool{}
	for _, e := range members {
		if workingSetNumber(e.Resource) != n || (len(forms) > 0 && !slices.Contains(forms, e.Workspace)) {
			continue
		}
		r := strings.TrimPrefix(e.Repo, ghbroker.SourceHost+"/")
		if repo != "" && !strings.EqualFold(r, repo) {
			continue
		}
		hit = append(hit, e)
		repos[r] = true
	}
	if len(hit) == 0 {
		fmt.Fprintf(errs, "yolo github: no working-set item %s in %s. Next: run `yolo github working-set` to list its members.\n",
			termsafe.Visible(item), termsafe.Visible(workspace))
		return approveExitUnknownID
	}
	if len(repos) > 1 {
		fmt.Fprintf(errs, "yolo github: #%d is in more than one repository's working set. Next: name it as <owner>/<repo>#%d.\n", n, n)
		return 2
	}
	for _, e := range hit {
		if err := s.EndWorking(e.ID, brokerstore.EndRevoked); err != nil {
			fmt.Fprintf(errs, "yolo github: %v\n", err)
			return 1
		}
	}
	e := hit[0]
	fmt.Fprintf(out, "Removed %s%s from the working set. Its next write asks again.\n", termsafe.Visible(strings.TrimPrefix(e.Repo, ghbroker.SourceHost+"/")), termsafe.Visible(e.Resource))
	return 0
}
