package config

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The resolved pack commit reaches Pack.Commit by origin (PKC-D1): the full SHA for a fetched git
// pack, the origin's SHA for a clone that fell back to its origin, and "" for every other origin.
// Each subtest pins one row of the table in docs/design/pack-build-commit-env.md#pkc-d1.
func TestResolvePackCarriesTheResolvedCommitByOrigin(t *testing.T) {
	useProfileKeysHome(t)
	repo := gitPackRepo(t, map[string]string{
		"pack.json":         `{"name":"commitfx"}`,
		"skills/s/SKILL.md": "---\nname: s\ndescription: d\n---\nthe pack's own skill\n",
	}, nil)
	head, err := exec.Command("git", "-C", repo, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	want := strings.TrimSpace(string(head))

	t.Run("a fetched git pack carries its full resolved SHA", func(t *testing.T) {
		source := "git+file://" + repo + "?ref=main"
		syncFetchedPack(t, source)
		res, err := ResolvePack(PackEntry{Source: source, Name: "commitfx"}, ResolvePackSpec{Getenv: noPackRoot})
		if err != nil {
			t.Fatal(err)
		}
		if res.Pack == nil || res.Commit != want || res.Pack.Commit != want {
			t.Errorf("Commit = %q, Pack.Commit = %q, want %q on both", res.Commit, res.Pack.Commit, want)
		}
	})

	t.Run("a non-git file:// pack carries no commit", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "pack.json"), []byte(`{"name":"plainfx"}`), 0o644); err != nil {
			t.Fatal(err)
		}
		res, err := ResolvePack(PackEntry{Source: "file://" + dir, Name: "plainfx"}, ResolvePackSpec{Getenv: noPackRoot})
		if err != nil {
			t.Fatal(err)
		}
		if res.Pack == nil || res.Pack.Commit != "" || res.Commit != "" {
			t.Errorf("file:// Commit = %q, Pack.Commit = %q, want empty", res.Commit, res.Pack.Commit)
		}
	})

	t.Run("an active local clone's working tree carries no commit", func(t *testing.T) {
		entry, _ := localClonePack(t, "", "")
		res, err := ResolvePack(entry, ResolvePackSpec{Dest: filepath.Join(t.TempDir(), "loc"), Getenv: noPackRoot})
		if err != nil {
			t.Fatal(err)
		}
		if res.WorkingTree == nil || res.Pack == nil || res.Pack.Commit != "" {
			t.Errorf("working tree %+v, Pack.Commit = %q, want a working tree and no commit", res.WorkingTree, res.Pack.Commit)
		}
	})

	t.Run("a local clone that fell back to origin carries origin's full SHA", func(t *testing.T) {
		entry, clone := localClonePack(t, "", "")
		origin, err := exec.Command("git", "-C", clone, "rev-parse", "HEAD").Output()
		if err != nil {
			t.Fatal(err)
		}
		secret := filepath.Join(t.TempDir(), "secret.txt")
		if err := os.WriteFile(secret, []byte("HOST SECRET"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(secret, filepath.Join(clone, "leak")); err != nil {
			t.Fatal(err)
		}
		res, err := ResolvePack(entry, ResolvePackSpec{Dest: filepath.Join(t.TempDir(), "loc"), Getenv: noPackRoot})
		if err != nil {
			t.Fatal(err)
		}
		wantOrigin := strings.TrimSpace(string(origin))
		if res.WorkingTree != nil || res.WorkingTreeFallback == "" {
			t.Fatalf("WorkingTree %+v fallback %q, want origin's copy", res.WorkingTree, res.WorkingTreeFallback)
		}
		if res.Pack == nil || res.Commit != wantOrigin || res.Pack.Commit != wantOrigin {
			t.Errorf("Commit = %q, Pack.Commit = %q, want origin's %q on both", res.Commit, res.Pack.Commit, wantOrigin)
		}
	})

	t.Run("an embedded pack carries no commit", func(t *testing.T) {
		res, err := ResolvePack(EmbeddedPackEntry("wire-bridge"), ResolvePackSpec{})
		if err != nil {
			t.Fatal(err)
		}
		if res.Pack == nil || res.Pack.Commit != "" || res.Commit != "" {
			t.Errorf("embedded Commit = %q, Pack.Commit = %q, want empty", res.Commit, res.Pack.Commit)
		}
	})

	t.Run("a staged fallback without a recorded commit carries no commit", func(t *testing.T) {
		missing := filepath.Join(t.TempDir(), "stagedfx")
		stageRoot := t.TempDir()
		staged := filepath.Join(stageRoot, "stagedfx")
		if err := os.MkdirAll(staged, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(staged, "pack.json"), []byte(`{"name":"stagedfx"}`), 0o644); err != nil {
			t.Fatal(err)
		}
		getenv := func(k string) string {
			if k == "YOLO_PACK_ROOT" {
				return stageRoot
			}
			return ""
		}
		res, err := ResolvePack(PackEntry{Source: "file://" + missing, Name: "stagedfx"}, ResolvePackSpec{Getenv: getenv})
		if err != nil {
			t.Fatal(err)
		}
		if res.StagedFrom == "" {
			t.Fatalf("StagedFrom empty: the staged fallback did not fire, so this case proves nothing")
		}
		if res.Commit != "" || res.Pack == nil || res.Pack.Commit != "" {
			t.Errorf("staged Commit = %q, Pack.Commit = %q, want empty", res.Commit, res.Pack.Commit)
		}
	})
}
