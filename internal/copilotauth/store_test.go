package copilotauth

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

type fakeExchanger struct {
	fn func(ctx context.Context, githubToken, enterpriseDomain string) (ExchangedToken, error)
}

func (f fakeExchanger) Exchange(ctx context.Context, githubToken, enterpriseDomain string) (ExchangedToken, error) {
	return f.fn(ctx, githubToken, enterpriseDomain)
}

func TestStorePermissionsAndMaxRead(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	statePath := filepath.Join(dir, StateFileName)
	lockPath := filepath.Join(dir, LockFileName)

	b := Broker{
		StatePath: statePath,
		LockPath:  lockPath,
	}
	st, err := b.Replace("ghu_secret_123", "", ExchangedToken{
		CopilotToken: "tid=1;proxy-ep=proxy.individual.githubcopilot.com",
		ExpiresAt:    time.Now().Add(30 * time.Minute).Unix(),
	})
	if err != nil {
		t.Fatalf("Replace: %v", err)
	}
	if st.Version != 1 || st.Generation != 1 {
		t.Fatalf("unexpected state: %+v", st)
	}

	dirInfo, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if perm := dirInfo.Mode().Perm(); perm != 0o700 {
		t.Errorf("dir perm = %04o, want 0700", perm)
	}
	fileInfo, err := os.Stat(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if perm := fileInfo.Mode().Perm(); perm != 0o600 {
		t.Errorf("file perm = %04o, want 0600", perm)
	}

	// Oversized file (> 1 MiB) is rejected.
	big := make([]byte, MaxStateReadBytes+10)
	for i := range big {
		big[i] = ' '
	}
	if err := os.WriteFile(statePath, big, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadState(statePath); !errors.Is(err, ErrStateTooLarge) {
		t.Errorf("ReadState oversized = %v, want ErrStateTooLarge", err)
	}
}

func TestDeriveAPIBaseURLAndEnterpriseDomain(t *testing.T) {
	cases := []struct {
		name       string
		token      string
		enterprise string
		want       string
	}{
		{
			name:  "proxy-ep individual",
			token: "tid=abc;exp=123;proxy-ep=proxy.individual.githubcopilot.com;sku=plus",
			want:  "https://api.individual.githubcopilot.com",
		},
		{
			name:       "proxy-ep enterprise",
			token:      "tid=abc;proxy-ep=proxy.enterprise.ghe.example.com",
			enterprise: "ghe.example.com",
			want:       "https://api.enterprise.ghe.example.com",
		},
		{
			name:  "proxy-ep with scheme",
			token: "proxy-ep=https://proxy.business.githubcopilot.com/v1",
			want:  "https://api.business.githubcopilot.com",
		},
		{
			name:  "fallback github.com",
			token: "tid=abc;exp=123",
			want:  "https://api.individual.githubcopilot.com",
		},
		{
			name:       "fallback enterprise",
			token:      "tid=abc;exp=123",
			enterprise: "ghe.internal.example",
			want:       "https://copilot-api.ghe.internal.example",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := DeriveAPIBaseURL(tc.token, tc.enterprise); got != tc.want {
				t.Errorf("DeriveAPIBaseURL(%q, %q) = %q, want %q", tc.token, tc.enterprise, got, tc.want)
			}
		})
	}

	if got, err := NormalizeEnterpriseDomain("https://GHE.Example.com/api/v3"); err != nil || got != "ghe.example.com" {
		t.Errorf("NormalizeEnterpriseDomain = %q, %v", got, err)
	}
	if got, err := NormalizeEnterpriseDomain("https://github.com"); err != nil || got != "" {
		t.Errorf("NormalizeEnterpriseDomain(github.com) = %q, %v", got, err)
	}
}

func TestDoubleCheckedRefreshAndConcurrentLockSerialization(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	statePath := filepath.Join(dir, StateFileName)
	lockPath := filepath.Join(dir, LockFileName)

	now := time.Unix(1_800_000_000, 0)
	var calls atomic.Int32
	started := make(chan struct{})
	release := make(chan struct{})

	ex := fakeExchanger{fn: func(ctx context.Context, gh, ent string) (ExchangedToken, error) {
		if calls.Add(1) == 1 {
			close(started)
			<-release
		}
		return ExchangedToken{
			CopilotToken: "tid=fresh;proxy-ep=proxy.individual.githubcopilot.com",
			ExpiresAt:    now.Add(30 * time.Minute).Unix(),
		}, nil
	}}

	b := Broker{
		StatePath: statePath,
		LockPath:  lockPath,
		Exchanger: ex,
		Now:       func() time.Time { return now },
	}
	// Seed an expired copilot token (inside the 5m proactive margin).
	if _, err := b.Replace("ghu_secret", "", ExchangedToken{
		CopilotToken: "tid=old;proxy-ep=proxy.individual.githubcopilot.com",
		ExpiresAt:    now.Add(4 * time.Minute).Unix(),
	}); err != nil {
		t.Fatal(err)
	}

	const workers = 6
	results := make([]TokenResult, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := range workers {
		go func() {
			defer wg.Done()
			results[i], errs[i] = b.Token(context.Background(), TokenRequest{})
		}()
	}

	<-started
	close(release)
	wg.Wait()

	if got := calls.Load(); got != 1 {
		t.Fatalf("exchanger called %d times, want 1 (double-checked refresh)", got)
	}
	for i := range workers {
		if errs[i] != nil {
			t.Fatalf("worker %d err: %v", i, errs[i])
		}
		if results[i].Generation != 2 || !strings.Contains(results[i].CopilotToken, "tid=fresh") {
			t.Errorf("worker %d result = %+v, want generation 2 fresh token", i, results[i])
		}
	}
}

func TestForceRefreshAndStaleGeneration(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	now := time.Unix(1_800_000_000, 0)
	var calls atomic.Int32

	b := Broker{
		StatePath: filepath.Join(dir, StateFileName),
		LockPath:  filepath.Join(dir, LockFileName),
		Now:       func() time.Time { return now },
		Exchanger: fakeExchanger{fn: func(ctx context.Context, gh, ent string) (ExchangedToken, error) {
			n := calls.Add(1)
			return ExchangedToken{
				CopilotToken: "tid=gen" + string(rune('0'+n)) + ";proxy-ep=proxy.individual.githubcopilot.com",
				ExpiresAt:    now.Add(30 * time.Minute).Unix(),
			}, nil
		}},
	}
	if _, err := b.Replace("ghu_secret", "", ExchangedToken{
		CopilotToken: "tid=init;proxy-ep=proxy.individual.githubcopilot.com",
		ExpiresAt:    now.Add(30 * time.Minute).Unix(),
	}); err != nil {
		t.Fatal(err)
	}

	// Normal request uses cached generation 1.
	res, err := b.Token(context.Background(), TokenRequest{})
	if err != nil || res.Generation != 1 || calls.Load() != 0 {
		t.Fatalf("cached Token = %+v, err=%v, calls=%d", res, err, calls.Load())
	}

	// ForceRefresh with StaleGeneration=1 refreshes to generation 2.
	res, err = b.Token(context.Background(), TokenRequest{ForceRefresh: true, StaleGeneration: 1})
	if err != nil || res.Generation != 2 || calls.Load() != 1 {
		t.Fatalf("forced Token = %+v, err=%v, calls=%d", res, err, calls.Load())
	}

	// Another caller with StaleGeneration=1 reuses generation 2 without hitting upstream.
	res, err = b.Token(context.Background(), TokenRequest{ForceRefresh: true, StaleGeneration: 1})
	if err != nil || res.Generation != 2 || calls.Load() != 1 {
		t.Fatalf("stale-satisfied Token = %+v, err=%v, calls=%d", res, err, calls.Load())
	}
}

func TestLockTimeoutAndLoginRequiredPreservesGitHubToken(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	lockPath := filepath.Join(dir, LockFileName)
	statePath := filepath.Join(dir, StateFileName)
	now := time.Unix(1_800_000_000, 0)

	b := Broker{
		StatePath:   statePath,
		LockPath:    lockPath,
		LockTimeout: 40 * time.Millisecond,
		Now:         func() time.Time { return now },
		Exchanger: fakeExchanger{fn: func(ctx context.Context, gh, ent string) (ExchangedToken, error) {
			return ExchangedToken{}, ErrLoginRequired
		}},
	}
	if _, err := b.Replace("ghu_keep_me", "ghe.example.com", ExchangedToken{
		CopilotToken: "tid=old",
		ExpiresAt:    now.Add(1 * time.Minute).Unix(),
	}); err != nil {
		t.Fatal(err)
	}

	// Hold refresh.lock from an independent file descriptor.
	lf, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(lf.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		lf.Close()
		t.Fatal(err)
	}
	_, lockErr := b.Token(context.Background(), TokenRequest{ForceRefresh: true})
	_ = syscall.Flock(int(lf.Fd()), syscall.LOCK_UN)
	lf.Close()
	if !errors.Is(lockErr, ErrLockTimeout) {
		t.Fatalf("locked Token = %v, want ErrLockTimeout", lockErr)
	}

	// Upstream 401/403 returns ErrLoginRequired, clears copilot_token, and keeps github_token.
	_, err = b.Token(context.Background(), TokenRequest{ForceRefresh: true})
	if !errors.Is(err, ErrLoginRequired) {
		t.Fatalf("Token = %v, want ErrLoginRequired", err)
	}
	raw, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	var st State
	if err := json.Unmarshal(raw, &st); err != nil {
		t.Fatal(err)
	}
	if st.GitHubToken != "ghu_keep_me" {
		t.Errorf("github_token = %q, want ghu_keep_me", st.GitHubToken)
	}
	if st.CopilotToken != "" || st.CopilotExpiresAt != 0 {
		t.Errorf("expected cleared copilot_token, got %+v", st)
	}
}
