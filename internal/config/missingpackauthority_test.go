package config

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerlock"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/testsupport"
)

// remoteSource is a pack_sources body naming a remote git pack source that no store holds.
const unfetchedRemote = "[pack_sources.rem]\ngit = 'https://example.invalid/acme/tools'\n\n"

// A selected pack whose artifact is not in the pack store (a remote never fetched) declares
// nothing the broker can see, so it must not withdraw git's authority: 2026-11-25, a branch-tracking
// `tillr` git pack that was not cached made every config-covered push ask and `yolo approve`
// refuse ("selection unknown"). The note names the pack, the resolver's exact error and the next
// step.
func TestAnUnfetchedRemotePackDoesNotWithdrawABrokersAuthority(t *testing.T) {
	writeGitUserConfigWithPacks(t, "['git', 'rem/tools']", unfetchedRemote)

	kinds, canonical, notes, err := BrokeredGrantKindsWithNotes("git")
	if err != nil || !canonical || !slices.Contains(kinds, "branch") {
		t.Fatalf("kinds = %v, canonical %t, err %v; want the branch grant despite the unfetched pack", kinds, canonical, err)
	}
	if len(notes) != 1 {
		t.Fatalf("notes = %q; want exactly one", notes)
	}
	for _, want := range []string{"rem/tools", "no installed lock pin", "yolo pack install", "yolo pack remove"} {
		if !strings.Contains(notes[0], want) {
			t.Fatalf("note %q lacks %q (the pack, the resolver's own error, the next steps)", notes[0], want)
		}
	}
	if kinds, _, err := BrokeredGrantKindsForRepo("git", "github.com/o/r"); err != nil || !slices.Contains(kinds, "branch") {
		t.Fatalf("the per-repo reader kinds = %v, err %v; want the same authority", kinds, err)
	}

	// The approval hook's reader agrees: the selection is complete, and the note is there.
	packs, notes, problems, complete := UserScopeSelectedPacksWithNotes()
	if !complete || len(problems) != 0 || len(notes) != 1 || !strings.Contains(notes[0], "lock pin") {
		t.Fatalf("approval selection: complete %t problems %q notes %q; want complete with one note", complete, problems, notes)
	}
	var sawGit bool
	for _, p := range packs {
		sawGit = sawGit || p.Name == "git"
	}
	if !sawGit {
		t.Fatalf("approval selection lost the shipped git pack: %d packs", len(packs))
	}
}

// The same with an explicit ref: the shape of a branch-tracking pack, which is what the owner's host held.
func TestAnUnfetchedRemotePackWithAnExplicitRefDoesNotWithdrawAuthority(t *testing.T) {
	writeGitUserConfigWithPacks(t, "['git', 'rem/tools']", "[pack_sources.rem]\ngit = 'https://example.invalid/acme/tools'\nref = 'main'\n\n")
	kinds, _, notes, err := BrokeredGrantKindsWithNotes("git")
	if err != nil || !slices.Contains(kinds, "branch") || len(notes) != 1 || !strings.Contains(notes[0], "has not downloaded pack") {
		t.Fatalf("kinds = %v notes %q err %v; want the grant and a note carrying the store's own error", kinds, notes, err)
	}
}

