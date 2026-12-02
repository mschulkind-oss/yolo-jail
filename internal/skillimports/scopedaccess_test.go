package skillimports

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/gitbroker"
	"github.com/mschulkind-oss/yolo-jail/internal/gitproto"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

func writeSkillImportUserTOML(t *testing.T, body string) {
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

func writeSkillImportWorkspaceTOML(t *testing.T, ws, body string) {
	t.Helper()
	_ = os.Remove(filepath.Join(ws, config.WorkspaceLegacyConfigName))
	if err := os.WriteFile(filepath.Join(ws, paths.WorkspaceConfigTOMLName), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestScopedImportAccessAndCacheFence(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	ws := t.TempDir()
	store, err := Open(ws)
	if err != nil {
		t.Fatal(err)
	}

	httpsURL := "https://example.test/acme/skills.git"
	sshURL := "git@example.test:acme/skills.git"
	entryHTTPS := config.SkillImport{Handle: "acme", Git: httpsURL, Ref: "main", Path: "skills"}
	entrySSH := config.SkillImport{Handle: "acme-ssh", Git: sshURL, Ref: "main", Path: "skills"}

	writeSkillImportUserTOML(t, "packs = [\"git\"]\n[allow.git]\non_request = [\"fetch\"]\n")
	writeSkillImportWorkspaceTOML(t, ws, "[requests.git]\nfetch = \"ask\"\n")

	authHTTPS := Authority{
		Workspace:       ws,
		ApprovedRemotes: []string{httpsURL, sshURL},
		CurrentRemotes:  []string{httpsURL, sshURL},
	}

	// G15: ask -> HTTPS goes anonymous, SSH refuses, zero pending requests filed.
	access, allowed, err := gitbroker.DecideImportAccessForWorkspace(store.importAccessRequest(httpsURL, authHTTPS))
	if err != nil || !allowed || access != AccessAnonymous {
		t.Fatalf("G15 HTTPS DecideImportAccess = (%q, %v, %v), want (anonymous, true, nil)", access, allowed, err)
	}
	if _, allowed, err := gitbroker.DecideImportAccessForWorkspace(store.importAccessRequest(sshURL, authHTTPS)); err == nil || allowed {
		t.Fatalf("G15 SSH DecideImportAccess unexpectedly allowed: (%v, %v)", allowed, err)
	}
	if reqs, _, err := gitbroker.ApprovalStore().List(); err == nil {
		for _, q := range reqs {
			if q.State == "pending" {
				t.Fatalf("G15 import filed pending request: %+v", q)
			}
		}
	}

	// OQ-SBP1=B: never/false -> HTTPS goes anonymous, SSH refuses.
	for _, tc := range []struct {
		name, user, wsBody string
	}{
		{"never", "packs = [\"git\"]\n[allow.git]\nnever = [\"fetch\"]\n", "[requests.git]\nfetch = true\n"},
		{"false", "packs = [\"git\"]\n[allow.git]\nalways = [\"fetch\"]\n", "[requests.git]\nfetch = false\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writeSkillImportUserTOML(t, tc.user)
			writeSkillImportWorkspaceTOML(t, ws, tc.wsBody)
			access, allowed, err := gitbroker.DecideImportAccessForWorkspace(store.importAccessRequest(httpsURL, authHTTPS))
			if err != nil || !allowed || access != AccessAnonymous {
				t.Fatalf("%s HTTPS = (%q, %v, %v)", tc.name, access, allowed, err)
			}
			if _, allowed, err := gitbroker.DecideImportAccessForWorkspace(store.importAccessRequest(sshURL, authHTTPS)); err == nil || allowed {
				t.Fatalf("%s SSH unexpectedly allowed: (%v, %v)", tc.name, allowed, err)
			}
		})
	}

	// cacheAccessAllows: formerly authenticated cached bytes are NOT usable under anonymous authority.
	if cacheAccessAllows(AccessAuthenticated, AccessAnonymous) {
		t.Fatal("cacheAccessAllows relabeled authenticated cached bytes as anonymous")
	}
	if !cacheAccessAllows(AccessAnonymous, AccessAnonymous) || !cacheAccessAllows(AccessAnonymous, AccessAuthenticated) {
		t.Fatal("cacheAccessAllows rejected anonymous cached bytes")
	}

	// Verify ResolveLaunch re-fetches anonymously when cached resolution was AccessAuthenticated
	// and current authority is AccessAnonymous.
	commitOld := strings.Repeat("a", 40)
	commitNew := strings.Repeat("b", 40)
	if err := os.MkdirAll(filepath.Join(store.ObjectDirectory(), "objects", commitOld[:2]), 0o755); err != nil {
		t.Fatal(err)
	}
	// Seed an authenticated resolution record for entryHTTPS.
	writeSkillImportUserTOML(t, "packs = [\"git\"]\n[allow.git]\nnever = [\"fetch\"]\n")
	if err := store.WriteResolution(Resolution{
		Version: resolutionVersion,
		Handle:  entryHTTPS.Handle, Git: entryHTTPS.Git, Repo: "example.test/acme/skills", Ref: entryHTTPS.Ref,
		Commit: commitOld, ResolvedRef: "refs/heads/main", AccessClass: AccessAuthenticated,
		ResolvedAt: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	refetched := false
	got, _, err := store.resolveLaunchWithFetcher(context.Background(), entryHTTPS, authHTTPS, time.Now(),
		func(_ context.Context, req gitbroker.ImportFetchRequest) (gitbroker.ImportFetchResult, error) {
			refetched = true
			return gitbroker.ImportFetchResult{Commit: commitNew, ResolvedRef: "refs/heads/main", AccessClass: AccessAnonymous}, nil
		})
	if err != nil {
		t.Fatalf("resolveLaunchWithFetcher under anonymous authority failed: %v", err)
	}
	if !refetched || got.Commit != commitNew || got.AccessClass != AccessAnonymous {
		t.Fatalf("expected anonymous refetch, got refetched=%v record=%+v", refetched, got)
	}

	// SSH under ask refuses in ResolveLaunch without invoking fetcher or filing request.
	writeSkillImportUserTOML(t, "packs = [\"git\"]\n[allow.git]\non_request = [\"fetch\"]\n")
	writeSkillImportWorkspaceTOML(t, ws, "[requests.git]\nfetch = \"ask\"\n")
	if _, _, err := store.resolveLaunchWithFetcher(context.Background(), entrySSH, authHTTPS, time.Now(),
		func(context.Context, gitbroker.ImportFetchRequest) (gitbroker.ImportFetchResult, error) {
			return gitbroker.ImportFetchResult{}, errors.New("fetcher must not be called")
		}); err == nil {
		t.Fatal("SSH ResolveLaunch succeeded under ask")
	}
}

func TestTimedFetchImport(t *testing.T) {
	t.Run("G15a", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		ws := t.TempDir()
		store, err := Open(ws)
		if err != nil {
			t.Fatal(err)
		}

		httpsURL := "https://example.test/acme/skills.git"
		sshURL := "git@example.test:acme/skills.git"
		repoID, err := gitproto.Identity(httpsURL)
		if err != nil {
			t.Fatal(err)
		}

		writeSkillImportUserTOML(t, "packs = [\"git\"]\n[allow.git]\non_request = [\"fetch\"]\n")
		writeSkillImportWorkspaceTOML(t, ws, "[requests.git]\nfetch = \"ask\"\n")

		now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
		clock := func() time.Time { return now }

		// Grant a 15-minute timed fetch entry in the git broker store.
		resKey, err := brokerstore.OperationResourceKey(
			brokerstore.RoleRead,
			brokerstore.CallResourceKey([]brokerstore.CallResource{{Type: "repo", ID: repoID}}),
			"",
		)
		if err != nil {
			t.Fatal(err)
		}
		bStore := &brokerstore.Store{Dir: paths.BrokerSourceDir(gitbroker.Source), Source: gitbroker.Source, Now: clock}
		if _, _, err := bStore.AddWorking(brokerstore.WorkingEntry{
			Workspace: ws, Repo: repoID, Kind: brokerstore.WorkingCallPrefix + "fetch",
			Resource: resKey, By: "human", Expires: now.Add(15 * time.Minute),
		}); err != nil {
			t.Fatal(err)
		}

		auth := Authority{
			Workspace:       ws,
			ApprovedRemotes: []string{httpsURL, sshURL},
			CurrentRemotes:  []string{httpsURL, sshURL},
			Now:             clock,
		}

		// 1. While timed fetch is live: both HTTPS and SSH DecideImportAccess return authenticated.
		if access, allowed, err := gitbroker.DecideImportAccessForWorkspace(store.importAccessRequest(httpsURL, auth)); err != nil || !allowed || access != AccessAuthenticated {
			t.Fatalf("live timed HTTPS DecideImportAccess = (%q, %v, %v), want authenticated", access, allowed, err)
		}
		if access, allowed, err := gitbroker.DecideImportAccessForWorkspace(store.importAccessRequest(sshURL, auth)); err != nil || !allowed || access != AccessAuthenticated {
			t.Fatalf("live timed SSH DecideImportAccess = (%q, %v, %v), want authenticated", access, allowed, err)
		}

		// 2. Advance clock past expiry: HTTPS becomes anonymous, SSH refuses, zero pending requests.
		now = now.Add(16 * time.Minute)
		if access, allowed, err := gitbroker.DecideImportAccessForWorkspace(store.importAccessRequest(httpsURL, auth)); err != nil || !allowed || access != AccessAnonymous {
			t.Fatalf("expired timed HTTPS DecideImportAccess = (%q, %v, %v), want anonymous", access, allowed, err)
		}
		if _, allowed, err := gitbroker.DecideImportAccessForWorkspace(store.importAccessRequest(sshURL, auth)); err == nil || allowed {
			t.Fatalf("expired timed SSH DecideImportAccess unexpectedly allowed: (%v, %v)", allowed, err)
		}

		// 3. Re-grant live timed entry, then withdraw ceiling to `never`: timed entry never overrides refusal.
		if _, _, err := bStore.AddWorking(brokerstore.WorkingEntry{
			Workspace: ws, Repo: repoID, Kind: brokerstore.WorkingCallPrefix + "fetch",
			Resource: resKey, By: "human", Expires: now.Add(15 * time.Minute),
		}); err != nil {
			t.Fatal(err)
		}
		writeSkillImportUserTOML(t, "packs = [\"git\"]\n[allow.git]\nnever = [\"fetch\"]\n")
		if access, allowed, err := gitbroker.DecideImportAccessForWorkspace(store.importAccessRequest(httpsURL, auth)); err != nil || !allowed || access != AccessAnonymous {
			t.Fatalf("withdrawn HTTPS DecideImportAccess = (%q, %v, %v), want anonymous", access, allowed, err)
		}
		if _, allowed, err := gitbroker.DecideImportAccessForWorkspace(store.importAccessRequest(sshURL, auth)); err == nil || allowed {
			t.Fatalf("withdrawn SSH DecideImportAccess unexpectedly allowed: (%v, %v)", allowed, err)
		}
		if reqs, _, err := gitbroker.ApprovalStore().List(); err == nil {
			for _, q := range reqs {
				if q.State == "pending" {
					t.Fatalf("G15a filed pending request: %+v", q)
				}
			}
		}
		_ = brokerscope.AnyRepo
	})
}
