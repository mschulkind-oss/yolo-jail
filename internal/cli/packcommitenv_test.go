package cli

// packcommitenv_test.go pins PKC-D3 and PKC-D5: YOLO_PACK_COMMIT reaches a fetched pack-tree build's
// script exactly when the pack has a resolved commit, stays absent otherwise, keys batched Go builds,
// and falls back to singleton builds for an expanding -ldflags reference.

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/macosuser"
)

const packCommitSHA = "0123456789abcdef0123456789abcdef01234567"

// The placement script exports the commit inside its braces before the build, and is byte-for-byte
// the commit-less script when there is none.
func TestThePlacementScriptExportsThePackCommitOnlyWhenSet(t *testing.T) {
	without := packTreePlacementScript("board", "dist/board", "make", "")
	if strings.Contains(without, "YOLO_PACK_COMMIT") {
		t.Fatalf("a commit-less placement script names YOLO_PACK_COMMIT: %s", without)
	}
	with := packTreePlacementScript("board", "dist/board", "make", packCommitSHA)
	want := "{\nexport YOLO_PACK_COMMIT=" + packCommitSHA + "\nmake\n}"
	if !strings.Contains(with, want) {
		t.Fatalf("placement script lacks the export before the build:\n%s", with)
	}
	if with != strings.Replace(without, "{\nmake\n}", want, 1) {
		t.Fatalf("the commit changes more than the export line:\n%s", with)
	}
}

// Delivery through the build lines: the container build jail's argv and the child process's argv
// carry the export when the fork has a commit, and the fork's line is unchanged when it has none.
func TestThePackCommitReachesContainerAndChildBuildLines(t *testing.T) {
	f, digest := packTreeBuildFixture(t, "make")
	f.PackCommit = packCommitSHA
	b := forkBuild{Fork: f, Commit: digest, Platform: "linux/amd64"}
	export := "export YOLO_PACK_COMMIT=" + packCommitSHA

	jail := forkBuildJailArgv(b.buildLineFor(""), "test-id")
	if !strings.Contains(jail[len(jail)-1], export+"\nmake") {
		t.Errorf("container build argv lacks the export before the build: %q", jail[len(jail)-1])
	}
	child := forkBuildChildArgv("/s", b, false, "")
	if !strings.Contains(child[len(child)-1], export+"\nmake") {
		t.Errorf("child build argv lacks the export before the build: %q", child[len(child)-1])
	}

	f.PackCommit = ""
	bare := forkBuild{Fork: f, Commit: digest, Platform: "linux/amd64"}
	if line := bare.buildLineFor(""); strings.Contains(line, "YOLO_PACK_COMMIT") {
		t.Errorf("a commit-less pack-tree build names YOLO_PACK_COMMIT: %s", line)
	}
}

// The macos-user build line carries the export, and a commit-less one names no YOLO_PACK_COMMIT.
func TestThePackCommitReachesTheMacosUserBuildLine(t *testing.T) {
	f, digest := packTreeBuildFixture(t, "make")
	f.PackCommit = packCommitSHA
	b := forkBuild{Fork: f, Commit: digest, Platform: "darwin/arm64"}
	if line := b.buildLineFor("macos-user"); !strings.Contains(line, "export YOLO_PACK_COMMIT="+packCommitSHA) {
		t.Errorf("macos-user build line lacks the export: %s", line)
	}

	f.PackCommit = ""
	bare := forkBuild{Fork: f, Commit: digest, Platform: "darwin/arm64"}
	line := bare.buildLineFor("macos-user")
	if strings.Contains(line, "YOLO_PACK_COMMIT") {
		t.Errorf("a commit-less macos-user build line names YOLO_PACK_COMMIT: %s", line)
	}
	// The darwin plan of a commit-less build: the sealed env carries no commit (the host's
	// YOLO_PACK_COMMIT never crosses), and the driver's argv and env file name none.
	env := jsonx.NewOrderedMap()
	env.Set("TERM", "xterm-256color")
	plan := macosuser.BuildForkBuildPlan(macosuser.ForkBuildOptions{
		CaptureOptions: macosuser.CaptureOptions{Bin: "x", Config: jsonx.NewOrderedMap(), SelfExe: "/opt/yolo-jail/bin/yolo",
			HostPackRoot: "/Users/admin/.local/share/yolo-jail/packs-staged", SandboxEnv: env, HostUser: "admin",
			Darwin: &macosuser.Darwin{PathPrefix: []string{"/nix/store/abc-profile/bin"}, Env: jsonx.NewOrderedMap(),
				ProfilePath: "/nix/store/abc-profile", System: "aarch64-darwin"}},
		BuildID: b.id(), Build: line, Source: "/Users/admin/src", RepoRoot: "/Users/admin/code/yolo-jail",
		Toolchain: "yolo test",
	})
	if argv := strings.Join(plan.DriverArgv, " "); strings.Contains(argv, "YOLO_PACK_COMMIT") {
		t.Errorf("a commit-less darwin driver argv names YOLO_PACK_COMMIT: %s", argv)
	}
	if strings.Contains(plan.EnvFileContent, "YOLO_PACK_COMMIT") {
		t.Errorf("a commit-less darwin env file names YOLO_PACK_COMMIT: %s", plan.EnvFileContent)
	}
	if !strings.Contains(strings.Join(plan.DriverArgv, " "), "env -i") {
		t.Errorf("the darwin driver does not cross through env -i: %s", strings.Join(plan.DriverArgv, " "))
	}
}

