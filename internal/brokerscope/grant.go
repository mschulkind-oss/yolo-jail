package brokerscope

import (
	"fmt"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/gitproto"
)

// grant.go is a scope file's user grants (docs/reference/git-broker.md ID-10, BB-D96): the
// specific grants a workspace config names, each of a kind the source defines and the user's own
// config allows, as the config-change gate approved them. The file carries them for the broker
// to read at each write; the scope file is still written only from a gate's approved result.

// Grant is one user grant: its kind (`create-branch`, `branch`, `tag`, `runs`,
// `approve-run`) and the repository it covers, a repository identity (`github.com/o/r`,
// gitproto.Identity) or AnyRepo. A kind that names something (GrantTakesName) carries its name in
// Branch (`branch`), Tag (`tag`), Workflow (`runs`) or Actor (`approve-run`), and no
// other kind has any of them.
type Grant struct {
	Kind string `json:"kind"`
	Repo string `json:"repo"`
	// Branch is a `branch` grant's branch, a short name or a refspec pattern (`main`, meaning
	// refs/heads/main; `patch/*`, every branch under refs/heads/patch/): working-set branches
	// declared in config (docs/reference/git-broker.md GB-D12, GB-D13, GB-D25).
	Branch string `json:"branch,omitempty"`
	// Tag is a `tag` grant's tag, a short name or a refspec pattern (`v*`, every tag under
	// refs/tags/ starting with v): tags the broker may create, update, force-update and delete
	// unasked (docs/reference/git-broker.md GB-D25).
	Tag string `json:"tag,omitempty"`
	// Workflow is a `runs` grant's workflow: a workflow file name in the
	// repository's .github/workflows (`nightly-macos.yml`), or AnyWorkflow for every one
	// (docs/design/github-write-scopes.md GW-D14).
	Workflow string `json:"workflow,omitempty"`
	// Actor is an `approve-run` or `approve-fork-runs` grant's actor: the GitHub login
	// (`github-actions[bot]`) whose triggered workflow runs, held at action_required, the broker
	// may approve unasked, or AnyActor for every actor.
	Actor string `json:"actor,omitempty"`
	// Release is a `releases` grant's mode: `"draft"` or `"publish"`
	// (docs/design/github-write-scopes.md GW-D52).
	Release string `json:"release,omitempty"`
	// Project is a `projects` grant's board: `<owner>/<number>` (docs/design/github-write-scopes.md GW-D54).
	Project string `json:"project,omitempty"`
	// Cell is a `cell` grant's cell path (`working_set.merge_prs`, `all.comment_issues`;
	// docs/design/github-write-scopes.md GW-D81).
	Cell string `json:"cell,omitempty"`
	// Value is a `cell` grant's value (`true`, `ask`, or `false`).
	Value string `json:"value,omitempty"`
	// RepoPattern says Repo is a pattern repository, `<host>/<owner>/<repo>` with the whole-segment
	// wildcard in its owner or repository segment (GW-D80). Without it Repo is compared exactly,
	// so a `*` in a grant written before this field matches nothing.
	RepoPattern bool `json:"repo_pattern,omitempty"`
}

// KindCell is the grant kind that lowers a workspace cell or user `always` cell token into the
// scope file (docs/design/github-write-scopes.md GW-D81): `cell <repo> <table>.<cell>=<value>`.
const KindCell = "cell"

// PatternRepoPrefix marks a pattern grant's repository in Grant.String and the approval record.
// ValidGrantRepo refuses a repository that starts with it, so no grant an older gate recorded
// spells one.
const PatternRepoPrefix = "pattern:"

// KindRuns is the GitHub grant kind that names a workflow, or AnyWorkflow
// (docs/design/github-write-scopes.md GW-D14, GW-D78): the broker may, unasked, run `gh workflow
// run <file>` for it on the repository's default branch only, re-run a run of that workflow whose
// head is the default branch of the repository itself, and cancel any run in the repository.
const KindRuns = "runs"

// FormerKindRuns is the name KindRuns had before GW-D78, `dispatch-workflow`. A grant, a scope
// file or a legacy config that still writes it is read as KindRuns (CanonicalGrantKind).
const FormerKindRuns = "dispatch-workflow"

