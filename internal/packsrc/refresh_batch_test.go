package packsrc

import (
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Packs that omit their ref ask one repository for its default branch once, not once each.
func TestRefreshAsksForTheDefaultBranchOncePerRepository(t *testing.T) {
	f := newRefreshFixture(t)
	commitFile(t, f.repo, "a/pack.json", `{"name":"a"}`)
	commitFile(t, f.repo, "b/pack.json", `{"name":"b"}`)
	git, ran, _ := recordingGit(t)
	f.store.Git = git
	outs := f.refresh(t, false,
		RefreshPack{Name: "root", Source: "git+file://" + f.repo, AllowDefaultRef: true},
		RefreshPack{Name: "a", Source: "git+file://" + f.repo + "//a", AllowDefaultRef: true},
		RefreshPack{Name: "b", Source: "git+file://" + f.repo + "//b", AllowDefaultRef: true})
	for _, o := range outs {
		if o.Err != nil || o.FetchErr != nil || o.Ref != "main" || o.Commit != f.head(t) {
			t.Errorf("outcome = %+v, want the default branch's head", o)
		}
	}
	if n := ran("ls-remote"); n != 1 {
		t.Errorf("ls-remote requests = %d, want 1 for three packs of one repository", n)
	}
	if n := ran("fetch"); n > 1 {
		t.Errorf("fetches = %d, want one for the repository", n)
	}
}

// Packs in separate subdirectories of one repository at one commit are checked out together, and each
// still gets a complete tree of its own holding only its subdirectory.
func TestRefreshChecksOutOneRepositorysPacksTogether(t *testing.T) {
	f := newRefreshFixture(t)
	for _, n := range []string{"packs/a", "packs/b", "c"} {
		commitFile(t, f.repo, n+"/pack.json", `{"name":"x"}`)
	}
	head := f.head(t)
	git, ran, reset := recordingGit(t)
	f.store.Git = git
	src := func(sub string) string { return "git+file://" + f.repo + "//" + sub + "?ref=main" }
	packs := []RefreshPack{{Name: "a", Source: src("packs/a")}, {Name: "b", Source: src("packs/b")}, {Name: "c", Source: src("c")}}
	for _, o := range f.refresh(t, false, packs...) {
		if o.Err != nil || o.Commit != head {
			t.Fatalf("outcome = %+v, want %s", o, head)
		}
	}
	if n := ran("checkout"); n != 1 {
		t.Errorf("checkouts = %d, want 1 for three packs at one commit", n)
	}
	for _, sub := range []string{"packs/a", "packs/b", "c"} {
		a := Addr{Repo: "file://" + f.repo, Path: sub, Ref: "main"}
		if !f.store.TreeComplete(a, head) {
			t.Errorf("%s has no complete tree", sub)
		}
		tree := f.store.treeDir(a, head)
		if _, err := os.Stat(filepath.Join(tree, sub, "pack.json")); err != nil {
			t.Errorf("%s: %v", sub, err)
		}
		if sub != "c" {
			if _, err := os.Stat(filepath.Join(tree, "c")); !os.IsNotExist(err) {
				t.Errorf("%s's tree holds another pack's directory (err %v)", sub, err)
			}
		}
	}
	if left, _ := filepath.Glob(filepath.Join(f.store.Dir, "trees", "*staging*")); len(left) != 0 {
		t.Errorf("left staging directories: %v", left)
	}
	reset()
	f.refresh(t, false, packs...)
	if n := ran("checkout"); n != 0 {
		t.Errorf("a second refresh at the same commit ran %d checkouts, want 0", n)
	}
}

// A pack naming a directory the commit lacks fails alone: the packs checked out beside it are whole.
func TestRefreshTogetherKeepsABadSubdirectoryToItself(t *testing.T) {
	f := newRefreshFixture(t)
	commitFile(t, f.repo, "a/pack.json", `{"name":"a"}`)
	commitFile(t, f.repo, "a/nested/pack.json", `{"name":"n"}`)
	commitFile(t, f.repo, "b/pack.json", `{"name":"b"}`)
	src := func(sub string) string { return "git+file://" + f.repo + "//" + sub + "?ref=main" }
	outs := f.refresh(t, false,
		RefreshPack{Name: "a", Source: src("a")}, RefreshPack{Name: "gone", Source: src("gone")},
		RefreshPack{Name: "nested", Source: src("a/nested")}, RefreshPack{Name: "b", Source: src("b")})
	for i, o := range outs {
		if bad := i == 1; (o.Err != nil) != bad {
			t.Errorf("pack %d: err = %v, want a failure only for the missing directory", i, o.Err)
		}
	}
}

// A pack that omits its ref and packs on held branches share one ls-remote, whether or not a branch moved.
func TestRefreshAsksForTheDefaultBranchAndHeldBranchesInOneRequest(t *testing.T) {
	f := newRefreshFixture(t)
	gitIn(t, f.repo, "branch", "dev")
	dev := RefreshPack{Name: "dev", Source: f.source("dev")}
	// A pack newly added with no ref: once locked, a launch keeps its commit and asks for no default branch.
	omitted := func(name string) RefreshPack {
		return RefreshPack{Name: name, Source: "git+file://" + f.repo, AllowDefaultRef: true}
	}
	f.refresh(t, false, dev, RefreshPack{Name: "main", Source: f.source("main")})
	first := f.head(t)
	git, ran, reset := recordingGit(t)
	f.store.Git = git

	check := func(what string, fetches int, want map[string]string, outs []Outcome) {
		t.Helper()
		for _, o := range outs {
			if o.Err != nil || o.FetchErr != nil || o.Commit != want[o.Name] {
				t.Errorf("%s: outcome = %+v, want %s", what, o, want[o.Name])
			}
		}
		if l, n := ran("ls-remote"), ran("fetch"); l != 1 || n != fetches {
			t.Errorf("%s: ls-remote=%d fetch=%d, want 1/%d", what, l, n, fetches)
		}
		reset()
	}
	check("nothing moved", 0, map[string]string{"o1": first, "dev": first}, f.refresh(t, false, omitted("o1"), dev))

	gitIn(t, f.repo, "checkout", "-q", "dev")
	moved := commitFile(t, f.repo, "dev.txt", "dev")
	gitIn(t, f.repo, "checkout", "-q", "main")
	check("dev moved", 1, map[string]string{"o2": first, "dev": moved}, f.refresh(t, false, dev, omitted("o2")))

	main := commitFile(t, f.repo, "main.txt", "main")
	check("main moved", 1, map[string]string{"o3": main, "dev": moved}, f.refresh(t, false, dev, omitted("o3")))
}

// The one request answers for the held branch even when the remote names no default branch, and when it
// fails, the held branch runs its held copy and the remote is not asked again.
func TestRefreshMixedRequestKeepsEachPacksOwnFailure(t *testing.T) {
	for name, tc := range map[string]struct {
		spoil    func(*testing.T, *refreshFixture)
		fetchErr bool
	}{
		"detached HEAD": {func(t *testing.T, f *refreshFixture) { gitIn(t, f.repo, "checkout", "-q", "--detach") }, false},
		"unreachable":   {func(t *testing.T, f *refreshFixture) { f.breakRemote(t) }, true},
	} {
		t.Run(name, func(t *testing.T) {
			f := newRefreshFixture(t)
			named := RefreshPack{Name: "named", Source: f.source("main")}
			f.refresh(t, false, named)
			head := f.head(t)
			tc.spoil(t, f)
			git, ran, _ := recordingGit(t)
			f.store.Git = git
			outs := f.refresh(t, false, RefreshPack{Name: "omitted", Source: "git+file://" + f.repo, AllowDefaultRef: true}, named)
			if outs[0].Err == nil || !strings.Contains(outs[0].Err.Error(), "default branch") {
				t.Errorf("omitted: err = %v, want the default-branch failure", outs[0].Err)
			}
			if o := outs[1]; o.Err != nil || (o.FetchErr != nil) != tc.fetchErr || o.Commit != head {
				t.Errorf("named: outcome = %+v, want the held %s (refresh failure %v)", o, head, tc.fetchErr)
			}
			if n := ran("ls-remote"); n != 1 {
				t.Errorf("ls-remote ran %d times, want 1", n)
			}
		})
	}
}

// treeContents is every path under tree with its mode and content (a symlink's target), without the store's
// own bookkeeping files.
func treeContents(t *testing.T, tree string) map[string]string {
	t.Helper()
	got := map[string]string{}
	err := filepath.WalkDir(tree, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(tree, p)
		if rel == treeCompleteMarker || rel == TreeMetaFile {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		body := ""
		switch {
		case d.Type()&fs.ModeSymlink != 0:
			body, err = os.Readlink(p)
		case d.Type().IsRegular():
			var data []byte
			data, err = os.ReadFile(p)
			body = string(data)
		}
		got[rel] = info.Mode().String() + " " + body
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// A repository-root pack, a subdirectory pack and a pack nested in it at one commit take one checkout,
// and each tree is what a checkout of that pack alone writes, sharing no file with another's.
func TestRefreshChecksOutOverlappingPacksTogether(t *testing.T) {
	for name, tc := range map[string]struct {
		subs      []string
		attrs     string
		checkouts int
	}{
		// A root .gitattributes sits above every nested pack, so each of them is checked out alone: one
		// shared checkout for the root, and one for each of the three.
		"root and subdirectories": {[]string{"", "a", "a/nested", "b"}, "* text=auto\n", 4},
		"root listed last":        {[]string{"a", ""}, "", 1},
		"nested without the root": {[]string{"a/nested", "a", "b"}, "", 1},
		// A root .gitattributes that converts files would change a subdirectory's bytes.
		"converting attributes": {[]string{"", "a"}, "*.txt eol=crlf\n", 2},
	} {
		t.Run(name, func(t *testing.T) {
			f := newRefreshFixture(t)
			if tc.attrs != "" {
				commitFile(t, f.repo, ".gitattributes", tc.attrs)
			}
			for _, d := range []string{"a", "a/nested", "b"} {
				commitFile(t, f.repo, d+"/pack.json", `{"name":"x"}`)
			}
			commitFile(t, f.repo, "a/note.txt", "one\ntwo\n")
			if err := os.WriteFile(filepath.Join(f.repo, "a/run.sh"), []byte("#!/bin/sh\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("run.sh", filepath.Join(f.repo, "a/link")); err != nil {
				t.Fatal(err)
			}
			head := commitFile(t, f.repo, "top.txt", "top")

			addr := func(sub string) Addr { return Addr{Repo: "file://" + f.repo, Path: sub, Ref: "main"} }
			packs := make([]RefreshPack, len(tc.subs))
			want := make([]map[string]string, len(tc.subs))
			for i, sub := range tc.subs {
				src := "git+file://" + f.repo
				if sub != "" {
					src += "//" + sub
				}
				packs[i] = RefreshPack{Name: "p" + strings.ReplaceAll(sub, "/", "-"), Source: src + "?ref=main"}
				alone := &Store{Dir: t.TempDir(), Getenv: noStagedTree}
				if _, err := alone.Refresh(packs[i:i+1], RefreshOptions{LockPath: filepath.Join(t.TempDir(), "l.json")}); err != nil {
					t.Fatal(err)
				}
				want[i] = treeContents(t, alone.treeDir(addr(sub), head))
			}

			git, ran, _ := recordingGit(t)
			f.store.Git = git
			for _, o := range f.refresh(t, false, packs...) {
				if o.Err != nil || o.Commit != head {
					t.Fatalf("outcome = %+v, want %s", o, head)
				}
			}
			if n := ran("checkout"); n != tc.checkouts {
				t.Errorf("checkouts = %d, want %d", n, tc.checkouts)
			}
			var seen []os.FileInfo
			for i, sub := range tc.subs {
				tree := f.store.treeDir(addr(sub), head)
				if !f.store.TreeComplete(addr(sub), head) {
					t.Errorf("%q has no complete tree", sub)
				}
				if got := treeContents(t, tree); !maps.Equal(got, want[i]) {
					t.Errorf("%q's tree = %v\nwant what a checkout of it alone holds: %v", sub, got, want[i])
				}
				info, err := os.Stat(filepath.Join(tree, sub, "pack.json"))
				if err != nil {
					t.Fatal(err)
				}
				for _, other := range seen {
					if os.SameFile(info, other) {
						t.Errorf("%q's pack.json is another tree's file", sub)
					}
				}
				seen = append(seen, info)
			}
			if left, _ := filepath.Glob(filepath.Join(f.store.Dir, "trees", "*staging*")); len(left) != 0 {
				t.Errorf("left staging directories: %v", left)
			}
		})
	}
}
