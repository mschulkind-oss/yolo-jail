package gitbroker

import (
	"context"
	"errors"
	"github.com/mschulkind-oss/yolo-jail/internal/hostservice"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
)

// TestImportResolverUsesBrokerPolicy drives the host import caller. It proves both that an
// approved fetch imports real objects and that the same-identity-but-different-URL and
// missing-read cases stop before host SSH runs.
func TestImportResolverUsesBrokerPolicy(t *testing.T) {
	for _, tc := range []struct {
		name           string
		url            string
		approved       []string
		current        []string
		approvedGrants []brokerscope.Grant
		userGrants     []brokerscope.Grant
		wantFetch      bool
	}{
		{
			name: "approved remote and broad read grant", url: origin,
			approved: []string{origin}, current: []string{origin},
			approvedGrants: []brokerscope.Grant{readGrant}, userGrants: []brokerscope.Grant{readGrant},
			wantFetch: true,
		},
		{
			name: "missing broad read grant", url: origin,
			approved: []string{origin}, current: []string{origin},
			approvedGrants: []brokerscope.Grant{readGrant}, userGrants: nil,
		},
		{
			name: "missing current remote", url: origin,
			approved: []string{origin}, current: nil,
			approvedGrants: []brokerscope.Grant{readGrant}, userGrants: []brokerscope.Grant{readGrant},
		},
		{
			name: "repository-scoped read is not an import grant", url: origin,
			approved: []string{origin}, current: []string{origin},
			approvedGrants: []brokerscope.Grant{{Kind: "read", Repo: "fixture.test/o/r"}},
			userGrants:     []brokerscope.Grant{{Kind: "read", Repo: "fixture.test/o/r"}},
		},
		{
			name: "same identity different exact URL", url: "alice@fixture.test:o/r.git",
			approved: []string{origin}, current: []string{origin},
			approvedGrants: []brokerscope.Grant{readGrant}, userGrants: []brokerscope.Grant{readGrant},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t, "")
			setFakeSSHPath(t, f.bin)
			commit := mustGit(t, f.bare, "rev-parse", "refs/heads/main")
			store := filepath.Join(t.TempDir(), "imports.git")
			got, err := FetchImport(context.Background(), ImportFetchRequest{
				Workspace: f.ws, URL: tc.url, Revision: commit, StoreDir: store,
				ApprovedRemotes: tc.approved, CurrentRemotes: tc.current,
				ApprovedGrants: tc.approvedGrants, CurrentGrants: tc.userGrants,
				helperCommand: []string{os.Args[0], "-test.run=^TestHelperProcess$", "--"},
				helperEnv:     []string{"GO_HELPER=1"},
			})
			if tc.wantFetch {
				if err != nil || got.Commit != commit || got.AccessClass != ImportAccessAuthenticated {
					t.Fatalf("FetchImport = (%+v, %v), want commit %s authenticated", got, err, commit)
				}
				if _, err := run(t, store, gitEnv(), "--git-dir", store, "cat-file", "-e", commit+"^{commit}"); err != nil {
					t.Fatalf("import object missing from caller-owned store: %v", err)
				}
				if !f.sshRan() {
					t.Fatal("approved fetch did not use the fake host SSH")
				}
				return
			}
			if err == nil {
				t.Fatalf("FetchImport succeeded with unauthorized authority: %+v", got)
			}
			if f.sshRan() {
				t.Fatalf("denied fetch invoked fake host SSH: %s", f.record)
			}
			if _, statErr := os.Stat(store); !os.IsNotExist(statErr) {
				t.Fatalf("denied fetch left a store at %s (stat %v)", store, statErr)
			}
		})
	}
}

func setFakeSSHPath(t *testing.T, dir string) {
	t.Helper()
	path := dir + string(os.PathListSeparator) + os.Getenv("PATH")
	t.Setenv("PATH", path)
}

