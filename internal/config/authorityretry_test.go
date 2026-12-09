package config

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerlock"
	"github.com/mschulkind-oss/yolo-jail/internal/configdoc"
)

func TestHandleParseFailureWrapsErrUserConfigSyntax(t *testing.T) {
	dir := t.TempDir()

	t.Run("TOML parse failure", func(t *testing.T) {
		p := filepath.Join(dir, "config.toml")
		if err := os.WriteFile(p, []byte("packs = [\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		_, _, _, err := loadTOMLConfigFile(p, p, true, discard, false, SchemaScopeUserOnly, readAt{})
		if err == nil {
			t.Fatal("expected error for invalid TOML")
		}
		var syn *ErrUserConfigSyntax
		if !errors.As(err, &syn) {
			t.Fatalf("expected *ErrUserConfigSyntax, got %T (%v)", err, err)
		}
		if syn.Label != p {
			t.Errorf("Label = %q, want %q", syn.Label, p)
		}
		if syn.Err == nil {
			t.Fatal("expected non-nil underlying Err")
		}
		want := "Failed to parse " + p + ": " + syn.Err.Error()
		if err.Error() != want {
			t.Errorf("Error() = %q, want %q", err.Error(), want)
		}
	})

	t.Run("JSONC parse failure", func(t *testing.T) {
		p := filepath.Join(dir, "config.jsonc")
		if err := os.WriteFile(p, []byte("{broken"), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := LoadJSONCFile(p, p, true, discard)
		if err == nil {
			t.Fatal("expected error for invalid JSONC")
		}
		var syn *ErrUserConfigSyntax
		if !errors.As(err, &syn) {
			t.Fatalf("expected *ErrUserConfigSyntax, got %T (%v)", err, err)
		}
		if syn.Label != p {
			t.Errorf("Label = %q, want %q", syn.Label, p)
		}
		if syn.Err == nil {
			t.Fatal("expected non-nil underlying Err")
		}
		want := "Failed to parse " + p + ": " + syn.Err.Error()
		if err.Error() != want {
			t.Errorf("Error() = %q, want %q", err.Error(), want)
		}
	})
}

func TestIsTransientAuthorityReadErr(t *testing.T) {
	doc, parseErr := configdoc.Parse([]byte("packs = [\n"), configdoc.TOML)
	if parseErr == nil || doc != nil {
		t.Fatalf("expected parseErr, got doc=%v err=%v", doc, parseErr)
	}

	retryable := []struct {
		name string
		err  error
	}{
		{"ENOENT", syscall.ENOENT},
		{"fs.ErrNotExist", fs.ErrNotExist},
		{"EAGAIN", syscall.EAGAIN},
		{"ESTALE", syscall.ESTALE},
		{"io.EOF", io.EOF},
		{"io.ErrUnexpectedEOF", io.ErrUnexpectedEOF},
		{"ErrUserConfigSyntax", &ErrUserConfigSyntax{Label: "config.toml", Err: parseErr}},
		{"wrapped ErrUserConfigSyntax", fmt.Errorf("read user config: %w", &ErrUserConfigSyntax{Label: "config.toml", Err: parseErr})},
		{"git index.lock", errors.New("fatal: Unable to create '/tmp/repo/.git/index.lock': File exists.")},
		{"git cannot lock ref", errors.New("error: cannot lock ref 'refs/heads/main': is at abc but expected def")},
	}
	for _, tc := range retryable {
		if !isTransientAuthorityReadErr(tc.err) {
			t.Errorf("isTransientAuthorityReadErr(%s) = false, want true", tc.name)
		}
	}

	// Build a real validateReadableTOML refusal.
	validDoc, err := configdoc.Parse([]byte("unknown_policy_key = 1\n"), configdoc.TOML)
	if err != nil {
		t.Fatal(err)
	}
	validateErr := validateReadableTOML(validDoc.Values, SchemaScopeUserOnly, "config.toml", validDoc.Index)
	if validateErr == nil {
		t.Fatal("expected validateReadableTOML error")
	}

	nonRetryable := []struct {
		name string
		err  error
	}{
		{"nil", nil},
		{"validateReadableTOML", validateErr},
		{"missing include", configErr("include_if_found[0]: must be a relative path")},
		{"EACCES", syscall.EACCES},
		{"fs.ErrPermission", fs.ErrPermission},
		{"ErrUserConfigSyntax wrapping EACCES", &ErrUserConfigSyntax{Label: "config.toml", Err: syscall.EACCES}},
		{"escaping symlink", errors.New("root \"../escape\" escapes source root /tmp/pack")},
		{"duplicate broker sources", errors.New("selected call brokers a and b declare duplicate source \"tasks\"")},
	}
	for _, tc := range nonRetryable {
		if isTransientAuthorityReadErr(tc.err) {
			t.Errorf("isTransientAuthorityReadErr(%s) = true, want false", tc.name)
		}
	}
}

func setupAuthorityTestUserConfig(t *testing.T, body string) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	cfgPath := filepath.Join(home, ".config", "yolo-jail", "config.toml")
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgPath, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return cfgPath
}

func stubAuthorityRetrySleep(t *testing.T, onSleep func(attempt int, d time.Duration)) *[]time.Duration {
	t.Helper()
	var sleeps []time.Duration
	prev := authorityRetrySleep
	authorityRetrySleep = func(d time.Duration) {
		sleeps = append(sleeps, d)
		if onSleep != nil {
			onSleep(len(sleeps), d)
		}
	}
	t.Cleanup(func() { authorityRetrySleep = prev })
	return &sleeps
}

func TestAuthorityReadRetrySucceeds(t *testing.T) {
	const validConfig = "packs = [\"git\"]\n[allow.git]\nalways = [\"push\"]\n[repos.app]\nrepo = \"github.com/o/r\"\n[repos.app.allow.git]\nalways = [\"push_tags\"]\n"

	t.Run("BrokeredGrantKindsWithNotes", func(t *testing.T) {
		cfgPath := setupAuthorityTestUserConfig(t, "packs = [\"git\"\n")
		sleeps := stubAuthorityRetrySleep(t, func(attempt int, _ time.Duration) {
			if attempt == 2 {
				if err := os.WriteFile(cfgPath, []byte(validConfig), 0o600); err != nil {
					t.Fatal(err)
				}
			}
		})
		kinds, canonical, _, err := BrokeredGrantKindsWithNotes("git")
		if err != nil {
			t.Fatalf("BrokeredGrantKindsWithNotes: %v", err)
		}
		if !canonical || !slices.Contains(kinds, "branch") {
			t.Fatalf("got kinds=%v canonical=%v, want canonical with branch", kinds, canonical)
		}
		wantSleeps := []time.Duration{25 * time.Millisecond, 75 * time.Millisecond}
		if !slices.Equal(*sleeps, wantSleeps) {
			t.Errorf("sleeps = %v, want %v", *sleeps, wantSleeps)
		}
	})

	t.Run("BrokeredGrantKindsForRepo", func(t *testing.T) {
		cfgPath := setupAuthorityTestUserConfig(t, "packs = [\"git\"\n")
		sleeps := stubAuthorityRetrySleep(t, func(attempt int, _ time.Duration) {
			if attempt == 3 {
				if err := os.WriteFile(cfgPath, []byte(validConfig), 0o600); err != nil {
					t.Fatal(err)
				}
			}
		})
		kinds, canonical, err := BrokeredGrantKindsForRepo("git", "github.com/o/r")
		if err != nil {
			t.Fatalf("BrokeredGrantKindsForRepo: %v", err)
		}
		if !canonical || !slices.Contains(kinds, "branch") || !slices.Contains(kinds, "tag") {
			t.Fatalf("got kinds=%v canonical=%v, want canonical with branch and tag", kinds, canonical)
		}
		wantSleeps := []time.Duration{25 * time.Millisecond, 75 * time.Millisecond, 150 * time.Millisecond}
		if !slices.Equal(*sleeps, wantSleeps) {
			t.Errorf("sleeps = %v, want %v", *sleeps, wantSleeps)
		}
	})

	t.Run("UserScopeSelectedPacksWithNotes", func(t *testing.T) {
		cfgPath := setupAuthorityTestUserConfig(t, "packs = [\"git\"\n")
		sleeps := stubAuthorityRetrySleep(t, func(attempt int, _ time.Duration) {
			if attempt == 1 {
				if err := os.WriteFile(cfgPath, []byte(validConfig), 0o600); err != nil {
					t.Fatal(err)
				}
			}
		})
		packs, _, problems, complete := UserScopeSelectedPacksWithNotes()
		if !complete || len(problems) != 0 || len(packs) == 0 {
			t.Fatalf("got packs=%d problems=%v complete=%v, want complete non-empty", len(packs), problems, complete)
		}
		wantSleeps := []time.Duration{25 * time.Millisecond}
		if !slices.Equal(*sleeps, wantSleeps) {
			t.Errorf("sleeps = %v, want %v", *sleeps, wantSleeps)
		}
	})

	t.Run("UserScopeSelectedPacksWithNotesScoped", func(t *testing.T) {
		cfgPath := setupAuthorityTestUserConfig(t, "packs = [\"git\"\n")
		sleeps := stubAuthorityRetrySleep(t, func(attempt int, _ time.Duration) {
			if attempt == 2 {
				if err := os.WriteFile(cfgPath, []byte(validConfig), 0o600); err != nil {
					t.Fatal(err)
				}
			}
		})
		packs, _, problems, complete, cleanup := UserScopeSelectedPacksWithNotesScoped()
		defer cleanup()
		if !complete || len(problems) != 0 || len(packs) == 0 {
			t.Fatalf("got packs=%d problems=%v complete=%v, want complete non-empty", len(packs), problems, complete)
		}
		wantSleeps := []time.Duration{25 * time.Millisecond, 75 * time.Millisecond}
		if !slices.Equal(*sleeps, wantSleeps) {
			t.Errorf("sleeps = %v, want %v", *sleeps, wantSleeps)
		}
	})
}

func TestAuthorityReadRetryBoundedAndSkippedUnderBrokerlock(t *testing.T) {
	t.Run("bounded 3 retries when unlocked", func(t *testing.T) {
		setupAuthorityTestUserConfig(t, "packs = [\"git\"\n")
		sleeps := stubAuthorityRetrySleep(t, nil)

		_, _, _, err := BrokeredGrantKindsWithNotes("git")
		if err == nil {
			t.Fatal("expected syntax error after exhausting retries")
		}
		wantSleeps := []time.Duration{25 * time.Millisecond, 75 * time.Millisecond, 150 * time.Millisecond}
		if !slices.Equal(*sleeps, wantSleeps) {
			t.Errorf("sleeps = %v, want %v", *sleeps, wantSleeps)
		}
	})

	t.Run("0 retries when brokerlock held", func(t *testing.T) {
		setupAuthorityTestUserConfig(t, "packs = [\"git\"\n")
		sleeps := stubAuthorityRetrySleep(t, nil)
		lockDir := t.TempDir()

		err := brokerlock.WithTransaction(lockDir, func() error {
			if _, _, _, err := BrokeredGrantKindsWithNotes("git"); err == nil {
				t.Fatal("BrokeredGrantKindsWithNotes: expected error")
			}
			if _, _, err := BrokeredGrantKindsForRepo("git", "github.com/o/r"); err == nil {
				t.Fatal("BrokeredGrantKindsForRepo: expected error")
			}
			if _, _, _, complete := UserScopeSelectedPacksWithNotes(); complete {
				t.Fatal("UserScopeSelectedPacksWithNotes: expected incomplete")
			}
			_, _, _, complete, cleanup := UserScopeSelectedPacksWithNotesScoped()
			defer cleanup()
			if complete {
				t.Fatal("UserScopeSelectedPacksWithNotesScoped: expected incomplete")
			}
			return nil
		})
		if err != nil {
			t.Fatalf("WithTransaction: %v", err)
		}
		if len(*sleeps) != 0 {
			t.Errorf("sleeps under brokerlock = %v, want 0 retries", *sleeps)
		}
	})
}

func TestAuthorityReadNeverRetriesNonRetryableRefusal(t *testing.T) {
	// validateReadableTOML refusal (unknown top-level key in user config).
	setupAuthorityTestUserConfig(t, "unknown_policy_key = true\n")
	sleeps := stubAuthorityRetrySleep(t, nil)

	if _, _, _, err := BrokeredGrantKindsWithNotes("git"); err == nil {
		t.Fatal("BrokeredGrantKindsWithNotes: expected refusal")
	}
	if _, _, err := BrokeredGrantKindsForRepo("git", "github.com/o/r"); err == nil {
		t.Fatal("BrokeredGrantKindsForRepo: expected refusal")
	}
	if _, _, problems, complete := UserScopeSelectedPacksWithNotes(); complete || len(problems) == 0 {
		t.Fatalf("UserScopeSelectedPacksWithNotes: got complete=%v problems=%v", complete, problems)
	}
	_, _, problems, complete, cleanup := UserScopeSelectedPacksWithNotesScoped()
	defer cleanup()
	if complete || len(problems) == 0 {
		t.Fatalf("UserScopeSelectedPacksWithNotesScoped: got complete=%v problems=%v", complete, problems)
	}
	if len(*sleeps) != 0 {
		t.Errorf("sleeps for non-retryable refusal = %v, want 0", *sleeps)
	}
}

func TestWriteSnapshotUsesAtomicTempFileAndRename(t *testing.T) {
	dir := t.TempDir()
	hostTarget := filepath.Join(t.TempDir(), "host-file")
	if err := os.WriteFile(hostTarget, []byte("keep\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	snapPath := filepath.Join(dir, "snapshot.json")
	if err := os.Symlink(hostTarget, snapPath); err != nil {
		t.Fatal(err)
	}

	if err := writeSnapshot(snapPath, `{"ok":true}`); err != nil {
		t.Fatalf("writeSnapshot: %v", err)
	}

	// Symlink target must be untouched (atomic rename replaces the link rather than writing through it).
	gotTarget, err := os.ReadFile(hostTarget)
	if err != nil || string(gotTarget) != "keep\n" {
		t.Fatalf("hostTarget = %q, %v; want untouched", gotTarget, err)
	}
	fi, err := os.Lstat(snapPath)
	if err != nil || !fi.Mode().IsRegular() {
		t.Fatalf("snapPath is not a regular file: %v", err)
	}
	gotSnap, err := os.ReadFile(snapPath)
	if err != nil || string(gotSnap) != "{\"ok\":true}\n" {
		t.Fatalf("snapPath = %q, %v", gotSnap, err)
	}
	// No leftover temp files in dir.
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".snapshot.json.") {
			t.Errorf("leftover temp file: %s", e.Name())
		}
	}
}
