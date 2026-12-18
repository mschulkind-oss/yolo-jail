package oauthbroker

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
)

// usageURL is deliberately independent of the intercepted host: usage is an
// explicit broker operation, never a reason to intercept api.anthropic.com.
var usageURL = "https://api.anthropic.com/api/oauth/usage"

const usageTTL = 3 * time.Minute

// usageCache is per handler in memory, with a shared host-only snapshot and flock
// because HD-R1 gives each jail its own broker process. The flock spans the HTTP
// request, so different jails cannot spend independent upstream polls.
type usageCache struct {
	mu     sync.Mutex
	dir    string
	now    func() time.Time
	ttl    time.Duration
	jitter func(time.Duration) time.Duration
	state  usageState
}

type usageState struct {
	TokenHash       string    `json:"token_hash"`
	Body            []byte    `json:"body,omitempty"`
	ObservedAt      time.Time `json:"observed_at"`
	BackoffUntil    time.Time `json:"backoff_until"`
	Consecutive429s int       `json:"consecutive_429s"`
	RateLimitBody   []byte    `json:"rate_limit_body,omitempty"`
}

func newUsageCache(dir string) *usageCache {
	return &usageCache{dir: dir, now: time.Now, ttl: usageTTL,
		jitter: func(d time.Duration) time.Duration { return time.Duration(rand.Int64N(int64(d/10) + 1)) }}
}

// get authenticates through the broker's renewable store even on cache hits. No
// access or refresh token is included in the response or persisted usage snapshot.
func (c *usageCache) get(credsPath string) *jsonx.OrderedMap {
	c.mu.Lock()
	defer c.mu.Unlock()
	lock, err := os.OpenFile(filepath.Join(c.dir, "usage.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return usageLocalError(err)
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return usageLocalError(err)
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	tokenView := DoAccessToken(credsPath)
	token, ok := stringField(tokenView, "access_token")
	if !ok || token == "" {
		return tokenView
	}
	sum := sha256.Sum256([]byte(token))
	hash := hex.EncodeToString(sum[:])
	path := filepath.Join(c.dir, "usage-cache.json")
	blob, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return usageLocalError(err)
	}
	c.state = usageState{}
	if len(blob) != 0 {
		if err := json.Unmarshal(blob, &c.state); err != nil {
			return usageLocalError(err)
		}
	}
	if c.state.TokenHash != hash {
		// Rotation/sign-in invalidates usage, but must not bypass a machine-wide 429.
		c.state.TokenHash, c.state.Body, c.state.ObservedAt = hash, nil, time.Time{}
	}
	now := c.now()
	if now.Before(c.state.BackoffUntil) {
		return c.rateLimited(now)
	}
	if len(c.state.Body) != 0 && now.Before(c.state.ObservedAt.Add(c.ttl)) && usageWindowsValid(c.state.Body, now) {
		return usageResponse(http.StatusOK, c.state.Body, 0)
	}
	req, err := http.NewRequest(http.MethodGet, usageURL, nil)
	if err != nil {
		return errResult("error", "upstream_unreachable", "message", err.Error())
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("anthropic-beta", OAuthBetaHeader)
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept-Encoding", "identity")
	req.Header.Set("Accept", "application/json")
	resp, err := httpClient.Do(req)
	if err != nil {
		return errResult("error", "upstream_unreachable", "message", err.Error())
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, (1<<20)+1))
	if err != nil || len(body) > 1<<20 {
		return errResult("error", "upstream_response", "message", "could not read usage response")
	}
	now = c.now()
	switch resp.StatusCode {
	case http.StatusOK:
		var object map[string]json.RawMessage
		if json.Unmarshal(body, &object) != nil || object == nil {
			return errResult("error", "upstream_response", "message", "usage response is not a JSON object")
		}
		c.state.Body, c.state.ObservedAt = body, now
		c.state.BackoffUntil, c.state.Consecutive429s, c.state.RateLimitBody = time.Time{}, 0, nil
	case http.StatusTooManyRequests:
		c.state.Consecutive429s++
		delay := time.Minute
		for i := 1; i < c.state.Consecutive429s && delay < 15*time.Minute; i++ {
			delay *= 2
		}
		if delay > 15*time.Minute {
			delay = 15 * time.Minute
		}
		delay += c.jitter(delay)
		if delay > 15*time.Minute {
			delay = 15 * time.Minute
		}
		if retry := usageRetryAfter(resp.Header.Get("Retry-After"), now); retry > delay {
			delay = retry
		}
		c.state.BackoffUntil = now.Add(delay)
		c.state.RateLimitBody = body
	default:
		return usageResponse(resp.StatusCode, body, 0)
	}
	blob, err = json.Marshal(c.state)
	if err != nil {
		return usageLocalError(err)
	}
	if err := writeFileAtomic(path, blob, 0o600); err != nil {
		return usageLocalError(err)
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		return c.rateLimited(now)
	}
	return usageResponse(http.StatusOK, body, 0)
}

func usageLocalError(err error) *jsonx.OrderedMap {
	return errResult("error", "usage_cache_unavailable", "message", fmt.Sprintf("cannot coordinate Claude usage: %v; run `yolo check` on the host, then retry", err))
}

func (c *usageCache) rateLimited(now time.Time) *jsonx.OrderedMap {
	if len(c.state.Body) != 0 && usageWindowsValid(c.state.Body, now) {
		return usageResponse(http.StatusOK, c.state.Body, 0)
	}
	return usageResponse(http.StatusTooManyRequests, c.state.RateLimitBody, c.state.BackoffUntil.Sub(now))
}

// usageWindowsValid checks every returned window, including new vendor window
// names. Null resets impose no deadline; malformed resets are not safe to serve.
func usageWindowsValid(body []byte, now time.Time) bool {
	var windows map[string]json.RawMessage
	if json.Unmarshal(body, &windows) != nil {
		return false
	}
	for _, raw := range windows {
		var window map[string]json.RawMessage
		if json.Unmarshal(raw, &window) != nil {
			continue
		}
		reset, ok := window["resets_at"]
		if !ok || string(reset) == "null" {
			continue
		}
		var value string
		if json.Unmarshal(reset, &value) != nil {
			return false
		}
		deadline, err := time.Parse(time.RFC3339Nano, value)
		if err != nil || !now.Before(deadline) {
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

// usageResponse uses the existing proxy wire envelope; the CLI unwraps body_b64
// byte-for-byte. Retry-After is the remaining shared cooldown, rounded up.
func usageResponse(status int, body []byte, retry time.Duration) *jsonx.OrderedMap {
	headers := jsonx.NewOrderedMap()
	headers.Set("Content-Type", "application/json")
	if retry > 0 {
		headers.Set("Retry-After", strconv.FormatInt(int64((retry+time.Second-1)/time.Second), 10))
	}
	return errResult("status", jsonx.IntValue(int64(status)), "headers", headers, "body_b64", base64.StdEncoding.EncodeToString(body))
}
