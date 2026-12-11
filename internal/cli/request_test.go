package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
)

func TestRequestWritesProjectThenChecks(t *testing.T) {
	fx := newNamedVerbFixture(t, "", "[allow.git]\nalways = [\"fetch\"]\non_request = [\"push\", \"new_branches\"]\n\n[allow.github]\nalways = [\"read\"]\n")
	userBefore, fragmentBefore := readFile(t, fx.userConfig), readFile(t, fx.fragment)

	rc, out, errs := captureStd(t, func() int { return registry["request"]([]string{"request", "git", "push", "main"}) })
	assertPublicPostWriteCheck(t, rc, out, errs)
	if got := readFile(t, fx.project); !strings.Contains(got, "[requests.git]") || !strings.Contains(got, `push = ["main"]`) {
		t.Fatalf("project file was not written:\n%s\nstdout=%q stderr=%q", got, out, errs)
	}
	if !strings.Contains(out, fx.project) || !strings.Contains(out, "yolo config apply") {
		t.Fatalf("the verb did not name the file and the host step: %q", out)
	}
	if strings.Contains(out, "runs without it") {
		t.Fatalf("an allowed request was reported as skipped: %q", out)
	}

	// A second ref goes into the same list; a yes/no capability is set to true.
	rc, out, errs = captureStd(t, func() int { return registry["request"]([]string{"request", "git", "push", "release/*"}) })
	assertPublicPostWriteCheck(t, rc, out, errs)
	rc, out, errs = captureStd(t, func() int { return registry["request"]([]string{"request", "git", "new_branches"}) })
	assertPublicPostWriteCheck(t, rc, out, errs)
	got := readFile(t, fx.project)
	for _, want := range []string{`push = ["main", "release/*"]`, "new_branches = true"} {
		if !strings.Contains(got, want) {
			t.Fatalf("project file lacks %q:\n%s", want, got)
		}
	}
	if readFile(t, fx.userConfig) != userBefore || readFile(t, fx.fragment) != fragmentBefore {
		t.Fatal("yolo request edited the user config")
	}

	// Refusals name the declared set and the command that works.
	for _, tc := range []struct {
		args []string
		want []string
	}{
		{[]string{"request", "git", "pushh", "main"}, []string{"fetch", "new_branches", "push", "push_tags", "yolo request git"}},
		{[]string{"request", "git", "push"}, []string{"ref name", "yolo request git push main"}},
		{[]string{"request", "git", "new_branches", "main"}, []string{"yes/no", "yolo request git new_branches"}},
		{[]string{"request", "git", "repos", "acme/other"}, []string{"git remote add"}},
		{[]string{"request", "git", "fetch"}, []string{"yolo allow git fetch"}},
		{[]string{"request", "github", "repos", "nope"}, []string{"OWNER/REPO", "yolo request repos <alias> github.com/OWNER/REPO"}},
		{[]string{"request", "github", "repos", "acme/other"}, []string{"yolo request repos <alias> github.com/acme/other"}},
	} {
		rc, out, errs := captureStd(t, func() int { return registry["request"](tc.args) })
		if rc != 1 {
			t.Fatalf("%v rc=%d, want 1; stdout=%q stderr=%q", tc.args, rc, out, errs)
		}
		for _, want := range tc.want {
			if !strings.Contains(errs, want) {
				t.Fatalf("%v refusal lacks %q: %q", tc.args, want, errs)
			}
		}
	}
}

