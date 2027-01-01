package run

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// TestRefreshJailBriefingsSkipsRestagingWhenUnchanged is the production call: a second entry with
// nothing changed must not restage the skills tree. The record file (the gate's, in the jail's
// staging dir) keeps its inode on a match; a rebuild renames a new one over it.
func TestRefreshJailBriefingsSkipsRestagingWhenUnchanged(t *testing.T) {
	home, workspace := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	emptyLoopholeDirs(t)
	o := goldenOptions(workspace, home)
	packs := claudePackFixture(t)
	const cname = "yolo-ws-stagegate"
	agentsPath := filepath.Join(paths.AgentsDir(), cname)
	wsState := filepath.Join(workspace, ".yolo", "home")
	if err := os.MkdirAll(agentsPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(wsState, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := newConfig("agents", []any{"claude"}, "security", newConfig("blocked_tools", []any{}))
	in := &assembleInput{
		cfg: cfg, rt: "container", cname: cname, packs: packs,
		agentsPath: agentsPath, wsState: wsState,
		miseStore: "/mise-store", yoloVersion: "test", mountTargets: map[string]struct{}{},
	}
	o.assembleRunCmd(in)
	if in.assemblyErr != nil {
		t.Fatalf("assembleRunCmd: %v", in.assemblyErr)
	}
	staged := stagedPacks{packs: packs}
	facts := o.mechanicsFactSheet(cname, cfg, "container", staged, storePackagesPlan{}, nil)
	refresh := func() string {
		t.Helper()
		staging, err := o.refreshJailBriefings(cname, cfg, "container", staged,
			appliedIOPriority("container", o.IsMacOS, cfgMap(cfg, "resources")), facts)
		if err != nil {
			t.Fatalf("refreshJailBriefings: %v", err)
		}
		return staging
	}
	staging := refresh()
	recordPath := filepath.Join(staging, ".staging-gate.json")
	before, err := os.Stat(recordPath)
	if err != nil {
		t.Fatalf("first refresh wrote no staging record: %v", err)
	}
	if again := refresh(); again != staging {
		t.Fatalf("second refresh staged at %q, first at %q", again, staging)
	}
	after, err := os.Stat(recordPath)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(before, after) {
		t.Error("an unchanged relaunch restaged the skills tree")
	}
}
