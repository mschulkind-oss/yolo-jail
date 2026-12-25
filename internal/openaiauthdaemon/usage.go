package openaiauthdaemon

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/openaiauth"
)

var usageURL = "https://chatgpt.com/backend-api/wham/usage"

const (
	usageTTL        = 3 * time.Minute
	minUsageBackoff = 60 * time.Second
)

type usageCache struct {
	dir    string
	client *http.Client
	now    func() time.Time
	ttl    time.Duration
	state  usageState
}

type usageState struct {
	ObservedAt    time.Time `json:"observed_at,omitempty"`
	BackoffUntil  time.Time `json:"backoff_until,omitempty"`
	Body          []byte    `json:"body,omitempty"`
	RateLimitBody []byte    `json:"rate_limit_body,omitempty"`
}

func newUsageCache(dir string) *usageCache {
	return &usageCache{
		dir:    dir,
		client: &http.Client{Timeout: 30 * time.Second},
		now:    time.Now,
		ttl:    usageTTL,
	}
}

func (c *usageCache) get(ctx context.Context, broker openaiauth.Broker, caller string) map[string]any {
	if c.dir == "" {
		return usageLocalError(errors.New("usage cache directory is empty"))
	}
	if err := os.MkdirAll(c.dir, 0o700); err != nil {
		return usageLocalError(err)
	}
	lock, err := os.OpenFile(filepath.Join(c.dir, "usage.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return usageLocalError(err)
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return usageLocalError(err)
	}
	defer func() { _ = syscall.Flock(int(lock.Fd()), syscall.LOCK_UN) }()

	cachePath := filepath.Join(c.dir, "usage-cache.json")
	c.state = usageState{}
	if raw, err := os.ReadFile(cachePath); err == nil && len(raw) > 0 {
		_ = json.Unmarshal(raw, &c.state)
	}

	now := c.now()
	if now.Before(c.state.BackoffUntil) {
		return c.rateLimited(now)
	}
	if len(c.state.Body) > 0 && now.Before(c.state.ObservedAt.Add(c.ttl)) && usageWindowsValid(c.state.Body, now) {
		return usageResponse(http.StatusOK, c.state.Body, 0)
	}

	result, err := broker.Refresh(ctx, openaiauth.Request{Caller: caller})
	if err != nil {
		return usageBrokerError(err)
	}
	status, headers, body, err := c.fetchUsage(ctx, result.State.AccessToken, result.State.AccountID)
	if err != nil {
		return usageErrorResult("upstream_response", err.Error())
	}
	if status == http.StatusUnauthorized {
		retryRes, rErr := broker.Refresh(ctx, openaiauth.Request{
			Caller:           caller,
			CallerGeneration: result.State.Generation,
			Force:            true,
		})
		if rErr == nil && retryRes.State.AccessToken != "" && retryRes.State.AccessToken != result.State.AccessToken {
			status, headers, body, err = c.fetchUsage(ctx, retryRes.State.AccessToken, retryRes.State.AccountID)
			if err != nil {
				return usageErrorResult("upstream_response", err.Error())
			}
		}
	}
	if status == http.StatusTooManyRequests {
		delay := minUsageBackoff
		if retry := usageRetryAfter(headers.Get("Retry-After"), now); retry > delay {
			delay = retry
		}
		c.state.BackoffUntil = now.Add(delay)
		c.state.RateLimitBody = body
		if err := writeUsageStateAtomic(cachePath, c.state); err != nil {
			return usageLocalError(err)
		}
		return c.rateLimited(now)
	}
	if status != http.StatusOK {
		return usageResponse(status, body, 0)
	}
	trimmed := bytes.TrimSpace(body)
	if !json.Valid(trimmed) || !bytes.HasPrefix(trimmed, []byte("{")) {
		return usageErrorResult("upstream_response", "usage response is not a JSON object")
	}
	c.state.ObservedAt = now
	c.state.BackoffUntil = time.Time{}
	c.state.Body = body
	c.state.RateLimitBody = nil
	if err := writeUsageStateAtomic(cachePath, c.state); err != nil {
		return usageLocalError(err)
	}
	return usageResponse(http.StatusOK, body, 0)
}

func (c *usageCache) fetchUsage(ctx context.Context, accessToken, accountID string) (int, http.Header, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, usageURL, nil)
	if err != nil {
		return 0, nil, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Accept-Encoding", "identity")
	if accountID != "" {
		req.Header.Set("ChatGPT-Account-Id", accountID)
	}
	client := c.client
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return 0, nil, nil, fmt.Errorf("could not read usage response: %w", err)
	}
	return resp.StatusCode, resp.Header, body, nil
}

