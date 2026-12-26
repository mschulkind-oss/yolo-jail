package cli

// packcommitupgrade_test.go pins PKC-D3 and PKC-D5 through `yolo pack upgrade` by configured name:
// a git pack advancing from commit A to commit B with its program's `from` tree unchanged rebuilds
// the program at B, handing that build B's commit, and a repeat at each commit is a cache hit.

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/capture"
	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
	"github.com/mschulkind-oss/yolo-jail/internal/testsupport"
)

func TestPackUpgradeKeysItsBuildOnTheGitPackCommit(t *testing.T) {
	repo := upgradeGitPackRepo(t, "v1")
	addBuiltProgramToGitPack(t, repo)
	upgradeHome(t, `{"source":"git+file://`+repo+`//tillr?ref=main","name":"gp"}`)

	var commits []string
	runner := upgradeRunnerFor(t, &commits)
	var packCommits []string
	built := runner.buildForkFn
	runner.buildForkFn = func(b forkBuild, mode buildMode, out, errw io.Writer, color bool) (*capture.Entry, error) {
		packCommits = append(packCommits, b.Fork.PackCommit)
		entry, err := built(b, mode, out, errw, color)
		if err != nil {
			return nil, err
		}
		// The production build writes the receipt the cache keys on (packtreeprebuilt.go): without
		// it a repeat at the same commit would find no build and rebuild.
		receipt := entrypoint.BuildReceipt{
			Bin: b.Fork.Bin, Source: b.buildSource(), Key: entry.Key, Digest: capture.DigestHash(entry.Digest),
			Path: entry.Root, Platform: b.Platform, Revision: b.Commit, Recipe: b.recipe(),
			Act: entrypoint.ReceiptActRecord, Time: time.Now(),
		}
		if err := entrypoint.AppendReceiptLine(capture.ReceiptsPath(entry.Root), receipt.Line()); err != nil {
			return nil, err
		}
		return entry, nil
	}

	// upgrade runs `yolo pack upgrade gp` and returns the tillr-tool program's detail.
	upgrade := func(step string) string {
		t.Helper()
		resp := runner.upgrade(context.Background(), packUpgradeRequest{Packs: []string{"gp"}})
		if resp.ExitCode != 0 {
			t.Fatalf("%s: exit=%d err=%q results=%+v", step, resp.ExitCode, resp.Error, resp.Results)
		}
		for _, r := range resp.Results {
			if r.Bin == "tillr-tool" && r.Action == "upgraded" {
				return r.Detail
			}
		}
		t.Fatalf("%s: no upgraded tillr-tool result in %+v", step, resp.Results)
		return ""
	}

	commitA := gitCmd(t, repo, "rev-parse", "HEAD")
	if detail := upgrade("build at A"); detail != "built sealed" || len(packCommits) != 1 {
		t.Fatalf("build at A: detail %q, %d builds, want one sealed build", detail, len(packCommits))
	}
	if detail := upgrade("repeat at A"); detail != "capture cache hit" || len(packCommits) != 1 {
		t.Fatalf("repeat at A: detail %q, %d builds, want a cache hit", detail, len(packCommits))
	}

	// Commit B moves only the skill; the program's from tree (tillr/src) is unchanged.
	moveGitPackRepo(t, repo, "v2", "")
	commitB := gitCmd(t, repo, "rev-parse", "HEAD")
	if commitA == commitB {
		t.Fatal("commit B did not advance the repo")
	}
	if detail := upgrade("build at B"); detail != "built sealed" || len(packCommits) != 2 {
		t.Fatalf("build at B: detail %q, %d builds, want a miss and a rebuild", detail, len(packCommits))
	}
	if detail := upgrade("repeat at B"); detail != "capture cache hit" || len(packCommits) != 2 {
		t.Fatalf("repeat at B: detail %q, %d builds, want a cache hit", detail, len(packCommits))
	}

	if packCommits[0] != commitA || packCommits[1] != commitB {
		t.Fatalf("builds were handed pack commits %q, want [%s %s]", packCommits, commitA, commitB)
	}
}

// addBuiltProgramToGitPack is addProgramToGitPack with a `build` command. PKC-D4 folds the pack
// commit into the recipe only for a built program, so the cache key moves with the commit only
// when the program declares a build; a program without one keys on its `from` tree alone.
func addBuiltProgramToGitPack(t *testing.T, repo string) {
	t.Helper()
	dir := filepath.Join(repo, "tillr")
	if err := os.MkdirAll(filepath.Join(dir, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "src", "tool"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := "name = \"tillr\"\n\n[[program]]\nbin = \"tillr-tool\"\nvia = \"pack\"\nfrom = \"src\"\nbuild = \"true\"\nrun = \"tool\"\n"
	if err := os.WriteFile(filepath.Join(dir, "pack.toml"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "-A"}, {"commit", "-qm", "built program"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = append(testsupport.HermeticGitEnv(packsrc.CleanGitEnv(os.Environ())), "GIT_AUTHOR_NAME=t",
			"GIT_AUTHOR_EMAIL=t@e", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@e")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
}
