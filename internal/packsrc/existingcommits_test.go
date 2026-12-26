package packsrc

import "testing"

// TestExistingCommitsMatchesResolveExisting pins the batch lookup to the single-address path: each
// address gets the commit storeCommit resolves, and an unknown ref gets "".
func TestExistingCommitsMatchesResolveExisting(t *testing.T) {
	repo := gitRepo(t, map[string]string{"pack.json": `{"name":"p"}`})
	store := &Store{Dir: t.TempDir(), Getenv: noStagedTree}
	main := mustParse(t, "git+file://"+repo+"?ref=main")
	if _, err := store.Sync(main); err != nil {
		t.Fatal(err)
	}
	want, err := store.storeCommit(main)
	if err != nil {
		t.Fatal(err)
	}
	unknown := mustParse(t, "git+file://"+repo+"?ref=nosuch")
	got, err := store.ExistingCommits([]Addr{main, unknown})
	if err != nil {
		t.Fatal(err)
	}
	if got[0] != want {
		t.Errorf("ExistingCommits = %q, want the stored commit %q", got[0], want)
	}
	if got[1] != "" {
		t.Errorf("an unknown ref answered %q, want empty", got[1])
	}
}