// CanonicalGrantKind is kind as this yolo names it: a former kind name (FormerKindRuns) reads as
// the kind that replaced it, and every other name is returned unchanged.
func CanonicalGrantKind(kind string) string {
	if kind == FormerKindRuns {
		return KindRuns
	}
	return kind
}

// AnyWorkflow is a `runs` grant's wildcard: every workflow in the repository.
const AnyWorkflow = "*"

// KindApproveRun is the GitHub grant kind that names a run's triggering actor, or AnyActor: the
// broker may send `gh api -X POST repos/{o}/{r}/actions/runs/{id}/approve` for it unasked, for a
// run that actor triggered whose head is the repository itself, never a fork's.
const KindApproveRun = "approve-run"

// KindDispatchRefs is the GitHub grant kind that widens a `runs` grant from the default branch
// to matching branch names or patterns (`release/*`, `*`), pinned to `refs/heads/<name>`
// (docs/design/github-write-scopes.md GW-D49).
const KindDispatchRefs = "dispatch-refs"

// KindApproveForkRuns is the GitHub grant kind that names a fork run's triggering actor, or
// AnyActor (docs/design/github-write-scopes.md GW-D50).
const KindApproveForkRuns = "approve-fork-runs"

// KindReleases is the GitHub grant kind that names `"draft"` or `"publish"` for creating and
// editing releases on existing tags (docs/design/github-write-scopes.md GW-D52).
const KindReleases = "releases"

// KindLabels is the GitHub grant kind for creating and editing repository labels
// (docs/design/github-write-scopes.md GW-D53).
const KindLabels = "labels"

// KindProjects is the GitHub grant kind that names a project board `<owner>/<number>`
// (docs/design/github-write-scopes.md GW-D54).
const KindProjects = "projects"

// AnyActor is an `approve-run` grant's wildcard: a run any actor triggered.
const AnyActor = "*"

// AnyRepo is a grant's written-out wildcard: every repository the scope holds.
const AnyRepo = "*"

// KindBranch is the grant kind that names a branch, or a pattern of them: such a branch is in
// the workspace's working set, declared in config rather than recorded in the store
// (docs/reference/git-broker.md GB-D12, GB-D25).
const KindBranch = "branch"

// KindTag is the grant kind that names a tag, or a pattern of them, under refs/tags/: the broker
// may create, update, force-update and delete such a tag unasked (docs/reference/git-broker.md
// GB-D25). A tag never joins the working set; the config holds the grant.
const KindTag = "tag"

// KindRead is the grant kind every brokered source defines without declaring it: reading the
// repositories of the approved scope (docs/design/boundary-broker.md BB-D105, BB-D107). A broker
// whose live scope file holds no read grant covering a repository refuses every call on it.
const KindRead = "read"

// ReadCovers reports whether grants hold a read grant on repo, or on AnyRepo. same compares a
// grant's repository identity with repo, which each source spells its own way (git a remote's
// identity, gh `OWNER/REPO`).
func ReadCovers(grants []Grant, repo string, same func(grantRepo, repo string) bool) bool {
	for _, g := range grants {
		if g.Kind == KindRead && (g.Repo == AnyRepo || same(g.Repo, repo)) {
			return true
		}
	}
	return false
}

// HoldsRead reports whether grants hold any read grant.
func HoldsRead(grants []Grant) bool {
	for _, g := range grants {
		if g.Kind == KindRead {
			return true
		}
	}
	return false
}

// GrantTakesBranch reports whether a grant of kind names a branch.
func GrantTakesBranch(kind string) bool { return kind == KindBranch }

// GrantTakesRef reports whether a grant of kind names a ref, a branch or a tag, by short name or
// pattern.
func GrantTakesRef(kind string) bool { return kind == KindBranch || kind == KindTag }

// GrantTakesName reports whether a grant of kind names something beside its repository: a ref
// (GrantTakesRef), a workflow (`runs`), a dispatch branch (`dispatch-refs`), an actor
// (`approve-run`, `approve-fork-runs`), a release mode (`releases`), or a project board
// (`projects`). Config spells such a kind's request as a list of names, and an `always`
// capability cannot hold one.
func GrantTakesName(kind string) bool {
	return GrantTakesRef(kind) || kind == KindRuns || kind == KindApproveRun ||
		kind == KindDispatchRefs || kind == KindApproveForkRuns || kind == KindReleases || kind == KindProjects
}