// A runs request takes one workflow file name, or *, into a list; anything else is
// refused naming the command that works (docs/design/github-write-scopes.md GW-D14).
func TestRequestDispatchWorkflowsTakesAWorkflowFile(t *testing.T) {
	fx := newNamedVerbFixture(t, "", "[allow.github]\nalways = [\"read\"]\non_request = [\"runs\"]\n")
	for _, file := range []string{"nightly-macos.yml", "macos-user.yml"} {
		rc, out, errs := captureStd(t, func() int {
			return registry["request"]([]string{"request", "github", "runs", file})
		})
		assertPublicPostWriteCheck(t, rc, out, errs)
		if strings.Contains(out, "runs without it") {
			t.Fatalf("an allowed request was reported as skipped: %q", out)
		}
	}
	if got := readFile(t, fx.project); !strings.Contains(got, `runs = ["nightly-macos.yml", "macos-user.yml"]`) {
		t.Fatalf("project file lacks the workflows:\n%s", got)
	}
	for _, args := range [][]string{
		{"request", "github", "runs"},
		{"request", "github", "runs", ".github/workflows/nightly.yml"},
		{"request", "github", "runs", "12345"},
	} {
		rc, out, errs := captureStd(t, func() int { return registry["request"](args) })
		if rc != 1 || !strings.Contains(errs, "workflow file name") || !strings.Contains(errs, "yolo request github runs nightly.yml") {
			t.Fatalf("%v rc=%d, stdout=%q stderr=%q", args, rc, out, errs)
		}
	}
}

// The capability's former spelling, `dispatch_workflows`, still requests it, under a ceiling
// that says either spelling, and the project file gets the current key (GW-D78).
func TestRequestDispatchWorkflowsWritesRuns(t *testing.T) {
	fx := newNamedVerbFixture(t, "", "[allow.github]\nalways = [\"read\"]\non_request = [\"dispatch_workflows\"]\n")
	rc, out, errs := captureStd(t, func() int {
		return registry["request"]([]string{"request", "github", "dispatch_workflows", "nightly-macos.yml"})
	})
	assertPublicPostWriteCheck(t, rc, out, errs)
	if strings.Contains(out, "runs without it") {
		t.Fatalf("an allowed request was reported as skipped: %q", out)
	}
	got := readFile(t, fx.project)
	if !strings.Contains(got, `runs = ["nightly-macos.yml"]`) || strings.Contains(got, "dispatch") {
		t.Fatalf("project file:\n%s", got)
	}
}

// An approve_runs request takes one GitHub login, a bot's included, or *, into a list; anything
// else is refused naming the command that works.
func TestRequestApproveRunsTakesAnActorLogin(t *testing.T) {
	fx := newNamedVerbFixture(t, "", "[allow.github]\nalways = [\"read\"]\non_request = [\"approve_runs\"]\n")
	for _, actor := range []string{"github-actions[bot]", "octocat"} {
		rc, out, errs := captureStd(t, func() int {
			return registry["request"]([]string{"request", "github", "approve_runs", actor})
		})
		assertPublicPostWriteCheck(t, rc, out, errs)
		if strings.Contains(out, "runs without it") {
			t.Fatalf("an allowed request was reported as skipped: %q", out)
		}
	}
	if got := readFile(t, fx.project); !strings.Contains(got, `approve_runs = ["github-actions[bot]", "octocat"]`) {
		t.Fatalf("project file lacks the actors:\n%s", got)
	}
	for _, args := range [][]string{
		{"request", "github", "approve_runs"},
		{"request", "github", "approve_runs", "octo cat"},
		{"request", "github", "approve_runs", "-x"},
		{"request", "github", "approve_runs", "dependabot*"},
	} {
		rc, out, errs := captureStd(t, func() int { return registry["request"](args) })
		if rc == 0 || !strings.Contains(errs, "GitHub login") && !strings.Contains(errs, "unknown flag") {
			t.Fatalf("%v rc=%d, stdout=%q stderr=%q", args, rc, out, errs)
		}
		if strings.Contains(errs, "GitHub login") && !strings.Contains(errs, "yolo request github approve_runs 'github-actions[bot]'") {
			t.Fatalf("%v refusal names no working command: %q", args, errs)
		}
	}
	if got := readFile(t, fx.project); strings.Contains(got, "octo cat") || strings.Contains(got, "dependabot*") {
		t.Fatalf("a refused actor was written:\n%s", got)
	}
}