// An omitted-ref pack whose lock pin names a commit the store lacks, and one with no pin at all,
// are missing artifacts too (the fetch a launch makes is what repairs them).
func TestAPackWhoseLockedCommitIsNotInTheStoreDoesNotWithdrawAuthority(t *testing.T) {
	writeGitUserConfigWithPacks(t, "['git', 'rem/tools']", unfetchedRemote)
	if kinds, _, notes, err := BrokeredGrantKindsWithNotes("git"); err != nil || !slices.Contains(kinds, "branch") || len(notes) != 1 {
		t.Fatalf("no pin: kinds = %v notes %q err %v; want the grant and one note", kinds, notes, err)
	}

	entries, err := LoadPacks(func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	var remote PackEntry
	for _, e := range entries {
		if strings.Contains(e.Source, "example.invalid") {
			remote = e
		}
	}
	if remote.Name == "" {
		t.Fatalf("no remote entry among %+v", entries)
	}
	lock := &packsrc.Lock{}
	lock.Set(packsrc.LockEntry{Name: remote.Name, Source: remote.Source, Ref: "main", Commit: strings.Repeat("a", 40)})
	if err := lock.Save(packsrc.LockPath(paths.UserConfigPath())); err != nil {
		t.Fatal(err)
	}
	kinds, _, notes, err := BrokeredGrantKindsWithNotes("git")
	if err != nil || !slices.Contains(kinds, "branch") || len(notes) != 1 {
		t.Fatalf("pinned to a commit the store lacks: kinds = %v notes %q err %v; want the grant and one note", kinds, notes, err)
	}
}

// What can bear on git's policy still fails closed, for a missing remote exactly as for a present
// one: a pack named like a shipped pack (a present copy would shadow it), the source's own
// declaring pack, a present but invalid manifest, a profile the selection names that no readable
// pack declares (it may live in the missing pack), and the user's own `allow.git`.
func TestAMissingPackStillFailsClosedWhereItCouldBearOnGit(t *testing.T) {
	root := t.TempDir()
	broken := filepath.Join(root, "broken")
	if err := os.MkdirAll(broken, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(broken, "pack.toml"), []byte("this is [not toml"), 0o600); err != nil {
		t.Fatal(err)
	}
	shadow := filepath.Join(root, "github")
	if err := os.MkdirAll(shadow, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(shadow, "pack.toml"), []byte("this is [not toml"), 0o600); err != nil {
		t.Fatal(err)
	}
	local := "[pack_sources]\nsrc = '" + root + "'\n\n"
	for name, c := range map[string][2]string{
		"an unfetched pack named like a shipped pack": {"['git', 'rem/github']", unfetchedRemote},
		"the declaring pack is an unfetched remote":   {"['rem/git']", unfetchedRemote},
		"an invalid pack shadowing a shipped":         {"['git', 'rem/tools', 'src/github']", unfetchedRemote + local},
	} {
		t.Run(name, func(t *testing.T) {
			writeGitUserConfigWithPacks(t, c[0], c[1])
			kinds, canonical, err := BrokeredGrantKindsUsingReadablePolicy("git")
			if err == nil || !canonical || len(kinds) != 0 {
				t.Fatalf("kinds = %v, canonical %t, err %v; want a canonical error and no authority", kinds, canonical, err)
			}
			if _, _, _, complete := UserScopeSelectedPacksWithNotes(); complete {
				t.Fatalf("the approval selection reported itself complete")
			}
		})
	}

	t.Run("an active provider no readable pack declares", func(t *testing.T) {
		writeGitUserConfigWithPacks(t, "['git', 'rem/tools']", unfetchedRemote)
		appendUserConfig(t, "[active_provider]\ndefault = 'ghost'\n")
		kinds, _, err := BrokeredGrantKindsUsingReadablePolicy("git")
		if err == nil || !strings.Contains(err.Error(), "ghost") || len(kinds) != 0 {
			t.Fatalf("kinds = %v err %v; want a refusal naming the provider", kinds, err)
		}
	})
	t.Run("an invalid allow.git", func(t *testing.T) {
		writeGitUserConfigWithPacks(t, "['git', 'rem/tools']", unfetchedRemote)
		appendUserConfig(t, "[allow.git.nonsense]\n")
		if kinds, _, err := BrokeredGrantKindsUsingReadablePolicy("git"); err == nil || len(kinds) != 0 {
			t.Fatalf("kinds = %v err %v; want the invalid allow.git to refuse", kinds, err)
		}
	})
}

// appendUserConfig adds TOML to the user config writeGitUserConfigWithPacks wrote.
func appendUserConfig(t *testing.T, body string) {
	t.Helper()
	path := filepath.Join(os.Getenv("HOME"), ".config", "yolo-jail", "config.toml")
	prior, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(prior, []byte(body)...), 0o600); err != nil {
		t.Fatal(err)
	}
}

