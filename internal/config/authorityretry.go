package config

import (
	"errors"
	"io"
	"io/fs"
	"strings"
	"syscall"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerlock"
)

var authorityRetryDelays = []time.Duration{
	25 * time.Millisecond,
	75 * time.Millisecond,
	150 * time.Millisecond,
}

// authorityRetrySleep is the sleep seam for bounded transient authority read retries.
var authorityRetrySleep = time.Sleep

// isTransientAuthorityReadErr reports whether err is a transient filesystem, config parse,
// lockfile, or git-lock error worth retrying when !brokerlock.Held().
//
// Deterministic semantic/policy refusals (validateReadableTOML, missing includes, EACCES/EPERM,
// escaping symlinks, duplicate broker sources) are never retried.
func isTransientAuthorityReadErr(err error) bool {
	if err == nil {
		return false
	}
	// Never retry permission errors, even if wrapped in ErrUserConfigSyntax by handleParseFailure.
	if errors.Is(err, fs.ErrPermission) || errors.Is(err, syscall.EACCES) || errors.Is(err, syscall.EPERM) {
		return false
	}
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOENT) ||
		errors.Is(err, syscall.EAGAIN) || errors.Is(err, syscall.EWOULDBLOCK) ||
		errors.Is(err, syscall.ESTALE) ||
		errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	var syntaxErr *ErrUserConfigSyntax
	if errors.As(err, &syntaxErr) {
		return true
	}
	lower := strings.ToLower(err.Error())
	if strings.Contains(lower, ".git/index.lock") || strings.Contains(lower, "cannot lock ref") {
		return true
	}
	return false
}

func allTransientAuthorityReadErrs(errs []error) bool {
	if len(errs) == 0 {
		return false
	}
	for _, err := range errs {
		if !isTransientAuthorityReadErr(err) {
			return false
		}
	}
	return true
}

// retryAuthorityRead runs fn up to 1 + len(authorityRetryDelays) times while !brokerlock.Held()
// and fn returns true (indicating a transient error). When brokerlock.Held() is true, fn runs
// once with 0 retries.
func retryAuthorityRead(fn func() (retry bool)) {
	for attempt := 0; ; attempt++ {
		if !fn() {
			return
		}
		if brokerlock.Held() || attempt >= len(authorityRetryDelays) {
			return
		}
		authorityRetrySleep(authorityRetryDelays[attempt])
	}
}