func writeUsageStateAtomic(path string, state usageState) error {
	raw, err := json.Marshal(state)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "usage-cache-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func (c *usageCache) rateLimited(now time.Time) map[string]any {
	if len(c.state.Body) > 0 && usageWindowsValid(c.state.Body, now) {
		return usageResponse(http.StatusOK, c.state.Body, 0)
	}
	return usageResponse(http.StatusTooManyRequests, c.state.RateLimitBody, c.state.BackoffUntil.Sub(now))
}

// usageWindowsValid checks Codex's primary_window and secondary_window reset_at timestamps.
// A missing or zero reset_at imposes no deadline; malformed JSON is not safe to serve.
func usageWindowsValid(body []byte, now time.Time) bool {
	var parsed struct {
		RateLimit struct {
			PrimaryWindow *struct {
				ResetAt int64 `json:"reset_at"`
			} `json:"primary_window"`
			SecondaryWindow *struct {
				ResetAt int64 `json:"reset_at"`
			} `json:"secondary_window"`
		} `json:"rate_limit"`
	}
	if json.Unmarshal(body, &parsed) != nil {
		return false
	}
	nowSec := now.Unix()
	for _, w := range []*struct {
		ResetAt int64 `json:"reset_at"`
	}{
		parsed.RateLimit.PrimaryWindow,
		parsed.RateLimit.SecondaryWindow,
	} {
		if w != nil && w.ResetAt > 0 && nowSec >= w.ResetAt {
			return false
		}
	}
	return true
}

func usageRetryAfter(value string, now time.Time) time.Duration {
	value = strings.TrimSpace(value)
	if seconds, err := strconv.ParseInt(value, 10, 32); err == nil && seconds >= 0 {
		return time.Duration(seconds) * time.Second
	}
	if deadline, err := http.ParseTime(value); err == nil && deadline.After(now) {
		return deadline.Sub(now)
	}
	return 0
}

func usageResponse(status int, body []byte, retry time.Duration) map[string]any {
	headers := map[string]any{
		"Content-Type": "application/json",
	}
	if retry > 0 {
		headers["Retry-After"] = strconv.FormatInt(int64((retry+time.Second-1)/time.Second), 10)
	}
	return map[string]any{
		"status":   status,
		"headers":  headers,
		"body_b64": base64.StdEncoding.EncodeToString(body),
	}
}

func usageErrorResult(code, message string) map[string]any {
	return map[string]any{
		"error":   code,
		"message": message,
	}
}

func usageLocalError(err error) map[string]any {
	return usageErrorResult("usage_cache_unavailable", fmt.Sprintf("cannot coordinate OpenAI usage: %v; run `yolo check` on the host, then retry", err))
}

func usageBrokerError(err error) map[string]any {
	code := "broker_error"
	if errors.Is(err, openaiauth.ErrLoginRequired) {
		code = "login_required"
	}
	var refreshErr *openaiauth.RefreshError
	if errors.As(err, &refreshErr) && refreshErr.Code != "" {
		code = refreshErr.Code
	}
	return usageErrorResult(code, err.Error())
}

const hostUsageHelp = `Usage: yolo openai-auth usage

Print OpenAI/Codex subscription usage JSON on the host through openai-auth-broker's
flock-serialized usage cache and 429 backoff (usage.lock + usage-cache.json).
Never prints access, refresh, or ID tokens.

Exit 0: raw Codex usage JSON on stdout (HTTP 200 or valid cached snapshot).
Exit 1: rate-limited (structured 429 cooldown JSON on stdout + hint on stderr)
        or unavailable/login needed (diagnostic on stderr).
Exit 2: invalid arguments or invoked inside a jail (use yolo internal codex-usage
        inside a jail).
`

