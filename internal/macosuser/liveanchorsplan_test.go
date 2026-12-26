package macosuser

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
)

func TestBuildRunPlanLiveAnchorsAndOwnership(t *testing.T) {
	for _, overlay := range []HomeOverlay{{}, {Dests: []string{".config/companion"}}, {Tree: "/prepared/overlay", Dests: []string{".local/share/companion"}}} {
		for _, kept := range []bool{false, true} {
			plan := BuildRunPlanWithStages(t.TempDir(), jsonx.NewOrderedMap(), nil, nil, "/staged/yolo", "", overlay, HostContext{}, jsonx.NewOrderedMap(), mockDarwin(), nil, JailDaemons{}, FloorStage{}, ProgramReadinessStage{}, PlanSession{ID: "0123456789abcdef", LaunchID: "L-anchors", KeeperOwnedLiveDirs: kept})
			if !slices.Contains(plan.HomeReadonly.Paths, filepath.Join(plan.RunAs.Homes.Home, ".yolo/bin/live")) {
				t.Fatalf("no live link deny: %+v", plan.HomeReadonly)
			}
			for _, dest := range append([]string{".yolo/bin/live"}, overlay.Dests...) {
				path := filepath.Join(plan.RunAs.Homes.Home, dest)
				if !slices.Contains(plan.HomeReadonly.Paths, path) || !strings.Contains(sbplForm(t, plan.Seatbelt, "home-content-write-deny"), `(subpath "`+path+`")`) {
					t.Fatalf("no readonly destination %s", path)
				}
				if !slices.Contains(plan.HomeReadonly.Anchors, filepath.Join(plan.RunAs.Homes.Home, strings.Split(dest, "/")[0])) {
					t.Fatalf("no anchor for %s: %v", path, plan.HomeReadonly.Anchors)
				}
			}
			if kept != (len(plan.LiveDirsRemoveCommands) == 0) {
				t.Fatalf("keeper-owned=%v cleanup=%v", kept, plan.LiveDirsRemoveCommands)
			}
			for _, pair := range []struct{ env, dir string }{{"YOLO_DARWIN_LIVE_PROGRAMS_DIR", StagedLiveProgramsDir(plan.Cname, "L-anchors", "")}, {"YOLO_DARWIN_LIVE_FILES_DIR", StagedLiveFilesDir(plan.Cname, "L-anchors", "")}} {
				if !strings.Contains(plan.EnvFileContent, pair.env+"="+pair.dir) && !strings.Contains(strings.Join(plan.BootstrapArgv, " "), pair.env+"="+pair.dir) {
					t.Errorf("missing %s=%s", pair.env, pair.dir)
				}
				for _, clause := range strings.Split(plan.Seatbelt, "(allow file-write")[1:] {
					// Stop at the allow form's closing parenthesis, including its nested predicates.
					depth, end := 1, 0
					for i, ch := range clause {
						if ch == '(' {
							depth++
						}
						if ch == ')' {
							depth--
						}
						if depth == 0 {
							end = i + 1
							break
						}
					}
					if end == 0 {
						t.Fatal("unterminated write allow")
					}
					if strings.Contains(clause[:end], StagingRoot()) || strings.Contains(clause[:end], pair.dir) {
						t.Fatalf("live anchor writable: %s", clause[:end])
					}
				}
				if !strings.Contains(plan.Seatbelt, `(subpath "`+pair.dir+`")`) {
					t.Fatal("live anchor has no read grant")
				}
				if !strings.HasPrefix(pair.dir, StagingRoot()+string(filepath.Separator)) {
					t.Fatal(pair.dir)
				}
			}
		}
	}
}
