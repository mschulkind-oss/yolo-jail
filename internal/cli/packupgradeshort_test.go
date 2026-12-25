package cli

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/capture"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/testsupport"
)

// packupgradeshort_test.go pins the host resolver `yolo pack upgrade` uses (resolvePackForUpgrade)
// at its CALL SITES: a configured remote pack is fetched before it is resolved, so a moved remote
// ref is picked up rather than the commit the store cached last time; and a bare short name
// resolves a configured remote pack only when exactly one carries it.

// upgradeGitPackRepo is a git repository whose root is one pack, tillr, with a skill description body.
func upgradeGitPackRepo(t *testing.T, body string) string {
	t.Helper()
	return gitPackRepoWith(t, map[string]string{
		"tillr/skills/gitskill/SKILL.md": "---\nname: gitskill\ndescription: " + body + "\n---\n",
	})
}

// moveGitPackRepo commits a new skill body (and, when programBody is set, a new program body) into
// repo, so its main branch has moved on.
func moveGitPackRepo(t *testing.T, repo, body, programBody string) {
	t.Helper()
	path := filepath.Join(repo, "tillr", "skills", "gitskill", "SKILL.md")
	if err := os.WriteFile(path, []byte("---\nname: gitskill\ndescription: "+body+"\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if programBody != "" {
		if err := os.WriteFile(filepath.Join(repo, "tillr", "src", "tool"), []byte(programBody), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"add", "-A"}, {"commit", "-qm", "moved"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = append(testsupport.HermeticGitEnv(packsrc.CleanGitEnv(os.Environ())), "GIT_AUTHOR_NAME=t",
			"GIT_AUTHOR_EMAIL=t@e", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@e")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
}

// upgradeHome points HOME at a fresh home and configures the given packs (a raw JSON list).
func upgradeHome(t *testing.T, list string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("YOLO_PACK_ROOT", "")
	selectPacksWith(t, home, list, "")
}

// skillBody reads the gitskill description out of a resolved pack root.
func skillBody(t *testing.T, root string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(root, "skills", "gitskill", "SKILL.md"))
	if err != nil {
		t.Fatalf("reading the resolved pack: %v", err)
	}
	return string(raw)
}

// upgradeRunnerFor builds a runner whose resolver is the real host resolver and whose sealed build
// is a stub: it admits a capture entry keyed on the commit it was asked to build, and records that
// commit, so a test sees which remote commit the upgrade resolved.
func upgradeRunnerFor(t *testing.T, commits *[]string) *packUpgradeRunner {
	t.Helper()
	capturesDir := t.TempDir()
	return &packUpgradeRunner{
		capturesDir: capturesDir,
		packsDir:    paths.PacksDir(),
		rt:          "podman",
		platform:    "linux/amd64",
		liveDir:     t.TempDir(),
		out:         &bytes.Buffer{},
		errw:        &bytes.Buffer{},
		resolvePack: func(ref, workspace, destDir string) (*packload.Pack, error) {
			return resolvePackForUpgrade(ref, workspace, paths.PacksDir(), destDir)
		},
		buildForkFn: func(b forkBuild, mode buildMode, out, errw io.Writer, color bool) (*capture.Entry, error) {
			*commits = append(*commits, b.Commit)
			store := &capture.Store{Dir: capturesDir}
			staging, err := store.Stage("test-" + b.Fork.Bin)
			if err != nil {
				return nil, err
			}
			// Laid out as a real container capture: tree/ holds the outputs, and the entry root holds
			// the manifest a live upgrade reads (RefScanFull, since the capture passes --scan-content-refs).
			outTree := capture.TreeDir(staging)
			if err := writeStubProgramOutputs(outTree, b.Fork, b.Commit); err != nil {
				return nil, err
			}
			m, err := capture.ManifestForTree(outTree, "/home/agent", b.Platform)
			if err != nil {
				return nil, err
			}
			m.Relocatable = true
			m.RefScan = capture.RefScanFull
			if err := capture.WriteManifest(staging, m); err != nil {
				return nil, err
			}
			return store.AdmitEntry(staging)
		},
	}
}

// addProgramToGitPack adds a pack.toml declaring one `via = "pack"` program to the repo's tillr pack,
// so the upgrade builds it through the sealed path. It commits the change to main.
func addProgramToGitPack(t *testing.T, repo string) {
	t.Helper()
	manifest := "name = \"tillr\"\n\n[[program]]\nbin = \"tillr-tool\"\nvia = \"pack\"\nfrom = \"src\"\nrun = \"tool\"\n"
	dir := filepath.Join(repo, "tillr")
	if err := os.MkdirAll(filepath.Join(dir, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "src", "tool"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "pack.toml"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "-A"}, {"commit", "-qm", "program"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = append(testsupport.HermeticGitEnv(packsrc.CleanGitEnv(os.Environ())), "GIT_AUTHOR_NAME=t",
			"GIT_AUTHOR_EMAIL=t@e", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@e")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
}

// TestPackUpgradePicksUpAMovedRemoteRef: the first upgrade fetches and builds the pack at v1; the
// remote then moves to v2; the second upgrade must build the NEW commit. Resolving before fetching
// would reuse the cached commit, and the capture cache would answer "capture cache hit".
func TestPackUpgradePicksUpAMovedRemoteRef(t *testing.T) {
	repo := upgradeGitPackRepo(t, "v1")
	addProgramToGitPack(t, repo)
	upgradeHome(t, `{"source":"git+file://`+repo+`//tillr?ref=main","name":"gp"}`)

	var commits []string
	runner := upgradeRunnerFor(t, &commits)
	if resp := runner.upgrade(context.Background(), packUpgradeRequest{Packs: []string{"gp"}}); resp.ExitCode != 0 {
		t.Fatalf("first upgrade: exit=%d err=%q results=%+v", resp.ExitCode, resp.Error, resp.Results)
	}
	moveGitPackRepo(t, repo, "v2", "v2")
	if resp := runner.upgrade(context.Background(), packUpgradeRequest{Packs: []string{"gp"}}); resp.ExitCode != 0 {
		t.Fatalf("second upgrade: exit=%d err=%q results=%+v", resp.ExitCode, resp.Error, resp.Results)
	}
	if len(commits) != 2 || commits[0] == "" || commits[0] == commits[1] {
		t.Fatalf("builds at commits %q, want two builds at two distinct commits (the moved ref picked up)", commits)
	}
}

// TestPackUpgradeResolvesAnUnambiguousShortName: `tillr` names the one configured remote pack whose
// source ends in `tillr`, and resolves it, whatever the configured name is.
func TestPackUpgradeResolvesAnUnambiguousShortName(t *testing.T) {
	repo := upgradeGitPackRepo(t, "short")
	upgradeHome(t, `{"source":"git+file://`+repo+`//tillr?ref=main","name":"mine"}`)

	p, err := resolvePackForUpgrade("tillr", "", paths.PacksDir(), t.TempDir())
	if err != nil {
		t.Fatalf("resolvePackForUpgrade(tillr): %v", err)
	}
	if got := skillBody(t, p.Root); !strings.Contains(got, "short") {
		t.Fatalf("short name resolved the wrong tree: %q", got)
	}
}

// TestPackUpgradeRefusesAnAmbiguousShortNameNamingEachFullRef: two configured remote packs share
// the final segment `tillr`, so the bare name refuses, and the message names both full refs.
func TestPackUpgradeRefusesAnAmbiguousShortNameNamingEachFullRef(t *testing.T) {
	repoA := upgradeGitPackRepo(t, "a")
	repoB := upgradeGitPackRepo(t, "b")
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("YOLO_PACK_ROOT", "")
	writeFile(t, filepath.Join(home, ".config", "yolo-jail", paths.UserConfigTOMLName),
		"packs = ['alice/tillr', 'bob/tillr']\n[pack_sources.alice]\ngit = 'file://"+repoA+"'\n[pack_sources.bob]\ngit = 'file://"+repoB+"'\n")
	wantRefs := []string{"alice/tillr", "bob/tillr"}

	_, err := resolvePackForUpgrade("tillr", "", paths.PacksDir(), t.TempDir())
	if err == nil {
		t.Fatal("ambiguous short name resolved, want a refusal")
	}
	for _, full := range wantRefs {
		if !strings.Contains(err.Error(), full) {
			t.Errorf("ambiguity refusal %q does not name the full ref %s", err, full)
		}
	}
}

// TestPackUpdateNamesPackUpgradeForASourceBuiltProgram: a pack-tree program is moved by a change
// to its tree, and the update says so and names `yolo pack upgrade <pack>` as the way to apply it
// (the hint used to say "at the next launch from the host, not a refresh here").
func TestPackUpdateNamesPackUpgradeForASourceBuiltProgram(t *testing.T) {
	packload.OverrideSkewTolerance(false)
	t.Cleanup(func() { packload.OverrideSkewTolerance(false) })
	e := stageNpmPackRoot(t, `{"name":"acme","contributes":[`+
		`{"kind":"program","bin":"board","via":"pack","from":"tools/board","run":"board"}]}`, "board")
	t.Setenv("HOME", e.Getenv("JAIL_HOME"))
	t.Setenv("JAIL_HOME", e.Getenv("JAIL_HOME"))
	t.Setenv("YOLO_PACK_ROOT", e.Getenv("YOLO_PACK_ROOT"))

	var out, errw bytes.Buffer
	if rc := packMain([]string{"update"}, &out, &errw, false); rc != 0 {
		t.Fatalf("pack update rc = %d: %s", rc, errw.String())
	}
	report := out.String() + errw.String()
	if !strings.Contains(report, "yolo pack upgrade acme") {
		t.Errorf("pack update does not name `yolo pack upgrade acme` for a source-built program:\n%s", report)
	}
	if strings.Contains(report, "not a refresh here") {
		t.Errorf("pack update still carries the old hint:\n%s", report)
	}
}
