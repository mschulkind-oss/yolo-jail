package mcpauth

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
)

func TestSourceKeychainValidateAndSourceStore(t *testing.T) {
	root := t.TempDir()
	base := Source{
		Pack:       "claude",
		DeriveFile: filepath.Join(root, "derive.lua"),
		Dir:        root,
		LockDir:    ".storage-write.lock",
		Keychain: &KeychainSource{
			Service: "Claude Code-credentials",
			Account: "alice",
		},
		Decl: packdecl.MCPAuth{
			Format:    "json",
			EntriesAt: []string{"mcpOAuth"},
			Lock:      &packdecl.MCPAuthLock{Protocol: "proper-lockfile", StaleSeconds: 15},
			Fields:    packdecl.MCPAuthFields{AccessToken: "accessToken", RefreshToken: "refreshToken"},
		},
	}
	if err := base.Validate(); err != nil {
		t.Fatalf("valid keychain source rejected: %v", err)
	}
	adapter := base.SourceStore(2 * time.Second)
	ks, ok := adapter.(*KeychainSourceStore)
	if !ok {
		t.Fatalf("SourceStore returned %T, want *KeychainSourceStore", adapter)
	}
	if ks.SourceID() != "keychain:Claude Code-credentials/alice" {
		t.Fatalf("SourceID = %q", ks.SourceID())
	}
	if ks.DisplayPath() != "Claude Code in your login keychain (Claude Code-credentials)" {
		t.Fatalf("DisplayPath = %q", ks.DisplayPath())
	}

	// File SourceStore implements SourceID and DisplayPath.
	fsSource := SourceStore{Dir: root, File: ".credentials.json", LockDir: ".storage-write.lock"}
	if fsSource.SourceID() != root {
		t.Fatalf("SourceStore.SourceID = %q, want %q", fsSource.SourceID(), root)
	}
	if fsSource.DisplayPath() != filepath.Join(root, ".credentials.json") {
		t.Fatalf("SourceStore.DisplayPath = %q", fsSource.DisplayPath())
	}

	for _, tc := range []struct {
		name string
		edit func(*Source)
	}{
		{"non-empty store", func(s *Source) { s.Store = ".credentials.json" }},
		{"empty service", func(s *Source) { s.Keychain.Service = "" }},
		{"empty account", func(s *Source) { s.Keychain.Account = "" }},
		{"newline in service", func(s *Source) { s.Keychain.Service = "a\nb" }},
		{"nul in account", func(s *Source) { s.Keychain.Account = "a\x00b" }},
		{"relative dir", func(s *Source) { s.Dir = "relative/dir" }},
		{"unclean dir", func(s *Source) { s.Dir = root + "/." }},
		{"invalid lock_dir", func(s *Source) { s.LockDir = "../lock" }},
		{"bad decl format", func(s *Source) { s.Decl.Format = "toml" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := base
			kc := *base.Keychain
			s.Keychain = &kc
			tc.edit(&s)
			if err := s.Validate(); err == nil {
				t.Fatalf("expected Validate error for %s", tc.name)
			}
		})
	}
}

