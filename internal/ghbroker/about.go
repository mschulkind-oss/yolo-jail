package ghbroker

import (
	"fmt"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
)

// commentBodyRunes is how much of a comment's body a request's description carries; the rest
// is cut, and the description says where the whole text is.
const commentBodyRunes = 160

// HeldRun is what the broker's own host read of a held workflow run says about it: who
// triggered it and which repository its head is in. A request for a run approval is described
// with it when the read succeeded, and without it, saying so, when it did not.
type HeldRun = heldRun

// bodyExcerpt is body cut to commentBodyRunes runes, with a route to the whole text when cut.
// The whole body is always in the request's command (its --body argument), which `yolo approve`
// shows.
func bodyExcerpt(body string) string {
	body = strings.Join(strings.Fields(body), " ")
	r := []rune(body)
	if len(r) <= commentBodyRunes {
		return body
	}
	return string(r[:commentBodyRunes]) + "... (truncated; the whole text is in the command)"
}

// approveRunTitle is the description of a run approval: the run, who triggered it and whether
// its head is a fork, as the broker's host read of the run says (run nil: it could not read it).
func approveRunTitle(id, repo string, run *HeldRun) string {
	if run == nil {
		return "run " + id + " (the broker could not read its actor or head repository)"
	}
	head := "head in this repository"
	if !strings.EqualFold(run.HeadRepo, repo) {
		head = "head in " + run.HeadRepo + ", a fork"
	}
	return "run " + id + ", triggered by " + run.Actor + ", " + head
}

// RequestAbout is what the request for the canonical argv on repos does, as the broker
// records it when it files one.
func RequestAbout(argv, repos []string) brokerstore.About {
	return RequestAboutRun(argv, repos, nil)
}

// RequestAboutRun is RequestAbout for a request that may be a run approval, with what the
// broker's host read of that run said (nil when it did not or could not read it).
func RequestAboutRun(argv, repos []string, run *HeldRun) brokerstore.About {
	return aboutOf(argv, targetOf(argv, repos), run)
}

// aboutOf is what a GitHub write request does, for a person (brokerstore.About), read from
// the canonical argv and its target as the broker classified them. Action, Target and
// Headline are built only from yolo's vocabulary, a ValidRepo name and a number; the title,
// the workflow file, the API path and the dispatch ref are the agent's, and go in Title and
// Refs alone.
func aboutOf(argv []string, t writeTarget, run *HeldRun) brokerstore.About {
	repo, where := t.Repo, t.Repo
	if !ValidRepo(repo) {
		// targetOf names a repository only when the command names exactly one valid one.
		repo, where = "", "several repositories"
	}
	p, err := parseArgv(argv)
	path := ""
	if err == nil && p.cmd != nil {
		path = p.cmd.path
	}
	last := func(long string) string {
		if p == nil {
			return ""
		}
		if v := p.values(long); len(v) > 0 {
			return v[len(v)-1]
		}
		return ""
	}
	var a brokerstore.About
	if w, ok := dispatchOf(argv, t); ok || path == "workflow run" {
		a.Action, a.Target, a.Headline = brokerstore.ActionWorkflowDispatch, "workflow runs on "+where, "run a workflow on "+where
		switch {
		case ok:
			a.Title = w.Workflow
			if w.Ref != "" {
				a.Refs = []string{w.Ref}
			}
		case len(p.positionals) > 0:
			a.Title = p.positionals[0]
			if r := last("ref"); r != "" {
				a.Refs = []string{r}
			}
		}
		return a
	}
	if repo != "" {
		a.Target = t.describe()
	}
	switch t.Kind {
	case targetCreatePR:
		a.Action, a.Headline = brokerstore.ActionPRCreate, "create a PR in "+where
	case targetCreateIssue:
		a.Action, a.Headline = brokerstore.ActionIssueCreate, "create an issue in "+where
	case targetMerge:
		a.Action, a.Headline = brokerstore.ActionPRMerge, "merge "+t.describe()
	case targetPR:
		a.Action, a.Headline = brokerstore.ActionPRWrite, "write to "+t.describe()
	case targetIssue:
		a.Action, a.Headline = brokerstore.ActionIssueWrite, "write to "+t.describe()
	case targetIssueOrPR:
		a.Action, a.Headline = brokerstore.ActionIssueWrite, fmt.Sprintf("write to issue or PR %s#%d", t.Repo, t.Number)
	case targetUnresolved:
		// A PR or issue write naming no number the broker can read: its selector is the
		// agent's, so the target says only which kind, in which repository.
		switch {
		case path == "pr merge":
			a.Action, a.Target, a.Headline = brokerstore.ActionPRMerge, "a PR in "+where, "merge a PR in "+where
		case len(path) > 3 && path[:3] == "pr ":
			a.Action, a.Target, a.Headline = brokerstore.ActionPRWrite, "a PR in "+where, "write to a PR in "+where
		default:
			a.Action, a.Target, a.Headline = brokerstore.ActionIssueWrite, "an issue in "+where, "write to an issue in "+where
		}
	default:
		a.Action, a.Headline = brokerstore.ActionRepoWrite, "write to "+where
		if path == "api" {
			a.Action, a.Headline = brokerstore.ActionAPI, "call the GitHub API on "+where
		}
		if repo == "" {
			a.Target = "repository-level writes to " + where
		}
	}
	approval, isApproval := approveRunOf(argv, t)
	switch {
	case isApproval:
		a.Headline = "approve a workflow run in " + where
		a.Title = approveRunTitle(approval.RunID, t.Repo, run)
	case path == "api" && len(p.positionals) > 0:
		a.Title = p.positionals[0]
	case path == "pr merge":
		a.Title = last("subject")
	default:
		a.Title = last("title")
		if a.Title == "" && last("body") != "" {
			// A comment or review has no title: what it says is the content being approved.
			a.Title = bodyExcerpt(last("body"))
		}
	}
	return a
}
