package gitbroker

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/jailhistory"
)

// An unrelated selected pack whose local source is gone must not withdraw the git broker's
// standing branch grant (2026-11-24: 316 config-covered pushes, then one asked for approval
// because a removed `tillr` source made the selection unresolvable). This pins the CALL SITE:
// the push's cover reads the user config through coverForSnapshot, so it fails if that read
// regresses to a selection-wide failure. The broker rereads the config on every push, so
// repairing or deselecting the pack restores the grant with no restart.
func TestAVanishedUnrelatedPackDoesNotWithdrawTheGitBranchGrant(t *testing.T) {
	const gitAllow = "always = ['fetch']\non_request = ['push']\n"
	f := readableGitRequestFixtureWithConfig(t, "push", "push = ['main']", func() {
		writeReadableGitUserTOMLWithPacks(t, "['git']", gitAllow, "")
	})
	f.commit("before the pack vanishes")
	f.mustPush("origin", "HEAD:main")

	root := t.TempDir()
	withGone := "['git', 'src/gone']\n\n[pack_sources]\nsrc = '" + root + "'\n"
	writeReadableGitUserTOMLWithPacks(t, withGone, gitAllow, "")
	f.commit("while the pack is gone")
	out, err := f.git("push", "origin", "HEAD:main")
	if err != nil {
		t.Fatalf("a vanished unrelated pack withdrew the git branch grant: %v\n%s", err, out)
	}
	if p := lastPush(t); p.Set != setWorkingSet || len(p.Refs) != 1 || p.Refs[0].CoveredBy != "branch:main" {
		t.Fatalf("the push was not covered by the declared branch grant: %+v", p)
	}
	if !strings.Contains(out, "src/gone") || !strings.Contains(out, filepath.Join(root, "gone")) || !strings.Contains(out, "yolo pack remove src/gone") {
		t.Fatalf("the push does not name the skipped pack, its source and the next step:\n%s", out)
	}

	// An unrelated pack whose present manifest is unreadable is skipped under OQ-BSR1 / BSR-D4:
	// the push stays covered and discloses the skipped pack and its error.
	if err := os.MkdirAll(filepath.Join(root, "gone"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "gone", "pack.toml"), []byte("this is [not toml"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.commit("while the pack is unreadable")
	out, err = f.git("push", "origin", "HEAD:main")
	if err != nil {
		t.Fatalf("an unreadable unrelated pack withdrew the git branch grant: %v\n%s", err, out)
	}
	if !strings.Contains(out, "src/gone") || !strings.Contains(out, "pack.toml") {
		t.Fatalf("the push does not name the skipped unreadable pack and its manifest:\n%s", out)
	}

	// A duplicate entry with an unreadable manifest still fails closed, and nothing reaches upstream.
	withDup := "['git', 'src/gone', 'src/gone']\n\n[pack_sources]\nsrc = '" + root + "'\n"
	writeReadableGitUserTOMLWithPacks(t, withDup, gitAllow, "")
	f.commit("while the duplicate pack is unreadable")
	before := f.upstreamRef("refs/heads/main")
	if out, err := f.git("push", "origin", "HEAD:main"); err == nil || !strings.Contains(out, reasonNeedsApproval) {
		t.Fatalf("a duplicate unreadable pack still covered the push: err=%v\n%s", err, out)
	}
	if f.upstreamRef("refs/heads/main") != before {
		t.Fatal("a push under an unresolvable selection reached upstream")
	}
	// The exact cause is in the workspace's history, so it can be read after the transient clears
	// (BSR-D3); the recording is at the push's cover, so it fails if that call is removed.
	hist, herr := jailhistory.Read(f.ws)
	if herr != nil {
		t.Fatal(herr)
	}
	var recorded bool
	for _, ev := range hist.Events {
		if ev.Kind == jailhistory.KindCallRefused && ev.Source == Source && strings.Contains(ev.Reason, "allow.git") && ev.Next != "" {
			recorded = true
		}
	}
	if !recorded {
		t.Fatalf("withheld git authority was not recorded in yolo history: %+v", hist.Events)
	}

	// Repaired: the very next push, same broker, is covered again.
	writeReadableGitUserTOMLWithPacks(t, withGone, gitAllow, "")
	if err := os.Remove(filepath.Join(root, "gone", "pack.toml")); err != nil {
		t.Fatal(err)
	}
	if out, err := f.git("push", "origin", "HEAD:main"); err != nil {
		t.Fatalf("repairing the pack did not restore the grant on the next push: %v\n%s", err, out)
	}
	// Deselected: likewise, with nothing to disclose.
	writeReadableGitUserTOMLWithPacks(t, "['git']", gitAllow, "")
	f.commit("after deselecting the pack")
	if out, err := f.git("push", "origin", "HEAD:main"); err != nil || strings.Contains(out, "was skipped") {
		t.Fatalf("deselecting the pack: err=%v\n%s", err, out)
	}
}

// Regression test pinning the production call site (2026-12-10 outage): when an unrelated pack in
// user config has pack.toml declaration errors in [[loophole]] and [[env]], git-broker must still
// read allow.git grants and cover the push instead of rejecting with "yolo could not read
// `allow.git` in your user config".
func TestBrokenUnrelatedPackDeclarationErrorsDoNotPreventReadingAllowGit(t *testing.T) {
	const gitAllow = "always = ['fetch']\non_request = ['push']\n"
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
	f := readableGitRequestFixtureWithConfig(t, "push", "push = ['main']", func() {
		writeReadableGitUserTOMLWithPacks(t, "['git']", gitAllow, "")
	})
	writeReadableGitUserTOMLWithPacks(t, "['git', 'src/flapboard']\n\n[pack_sources]\nsrc = '"+root+"'\n", gitAllow, "")
	f.commit("push with broken unrelated pack")
	out, err := f.git("push", "origin", "HEAD:main")
	if err != nil {
		t.Fatalf("broken unrelated pack prevented git-broker from reading allow.git: %v\n%s", err, out)
	}
	if strings.Contains(out, "could not read `allow.git`") {
		t.Fatalf("unexpected allow.git failure message:\n%s", out)
	}
	if p := lastPush(t); p.Set != setWorkingSet || len(p.Refs) != 1 || p.Refs[0].CoveredBy != "branch:main" {
		t.Fatalf("the push was not covered by the declared branch grant: %+v", p)
	}
	if !strings.Contains(out, "src/flapboard") {
		t.Fatalf("expected loud note naming src/flapboard, got:\n%s", out)
	}
}