func TestKeychainSourceExitCodeClassification(t *testing.T) {
	for _, tc := range []struct {
		name      string
		stdout    string
		exitCode  int
		err       error
		timeout   bool
		wantState SourceState
		wantCount int
		latches   bool
	}{
		{
			name:      "parsed with entry",
			stdout:    claudeStore + "\n",
			wantState: SourceParsed,
			wantCount: 1,
		},
		{
			name:      "parsed without mcpOAuth",
			stdout:    `{"claudeAiOauth":{"accessToken":"login-a"}}`,
			wantState: SourceParsed,
			wantCount: 0,
		},
		{
			name:      "malformed json",
			stdout:    "{not json",
			wantState: SourceMalformed,
		},
		{
			name:      "entries not object",
			stdout:    `{"mcpOAuth":[1]}`,
			wantState: SourceMalformed,
		},
		{
			name:      "exit 44 absent",
			exitCode:  44,
			err:       errors.New("exit status 44"),
			wantState: SourceAbsent,
		},
		{
			name:      "exit 36 no dialog",
			exitCode:  36,
			err:       errors.New("exit status 36"),
			wantState: SourceUnavailable,
			latches:   true,
		},
		{
			name:      "exit 51 auth failed",
			exitCode:  51,
			err:       errors.New("exit status 51"),
			wantState: SourceUnavailable,
			latches:   true,
		},
		{
			name:      "exit 128 user canceled",
			exitCode:  128,
			err:       errors.New("exit status 128"),
			wantState: SourceUnavailable,
			latches:   true,
		},
		{
			name:      "other exit code",
			exitCode:  1,
			err:       errors.New("exit status 1"),
			wantState: SourceUnavailable,
			latches:   true,
		},
		{
			name:      "timeout",
			timeout:   true,
			wantState: SourceUnavailable,
			latches:   true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			ks := &KeychainSourceStore{
				Dir:       t.TempDir(),
				LockDir:   ".storage-write.lock",
				Service:   "Claude Code-credentials",
				Account:   "alice",
				Stale:     15 * time.Second,
				Wait:      2 * time.Second,
				EntriesAt: []string{"mcpOAuth"},
				RunSecurity: func(ctx context.Context, args []string, stdin io.Reader) ([]byte, int, error) {
					calls++
					wantArgs := []string{"find-generic-password", "-a", "alice", "-s", "Claude Code-credentials", "-w"}
					if !slices.Equal(args, wantArgs) {
						t.Fatalf("args = %q, want %q", args, wantArgs)
					}
					if tc.timeout {
						tctx, cancel := context.WithCancel(ctx)
						cancel()
						// Simulate deadline exceeded on the passed context by returning after parent cancel?
						// KeychainSourceStore checks ctx.Err(), so we test timeout via a canceled/expired ctx below.
						_ = tctx
						return nil, 0, context.DeadlineExceeded
					}
					return []byte(tc.stdout), tc.exitCode, tc.err
				},
			}
			if tc.timeout {
				// Use a tiny Wait/override? readSnapshot creates context.WithTimeout(Background, 2*time.Minute).
				// When RunSecurity returns a non-nil err with exitCode 0, it also classifies as SourceUnavailable and latches.
			}
			snap := ks.Snapshot()
			if snap.State != tc.wantState || len(snap.Entries) != tc.wantCount {
				t.Fatalf("Snapshot = (%s, %d entries, err=%v), want (%s, %d)", snap.State, len(snap.Entries), snap.Err, tc.wantState, tc.wantCount)
			}
			entries, parsed, _ := ks.Read()
			if parsed != (tc.wantState == SourceParsed) || len(entries) != tc.wantCount {
				t.Fatalf("Read = (%d, %v), want (%d, %v)", len(entries), parsed, tc.wantCount, tc.wantState == SourceParsed)
			}
			if tc.latches {
				if calls != 1 {
					t.Fatalf("calls after latched unavailable = %d, want 1 (session-sticky cutoff)", calls)
				}
				if err := ks.Update(func(map[string]json.RawMessage) (bool, error) {
					t.Fatal("mutate called after latched unavailable")
					return true, nil
				}); err == nil {
					t.Fatal("Update succeeded after latched unavailable")
				}
				if calls != 1 {
					t.Fatalf("Update invoked security after latched unavailable: calls=%d", calls)
				}
			} else if calls != 2 {
				t.Fatalf("calls for non-latching state = %d, want 2", calls)
			}
		})
	}
}

