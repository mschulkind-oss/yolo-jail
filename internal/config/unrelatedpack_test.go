package config

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

// writeGitUserConfigWithPacks writes a user config selecting packs (a TOML array body) beside a
// canonical `allow.git` that grants the push capability on request.
func writeGitUserConfigWithPacks(t *testing.T, packs, sources string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	dir := filepath.Join(home, ".config", "yolo-jail")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	body := "packs = " + packs + "\n" + sources + "[allow.git]\nalways = ['fetch']\non_request = ['push']\n"
	if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(packload.ReleaseEmbedded)
}

// A selected pack whose LOCAL source directory is gone declares nothing, so it cannot bear on a
// broker's write authority and must not withdraw it (2026-11-24: a removed `tillr` source cost a
// workspace its standing git push grant). Repairing or deselecting the pack changes the very
// next read, since each read resolves the selection afresh.
func TestAnUnrelatedPackWhoseLocalSourceIsGoneDoesNotWithdrawABrokersAuthority(t *testing.T) {
	root := t.TempDir()
	gone := filepath.Join(root, "gone")
	writeGitUserConfigWithPacks(t, "['git', 'src/gone']", "[pack_sources]\nsrc = '"+root+"'\n\n")

	kinds, canonical, notes, err := BrokeredGrantKindsWithNotes("git")
	if err != nil || !canonical || !slices.Contains(kinds, "branch") {
		t.Fatalf("kinds = %v, canonical %t, err %v; want the branch grant despite the vanished pack", kinds, canonical, err)
	}
	if len(notes) != 1 || !strings.Contains(notes[0], "gone") || !strings.Contains(notes[0], gone) || !strings.Contains(notes[0], "yolo pack remove") {
		t.Fatalf("notes = %q; want one naming the pack, its missing source and the next step", notes)
	}
	if kinds, _, err := BrokeredGrantKindsUsingReadablePolicy("git"); err != nil || !slices.Contains(kinds, "branch") {
		t.Fatalf("the plain reader kinds = %v, err %v; want the same authority", kinds, err)
	}
	if kinds, _, err := BrokeredGrantKindsForRepo("git", "github.com/o/r"); err != nil || !slices.Contains(kinds, "branch") {
		t.Fatalf("the per-repo reader kinds = %v, err %v; want the same authority", kinds, err)
	}

	// The directory comes back with a manifest the reader cannot parse: under OQ-BSR1 / BSR-D4,
	// broker authority reads skip the unreadable unrelated pack with a loud note and keep the grant.
	if err := os.MkdirAll(gone, 0o700); err != nil {
		t.Fatal(err)
	}
	manifest := filepath.Join(gone, "pack.toml")
	if err := os.WriteFile(manifest, []byte("this is [not toml"), 0o600); err != nil {
		t.Fatal(err)
	}
	if kinds, _, notes, err := BrokeredGrantKindsWithNotes("git"); err != nil || !slices.Contains(kinds, "branch") || len(notes) != 1 || !strings.Contains(notes[0], "src/gone") || !strings.Contains(notes[0], "pack.toml") || !strings.Contains(notes[0], "yolo pack remove") {
		t.Fatalf("an unreadable unrelated local pack: kinds = %v notes = %q err = %v; want the branch grant and a loud note", kinds, notes, err)
	}
	// Repaired: the very next read has the grant and nothing to disclose.
	if err := os.Remove(manifest); err != nil {
		t.Fatal(err)
	}
	if kinds, _, notes, err := BrokeredGrantKindsWithNotes("git"); err != nil || !slices.Contains(kinds, "branch") || len(notes) != 0 {
		t.Fatalf("after repair: kinds = %v notes = %q err %v; want the grant and no note", kinds, notes, err)
	}
	// Deselected: the next read restores the authority with nothing to disclose.
	writeGitUserConfigWithPacks(t, "['git']", "")
	kinds, _, notes, err = BrokeredGrantKindsWithNotes("git")
	if err != nil || !slices.Contains(kinds, "branch") || len(notes) != 0 {
		t.Fatalf("after deselecting: kinds = %v notes = %q err %v; want the grant and no note", kinds, notes, err)
	}
}