// RunHostUsage implements `yolo openai-auth usage` on the host, delegating
// directly to the broker's shared flock-serialized usage cache.
func RunHostUsage(args []string, inJail bool, stdout, stderr io.Writer) int {
	return runHostUsageWithCache(args, inJail, nil, openaiauth.Broker{}, stdout, stderr)
}

func runHostUsageWithCache(args []string, inJail bool, cache *usageCache, broker openaiauth.Broker, stdout, stderr io.Writer) int {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprint(stdout, hostUsageHelp)
		return 0
	}
	if len(args) != 0 {
		fmt.Fprint(stderr, hostUsageHelp)
		return 2
	}
	if inJail {
		fmt.Fprintln(stderr, "yolo openai-auth usage: run it on the host. Inside a jail, run `yolo usage codex` (or `yolo internal codex-usage`) to query the host broker.")
		return 2
	}
	if cache == nil {
		statePath := defaultStatePath()
		dir := filepath.Dir(statePath)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			fmt.Fprintf(stderr, "yolo openai-auth usage: cannot prepare broker state dir: %v; run `yolo check` on the host, then retry.\n", err)
			return 1
		}
		cache = newUsageCache(dir)
		broker = openaiauth.Broker{
			StatePath: statePath,
			LockPath:  filepath.Join(dir, "refresh.lock"),
			Refresher: Upstream{TokenURL: DefaultTokenURL},
		}
	}
	response := cache.get(context.Background(), broker, "host-usage")
	wire, err := json.Marshal(response)
	if err != nil {
		fmt.Fprintln(stderr, "yolo openai-auth usage: could not encode broker response; run `yolo openai-auth status` on the host, then retry.")
		return 1
	}
	var envelope struct {
		Status  int               `json:"status"`
		Headers map[string]string `json:"headers"`
		Body    string            `json:"body_b64"`
		Error   string            `json:"error"`
		Message string            `json:"message"`
	}
	if json.Unmarshal(wire, &envelope) != nil {
		fmt.Fprintln(stderr, "yolo openai-auth usage: malformed broker response; run `yolo openai-auth status` on the host, then retry.")
		return 1
	}
	if envelope.Status == 0 {
		if envelope.Message != "" {
			fmt.Fprintf(stderr, "yolo openai-auth usage: %s\n", envelope.Message)
		} else {
			fmt.Fprintln(stderr, "yolo openai-auth usage: could not supply usage; run `yolo openai-auth status` on the host, restore sign-in if needed, then retry.")
		}
		return 1
	}
	if envelope.Status == http.StatusTooManyRequests {
		retrySecs, _ := strconv.ParseInt(strings.TrimSpace(envelope.Headers["Retry-After"]), 10, 64)
		now := cache.now().UTC()
		cooldown := struct {
			Error             string `json:"error"`
			Status            int    `json:"status"`
			RetryAfterSeconds int64  `json:"retry_after_seconds"`
			BackoffUntil      string `json:"backoff_until,omitempty"`
		}{
			Error:             "rate_limited",
			Status:            http.StatusTooManyRequests,
			RetryAfterSeconds: retrySecs,
		}
		if retrySecs > 0 {
			cooldown.BackoffUntil = now.Add(time.Duration(retrySecs) * time.Second).Format(time.RFC3339)
		}
		if raw, mErr := json.Marshal(cooldown); mErr == nil {
			_, _ = stdout.Write(append(raw, '\n'))
		}
		if retrySecs > 0 {
			fmt.Fprintf(stderr, "yolo openai-auth usage: upstream HTTP 429; retry after %d seconds.\n", retrySecs)
		} else {
			fmt.Fprintln(stderr, "yolo openai-auth usage: upstream HTTP 429; retry later.")
		}
		return 1
	}
	if envelope.Status != http.StatusOK {
		fmt.Fprintf(stderr, "yolo openai-auth usage: upstream HTTP %d; retry later or run `yolo openai-auth status` on the host.\n", envelope.Status)
		return 1
	}
	body, err := base64.StdEncoding.DecodeString(envelope.Body)
	if err != nil || !json.Valid(body) {
		fmt.Fprintln(stderr, "yolo openai-auth usage: broker returned malformed usage JSON; run `yolo check` on the host, then retry.")
		return 1
	}
	if _, err := stdout.Write(body); err != nil {
		return 1
	}
	return 0
}