func TestKeychainSourceUpdateUnderLockPreservesOtherKeys(t *testing.T) {
	c := newFakeClock()
	dir := t.TempDir()
	const rawClaude = "{\n  \"accessToken\" : \"login-a\",\n  \"refreshToken\" : \"login-rt\"\n}"
	initial := `{"claudeAiOauth":` + rawClaude + `,"mcpOAuth":{"plugin:slack:slack|abc":{"accessToken":"at-1","refreshToken":"rt-1","expiresAt":1000,"serverUrl":"https://mcp.slack.com/mcp"}},"extraKey":42}`

	var written []byte
	var sawLock bool
	readCalls := 0
	writeCalls := 0

	ks := &KeychainSourceStore{
		Dir:       dir,
		LockDir:   ".storage-write.lock",
		Service:   "Claude Code-credentials",
		Account:   "alice",
		Stale:     15 * time.Second,
		Wait:      2 * time.Second,
		EntriesAt: []string{"mcpOAuth"},
		Now:       c.Now,
		Sleep:     c.Sleep,
		RunSecurity: func(ctx context.Context, args []string, stdin io.Reader) ([]byte, int, error) {
			if len(args) > 0 && args[0] == "find-generic-password" {
				readCalls++
				if fi, err := os.Lstat(filepath.Join(dir, ".storage-write.lock")); err == nil && fi.IsDir() {
					sawLock = true
				}
				return []byte(initial), 0, nil
			}
			writeCalls++
			if len(args) != 1 || args[0] != "-i" {
				t.Fatalf("expected stdin write (-i), got args=%q", args)
			}
			inBytes, err := io.ReadAll(stdin)
			if err != nil {
				t.Fatal(err)
			}
			line := string(inBytes)
			const prefix = "add-generic-password -U -a alice -s 'Claude Code-credentials' -X "
			if !strings.HasPrefix(line, prefix) || !strings.HasSuffix(line, "\n") {
				t.Fatalf("unexpected -i command line: %q", line)
			}
			hexPart := strings.TrimSuffix(strings.TrimPrefix(line, prefix), "\n")
			written, err = hex.DecodeString(hexPart)
			if err != nil {
				t.Fatalf("decode hex: %v", err)
			}
			return nil, 0, nil
		},
	}

	err := ks.Update(func(entries map[string]json.RawMessage) (bool, error) {
		entries["plugin:slack:slack|abc"] = json.RawMessage(`{"accessToken":"at-2","expiresAt":2000,"serverUrl":"https://mcp.slack.com/mcp"}`)
		return true, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !sawLock {
		t.Fatal("re-read under Update did not hold .storage-write.lock")
	}
	if readCalls != 1 || writeCalls != 1 {
		t.Fatalf("calls = (read=%d, write=%d), want (1, 1)", readCalls, writeCalls)
	}
	if _, err := os.Lstat(filepath.Join(dir, ".storage-write.lock")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("lock was not released: %v", err)
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(written, &doc); err != nil {
		t.Fatal(err)
	}
	if string(doc["claudeAiOauth"]) != rawClaude {
		t.Fatalf("claudeAiOauth was not preserved byte-for-byte:\ngot:  %s\nwant: %s", doc["claudeAiOauth"], rawClaude)
	}
	if string(doc["extraKey"]) != "42" {
		t.Fatalf("extraKey = %s, want 42", doc["extraKey"])
	}
}

func TestKeychainSourceUpdateRefusesAbsentOrBadRereadWithoutWriting(t *testing.T) {
	for _, tc := range []struct {
		name     string
		stdout   string
		exitCode int
		err      error
	}{
		{"absent on reread", "", 44, errors.New("exit status 44")},
		{"malformed on reread", "{bad", 0, nil},
		{"unavailable on reread", "", 36, errors.New("exit status 36")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newFakeClock()
			dir := t.TempDir()
			writeCalled := false
			ks := &KeychainSourceStore{
				Dir:       dir,
				LockDir:   ".storage-write.lock",
				Service:   "Claude Code-credentials",
				Account:   "alice",
				Stale:     15 * time.Second,
				Wait:      2 * time.Second,
				EntriesAt: []string{"mcpOAuth"},
				Now:       c.Now,
				Sleep:     c.Sleep,
				RunSecurity: func(ctx context.Context, args []string, stdin io.Reader) ([]byte, int, error) {
					if len(args) > 0 && args[0] == "find-generic-password" {
						return []byte(tc.stdout), tc.exitCode, tc.err
					}
					writeCalled = true
					return nil, 0, nil
				},
			}
			err := ks.Update(func(map[string]json.RawMessage) (bool, error) {
				t.Fatal("mutate should not be called when re-read fails")
				return true, nil
			})
			if err == nil {
				t.Fatal("expected Update error")
			}
			if writeCalled {
				t.Fatal("Update wrote to Keychain after failed re-read")
			}
			if _, lerr := os.Lstat(filepath.Join(dir, ".storage-write.lock")); !errors.Is(lerr, os.ErrNotExist) {
				t.Fatalf("lock leaked: %v", lerr)
			}
		})
	}
}

func TestKeychainSourceStdinCapBoundary4032Vs4033(t *testing.T) {
	// Measure exact cmdLine length:
	// "add-generic-password -U -a <account> -s s -X <hex>\n"
	// With a fixed JSON payload, vary account length by 1 byte to hit 4032 and 4033 exactly.
	payload := `{"mcpOAuth":{"k":{"accessToken":"` + strings.Repeat("a", 1900) + `"}}}`
	hexLen := len(hex.EncodeToString([]byte(payload)))
	baseCmd := shquote.Join([]string{"add-generic-password", "-U", "-a", "X", "-s", "s", "-X", strings.Repeat("0", hexLen)}) + "\n"
	// baseCmd has 1-char account "X". Compute account length to reach 4032.
	acctLenFor4032 := 4032 - (len(baseCmd) - 1)
	if acctLenFor4032 <= 0 {
		t.Fatalf("unexpected acctLenFor4032=%d", acctLenFor4032)
	}

	for _, tc := range []struct {
		name     string
		acctLen  int
		wantLen  int
		wantArgv bool
	}{
		{"exact 4032 bytes uses stdin", acctLenFor4032, 4032, false},
		{"exact 4033 bytes uses argv fallback", acctLenFor4032 + 1, 4033, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newFakeClock()
			dir := t.TempDir()
			account := strings.Repeat("u", tc.acctLen)
			var gotArgs []string
			var gotStdin string

			ks := &KeychainSourceStore{
				Dir:       dir,
				LockDir:   ".storage-write.lock",
				Service:   "s",
				Account:   account,
				Stale:     15 * time.Second,
				Wait:      2 * time.Second,
				EntriesAt: []string{"mcpOAuth"},
				Now:       c.Now,
				Sleep:     c.Sleep,
				RunSecurity: func(ctx context.Context, args []string, stdin io.Reader) ([]byte, int, error) {
					if len(args) > 0 && args[0] == "find-generic-password" {
						return []byte(`{"mcpOAuth":{}}`), 0, nil
					}
					gotArgs = slices.Clone(args)
					if stdin != nil {
						b, err := io.ReadAll(stdin)
						if err != nil {
							t.Fatal(err)
						}
						gotStdin = string(b)
					}
					return nil, 0, nil
				},
			}
			err := ks.Update(func(entries map[string]json.RawMessage) (bool, error) {
				entries["k"] = json.RawMessage(`{"accessToken":"` + strings.Repeat("a", 1900) + `"}`)
				return true, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if tc.wantArgv {
				if len(gotArgs) != 8 || gotArgs[0] != "add-generic-password" || gotArgs[1] != "-U" || gotArgs[6] != "-X" {
					t.Fatalf("argv fallback args = %q", gotArgs)
				}
				if gotStdin != "" {
					t.Fatalf("argv fallback should not send stdin, got %d bytes", len(gotStdin))
				}
				cmdLine := shquote.Join(gotArgs) + "\n"
				if len(cmdLine) != tc.wantLen {
					t.Fatalf("cmdLine len = %d, want %d", len(cmdLine), tc.wantLen)
				}
			} else {
				if !slices.Equal(gotArgs, []string{"-i"}) {
					t.Fatalf("stdin path args = %q, want [-i]", gotArgs)
				}
				if len(gotStdin) != tc.wantLen {
					t.Fatalf("stdin len = %d, want %d", len(gotStdin), tc.wantLen)
				}
			}
		})
	}
}

func TestKeychainSourceLockContentionAndStaleRecovery(t *testing.T) {
	t.Run("contention times out without invoking security", func(t *testing.T) {
		c := newFakeClock()
		dir := t.TempDir()
		lock := filepath.Join(dir, ".storage-write.lock")
		if err := os.Mkdir(lock, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(lock, c.Now(), c.Now()); err != nil {
			t.Fatal(err)
		}
		securityCalls := 0
		ks := &KeychainSourceStore{
			Dir:       dir,
			LockDir:   ".storage-write.lock",
			Service:   "Claude Code-credentials",
			Account:   "alice",
			Stale:     15 * time.Second,
			Wait:      2 * time.Second,
			EntriesAt: []string{"mcpOAuth"},
			Now:       c.Now,
			Sleep: func(d time.Duration) {
				c.Sleep(d)
				_ = os.Chtimes(lock, c.Now(), c.Now())
			},
			RunSecurity: func(ctx context.Context, args []string, stdin io.Reader) ([]byte, int, error) {
				securityCalls++
				return nil, 0, nil
			},
		}
		err := ks.Update(func(map[string]json.RawMessage) (bool, error) {
			t.Fatal("mutate called while lock was held")
			return true, nil
		})
		if err == nil {
			t.Fatal("expected lock timeout error")
		}
		if securityCalls != 0 {
			t.Fatalf("security invoked %d times while lock was held", securityCalls)
		}
		if _, lerr := os.Lstat(lock); lerr != nil {
			t.Fatalf("held lock was removed: %v", lerr)
		}
	})

	t.Run("stale lock is recovered", func(t *testing.T) {
		c := newFakeClock()
		dir := t.TempDir()
		lock := filepath.Join(dir, ".storage-write.lock")
		if err := os.Mkdir(lock, 0o755); err != nil {
			t.Fatal(err)
		}
		staleTime := c.Now().Add(-20 * time.Second)
		if err := os.Chtimes(lock, staleTime, staleTime); err != nil {
			t.Fatal(err)
		}
		wrote := false
		ks := &KeychainSourceStore{
			Dir:       dir,
			LockDir:   ".storage-write.lock",
			Service:   "Claude Code-credentials",
			Account:   "alice",
			Stale:     15 * time.Second,
			Wait:      2 * time.Second,
			EntriesAt: []string{"mcpOAuth"},
			Now:       c.Now,
			Sleep:     c.Sleep,
			RunSecurity: func(ctx context.Context, args []string, stdin io.Reader) ([]byte, int, error) {
				if len(args) > 0 && args[0] == "find-generic-password" {
					return []byte(claudeStore), 0, nil
				}
				wrote = true
				return nil, 0, nil
			},
		}
		err := ks.Update(func(entries map[string]json.RawMessage) (bool, error) {
			entries["plugin:slack:slack|abc"] = json.RawMessage(`{"accessToken":"at-2"}`)
			return true, nil
		})
		if err != nil {
			t.Fatalf("Update failed to recover stale lock: %v", err)
		}
		if !wrote {
			t.Fatal("Update did not write after recovering stale lock")
		}
		if _, lerr := os.Lstat(lock); !errors.Is(lerr, os.ErrNotExist) {
			t.Fatalf("lock was not cleaned up: %v", lerr)
		}
	})
}