// GrantNameKey is the field a name-taking kind's name is written in, in a grant entry and the
// scope file: `branch`, `tag`, `workflow`, `actor`, `release` or `project`; "" for a kind that
// names nothing.
func GrantNameKey(kind string) string {
	switch kind {
	case KindBranch, KindDispatchRefs:
		return "branch"
	case KindTag:
		return "tag"
	case KindRuns:
		return "workflow"
	case KindApproveRun, KindApproveForkRuns:
		return "actor"
	case KindReleases:
		return "release"
	case KindProjects:
		return "project"
	}
	return ""
}

// ValidGrantName reports whether name is one a grant of the name-taking kind can hold. False for
// a kind that names nothing.
func ValidGrantName(kind, name string) bool {
	switch {
	case GrantTakesRef(kind) || kind == KindDispatchRefs:
		return ValidGrantRefPattern(name)
	case kind == KindRuns:
		return ValidGrantWorkflow(name)
	case kind == KindApproveRun || kind == KindApproveForkRuns:
		return ValidGrantActor(name)
	case kind == KindReleases:
		return ValidGrantRelease(name)
	case kind == KindProjects:
		return ValidGrantProject(name)
	}
	return false
}

// ValidGrantRelease reports whether s is a release mode a `releases` grant can name: `"draft"`
// or `"publish"`.
func ValidGrantRelease(s string) bool {
	return s == "draft" || s == "publish"
}

// ValidGrantProject reports whether s is a project board a `projects` grant can name:
// `<owner>/<number>` with a GitHub owner login and a positive decimal board number.
func ValidGrantProject(s string) bool {
	owner, num, ok := strings.Cut(s, "/")
	if !ok || owner == "" || len(owner) > 39 || owner[0] == '-' || num == "" || len(num) > 20 || num[0] == '0' {
		return false
	}
	for _, c := range []byte(owner) {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-') {
			return false
		}
	}
	for _, c := range []byte(num) {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// ValidGrantActor reports whether s is an actor an `approve-run` grant can name: AnyActor, or a
// GitHub login as GitHub spells one, a letter or digit, then up to 38 letters, digits and
// hyphens, optionally followed by `[bot]` for an app's bot account (`github-actions[bot]`).
func ValidGrantActor(s string) bool {
	if s == AnyActor {
		return true
	}
	login := strings.TrimSuffix(s, "[bot]")
	if login == "" || len(login) > 39 || login[0] == '-' {
		return false
	}
	for _, c := range []byte(login) {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-') {
			return false
		}
	}
	return true
}