func TestImportResolverUsesRemoteDefaultBranch(t *testing.T) {
	f := newFixture(t, "")
	setFakeSSHPath(t, f.bin)
	commit := mustGit(t, f.bare, "rev-parse", "refs/heads/main")
	store := filepath.Join(t.TempDir(), "imports.git")
	got, err := FetchImport(context.Background(), ImportFetchRequest{
		Workspace: f.ws, URL: origin, StoreDir: store,
		ApprovedRemotes: []string{origin}, CurrentRemotes: []string{origin},
		ApprovedGrants: []brokerscope.Grant{readGrant}, CurrentGrants: []brokerscope.Grant{readGrant},
		helperCommand: []string{os.Args[0], "-test.run=^TestHelperProcess$", "--"},
		helperEnv:     []string{"GO_HELPER=1"},
	})
	if err != nil || got.Commit != commit || got.ResolvedRef != "refs/heads/main" {
		t.Fatalf("default-branch import = (%+v, %v), want refs/heads/main at %s", got, err, commit)
	}
}

func TestImportRefAdvertisementSelectsDefaultBranch(t *testing.T) {
	refs, defaultRef, err := parseImportRefs("ref: refs/heads/main\tHEAD\n" +
		strings.Repeat("a", 40) + "\tHEAD\n" + strings.Repeat("a", 40) + "\trefs/heads/main\n")
	if err != nil {
		t.Fatal(err)
	}
	ref, commit, err := selectImportRef("", refs, defaultRef)
	if err != nil || ref != "refs/heads/main" || commit != strings.Repeat("a", 40) {
		t.Fatalf("default selection = (%q, %q, %v)", ref, commit, err)
	}
	if _, _, err := parseImportRefs("ref: refs/tags/v1\tHEAD\n"); err == nil {
		t.Fatal("a tag advertised as the default was accepted")
	}
}

func TestImportResolverPublicHTTPSIsAnonymousWithoutRead(t *testing.T) {
	h := newHTTPSFixture(t, httpsOpts{public: true, noRead: true})
	store := filepath.Join(t.TempDir(), "imports.git")
	commit := mustGit(t, h.bare, "rev-parse", "refs/heads/main")
	got, err := FetchImport(context.Background(), ImportFetchRequest{
		Workspace: h.ws, URL: h.url, Revision: commit, StoreDir: store,
		ApprovedRemotes: []string{h.url}, CurrentRemotes: []string{h.url},
		helperCommand: []string{os.Args[0], "-test.run=^TestHelperProcess$", "--"},
		helperEnv:     []string{"GO_HELPER=1"}, rootCAs: h.rootCAs,
	})
	if err != nil || got.Commit != commit || got.AccessClass != ImportAccessAnonymous {
		t.Fatalf("public HTTPS FetchImport = (%+v, %v), want anonymous commit %s", got, err, commit)
	}
	if calls := h.credCalls(); len(calls) != 0 {
		t.Fatalf("anonymous import invoked the host credential helper: %v", calls)
	}
	for _, request := range h.srv.requests() {
		if request.AnyAuth {
			t.Fatalf("anonymous import sent authorization to HTTPS server: %+v", request)
		}
	}
}

func TestImportFetchRejectsUnsupportedAndCredentialURLsWithoutWriting(t *testing.T) {
	f := newFixture(t, "")
	for _, url := range []string{"file:///tmp/skills", "https://user:secret@example.test/acme/skills"} {
		store := filepath.Join(t.TempDir(), "store.git")
		if _, err := FetchImport(context.Background(), ImportFetchRequest{
			Workspace: f.ws, URL: url, Revision: strings.Repeat("a", 40), StoreDir: store,
			helperCommand: []string{os.Args[0], "-test.run=^TestHelperProcess$", "--"}, helperEnv: []string{"GO_HELPER=1"},
		}); err == nil {
			t.Errorf("FetchImport(%q) accepted unsupported or credentialed URL", url)
		}
		if _, err := os.Stat(store); !os.IsNotExist(err) {
			t.Errorf("FetchImport(%q) wrote store on validation failure: %v", url, err)
		}
	}
}

func TestRepairImportEndpointStartupFailureReturns(t *testing.T) {
	f := newFixture(t, "")
	setFakeSSHPath(t, f.bin)
	injected := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, err := FetchImport(context.Background(), ImportFetchRequest{
			Workspace: f.ws, URL: origin, Ref: "main", StoreDir: filepath.Join(t.TempDir(), "store.git"),
			ApprovedRemotes: []string{origin}, CurrentRemotes: []string{origin}, ApprovedGrants: []brokerscope.Grant{readGrant}, CurrentGrants: []brokerscope.Grant{readGrant},
			serveEndpoint: func(hostservice.Handler, string, <-chan struct{}) error {
				close(injected)
				return errors.New("injected startup failure")
			},
		})
		done <- err
	}()
	<-injected
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "injected startup failure") {
			t.Fatalf("startup result=%v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("FetchImport hung after endpoint startup result was consumed")
	}
}

