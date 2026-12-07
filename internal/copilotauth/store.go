// Package copilotauth owns the host-side canonical GitHub Copilot credential
// store, refresh-lock serialization, upstream token exchange, and the
// copilot-auth-broker host daemon.
package copilotauth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

const (
	StateVersion      = 1
	MaxStateReadBytes = 1 << 20 // 1 MiB
	LoopholeName      = "copilot-auth-broker"
	StateFileName     = "credentials.json"
	LockFileName      = "refresh.lock"

	DefaultRefreshLead = 5 * time.Minute
	DefaultLockTimeout = 5 * time.Second
)

var (
	// ErrLoginRequired means no canonical GitHub token exists or GitHub
	// permanently rejected it (401/403). The long-lived github_token is left
	// intact on 401/403 so status can report the state, and callers are
	// directed to `yolo copilot-auth login` or `yolo copilot-auth import`.
	ErrLoginRequired = errors.New("GitHub Copilot authentication required; run `yolo copilot-auth login` or `yolo copilot-auth import` on the host")

	// ErrLockTimeout means refresh.lock could not be acquired within the lock timeout.
	ErrLockTimeout = errors.New("timed out waiting for copilot-auth refresh.lock")

	// ErrStateTooLarge means credentials.json exceeded MaxStateReadBytes.
	ErrStateTooLarge = errors.New("copilot credential state exceeds 1 MiB limit")
)

// DefaultStatePath returns the canonical host credentials.json path.
func DefaultStatePath() string {
	return filepath.Join(paths.LoopholeStateDir(LoopholeName), StateFileName)
}

// State is the version-1 canonical host credential state.
// CopilotExpiresAt is Unix seconds.
type State struct {
	Version          int    `json:"version"`
	GitHubToken      string `json:"github_token"`
	EnterpriseDomain string `json:"enterprise_domain"`
	CopilotToken     string `json:"copilot_token"`
	CopilotExpiresAt int64  `json:"copilot_expires_at"`
	APIBaseURL       string `json:"api_base_url"`
	Generation       uint64 `json:"generation"`
}

func (s State) validate() error {
	if s.Version != StateVersion {
		return fmt.Errorf("unsupported Copilot credential state version %d", s.Version)
	}
	if s.GitHubToken == "" {
		return errors.New("copilot credential state has no github_token")
	}
	if s.Generation == 0 {
		return errors.New("copilot credential generation must be positive")
	}
	return nil
}

// NormalizeEnterpriseDomain normalizes a GitHub Enterprise domain input
// (stripping scheme/path/whitespace) and returns "" for github.com.
func NormalizeEnterpriseDomain(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", nil
	}
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil {
		return "", fmt.Errorf("invalid enterprise domain %q: %w", raw, err)
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if host == "" {
		return "", fmt.Errorf("invalid enterprise domain %q: empty host", raw)
	}
	if strings.ContainsAny(host, " /\\?#@") {
		return "", fmt.Errorf("invalid enterprise domain %q", raw)
	}
	if host == "github.com" {
		return "", nil
	}
	return host, nil
}

// DeriveAPIBaseURL parses proxy-ep=<host> from a Copilot token string and
// rewrites leading "proxy." to "api." with https://. When proxy-ep= is absent,
// it falls back to https://copilot-api.<enterprise_domain> if enterpriseDomain
// is non-empty, or https://api.individual.githubcopilot.com otherwise.
func DeriveAPIBaseURL(copilotToken, enterpriseDomain string) string {
	for _, part := range strings.Split(copilotToken, ";") {
		part = strings.TrimSpace(part)
		if !strings.HasPrefix(part, "proxy-ep=") {
			continue
		}
		ep := strings.TrimSpace(strings.TrimPrefix(part, "proxy-ep="))
		if ep == "" {
			continue
		}
		if strings.Contains(ep, "://") {
			if u, err := url.Parse(ep); err == nil && u.Host != "" {
				ep = u.Host
			}
		} else {
			ep = strings.SplitN(ep, "/", 2)[0]
		}
		if ep == "" {
			continue
		}
		if strings.HasPrefix(strings.ToLower(ep), "proxy.") {
			ep = "api." + ep[len("proxy."):]
		}
		return "https://" + ep
	}
	if enterpriseDomain != "" {
		return "https://copilot-api." + enterpriseDomain
	}
	return "https://api.individual.githubcopilot.com"
}

func loadState(path string) (State, error) {
	f, err := os.Open(path)
	if err != nil {
		return State{}, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, MaxStateReadBytes+1))
	if err != nil {
		return State{}, err
	}
	if len(data) > MaxStateReadBytes {
		return State{}, ErrStateTooLarge
	}
	var state State
	if err := json.Unmarshal(data, &state); err != nil {
		return State{}, fmt.Errorf("decode Copilot credential state: %w", err)
	}
	if err := state.validate(); err != nil {
		return State{}, err
	}
	if state.APIBaseURL == "" {
		state.APIBaseURL = DeriveAPIBaseURL(state.CopilotToken, state.EnterpriseDomain)
	}
	return state, nil
}

