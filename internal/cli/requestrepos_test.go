package cli

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
)

const requestReposAllow = "[allow.git]\nalways = [\"fetch\"]\n\n[allow.github]\nalways = [\"read\"]\non_request = [\"runs\", \"create_pr\"]\n"

func TestRequestReposDeclaresANamedRepository(t *testing.T) {
	fx := newNamedVerbFixture(t, "", requestReposAllow)
	userBefore, fragmentBefore := readFile(t, fx.userConfig), readFile(t, fx.fragment)

	rc, out, errs := captureStd(t, func() int {
		return Main([]string{"yolo", "request", "repos", "infra", "github.com/acme/infra"})
	})
	assertPublicPostWriteCheck(t, rc, out, errs)
	got := readFile(t, fx.project)
	if !strings.Contains(got, "[repos.infra]") || !strings.Contains(got, `repo = "github.com/acme/infra"`) {
		t.Fatalf("project file was not written:\n%s\nstdout=%q stderr=%q", got, out, errs)
	}
	if strings.Contains(got, "[requests") {
		t.Fatalf("declaring a repository wrote a request:\n%s", got)
	}
	if !strings.Contains(out, "yolo config apply") {
		t.Fatalf("the verb did not name the host step: %q", out)
	}

	local := filepath.Join(fx.workspace, config.WorkspaceLocalTOMLConfigName)
	rc, out, errs = captureStd(t, func() int {
		return Main([]string{"yolo", "request", "repos", "notes", "github.com/acme/notes", "--local"})
	})
	assertPublicPostWriteCheck(t, rc, out, errs)
	if l := readFile(t, local); !strings.Contains(l, "[repos.notes]") || !strings.Contains(l, `repo = "github.com/acme/notes"`) {
		t.Fatalf("--local did not write the local file:\n%s", l)
	}
	if strings.Contains(readFile(t, fx.project), "notes") {
		t.Fatal("--local wrote the project file")
	}
	if readFile(t, fx.userConfig) != userBefore || readFile(t, fx.fragment) != fragmentBefore {
		t.Fatal("yolo request edited the user config")
	}

	for _, tc := range []struct {
		args []string
		want []string
	}{
		{[]string{"yolo", "request", "repos", "infra2", "acme/infra"}, []string{"github.com/acme/infra", "yolo request repos infra2"}},
		{[]string{"yolo", "request", "repos", "bad", "*/acme/infra"}, []string{"host", "yolo request repos bad"}},
		{[]string{"yolo", "request", "repos", "bad", "github.com/ac*/infra"}, []string{"whole", "yolo request repos bad"}},
		{[]string{"yolo", "request", "repos", "infra"}, []string{"yolo request repos <alias> <host>/<path>"}},
	} {
		before := readFile(t, fx.project)
		rc, out, errs := captureStd(t, func() int { return Main(tc.args) })
		if rc == 0 {
			t.Fatalf("%v rc=0; stdout=%q stderr=%q", tc.args, out, errs)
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

func TestRequestReposAliasWritesTheQualifiedLine(t *testing.T) {
	fx := newNamedVerbFixture(t, "[repos.infra]\nrepo = \"github.com/acme/infra\"\n", requestReposAllow)

	rc, out, errs := captureStd(t, func() int {
		return Main([]string{"yolo", "request", "repos.infra.github", "runs", "deploy.yml"})
	})
	assertPublicPostWriteCheck(t, rc, out, errs)
	rc, out, errs = captureStd(t, func() int {
		return Main([]string{"yolo", "request", "repos.infra.github", "create_pr"})
	})
	assertPublicPostWriteCheck(t, rc, out, errs)
	got := readFile(t, fx.project)
	for _, want := range []string{"[repos.infra.requests.github]", `runs = ["deploy.yml"]`, "create_pr = true"} {
		if !strings.Contains(got, want) {
			t.Fatalf("project file lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "[requests.github]") {
		t.Fatalf("a qualified request wrote the unqualified table:\n%s", got)
	}
	if strings.Contains(out, "runs without it") {
		t.Fatalf("an allowed request was reported as skipped: %q", out)
	}

	for _, tc := range []struct {
		args []string
		want []string
	}{
		{[]string{"yolo", "request", "repos.nope.github", "runs", "deploy.yml"}, []string{"yolo request repos nope <host>/<path>"}},
		{[]string{"yolo", "request", "repos.origin.github", "create_pr"}, []string{"yolo request github create_pr"}},
		{[]string{"yolo", "request", "repos.infra.github", "runs"}, []string{"workflow file name", "yolo request repos.infra.github runs nightly.yml"}},
		{[]string{"yolo", "request", "repos.infra.github", "pushh"}, []string{"create_pr", "runs", "yolo request repos.infra.github"}},
		{[]string{"yolo", "request", "repos.infra.github", "read"}, []string{"yolo allow github read"}},
		{[]string{"yolo", "request", "repos.infra.github", "repos", "acme/x"}, []string{"yolo request repos <alias> <host>/<path>"}},
		{[]string{"yolo", "request", "repos.infra.git", "push", "main"}, []string{"directly under a name", "yolo request repos.infra push"}},
	} {
		before := readFile(t, fx.project)
		rc, out, errs := captureStd(t, func() int { return Main(tc.args) })
		if rc != 1 {
			t.Fatalf("%v rc=%d, want 1; stdout=%q stderr=%q", tc.args, rc, out, errs)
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

// A qualified request above the ceiling is written and reported skipped, naming the scoped allow
// first: the broad one would allow it on every repository.
func TestRequestReposAliasOutsideTheCeilingNamesTheScopedAllow(t *testing.T) {
	fx := newNamedVerbFixture(t, "[repos.infra]\nrepo = \"github.com/acme/infra\"\n", "[allow.github]\nalways = [\"read\"]\n")
	rc, out, errs := captureStd(t, func() int {
		return Main([]string{"yolo", "request", "repos.infra.github", "runs", "deploy.yml"})
	})
	assertPublicPostWriteCheck(t, rc, out, errs)
	if got := readFile(t, fx.project); !strings.Contains(got, `runs = ["deploy.yml"]`) {
		t.Fatalf("a request above the ceiling was not written:\n%s", got)
	}
	for _, want := range []string{"runs without it", "yolo allow repos <alias> github.com/acme/infra", "yolo allow repos.<alias>.github on_request runs"} {
		if !strings.Contains(out, want) {
			t.Fatalf("the skip report lacks %q: %q", want, out)
		}
	}
}

func TestConfigWhyNamesTheReposVerbs(t *testing.T) {
	newNamedVerbFixture(t, "", "")
	for key, want := range map[string]string{
		"repos.infra.repo":                         "yolo request repos infra <host>/<path>",
		"repos.infra.requests.github.runs":         "set it with `yolo request repos.infra.github runs <workflow file>`",
		"repos.infra.requests.github.create_pr":    "set it with `yolo request repos.infra.github create_pr`",
		"repos.infra.requests.github.approve_runs": "set it with `yolo request repos.infra.github approve_runs <actor login>`",
		"repos.mine.allow.github.on_request":       "set it with `yolo allow repos.mine.github on_request <capability>`",
	} {
		rc, out, errs := captureStd(t, func() int { return Main([]string{"yolo", "config", "why", key}) })
		if rc != 0 || !strings.Contains(out, want) {
			t.Fatalf("config why %s rc=%d stdout=%q stderr=%q; want %q", key, rc, out, errs, want)
		}
		if strings.Contains(out, "yolo config set") {
			t.Fatalf("config why %s offers the generic verb beside the named one: %q", key, out)
		}
	}
}

// GW-D73, GW-D77: a request under a name is for a repository THIS WORKSPACE names, by its own
// `[repos.<alias>]` table or a remote of its clone. A name only the user config declares is the
// user's ceiling, never the workspace's identity: the verb refuses before it writes, naming the
// declaration.
func TestRequestReposAliasRefusesANameOnlyTheUserConfigDeclares(t *testing.T) {
	fx := newNamedVerbFixture(t, "", requestReposAllow+"\n[repos.mine]\nrepo = \"github.com/me/tools\"\n\n[repos.mine.allow.github]\non_request = [\"runs\"]\n")
	projectBefore, userBefore, fragmentBefore := readFile(t, fx.project), readFile(t, fx.userConfig), readFile(t, fx.fragment)

	rc, out, errs := captureStd(t, func() int {
		return Main([]string{"yolo", "request", "repos.mine.github", "runs", "ci.yml"})
	})
	if rc != 1 {
		t.Fatalf("rc=%d, want 1; stdout=%q stderr=%q", rc, out, errs)
	}
	for _, want := range []string{"repos.mine names no repository in this workspace", "yolo request repos mine <host>/<path>"} {
		if !strings.Contains(errs, want) {
			t.Fatalf("the refusal lacks %q: %q", want, errs)
		}
	}
	if got := readFile(t, fx.project); got != projectBefore {
		t.Fatalf("a refused request wrote the project file:\n%s", got)
	}
	if readFile(t, fx.userConfig) != userBefore || readFile(t, fx.fragment) != fragmentBefore {
		t.Fatal("a refused request edited the user config")
	}
}

// GW-D64: the user's ceiling for a repository is matched by the repository its table admits, never
// by the table's name. A user table under another name that admits the workspace's repository
// allows the request; a user table under the same name for another repository does not.
func TestRequestReposAliasCeilingMatchesTheRepositoryNotTheName(t *testing.T) {
	const project = "[repos.infra]\nrepo = \"github.com/acme/infra\"\n"
	const broad = "[allow.github]\nalways = [\"read\"]\n\n"
	for _, tc := range []struct {
		name, user  string
		wantSkipped bool
	}{
		{"another name, the same repository", broad + "[repos.mine]\nrepo = \"github.com/acme/infra\"\n\n[repos.mine.allow.github]\non_request = [\"runs\"]\n", false},
		{"another name, a pattern admitting it", broad + "[repos.mine]\nrepo = \"github.com/acme/*\"\n\n[repos.mine.allow.github]\non_request = [\"runs\"]\n", false},
		{"the same name, another repository", broad + "[repos.infra]\nrepo = \"github.com/other/thing\"\n\n[repos.infra.allow.github]\non_request = [\"runs\"]\n", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx := newNamedVerbFixture(t, project, tc.user)
			userBefore, fragmentBefore := readFile(t, fx.userConfig), readFile(t, fx.fragment)
			_, out, errs := captureStd(t, func() int {
				return Main([]string{"yolo", "request", "repos.infra.github", "runs", "deploy.yml"})
			})
			if got := readFile(t, fx.project); !strings.Contains(got, `runs = ["deploy.yml"]`) {
				t.Fatalf("the request was not written:\n%s\nstdout=%q stderr=%q", got, out, errs)
			}
			if skipped := strings.Contains(out, "runs without it"); skipped != tc.wantSkipped {
				t.Fatalf("reported skipped = %t, want %t: stdout=%q stderr=%q", skipped, tc.wantSkipped, out, errs)
			}
			if readFile(t, fx.userConfig) != userBefore || readFile(t, fx.fragment) != fragmentBefore {
				t.Fatal("the report changed the user config")
			}
		})
	}
}

// A cell request under a name writes [repos.<name>.requests.github.<table>] (GW-D77), and an
// above-ceiling true names the scoped allow.
func TestRequestReposAliasWritesACellLine(t *testing.T) {
	fx := newNamedVerbFixture(t, "[repos.infra]\nrepo = \"github.com/acme/infra\"\n", requestReposAllow)

	rc, out, errs := captureStd(t, func() int {
		return Main([]string{"yolo", "request", "repos.infra.github", "all.comment_issues", "--ask"})
	})
	assertPublicPostWriteCheck(t, rc, out, errs)
	rc, out, errs = captureStd(t, func() int {
		return Main([]string{"yolo", "request", "repos.infra.github", "working_set.merge_prs"})
	})
	assertPublicPostWriteCheck(t, rc, out, errs)
	got := readFile(t, fx.project)
	for _, want := range []string{"[repos.infra.requests.github.all]", `comment_issues = "ask"`, "[repos.infra.requests.github.working_set]", "merge_prs = true"} {
		if !strings.Contains(got, want) {
			t.Fatalf("project file lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "[requests.github") {
		t.Fatalf("a qualified cell request wrote the unqualified table:\n%s", got)
	}
	if !strings.Contains(out, "yolo allow repos.<alias>.github on_request working_set.merge_prs") {
		t.Fatalf("the skipped true did not name the scoped allow: %q", out)
	}

	rc, out, errs = captureStd(t, func() int {
		return Main([]string{"yolo", "request", "repos.nope.github", "all.merge_prs"})
	})
	if rc != 1 || !strings.Contains(errs, "yolo request repos nope <host>/<path>") {
		t.Fatalf("an undeclared name rc=%d stdout=%q stderr=%q", rc, out, errs)
	}
}

// A Git line under a name (GW-D76, GW-D77): the key sits directly under the name's requests, --local
// writes the local file, a ceiling that holds it makes it granted, and one that does not names the scoped allow.
func TestRequestReposNameWritesAGitLine(t *testing.T) {
	fx := newNamedVerbFixture(t, "[repos.infra]\nrepo = \"github.com/acme/infra\"\n",
		"[allow.git]\nalways = [\"fetch\"]\non_request = [\"push\"]\n")
	rc, out, errs := captureStd(t, func() int {
		return Main([]string{"yolo", "request", "repos.infra", "push", "main"})
	})
	assertPublicPostWriteCheck(t, rc, out, errs)
	got := readFile(t, fx.project)
	if !strings.Contains(got, "[repos.infra.requests]") || !strings.Contains(got, `push = ["main"]`) {
		t.Fatalf("the Git line was not written under the name:\n%s", got)
	}
	if strings.Contains(got, "[requests") || strings.Contains(got, "requests.git") {
		t.Fatalf("a named Git line wrote an unqualified or .git table:\n%s", got)
	}
	if strings.Contains(out, "runs without it") {
		t.Fatalf("an allowed Git line was reported as skipped: %q", out)
	}

	rc, out, errs = captureStd(t, func() int {
		return Main([]string{"yolo", "request", "repos.infra", "push_tags", "v1", "--local"})
	})
	assertPublicPostWriteCheck(t, rc, out, errs)
	local := readFile(t, filepath.Join(fx.workspace, config.WorkspaceLocalTOMLConfigName))
	if !strings.Contains(local, "[repos.infra.requests]") || !strings.Contains(local, `push_tags = ["v1"]`) {
		t.Fatalf("--local did not write the local file:\n%s", local)
	}
	if strings.Contains(readFile(t, fx.project), "push_tags") {
		t.Fatal("--local wrote the project file")
	}
	// push_tags is above the ceiling: written, reported, naming the scoped allow first.
	for _, want := range []string{"runs without it", "yolo allow repos <alias> github.com/acme/infra", "yolo allow repos.<alias> on_request push_tags"} {
		if !strings.Contains(out, want) {
			t.Fatalf("the skip report lacks %q: %q", want, out)
		}
	}

	rc, out, errs = captureStd(t, func() int {
		return Main([]string{"yolo", "request", "repos.infra", "new_branches"})
	})
	assertPublicPostWriteCheck(t, rc, out, errs)
	if got := readFile(t, fx.project); !strings.Contains(got, "new_branches = true") {
		t.Fatalf("a yes/no Git line was not written:\n%s", got)
	}
	before := readFile(t, fx.project)
	rc, _, errs = captureStd(t, func() int {
		return Main([]string{"yolo", "request", "repos.nope", "push", "main"})
	})
	if rc != 1 || !strings.Contains(errs, "yolo request repos nope <host>/<path>") || readFile(t, fx.project) != before {
		t.Fatalf("an undeclared name: rc=%d stderr=%q", rc, errs)
	}
}

// origin needs no repo line: it is the clone's origin remote, and its Git lines mean origin alone.
func TestRequestReposOriginWritesAGitLine(t *testing.T) {
	fx := newNamedVerbFixture(t, "[repos.origin]\nrepo = \"github.com/acme/app\"\n", "[allow.git]\nalways = [\"fetch\"]\non_request = [\"push\"]\n")
	rc, out, errs := captureStd(t, func() int {
		return Main([]string{"yolo", "request", "repos.origin", "push", "main"})
	})
	assertPublicPostWriteCheck(t, rc, out, errs)
	if got := readFile(t, fx.project); !strings.Contains(got, "[repos.origin.requests]") || !strings.Contains(got, `push = ["main"]`) {
		t.Fatalf("origin's Git line was refused or misplaced:\n%s", got)
	}
}

// A named repository's non-cell GitHub capabilities take --local; --ask stays refused.
func TestRequestReposNamedNonCellLocal(t *testing.T) {
	fx := newNamedVerbFixture(t, "[repos.infra]\nrepo = \"github.com/acme/infra\"\n",
		"[allow.github]\nalways = [\"read\"]\non_request = [\"runs\", \"create_pr\"]\n")
	projectBefore := readFile(t, fx.project)
	for _, args := range [][]string{
		{"yolo", "request", "repos.infra.github", "runs", "deploy.yml", "--local"},
		{"yolo", "request", "repos.infra.github", "create_pr", "--local"},
	} {
		rc, out, errs := captureStd(t, func() int { return Main(args) })
		assertPublicPostWriteCheck(t, rc, out, errs)
	}
	got := readFile(t, filepath.Join(fx.workspace, config.WorkspaceLocalTOMLConfigName))
	for _, want := range []string{"[repos.infra.requests.github]", `runs = ["deploy.yml"]`, "create_pr = true"} {
		if !strings.Contains(got, want) {
			t.Fatalf("local file lacks %q:\n%s", want, got)
		}
	}
	if readFile(t, fx.project) != projectBefore {
		t.Fatal("--local wrote the project file")
	}
	rc, _, errs := captureStd(t, func() int {
		return Main([]string{"yolo", "request", "repos.infra.github", "create_pr", "--ask"})
	})
	if rc != 2 || !strings.Contains(errs, "--ask applies to a GitHub cell only") {
		t.Fatalf("--ask rc=%d: %q", rc, errs)
	}
}

// --ask is refused with exit 2 on the repository declaration and on a named repository's Git line.
func TestRequestReposAskRefusedOnDeclarationAndGitLine(t *testing.T) {
	fx := newNamedVerbFixture(t, "[repos.infra]\nrepo = \"github.com/acme/infra\"\n",
		"[allow.git]\nalways = [\"fetch\"]\non_request = [\"push\", \"push_tags\"]\n")
	before := readFile(t, fx.project)
	for _, args := range [][]string{
		{"yolo", "request", "repos", "infra2", "github.com/acme/infra2", "--ask"},
		{"yolo", "request", "repos.infra", "push_tags", "v1", "--ask"},
		{"yolo", "request", "repos.infra", "push", "main", "--ask"},
	} {
		rc, _, errs := captureStd(t, func() int { return Main(args) })
		if rc != 2 || !strings.Contains(errs, "--ask applies to a GitHub cell only") {
			t.Fatalf("%v: rc=%d stderr=%q", args, rc, errs)
		}
	}
	if readFile(t, fx.project) != before {
		t.Fatal("a refused --ask wrote the project file")
	}
}