// A legacy `profile` selection naming a profile that only a pack that could not be read could declare
// refuses the read, and with nothing skipped an unknown profile is what it always was.
func TestASkippedPackMayHoldTheSelectedProfile(t *testing.T) {
	user := jsonx.NewOrderedMap()
	user.Set("profile", "ghost")
	if err := skippedProfileProblem(user, nil, nil, []string{"rem/tools"}); err == nil || !strings.Contains(err.Error(), "ghost") || !strings.Contains(err.Error(), "rem/tools") {
		t.Fatalf("err = %v; want a refusal naming the profile and the unread pack", err)
	}
	if err := skippedProfileProblem(user, nil, map[string]packload.UserProfile{"ghost": {Provider: "p"}}, []string{"rem/tools"}); err != nil {
		t.Fatalf("a profile the user declares themselves: err = %v", err)
	}
	if err := skippedProfileProblem(user, nil, nil, nil); err != nil {
		t.Fatalf("with nothing skipped: err = %v", err)
	}
}

// A fetched pack whose pinned commit is in the mirror but not checked out in the pack store
// (packsrc.ErrNotCheckedOut) must not withdraw git's authority or make UserScopeSelectedPacksWithNotes
// incomplete, and its note names `yolo pack install`.
func TestAnUncheckedOutFetchedPackCommitDoesNotWithdrawAuthority(t *testing.T) {
	home := t.TempDir()
	remote := filepath.Join(home, "tillr-remote")
	if err := os.MkdirAll(filepath.Join(remote, "tillr"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(remote, "tillr", "pack.json"), []byte(`{"name":"tillr"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = remote
		cmd.Env = testsupport.HermeticGitEnv(packsrc.CleanGitEnv(os.Environ()))
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	runGit("init", "-q", "-b", "main")
	runGit("add", "-A")
	runGit("-c", "user.name=t", "-c", "user.email=t@e", "commit", "-qm", "init")
	commit := runGit("rev-parse", "HEAD")

	writeGitUserConfigWithPacks(t, "['git', 'rem/tillr']", "[pack_sources.rem]\ngit = 'file://"+remote+"'\nref = '"+commit+"'\n\n")
	store := packsrc.LaunchStore(paths.PacksDir())
	addr, err := packsrc.Parse("git+file://" + remote + "//tillr?ref=" + commit)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(addr.Repo))
	mirrorDir := filepath.Join(paths.PacksDir(), "mirrors", "tillr-remote-"+hex.EncodeToString(sum[:6]))
	if err := os.MkdirAll(filepath.Dir(mirrorDir), 0o700); err != nil {
		t.Fatal(err)
	}
	runGit("clone", "--mirror", "--quiet", remote, mirrorDir)
	if _, err := store.ResolveExisting(addr, "rem/tillr"); err == nil || !strings.Contains(err.Error(), "not checked out in the pack store") {
		t.Fatalf("expected ErrNotCheckedOut from ResolveExisting, got %v", err)
	}

	kinds, canonical, notes, err := BrokeredGrantKindsWithNotes("git")
	if err != nil || !canonical || !slices.Contains(kinds, "branch") {
		t.Fatalf("kinds = %v, canonical %t, err %v; want branch grant despite unchecked-out commit", kinds, canonical, err)
	}
	if len(notes) != 1 || !strings.Contains(notes[0], "not checked out in the pack store") || !strings.Contains(notes[0], "yolo pack install") {
		t.Fatalf("notes = %q; want ErrNotCheckedOut and yolo pack install", notes)
	}

	packs, notes, problems, complete := UserScopeSelectedPacksWithNotes()
	if !complete || len(problems) != 0 || len(notes) != 1 || !strings.Contains(notes[0], "yolo pack install") {
		t.Fatalf("UserScopeSelectedPacksWithNotes: complete=%t problems=%q notes=%q", complete, problems, notes)
	}
	var sawGit bool
	for _, p := range packs {
		sawGit = sawGit || p.Name == "git"
	}
	if !sawGit {
		t.Fatalf("UserScopeSelectedPacksWithNotes lost git pack: %d packs", len(packs))
	}
}

// setupLocalCloneWorkingTreeFallback configures a `local` clone pack whose launch record
// selects CopyWorkingTree, but whose clone directory cannot be staged (so ResolveWorkingTree
// returns WorkingTreeFallback) while origin is uncached in the pack store.
func setupLocalCloneWorkingTreeFallback(t *testing.T, packSlug string, extraPacks ...string) (clone string, entryName string) {
	t.Helper()
	clone = filepath.Join(t.TempDir(), "missing-clone")
	gitURL := "https://example.invalid/" + packSlug
	entryName = packSlug
	packs := []string{`"git"`, `{ git = "` + gitURL + `", ref = "main", local = "` + clone + `" }`}
	packs = append(packs, extraPacks...)
	writeGitUserConfigWithPacks(t, "["+strings.Join(packs, ", ")+"]", "")

	store := &packsrc.Store{Dir: paths.PacksDir(), Getenv: noPackRoot}
	if err := store.SaveLocalCopyRecord(packsrc.LocalCopyDecision{
		Name:  entryName,
		Ref:   "main",
		Clone: clone,
		Copy:  packsrc.CopyWorkingTree,
	}); err != nil {
		t.Fatalf("SaveLocalCopyRecord: %v", err)
	}
	return clone, entryName
}

// When a local-clone pack falls back from ResolveWorkingTree to an uncached origin, broker
// authority reads allow in-line fetch (when MissingPackFetchEnabled and !brokerlock.Held) and
// otherwise skip the pack under ID-14 with a loud note naming the pack, why the working tree
// fell back, and the origin fetch/cache error.
func TestLocalCloneWorkingTreeFallbackOriginMissAlignsWithID14(t *testing.T) {
	t.Run("skips under ID-14 when fetch is not enabled", func(t *testing.T) {
		clone, name := setupLocalCloneWorkingTreeFallback(t, "fixture/loc")

		kinds, canonical, notes, err := BrokeredGrantKindsWithNotes("git")
		if err != nil || !canonical || !slices.Contains(kinds, "branch") {
			t.Fatalf("kinds=%v canonical=%t err=%v; want branch grant despite working-tree fallback to uncached origin", kinds, canonical, err)
		}
		if len(notes) != 1 {
			t.Fatalf("notes=%q; want 1 note", notes)
		}
		for _, want := range []string{name, "was not staged", clone, "has not downloaded pack"} {
			if !strings.Contains(notes[0], want) {
				t.Fatalf("note %q lacks %q", notes[0], want)
			}
		}

		packs, unotes, problems, complete := UserScopeSelectedPacksWithNotes()
		if !complete || len(problems) != 0 || len(unotes) != 1 {
			t.Fatalf("UserScopeSelectedPacksWithNotes: complete=%t problems=%q notes=%q", complete, problems, unotes)
		}
		for _, want := range []string{name, "was not staged", "has not downloaded pack"} {
			if !strings.Contains(unotes[0], want) {
				t.Fatalf("approval note %q lacks %q", unotes[0], want)
			}
		}
		var sawGit bool
		for _, p := range packs {
			sawGit = sawGit || p.Name == "git"
		}
		if !sawGit {
			t.Fatalf("UserScopeSelectedPacksWithNotes lost git pack")
		}
	})

	t.Run("skips with both fallback and fetch errors when in-line fetch fails", func(t *testing.T) {
		_, name := setupLocalCloneWorkingTreeFallback(t, "fixture/loc")
		enableFetchForTest(t, func(PackEntry) error {
			return errors.New("network unreachable")
		})

		kinds, canonical, notes, err := BrokeredGrantKindsWithNotes("git")
		if err != nil || !canonical || !slices.Contains(kinds, "branch") {
			t.Fatalf("kinds=%v canonical=%t err=%v; want branch grant", kinds, canonical, err)
		}
		if len(notes) != 1 {
			t.Fatalf("notes=%q; want 1 note", notes)
		}
		for _, want := range []string{name, "was not staged", "has not downloaded pack", "Fetching it failed: network unreachable"} {
			if !strings.Contains(notes[0], want) {
				t.Fatalf("note %q lacks %q", notes[0], want)
			}
		}
	})

	t.Run("fetches in line when MissingPackFetchEnabled and !brokerlock.Held", func(t *testing.T) {
		clone, name := setupLocalCloneWorkingTreeFallback(t, "fixture/loc")
		// Prepare a real git repo in clone so when the mock fetch updates the local-copy record
		// (or resolves origin), the pack becomes readable. Here the mock fetch repairs the clone
		// and re-records CopyWorkingTree, simulating a successful in-line fetch/recovery.
		fetches := 0
		enableFetchForTest(t, func(entry PackEntry) error {
			fetches++
			if entry.Name != name {
				return errors.New("unexpected entry: " + entry.Name)
			}
			if err := os.MkdirAll(clone, 0o755); err != nil {
				return err
			}
			if err := os.WriteFile(filepath.Join(clone, "pack.json"), []byte(`{"name":"loc"}`), 0o600); err != nil {
				return err
			}
			runGit := func(args ...string) {
				cmd := exec.Command("git", args...)
				cmd.Dir = clone
				cmd.Env = testsupport.HermeticGitEnv(packsrc.CleanGitEnv(os.Environ()))
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("git %v: %v\n%s", args, err, out)
				}
			}
			runGit("init", "-q", "-b", "main")
			runGit("add", "-A")
			runGit("-c", "user.name=t", "-c", "user.email=t@e", "commit", "-qm", "init")
			return nil
		})

		kinds, canonical, notes, err := BrokeredGrantKindsWithNotes("git")
		if err != nil || !canonical || !slices.Contains(kinds, "branch") || len(notes) != 0 {
			t.Fatalf("kinds=%v canonical=%t notes=%q err=%v; want branch grant with 0 notes after in-line fetch", kinds, canonical, notes, err)
		}
		if fetches != 1 {
			t.Fatalf("fetches = %d, want 1", fetches)
		}
	})

	t.Run("does not fetch under brokerlock.Held and skips with lock note", func(t *testing.T) {
		_, name := setupLocalCloneWorkingTreeFallback(t, "fixture/loc")
		fetches := 0
		enableFetchForTest(t, func(PackEntry) error {
			fetches++
			return nil
		})

		err := brokerlock.WithTransaction(t.TempDir(), func() error {
			kinds, canonical, notes, err := BrokeredGrantKindsWithNotes("git")
			if err != nil || !canonical || !slices.Contains(kinds, "branch") {
				t.Fatalf("kinds=%v canonical=%t err=%v; want branch grant under brokerlock", kinds, canonical, err)
			}
			if len(notes) != 1 {
				t.Fatalf("notes=%q; want 1 note", notes)
			}
			for _, want := range []string{name, "was not staged", "has not downloaded pack", "another broker step is running"} {
				if !strings.Contains(notes[0], want) {
					t.Fatalf("note %q lacks %q", notes[0], want)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if fetches != 0 {
			t.Fatalf("fetches = %d under brokerlock.Held, want 0", fetches)
		}
	})
}

// All ID-14 guards stay intact for local-clone WorkingTreeFallback origin misses: never skip
// namedLikeAShippedPack, duplicate entries, profile-providing packs (skippedProfileProblem), or
// local-clone packs that did not fall back from ResolveWorkingTree.
func TestLocalCloneWorkingTreeFallbackGuardsFailClosed(t *testing.T) {
	t.Run("namedLikeAShippedPack fails closed", func(t *testing.T) {
		setupLocalCloneWorkingTreeFallback(t, "fixture/github")
		kinds, canonical, err := BrokeredGrantKindsUsingReadablePolicy("git")
		if err == nil || !canonical || len(kinds) != 0 {
			t.Fatalf("kinds=%v canonical=%t err=%v; want fail-closed error", kinds, canonical, err)
		}
		if _, _, _, complete := UserScopeSelectedPacksWithNotes(); complete {
			t.Fatalf("UserScopeSelectedPacksWithNotes reported complete for pack named like shipped pack")
		}
	})

	t.Run("duplicate entry fails closed", func(t *testing.T) {
		clone := filepath.Join(t.TempDir(), "missing-clone")
		first := `{ name = "dup", git = "https://example.invalid/fixture/loc1", ref = "main", local = "` + clone + `" }`
		second := `{ name = "dup", git = "https://example.invalid/fixture/loc2", ref = "main", local = "` + clone + `" }`
		writeGitUserConfigWithPacks(t, `["git", `+first+`, `+second+`]`, "")
		store := &packsrc.Store{Dir: paths.PacksDir(), Getenv: noPackRoot}
		if err := store.SaveLocalCopyRecord(packsrc.LocalCopyDecision{
			Name: "dup", Ref: "main", Clone: clone, Copy: packsrc.CopyWorkingTree,
		}); err != nil {
			t.Fatal(err)
		}

		kinds, canonical, err := BrokeredGrantKindsUsingReadablePolicy("git")
		if err == nil || !canonical || len(kinds) != 0 {
			t.Fatalf("kinds=%v canonical=%t err=%v; want fail-closed error for duplicate entry", kinds, canonical, err)
		}
		if _, _, _, complete := UserScopeSelectedPacksWithNotes(); complete {
			t.Fatalf("UserScopeSelectedPacksWithNotes reported complete for duplicate entry")
		}
	})

	t.Run("skippedProfileProblem fails closed", func(t *testing.T) {
		clone := filepath.Join(t.TempDir(), "missing-clone")
		name := "fixture/loc"
		writeGitUserConfigWithPacks(t, `["git", { git = "https://example.invalid/fixture/loc", ref = "main", local = "`+clone+`" }]`, "[active_provider]\ndefault = 'ghost'\n\n")
		store := &packsrc.Store{Dir: paths.PacksDir(), Getenv: noPackRoot}
		if err := store.SaveLocalCopyRecord(packsrc.LocalCopyDecision{
			Name: name, Ref: "main", Clone: clone, Copy: packsrc.CopyWorkingTree,
		}); err != nil {
			t.Fatal(err)
		}

		kinds, _, err := BrokeredGrantKindsUsingReadablePolicy("git")
		if err == nil || !strings.Contains(err.Error(), "ghost") || len(kinds) != 0 {
			t.Fatalf("kinds=%v err=%v; want refusal naming active_provider ghost", kinds, err)
		}

		user := jsonx.NewOrderedMap()
		user.Set("profile", "ghost")
		if perr := skippedProfileProblem(user, nil, nil, []string{name}); perr == nil || !strings.Contains(perr.Error(), "ghost") || !strings.Contains(perr.Error(), name) {
			t.Fatalf("skippedProfileProblem err=%v; want refusal naming profile ghost and skipped pack %s", perr, name)
		}
	})

	t.Run("local clone without WorkingTreeFallback is skipped when origin is absent", func(t *testing.T) {
		clone := filepath.Join(t.TempDir(), "missing-clone")
		writeGitUserConfigWithPacks(t, `["git", { git = "https://example.invalid/fixture/loc", ref = "main", local = "`+clone+`" }]`, "")
		// No LocalCopyRecord -> ResolveWorkingTree returns (nil, ""), so WorkingTreeFallback is "".
		// Origin is unfetched (ErrNotFetched), so ID-14 still skips the unrelated pack with a note.
		kinds, canonical, notes, err := BrokeredGrantKindsWithNotes("git")
		if err != nil || !canonical || !slices.Contains(kinds, "branch") || len(notes) != 1 || !strings.Contains(notes[0], "fixture/loc") {
			t.Fatalf("kinds=%v canonical=%t notes=%q err=%v; want branch grant and note naming fixture/loc", kinds, canonical, notes, err)
		}
		if _, uNotes, problems, complete := UserScopeSelectedPacksWithNotes(); !complete || len(problems) != 0 || len(uNotes) != 1 {
			t.Fatalf("UserScopeSelectedPacksWithNotes: complete=%t problems=%q notes=%q", complete, problems, uNotes)
		}
	})
}