// Executed under a clean environment, as the sealed build runs it: the commit is what the build and
// its subprocess see, and absent when there is none.
func TestThePackCommitIsObservedByTheBuildAndItsSubprocess(t *testing.T) {
	for _, tc := range []struct {
		name, commit, want string
	}{
		{"set", packCommitSHA, "set:" + packCommitSHA + ":" + packCommitSHA},
		{"unset", "", "::"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, src := t.TempDir(), filepath.Join(t.TempDir(), "src")
			writeFile(t, filepath.Join(src, "VERSION"), "1\n")
			build := `mkdir -p dist && { echo '#!/bin/sh'; echo "echo \"${YOLO_PACK_COMMIT+set}:${YOLO_PACK_COMMIT-}:$(printenv YOLO_PACK_COMMIT || true)\""; } > dist/board`
			script := packTreePlacementScriptFrom(src, "board", "dist/board", build, tc.commit)
			cmd := exec.Command("env", "-i", "PATH="+os.Getenv("PATH"), "HOME="+home, "bash", "-c", script)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("placement failed: %v\n%s", err, out)
			}
			out, err := exec.Command(filepath.Join(home, ".local", "bin", "board")).Output()
			if err != nil {
				t.Fatalf("running the built program: %v", err)
			}
			if want := tc.want; !strings.Contains(string(out), want) {
				t.Errorf("the build and its subprocess saw %q, want %q", out, want)
			}
		})
	}
}

// Batching: candidates with differing pack commits never share a batch key, and a batched Go build
// exports the commit.
func TestGoBuildBatchesSplitOnThePackCommit(t *testing.T) {
	a, b := goCand(0, "p", "a", "l-a"), goCand(1, "p", "b", "l-b")
	a.PackCommit, b.PackCommit = "A", "B"
	if goBuildBatchKey(a) == goBuildBatchKey(b) {
		t.Fatal("candidates at different pack commits share a batch key")
	}
	units := planGoBuildBatches([]goBuildCandidate{a, b}, allowAll())
	if len(units) != 2 {
		t.Fatalf("different pack commits batched together: %v", unitMembers(units))
	}
	got := renderBatchGoBuildScript(".", nil, nil, []string{"./cmd/a"}, packCommitSHA)
	if !strings.HasPrefix(got, "export YOLO_PACK_COMMIT="+packCommitSHA+" && ") {
		t.Errorf("batched Go build does not export the commit: %s", got)
	}
	if strings.Contains(renderBatchGoBuildScript(".", nil, nil, []string{"./cmd/a"}, ""), "YOLO_PACK_COMMIT") {
		t.Error("a commit-less batched Go build names YOLO_PACK_COMMIT")
	}
}

// An expanding -ldflags reference is not batched (BGB-D1): it falls back to the singleton build,
// whose line still delivers the commit through the placement script.
func TestAnExpandingLdflagsFallsBackToASingleton(t *testing.T) {
	spec, ok := parseGoBuildCommand(`go build -ldflags "-X main.commit=$YOLO_PACK_COMMIT" -o bin/tool ./cmd/tool`)
	if ok {
		t.Fatalf("an expanding -ldflags parsed as batchable: %+v", spec)
	}
	f, digest := packTreeBuildFixture(t, `go build -ldflags "-X main.commit=$YOLO_PACK_COMMIT" -o x ./cmd/x`)
	f.PackCommit = packCommitSHA
	b := forkBuild{Fork: f, Commit: digest, Platform: "linux/amd64"}
	if line := b.buildLineFor(""); !strings.Contains(line, "export YOLO_PACK_COMMIT="+packCommitSHA) {
		t.Errorf("the singleton build line does not deliver the commit: %s", line)
	}
}

// Cache-key sensitivity: two commits with the same from tree produce distinct recipes and build ids,
// so a commit change misses the cache and a repeat at the same commit hits it; a commit-less build
// keeps the legacy recipe.
func TestThePackCommitKeysTheBuildCache(t *testing.T) {
	f, digest := packTreeBuildFixture(t, "make")
	at := func(commit string) forkBuild {
		g := f
		g.PackCommit = commit
		return forkBuild{Fork: g, Commit: digest, Platform: "linux/amd64"}
	}
	a, b := at("aaaa"), at("bbbb")
	if a.recipe() == b.recipe() {
		t.Fatal("commit A and B share a pack-tree recipe")
	}
	if a.id() == b.id() {
		t.Fatal("commit A and B share a build id: the cache would hit across commits")
	}
	if b2 := at("bbbb"); b2.id() != b.id() || b2.recipe() != b.recipe() {
		t.Fatal("a repeat at commit B does not hit its own cache key")
	}
	if none := at(""); none.recipe() == a.recipe() || none.recipe() == b.recipe() {
		t.Fatal("a commit-less build shares a recipe with a commit-keyed one")
	}
}