// What can bear on the source's policy still fails closed: a pack that fails to resolve for any
// non-manifest reason (e.g., an escaping symlink / confinement refusal), a pack named like a
// shipped pack, a duplicate pack entry, or the declaring pack itself.
func TestAnUnresolvedPackThatMightDeclareStillWithdrawsABrokersAuthority(t *testing.T) {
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
		"a duplicate pack with an invalid manifest": {"['git', 'src/broken', 'src/broken']", local},
		"an invalid pack shadowing a shipped":       {"['git', 'src/github']", local},
		"a vanished pack shadowing a shipped":       {"['git', 'src/nonexistent_shipped']", local},
		"the declaring pack itself is missing":      {"['src/git']", local},
	} {
		if name == "a vanished pack shadowing a shipped" {
			c[0] = "['git', 'src/claude']"
		}
		t.Run(name, func(t *testing.T) {
			writeGitUserConfigWithPacks(t, c[0], c[1])
			kinds, canonical, err := BrokeredGrantKindsUsingReadablePolicy("git")
			if err == nil || !canonical || len(kinds) != 0 {
				t.Fatalf("kinds = %v, canonical %t, err %v; want a canonical error and no authority", kinds, canonical, err)
			}
		})
	}
}

// Regression test for the 2026-12-10 production outage: an unrelated pack whose pack.toml has
// declaration errors in [[loophole]] and [[env]] must not prevent broker authority readers from
// reading allow.git / allow.github, while strict non-broker readers still fail closed.
func TestABrokenPackManifestWithDeclarationErrorsDoesNotWithdrawBrokerPolicy(t *testing.T) {
	root := t.TempDir()
	flapboard := filepath.Join(root, "flapboard")
	if err := os.MkdirAll(flapboard, 0o700); err != nil {
		t.Fatal(err)
	}
	brokenManifest := `name = "flapboard"

[[loophole]]
name = "flapboard"

[[env]]
bad_key = "nope"
`
	if err := os.WriteFile(filepath.Join(flapboard, "pack.toml"), []byte(brokenManifest), 0o600); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	dir := filepath.Join(home, ".config", "yolo-jail")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	body := "packs = ['git', 'github', 'src/flapboard']\n[pack_sources]\nsrc = '" + root + "'\n\n" +
		"[allow.git]\nalways = ['fetch']\non_request = ['push']\n\n" +
		"[allow.github]\nalways = ['read']\non_request = ['create_pr']\n"
	if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(packload.ReleaseEmbedded)

	kinds, canonical, notes, err := BrokeredGrantKindsWithNotes("git")
	if err != nil || !canonical || !slices.Contains(kinds, "branch") {
		t.Fatalf("BrokeredGrantKindsWithNotes(git): kinds=%v canonical=%t err=%v; want branch grant", kinds, canonical, err)
	}
	if len(notes) != 1 || !strings.Contains(notes[0], "src/flapboard") {
		t.Fatalf("notes = %q; want one naming src/flapboard", notes)
	}
	if kinds, _, err := BrokeredGrantKindsUsingReadablePolicy("git"); err != nil || !slices.Contains(kinds, "branch") {
		t.Fatalf("BrokeredGrantKindsUsingReadablePolicy(git): kinds=%v err=%v", kinds, err)
	}
	if kinds, _, err := BrokeredGrantKindsForRepo("git", "github.com/o/r"); err != nil || !slices.Contains(kinds, "branch") {
		t.Fatalf("BrokeredGrantKindsForRepo(git): kinds=%v err=%v", kinds, err)
	}
	if kinds, _, err := BrokeredGrantKindsForRepo("github", "github.com/o/r"); err != nil || !slices.Contains(kinds, "create-pr") {
		t.Fatalf("BrokeredGrantKindsForRepo(github): kinds=%v err=%v", kinds, err)
	}
	packs, selNotes, problems, complete := UserScopeSelectedPacksWithNotes()
	if !complete || len(problems) != 0 || len(selNotes) != 1 || !strings.Contains(selNotes[0], "src/flapboard") {
		t.Fatalf("UserScopeSelectedPacksWithNotes: complete=%t problems=%q notes=%q", complete, problems, selNotes)
	}
	if len(packs) < 2 {
		t.Fatalf("UserScopeSelectedPacksWithNotes: got %d packs, want git and github", len(packs))
	}
	// Strict non-broker selection must still fail closed.
	if _, strictComplete := UserScopeSelectedPacks(); strictComplete {
		t.Fatal("UserScopeSelectedPacks reported complete=true despite broken pack.toml")
	}
}
