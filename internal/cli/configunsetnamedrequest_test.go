package cli

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/configdoc"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

const namedRequestUnsetProject = "[repos.infra]\nrepo = \"github.com/acme/infra\"\n\n" +
	"[repos.infra.requests.github]\ncreate_pr = true\nruns = [\"deploy.yml\", \"ci.yml\"]\n"

// `yolo config unset repos.<name>.requests.<source>.<capability>` removes a request a named
// repository holds: a capability's whole line, or one item of its list. A dry run and a line
// already gone write nothing.
func TestPublicConfigUnsetRemovesANamedRepositoryRequest(t *testing.T) {
	fx := newNamedVerbFixture(t, namedRequestUnsetProject, requestReposAllow)
	const key = "repos.infra.requests.github.create_pr"

	rc, out, errs := captureStd(t, func() int { return Main([]string{"yolo", "config", "unset", key, "--dry-run"}) })
	if rc != 0 || !strings.Contains(out, "Dry run; nothing was written.") || !strings.Contains(out, "create_pr") {
		t.Fatalf("dry run rc=%d stdout=%q stderr=%q", rc, out, errs)
	}
	if got := readFile(t, fx.project); got != namedRequestUnsetProject {
		t.Fatalf("a dry run wrote the project file:\n%s", got)
	}

	rc, out, errs = captureStd(t, func() int { return Main([]string{"yolo", "config", "unset", key}) })
	assertPublicPostWriteCheck(t, rc, out, errs)
	want := readFile(t, fx.project)
	assertNamedRequestTable(t, want, "create_pr", map[string]any{"runs": []any{"deploy.yml", "ci.yml"}},
		"[repos.infra]", `repo = "github.com/acme/infra"`, "[repos.infra.requests.github]", `runs = ["deploy.yml", "ci.yml"]`)

	rc, out, errs = captureStd(t, func() int { return Main([]string{"yolo", "config", "unset", key}) })
	if rc != 0 || !strings.Contains(out, "Nothing was written.") {
		t.Fatalf("a second unset rc=%d stdout=%q stderr=%q", rc, out, errs)
	}
	if got := readFile(t, fx.project); got != want {
		t.Fatalf("a second unset wrote the project file:\n%s", got)
	}

	rc, out, errs = captureStd(t, func() int {
		return Main([]string{"yolo", "config", "unset", "repos.infra.requests.github.runs[0]", "--project"})
	})
	assertPublicPostWriteCheck(t, rc, out, errs)
	assertNamedRequestTable(t, readFile(t, fx.project), "deploy.yml", map[string]any{"runs": []any{"ci.yml"}},
		"[repos.infra]", `repo = "github.com/acme/infra"`, "[repos.infra.requests.github]")
}

// assertNamedRequestTable checks a file after an unset: the removed key is written nowhere, the
// github table under repos.infra parses to exactly want, and each line in kept is still a whole
// line of the file, byte for byte. The blank space the editor leaves where the removed line was is
// the editor's layout, and is not asserted here.
func assertNamedRequestTable(t *testing.T, text, removed string, want map[string]any, kept ...string) {
	t.Helper()
	if strings.Contains(text, removed) {
		t.Fatalf("the file still writes %s:\n%s", removed, text)
	}
	lines := strings.Split(text, "\n")
	for _, line := range kept {
		if !slices.Contains(lines, line) {
			t.Fatalf("the file lost or rewrote the line %q:\n%s", line, text)
		}
	}
	doc, err := configdoc.Parse([]byte(text), configdoc.TOML)
	if err != nil {
		t.Fatalf("the file no longer parses: %v\n%s", err, text)
	}
	value, _ := configValueAt(doc.Values, "repos", "infra", "requests", "github")
	table, _ := value.(*jsonx.OrderedMap)
	if table == nil {
		t.Fatalf("the file holds no [repos.infra.requests.github] table:\n%s", text)
	}
	got := map[string]any{}
	for _, key := range table.Keys() {
		got[key], _ = table.Get(key)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("[repos.infra.requests.github] holds %v, want %v:\n%s", got, want, text)
	}
}

