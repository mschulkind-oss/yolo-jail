// Package decider runs one "yolo approve" decision for the queue's POST /api/decision route
// (browser-trust-boundary.md §6, steps 5 and 6). It is the only code that runs yolo with an
// id, so it builds argv directly (never a shell), runs in the user's home (never a workspace),
// strips YOLO_REQUEST_ID from the child, bounds the run with a timeout that kills the whole
// process group, and never retries.
package decider

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// DefaultTimeout is the bound on one decision (§6 step 5).
const DefaultTimeout = 30 * time.Second

// maxMessage bounds the CLI's stderr kept for the page; it is never logged.
const maxMessage = 4096

// Outcome is what one run came to. Kind is "exit" (Exit holds the code), "timeout", "signal",
// or "start-failed". Message is the CLI's own words for the page; never a log line.
type Outcome struct {
	Kind    string
	Exit    int
	Message string
}

// Label is the exit as a log or response token: the code, or the kind.
func (o Outcome) Label() string {
	if o.Kind == "exit" {
		return strconv.Itoa(o.Exit)
	}
	return o.Kind
}

// Runner runs "yolo approve". Yolo is the executable; Home is the working directory; Timeout
// bounds one run (zero means DefaultTimeout).
type Runner struct {
	Yolo    string
	Home    string
	Timeout time.Duration
}

// Decide runs "yolo approve <id>" for allow-once, or "yolo approve <id> --deny [--note=<text>]"
// for deny, exactly once. The note travels as one "--note=" argument, so a note that begins
// with a dash stays a value. The caller has validated id and note.
func (r *Runner) Decide(ctx context.Context, id, action string, note *string) Outcome {
	args := []string{"approve", id}
	if action == "deny" {
		args = append(args, "--deny")
		if note != nil {
			args = append(args, "--note="+*note)
		}
	}
	timeout := r.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.Command(r.Yolo, args...)
	cmd.Dir = r.Home
	cmd.Env = childEnv(os.Environ())
	var stderr bytes.Buffer
	cmd.Stderr = &limitWriter{w: &stderr, n: maxMessage}
	cmd.Stdout = io.Discard
	setGroup(cmd)
	if err := cmd.Start(); err != nil {
		return Outcome{Kind: "start-failed", Exit: -1, Message: "yolo could not be started: " + err.Error()}
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		return classify(err, stderr.String())
	case <-cctx.Done():
		killGroup(cmd)
		<-done
		return Outcome{Kind: "timeout", Exit: -1, Message: "yolo did not answer within " + timeout.String() + "; the outcome is unknown"}
	}
}

// classify maps the child's wait result to an outcome.
func classify(err error, msg string) Outcome {
	msg = strings.TrimSpace(msg)
	if err == nil {
		return Outcome{Kind: "exit", Exit: 0, Message: msg}
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		if code := ee.ExitCode(); code >= 0 {
			return Outcome{Kind: "exit", Exit: code, Message: msg}
		}
		return Outcome{Kind: "signal", Exit: -1, Message: "yolo was stopped by a signal; the outcome is unknown"}
	}
	return Outcome{Kind: "start-failed", Exit: -1, Message: err.Error()}
}

// childEnv is the parent's environment without YOLO_REQUEST_ID: that variable names a request
// to yolo's on_request hook, so the host decision must never carry it (browser-trust-boundary.md §6.1).
func childEnv(env []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		if strings.HasPrefix(kv, "YOLO_REQUEST_ID=") || kv == "YOLO_REQUEST_ID" {
			continue
		}
		out = append(out, kv)
	}
	return out
}

// limitWriter keeps at most n bytes and discards the rest.
type limitWriter struct {
	w *bytes.Buffer
	n int
}

func (l *limitWriter) Write(p []byte) (int, error) {
	k := len(p)
	if room := l.n - l.w.Len(); room < k {
		if room <= 0 {
			return k, nil
		}
		p = p[:room]
	}
	l.w.Write(p)
	return k, nil
}