func TestRequestOutsideCeilingIsSkippedNotFatal(t *testing.T) {
	fx := newNamedVerbFixture(t, "", "[allow.git]\nalways = [\"fetch\"]\n")
	rc, out, errs := captureStd(t, func() int { return registry["request"]([]string{"request", "git", "push", "main"}) })
	// The verb's exit is the post-write check's, whatever that check finds about the rest of the
	// fixture; what this test pins is that the ceiling itself refuses nothing.
	assertPublicPostWriteCheck(t, rc, out, errs)
	if strings.Contains(errs, "yolo request:") || strings.Contains(errs, "nothing was written") {
		t.Fatalf("a request outside the ceiling was refused: stdout=%q stderr=%q", out, errs)
	}
	if got := readFile(t, fx.project); !strings.Contains(got, `push = ["main"]`) {
		t.Fatalf("the request was not written:\n%s", got)
	}
	for _, want := range []string{"runs without it", "yolo allow git on_request push", "does not turn it on until it is allowed"} {
		if !strings.Contains(out, want) {
			t.Fatalf("skipped request report lacks %q: %q", want, out)
		}
	}
}

// `yolo request <pack> <kind> [value...]` writes a loophole request in the shape the grant reader
// takes (docs/reference/loophole-grants.md §4.2): a list of values for a valued kind, true
// for a plain one; then names the host step.
func TestRequestWritesALoopholeKindWithValues(t *testing.T) {
	fx := newLoopholeGrantVerbFixture(t, "", "\n[allow.host-processes]\non_request = [\"view\"]\n")
	userBefore := readFile(t, fx.userConfig)

	rc, out, errs := captureStd(t, func() int {
		return registry["request"]([]string{"request", "host-processes", "view", "postgres", "redis-server"})
	})
	assertPublicPostWriteCheck(t, rc, out, errs)
	if got := readFile(t, fx.project); !strings.Contains(got, "[requests.host-processes]") ||
		!strings.Contains(got, `view = ["postgres", "redis-server"]`) {
		t.Fatalf("project file lacks the request:\n%s\nstdout=%q stderr=%q", got, out, errs)
	}
	if !strings.Contains(out, "yolo config apply") || strings.Contains(out, "runs without it") {
		t.Fatalf("the verb did not name the host step, or called an allowed request skipped: %q", out)
	}

	// A further value joins the list; one already there is not repeated.
	rc, out, errs = captureStd(t, func() int {
		return registry["request"]([]string{"request", "host-processes", "view", "redis-server", "nginx"})
	})
	assertPublicPostWriteCheck(t, rc, out, errs)
	if got := readFile(t, fx.project); !strings.Contains(got, `view = ["postgres", "redis-server", "nginx"]`) {
		t.Fatalf("the second request did not extend the list:\n%s\nstdout=%q stderr=%q", got, out, errs)
	}

	// A plain kind is true. journal read is requestable by default, so it is within the ceiling
	// with no [allow.journal]; read_all is not, so it is written, reported and skipped.
	rc, out, errs = captureStd(t, func() int { return registry["request"]([]string{"request", "journal", "read"}) })
	assertPublicPostWriteCheck(t, rc, out, errs)
	if strings.Contains(out, "runs without it") {
		t.Fatalf("a kind requestable by default was reported as skipped: %q", out)
	}
	rc, out, errs = captureStd(t, func() int { return registry["request"]([]string{"request", "journal", "read_all"}) })
	assertPublicPostWriteCheck(t, rc, out, errs)
	got := readFile(t, fx.project)
	for _, want := range []string{"[requests.journal]", "read = true", "read_all = true"} {
		if !strings.Contains(got, want) {
			t.Fatalf("project file lacks %q:\n%s", want, got)
		}
	}
	for _, want := range []string{"runs without it", "yolo allow journal on_request read_all", "does not turn it on until it is allowed"} {
		if !strings.Contains(out, want) {
			t.Fatalf("skipped request report lacks %q: %q", want, out)
		}
	}
	if readFile(t, fx.userConfig) != userBefore {
		t.Fatal("yolo request edited the user config")
	}
}

