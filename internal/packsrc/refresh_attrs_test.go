package packsrc

import (
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// An ancestor .gitattributes rule that sets the line endings, with a git configuration that converts
// them, changes a nested pack's bytes in the shared checkout. A nested pack refreshed beside a root pack
// must hold exactly the bytes a checkout of it alone writes.
func TestRefreshAncestorEOLRuleMatchesAloneCheckout(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "gitconfig")
	if err := os.WriteFile(cfg, []byte("[core]\n\tautocrlf = true\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", cfg)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")

	f := newRefreshFixture(t)
	commitFile(t, f.repo, ".gitattributes", "* eol=lf\n")
	commitFile(t, f.repo, "a/pack.json", `{"name":"a"}`)
	commitFile(t, f.repo, "a/note.txt", "one\ntwo\n")
	head := f.head(t)

	addr := Addr{Repo: "file://" + f.repo, Path: "a", Ref: "main"}
	src := "git+file://" + f.repo + "//a?ref=main"
	alone := &Store{Dir: t.TempDir(), Getenv: noStagedTree}
	if _, err := alone.Refresh([]RefreshPack{{Name: "a", Source: src}},
		RefreshOptions{LockPath: filepath.Join(t.TempDir(), "l.json")}); err != nil {
		t.Fatal(err)
	}
	want := treeContents(t, alone.treeDir(addr, head))
	if !strings.Contains(want["a/note.txt"], "\r\n") {
		t.Fatalf("the converting configuration did not convert the alone checkout: %q", want["a/note.txt"])
	}

	packs := []RefreshPack{
		{Name: "root", Source: "git+file://" + f.repo + "?ref=main"},
		{Name: "a", Source: src},
	}
	for _, o := range f.refresh(t, false, packs...) {
		if o.Err != nil || o.Commit != head {
			t.Fatalf("outcome = %+v, want %s", o, head)
		}
	}
	if got := treeContents(t, f.store.treeDir(addr, head)); !maps.Equal(got, want) {
		t.Errorf("nested pack's tree = %v\nwant what a checkout of it alone holds: %v", got, want)
	}
}