// ValidGrantWorkflow reports whether s is a workflow a `runs` grant can name:
// AnyWorkflow, or one workflow file name as gh takes it, ending in .yml or .yaml, made of
// letters, digits, `.`, `_` and `-`, and not starting with `.` or `-`. A path, a numeric
// workflow id and a display name are not file names; a grant cannot name them.
func ValidGrantWorkflow(s string) bool {
	if s == AnyWorkflow {
		return true
	}
	if len(s) > 255 || s == "" || s[0] == '.' || s[0] == '-' {
		return false
	}
	if !strings.HasSuffix(s, ".yml") && !strings.HasSuffix(s, ".yaml") {
		return false
	}
	for _, c := range []byte(s) {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

// RefNamespace is where a ref-naming kind's names live: refs/heads/ for `branch`, refs/tags/
// for `tag`, "" for any other kind.
func RefNamespace(kind string) string {
	switch kind {
	case KindBranch:
		return "refs/heads/"
	case KindTag:
		return "refs/tags/"
	}
	return ""
}

// RefGrant is the grant of kind on repo naming name, in the field the kind uses (GrantNameKey).
// For a kind that names nothing, name is dropped.
func RefGrant(kind, repo, name string) Grant {
	g := Grant{Kind: kind, Repo: repo}
	switch kind {
	case KindBranch, KindDispatchRefs:
		g.Branch = name
	case KindTag:
		g.Tag = name
	case KindRuns:
		g.Workflow = name
	case KindApproveRun, KindApproveForkRuns:
		g.Actor = name
	case KindReleases:
		g.Release = name
	case KindProjects:
		g.Project = name
	}
	return g
}

// Name is the name or pattern a name-taking grant holds, its Branch, Tag, Workflow, Actor,
// Release or Project.
func (g Grant) Name() string {
	switch {
	case g.Branch != "":
		return g.Branch
	case g.Tag != "":
		return g.Tag
	case g.Workflow != "":
		return g.Workflow
	case g.Actor != "":
		return g.Actor
	case g.Release != "":
		return g.Release
	}
	return g.Project
}

// Wildcard reports whether a name-taking grant reaches further than one name on one
// repository: its repository is AnyRepo, or its name is a pattern (a ref pattern, AnyWorkflow
// or AnyActor).
func (g Grant) Wildcard() bool {
	return GrantTakesName(g.Kind) && (g.Repo == AnyRepo || strings.Contains(g.Name(), "*"))
}

// Covers reports whether a ref-naming grant covers the full ref on repo: the kind's namespace
// holds ref, the grant's name matches its short name (RefPatternMatches), and the grant's
// repository is repo or AnyRepo. same compares a grant's repository with repo, as ReadCovers's
// does.
func (g Grant) Covers(repo, ref string, same func(grantRepo, repo string) bool) bool {
	ns := RefNamespace(g.Kind)
	short, ok := strings.CutPrefix(ref, ns)
	if ns == "" || !ok || g.Name() == "" {
		return false
	}
	return (g.Repo == AnyRepo || same(g.Repo, repo)) && RefPatternMatches(g.Name(), short)
}

// AnyRemoteNote ends a wildcard grant's note when its repository is AnyRepo.
const AnyRemoteNote = "every remote in scope now and any approved later"

// GrantNote is plain words for what a wildcard ref grant admits, for the gate's grant line
// (docs/reference/git-broker.md GB-D25): "may create, update, force-push and delete branches
// matching `patch/*` on github.com/o/r". It is "" for a grant naming one ref or one workflow on
// one repository, which reads plainly as it is, and for a kind that names nothing.
func GrantNote(g Grant) string {
	note := ""
	if g.Wildcard() || g.Kind == KindDispatchRefs || g.Kind == KindApproveForkRuns || (g.Kind == KindReleases && g.Release == "publish") {
		note = wildcardRefNote(g)
	}
	if !g.RepoPattern {
		return note
	}
	host, pattern, _ := strings.Cut(g.Repo, "/")
	reach := WildcardNote(pattern, host)
	switch {
	case reach == "":
		return note
	case note == "":
		return reach
	}
	return note + "; " + reach
}

// wildcardRefNote is GrantNote for a grant whose name or repository is a wildcard, or whose
// reach needs a plain-words gate line, before the reach of a pattern repository is added.
func wildcardRefNote(g Grant) string {
	switch g.Kind {
	case KindRuns:
		return runsNote(g)
	case KindDispatchRefs:
		return dispatchRefsNote(g)
	case KindApproveRun:
		return approveRunNote(g)
	case KindApproveForkRuns:
		return approveForkRunsNote(g)
	case KindReleases:
		return releasesNote(g)
	case KindProjects:
		return projectsNote(g)
	}
	what := "`" + g.Name() + "`"
	if strings.Contains(g.Name(), "*") {
		plural := "branches"
		if g.Kind == KindTag {
			plural = "tags"
		}
		what = plural + " matching " + what
	}
	on := g.Repo
	if g.Repo == AnyRepo {
		on = AnyRemoteNote
	}
	return "may create, update, force-push and delete " + what + " on " + on
}

// runsNote is GrantNote for a wildcard runs grant, in plain words: "may run and re-run every
// workflow, including ones added to the default branch later, on the default branch of
// github.com/o/r, and cancel any of its runs, unasked".
func runsNote(g Grant) string {
	what := "`" + g.Workflow + "`"
	if g.Workflow == AnyWorkflow {
		what = "every workflow, including ones added to the default branch later,"
	}
	on := g.Repo
	if g.Repo == AnyRepo {
		on = "every repository in scope now and any approved later"
	}
	return "may run and re-run " + what + " on the default branch of " + on + ", and cancel any of its runs, unasked"
}

// approveRunNote is GrantNote for a wildcard approve-run grant, in plain words: "may approve
// workflow runs any actor triggered from github.com/o/r itself (never a fork's), unasked".
func approveRunNote(g Grant) string {
	who := "`" + g.Actor + "` triggered"
	if g.Actor == AnyActor {
		who = "any actor triggered"
	}
	on := g.Repo + " itself"
	if g.Repo == AnyRepo {
		on = "every repository in scope now and any approved later, each itself"
	}
	return "may approve workflow runs " + who + " from " + on + " (never a fork's), unasked"
}

func dispatchRefsNote(g Grant) string {
	what := "branch `" + g.Branch + "`"
	if g.Branch == "*" {
		what = "every branch"
	} else if strings.Contains(g.Branch, "*") {
		what = "branches matching `" + g.Branch + "`"
	}
	on := g.Repo
	if g.Repo == AnyRepo {
		on = AnyRemoteNote
	}
	return "may dispatch granted workflows on " + what + " of " + on
}

func approveForkRunsNote(g Grant) string {
	who := "`" + g.Actor + "` triggered"
	if g.Actor == AnyActor {
		who = "any actor triggered"
	}
	on := g.Repo
	if g.Repo == AnyRepo {
		on = AnyRemoteNote
	}
	return "may approve workflow runs " + who + " from a fork of " + on + " (read-only token, Actions minutes, pull_request_target), unasked"
}

func releasesNote(g Grant) string {
	on := g.Repo
	if g.Repo == AnyRepo {
		on = AnyRemoteNote
	}
	if g.Release == "publish" {
		return "may create and edit published releases on existing tags of " + on + "; a published release is public, notifies watchers and runs the release workflows"
	}
	return "may create and edit draft releases on existing tags of " + on
}

func projectsNote(g Grant) string {
	on := g.Repo
	if g.Repo == AnyRepo {
		on = AnyRemoteNote
	}
	return "may add items of " + on + " to project `" + g.Project + "` and edit or archive them"
}

// String is the grant as the gate's block and the approval record spell it: `<kind> <repo>`,
// then ` <name>` for a kind that names something (GrantTakesName), or ` <cell>=<value>` for
// KindCell. No part can hold a space (ValidGrant), so the spelling parses back (ParseGrant).
func (g Grant) String() string {
	repo := g.Repo
	if g.RepoPattern {
		repo = PatternRepoPrefix + repo
	}
	if g.Kind == KindCell {
		return g.Kind + " " + repo + " " + g.Cell + "=" + g.Value
	}
	if name := g.Name(); name != "" {
		return g.Kind + " " + repo + " " + name
	}
	return g.Kind + " " + repo
}

// ParseGrant reads a String spelling back, ok false for anything ValidGrant refuses.
func ParseGrant(s string) (Grant, bool) {
	kind, rest, found := strings.Cut(s, " ")
	kind = CanonicalGrantKind(kind)
	repo, name, _ := strings.Cut(rest, " ")
	pattern := false
	if marked, ok := strings.CutPrefix(repo, PatternRepoPrefix); ok {
		repo, pattern = marked, true
	}
	if kind == KindCell {
		cell, value, hasEq := strings.Cut(name, "=")
		if !hasEq {
			return Grant{}, false
		}
		g := Grant{Kind: kind, Repo: repo, Cell: cell, Value: value, RepoPattern: pattern}
		return g, found && ValidGrant(g)
	}
	g := Grant{Kind: kind, Repo: repo, Branch: name, RepoPattern: pattern}
	if kind == KindTag || kind == KindRuns || kind == KindApproveRun ||
		kind == KindDispatchRefs || kind == KindApproveForkRuns || kind == KindReleases || kind == KindProjects {
		g = RefGrant(kind, repo, name)
		g.RepoPattern = pattern
	}
	return g, found && ValidGrant(g)
}

// ValidGrantCell reports whether s is a cell path a `cell` grant can carry:
// ValidGrantCell reports whether s is a well-formed cell grant path:
// `working_set.<cell>`, `review_requested.<cell>`, or `all.<cell>`, where `<cell>` is a lowercase identifier (`[a-z][a-z0-9_-]*`).
func ValidGrantCell(s string) bool {
	table, cell, ok := strings.Cut(s, ".")
	if !ok || (table != "working_set" && table != "review_requested" && table != "all") || cell == "" || len(cell) > 64 {
		return false
	}
	if cell[0] < 'a' || cell[0] > 'z' {
		return false
	}
	for i := 1; i < len(cell); i++ {
		c := cell[i]
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '_' && c != '-' {
			return false
		}
	}
	return true
}

// ValidGrantCellValue reports whether s is a cell value a `cell` grant can carry:
// `"true"`, `"ask"`, or `"false"`.
func ValidGrantCellValue(s string) bool {
	return s == "true" || s == "ask" || s == "false"
}

// ValidGrant reports whether g is well formed: a grant-kind name, a repository the grant can
// name, and a ref name or pattern exactly when the kind names one, in that kind's own field. It
// says nothing of whether a source defines the kind or the user allows it.
func ValidGrant(g Grant) bool {
	if !validGrantKind(g.Kind) || !validGrantRepoOf(g) {
		return false
	}
	switch g.Kind {
	case KindBranch, KindDispatchRefs:
		return g.Tag == "" && g.Workflow == "" && g.Actor == "" && g.Release == "" && g.Project == "" && g.Cell == "" && g.Value == "" && ValidGrantRefPattern(g.Branch)
	case KindTag:
		return g.Branch == "" && g.Workflow == "" && g.Actor == "" && g.Release == "" && g.Project == "" && g.Cell == "" && g.Value == "" && ValidGrantRefPattern(g.Tag)
	case KindRuns:
		return g.Branch == "" && g.Tag == "" && g.Actor == "" && g.Release == "" && g.Project == "" && g.Cell == "" && g.Value == "" && ValidGrantWorkflow(g.Workflow)
	case KindApproveRun, KindApproveForkRuns:
		return g.Branch == "" && g.Tag == "" && g.Workflow == "" && g.Release == "" && g.Project == "" && g.Cell == "" && g.Value == "" && ValidGrantActor(g.Actor)
	case KindReleases:
		return g.Branch == "" && g.Tag == "" && g.Workflow == "" && g.Actor == "" && g.Project == "" && g.Cell == "" && g.Value == "" && ValidGrantRelease(g.Release)
	case KindProjects:
		return g.Branch == "" && g.Tag == "" && g.Workflow == "" && g.Actor == "" && g.Release == "" && g.Cell == "" && g.Value == "" && ValidGrantProject(g.Project)
	case KindCell:
		return g.Branch == "" && g.Tag == "" && g.Workflow == "" && g.Actor == "" && g.Release == "" && g.Project == "" && ValidGrantCell(g.Cell) && ValidGrantCellValue(g.Value)
	}
	return g.Branch == "" && g.Tag == "" && g.Workflow == "" && g.Actor == "" && g.Release == "" && g.Project == "" && g.Cell == "" && g.Value == ""
}

// ValidGrantBranch reports whether s is one ref's short name a grant can name: one name git
// accepts as refs/heads/<s> or refs/tags/<s> (git check-ref-format's rules), that does not start
// with `-` and is not `HEAD` (which `git branch` refuses too), and that is not itself written as
// `refs/…` (the short name is what the grant means). It takes no wildcard: a pattern is
// ValidGrantRefPattern's.
func ValidGrantBranch(s string) bool {
	if s == "" || s == "HEAD" || s == "@" || s[0] == '-' || strings.HasPrefix(s, "refs/") {
		return false
	}
	if strings.Contains(s, "..") || strings.Contains(s, "@{") || strings.HasSuffix(s, ".") {
		return false
	}
	for _, c := range []byte(s) {
		if c < 0x20 || c == 0x7f || strings.IndexByte(" ~^:?*[\\", c) >= 0 {
			return false
		}
	}
	for _, comp := range strings.Split(s, "/") {
		if comp == "" || comp[0] == '.' || strings.HasSuffix(comp, ".lock") {
			return false
		}
	}
	return true
}

// ValidGrantRefPattern reports whether s is a name a `branch` or `tag` grant can take: a short
// name ValidGrantBranch accepts, or git's own refspec pattern, the same with one `*` anywhere in
// it (git check-ref-format --refspec-pattern; docs/reference/git-broker.md GB-D25). The `*` is
// checked as an ordinary name character standing in its place, which is what git's own check
// does; a second `*` is refused.
func ValidGrantRefPattern(s string) bool {
	if strings.Count(s, "*") > 1 {
		return false
	}
	return ValidGrantBranch(strings.Replace(s, "*", "x", 1))
}

// RefPatternMatches reports whether a grant's name, a short name or a one-`*` pattern, matches
// the short name name. The `*` matches any run of characters, `/` and the empty run included,
// as git's own refspec glob does: `patch/*` matches `patch/a/b`, and `v*` matches `v1.2`.
func RefPatternMatches(pattern, name string) bool {
	prefix, suffix, star := strings.Cut(pattern, "*")
	if !star {
		return pattern == name
	}
	return len(name) >= len(prefix)+len(suffix) && strings.HasPrefix(name, prefix) && strings.HasSuffix(name, suffix)
}

// validGrantKind is loopholedecl.ValidGrantKind, restated so this package does not import the
// manifest decoder: a lowercase letter, then lowercase letters, digits and hyphens.
func validGrantKind(s string) bool {
	if s == "" || s[0] < 'a' || s[0] > 'z' {
		return false
	}
	for i := 1; i < len(s); i++ {
		c := s[i]
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' {
			return false
		}
	}
	return true
}

// validGrantRepoOf reports whether g's repository is one g can name: a pattern repository when it
// is marked, otherwise ValidGrantRepo's.
func validGrantRepoOf(g Grant) bool {
	if g.RepoPattern {
		return validGrantPatternRepo(g.Repo)
	}
	return ValidGrantRepo(g.Repo)
}

// validGrantPatternRepo reports whether s is a pattern repository a marked grant can name:
// `<host>/<owner>/<repo>` whose host is a named host (ValidGrantRepo's rule), whose owner and
// repository segments are each a whole `*` or a literal name, and at least one of them a `*`. A
// wildcard host, a partial segment, an exact identity and AnyRepo are refused: each is a
// repository an unmarked grant already names.
func validGrantPatternRepo(s string) bool {
	host, rest, ok := strings.Cut(s, "/")
	owner, name, ok2 := strings.Cut(rest, "/")
	if !ok || !ok2 || strings.Contains(host, "*") || strings.Contains(name, "/") {
		return false
	}
	wild := false
	var literal [2]string
	for i, seg := range []string{owner, name} {
		switch {
		case seg == AnyRepo:
			wild = true
			seg = "x"
		case strings.Contains(seg, "*"):
			return false
		}
		literal[i] = seg
	}
	return wild && ValidGrantRepo(host+"/"+literal[0]+"/"+literal[1])
}

// ValidGrantRepo reports whether s is a repository a grant can name: AnyRepo, or a repository
// identity already in its reduced form (gitproto.Identity) whose host has a dot or a port. The
// host rule is what tells `github.com/o/r` from an `OWNER/REPO` written without one: a bare
// single-label host such as `gitserver` cannot be named, a limit stated in the refusal. A
// repository starting with PatternRepoPrefix is refused: that spelling belongs to a marked grant.
func ValidGrantRepo(s string) bool {
	if s == AnyRepo {
		return true
	}
	if strings.HasPrefix(s, PatternRepoPrefix) {
		return false
	}
	id, err := gitproto.Identity("https://" + s)
	if err != nil || id != s {
		return false
	}
	host, _, _ := strings.Cut(s, "/")
	return strings.ContainsAny(host, ".:")
}

// checkGrants is the error for the first grant ValidGrant refuses, nil for none.
func checkGrants(grants []Grant) error {
	for _, g := range grants {
		if !ValidGrant(g) {
			return fmt.Errorf("scope file: grant %q is not a grant kind, a repository identity and, for a branch or tag grant, one name or pattern with at most one `*`, for a runs grant, one workflow file name or `*`, or for an approve-run grant, one GitHub login or `*`", g.String())
		}
	}
	return nil
}
