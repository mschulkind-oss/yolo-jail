package config

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/packstage"
)

// stagedTree is every path under root with its kind, execute bit and contents.
func stagedTree(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		info, err := d.Info()
		if err != nil || d.IsDir() {
			out[rel] = "dir"
			return err
		}
		if d.Type()&fs.ModeSymlink != 0 {
			target, err := os.Readlink(p)
			out[rel] = "link " + target
			return err
		}
		body, err := os.ReadFile(p)
		out[rel] = info.Mode().String() + " " + string(body)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// settle backdates everything under root, so a plan does not read it as edited a moment ago.
func settle(t *testing.T, root string) {
	t.Helper()
	old := time.Now().Add(-time.Hour)
	if err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.Type()&fs.ModeSymlink != 0 {
			return err
		}
		return os.Chtimes(p, old, old)
	}); err != nil {
		t.Fatal(err)
	}
}

// requirePlanStagesLikeResolve stages entry from a declaration-mode plan and through a full STAGE
// resolution, into the same directory, and requires the same pack and the same tree.
func requirePlanStagesLikeResolve(t *testing.T, entry PackEntry) {
	t.Helper()
	dest := filepath.Join(t.TempDir(), "staged")
	want, err := ResolvePack(entry, ResolvePackSpec{Dest: dest, Getenv: noPackRoot})
	if err != nil || len(want.Problems) > 0 {
		t.Fatalf("%s: staging: %v %v", entry.Name, err, want.Problems)
	}
	if want.Plan != nil {
		t.Errorf("%s: a staged pack carries a plan", entry.Name)
	}
	wantTree := stagedTree(t, dest)
	if err := os.RemoveAll(dest); err != nil {
		t.Fatal(err)
	}
	declared, err := ResolvePack(entry, ResolvePackSpec{Getenv: noPackRoot})
	if err != nil || declared.Plan == nil {
		t.Fatalf("%s: declaration mode made no plan: %v %v", entry.Name, err, declared.Problems)
	}
	got, err := declared.Plan.Materialize(dest, nil)
	if err != nil {
		t.Fatalf("%s: %v", entry.Name, err)
	}
	if !reflect.DeepEqual(got, want.Pack) {
		t.Errorf("%s: the plan's pack differs from the staged one:\n got %+v\nwant %+v", entry.Name, got, want.Pack)
	}
	if gotTree := stagedTree(t, dest); !reflect.DeepEqual(gotTree, wantTree) {
		t.Errorf("%s: the plan's tree differs from the staged one:\n got %v\nwant %v", entry.Name, gotTree, wantTree)
	}
}

// TestAStagePlanStagesWhatAFullResolutionWould is the plan's whole contract, over every kind of
// source: a launch that stages from the plan boots the same packs a launch that resolved twice did.
func TestAStagePlanStagesWhatAFullResolutionWould(t *testing.T) {
	useProfileKeysHome(t)
	releaseProcessTreeAtEnd(t)
	for _, p := range packload.Embedded() {
		requirePlanStagesLikeResolve(t, EmbeddedPackEntry(p.Name))
	}

	local := t.TempDir()
	for rel, body := range map[string]string{
		"pack.json":              `{"contributes":[{"kind":"files","from":"tree","into":".x/tree"}]}`,
		"tree/a.txt":             "a",
		"tree/node_modules/n.js": "n",
		"home/.xrc":              "rc",
		"skills/keep/SKILL.md":   "---\nname: keep\ndescription: d\n---\n",
		"skills/drop/SKILL.md":   "---\nname: drop\ndescription: d\n---\n",
		"briefing/b.md":          "b",
	} {
		mkdirForRepoSourceTest(t, filepath.Dir(filepath.Join(local, rel)))
		writeFileIn(t, filepath.Join(local, rel), body)
	}
	if err := os.Chmod(filepath.Join(local, "tree/a.txt"), 0o700); err != nil {
		t.Fatal(err)
	}
	settle(t, local)
	source := "file://" + filepath.ToSlash(local)
	requirePlanStagesLikeResolve(t, PackEntry{Name: "whole", Source: source})
	requirePlanStagesLikeResolve(t, PackEntry{Name: "filtered", Source: source, Exclude: []string{"skills/drop/**"}})
	linked := escapingLocalPack(t, "linked")
	target, err := filepath.EvalSymlinks(filepath.Join(linked, "skills", "leak", "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	settle(t, linked)
	settle(t, target)
	requirePlanStagesLikeResolve(t, PackEntry{Name: "linked", Source: "file://" + filepath.ToSlash(linked)})

	git := "git+file://" + repoSourcePackRepo(t) + "//tools/pack?ref=main"
	syncFetchedPack(t, git)
	requirePlanStagesLikeResolve(t, PackEntry{Name: "sub", Source: git})
	filtered := EmbeddedPackEntry("claude")
	filtered.Exclude = []string{"skills/**"}
	requirePlanStagesLikeResolve(t, filtered)
}

// TestAStagePlanRefusesAnEditedLocalPack: a local pack is edited in place, so a plan over it must
// not deliver files the declaration was not read beside.
func TestAStagePlanRefusesAnEditedLocalPack(t *testing.T) {
	useProfileKeysHome(t)
	for name, edit := range map[string]func(dir string) error{
		"edited":  func(dir string) error { return os.WriteFile(filepath.Join(dir, "a.txt"), []byte("longer"), 0o644) },
		"added":   func(dir string) error { return os.WriteFile(filepath.Join(dir, "b.txt"), nil, 0o644) },
		"removed": func(dir string) error { return os.Remove(filepath.Join(dir, "a.txt")) },
		"mode":    func(dir string) error { return os.Chmod(filepath.Join(dir, "a.txt"), 0o755) },
		"replaced": func(dir string) error {
			tmp := filepath.Join(dir, "..", "replacement")
			if err := os.WriteFile(tmp, []byte("b"), 0o644); err != nil {
				return err
			}
			st, err := os.Stat(filepath.Join(dir, "a.txt"))
			if err != nil {
				return err
			}
			if err := os.Chtimes(tmp, st.ModTime(), st.ModTime()); err != nil {
				return err
			}
			return os.Rename(tmp, filepath.Join(dir, "a.txt"))
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "pack")
			mkdirForRepoSourceTest(t, dir)
			writeFileIn(t, filepath.Join(dir, "pack.json"), `{}`)
			writeFileIn(t, filepath.Join(dir, "a.txt"), "a")
			settle(t, dir)
			res, err := ResolvePack(PackEntry{Name: "p", Source: "file://" + filepath.ToSlash(dir)}, ResolvePackSpec{Getenv: noPackRoot})
			if err != nil || res.Plan == nil {
				t.Fatalf("no plan: %v", err)
			}
			if err := edit(dir); err != nil {
				t.Fatal(err)
			}
			if _, err := res.Plan.Materialize(filepath.Join(t.TempDir(), "d"), nil); !errors.Is(err, packstage.ErrPlanStale) {
				t.Errorf("Materialize = %v, want ErrPlanStale", err)
			}
		})
	}
}
