package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/buildledger"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// inputsGit runs git in dir with a fixed identity, failing the test on error.
func inputsGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "commit.gpgsign=false", "-c", "tag.gpgsign=false"}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t",
		"GIT_COMMITTER_EMAIL=t@t")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// inputsRepo is a real repository with two commits: the first holds cmd/a, cmd/b and an undeclared
// README; the second changes only cmd/a and the README. It returns the repository and both commits.
func inputsRepo(t *testing.T) (dir, first, second string) {
	t.Helper()
	dir = t.TempDir()
	inputsGit(t, dir, "init", "-q")
	write := func(rel, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, rel)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, rel), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("cmd/a/main.go", "package a\n")
	write("cmd/b/main.go", "package b\n")
	write("README", "one\n")
	inputsGit(t, dir, "add", "-A")
	inputsGit(t, dir, "commit", "-q", "-m", "first")
	first = inputsGit(t, dir, "rev-parse", "HEAD")
	write("cmd/a/main.go", "package a // changed\n")
	write("README", "two\n")
	inputsGit(t, dir, "add", "-A")
	inputsGit(t, dir, "commit", "-q", "-m", "second")
	second = inputsGit(t, dir, "rev-parse", "HEAD")
	return dir, first, second
}

// inputsOf is the declared input list of a test fork: its variadic arguments.
func inputsOf(paths ...string) []string { return paths }

