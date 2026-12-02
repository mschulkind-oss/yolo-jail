package gitbroker

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/gitproto"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

func writeGitUserTOML(t *testing.T, body string) {
	t.Helper()
	dir := filepath.Join(os.Getenv("HOME"), ".config", "yolo-jail")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(paths.UserConfigPath())
	if err := os.WriteFile(filepath.Join(dir, paths.UserConfigTOMLName), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func writeGitWorkspaceTOML(t *testing.T, ws, body string) {
	t.Helper()
	_ = os.Remove(filepath.Join(ws, config.WorkspaceLegacyConfigName))
	if err := os.WriteFile(filepath.Join(ws, paths.WorkspaceConfigTOMLName), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func approveScopedGitGate(t *testing.T, ws string, writeUser, writeWS func()) {
	t.Helper()
	writeUser()
	writeWS()
	packs := launchCompatibleSelectedPacks(t)
	t.Cleanup(packload.ReleaseEmbedded)
	declarations, settings, err := config.ReadableDeclarationsForPacks(packs)
	if err != nil {
		t.Fatal(err)
	}
	selected := make([]config.ReadableSelectedBroker, 0, len(declarations))
	brokers := make([]config.ScopeBroker, 0, len(declarations))
	for _, d := range declarations {
		selected = append(selected, config.ReadableSelectedBroker{Pack: d.Pack, Label: d.Label, Brokered: d.Brokered})
		brokers = append(brokers, config.ScopeBroker{
			Source: d.Brokered.Source, Label: d.Label, RemoteHost: d.Brokered.RemoteHost,
			Pack: d.Pack, Brokered: d.Brokered, GrantKinds: d.Brokered.Grants,
		})
	}
	read, err := config.ReadWorkspaceForGate(ws)
	if err != nil {
		t.Fatal(err)
	}
	check := config.NewSelectedScopeCheck(ws, brokers, read, settings, selected)
	if check == nil || check.Fatal != nil {
		t.Fatalf("NewSelectedScopeCheck = %+v", check)
	}
	ok, err := config.CheckConfigAndScopeChanges(ws, read.Config, check, false, true, nil)
	if err != nil || !ok {
		t.Fatalf("CheckConfigAndScopeChanges = (%v, %v)", ok, err)
	}
}

func waitForPendingRequest(t *testing.T, store *brokerstore.Store) string {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		reqs, _, err := store.List()
		if err == nil {
			for _, q := range reqs {
				if q.State == "pending" {
					return q.ID
				}
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("timed out waiting for pending request")
	return ""
}

func TestScopedFetchCredentialBoundary(t *testing.T) {
	t.Run("G13_SSHAskZeroSpawnAndHold", func(t *testing.T) {
		f := newFixtureOpts(t, fixtureOpts{noRead: true})
		writeGitUserTOML(t, "packs = [\"git\"]\n[allow.git]\non_request = [\"fetch\"]\n")
		writeGitWorkspaceTOML(t, f.ws, "[requests.git]\nfetch = \"ask\"\n")

		expireCh := make(chan time.Time)
		pollCh := make(chan time.Time, 4)
		f.broker.waitExpire = func(time.Duration) (<-chan time.Time, func()) { return expireCh, func() {} }
		f.broker.waitPoll = func() (<-chan time.Time, func()) { return pollCh, func() {} }

		done := make(chan error, 1)
		go func() {
			_, err := f.git("fetch", "origin")
			done <- err
		}()

		store := ApprovalStore()
		reqID := waitForPendingRequest(t, store)
		if f.sshRan() {
			t.Fatal("ssh ran before fetch ask was answered")
		}
		if _, err := store.Decide(reqID, "pending", brokerstore.Decision{}); err != nil {
			t.Fatal(err)
		}
		pollCh <- time.Now()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("SSH fetch after Allow once failed: %v", err)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("timed out waiting for SSH fetch after answer")
		}
		if !f.sshRan() {
			t.Fatal("ssh did not run after Allow once")
		}
	})

	t.Run("G14_HTTPS401AskZeroFillBeforeAnswerAndHold", func(t *testing.T) {
		h := newHTTPSFixture(t, httpsOpts{noRead: true})
		writeGitUserTOML(t, "packs = [\"git\"]\n[allow.git]\non_request = [\"fetch\"]\n")
		writeGitWorkspaceTOML(t, h.ws, "[requests.git]\nfetch = \"ask\"\n")

		expireCh := make(chan time.Time)
		pollCh := make(chan time.Time, 4)
		h.broker.waitExpire = func(time.Duration) (<-chan time.Time, func()) { return expireCh, func() {} }
		h.broker.waitPoll = func() (<-chan time.Time, func()) { return pollCh, func() {} }

		done := make(chan error, 1)
		go func() {
			_, err := h.git("fetch", "origin")
			done <- err
		}()

		store := ApprovalStore()
		reqID := waitForPendingRequest(t, store)
		if calls := h.credCalls(); len(calls) != 0 {
			t.Fatalf("credential helper ran before answer: %v", calls)
		}
		if _, err := store.Decide(reqID, "pending", brokerstore.Decision{}); err != nil {
			t.Fatal(err)
		}
		pollCh <- time.Now()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("HTTPS fetch after Allow once failed: %v", err)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("timed out waiting for HTTPS fetch after answer")
		}
		if calls := h.credCalls(); len(calls) == 0 || filepath.Base(calls[0]) != "0-fill" {
			t.Fatalf("expected credential fill after answer, got %v", calls)
		}
	})

	t.Run("G16_MarkedPushIndependentOfFetch_LegacyRequiresRead", func(t *testing.T) {
		f := newFixtureOpts(t, fixtureOpts{noRead: true})
		approveScopedGitGate(t, f.ws, func() {
			writeGitUserTOML(t, "packs = [\"git\"]\n[allow.git]\non_request = [\"new_branches\"]\n")
		}, func() {
			writeGitWorkspaceTOML(t, f.ws, "[requests.git]\nnew_branches = true\n")
		})
		if !config.PolicyModelApproved(f.ws, Source) {
			t.Fatal("expected marked policy model")
		}
		sf, err := brokerscope.ReadFile(f.scopeFile)
		if err != nil {
			t.Fatal(err)
		}
		sf.Grants = config.ApprovedGrants(f.ws, Source)
		if _, err := brokerscope.Write(sf); err != nil {
			t.Fatal(err)
		}
		if out, err := f.git("push", "origin", "HEAD:refs/heads/agent/new-branch"); err != nil {
			t.Fatalf("marked push without fetch grant failed: %v\n%s", err, out)
		}

		fLegacy := newFixtureOpts(t, fixtureOpts{noRead: true})
		sfLegacy, err := brokerscope.ReadFile(fLegacy.scopeFile)
		if err != nil {
			t.Fatal(err)
		}
		sfLegacy.Grants = []brokerscope.Grant{{Kind: grantCreateBranch, Repo: "*"}}
		if _, err := brokerscope.Write(sfLegacy); err != nil {
			t.Fatal(err)
		}
		if out, err := fLegacy.git("push", "origin", "HEAD:refs/heads/agent/new-branch"); err == nil {
			t.Fatalf("legacy push without read grant unexpectedly succeeded:\n%s", out)
		}
	})

	t.Run("G17_G18_G19_NeverAndFalse", func(t *testing.T) {
		for _, mode := range []struct {
			name   string
			user   string
			wsBody string
		}{
			{"never", "packs = [\"git\"]\n[allow.git]\nnever = [\"fetch\"]\n", "[requests.git]\nfetch = true\n"},
			{"false", "packs = [\"git\"]\n[allow.git]\nalways = [\"fetch\"]\n", "[requests.git]\nfetch = false\n"},
		} {
			t.Run(mode.name, func(t *testing.T) {
				// G17: Public HTTPS succeeds anonymously with zero credential helper calls.
				hPub := newHTTPSFixture(t, httpsOpts{public: true})
				writeGitUserTOML(t, mode.user)
				writeGitWorkspaceTOML(t, hPub.ws, mode.wsBody)
				if out, err := hPub.git("fetch", "origin"); err != nil {
					t.Fatalf("G17 public HTTPS fetch failed under %s: %v\n%s", mode.name, err, out)
				}
				if calls := hPub.credCalls(); len(calls) != 0 {
					t.Fatalf("G17 credential helper ran on public HTTPS under %s: %v", mode.name, calls)
				}
				for _, req := range hPub.srv.requests() {
					if req.AnyAuth {
						t.Fatalf("G17 sent Authorization header under %s: %+v", mode.name, req)
					}
				}

				// G18: Private HTTPS fails on 401 with zero credential fill/send.
				hPriv := newHTTPSFixture(t, httpsOpts{})
				writeGitUserTOML(t, mode.user)
				writeGitWorkspaceTOML(t, hPriv.ws, mode.wsBody)
				if out, err := hPriv.git("fetch", "origin"); err == nil {
					t.Fatalf("G18 private HTTPS fetch succeeded under %s:\n%s", mode.name, out)
				}
				if calls := hPriv.credCalls(); len(calls) != 0 {
					t.Fatalf("G18 credential helper ran on private HTTPS under %s: %v", mode.name, calls)
				}

				// G19: SSH refused with zero ssh spawn.
				fSSH := newFixtureOpts(t, fixtureOpts{})
				writeGitUserTOML(t, mode.user)
				writeGitWorkspaceTOML(t, fSSH.ws, mode.wsBody)
				if out, err := fSSH.git("fetch", "origin"); err == nil {
					t.Fatalf("G19 SSH fetch succeeded under %s:\n%s", mode.name, out)
				}
				if fSSH.sshRan() {
					t.Fatalf("G19 ssh spawned under %s", mode.name)
				}
			})
		}
	})
}

func TestScopedBrokerMatching(t *testing.T) {
	t.Run("H14_IdentityMatchWithoutApprovedURLRefuses", func(t *testing.T) {
		h := newHTTPSFixture(t, httpsOpts{noRead: true})
		h.setScope("https://other.example/o/r.git")
		repoID, err := gitproto.Identity(h.url)
		if err != nil {
			t.Fatal(err)
		}
		writeGitUserTOML(t, "packs = [\"git\"]\n[repos.one]\nrepo = \""+repoID+"\"\n[repos.one.allow]\nalways = [\"fetch\"]\n")
		writeGitWorkspaceTOML(t, h.ws, "")
		if out, err := h.git("fetch", "origin"); err == nil {
			t.Fatalf("H14 unapproved remote succeeded with credentials:\n%s", out)
		}
		if calls := h.credCalls(); len(calls) != 0 {
			t.Fatalf("H14 credential helper ran for unapproved remote: %v", calls)
		}
		if reqs, _, err := ApprovalStore().List(); err == nil {
			for _, q := range reqs {
				if q.State == "pending" {
					t.Fatalf("H14 filed pending request: %+v", q)
				}
			}
		}
		_ = brokerstore.RoleRead
		_ = loopholedecl.Brokered{}
		_ = context.Background()
	})
}

func TestTimedFetchImportLive(t *testing.T) {
	t.Run("G15a_FetchImportFakeHTTPS", func(t *testing.T) {
		h := newHTTPSFixture(t, httpsOpts{noRead: true})
		credLog := filepath.Join(t.TempDir(), "cred-calls.log")
		credHelper := filepath.Join(t.TempDir(), "fake-cred-helper.sh")
		writeExec(t, credHelper, "#!/bin/sh\necho \"$1\" >> "+credLog+"\nif [ \"$1\" = \"get\" ]; then\n  printf 'username="+httpsUser+"\\npassword="+httpsPass+"\\n'\nfi\n")
		if err := os.WriteFile(filepath.Join(os.Getenv("HOME"), ".gitconfig"), []byte("[credential]\n\thelper = "+credHelper+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		commit := mustGit(t, h.bare, "rev-parse", "refs/heads/main")
		repoID, err := gitproto.Identity(h.url)
		if err != nil {
			t.Fatal(err)
		}
		writeGitUserTOML(t, "packs = [\"git\"]\n[allow.git]\non_request = [\"fetch\"]\n")
		writeGitWorkspaceTOML(t, h.ws, "[requests.git]\nfetch = \"ask\"\n")

		now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
		clock := func() time.Time { return now }
		resKey, err := fetchTimedResource(repoID)
		if err != nil {
			t.Fatal(err)
		}
		bStore := &brokerstore.Store{Dir: paths.BrokerSourceDir(Source), Source: Source, Now: clock}
		if _, _, err := bStore.AddWorking(brokerstore.WorkingEntry{
			Workspace: h.ws, Repo: repoID, Kind: brokerstore.WorkingCallPrefix + ReadCapability,
			Resource: resKey, By: "human", Expires: now.Add(15 * time.Minute),
		}); err != nil {
			t.Fatal(err)
		}

		storeDir := filepath.Join(t.TempDir(), "imports.git")
		got, err := FetchImport(context.Background(), ImportFetchRequest{
			Workspace: h.ws, URL: h.url, Revision: commit, StoreDir: storeDir,
			ApprovedRemotes: []string{h.url}, CurrentRemotes: []string{h.url},
			Now:           clock,
			helperCommand: []string{os.Args[0], "-test.run=^TestHelperProcess$", "--"},
			helperEnv:     []string{"GO_HELPER=1"},
			rootCAs:       h.rootCAs,
		})
		if err != nil || got.Commit != commit || got.AccessClass != ImportAccessAuthenticated {
			t.Fatalf("live timed FetchImport = (%+v, %v), want authenticated %s", got, err, commit)
		}
		credData, err := os.ReadFile(credLog)
		if err != nil || len(credData) == 0 {
			t.Fatalf("live timed FetchImport did not use fake credential helper: data=%q err=%v", credData, err)
		}

		// Advance clock past expiry: private HTTPS fails on 401 without credential helper fill,
		// and DecideImportAccessForWorkspace returns anonymous HTTPS / refused SSH with no request.
		now = now.Add(16 * time.Minute)
		prevLen := len(credData)
		if access, allowed, err := DecideImportAccessForWorkspace(ImportAccessRequest{
			Remote: h.url, Workspace: h.ws, ApprovedRemotes: []string{h.url}, CurrentRemotes: []string{h.url}, Now: clock,
		}); err != nil || !allowed || access != ImportAccessAnonymous {
			t.Fatalf("expired DecideImportAccess = (%q, %v, %v), want anonymous", access, allowed, err)
		}
		if _, err := FetchImport(context.Background(), ImportFetchRequest{
			Workspace: h.ws, URL: h.url, Revision: commit, StoreDir: filepath.Join(t.TempDir(), "imports2.git"),
			ApprovedRemotes: []string{h.url}, CurrentRemotes: []string{h.url},
			Now:           clock,
			helperCommand: []string{os.Args[0], "-test.run=^TestHelperProcess$", "--"},
			helperEnv:     []string{"GO_HELPER=1"},
			rootCAs:       h.rootCAs,
		}); err == nil {
			t.Fatal("expired private HTTPS FetchImport unexpectedly succeeded")
		}
		if afterData, _ := os.ReadFile(credLog); len(afterData) != prevLen {
			t.Fatalf("expired FetchImport invoked credential helper: %q", afterData[prevLen:])
		}
		if reqs, _, err := ApprovalStore().List(); err == nil {
			for _, q := range reqs {
				if q.State == "pending" {
					t.Fatalf("G15a filed pending request: %+v", q)
				}
			}
		}
	})
}
