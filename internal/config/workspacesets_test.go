package config

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

func workspaceSetsFixture(t *testing.T, user, project string) (ws string) {
	t.Helper()
	home := t.TempDir()
	ws = t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("YOLO_VERSION", "")
	write(t, filepath.Join(home, ".config", "yolo-jail", paths.UserConfigTOMLName), user)
	write(t, filepath.Join(ws, paths.WorkspaceConfigTOMLName), project)
	return ws
}

func TestWorkspaceSetsProjectScopeIsRefusedNamingYoloRequest(t *testing.T) {
	ws := workspaceSetsFixture(t, "", "[workspace_sets.work]\nworkspaces = ['/a']\n")
	_, err := LoadConfig(ws, true, nil)
	if err == nil || !strings.Contains(err.Error(), "user-scope only") || !strings.Contains(err.Error(), "yolo request") {
		t.Fatalf("LoadConfig error = %v, want a user-scope refusal naming `yolo request`", err)
	}
}

func TestWorkspaceSetsUserScopeValidates(t *testing.T) {
	ws := workspaceSetsFixture(t, "[workspace_sets.work]\nworkspaces = ['/a', '/b']\n", "")
	if _, err := LoadConfig(ws, true, nil); err != nil {
		t.Fatalf("a well-formed user-scope workspace_sets refused: %v", err)
	}
}

func TestWorkspaceSetsValidatorRefusesProjectScopeNamingYoloRequest(t *testing.T) {
	ws := t.TempDir()
	t.Setenv("YOLO_VERSION", "")
	write(t, filepath.Join(ws, WorkspaceConfigName), `{"workspace_sets": {"work": {"workspaces": ["/a"]}}}`)
	var errs []string
	validateWorkspaceSets(decode(t, `{}`), ws, &errs)
	joined := strings.Join(errs, "\n")
	if !strings.Contains(joined, "user-scope only") || !strings.Contains(joined, "yolo request") {
		t.Errorf("errors = %v, want a user-scope refusal naming `yolo request`", errs)
	}
}

func TestWorkspaceSetsShapeProblems(t *testing.T) {
	for name, tc := range map[string]struct{ cfg, want string }{
		"relative member": {`{"workspace_sets": {"work": {"workspaces": ["rel"]}}}`, "absolute path"},
		"unknown field":   {`{"workspace_sets": {"work": {"members": ["/a"]}}}`, "unknown field"},
		"not a table":     {`{"workspace_sets": ["/a"]}`, "expected a table"},
		"missing list":    {`{"workspace_sets": {"work": {}}}`, "missing `workspaces`"},
		"slash in name":   {`{"workspace_sets": {"a/b": {"workspaces": ["/a"]}}}`, "plain name"},
	} {
		var errs []string
		validateWorkspaceSets(decode(t, tc.cfg), t.TempDir(), &errs)
		if !strings.Contains(strings.Join(errs, "\n"), tc.want) {
			t.Errorf("%s: errors = %v, want one containing %q", name, errs, tc.want)
		}
	}
	var errs []string
	validateWorkspaceSets(decode(t, `{"workspace_sets": {"work": {"workspaces": ["/a", "/b"]}}}`), t.TempDir(), &errs)
	if len(errs) != 0 {
		t.Errorf("a well-formed set drew errors: %v", errs)
	}
}
