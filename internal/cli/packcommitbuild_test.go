package cli

// packcommitbuild_test.go pins PKC-D3 and PKC-D5 end to end, through `yolo pack build` on a git pack:
// the pack's commit keys its build (a new commit misses, a repeat hits), and each build's jail is
// handed the line that exports THAT commit. A file:// pack has no commit, so the test uses git+file.

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/hostfloor/floortest"
)

func TestPackBuildKeysItsCacheOnTheGitPackCommit(t *testing.T) {
	const build = `printf '#!/bin/sh\necho x-%s\n' "$(cat VERSION)" > x`
	repo := gitPackRepoWith(t, map[string]string{
		"pack.json": `{"name":"gp","contributes":[{"kind":"program","bin":"x","via":"pack",` +
			`"from":"tools/x","build":"` + strings.ReplaceAll(strings.ReplaceAll(build, `\`, `\\`), `"`, `\"`) +
			`","run":"x"}]}`,
		"tools/x/VERSION": "1\n",
	})
	home := floortest.ResolvedTemp(t)
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("YOLO_VERSION", "")
	t.Setenv("YOLO_SETUP", "podman-self")
	t.Setenv("YOLO_PACK_ROOT", "")
	t.Chdir(floortest.ResolvedTemp(t))
	previousProbe := probeForkBuildContainer
	probeForkBuildContainer = func(context.Context, string, string, time.Duration) (bool, bool) { return false, true }
	t.Cleanup(func() { probeForkBuildContainer = previousProbe })
	writeFile(t, filepath.Join(home, ".config", "yolo-jail", "config.jsonc"),
		`{"packs":[{"source":"git+file://`+repo+`?ref=main","name":"gp"}]}`)
	stubDeclaredBins(t)
	installGitPack(t)

	var argvs [][]string
	withFakeCaptureJail(t, func(o run.Options) int {
		argvs = append(argvs, o.Args)
		return fakePackBuildJail(t, new(int), 0)(o)
	})
	commitA := gitCmd(t, repo, "rev-parse", "HEAD")

	if rc, out, errw := packBuildRun(t, "gp"); rc != 0 || len(argvs) != 1 {
		t.Fatalf("build at A: rc %d, %d jail runs\nout:\n%s\nerr:\n%s", rc, len(argvs), out, errw)
	}
	if rc, out, errw := packBuildRun(t, "gp"); rc != 0 || len(argvs) != 1 || !strings.Contains(out, "up to date") {
		t.Fatalf("repeat at A: rc %d, %d jail runs, want a cache hit\nout:\n%s\nerr:\n%s", rc, len(argvs), out, errw)
	}

	// Commit B changes nothing the build reads (the from tree is unchanged): only the commit moves.
	writeFile(t, filepath.Join(repo, "NOTES"), "a new commit\n")
	gitCmd(t, repo, "add", "-A")
	gitCmd(t, repo, "commit", "-qm", "B")
	commitB := gitCmd(t, repo, "rev-parse", "HEAD")
	if commitA == commitB {
		t.Fatal("commit B did not advance the repo")
	}
	installGitPack(t)
	if rc, out, errw := packBuildRun(t, "gp"); rc != 0 || len(argvs) != 2 || strings.Contains(out, "up to date") {
		t.Fatalf("build at B: rc %d, %d jail runs, want a miss and a rebuild\nout:\n%s\nerr:\n%s", rc, len(argvs), out, errw)
	}
	if rc, out, errw := packBuildRun(t, "gp"); rc != 0 || len(argvs) != 2 || !strings.Contains(out, "up to date") {
		t.Fatalf("repeat at B: rc %d, %d jail runs, want a cache hit\nout:\n%s\nerr:\n%s", rc, len(argvs), out, errw)
	}

	// Each build's jail was handed the export of its own commit, and no other.
	for i, want := range []string{commitA, commitB} {
		line := strings.Join(argvs[i], "\n")
		if !strings.Contains(line, "export YOLO_PACK_COMMIT="+want) {
			t.Errorf("build %d lacks export of its commit %s:\n%s", i, want, line)
		}
	}
}