// A list capability goes whole when the key names it, and the repository's other request stays.
func TestPublicConfigUnsetRemovesANamedRepositoryRequestList(t *testing.T) {
	fx := newNamedVerbFixture(t, namedRequestUnsetProject, requestReposAllow)
	userBefore, fragmentBefore := readFile(t, fx.userConfig), readFile(t, fx.fragment)

	rc, out, errs := captureStd(t, func() int {
		return Main([]string{"yolo", "config", "unset", "repos.infra.requests.github.runs"})
	})
	assertPublicPostWriteCheck(t, rc, out, errs)
	assertNamedRequestTable(t, readFile(t, fx.project), "runs", map[string]any{"create_pr": true},
		"[repos.infra]", `repo = "github.com/acme/infra"`, "[repos.infra.requests.github]", "create_pr = true")
	if readFile(t, fx.userConfig) != userBefore || readFile(t, fx.fragment) != fragmentBefore {
		t.Fatal("a project unset wrote the user config")
	}
}

// --local removes the line the workspace's local file holds, and leaves the project file alone.
func TestPublicConfigUnsetRemovesANamedRepositoryRequestFromTheLocalFile(t *testing.T) {
	fx := newNamedVerbFixture(t, namedRequestUnsetProject, requestReposAllow)
	local := filepath.Join(fx.workspace, paths.WorkspaceLocalConfigTOMLName)
	const localText = "[repos.infra.requests.github]\ncreate_issue = true\nruns = [\"local.yml\"]\n"
	if err := os.WriteFile(local, []byte(localText), 0o600); err != nil {
		t.Fatal(err)
	}

	rc, out, errs := captureStd(t, func() int {
		return Main([]string{"yolo", "config", "unset", "repos.infra.requests.github.runs", "--local"})
	})
	assertPublicPostWriteCheck(t, rc, out, errs)
	assertNamedRequestTable(t, readFile(t, local), "runs", map[string]any{"create_issue": true},
		"[repos.infra.requests.github]", "create_issue = true")
	if got := readFile(t, fx.project); got != namedRequestUnsetProject {
		t.Fatalf("unset --local wrote the project file:\n%s", got)
	}
}

// Every unset a named repository cannot take is refused with its next step, and writes nothing.
func TestPublicConfigUnsetOnANamedRepositoryRefusesWithoutWriting(t *testing.T) {
	fx := newNamedVerbFixture(t, namedRequestUnsetProject, requestReposAllow)
	userBefore, fragmentBefore := readFile(t, fx.userConfig), readFile(t, fx.fragment)

	for _, tc := range []struct {
		argv []string
		want []string
	}{
		// The repo line is the identity the retained requests are written for.
		{[]string{"yolo", "config", "unset", "repos.infra.repo"}, []string{
			"yolo config unset repos.infra.requests.github.create_pr",
			"yolo config unset repos.infra.requests.github.runs",
		}},
		{[]string{"yolo", "config", "unset", "repos.infra.requests.github.runz"}, []string{"runz", "create_pr", "runs"}},
		{[]string{"yolo", "config", "unset", "repos.infra.requests.nope.runs"}, []string{"nope", "github"}},
		{[]string{"yolo", "config", "unset", "repos.infra.requests.github.read"}, []string{"yolo allow github read"}},
		{[]string{"yolo", "config", "unset", "repos.ghost.requests.github.create_pr"}, []string{"[repos.ghost]", "infra"}},
		{[]string{"yolo", "config", "unset", `repos."in fra".requests.github.create_pr`}, []string{"is not a name"}},
		{[]string{"yolo", "config", "unset", "repos.infra.requests.github.runs[7]"}, []string{"holds 2 items"}},
		{[]string{"yolo", "config", "unset", "repos.infra.requests.github.create_pr[0]"}, []string{"is not a list"}},
		{[]string{"yolo", "config", "unset", "repos.infra.requests.github"}, nil},
		{[]string{"yolo", "config", "unset", "repos.infra.requests.github.create_pr", "--user"}, []string{"only a workspace config holds it"}},
		{[]string{"yolo", "config", "set", "repos.infra.requests.github.create_pr", "false"}, nil},
		{[]string{"yolo", "config", "add", "repos.infra.requests.github.runs", "nightly.yml"}, nil},
	} {
		rc, out, errs := captureStd(t, func() int { return Main(tc.argv) })
		if rc == 0 {
			t.Fatalf("%v accepted; stdout=%q stderr=%q", tc.argv, out, errs)
		}
		for _, want := range tc.want {
			if !strings.Contains(errs, want) {
				t.Fatalf("%v refusal lacks %q: %q", tc.argv, want, errs)
			}
		}
		if got := readFile(t, fx.project); got != namedRequestUnsetProject {
			t.Fatalf("%v was refused and still wrote the project file:\n%s", tc.argv, got)
		}
		if readFile(t, fx.userConfig) != userBefore || readFile(t, fx.fragment) != fragmentBefore {
			t.Fatalf("%v was refused and still wrote the user config", tc.argv)
		}
	}
}

