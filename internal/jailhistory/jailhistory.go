// Package jailhistory implements the per-workspace event record (<workspace>/.yolo/events.jsonl)
// and launch-id formatting specified by docs/reference/jail-history.md (JH-D1..JH-D6, JH-D14, JH-D18).
//
// Every decider appends one JSONL event at the moment it decides, beside what it already prints
// or logs. Nothing in yolo reads this record to make a decision (JH-D2); it is read only to
// report (`yolo history`). Writes go through logcap.AppendBeneath beneath a confined root on
// <workspace>/.yolo so symlinks are never followed and concurrent host/jail writers interleave
// whole lines, never bytes (JH-D3).
package jailhistory

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/logcap"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

const (
	// EventsFileName is the active workspace event record under <workspace>/.yolo/ (JH-D18).
	EventsFileName = "events.jsonl"
	// EventsArchiveName is the one rotated archive generation beside EventsFileName.
	EventsArchiveName = EventsFileName + logcap.ArchiveSuffix

	// MaxLineBytes is the per-event line cap (8 KiB, JH-D3). A line exceeding it has its
	// string fields trimmed and Truncated set to true rather than being dropped.
	MaxLineBytes = 8 << 10

	// SideHost and SideJail identify which side of the boundary wrote an event.
	SideHost = "host"
	SideJail = "jail"

	// NoLaunchID is the launch field for an event not owned by a launch (e.g. a host-side
	// `yolo approve` or `yolo allow` run between launches).
	NoLaunchID = "-"

	// TimeFormat is RFC 3339 UTC with millisecond precision.
	TimeFormat = "2006-01-02T15:04:05.000Z"
)

// Closed event-kind catalogue (docs/reference/jail-history.md, Event catalogue; JH-D14).
const (
	// Launch lifecycle.
	KindLaunchStarted  = "launch.started"
	KindLaunchAttached = "launch.attached"
	KindLaunchRefused  = "launch.refused"
	KindLaunchDone     = "launch.done"
	KindJailEnded      = "jail.ended"

	// Boot lifecycle.
	KindBootStarted        = "boot.started"
	KindBootReady          = "boot.ready"
	KindBootRefused        = "boot.refused"
	KindServiceReady       = "service.ready"
	KindServiceUnreachable = "service.unreachable"

	// Config lifecycle.
	KindConfigGate           = "config.gate"
	KindConfigApplied        = "config.applied"
	KindConfigNothingToApply = "config.nothing-to-apply"
	// KindBrokerCleanupUnconfirmed: an apply could not prove that a broker it asked the jail's
	// background yolo process to stop is gone. Name is the broker, Key the request ID, and ID the
	// activation ID when one was seen.
	KindBrokerCleanupUnconfirmed = "config.cleanup_unconfirmed"
	KindConfigRequestSkipped     = "config.request-skipped"
	KindConfigRequested          = "config.requested"
	KindConfigAllowed            = "config.allowed"

	// Broker request lifecycle.
	KindRequestFiled    = "request.filed"
	KindRequestHook     = "request.hook"
	KindRequestAnswered = "request.answered"
	KindRequestSpent    = "request.spent"
	KindRequestLapsed   = "request.lapsed"
	KindRequestExpired  = "request.expired"
	KindRequestRefused  = "request.refused"

	// Broker call lifecycle (writes, refusals, and approvals only per JH-D19).
	KindCallRan     = "call.ran"
	KindCallRefused = "call.refused"
	KindCallCovered = "call.covered"

	// Host-run lifecycle.
	KindHostRunRequested = "hostrun.requested"
	KindHostRunStarted   = "hostrun.started"
	KindHostRunDone      = "hostrun.done"
	KindHostRunRefused   = "hostrun.refused"

	// Waiter lifecycle.
	KindWaitStarted = "wait.started"
	KindWaitWoke    = "wait.woke"
	KindWaitTimeout = "wait.timeout"

	// Daemon lifecycle.
	KindDaemonStarted = "daemon.started"
	KindDaemonReused  = "daemon.reused"
	KindDaemonStopped = "daemon.stopped"
	KindDaemonFailed  = "daemon.failed"

	// Auth lifecycle.
	KindAuthRefreshed     = "auth.refreshed"
	KindAuthRefreshFailed = "auth.refresh-failed"
)

