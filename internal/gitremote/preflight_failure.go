package gitremote

import (
	"fmt"
	"strings"
)

// Causes a trial push can fail for besides policy.
const (
	CauseHookFailed        = "hook_failed"
	CauseBrokerDenied      = "broker_denied"
	CauseRemoteUnreachable = "remote_unreachable"
	CauseUnknown           = "unknown"
)

// DryRunFailure is a trial push that Git ran and rejected. It carries Git's own
// captured output so the agent sees the real cause, not a generic helper failure.
type DryRunFailure struct {
	Cause  string
	Stderr string
}

func (e *DryRunFailure) Error() string {
	msg := fmt.Sprintf("yolo could not predict this push: git's trial push failed (%s)", e.Cause)
	if e.Stderr != "" {
		msg += ": " + e.Stderr
	}
	return msg
}

// classifyDryRunFailure names the likeliest cause from Git's captured output.
func classifyDryRunFailure(output []byte) string {
	text := strings.ToLower(string(output))
	has := func(words ...string) bool {
		for _, w := range words {
			if strings.Contains(text, w) {
				return true
			}
		}
		return false
	}
	switch {
	case has("hook declined", "pre-push hook", "hook failed", "hooks/pre-push"):
		return CauseHookFailed
	case has("denied", "refused", "not covered", "not granted", "forbidden", "git-broker"):
		return CauseBrokerDenied
	case has("could not resolve", "unable to access", "connection", "unreachable", "timed out", "could not read from remote", "no route"):
		return CauseRemoteUnreachable
	}
	return CauseUnknown
}