// Named write capabilities retain declaration-owned types. Only the additive scoped
// read vocabulary is registered for the generic editor.
func TestTheSchemaTypesOnlyNewReadUnderANamedRepositoryBroker(t *testing.T) {
	sawAny := false
	for _, rule := range config.ReadableSchemaKeys() {
		parts := strings.Split(rule.Path, ".")
		if len(parts) < 4 || parts[0] != "repos" || parts[2] != "requests" {
			continue
		}
		if rule.Path == "repos.*.requests.read" || rule.Path == "repos.*.requests.*.read" {
			if rule.Type != config.SchemaTypeMixed || rule.Scope != config.SchemaScopeWorkspaceOnly {
				t.Fatalf("scoped read rule: %+v", rule)
			}
			continue
		}
		if rule.Path == "repos.*.requests.github.working_set" || rule.Path == "repos.*.requests.github.review_requested" || rule.Path == "repos.*.requests.github.all" {
			if rule.Type != config.SchemaTypeObject || rule.Scope != config.SchemaScopeWorkspaceOnly {
				t.Fatalf("github cell table rule: %+v", rule)
			}
			continue
		}
		if rule.Path == "repos.*.requests.github.working_set.*" || rule.Path == "repos.*.requests.github.review_requested.*" || rule.Path == "repos.*.requests.github.all.*" {
			if rule.Type != config.SchemaTypeMixed || rule.Scope != config.SchemaScopeWorkspaceOnly {
				t.Fatalf("github cell rule: %+v", rule)
			}
			continue
		}
		if len(parts) > 4 {
			t.Fatalf("the schema types %s; a named repository's write capabilities are typed by the broker's declaration", rule.Path)
		}
		if rule.Path == "repos.*.requests.*" {
			sawAny = rule.Type == config.SchemaTypeAny && rule.Scope == config.SchemaScopeWorkspaceOnly
		}
	}
	if !sawAny {
		t.Fatal("repos.*.requests.* is not the workspace-only any row the named unset reads")
	}
}

// With no repo line a name is the clone's remote of that name, so the repo line goes only when
// that remote is there to name the repository of the requests that stay.
func TestPublicConfigUnsetOfARepoLineNeedsARemoteForItsRequests(t *testing.T) {
	fx := newNamedVerbFixture(t, namedRequestUnsetProject, requestReposAllow)
	gitConfig := filepath.Join(fx.workspace, ".git", "config")
	if err := os.MkdirAll(filepath.Dir(gitConfig), 0o700); err != nil {
		t.Fatal(err)
	}
	writeRemote := func(name string) {
		t.Helper()
		text := "[remote \"" + name + "\"]\n\turl = https://github.com/acme/infra.git\n"
		if err := os.WriteFile(gitConfig, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	argv := []string{"yolo", "config", "unset", "repos.infra.repo"}

	writeRemote("origin")
	rc, out, errs := captureStd(t, func() int { return Main(argv) })
	if rc == 0 || !strings.Contains(errs, "no remote named infra") ||
		!strings.Contains(errs, "yolo config unset repos.infra.requests.github.runs") {
		t.Fatalf("unset of the repo line with no remote named infra: rc=%d stdout=%q stderr=%q", rc, out, errs)
	}
	if got := readFile(t, fx.project); got != namedRequestUnsetProject {
		t.Fatalf("a refused unset wrote the project file:\n%s", got)
	}

	writeRemote("infra")
	rc, out, errs = captureStd(t, func() int { return Main(argv) })
	assertPublicPostWriteCheck(t, rc, out, errs)
	got := readFile(t, fx.project)
	if strings.Contains(got, "repo =") || !strings.Contains(got, "create_pr = true") || !strings.Contains(got, "deploy.yml") {
		t.Fatalf("unset of the repo line with a remote named infra left:\n%s", got)
	}
}