var validKinds = map[string]bool{
	KindLaunchStarted:            true,
	KindLaunchAttached:           true,
	KindLaunchRefused:            true,
	KindLaunchDone:               true,
	KindJailEnded:                true,
	KindBootStarted:              true,
	KindBootReady:                true,
	KindBootRefused:              true,
	KindServiceReady:             true,
	KindServiceUnreachable:       true,
	KindConfigGate:               true,
	KindConfigApplied:            true,
	KindConfigNothingToApply:     true,
	KindBrokerCleanupUnconfirmed: true,
	KindConfigRequestSkipped:     true,
	KindConfigRequested:          true,
	KindConfigAllowed:            true,
	KindRequestFiled:             true,
	KindRequestHook:              true,
	KindRequestAnswered:          true,
	KindRequestSpent:             true,
	KindRequestLapsed:            true,
	KindRequestExpired:           true,
	KindRequestRefused:           true,
	KindCallRan:                  true,
	KindCallRefused:              true,
	KindCallCovered:              true,
	KindHostRunRequested:         true,
	KindHostRunStarted:           true,
	KindHostRunDone:              true,
	KindHostRunRefused:           true,
	KindWaitStarted:              true,
	KindWaitWoke:                 true,
	KindWaitTimeout:              true,
	KindDaemonStarted:            true,
	KindDaemonReused:             true,
	KindDaemonStopped:            true,
	KindDaemonFailed:             true,
	KindAuthRefreshed:            true,
	KindAuthRefreshFailed:        true,
}

// ValidKind reports whether kind is in the closed event catalogue (JH-D14).
func ValidKind(kind string) bool {
	return validKinds[kind]
}

// NewLaunchID formats a launch id: L-<UTC compact>-<jail short hash> (JH-D5).
func NewLaunchID(start time.Time, shortHash string) string {
	if start.IsZero() {
		start = time.Now()
	}
	if shortHash == "" {
		shortHash = "00000000"
	}
	return fmt.Sprintf("L-%s-%s", start.UTC().Format("20060102T150405Z"), shortHash)
}

// Event is one line of <workspace>/.yolo/events.jsonl.
type Event struct {
	T              string   `json:"t"`
	Launch         string   `json:"launch"`
	By             string   `json:"by"`
	Kind           string   `json:"kind"`
	ID             string   `json:"id,omitempty"`
	Source         string   `json:"source,omitempty"`
	Command        string   `json:"command,omitempty"`
	Answer         string   `json:"answer,omitempty"`
	Via            string   `json:"via,omitempty"`
	Authority      string   `json:"authority,omitempty"`
	RC             *int     `json:"rc,omitempty"`
	Exit           *int     `json:"exit,omitempty"`
	ElapsedMS      *int64   `json:"elapsed_ms,omitempty"`
	Reason         string   `json:"reason,omitempty"`
	Capability     string   `json:"capability,omitempty"`
	Values         []string `json:"values,omitempty"`
	Invocation     string   `json:"invocation,omitempty"`
	Version        string   `json:"version,omitempty"`
	Backend        string   `json:"backend,omitempty"`
	Joined         string   `json:"joined,omitempty"`
	EndedBy        string   `json:"ended_by,omitempty"`
	Service        string   `json:"service,omitempty"`
	Changes        []string `json:"changes,omitempty"`
	Live           []string `json:"live,omitempty"`
	PendingRestart []string `json:"pending_restart,omitempty"`
	Key            string   `json:"key,omitempty"`
	Label          string   `json:"label,omitempty"`
	Outcome        string   `json:"outcome,omitempty"`
	Name           string   `json:"name,omitempty"`
	PID            int      `json:"pid,omitempty"`
	Provider       string   `json:"provider,omitempty"`
	Next           string   `json:"next,omitempty"`
	Truncated      bool     `json:"truncated,omitempty"`
}

// IntPtr returns a pointer to v for optional integer fields (rc, exit).
func IntPtr(v int) *int { return &v }

// Int64Ptr returns a pointer to v for optional int64 fields (elapsed_ms).
func Int64Ptr(v int64) *int64 { return &v }

// Time parses the event's RFC 3339 timestamp, returning zero time on error.
func (e Event) Time() time.Time {
	if t, err := time.Parse(time.RFC3339Nano, e.T); err == nil {
		return t
	}
	if t, err := time.Parse(time.RFC3339, e.T); err == nil {
		return t
	}
	return time.Time{}
}

// Append writes one event to <workspace>/.yolo/events.jsonl through the confined
// trim-and-append lock (logcap.AppendBeneath). Unknown kinds are rejected (JH-D14).
func Append(workspace string, ev Event) error {
	if workspace == "" {
		return errors.New("jailhistory: empty workspace")
	}
	if !ValidKind(ev.Kind) {
		return fmt.Errorf("jailhistory: unknown event kind %q", ev.Kind)
	}
	if ev.T == "" {
		ev.T = time.Now().UTC().Format(TimeFormat)
	}
	if ev.Launch == "" {
		ev.Launch = NoLaunchID
	}
	if ev.By == "" {
		ev.By = SideHost
	}
	line, err := marshalBounded(ev)
	if err != nil {
		return err
	}
	if _, err := paths.EnsureWorkspaceStateDir(workspace); err != nil {
		return err
	}
	open := func(name string, flag int, perm fs.FileMode) (*os.File, error) {
		return paths.OpenExistingWorkspaceStateFile(workspace, name, flag, perm)
	}
	return logcap.AppendBeneath(open, EventsFileName, append(line, '\n'))
}

