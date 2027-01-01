package run

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/jailcontent"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
)

// TestFreshSkillWriterReusesReadPassPlanOnProductionPaths drives the read pass
// (stagePacksWithMode) into prepareFreshSkillPayloads for the container and macos-user runtimes.
// Once the shared record exists the read pass holds a validated plan, and the writer must receive
// it as Prior; with no record yet there is nothing to reuse.
func TestFreshSkillWriterReusesReadPassPlanOnProductionPaths(t *testing.T) {
	home := packHome(t)
	repo := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = append(packsrc.CleanGitEnv(os.Environ()), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1", "GIT_AUTHOR_NAME=Fixture", "GIT_AUTHOR_EMAIL=fixture@example.invalid", "GIT_COMMITTER_NAME=Fixture", "GIT_COMMITTER_EMAIL=fixture@example.invalid")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git: %v %s", err, out)
		}
	}
	git("init", "-b", "main")
	file := filepath.Join(repo, "skills/chosen/SKILL.md")
	if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("---\nname: chosen\n---\nchosen\n"), 0644); err != nil {
		t.Fatal(err)
	}
	git("add", "--all")
	git("-c", "commit.gpgsign=false", "commit", "-m", "fixture")
	dir := t.TempDir()
	source := "git+file://" + repo + "//skills/chosen?ref=main"
	writePack(t, dir, fmt.Sprintf(`{"contributes":[{"kind":"skills","source":%q,"as":"probe"},{"kind":"skills","agent":"fixture","into":".fixture/skills"}]}`, source))
	writeUserPacks(t, home, fmt.Sprintf(`[{"source":%q,"name":"selected"}]`, "file://"+dir))

	for _, rt := range []string{"container", "macos-user"} {
		t.Run(rt, func(t *testing.T) {
			var report bytes.Buffer
			var priors [][]packsrc.SkillPayloadResult
			o := &Options{Workspace: t.TempDir(), Stderr: &report, Stdout: &report}
			o.skillPayloadResolver = func(packs []*packload.Pack, store *packsrc.Store, opts packsrc.SkillResolveOptions, write bool) []packsrc.SkillPayloadResult {
				if write {
					priors = append(priors, opts.Prior)
				}
				return packload.ResolveSelectedSkillPayloads(packs, store, opts, write)
			}
			launch := func(cname string) stagedPacks {
				t.Helper()
				var read []packsrc.SkillPayloadResult
				root, packs, briefings, _, _, err := o.stagePacksWithMode(cname, true, &read)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() {
					jailcontent.SetPackSkillDirs(nil)
					jailcontent.SetPackSkillTargets(nil)
					discardPackTree(cname, root)
				})
				return stagedPacks{root: root, packs: packs, briefings: briefings, skillRead: read}
			}

			// A launch that already has the record still hands the writer the read pass's plan.
			first := launch("yolo-test-prior-first-" + rt)
			if !o.prepareFreshSkillPayloads("yolo-test-prior-first-"+rt, rt, first) {
				t.Fatal(report.String())
			}

			second := launch("yolo-test-prior-second-" + rt)
			if len(second.skillRead) != 1 || second.skillRead[0].Plan == nil {
				t.Fatalf("read pass did not hold a validated plan: %+v", second.skillRead)
			}
			before := len(priors)
			if !o.prepareFreshSkillPayloads("yolo-test-prior-second-"+rt, rt, second) {
				t.Fatal(report.String())
			}
			if len(priors) != before+1 || len(priors[before]) != 1 || priors[before][0].Plan != second.skillRead[0].Plan {
				t.Fatalf("writer did not receive the read pass plan: %+v", priors)
			}
		})
	}
}