// ReadState reads and validates canonical state without acquiring refresh.lock.
func ReadState(path string) (State, error) {
	return loadState(path)
}

// HasLogin reports whether the canonical host Copilot credential store
// currently holds a valid login.
func HasLogin() bool {
	_, err := ReadState(DefaultStatePath())
	return err == nil
}

func ensureStateDir(dir string, create bool) error {
	if create {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return fmt.Errorf("create Copilot credential directory: %w", err)
		}
	} else if _, err := os.Stat(dir); err != nil {
		return fmt.Errorf("copilot credential directory %s is gone, and this daemon does not recreate it: %w", dir, err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return fmt.Errorf("secure Copilot credential directory: %w", err)
	}
	return nil
}

func writeStateIn(path string, state State, create bool) error {
	if state.Version == 0 {
		state.Version = StateVersion
	}
	if state.APIBaseURL == "" {
		state.APIBaseURL = DeriveAPIBaseURL(state.CopilotToken, state.EnterpriseDomain)
	}
	if err := state.validate(); err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := ensureStateDir(dir, create); err != nil {
		return err
	}
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return fmt.Errorf("encode Copilot credential state: %w", err)
	}
	data = append(data, '\n')
	tmp, err := os.CreateTemp(dir, ".copilot-auth.*")
	if err != nil {
		return fmt.Errorf("create temporary Copilot credential state: %w", err)
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return fmt.Errorf("secure temporary Copilot credential state: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("write temporary Copilot credential state: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("sync temporary Copilot credential state: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temporary Copilot credential state: %w", err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("replace Copilot credential state: %w", err)
	}
	return nil
}

// TokenRequest controls Broker.Token.
type TokenRequest struct {
	ForceRefresh    bool   `json:"force_refresh,omitempty"`
	StaleGeneration uint64 `json:"stale_generation,omitempty"`
}

// TokenResult is returned by Broker.Token (and serialized for POST /v1/token).
// It never includes github_token.
type TokenResult struct {
	CopilotToken string `json:"copilot_token"`
	ExpiresAt    int64  `json:"expires_at"`
	APIBaseURL   string `json:"api_base_url"`
	Generation   uint64 `json:"generation"`
}

// Exchanger exchanges a long-lived GitHub OAuth token for a short-lived Copilot API token.
type Exchanger interface {
	Exchange(ctx context.Context, githubToken, enterpriseDomain string) (ExchangedToken, error)
}

// ExchangedToken is the result of a Copilot token exchange.
type ExchangedToken struct {
	CopilotToken string
	ExpiresAt    int64 // Unix seconds
}

// Broker serializes all state reads/writes and token refreshes via refresh.lock.
type Broker struct {
	StatePath   string
	LockPath    string
	Exchanger   Exchanger
	RefreshLead time.Duration
	LockTimeout time.Duration
	Now         func() time.Time
	NoCreateDir bool
}

func (b Broker) now() time.Time {
	if b.Now != nil {
		return b.Now()
	}
	return time.Now()
}

func (b Broker) lead() time.Duration {
	if b.RefreshLead > 0 {
		return b.RefreshLead
	}
	return DefaultRefreshLead
}

func (b Broker) lockTimeout() time.Duration {
	if b.LockTimeout > 0 {
		return b.LockTimeout
	}
	return DefaultLockTimeout
}

func (b Broker) isFresh(state State) bool {
	if state.CopilotToken == "" || state.CopilotExpiresAt <= 0 {
		return false
	}
	expiresAt := time.Unix(state.CopilotExpiresAt, 0)
	return expiresAt.Sub(b.now()) > b.lead()
}

func (b Broker) shouldReuseCached(state State, req TokenRequest) bool {
	if !b.isFresh(state) {
		return false
	}
	if !req.ForceRefresh {
		return true
	}
	// If the caller specified stale_generation and another writer already
	// minted a newer generation, reuse it without hitting GitHub again.
	return req.StaleGeneration != 0 && state.Generation > req.StaleGeneration
}

// Current reads the current state without refreshing.
func (b Broker) Current() (State, error) {
	if b.StatePath == "" {
		return State{}, errors.New("copilot auth broker state path is required")
	}
	return loadState(b.StatePath)
}

// Replace installs a newly authenticated GitHub token + Copilot token under refresh.lock.
func (b Broker) Replace(githubToken, enterpriseDomain string, tok ExchangedToken) (State, error) {
	if b.StatePath == "" || b.LockPath == "" {
		return State{}, errors.New("copilot auth broker state and lock paths are required")
	}
	if githubToken == "" {
		return State{}, errors.New("github_token is required")
	}
	domain, err := NormalizeEnterpriseDomain(enterpriseDomain)
	if err != nil {
		return State{}, err
	}
	var installed State
	err = b.withLock(func() error {
		generation := uint64(1)
		if current, err := loadState(b.StatePath); err == nil {
			generation = current.Generation + 1
		}
		installed = State{
			Version:          StateVersion,
			GitHubToken:      githubToken,
			EnterpriseDomain: domain,
			CopilotToken:     tok.CopilotToken,
			CopilotExpiresAt: tok.ExpiresAt,
			APIBaseURL:       DeriveAPIBaseURL(tok.CopilotToken, domain),
			Generation:       generation,
		}
		return writeStateIn(b.StatePath, installed, !b.NoCreateDir)
	})
	return installed, err
}

// Logout removes credentials.json under refresh.lock. Missing state is already logged out.
func (b Broker) Logout() error {
	if b.StatePath == "" || b.LockPath == "" {
		return errors.New("copilot auth broker state and lock paths are required")
	}
	return b.withLock(func() error {
		if err := os.Remove(b.StatePath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("remove Copilot credential state: %w", err)
		}
		return nil
	})
}

// Token returns a fresh short-lived Copilot API token, using double-checked
// refresh under refresh.lock.
func (b Broker) Token(ctx context.Context, req TokenRequest) (TokenResult, error) {
	if b.StatePath == "" || b.LockPath == "" {
		return TokenResult{}, errors.New("copilot auth broker state and lock paths are required")
	}
	if b.Exchanger == nil {
		return TokenResult{}, errors.New("copilot auth broker exchanger is required")
	}

	// Fast path before acquiring the lock.
	if state, err := loadState(b.StatePath); err == nil && b.shouldReuseCached(state, req) {
		return TokenResult{
			CopilotToken: state.CopilotToken,
			ExpiresAt:    state.CopilotExpiresAt,
			APIBaseURL:   state.APIBaseURL,
			Generation:   state.Generation,
		}, nil
	}

	var result TokenResult
	err := b.withLock(func() error {
		state, err := loadState(b.StatePath)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return ErrLoginRequired
			}
			return fmt.Errorf("load Copilot credential state: %w", err)
		}
		// Double-check under lock: another process or goroutine may have
		// refreshed while we waited.
		if b.shouldReuseCached(state, req) {
			result = TokenResult{
				CopilotToken: state.CopilotToken,
				ExpiresAt:    state.CopilotExpiresAt,
				APIBaseURL:   state.APIBaseURL,
				Generation:   state.Generation,
			}
			return nil
		}

		// Once exchange starts, caller cancellation must not abort writing
		// the refreshed token.
		tok, err := b.Exchanger.Exchange(context.WithoutCancel(ctx), state.GitHubToken, state.EnterpriseDomain)
		if err != nil {
			if errors.Is(err, ErrLoginRequired) {
				// Clear cached copilot_token, but leave github_token intact.
				state.CopilotToken = ""
				state.CopilotExpiresAt = 0
				if writeErr := writeStateIn(b.StatePath, state, !b.NoCreateDir); writeErr != nil {
					return errors.Join(err, writeErr)
				}
			}
			return err
		}

		state.CopilotToken = tok.CopilotToken
		state.CopilotExpiresAt = tok.ExpiresAt
		state.APIBaseURL = DeriveAPIBaseURL(tok.CopilotToken, state.EnterpriseDomain)
		state.Generation++
		if err := writeStateIn(b.StatePath, state, !b.NoCreateDir); err != nil {
			return err
		}
		result = TokenResult{
			CopilotToken: state.CopilotToken,
			ExpiresAt:    state.CopilotExpiresAt,
			APIBaseURL:   state.APIBaseURL,
			Generation:   state.Generation,
		}
		return nil
	})
	return result, err
}

func (b Broker) withLock(fn func() error) error {
	if err := ensureStateDir(filepath.Dir(b.LockPath), !b.NoCreateDir); err != nil {
		return err
	}
	lock, err := os.OpenFile(b.LockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return fmt.Errorf("open Copilot auth lock: %w", err)
	}
	defer lock.Close()

	deadline := time.Now().Add(b.lockTimeout())
	for {
		err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			break
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EAGAIN) {
			return fmt.Errorf("lock Copilot credential state: %w", err)
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return ErrLockTimeout
		}
		wait := 10 * time.Millisecond
		if remaining < wait {
			wait = remaining
		}
		timer := time.NewTimer(wait)
		<-timer.C
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	return fn()
}
