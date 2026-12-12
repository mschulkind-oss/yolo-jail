package approvalnotify

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

const (
	defaultTerminalNotifierBundleID = "fr.julienxx.oss.terminal-notifier"
	alertsHintLine                  = "Tip: set this app's notification style to Alerts in System Settings so requests stay on screen."
)

var (
	tnVersionPattern  = regexp.MustCompile(`(\d+)\.(\d+)(?:\.(\d+))?`)
	plistBundleIDExpr = regexp.MustCompile(`<key>CFBundleIdentifier</key>\s*<string>([^<]+)</string>`)
	safeBundleIDChars = regexp.MustCompile(`[^A-Za-z0-9._-]+`)
)

// DarwinDependencies names the effects at the macOS terminal-notifier boundary.
type DarwinDependencies struct {
	Bin       string
	BrokerDir string
	LookPath  func(string) (string, error)
	Decide    func(context.Context, string, []string) (int, string, error)
	Now       func() time.Time
	Timer     func(time.Duration) (<-chan time.Time, func())
}

// ParseTerminalNotifierVersion extracts the major version from `terminal-notifier -version` output.
func ParseTerminalNotifierVersion(output string) (int, bool) {
	m := tnVersionPattern.FindStringSubmatch(strings.TrimSpace(output))
	if len(m) < 2 {
		return 0, false
	}
	major, err := strconv.Atoi(m[1])
	if err != nil {
		return 0, false
	}
	return major, true
}

func resolveTerminalNotifier(ctx context.Context, lookPath func(string) (string, error)) (string, string, error) {
	if lookPath == nil {
		lookPath = exec.LookPath
	}
	binPath, err := lookPath("terminal-notifier")
	if err != nil || !filepath.IsAbs(binPath) {
		return "", "", errors.New("terminal-notifier >= 3.0 not found")
	}
	vctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(vctx, binPath, "-version")
	out := &boundedOutput{}
	cmd.Stdout = out
	cmd.Stderr = out
	if err := cmd.Run(); err != nil {
		return "", "", errors.New("terminal-notifier >= 3.0 not found")
	}
	major, ok := ParseTerminalNotifierVersion(string(out.data))
	if !ok || major < 3 {
		return "", "", errors.New("terminal-notifier >= 3.0 not found")
	}
	return binPath, resolveNotifierBundleID(binPath), nil
}

func resolveNotifierBundleID(binPath string) string {
	realPath, err := filepath.EvalSymlinks(binPath)
	if err != nil {
		realPath = binPath
	}
	if filepath.Base(filepath.Dir(realPath)) == "MacOS" && filepath.Base(filepath.Dir(filepath.Dir(realPath))) == "Contents" {
		plistPath := filepath.Join(filepath.Dir(filepath.Dir(realPath)), "Info.plist")
		if data, err := os.ReadFile(plistPath); err == nil {
			if m := plistBundleIDExpr.FindSubmatch(data); len(m) == 2 {
				if id := strings.TrimSpace(string(m[1])); id != "" {
					return id
				}
			}
		}
	}
	return defaultTerminalNotifierBundleID
}

func alertsHintMarkerPath(brokerDir, bundleID string) string {
	safe := safeBundleIDChars.ReplaceAllString(bundleID, "_")
	safe = strings.Trim(safe, "._-")
	if safe == "" {
		safe = "unknown"
	}
	return filepath.Join(brokerDir, "notifier-alerts-"+safe+".marker")
}

func darwinRequestBody(q *brokerstore.RequestView, showAlertsHint bool) string {
	desc := q.Description
	first, rest, found := strings.Cut(desc, "\n")
	if q.Headline != "" && first == q.Headline {
		desc = rest
		if !found {
			desc = ""
		}
	}
	ident := "Request " + q.ID + "\nexpires " + q.Expires.UTC().Format("15:04 UTC")
	if q.Workspace != "" {
		ident += " · workspace " + plain(q.Workspace)
	}
	body := ident
	if desc != "" {
		body += "\n" + plain(desc)
	}
	if showAlertsHint {
		body += "\n" + alertsHintLine
	}
	return body
}

func darwinElicitationBody(q *brokerstore.RequestView) string {
	return plain(strings.TrimSuffix(strings.ReplaceAll(elicitationBodyPlain(q), "\n\n", "\n"), "\n"))
}

// elicitationBodyPlain is elicitationBody without Pango escaping, for a notifier that takes text.
func elicitationBodyPlain(q *brokerstore.RequestView) string {
	ident := "Request " + q.ID + "\nexpires " + q.Expires.UTC().Format("15:04 UTC")
	if q.Workspace != "" {
		ident += " · workspace " + plain(q.Workspace)
	}
	ident += "\nNot a yolo permission: it grants nothing. Answer it with `yolo approve " + q.ID + "`."
	return ident + "\nTheir message: " + plain(q.ElicitMessage)
}

func requestActionLabels(q *brokerstore.RequestView) (once, timed, deny string) {
	timed = "Allow 15 min: whole set"
	if q.Set != "" {
		timed = "Allow 15 min: whole " + plain(q.Set) + " set"
	}
	return "Allow once: this request only", timed, "Deny"
}

func withdrawTerminalNotifier(notifierPath, group string) {
	c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(c, notifierPath, "-remove", group)
	_ = cmd.Run()
}

