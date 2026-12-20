package config

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strings"
	"sync"
	"syscall"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/termsafe"
)

type liveUserConfigSnapshot struct {
	userPath  string
	userLayer string
	user      *jsonx.OrderedMap
	sources   *Sources
}

var (
	liveUserFallbackMu       sync.RWMutex
	liveUserFallbackLogMu    sync.Mutex
	liveUserFallbackLog      io.Writer
	liveUserFallbackSnapshot *liveUserConfigSnapshot
)

// EnableLiveUserConfigFallback opts this long-lived host broker daemon into keeping an
// in-memory last known-good pre-edit user config snapshot and falling back to it when a
// hot-reload user-config read still fails with ErrUserConfigSyntax after BSR-D1 retries.
//
// Only long-lived host broker daemons (brokercore.Daemon.Main and callbroker.Main) call
// this; short-lived commands (yolo approve, cold launches, yolo check, yolo config check)
// must never opt in. Passing nil disables fallback and clears any cached snapshot.
func EnableLiveUserConfigFallback(log io.Writer) {
	liveUserFallbackMu.Lock()
	defer liveUserFallbackMu.Unlock()
	liveUserFallbackLog = log
	if log == nil {
		liveUserFallbackSnapshot = nil
	}
}

// LiveUserConfigFallbackEnabled reports whether EnableLiveUserConfigFallback is active in
// this process.
func LiveUserConfigFallbackEnabled() bool {
	return liveUserConfigFallbackEnabled()
}

func liveUserConfigFallbackEnabled() bool {
	liveUserFallbackMu.RLock()
	defer liveUserFallbackMu.RUnlock()
	return liveUserFallbackLog != nil
}

func recordLiveUserConfigSnapshot(userPath string, user *jsonx.OrderedMap, sources *Sources) {
	if user == nil || !liveUserConfigFallbackEnabled() {
		return
	}
	cloned := jsonx.DeepCopyMap(user)
	layer := UserLayerPath()

	liveUserFallbackMu.Lock()
	defer liveUserFallbackMu.Unlock()
	if liveUserFallbackLog == nil {
		return
	}
	liveUserFallbackSnapshot = &liveUserConfigSnapshot{
		userPath:  userPath,
		userLayer: layer,
		user:      cloned,
		sources:   sources,
	}
}

// isFallbackEligibleUserConfigSyntaxErr reports whether err is an ErrUserConfigSyntax
// eligible for live-broker pre-edit fallback. Permission errors (EACCES/EPERM) and
// deterministic semantic/policy refusals are never eligible.
func isFallbackEligibleUserConfigSyntaxErr(err error) (*ErrUserConfigSyntax, bool) {
	if err == nil {
		return nil, false
	}
	if errors.Is(err, fs.ErrPermission) || errors.Is(err, syscall.EACCES) || errors.Is(err, syscall.EPERM) {
		return nil, false
	}
	var syntaxErr *ErrUserConfigSyntax
	if !errors.As(err, &syntaxErr) {
		return nil, false
	}
	return syntaxErr, true
}

func allFallbackEligibleUserConfigSyntaxErrs(errs []error) (*ErrUserConfigSyntax, bool) {
	if len(errs) == 0 {
		return nil, false
	}
	var first *ErrUserConfigSyntax
	for _, err := range errs {
		syn, ok := isFallbackEligibleUserConfigSyntaxErr(err)
		if !ok {
			return nil, false
		}
		if first == nil {
			first = syn
		}
	}
	return first, first != nil
}

func liveUserConfigFallbackNote(syntaxErr *ErrUserConfigSyntax) string {
	if syntaxErr == nil {
		return "user config has a syntax error; the running broker is holding its pre-edit user config until you fix the syntax error"
	}
	parseMsg := ""
	if inner := syntaxErr.Unwrap(); inner != nil {
		parseMsg = inner.Error()
	} else {
		parseMsg = syntaxErr.Error()
	}
	return fmt.Sprintf("user config %s has a syntax error (%s); the running broker is holding its pre-edit user config until you fix the syntax error",
		termsafe.Visible(syntaxErr.Label), parseMsg)
}

func fallbackLiveUserConfigSnapshot(userPath string, err error) (user *jsonx.OrderedMap, sources *Sources, note string, ok bool) {
	syntaxErr, eligible := isFallbackEligibleUserConfigSyntaxErr(err)
	if !eligible {
		return nil, nil, "", false
	}
	layer := UserLayerPath()

	liveUserFallbackMu.RLock()
	log := liveUserFallbackLog
	snap := liveUserFallbackSnapshot
	if log == nil || snap == nil || snap.user == nil || snap.userPath != userPath || snap.userLayer != layer {
		liveUserFallbackMu.RUnlock()
		return nil, nil, "", false
	}
	snapUser := snap.user
	snapSources := snap.sources
	liveUserFallbackMu.RUnlock()

	cloned := jsonx.DeepCopyMap(snapUser)
	note = liveUserConfigFallbackNote(syntaxErr)

	liveUserFallbackLogMu.Lock()
	_, _ = fmt.Fprintf(log, "user-config-fallback: %s\n", note)
	liveUserFallbackLogMu.Unlock()

	return cloned, snapSources, note, true
}

func logLiveUserConfigForwardCompat(label string, path []string, warn Warn) {
	msg := fmt.Sprintf("%s: ignoring unrecognized TOML config key %q in live broker reload (likely added by a newer yolo version)",
		termsafe.Visible(label), strings.Join(path, "."))
	if warn != nil {
		warn(msg)
	}
	liveUserFallbackMu.RLock()
	log := liveUserFallbackLog
	liveUserFallbackMu.RUnlock()
	if log == nil {
		return
	}
	liveUserFallbackLogMu.Lock()
	_, _ = fmt.Fprintf(log, "user-config-forward-compat: %s\n", msg)
	liveUserFallbackLogMu.Unlock()
}

func logLiveUserConfigForwardCompatPack(label, name string) {
	msg := fmt.Sprintf("%s: ignoring unrecognized shipped pack %q in live broker reload (likely added by a newer yolo version)",
		termsafe.Visible(label), termsafe.Visible(name))
	liveUserFallbackMu.RLock()
	log := liveUserFallbackLog
	liveUserFallbackMu.RUnlock()
	if log == nil {
		return
	}
	liveUserFallbackLogMu.Lock()
	_, _ = fmt.Fprintf(log, "user-config-forward-compat: %s\n", msg)
	liveUserFallbackLogMu.Unlock()
}