// AppendBestEffort appends ev and ignores any error (JH-D3: never fatal, never waited on).
func AppendBestEffort(workspace string, ev Event) {
	if workspace == "" {
		return
	}
	_ = Append(workspace, ev)
}

func marshalBounded(ev Event) ([]byte, error) {
	b, err := json.Marshal(ev)
	if err != nil {
		return nil, err
	}
	if len(b) <= MaxLineBytes {
		return b, nil
	}
	ev.Truncated = true
	// Progressively trim string and slice fields until within MaxLineBytes.
	for _, limit := range []int{1024, 256, 64, 16} {
		ev.Command = cutString(ev.Command, limit)
		ev.Next = cutString(ev.Next, limit)
		ev.Reason = cutString(ev.Reason, limit)
		ev.Invocation = cutString(ev.Invocation, limit)
		ev.Values = cutSlice(ev.Values, limit)
		ev.Changes = cutSlice(ev.Changes, limit)
		ev.Live = cutSlice(ev.Live, limit)
		ev.PendingRestart = cutSlice(ev.PendingRestart, limit)
		b, err = json.Marshal(ev)
		if err != nil {
			return nil, err
		}
		if len(b) <= MaxLineBytes {
			return b, nil
		}
	}
	// Last resort: keep only the core identity fields with truncated=true.
	ev = Event{
		T:         ev.T,
		Launch:    ev.Launch,
		By:        ev.By,
		Kind:      ev.Kind,
		ID:        cutString(ev.ID, 64),
		Source:    cutString(ev.Source, 32),
		Truncated: true,
	}
	return json.Marshal(ev)
}

func cutString(s string, max int) string {
	if len(s) <= max {
		return s
	}
	if max <= 3 {
		return s[:max]
	}
	return s[:max-3] + "..."
}

func cutSlice(in []string, maxItem int) []string {
	if len(in) == 0 {
		return nil
	}
	maxLen := 8
	if maxItem <= 64 {
		maxLen = 4
	}
	if maxItem <= 16 {
		maxLen = 2
	}
	n := len(in)
	if n > maxLen {
		n = maxLen
	}
	out := make([]string, n)
	for i := 0; i < n; i++ {
		out[i] = cutString(in[i], maxItem)
	}
	return out
}

// ReadResult holds the events read from a workspace's event record.
type ReadResult struct {
	Events     []Event
	Unreadable int
	Exists     bool
}

// Read loads events from <workspace>/.yolo/events.jsonl.1 (if present) and
// <workspace>/.yolo/events.jsonl (if present), sorted stably by timestamp then file order.
// Missing files return Exists=false and no error. Unreadable lines are skipped and counted.
func Read(workspace string) (ReadResult, error) {
	var res ReadResult
	type indexed struct {
		ev  Event
		t   time.Time
		seq int
	}
	var all []indexed
	seq := 0
	for _, name := range []string{EventsArchiveName, EventsFileName} {
		f, err := paths.OpenWorkspaceStateFile(workspace, name, os.O_RDONLY, 0)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return res, err
		}
		res.Exists = true
		sc := bufio.NewScanner(f)
		// Allow lines slightly over MaxLineBytes in case an external writer wrote a longer one.
		sc.Buffer(make([]byte, 0, 16<<10), 1<<20)
		for sc.Scan() {
			raw := bytes.TrimSpace(sc.Bytes())
			if len(raw) == 0 {
				continue
			}
			var ev Event
			if err := json.Unmarshal(raw, &ev); err != nil || ev.Kind == "" || ev.T == "" {
				res.Unreadable++
				continue
			}
			all = append(all, indexed{ev: ev, t: ev.Time(), seq: seq})
			seq++
		}
		_ = f.Close()
	}
	sort.SliceStable(all, func(i, j int) bool {
		ti, tj := all[i].t, all[j].t
		if !ti.Equal(tj) {
			return ti.Before(tj)
		}
		return all[i].seq < all[j].seq
	})
	res.Events = make([]Event, len(all))
	for i, item := range all {
		res.Events[i] = item.ev
	}
	return res, nil
}

// CurrentLaunchWindow returns the newest launch.started id and the slice of events from that
// launch.started onward (plus any immediately preceding launch's context is left to callers;
// this returns the exact default window per JH-D8). If no launch.started exists, launchID is ""
// and all events are returned.
func CurrentLaunchWindow(events []Event) (launchID string, window []Event) {
	idx := -1
	for i := len(events) - 1; i >= 0; i-- {
		if events[i].Kind == KindLaunchStarted && events[i].Launch != "" && events[i].Launch != NoLaunchID {
			idx = i
			launchID = events[i].Launch
			break
		}
	}
	if idx < 0 {
		return "", events
	}
	return launchID, events[idx:]
}

// LaunchIDFromEnv returns the current process's launch id from YOLO_LAUNCH_ID, or NoLaunchID.
func LaunchIDFromEnv() string {
	if v := strings.TrimSpace(os.Getenv(paths.LaunchIDEnv)); v != "" {
		return v
	}
	return NoLaunchID
}
