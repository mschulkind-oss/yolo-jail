package cli

import (
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// THE PROCESS-TREE START TOKEN (OQ-HF1 Option B, host-floor-update-cadence.md): a top-level host
// start mints a token naming itself — "<pid>:<start-unix-nanos>" — and hands it to its child in the
// child's environment. A launch whose environment carries a token whose minting process is still
// alive with the same start time is nested inside that host start, so it checks nothing. Every other
// case fails open to a start: a missing, malformed, dead, or reused-PID token. The token lives only
// in the child environment slice; this process never sets it with os.Setenv, so repeated in-process
// host starts (the CLI tests) each remain a fresh start.

// hostProcStart is the start time of the live process pid, from the platform reader
// (hoststarttoken_linux.go, hoststarttoken_darwin.go, hoststarttoken_other.go). false when the
// process does not exist or the reader cannot tell.
func hostProcStart(pid int) (time.Time, bool) {
	if pid <= 0 {
		return time.Time{}, false
	}
	return platformProcStart(pid)
}

// hostStartTokenFormat is the token that names pid as started at start.
func hostStartTokenFormat(pid int, start time.Time) string {
	return strconv.Itoa(pid) + ":" + strconv.FormatInt(start.UnixNano(), 10)
}

// parseHostStartToken reads a token back into its pid and start time. ok is false for anything
// malformed, which the caller treats as no token.
func parseHostStartToken(tok string) (pid int, start time.Time, ok bool) {
	pidText, nanosText, found := strings.Cut(tok, ":")
	if !found {
		return 0, time.Time{}, false
	}
	pid, err := strconv.Atoi(pidText)
	if err != nil || pid <= 0 {
		return 0, time.Time{}, false
	}
	nanos, err := strconv.ParseInt(nanosText, 10, 64)
	if err != nil || nanos <= 0 {
		return 0, time.Time{}, false
	}
	return pid, time.Unix(0, nanos), true
}

// hostStartTokenLive reports whether tok names a process that is still alive with the same start
// time it had when it minted the token. A dead process and a reused PID (a different start time) are
// both not live.
func hostStartTokenLive(tok string) bool {
	pid, start, ok := parseHostStartToken(tok)
	if !ok {
		return false
	}
	now, alive := hostProcStart(pid)
	return alive && now.UnixNano() == start.UnixNano()
}

// hostStartTokenInherited is the start token environ carries, the last one set, or "".
func hostStartTokenInherited(environ []string) string {
	tok := ""
	for _, kv := range environ {
		if v, ok := strings.CutPrefix(kv, paths.HostStartTokenEnv+"="); ok {
			tok = v
		}
	}
	return tok
}

// hostStartToken is the token a host start hands its child, and whether this start is nested in a
// live host start. A live inherited token is forwarded unchanged and nested is true. Otherwise a
// token is minted for this process (os.Getpid()), or "" when its start time cannot be read, which
// the child fails open on.
func hostStartToken(environ []string) (token string, nested bool) {
	if inherited := hostStartTokenInherited(environ); hostStartTokenLive(inherited) {
		return inherited, true
	}
	pid := os.Getpid()
	start, ok := hostProcStart(pid)
	if !ok {
		return "", false
	}
	return hostStartTokenFormat(pid, start), false
}

// withHostStartToken is environ with every start-token entry replaced by token, in a new slice.
// A token of "" leaves environ as it is.
func withHostStartToken(environ []string, token string) []string {
	if token == "" {
		return environ
	}
	out := make([]string, 0, len(environ)+1)
	for _, kv := range environ {
		if !strings.HasPrefix(kv, paths.HostStartTokenEnv+"=") {
			out = append(out, kv)
		}
	}
	return append(out, paths.HostStartTokenEnv+"="+token)
}