func TestComputeInputTreeSHAFollowsOnlyDeclaredInputs(t *testing.T) {
	dir, first, second := inputsRepo(t)

	aFirst, err := computeInputTreeSHA(dir, first, inputsOf("cmd/a"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(aFirst, "tree:") {
		t.Fatalf("tree hash %q lacks the tree: prefix", aFirst)
	}
	aAgain, err := computeInputTreeSHA(dir, first, inputsOf("cmd/a"))
	if err != nil || aAgain != aFirst {
		t.Fatalf("tree hash not stable at one commit: %q vs %q (%v)", aFirst, aAgain, err)
	}
	aSecond, err := computeInputTreeSHA(dir, second, inputsOf("cmd/a"))
	if err != nil || aSecond == aFirst {
		t.Fatalf("cmd/a changed but its tree hash did not: %q (%v)", aSecond, err)
	}
	// cmd/b and README are not declared by a fork whose input is cmd/a, and cmd/b is unchanged.
	bFirst, err := computeInputTreeSHA(dir, first, inputsOf("cmd/b"))
	if err != nil {
		t.Fatal(err)
	}
	bSecond, err := computeInputTreeSHA(dir, second, inputsOf("cmd/b"))
	if err != nil || bSecond != bFirst {
		t.Fatalf("cmd/b did not change but its tree hash did: %q vs %q (%v)", bFirst, bSecond, err)
	}
}

func TestComputeInputTreeSHAFailsClosed(t *testing.T) {
	dir, first, _ := inputsRepo(t)
	if _, err := computeInputTreeSHA(dir, first, []string{"cmd/a", "cmd/missing"}); err == nil ||
		!strings.Contains(err.Error(), "cmd/missing") {
		t.Fatalf("a missing declared path must fail closed naming it, got %v", err)
	}
	if _, err := computeInputTreeSHA(dir, first, []string{"nope/none"}); err == nil {
		t.Fatal("no declared path existing must fail closed, got a hash")
	}
	if _, err := computeInputTreeSHA(dir, first, nil); err == nil {
		t.Fatal("no inputs declared must not produce a tree hash")
	}
}

func TestEffectiveCacheRevisionIsCommitWithoutInputs(t *testing.T) {
	plain := forkBuild{Fork: packload.Fork{Bin: "tool"}, Commit: "c0ffee"}
	if got := plain.effectiveCacheRevision(); got != "c0ffee" {
		t.Fatalf("no input tree hash: revision = %q, want the commit", got)
	}
	keyed := plain
	keyed.InputTreeSHA = "tree:abc"
	if got := keyed.effectiveCacheRevision(); got != "tree:abc" {
		t.Fatalf("input tree hash set: revision = %q, want the tree hash", got)
	}
	if plain.id() == keyed.id() {
		t.Fatal("an input tree hash must key the build apart from its commit")
	}
}

func TestRecordBuildLedgerFeedsSummarizeDuplicates(t *testing.T) {
	ledger := filepath.Join(t.TempDir(), "builds.jsonl")
	prev := buildLedgerFile
	buildLedgerFile = func() string { return ledger }
	t.Cleanup(func() { buildLedgerFile = prev })

	b := forkBuild{Fork: packload.Fork{Bin: "tool", Pack: "forkpack"}, Commit: "c1", InputTreeSHA: "tree:x",
		Platform: "linux/amd64"}
	started := time.Now()
	recordBuildLedger(b, false, started)
	recordBuildLedger(b, false, started)
	recordBuildLedger(b, true, started)

	entries, err := buildledger.Read(ledger)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 3 {
		t.Fatalf("ledger has %d entries, want 3 (two builds and a hit)", len(entries))
	}
	dups := buildledger.SummarizeDuplicates(entries)
	if len(dups) != 1 || dups[0].Builds != 2 || dups[0].Key != "tree:x" {
		t.Fatalf("duplicates = %+v, want one group of two builds keyed on the tree hash", dups)
	}
}

func TestRecordBuildLedgerNeverFailsTheBuild(t *testing.T) {
	dir := t.TempDir()
	blocker := filepath.Join(dir, "file")
	if err := os.WriteFile(blocker, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	prev := buildLedgerFile
	// The ledger's parent is a regular file, so the append fails; recordBuildLedger must still return.
	buildLedgerFile = func() string { return filepath.Join(blocker, "builds.jsonl") }
	t.Cleanup(func() { buildLedgerFile = prev })
	recordBuildLedger(forkBuild{Fork: packload.Fork{Bin: "tool"}, Commit: "c1"}, true, time.Now())
}

// A batched member's input tree hash keys its lock and cache revision, so a commit that changes only
// an undeclared file keeps the input tree revision and a change to a declared input does not.
func TestWithInputTreeSHAKeysLockAndRevisionByInputTree(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir, first, second := inputsRepo(t)
	source := "git+file://" + dir + "?ref=main"
	a, err := packsrc.Parse(source)
	if err != nil {
		t.Fatal(err)
	}
	mirror := (&packsrc.Store{Dir: paths.PacksDir()}).MirrorDir(a.Repo)
	if out, err := exec.Command("git", "clone", "--bare", "-q", dir, mirror).CombinedOutput(); err != nil {
		t.Fatalf("mirror clone: %v\n%s", err, out)
	}
	fork := packload.Fork{Bin: "tool", Source: source, Inputs: inputsOf("cmd/a")}
	build := func(commit string) forkBuild {
		return forkBuild{Fork: fork, Commit: commit, Platform: "linux/amd64"}.withInputTreeSHA()
	}
	firstBuild, secondBuild := build(first), build(second)
	if firstBuild.InputTreeSHA == "" || firstBuild.effectiveCacheRevision() == first {
		t.Fatalf("declared input did not set a tree revision: %+v", firstBuild)
	}
	if firstBuild.lockPath() == (forkBuild{Fork: fork, Commit: first, Platform: "linux/amd64"}).lockPath() {
		t.Fatal("the lock path must key on the input tree, not the commit")
	}
	if firstBuild.effectiveCacheRevision() == secondBuild.effectiveCacheRevision() {
		t.Fatal("a change to the declared input must change the revision")
	}
	fork.Inputs = inputsOf("README")
	readme := forkBuild{Fork: fork, Commit: second, Platform: "linux/amd64"}.withInputTreeSHA()
	if readme.InputTreeSHA == firstBuild.InputTreeSHA {
		t.Fatal("a different declared input must hash differently")
	}
}

func TestPackTreeWithInputTreeSHA(t *testing.T) {
	packRoot := t.TempDir()
	srcRoot := filepath.Join(packRoot, "files", "tillr")
	for rel, body := range map[string]string{
		"go.work":           "go 1.24\n",
		"tillr-cli/main.go": "package main\nfunc main() {}\n",
		"docs/README.md":    "# initial\n",
	} {
		p := filepath.Join(srcRoot, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	f := packload.Fork{
		Pack:   "tillr",
		Bin:    "tillr",
		Root:   packRoot,
		From:   "files/tillr",
		Build:  "go -C tillr-cli build -o ../.bin/tillr .",
		Run:    ".bin/tillr",
		Inputs: []string{"go.work", "tillr-cli"},
	}
	d1, err := packload.PackTreeDigest(srcRoot)
	if err != nil {
		t.Fatal(err)
	}
	b1 := forkBuild{Fork: f, Commit: d1, Platform: "linux/amd64"}.withInputTreeSHA()
	if b1.InputTreeSHA == "" || b1.effectiveCacheRevision() == d1 {
		t.Fatalf("expected InputTreeSHA for pack-tree with inputs, got %+v", b1)
	}

	// Editing an undeclared doc file changes the full tree digest, but keeps InputTreeSHA identical.
	if err := os.WriteFile(filepath.Join(srcRoot, "docs", "README.md"), []byte("# edited\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	d2, err := packload.PackTreeDigest(srcRoot)
	if err != nil {
		t.Fatal(err)
	}
	if d2 == d1 {
		t.Fatalf("expected full PackTreeDigest to change when doc edited")
	}
	b2 := forkBuild{Fork: f, Commit: d2, Platform: "linux/amd64"}.withInputTreeSHA()
	if b2.InputTreeSHA != b1.InputTreeSHA {
		t.Fatalf("undeclared file edit changed InputTreeSHA: %s vs %s", b1.InputTreeSHA, b2.InputTreeSHA)
	}

	// Editing a declared input file MUST change InputTreeSHA.
	if err := os.WriteFile(filepath.Join(srcRoot, "tillr-cli", "main.go"), []byte("package main\nfunc main() { println(1) }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	d3, err := packload.PackTreeDigest(srcRoot)
	if err != nil {
		t.Fatal(err)
	}
	b3 := forkBuild{Fork: f, Commit: d3, Platform: "linux/amd64"}.withInputTreeSHA()
	if b3.InputTreeSHA == b1.InputTreeSHA {
		t.Fatalf("declared input edit did not change InputTreeSHA")
	}
}