// A kind the pack does not declare, a value on a plain kind and a valued kind without a value
// are refused before anything is written, each naming a command that works.
func TestRequestRefusesAnUndeclaredKind(t *testing.T) {
	fx := newLoopholeGrantVerbFixture(t, "", "")
	before := readFile(t, fx.project)
	for _, tc := range []struct {
		args []string
		want []string
	}{
		{[]string{"request", "journal", "write"}, []string{`"write"`, "read, read_all", "yolo request journal read"}},
		{[]string{"request", "journal", "read", "everything"}, []string{"yes/no", "yolo request journal read"}},
		{[]string{"request", "host-processes", "view"}, []string{"process names", "yolo request host-processes view <"}},
	} {
		rc, out, errs := captureStd(t, func() int { return registry["request"](tc.args) })
		if rc != 1 {
			t.Fatalf("%v rc=%d, want 1; stdout=%q stderr=%q", tc.args, rc, out, errs)
		}
		for _, want := range tc.want {
			if !strings.Contains(errs, want) {
				t.Fatalf("%v refusal lacks %q: %q", tc.args, want, errs)
			}
		}
	}
	if readFile(t, fx.project) != before {
		t.Fatal("a refused request wrote the project file")
	}
}

// A cell request writes requests.github.<table>.<cell> (GW-D46): true, "ask" with --ask, and the
// local file with --local. A true above the ceiling is written and reported skipped; an ask never is.
func TestRequestGitHubCellWritesTheCellLine(t *testing.T) {
	fx := newNamedVerbFixture(t, "", "[allow.github]\nalways = [\"read\"]\non_request = [\"all.comment_prs\"]\n")

	rc, out, errs := captureStd(t, func() int { return Main([]string{"yolo", "request", "github", "all.comment_prs"}) })
	assertPublicPostWriteCheck(t, rc, out, errs)
	if strings.Contains(out, "runs without it") {
		t.Fatalf("a cell the ceiling lists was reported skipped: %q", out)
	}
	rc, out, errs = captureStd(t, func() int { return Main([]string{"yolo", "request", "github", "working_set.merge_prs", "--ask"}) })
	assertPublicPostWriteCheck(t, rc, out, errs)
	if strings.Contains(out, "runs without it") {
		t.Fatalf("an ask was reported skipped: %q", out)
	}
	got := readFile(t, fx.project)
	for _, want := range []string{"[requests.github.all]", "comment_prs = true", "[requests.github.working_set]", `merge_prs = "ask"`} {
		if !strings.Contains(got, want) {
			t.Fatalf("project file lacks %q:\n%s", want, got)
		}
	}

	rc, out, errs = captureStd(t, func() int {
		return Main([]string{"yolo", "request", "github", "working_set.edit_prs", "--ask", "--local"})
	})
	assertPublicPostWriteCheck(t, rc, out, errs)
	if l := readFile(t, filepath.Join(fx.workspace, config.WorkspaceLocalTOMLConfigName)); !strings.Contains(l, `edit_prs = "ask"`) {
		t.Fatalf("--local did not write the local file:\n%s", l)
	}
	if strings.Contains(readFile(t, fx.project), "edit_prs") {
		t.Fatal("--local wrote the project file")
	}
}