// RunDarwin posts and owns one request notification via terminal-notifier >= 3.0.
func RunDarwin(ctx context.Context, e brokerstore.EventView, d DarwinDependencies) error {
	now := time.Now
	if d.Now != nil {
		now = d.Now
	}
	if err := validate(e, now()); err != nil {
		return failure(err)
	}
	if !filepath.IsAbs(d.Bin) {
		return failure(errors.New("YOLO_BIN must name an absolute executable"))
	}
	notifierPath, bundleID, err := resolveTerminalNotifier(ctx, d.LookPath)
	if err != nil {
		return failure(err)
	}
	brokerDir := d.BrokerDir
	if brokerDir == "" {
		brokerDir = paths.BrokerDir()
	}
	markerPath := alertsHintMarkerPath(brokerDir, bundleID)
	_, markerErr := os.Stat(markerPath)
	showAlertsHint := markerErr != nil

	timer := d.Timer
	if timer == nil {
		timer = func(dur time.Duration) (<-chan time.Time, func()) {
			t := time.NewTimer(dur)
			return t.C, func() { t.Stop() }
		}
	}
	q := e.Request
	expiry, stop := timer(q.Expires.Sub(now()))
	defer stop()

	onceLabel, timedLabel, denyLabel := requestActionLabels(q)
	title := plain("yolo: " + q.Headline)
	elicit := isElicitation(q)
	openLabel, declineLabel := "Open in approval UI", "Decline"
	if elicit {
		title = elicitationSummary(q)
	}

	for attempt := 0; attempt < 2; attempt++ {
		if ctx.Err() != nil || !q.Expires.After(now()) {
			return nil
		}
		body := darwinRequestBody(q, showAlertsHint && attempt == 0)
		args := []string{
			"-title", title,
			"-message", body,
			"-group", q.ID,
			"-action", onceLabel,
			"-action", timedLabel,
			"-action", denyLabel,
		}
		if elicit {
			body = darwinElicitationBody(q)
			if showAlertsHint && attempt == 0 {
				body += "\n" + alertsHintLine
			}
			args = []string{"-title", title, "-message", body, "-group", q.ID, "-action", openLabel, "-action", declineLabel}
		}
		childCtx, cancelChild := context.WithCancel(ctx)
		cmd := exec.CommandContext(childCtx, notifierPath, args...)
		cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
		cmd.WaitDelay = 2 * time.Second
		out := &boundedOutput{}
		cmd.Stdout = out
		cmd.Stderr = &boundedOutput{}

		if err := cmd.Start(); err != nil {
			cancelChild()
			return failure(fmt.Errorf("start terminal-notifier: %w", err))
		}

		waitDone := make(chan error, 1)
		go func() {
			waitDone <- cmd.Wait()
		}()

		var waitErr error
		cancelled := false
		select {
		case waitErr = <-waitDone:
			cancelChild()
		case <-ctx.Done():
			cancelled = true
			cancelChild()
			<-waitDone
		case <-expiry:
			cancelled = true
			cancelChild()
			<-waitDone
		}

		if cancelled || ctx.Err() != nil || !q.Expires.After(now()) {
			withdrawTerminalNotifier(notifierPath, q.ID)
			return nil
		}

		if waitErr != nil {
			if exitErr, ok := waitErr.(*exec.ExitError); ok {
				code := exitErr.ExitCode()
				if code == 3 || code == 4 {
					return nil
				}
			}
		}

		if showAlertsHint {
			showAlertsHint = false
			if mkErr := os.MkdirAll(brokerDir, 0o700); mkErr == nil {
				_ = os.WriteFile(markerPath, []byte(bundleID+"\n"), 0o600)
			}
		}

		choice := strings.TrimSpace(string(out.data))
		var approveArgs []string
		if elicit {
			// Only Decline answers; Open points at the CLI, and closing the toast answers nothing.
			if choice == declineLabel {
				approveArgs = []string{"approve", q.ID, "--decline"}
			} else if choice == openLabel || choice == "@CLOSED" {
				return nil
			} else if attempt == 0 {
				continue
			} else {
				return nil
			}
		}
		switch {
		case approveArgs != nil: // a prompt's decline, chosen above
		case choice == onceLabel:
			approveArgs = []string{"approve", q.ID}
		case choice == timedLabel:
			approveArgs = []string{"approve", q.ID, "--for", "15m"}
		case choice == denyLabel || choice == "@CLOSED":
			approveArgs = []string{"approve", q.ID, "--deny"}
		default:
			// @TIMEOUT, unexpected output, or non-3/4 empty exit: never Allow; re-show once, then fallback.
			if attempt == 0 {
				continue
			}
			return nil
		}

		decide := d.Decide
		if decide == nil {
			decide = Decision
		}
		status, decOut, decErr := decide(ctx, d.Bin, approveArgs)
		if decErr != nil {
			return failure(fmt.Errorf("start approval CLI: %w", decErr))
		}
		if status == 0 {
			return nil
		}
		diagnostic := fmt.Errorf("yolo approve exited %d: %s", status, plain(decOut))
		if status == 3 || status == 5 || status == 6 {
			fbBody := plain(decOut) + "\nUse host `yolo approve` to inspect and answer pending requests."
			fbCtx, fbCancel := context.WithTimeout(ctx, 5*time.Second)
			fbCmd := exec.CommandContext(fbCtx, notifierPath,
				"-title", "yolo: approval not applied",
				"-message", fbBody,
				"-group", q.ID+"-feedback",
			)
			if fbErr := fbCmd.Run(); fbErr != nil {
				diagnostic = fmt.Errorf("%w; refusal feedback: %v", diagnostic, fbErr)
			}
			fbCancel()
		}
		return failure(diagnostic)
	}
	return nil
}