// sshInvocations counts the host SSH sessions the fixture's fake ssh served: one per ref listing
// and one per object fetch.
func (f *fixture) sshInvocations(t *testing.T) int {
	t.Helper()
	argv, err := os.ReadFile(filepath.Join(f.record, "argv"))
	if os.IsNotExist(err) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Count(string(argv), "git-upload-pack")
}

func unchangedRequest(f *fixture, store, unchangedIf string) ImportFetchRequest {
	return ImportFetchRequest{
		Workspace: f.ws, URL: origin, Ref: "main", UnchangedIf: unchangedIf, StoreDir: store,
		ApprovedRemotes: []string{origin}, CurrentRemotes: []string{origin},
		ApprovedGrants: []brokerscope.Grant{readGrant}, CurrentGrants: []brokerscope.Grant{readGrant},
		helperCommand: []string{os.Args[0], "-test.run=^TestHelperProcess$", "--"},
		helperEnv:     []string{"GO_HELPER=1"},
	}
}

func TestUnmovedImportCostsOneRefListingAndNoObjectFetch(t *testing.T) {
	f := newFixture(t, "")
	setFakeSSHPath(t, f.bin)
	commit := mustGit(t, f.bare, "rev-parse", "refs/heads/main")
	store := filepath.Join(t.TempDir(), "imports.git")
	got, err := FetchImport(context.Background(), unchangedRequest(f, store, commit))
	if err != nil || !got.Unchanged || got.Commit != commit || got.ResolvedRef != "refs/heads/main" || got.AccessClass != ImportAccessAuthenticated {
		t.Fatalf("unmoved FetchImport = (%+v, %v), want Unchanged at %s", got, err, commit)
	}
	if n := f.sshInvocations(t); n != 1 {
		t.Fatalf("unmoved import made %d host SSH sessions, want exactly the one ref listing", n)
	}
	if _, statErr := os.Stat(store); !os.IsNotExist(statErr) {
		t.Fatalf("unmoved import touched the object store (stat %v)", statErr)
	}
}

func TestMovedImportFetchesTheNewCommit(t *testing.T) {
	f := newFixture(t, "")
	setFakeSSHPath(t, f.bin)
	old := mustGit(t, f.bare, "rev-parse", "refs/heads/main")
	mustGit(t, f.ws, "-c", "user.name=f", "-c", "user.email=f@x", "commit", "-q", "--allow-empty", "-m", "next")
	mustGit(t, f.ws, "push", "-q", f.bare, "main")
	moved := mustGit(t, f.bare, "rev-parse", "refs/heads/main")
	if moved == old {
		t.Fatal("fixture ref did not move")
	}
	store := filepath.Join(t.TempDir(), "imports.git")
	got, err := FetchImport(context.Background(), unchangedRequest(f, store, old))
	if err != nil || got.Unchanged || got.Commit != moved {
		t.Fatalf("moved FetchImport = (%+v, %v), want a fetch of %s", got, err, moved)
	}
	if n := f.sshInvocations(t); n != 2 {
		t.Fatalf("moved import made %d host SSH sessions, want a listing and a fetch", n)
	}
	if _, err := run(t, store, gitEnv(), "--git-dir", store, "cat-file", "-e", moved+"^{commit}"); err != nil {
		t.Fatalf("moved commit missing from the object store: %v", err)
	}
}

func TestListingOnlyCheckOfAMovedRefFetchesNoObjectAndLeavesTheStoreUntouched(t *testing.T) {
	f := newFixture(t, "")
	setFakeSSHPath(t, f.bin)
	old := mustGit(t, f.bare, "rev-parse", "refs/heads/main")
	mustGit(t, f.ws, "-c", "user.name=f", "-c", "user.email=f@x", "commit", "-q", "--allow-empty", "-m", "next")
	mustGit(t, f.ws, "push", "-q", f.bare, "main")
	moved := mustGit(t, f.bare, "rev-parse", "refs/heads/main")
	if moved == old {
		t.Fatal("fixture ref did not move")
	}
	store := filepath.Join(t.TempDir(), "imports.git")
	request := unchangedRequest(f, store, old)
	request.ListOnly = true
	got, err := FetchImport(context.Background(), request)
	if err != nil || got.Unchanged || got.Commit != moved || got.ResolvedRef != "refs/heads/main" {
		t.Fatalf("listing-only moved check = (%+v, %v), want the moved commit %s not marked unchanged", got, err, moved)
	}
	if n := f.sshInvocations(t); n != 1 {
		t.Fatalf("listing-only moved check made %d host SSH sessions, want exactly the one ref listing", n)
	}
	if _, statErr := os.Stat(store); !os.IsNotExist(statErr) {
		t.Fatalf("listing-only moved check touched the object store (stat %v)", statErr)
	}
}