func TestRequestGitHubCellOutsideTheCeilingIsSkippedNotFatal(t *testing.T) {
	fx := newNamedVerbFixture(t, "", "[allow.github]\nalways = [\"read\"]\n")
	rc, out, errs := captureStd(t, func() int { return Main([]string{"yolo", "request", "github", "all.comment_prs"}) })
	assertPublicPostWriteCheck(t, rc, out, errs)
	if !strings.Contains(readFile(t, fx.project), "comment_prs = true") {
		t.Fatalf("the request was not written:\n%s", readFile(t, fx.project))
	}
	for _, want := range []string{"all.comment_prs", "yolo allow github on_request all.comment_prs"} {
		if !strings.Contains(out, want) {
			t.Fatalf("the skip report lacks %q: %q", want, out)
		}
	}
}

func TestRequestGitHubCellRefusals(t *testing.T) {
	fx := newNamedVerbFixture(t, "", "[allow.github]\nalways = [\"read\"]\n")
	for _, tc := range []struct {
		args []string
		rc   int
		want []string
	}{
		{[]string{"yolo", "request", "github", "all.nope"}, 1, []string{"declares no capability", "cells:", "all.merge_prs"}},
		{[]string{"yolo", "request", "github", "everything.merge_prs"}, 1, []string{"declares no capability"}},
		{[]string{"yolo", "request", "github", "all.merge_prs", "x"}, 2, []string{"usage: yolo request"}},
		{[]string{"yolo", "request", "github", "create_pr", "--ask"}, 2, []string{"--ask applies to a GitHub cell only"}},
		{[]string{"yolo", "request", "git", "push", "main", "--ask"}, 2, []string{"--ask applies to a GitHub cell only"}},
		{[]string{"yolo", "request", "journal", "read", "--ask"}, 2, []string{"--ask applies to a GitHub cell only"}},
	} {
		before := readFile(t, fx.project)
		rc, out, errs := captureStd(t, func() int { return Main(tc.args) })
		if rc != tc.rc {
			t.Fatalf("%v rc=%d, want %d; stdout=%q stderr=%q", tc.args, rc, tc.rc, out, errs)
		}
		for _, want := range tc.want {
			if !strings.Contains(errs, want) {
				t.Fatalf("%v refusal lacks %q: %q", tc.args, want, errs)
			}
		}
		if readFile(t, fx.project) != before {
			t.Fatalf("%v was refused and still wrote the project file", tc.args)
		}
	}
}

// A jail running these tests holds real broker grants, which no test may read: the live lookup
// answers "unknown" unless a test stubs it.
func init() {
	requestLiveGrants = func(string) ([]liveScopeGrant, bool) { return nil, false }
}

func stubLiveGrants(t *testing.T, grants []liveScopeGrant, ok bool) {
	t.Helper()
	old := requestLiveGrants
	requestLiveGrants = func(string) ([]liveScopeGrant, bool) { return grants, ok }
	t.Cleanup(func() { requestLiveGrants = old })
}

func TestRequestSaysAlreadyActiveWhenTheBrokerHoldsTheGrant(t *testing.T) {
	fx := newNamedVerbFixture(t, "", "[allow.git]\nalways = [\"fetch\"]\non_request = [\"push\", \"new_branches\"]\n")
	stubLiveGrants(t, []liveScopeGrant{{Kind: "branch", Name: "main"}}, true)
	rc, out, errs := captureStd(t, func() int { return registry["request"]([]string{"request", "git", "push", "main"}) })
	if rc != 0 || !strings.Contains(out, "already granted and active in this jail") || !strings.Contains(out, "No host action is needed") {
		t.Fatalf("rc=%d stdout=%q stderr=%q", rc, out, errs)
	}
	if strings.Contains(out, "yolo config apply") {
		t.Fatalf("an active grant was sent to the host: %q", out)
	}
	if got := readFile(t, fx.project); strings.Contains(got, "[requests.git]") {
		t.Fatalf("an active grant was written again:\n%s", got)
	}
}

