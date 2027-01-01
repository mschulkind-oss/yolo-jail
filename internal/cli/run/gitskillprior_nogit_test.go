package run

import (
	"fmt"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/jailcontent"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
)

// TestReadPassPlanReachesWriterWithoutGit drives the production staging entry points for a
// sourced-skill launch and checks what the fresh writer receives. The read pass and the write both
// go through the skillPayloadResolver seam, so no Git runs here and the test holds in a lane with
// the Git shim active. The writer refuses on purpose, so the launch stops before any payload is
// staged: only the Prior it was handed is under test.
//   - macos-user: stageRunPacks -> prepareFreshSkillPayloads.
//   - container: resolveRunPacks -> materializeRunPacks -> prepareFreshSkillPayloads.
//
// Each path must hand the read pass's plan to the writer. Dropping it anywhere fails the test.
func TestReadPassPlanReachesWriterWithoutGit(t *testing.T) {
	home := packHome(t)
	dir := t.TempDir()
	source := "git+file:///nonexistent/fixture.git//skills/chosen?ref=main"
	writePack(t, dir, fmt.Sprintf(`{"contributes":[{"kind":"skills","source":%q,"as":"probe"},{"kind":"skills","agent":"fixture","into":".fixture/skills"}]}`, source))
	writeUserPacks(t, home, fmt.Sprintf(`[{"source":%q,"name":"selected"}]`, "file://"+dir))

	for _, rt := range []string{"macos-user", "container"} {
		t.Run(rt, func(t *testing.T) {
			plan := &packsrc.SkillPayloadPlan{}
			var readCalls int
			var priors [][]packsrc.SkillPayloadResult
			o := &Options{Workspace: t.TempDir()}
			o.skillPayloadResolver = func(packs []*packload.Pack, store *packsrc.Store, opts packsrc.SkillResolveOptions, write bool) []packsrc.SkillPayloadResult {
				if !write {
					readCalls++
					return []packsrc.SkillPayloadResult{{Repo: "fixture.git", Ref: "main", Commit: "1111111111111111111111111111111111111111", State: packsrc.SkillReady, Plan: plan}}
				}
				priors = append(priors, opts.Prior)
				return []packsrc.SkillPayloadResult{{Repo: "fixture.git", Ref: "main", State: packsrc.SkillRefused, Reason: "test writer stops here"}}
			}
			cname := "yolo-test-nogit-" + rt
			var staged stagedPacks
			var ok bool
			if rt == "macos-user" {
				staged, ok = o.stageRunPacks(cname)
			} else {
				staged, ok = o.resolveRunPacks(cname)
				if ok {
					staged, ok = o.materializeRunPacks(cname, staged)
				}
			}
			if !ok {
				t.Fatal("staging refused")
			}
			t.Cleanup(func() {
				jailcontent.SetPackSkillDirs(nil)
				jailcontent.SetPackSkillTargets(nil)
				discardPackTree(cname, staged.root)
			})
			if readCalls == 0 {
				t.Fatal("the read pass did not resolve the sourced skill")
			}
			if len(staged.skillRead) != 1 || staged.skillRead[0].Plan != plan {
				t.Fatalf("staging dropped the read pass result: %+v", staged.skillRead)
			}
			if o.prepareFreshSkillPayloads(cname, rt, staged) {
				t.Fatal("the writer was expected to refuse so the launch stops before staging")
			}
			if len(priors) != 1 || len(priors[0]) != 1 || priors[0][0].Plan != plan {
				t.Fatalf("writer did not receive the read pass plan: %+v", priors)
			}
		})
	}
}
