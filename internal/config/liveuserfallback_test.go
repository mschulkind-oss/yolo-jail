package config

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerlock"
)

func enableLiveUserConfigFallbackForTest(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	EnableLiveUserConfigFallback(&buf)
	t.Cleanup(func() { EnableLiveUserConfigFallback(nil) })
	return &buf
}

func TestLiveUserConfigFallbackDisabledByDefaultFailsClosed(t *testing.T) {
	const valid = "packs = [\"git\"]\n[allow.git]\nalways = [\"push\"]\n"
	cfgPath := setupAuthorityTestUserConfig(t, valid)
	stubAuthorityRetrySleep(t, nil)

	if LiveUserConfigFallbackEnabled() {
		t.Fatal("LiveUserConfigFallbackEnabled should be false by default")
	}

	// Prior valid read without opt-in must not cache a fallback snapshot.
	kinds, canonical, _, err := BrokeredGrantKindsWithNotes("git")
	if err != nil || !canonical || !slices.Contains(kinds, "branch") {
		t.Fatalf("initial BrokeredGrantKindsWithNotes: kinds=%v canonical=%v err=%v", kinds, canonical, err)
	}

	// Introduce syntax error; non-opted-in callers (approve, launch, check) must fail closed.
	if err := os.WriteFile(cfgPath, []byte("packs = [\"git\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := BrokeredGrantKindsWithNotes("git"); err == nil {
		t.Fatal("BrokeredGrantKindsWithNotes: expected fail-closed when fallback is disabled")
	}
	if _, _, err := BrokeredGrantKindsForRepo("git", "github.com/o/r"); err == nil {
		t.Fatal("BrokeredGrantKindsForRepo: expected fail-closed when fallback is disabled")
	}
	if _, _, _, complete := UserScopeSelectedPacksWithNotes(); complete {
		t.Fatal("UserScopeSelectedPacksWithNotes: expected incomplete when fallback is disabled")
	}
	if _, err := UserScopeConfig(true, func(string) {}); err == nil {
		t.Fatal("UserScopeConfig: expected fail-closed when fallback is disabled")
	}
}

func TestLiveUserConfigFallbackAfterRetriesAndImmediateRecovery(t *testing.T) {
	const validInitial = "packs = [\"git\"]\n[allow.git]\nalways = [\"push\"]\n[repos.app]\nrepo = \"github.com/o/r\"\n[repos.app.allow.git]\nalways = [\"push_tags\"]\n"
	const validUpdated = "packs = [\"git\"]\n[allow.git]\nalways = [\"push\", \"push_tags\"]\n"

	cfgPath := setupAuthorityTestUserConfig(t, validInitial)
	sleeps := stubAuthorityRetrySleep(t, nil)
	logBuf := enableLiveUserConfigFallbackForTest(t)

	// 1. Successful initial read populates the in-memory (user, sources) snapshot without writing any shadow file.
	beforeEntries, err := os.ReadDir(filepath.Dir(cfgPath))
	if err != nil {
		t.Fatal(err)
	}
	kinds, canonical, notes, err := BrokeredGrantKindsWithNotes("git")
	if err != nil || !canonical || !slices.Contains(kinds, "branch") || len(notes) != 0 {
		t.Fatalf("initial BrokeredGrantKindsWithNotes: kinds=%v canonical=%v notes=%v err=%v", kinds, canonical, notes, err)
	}
	afterEntries, err := os.ReadDir(filepath.Dir(cfgPath))
	if err != nil {
		t.Fatal(err)
	}
	if len(beforeEntries) != len(afterEntries) {
		t.Fatalf("config dir entries changed (%d -> %d); expected no on-disk shadow file", len(beforeEntries), len(afterEntries))
	}

	// 2. Introduce syntax error; retries run first, then fallback returns pre-edit snapshot + loud note.
	if err := os.WriteFile(cfgPath, []byte("packs = [\"git\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	*sleeps = nil
	kinds, canonical, notes, err = BrokeredGrantKindsWithNotes("git")
	if err != nil {
		t.Fatalf("BrokeredGrantKindsWithNotes with fallback: %v", err)
	}
	if !canonical || !slices.Contains(kinds, "branch") {
		t.Fatalf("fallback kinds=%v canonical=%v, want canonical with branch", kinds, canonical)
	}
	wantSleeps := []time.Duration{25 * time.Millisecond, 75 * time.Millisecond, 150 * time.Millisecond}
	if !slices.Equal(*sleeps, wantSleeps) {
		t.Errorf("retries before fallback = %v, want %v", *sleeps, wantSleeps)
	}
	if len(notes) != 1 || !strings.Contains(notes[0], cfgPath) || !strings.Contains(notes[0], "pre-edit") {
		t.Fatalf("fallback notes = %v, want 1 loud note naming %s", notes, cfgPath)
	}
	if !strings.Contains(logBuf.String(), cfgPath) {
		t.Fatalf("fallback log %q did not name failing config path %s", logBuf.String(), cfgPath)
	}

	// 3. BrokeredGrantKindsForRepo also falls back to pre-edit snapshot.
	repoKinds, repoCanonical, err := BrokeredGrantKindsForRepo("git", "github.com/o/r")
	if err != nil || !repoCanonical || !slices.Contains(repoKinds, "branch") || !slices.Contains(repoKinds, "tag") {
		t.Fatalf("BrokeredGrantKindsForRepo fallback: kinds=%v canonical=%v err=%v", repoKinds, repoCanonical, err)
	}

	// 4. UserScopeSelectedPacksWithNotes and UserScopeSelectedPacksWithNotesScoped also fall back with loud note.
	packs, pNotes, pProblems, complete := UserScopeSelectedPacksWithNotes()
	if !complete || len(pProblems) != 0 || len(packs) == 0 {
		t.Fatalf("UserScopeSelectedPacksWithNotes fallback: packs=%d problems=%v complete=%v", len(packs), pProblems, complete)
	}
	if len(pNotes) != 1 || !strings.Contains(pNotes[0], cfgPath) {
		t.Fatalf("UserScopeSelectedPacksWithNotes notes = %v, want note naming %s", pNotes, cfgPath)
	}
	sPacks, sNotes, sProblems, sComplete, cleanup := UserScopeSelectedPacksWithNotesScoped()
	defer cleanup()
	if !sComplete || len(sProblems) != 0 || len(sPacks) == 0 || len(sNotes) != 1 || !strings.Contains(sNotes[0], cfgPath) {
		t.Fatalf("UserScopeSelectedPacksWithNotesScoped fallback: packs=%d notes=%v problems=%v complete=%v", len(sPacks), sNotes, sProblems, sComplete)
	}

	// 5. Direct UserScopeConfig and UserScopeConfigWithSources also fall back with sources preserved.
	uCfg, uSrc, err := UserScopeConfigWithSources(true, func(string) {})
	if err != nil || uCfg == nil || uSrc == nil {
		t.Fatalf("UserScopeConfigWithSources fallback: cfg=%v src=%v err=%v", uCfg != nil, uSrc != nil, err)
	}

	// 6. Fixing the syntax error immediately adopts the new config and clears the note.
	logBuf.Reset()
	if err := os.WriteFile(cfgPath, []byte(validUpdated), 0o600); err != nil {
		t.Fatal(err)
	}
	kinds, canonical, notes, err = BrokeredGrantKindsWithNotes("git")
	if err != nil {
		t.Fatalf("recovered BrokeredGrantKindsWithNotes: %v", err)
	}
	if !canonical || !slices.Contains(kinds, "branch") || !slices.Contains(kinds, "tag") {
		t.Fatalf("recovered kinds=%v canonical=%v, want branch and tag", kinds, canonical)
	}
	if len(notes) != 0 {
		t.Fatalf("recovered notes=%v, want empty", notes)
	}
	if logBuf.Len() != 0 {
		t.Fatalf("recovered log=%q, want empty", logBuf.String())
	}
}

func TestLiveUserConfigFallbackNamesFailingFragmentPath(t *testing.T) {
	const valid = "packs = [\"git\"]\n[allow.git]\nalways = [\"push\"]\n"
	cfgPath := setupAuthorityTestUserConfig(t, valid)
	fragDir := filepath.Join(filepath.Dir(cfgPath), "config.d")
	if err := os.MkdirAll(fragDir, 0o700); err != nil {
		t.Fatal(err)
	}
	fragPath := filepath.Join(fragDir, "10-extra.toml")
	if err := os.WriteFile(fragPath, []byte("# valid fragment\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	stubAuthorityRetrySleep(t, nil)
	logBuf := enableLiveUserConfigFallbackForTest(t)

	if _, _, _, err := BrokeredGrantKindsWithNotes("git"); err != nil {
		t.Fatalf("initial read: %v", err)
	}
	if err := os.WriteFile(fragPath, []byte("packs = [\"unclosed\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	kinds, canonical, notes, err := BrokeredGrantKindsWithNotes("git")
	if err != nil || !canonical || !slices.Contains(kinds, "branch") {
		t.Fatalf("fragment fallback: kinds=%v canonical=%v err=%v", kinds, canonical, err)
	}
	if len(notes) != 1 || !strings.Contains(notes[0], fragPath) {
		t.Fatalf("notes = %v, want note naming fragment %s", notes, fragPath)
	}
	if !strings.Contains(logBuf.String(), fragPath) {
		t.Fatalf("log = %q, want fragment %s", logBuf.String(), fragPath)
	}
}

func TestLiveUserConfigFallbackFailsClosedOnInitialStartupAndPolicyRefusals(t *testing.T) {
	t.Run("initial startup without prior snapshot fails closed", func(t *testing.T) {
		setupAuthorityTestUserConfig(t, "packs = [\"git\"\n")
		stubAuthorityRetrySleep(t, nil)
		enableLiveUserConfigFallbackForTest(t)

		if _, _, _, err := BrokeredGrantKindsWithNotes("git"); err == nil {
			t.Fatal("expected initial startup syntax error to fail closed")
		}
		if _, _, _, complete := UserScopeSelectedPacksWithNotes(); complete {
			t.Fatal("expected initial startup syntax error to be incomplete")
		}
	})

	t.Run("validateReadableTOML refusal fails closed even with prior snapshot", func(t *testing.T) {
		cfgPath := setupAuthorityTestUserConfig(t, "packs = [\"git\"]\n[allow.git]\nalways = [\"push\"]\n")
		stubAuthorityRetrySleep(t, nil)
		enableLiveUserConfigFallbackForTest(t)

		if _, _, _, err := BrokeredGrantKindsWithNotes("git"); err != nil {
			t.Fatalf("initial read: %v", err)
		}
		if err := os.WriteFile(cfgPath, []byte("packs = true\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, _, _, err := BrokeredGrantKindsWithNotes("git"); err == nil {
			t.Fatal("expected validateReadableTOML refusal to fail closed")
		}
		if _, _, _, complete := UserScopeSelectedPacksWithNotes(); complete {
			t.Fatal("expected validateReadableTOML refusal to be incomplete")
		}
	})

	t.Run("live broker ignores unrecognized future top-level TOML keys without falling back", func(t *testing.T) {
		cfgPath := setupAuthorityTestUserConfig(t, "packs = [\"git\"]\n[allow.git]\nalways = [\"push\"]\n")
		fragDir := filepath.Join(filepath.Dir(cfgPath), "config.d")
		if err := os.MkdirAll(fragDir, 0o700); err != nil {
			t.Fatal(err)
		}
		stubAuthorityRetrySleep(t, nil)
		logBuf := enableLiveUserConfigFallbackForTest(t)

		// Initial read populates the snapshot.
		kinds, canonical, _, err := BrokeredGrantKindsWithNotes("git")
		if err != nil || !canonical || len(kinds) != 1 || kinds[0] != "branch" {
			t.Fatalf("initial read: kinds=%v canonical=%v err=%v", kinds, canonical, err)
		}

		// A newer yolo binary adds an unrecognized top-level table in config.d/work.toml.
		fragPath := filepath.Join(fragDir, "work.toml")
		if err := os.WriteFile(fragPath, []byte("[future_ec2_fences.dev]\ninstance_types = [\"t3.micro\"]\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		kinds, canonical, _, err = BrokeredGrantKindsWithNotes("git")
		if err != nil || !canonical || len(kinds) != 1 || kinds[0] != "branch" {
			t.Fatalf("live reload with future key in config.d: kinds=%v canonical=%v err=%v", kinds, canonical, err)
		}
		if !strings.Contains(logBuf.String(), `ignoring unrecognized TOML config key "future_ec2_fences"`) {
			t.Fatalf("expected forward-compat warning in broker log, got %q", logBuf.String())
		}

		// Revoking [allow.git] while keeping the future key must read the live empty policy,
		// never the stale pre-edit snapshot.
		if err := os.WriteFile(cfgPath, []byte("packs = [\"git\"]\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		kinds, canonical, _, err = BrokeredGrantKindsWithNotes("git")
		if err != nil {
			t.Fatalf("revocation with future key: %v", err)
		}
		if canonical || len(kinds) != 0 {
			t.Fatalf("revocation with future key must not fall back to stale snapshot: kinds=%v canonical=%v", kinds, canonical)
		}

		// Known retired/singular/scope refusals still fail closed in live broker mode.
		for _, tc := range []struct {
			name string
			body string
		}{
			{"retired brokered key", "brokered = {}\n"},
			{"singular typo mount", "mount = []\n"},
			{"workspace-only key in user scope", "[requests.git]\nread = true\n"},
		} {
			if err := os.WriteFile(cfgPath, []byte(tc.body), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, _, _, err := BrokeredGrantKindsWithNotes("git"); err == nil {
				t.Fatalf("%s: expected live broker reload to fail closed", tc.name)
			}
		}

		// Short-lived commands (fallback disabled) still refuse the unknown future key strictly.
		EnableLiveUserConfigFallback(nil)
		if err := os.WriteFile(cfgPath, []byte("packs = [\"git\"]\n[allow.git]\nalways = [\"push\"]\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, _, err := LoadReadableUserScopeConfigWithSources(true, nil); err == nil || !strings.Contains(err.Error(), `unknown TOML config key "future_ec2_fences"`) {
			t.Fatalf("expected strict CLI read to refuse unknown key, got err=%v", err)
		}
	})

	t.Run("live broker ignores unrecognized future shipped packs in config.d without falling back", func(t *testing.T) {
		cfgPath := setupAuthorityTestUserConfig(t, "packs = [\"git\"]\n[allow.git]\nalways = [\"push\"]\n")
		fragDir := filepath.Join(filepath.Dir(cfgPath), "config.d")
		if err := os.MkdirAll(fragDir, 0o700); err != nil {
			t.Fatal(err)
		}
		stubAuthorityRetrySleep(t, nil)
		logBuf := enableLiveUserConfigFallbackForTest(t)

		// Initial read populates the snapshot.
		kinds, canonical, _, err := BrokeredGrantKindsWithNotes("git")
		if err != nil || !canonical || len(kinds) != 1 || kinds[0] != "branch" {
			t.Fatalf("initial read: kinds=%v canonical=%v err=%v", kinds, canonical, err)
		}

		// A newer yolo binary adds a newly shipped bare pack and a yolo/<pack> handle in config.d/work.toml,
		// along with an [allow.<future>] table for its broker.
		fragPath := filepath.Join(fragDir, "work.toml")
		fragBody := "packs = [\"future-shipped-pack\", \"yolo/future-prefixed-pack\"]\n\n[allow.future-broker]\nalways = [\"read\"]\n"
		if err := os.WriteFile(fragPath, []byte(fragBody), 0o600); err != nil {
			t.Fatal(err)
		}
		kinds, canonical, _, err = BrokeredGrantKindsWithNotes("git")
		if err != nil || !canonical || len(kinds) != 1 || kinds[0] != "branch" {
			t.Fatalf("live reload with future shipped packs in config.d: kinds=%v canonical=%v err=%v", kinds, canonical, err)
		}
		repoKinds, repoCanonical, _, err := BrokeredGrantKindsForRepoWithNotes("git", "github.com/owner/repo")
		if err != nil || !repoCanonical || len(repoKinds) != 1 || repoKinds[0] != "branch" {
			t.Fatalf("repo live reload with future shipped packs in config.d: kinds=%v canonical=%v err=%v", repoKinds, repoCanonical, err)
		}
		if !strings.Contains(logBuf.String(), `ignoring unrecognized shipped pack "future-shipped-pack"`) {
			t.Fatalf("expected forward-compat log for bare shipped pack, got %q", logBuf.String())
		}
		if !strings.Contains(logBuf.String(), `ignoring unrecognized shipped pack "yolo/future-prefixed-pack"`) {
			t.Fatalf("expected forward-compat log for yolo/-prefixed shipped pack, got %q", logBuf.String())
		}

		// Revoking [allow.git] while the future shipped pack stays present must read the live empty policy,
		// never the stale pre-edit snapshot.
		if err := os.WriteFile(cfgPath, []byte("packs = [\"git\"]\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		kinds, canonical, _, err = BrokeredGrantKindsWithNotes("git")
		if err != nil {
			t.Fatalf("revocation with future shipped pack: %v", err)
		}
		if canonical || len(kinds) != 0 {
			t.Fatalf("revocation with future shipped pack must not fall back to stale snapshot: kinds=%v canonical=%v", kinds, canonical)
		}

		// Unknown third-party [pack_sources] handles still fail closed in live broker mode.
		if err := os.WriteFile(cfgPath, []byte("packs = [\"git\"]\n[allow.git]\nalways = [\"push\"]\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(fragPath, []byte("packs = [\"unknownsource/foo\"]\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, _, _, err := BrokeredGrantKindsWithNotes("git"); err == nil {
			t.Fatal("expected unknown third-party pack source to fail closed in live broker mode")
		}

		// Short-lived commands (fallback disabled) still refuse the unknown bare shipped pack strictly.
		EnableLiveUserConfigFallback(nil)
		if err := os.WriteFile(fragPath, []byte("packs = [\"future-shipped-pack\"]\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, _, _, err := BrokeredGrantKindsWithNotes("git"); err == nil || !strings.Contains(err.Error(), "only shipped packs may be named without a source") {
			t.Fatalf("expected strict CLI read to refuse unknown bare shipped pack, got err=%v", err)
		}
	})

	t.Run("missing/invalid include policy refusal fails closed", func(t *testing.T) {
		cfgPath := setupAuthorityTestUserConfig(t, "packs = [\"git\"]\n[allow.git]\nalways = [\"push\"]\n")
		stubAuthorityRetrySleep(t, nil)
		enableLiveUserConfigFallbackForTest(t)

		if _, _, _, err := BrokeredGrantKindsWithNotes("git"); err != nil {
			t.Fatalf("initial read: %v", err)
		}
		if err := os.WriteFile(cfgPath, []byte("include_if_found = [\"/abs/path.toml\"]\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, _, _, err := BrokeredGrantKindsWithNotes("git"); err == nil {
			t.Fatal("expected invalid include_if_found to fail closed")
		}
	})

	t.Run("off tombstone fails closed without falling back", func(t *testing.T) {
		cfgPath := setupAuthorityTestUserConfig(t, "packs = [\"git\", \"claude-auth\"]\n[allow.git]\nalways = [\"push\"]\n")
		stubAuthorityRetrySleep(t, nil)
		enableLiveUserConfigFallbackForTest(t)

		if _, _, _, err := BrokeredGrantKindsWithNotes("git"); err != nil {
			t.Fatalf("initial read: %v", err)
		}
		if err := os.WriteFile(cfgPath, []byte("packs = [\"git\", \"claude-auth\"]\n[allow.claude-auth]\noff = true\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		kinds, canonical, _, err := BrokeredGrantKindsWithNotes("git")
		if err != nil {
			t.Fatalf("off tombstone read: %v", err)
		}
		if canonical || len(kinds) != 0 {
			t.Fatalf("off tombstone: got kinds=%v canonical=%v, want non-canonical with 0 kinds", kinds, canonical)
		}
		if err := os.WriteFile(cfgPath, []byte("packs = [\"git\"]\n[allow]\ngit = \"off\"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, _, _, err := BrokeredGrantKindsWithNotes("git"); err == nil {
			t.Fatal("expected allow.git = \"off\" refusal to fail closed")
		}
	})

	t.Run("forbid_host fails closed", func(t *testing.T) {
		cfgPath := setupAuthorityTestUserConfig(t, "packs = [\"git\"]\n[allow.git]\nalways = [\"push\"]\n")
		stubAuthorityRetrySleep(t, nil)
		enableLiveUserConfigFallbackForTest(t)

		if _, _, _, err := BrokeredGrantKindsWithNotes("git"); err != nil {
			t.Fatalf("initial read: %v", err)
		}
		if err := os.WriteFile(cfgPath, []byte("forbid_host = true\npacks = [\"git\"]\n[allow.git]\nalways = [\"push\"]\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if !ForbidHostEnabled() {
			t.Fatal("expected ForbidHostEnabled() to be true")
		}
	})

	t.Run("EACCES wrapped in ErrUserConfigSyntax never falls back", func(t *testing.T) {
		cfgPath := setupAuthorityTestUserConfig(t, "packs = [\"git\"]\n[allow.git]\nalways = [\"push\"]\n")
		stubAuthorityRetrySleep(t, nil)
		enableLiveUserConfigFallbackForTest(t)

		if _, _, _, err := BrokeredGrantKindsWithNotes("git"); err != nil {
			t.Fatalf("initial read: %v", err)
		}
		if _, _, _, ok := fallbackLiveUserConfigSnapshot(cfgPath, &ErrUserConfigSyntax{Label: cfgPath, Err: syscall.EACCES}); ok {
			t.Fatal("expected EACCES wrapped in ErrUserConfigSyntax not to fall back")
		}
		if os.Geteuid() != 0 {
			if err := os.Chmod(cfgPath, 0o000); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(cfgPath, 0o600) })
			if _, _, _, err := BrokeredGrantKindsWithNotes("git"); err == nil {
				t.Fatal("expected EACCES chmod 0000 to fail closed")
			}
		}
	})
}

func TestLiveUserConfigFallbackIndependentOfBrokerlockAndConcurrentSafe(t *testing.T) {
	cfgPath := setupAuthorityTestUserConfig(t, "packs = [\"git\"]\n[allow.git]\nalways = [\"push\"]\n")
	sleeps := stubAuthorityRetrySleep(t, nil)
	enableLiveUserConfigFallbackForTest(t)

	if _, _, _, err := BrokeredGrantKindsWithNotes("git"); err != nil {
		t.Fatalf("initial read: %v", err)
	}
	if err := os.WriteFile(cfgPath, []byte("packs = [\"git\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Under brokerlock: 0 retries, fallback still works without deadlocking on brokerlock.
	lockDir := t.TempDir()
	err := brokerlock.WithTransaction(lockDir, func() error {
		kinds, canonical, notes, err := BrokeredGrantKindsWithNotes("git")
		if err != nil || !canonical || !slices.Contains(kinds, "branch") || len(notes) != 1 {
			t.Fatalf("under brokerlock fallback: kinds=%v canonical=%v notes=%v err=%v", kinds, canonical, notes, err)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("WithTransaction: %v", err)
	}
	if len(*sleeps) != 0 {
		t.Fatalf("expected 0 retries under brokerlock, got %v", *sleeps)
	}

	// Concurrent snapshot reads under fallback.
	authorityRetrySleep = func(time.Duration) {}
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			kinds, canonical, _, err := BrokeredGrantKindsWithNotes("git")
			if err != nil || !canonical || !slices.Contains(kinds, "branch") {
				t.Errorf("concurrent fallback: kinds=%v canonical=%v err=%v", kinds, canonical, err)
			}
		}()
	}
	wg.Wait()
}
