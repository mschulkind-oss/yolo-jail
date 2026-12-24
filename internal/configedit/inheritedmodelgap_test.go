package configedit

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// A model a parent provider defines without authored price facts is one gap, and the warning
// names the parent and its declaration: a child that inherits the model is not where the fix goes.
func TestInheritedModelGapWarningNamesTheDefiningProvider(t *testing.T) {
	home, workspace := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("YOLO_VERSION", "")
	t.Setenv("YOLO_WORKSPACE", "")
	t.Setenv("YOLO_HOST_DIR", "")

	userPath := filepath.Join(home, ".config", "yolo-jail", "config.toml")
	writeEditFixture(t, userPath, "packs = [\"git\", \"claude\", \"bedrock\"]\n\n"+
		"[active_provider]\ndefault = \"bedrock-key\"\n")
	writeEditFixture(t, filepath.Join(home, ".config", "yolo-jail", "config.d", "work.toml"), "[providers.bedrock.models.\"global.anthropic.claude-haiku-5-5\"]\n"+
		"name = \"Haiku 5.5\"\ncontext = 1000000\n\n"+
		"[providers.bedrock-key]\ninherits = \"bedrock\"\n")
	projectPath := filepath.Join(workspace, paths.WorkspaceConfigTOMLName)
	writeEditFixture(t, projectPath, "[machine.resources]\ncpus = 2\n")

	userCfg, userSrc, err := config.UserScopeConfigWithSources(false, func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	wsCfg, wsSrc, err := config.LoadWorkspaceConfigWithSources(workspace, false, func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	merged, _ := config.MergeConfigWithSources(userCfg, userSrc, wsCfg, wsSrc)
	selection, _, packErr := config.UserScopeSelectedPackResolution()
	if packErr != nil {
		t.Fatal(packErr)
	}
	warnings, err := config.ReadableModelGapWarnings(merged, userCfg, wsCfg, userSrc, wsSrc, selection.Packs())
	if err != nil {
		t.Fatal(err)
	}
	var gap string
	for _, w := range warnings {
		if strings.Contains(w, "claude-haiku-5-5") && strings.Contains(w, "no authored price facts") {
			gap = w
		}
	}
	if gap == "" {
		t.Fatalf("no price warning for the inherited model: %q", warnings)
	}
	if !strings.HasPrefix(gap, "~/.config/yolo-jail/config.d/work.toml:1:1: provider bedrock model \"global.anthropic.claude-haiku-5-5\"") {
		t.Fatalf("warning does not name the defining provider at its file:line: %q", gap)
	}
	if strings.Contains(gap, "bedrock-key") {
		t.Fatalf("warning blames the inheriting child provider: %q", gap)
	}
}