func TestListingOnlyCheckRefusesAPinnedRevision(t *testing.T) {
	f := newFixture(t, "")
	setFakeSSHPath(t, f.bin)
	commit := mustGit(t, f.bare, "rev-parse", "refs/heads/main")
	request := unchangedRequest(f, filepath.Join(t.TempDir(), "imports.git"), commit)
	request.Ref = ""
	request.Revision = commit
	request.ListOnly = true
	if _, err := FetchImport(context.Background(), request); err == nil {
		t.Fatal("listing-only check of a pinned revision succeeded")
	}
	if n := f.sshInvocations(t); n != 0 {
		t.Fatalf("pinned listing-only check made %d host SSH sessions, want none", n)
	}
}

func TestRefusedRemoteIsRefusedBeforeAnyListingEvenWithUnchangedIf(t *testing.T) {
	f := newFixture(t, "")
	setFakeSSHPath(t, f.bin)
	commit := mustGit(t, f.bare, "rev-parse", "refs/heads/main")
	request := unchangedRequest(f, filepath.Join(t.TempDir(), "imports.git"), commit)
	request.CurrentGrants = nil
	if got, err := FetchImport(context.Background(), request); err == nil || got.Unchanged {
		t.Fatalf("refused remote answered (%+v, %v)", got, err)
	}
	if f.sshRan() {
		t.Fatalf("a refused remote was listed: %s", f.record)
	}
}

func TestImportFetchIsShallowAndPreservesPriorCommits(t *testing.T) {
	f := newFixture(t, "")
	setFakeSSHPath(t, f.bin)
	ancestor := mustGit(t, f.bare, "rev-parse", "refs/heads/main")

	mustGit(t, f.ws, "-c", "user.name=f", "-c", "user.email=f@x", "commit", "-q", "--allow-empty", "-m", "v1")
	mustGit(t, f.ws, "push", "-q", f.bare, "main")
	commit1 := mustGit(t, f.bare, "rev-parse", "refs/heads/main")

	store := filepath.Join(t.TempDir(), "imports.git")
	got1, err := FetchImport(context.Background(), unchangedRequest(f, store, ""))
	if err != nil || got1.Commit != commit1 {
		t.Fatalf("first FetchImport = (%+v, %v), want %s", got1, err, commit1)
	}
	if _, err := run(t, store, gitEnv(), "--git-dir", store, "cat-file", "-e", ancestor+"^{commit}"); err == nil {
		t.Fatalf("shallow import fetch unexpectedly pulled ancestor history commit %s into %s", ancestor, store)
	}

	mustGit(t, f.ws, "-c", "user.name=f", "-c", "user.email=f@x", "commit", "-q", "--allow-empty", "-m", "v2")
	mustGit(t, f.ws, "push", "-q", f.bare, "main")
	commit2 := mustGit(t, f.bare, "rev-parse", "refs/heads/main")

	got2, err := FetchImport(context.Background(), unchangedRequest(f, store, commit1))
	if err != nil || got2.Commit != commit2 {
		t.Fatalf("second FetchImport = (%+v, %v), want %s", got2, err, commit2)
	}
	for _, want := range []string{commit1, commit2} {
		if _, err := run(t, store, gitEnv(), "--git-dir", store, "cat-file", "-e", want+"^{commit}"); err != nil {
			t.Fatalf("commit %s missing from object store after second shallow fetch: %v", want, err)
		}
	}
	if _, err := run(t, store, gitEnv(), "--git-dir", store, "cat-file", "-e", ancestor+"^{commit}"); err == nil {
		t.Fatalf("second shallow import fetch unexpectedly pulled ancestor commit %s", ancestor)
	}
}
