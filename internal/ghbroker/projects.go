package ghbroker

import (
	"context"
	"fmt"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
)

// projects.go is the `projects` user grant (docs/design/github-write-scopes.md GW-D54):
// `projects = ["<owner>/<number>"]` covers adding this repository's items to a granted board,
// `project item-edit` (not draft items) and `project item-archive` on it, and `pr edit` /
// `issue edit` `--add-project`/`--remove-project` after one read resolves the title to a
// granted board.

// GrantProjects is the user grant kind for adding and updating repository items on granted
// project boards.
const GrantProjects = brokerscope.KindProjects

type projectAction struct {
	Board  string   // `<owner>/<number>` for direct `gh project item-*` commands
	Titles []string // project titles for `pr edit` / `issue edit` `--add-project` / `--remove-project`
}

func projectsOf(argv []string, t writeTarget) (projectAction, bool) {
	if t.Kind != targetRepo || t.Repo == "" {
		return projectAction{}, false
	}
	p, err := parseArgv(argv)
	if err != nil || p.cmd == nil {
		return projectAction{}, false
	}
	switch p.cmd.path {
	case "project item-add", "project item-archive":
		owners := p.values("owner")
		if len(p.positionals) != 1 || len(owners) != 1 {
			return projectAction{}, false
		}
		board := owners[0] + "/" + p.positionals[0]
		if !brokerscope.ValidGrantProject(board) {
			return projectAction{}, false
		}
		return projectAction{Board: board}, true
	case "project item-edit":
		// Draft items (--body or --title) are never covered (GW-D54).
		if p.has("body") || p.has("title") {
			return projectAction{}, false
		}
		owners := p.values("owner")
		if len(p.positionals) != 1 || len(owners) != 1 || !p.has("id") {
			return projectAction{}, false
		}
		board := owners[0] + "/" + p.positionals[0]
		if !brokerscope.ValidGrantProject(board) {
			return projectAction{}, false
		}
		return projectAction{Board: board}, true
	case "pr edit", "issue edit":
		if !p.has("add-project") && !p.has("remove-project") {
			return projectAction{}, false
		}
		// Only cover when the edit touches no non-project fields (those belong to edit_* cells).
		for _, u := range p.flags {
			switch u.flag.long {
			case "repo", "add-project", "remove-project":
			default:
				return projectAction{}, false
			}
		}
		var titles []string
		titles = append(titles, p.values("add-project")...)
		titles = append(titles, p.values("remove-project")...)
		if len(titles) == 0 {
			return projectAction{}, false
		}
		return projectAction{Titles: titles}, true
	}
	return projectAction{}, false
}

func projectsGrantHeld(grants []brokerscope.Grant, repo, board string) bool {
	for _, g := range grants {
		if g.Kind == GrantProjects && grantRepoCovers(g, repo) &&
			(board == "" || strings.EqualFold(g.Project, board)) {
			return true
		}
	}
	return false
}

func (b *Broker) grantedProjectBoards(repo string) []string {
	if b.authority == nil {
		return nil
	}
	f, err := b.authority.live()
	if err != nil {
		return nil
	}
	var out []string
	for _, g := range f.Grants {
		if g.Kind == GrantProjects && grantRepoCovers(g, repo) && g.Project != "" {
			out = append(out, g.Project)
		}
	}
	return out
}

func (b *Broker) resolveProjectTitles(ctx context.Context, fs *factSession, repo string, titles []string) (string, bool, error) {
	boards := b.grantedProjectBoards(repo)
	if len(boards) == 0 {
		return "", false, nil
	}
	granted := map[string]string{} // lowercase owner/number -> canonical owner/number
	owners := map[string]bool{}
	for _, board := range boards {
		granted[strings.ToLower(board)] = board
		owner, _, _ := strings.Cut(board, "/")
		owners[owner] = true
	}
	titleToBoard := map[string]string{}
	for owner := range owners {
		var list struct {
			Projects []struct {
				Number uint64 `json:"number"`
				Title  string `json:"title"`
			} `json:"projects"`
		}
		argv := []string{"project", "list", "--owner", owner, "--format", "json"}
		if err := b.factReadCmd(ctx, fs, repo, "project-list:"+owner, argv, &list); err != nil {
			return "", false, err
		}
		for _, p := range list.Projects {
			key := strings.ToLower(fmt.Sprintf("%s/%d", owner, p.Number))
			if canonical, ok := granted[key]; ok && p.Title != "" {
				titleToBoard[p.Title] = canonical
			}
		}
	}
	var resolved []string
	for _, t := range titles {
		board, ok := titleToBoard[t]
		if !ok {
			return "", false, nil
		}
		resolved = append(resolved, board)
	}
	return strings.Join(resolved, ","), true, nil
}

func (b *Broker) projectsCovered(ctx context.Context, fs *factSession, t writeTarget, argv []string, stderr func([]byte)) (string, bool, error) {
	a, ok := projectsOf(argv, t)
	if !ok {
		return "", false, nil
	}
	if a.Board != "" {
		if _, held := b.userGrantCovers(t, argv, a.Board); !held {
			stderr([]byte("github-broker: no lasting permission of this workspace names board " + a.Board +
				", so this project write needs the human's approval. To allow it without asking, run `yolo request github projects " + a.Board + "`" +
				otherRepoRequest("projects", a.Board) + ", then have the human run `yolo config apply` on the host.\n"))
			return "", false, nil
		}
		return a.Board, true, nil
	}
	boards, resolved, err := b.resolveProjectTitles(ctx, fs, t.Repo, a.Titles)
	switch {
	case isFactLimitErr(err):
		return "", false, err
	case isFactWithheldErr(err):
		stderr([]byte("github-broker: fact read for project boards on " + t.Repo + " is withheld (" + err.Error() +
			"). This workspace's lasting permission to write to project boards does not apply, so this write needs the human's approval.\n"))
		return "", false, err
	case err != nil:
		stderr([]byte("github-broker: could not resolve project board title on " + t.Repo + " (" + err.Error() +
			"). This workspace's lasting permission to write to project boards does not apply, so this write needs the human's approval.\n"))
		return "", false, nil
	case !resolved:
		stderr([]byte("github-broker: project board title did not resolve to a board this workspace may write to without asking, so this write needs the human's approval.\n"))
		return "", false, nil
	}
	return boards, true, nil
}