func TestRequestSaysAlreadyRequestedWhenTheConfigHoldsItButTheBrokerDoesNot(t *testing.T) {
	fx := newNamedVerbFixture(t, "", "[allow.git]\nalways = [\"fetch\"]\non_request = [\"push\", \"new_branches\"]\n")
	stubLiveGrants(t, nil, false)
	if rc, out, errs := captureStd(t, func() int { return registry["request"]([]string{"request", "git", "push", "main"}) }); rc != 0 {
		t.Fatalf("first request rc=%d stdout=%q stderr=%q", rc, out, errs)
	}
	stubLiveGrants(t, []liveScopeGrant{{Kind: "branch", Name: "other"}}, true)
	rc, out, errs := captureStd(t, func() int { return registry["request"]([]string{"request", "git", "push", "main"}) })
	if rc != 0 || !strings.Contains(out, "already requested") || !strings.Contains(out, "waiting on the human to run `yolo config apply`") {
		t.Fatalf("rc=%d stdout=%q stderr=%q", rc, out, errs)
	}
	if strings.Contains(out, "already granted") {
		t.Fatalf("a pending request was called active: %q", out)
	}
	if got := readFile(t, fx.project); strings.Count(got, `"main"`) != 1 {
		t.Fatalf("the request was written twice:\n%s", got)
	}
}

// --local writes every config-writing request form into the workspace's local file and leaves the
// project file alone; a dry run previews the local hunk and creates nothing.
func TestRequestLocalWritesTheLocalFileOnNonCellForms(t *testing.T) {
	fx := newNamedVerbFixture(t, "", "[allow.git]\nalways = [\"fetch\"]\non_request = [\"push\", \"new_branches\"]\n\n[allow.github]\nalways = [\"read\"]\non_request = [\"create_pr\"]\n")
	local := filepath.Join(fx.workspace, config.WorkspaceLocalTOMLConfigName)
	projectBefore := readFile(t, fx.project)

	rc, out, errs := captureStd(t, func() int {
		return registry["request"]([]string{"request", "git", "push", "main", "--local", "--dry-run"})
	})
	if rc != 0 || !strings.Contains(out, "yolo-jail.local.toml") {
		t.Fatalf("dry run rc=%d stdout=%q stderr=%q", rc, out, errs)
	}
	if _, err := os.Stat(local); err == nil {
		t.Fatal("--local --dry-run created the local file")
	}

	for _, args := range [][]string{
		{"request", "git", "push", "main", "--local"},
		{"request", "git", "new_branches", "--local"},
		{"request", "github", "create_pr", "--local"},
	} {
		rc, out, errs = captureStd(t, func() int { return registry["request"](args) })
		assertPublicPostWriteCheck(t, rc, out, errs)
	}
	got := readFile(t, local)
	for _, want := range []string{"[requests.git]", `push = ["main"]`, "new_branches = true", "[requests.github]", "create_pr = true"} {
		if !strings.Contains(got, want) {
			t.Fatalf("local file lacks %q:\n%s", want, got)
		}
	}
	if readFile(t, fx.project) != projectBefore {
		t.Fatal("--local wrote the project file")
	}
}

func TestRequestLocalWritesLoopholeKinds(t *testing.T) {
	fx := newLoopholeGrantVerbFixture(t, "", "\n[allow.host-processes]\non_request = [\"view\"]\n")
	projectBefore := readFile(t, fx.project)
	for _, args := range [][]string{
		{"request", "host-processes", "view", "postgres", "--local"},
		{"request", "journal", "read", "--local"},
	} {
		rc, out, errs := captureStd(t, func() int { return registry["request"](args) })
		assertPublicPostWriteCheck(t, rc, out, errs)
	}
	got := readFile(t, filepath.Join(fx.workspace, config.WorkspaceLocalTOMLConfigName))
	for _, want := range []string{"[requests.host-processes]", `view = ["postgres"]`, "[requests.journal]", "read = true"} {
		if !strings.Contains(got, want) {
			t.Fatalf("local file lacks %q:\n%s", want, got)
		}
	}
	if readFile(t, fx.project) != projectBefore {
		t.Fatal("--local wrote the project file")
	}
}
