package config

// workspacesets.go is the `workspace_sets` key (docs/design/unified-workspace-home-plan.md
// UHP-D32, docs/design/unified-workspace-home.md §11): a named set of workspaces whose session
// children are joined in one store under yolo's data directory. The join is one-way and the
// user opts into it, so the key is USER SCOPE ONLY: a project config that wants membership
// asks with `yolo request`, and only the user's own config grants it.
//
//	[workspace_sets.work]
//	workspaces = ["/home/me/code/api", "/home/me/code/web"]

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

const workspaceSetsKey = "workspace_sets"

// workspaceSetFieldWorkspaces is the one field a set carries.
const workspaceSetFieldWorkspaces = "workspaces"

// validateWorkspaceSets shape-checks the user's `workspace_sets` and refuses a project-scope
// spelling, naming `yolo request`.
func validateWorkspaceSets(config *jsonx.OrderedMap, workspace string, errs *[]string, edit ...*editValidationContext) {
	if v, present := config.Get(workspaceSetsKey); present && v != nil {
		for _, prob := range workspaceSetsProblems(v) {
			add(errs, "config."+workspaceSetsKey+prob)
		}
	}
	wsCfg, err := loadValidationWorkspaceConfig(workspace, edit...)
	if err != nil || wsCfg == nil {
		return
	}
	if wsValue, atWorkspace := wsCfg.Get(workspaceSetsKey); atWorkspace && wsValue != nil && WorkspaceUserScopeOnlyKey(workspaceSetsKey) {
		add(errs, "config."+workspaceSetsKey+": "+workspaceSetsProjectRefusal("--project"))
	}
}

// workspaceSetsProjectRefusal is what a project config naming `workspace_sets` is told: a set is
// the user's, and a project's way to ask for membership is `yolo request`.
func workspaceSetsProjectRefusal(unsetFlag string) string {
	return "only your own config can set workspace_sets. A set joins the session history of every " +
		"workspace in it into one store, and only you may choose that, so a project cannot grant membership.\n" +
		"To ask for membership, run:\n" +
		"    yolo request\n" +
		"Then remove it from this file with:\n" +
		"    yolo config unset workspace_sets " + unsetFlag + "\n" +
		"Your own sets live in " + paths.UserConfigDisplayPath() + "."
}

// workspaceSetsProblems returns the shape problems of a `workspace_sets` value, each starting
// with the path below the key (".<name>.workspaces[0]: ...").
func workspaceSetsProblems(v any) []string {
	table, ok := v.(*jsonx.OrderedMap)
	if !ok {
		return []string{": expected a table of set name -> { workspaces = [absolute paths] }, such as " +
			"`[workspace_sets.work]` with `workspaces = [\"/home/me/code/api\"]`"}
	}
	var out []string
	names := append([]string(nil), table.Keys()...)
	sort.Strings(names)
	for _, name := range names {
		at := "." + name
		if strings.TrimSpace(name) == "" || strings.ContainsAny(name, "/\\") || name == "." || name == ".." {
			out = append(out, at+": a set name is a plain name, as it names the store directory under yolo's data directory")
			continue
		}
		val, _ := table.Get(name)
		set, ok := val.(*jsonx.OrderedMap)
		if !ok {
			out = append(out, at+": expected a table with `workspaces = [absolute paths]`")
			continue
		}
		for _, k := range set.Keys() {
			if k != workspaceSetFieldWorkspaces {
				out = append(out, fmt.Sprintf("%s.%s: unknown field; a set has only `workspaces`", at, k))
			}
		}
		wv, present := set.Get(workspaceSetFieldWorkspaces)
		if !present {
			out = append(out, at+": missing `workspaces`, the list of absolute workspace paths in the set")
			continue
		}
		list, ok := wv.([]any)
		if !ok {
			out = append(out, at+".workspaces: expected a list of absolute paths")
			continue
		}
		for i, item := range list {
			p, ok := item.(string)
			if !ok || !filepath.IsAbs(p) {
				out = append(out, fmt.Sprintf("%s.workspaces[%d]: expected an absolute path (got %s)", at, i, pyReprValue(item)))
			}
		}
	}
	return out
}

// WorkspaceSetFor returns the name of the first set (in name order) of the user's `workspace_sets`
// whose `workspaces` list names workspace, or false when none does. Paths are compared cleaned.
// cfg is the USER-scope config: a project config never grants membership (UHP-D32).
func WorkspaceSetFor(cfg *jsonx.OrderedMap, workspace string) (string, bool) {
	v, ok := cfg.Get(workspaceSetsKey)
	if !ok {
		return "", false
	}
	table, ok := v.(*jsonx.OrderedMap)
	if !ok {
		return "", false
	}
	want := filepath.Clean(workspace)
	names := append([]string(nil), table.Keys()...)
	sort.Strings(names)
	for _, name := range names {
		if len(workspaceSetsProblems(singleSet(table, name))) > 0 {
			continue
		}
		val, _ := table.Get(name)
		set, _ := val.(*jsonx.OrderedMap)
		wv, _ := set.Get(workspaceSetFieldWorkspaces)
		list, _ := wv.([]any)
		for _, item := range list {
			if p, ok := item.(string); ok && filepath.Clean(p) == want {
				return name, true
			}
		}
	}
	return "", false
}

// singleSet is a table holding only set name, so a malformed sibling never hides a good set.
func singleSet(table *jsonx.OrderedMap, name string) *jsonx.OrderedMap {
	one := jsonx.NewOrderedMap()
	v, _ := table.Get(name)
	one.Set(name, v)
	return one
}
