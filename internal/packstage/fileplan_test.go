package packstage

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func planTree(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for rel, body := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func backdate(t *testing.T, root string, by time.Duration) {
	t.Helper()
	at := time.Now().Add(-by)
	if err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.Type()&fs.ModeSymlink != 0 {
			return err
		}
		return os.Chtimes(p, at, at)
	}); err != nil {
		t.Fatal(err)
	}
}

func treeOf(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	if err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		if d.IsDir() {
			out[rel] = "dir"
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		body, err := os.ReadFile(p)
		out[rel] = info.Mode().String() + " " + string(body)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return out
}

// planFixture is a pack in a repository: filtered files, links, an executable, a dependency tree and
// repo-relative sources, one of them an empty directory.
func planFixture(t *testing.T) Spec {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(base, "repo")
	planTree(t, repo, map[string]string{
		"pack/a.txt": "a", "pack/sub/b.sh": "b", "pack/drop/c.txt": "c",
		"pack/node_modules/n.js": "n", "shared/r.md": "r",
	})
	if err := os.Chmod(filepath.Join(repo, "pack/sub/b.sh"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(repo, "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	for link, target := range map[string]string{"pack/alias": "a.txt", "shared/link.md": "r.md"} {
		if err := os.Symlink(target, filepath.Join(repo, link)); err != nil {
			t.Fatal(err)
		}
	}
	return Spec{Root: filepath.Join(repo, "pack"), Exclude: []string{"drop"}, RepoRoot: repo,
		RepoSources: []string{"empty", "shared"}}
}

// TestAFilePlanStagesWhatStageDoes, with and without followed links, from a Check's list.
func TestAFilePlanStagesWhatStageDoes(t *testing.T) {
	for _, follow := range []bool{false, true} {
		spec := planFixture(t)
		spec.FollowSymlinks, spec.Identify = follow, follow
		if follow {
			outside := filepath.Join(t.TempDir(), "outside")
			planTree(t, outside, map[string]string{"deep/x.txt": "x"})
			if err := os.Symlink(outside, filepath.Join(spec.Root, "linked")); err != nil {
				t.Fatal(err)
			}
			backdate(t, outside, time.Hour)
		}
		backdate(t, spec.RepoRoot, time.Hour)
		direct, planned := spec, filepath.Join(t.TempDir(), "planned")
		direct.Dest = filepath.Join(t.TempDir(), "direct")
		want, err := Stage(direct)
		if err != nil {
			t.Fatal(err)
		}
		checked, err := Check(spec)
		if err != nil {
			t.Fatal(err)
		}
		planTree(t, planned, map[string]string{"stale": "cleared"})
		got, err := checked.Plan().Stage(planned)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual([][]string{got.Staged, got.Excluded, got.Skipped}, [][]string{want.Staged, want.Excluded, want.Skipped}) {
			t.Errorf("follow=%t: the plan reports %+v, want %+v", follow, got, want)
		}
		if g, w := treeOf(t, planned), treeOf(t, direct.Dest); !reflect.DeepEqual(g, w) {
			t.Errorf("follow=%t: the plan staged %v\nwant %v", follow, g, w)
		}
	}
}

// TestAFilePlanWalksNoSourceDirectory: a file the list does not hold is not found.
func TestAFilePlanWalksNoSourceDirectory(t *testing.T) {
	root, dest := t.TempDir(), filepath.Join(t.TempDir(), "d")
	planTree(t, root, map[string]string{"a.txt": "a"})
	checked, err := Check(Spec{Root: root})
	if err != nil {
		t.Fatal(err)
	}
	planTree(t, root, map[string]string{"later.txt": "l"})
	if _, err := checked.Plan().Stage(dest); err != nil {
		t.Fatal(err)
	}
	if got := treeOf(t, dest); len(got) != 2 || got["a.txt"] == "" {
		t.Errorf("staged %v, want a.txt alone", got)
	}
}

// TestAnIdentifiedPlanRefusesAnEditedSource, wherever the walk read: the pack, a directory it
// reached through a link, and its repo-relative sources.
func TestAnIdentifiedPlanRefusesAnEditedSource(t *testing.T) {
	for name, edit := range map[string]func(s Spec, outside string) error{
		"added to a linked directory": func(_ Spec, outside string) error {
			return os.WriteFile(filepath.Join(outside, "deep", "y.txt"), nil, 0o644)
		},
		"added to a repo source": func(s Spec, _ string) error {
			return os.WriteFile(filepath.Join(s.RepoRoot, "empty", "y.txt"), nil, 0o644)
		},
		"edited repo source": func(s Spec, _ string) error {
			return os.WriteFile(filepath.Join(s.RepoRoot, "shared", "r.md"), []byte("R"), 0o644)
		},
		"renamed": func(s Spec, _ string) error {
			return os.Rename(filepath.Join(s.Root, "a.txt"), filepath.Join(s.Root, "z.txt"))
		},
	} {
		t.Run(name, func(t *testing.T) {
			spec := planFixture(t)
			spec.FollowSymlinks, spec.Identify = true, true
			outside := filepath.Join(t.TempDir(), "outside")
			planTree(t, outside, map[string]string{"deep/x.txt": "x"})
			if err := os.Symlink(outside, filepath.Join(spec.Root, "linked")); err != nil {
				t.Fatal(err)
			}
			backdate(t, outside, time.Hour)
			backdate(t, spec.RepoRoot, time.Hour)
			checked, err := Check(spec)
			if err != nil {
				t.Fatal(err)
			}
			if err := edit(spec, outside); err != nil {
				t.Fatal(err)
			}
			if _, err := checked.Plan().Stage(filepath.Join(t.TempDir(), "d")); !errors.Is(err, ErrPlanStale) {
				t.Errorf("Stage = %v, want ErrPlanStale", err)
			}
		})
	}
}

// TestAnIdentifiedPlanRefusesAJustEditedSource: a second edit could share the first one's timestamp,
// so a source modified as it was read is never taken as unchanged.
func TestAnIdentifiedPlanRefusesAJustEditedSource(t *testing.T) {
	root := t.TempDir()
	planTree(t, root, map[string]string{"a.txt": "a"})
	backdate(t, root, -time.Hour) // later than any walk, whatever the clock's granule
	checked, err := Check(Spec{Root: root, Identify: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := checked.Plan().Stage(filepath.Join(t.TempDir(), "d")); !errors.Is(err, ErrPlanStale) {
		t.Errorf("Stage = %v, want ErrPlanStale", err)
	}
}
