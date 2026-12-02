package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/termsafe"
)

const herdrUsage = `Usage: yolo herdr <on-request|check> [flags]

Host-only herdr integration for approval alerts and pane markers
(docs/design/herdr-approvals.md).

Subcommands:
  on-request    Approval hook notifier for user config on_request. Raises one herdr
                notification, marks matching jail panes with a TTL-bounded token and
                state label, waits for SIGINT, and clears or updates the marker.
                Never reads stdin, so a chained fallback still receives the request JSON.
                Exits 3 when herdr cannot accept the alert (missing, no server, no
                attached client, delivery disabled, or rate-limited twice).
  check         Verify herdr on PATH, server reachability, host herdr config lines
                ($yolo_req sidebar row and prefix+a popup), and terminal notification
                detection. Never edits herdr's config.
                  --ring   Raise one test alert ("yolo: test alert, no request pending")

  --help, -h    Show this help.

Examples:
  yolo herdr check --ring
  # In ~/.config/yolo-jail/config.toml:
  # on_request = 'yolo herdr on-request || exec yolo internal approval-notify'`

const (
	herdrExitUsage   = 2
	herdrExitNoAlert = 3

	herdrApprovalSource = "yolo-approvals"
	herdrJailSource     = "yolo-jail"

	herdrCallTimeout    = 2 * time.Second
	herdrCleanupBudget  = 1500 * time.Millisecond
	herdrRateLimitWait  = 1100 * time.Millisecond
	herdrMinTTL         = 1000 * time.Millisecond
	herdrMaxTTL         = 24 * time.Hour
	herdrTestAlertTitle = "yolo: test alert, no request pending"
	herdrTestAlertBody  = "run: yolo approve"
)

// herdrPaneInfo is the subset of `herdr pane list` / `herdr pane get` JSON this integration reads.
type herdrPaneInfo struct {
	ID     string            `json:"id"`
	Tokens map[string]string `json:"tokens"`
}

// herdrNotifyResp is the JSON stdout of `herdr notification show`.
type herdrNotifyResp struct {
	Shown  bool   `json:"shown"`
	Reason string `json:"reason"`
}

// herdrDeps bundles the host side-effects of `yolo herdr` so tests can drive every branch
// deterministically with a stand-in herdr or injected clock/sleep/store without sleeps or a real
// herdr server.
type herdrDeps struct {
	inJail   bool
	getenv   func(string) string
	lookPath func(string) (string, error)
	runCmd   func(ctx context.Context, name string, args ...string) (stdout, stderr []byte, err error)
	pending  func(jailID string) ([]brokerstore.RequestView, error)
	now      func() time.Time
	wait     func(ctx context.Context, d time.Duration) error
	readFile func(string) ([]byte, error)
}

func defaultHerdrDeps() herdrDeps {
	return herdrDeps{
		inJail:   config.InJail(),
		getenv:   os.Getenv,
		lookPath: exec.LookPath,
		runCmd:   runHerdrExec,
		pending:  pendingRequestsForJail,
		now:      time.Now,
		wait:     waitWithContext,
		readFile: os.ReadFile,
	}
}

func runHerdrExec(ctx context.Context, name string, args ...string) ([]byte, []byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	err := cmd.Run()
	return outBuf.Bytes(), errBuf.Bytes(), err
}

func waitWithContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func pendingRequestsForJail(jailID string) ([]brokerstore.RequestView, error) {
	stores, diagnostics, err := approvalStores()
	if err != nil {
		return nil, err
	}
	snaps := make([]brokerstore.Snapshot, len(stores))
	for i, s := range stores {
		snap, err := s.Snapshot()
		if err != nil {
			return nil, err
		}
		snaps[i] = snap
	}
	state := mergedStateWithEnded(stores, snaps, diagnostics, false)
	var out []brokerstore.RequestView
	for _, r := range state.Requests {
		if r.State != "pending" {
			continue
		}
		if jailID != "" && r.Jail != jailID {
			continue
		}
		out = append(out, r)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].Filed.Equal(out[j].Filed) {
			return out[i].Filed.Before(out[j].Filed)
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

func runHerdr(args []string) int {
	if answerHelp("herdr", args, os.Stdout) {
		return 0
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return herdrMain(ctx, args[1:], defaultHerdrDeps(), os.Stdout, os.Stderr)
}

func herdrMain(ctx context.Context, args []string, deps herdrDeps, out, errs io.Writer) int {
	if deps.inJail {
		fmt.Fprintln(errs, "yolo herdr is host-only: herdr runs on the host and its socket is never mounted into a jail. Run `yolo herdr` in a terminal on the host.")
		return herdrExitUsage
	}
	if len(args) == 0 {
		fmt.Fprintln(errs, "yolo herdr: choose a subcommand: on-request or check. Run `yolo herdr --help` for usage.")
		return herdrExitUsage
	}
	switch args[0] {
	case "on-request":
		return herdrOnRequest(ctx, args[1:], deps, errs)
	case "check":
		return herdrCheck(ctx, args[1:], deps, out, errs)
	default:
		fmt.Fprintf(errs, "yolo herdr: unknown subcommand %q; expected on-request or check. Run `yolo herdr --help` for usage.\n", termsafe.Visible(args[0]))
		return herdrExitUsage
	}
}

func herdrSocketHint(getenv func(string) string) string {
	if p := strings.TrimSpace(getenv("HERDR_SOCKET_PATH")); p != "" {
		return termsafe.Visible(p)
	}
	if s := strings.TrimSpace(getenv("HERDR_SESSION")); s != "" {
		return "session " + termsafe.Visible(s)
	}
	return "default herdr socket"
}

func herdrOnRequest(ctx context.Context, args []string, deps herdrDeps, errs io.Writer) int {
	if len(args) > 0 {
		fmt.Fprintf(errs, "yolo herdr on-request: unexpected argument %q. Run `yolo herdr --help` for usage.\n", termsafe.Visible(args[0]))
		return herdrExitUsage
	}
	id := strings.TrimSpace(deps.getenv("YOLO_REQUEST_ID"))
	headline := strings.TrimSpace(deps.getenv("YOLO_REQUEST_HEADLINE"))
	if id == "" || headline == "" {
		fmt.Fprintln(errs, "yolo herdr on-request: YOLO_REQUEST_ID and YOLO_REQUEST_HEADLINE are required; configure it as on_request in user config or run yolo herdr check --ring to test")
		return herdrExitUsage
	}
	safeID := termsafe.Visible(id)
	safeHeadline := termsafe.Visible(headline)
	title := "yolo: " + safeHeadline
	body := "run: yolo approve " + safeID

	// Step 2 & 3: raise the alert, retrying once on rate_limited.
	shown, code := raiseHerdrAlert(ctx, deps, title, body, true, errs)
	if !shown {
		return code
	}

	// Step 4: mark panes carrying this jail's token. Never exit 3 from here on — the alert was
	// already accepted, so exiting 3 would fire a chained fallback and duplicate the alert.
	jailID := strings.TrimSpace(deps.getenv("YOLO_REQUEST_JAIL"))
	if jailID == "" {
		return 0
	}
	panes, err := listHerdrPanesForJail(ctx, deps, jailID)
	if err != nil {
		fmt.Fprintf(errs, "yolo herdr: alert raised, but could not list panes to mark (%s); run yolo herdr check\n", termsafe.Visible(err.Error()))
		return 0
	}
	if len(panes) == 0 {
		fmt.Fprintf(errs, "yolo herdr: no herdr pane runs jail %s (launched outside herdr?); alert raised, nothing to mark\n", termsafe.Visible(jailID))
		return 0
	}

	fallbackExpires, _ := time.Parse(time.RFC3339, strings.TrimSpace(deps.getenv("YOLO_REQUEST_EXPIRES")))
	reqs, err := deps.pending(jailID)
	if err != nil {
		fmt.Fprintf(errs, "yolo herdr: alert raised, but could not read pending requests to mark (%s); run yolo approve\n", termsafe.Visible(err.Error()))
		return 0
	}
	if len(reqs) == 0 {
		return 0
	}

	now := deps.now()
	ttlMs, ok := computeMarkerTTL(reqs, fallbackExpires, now)
	if !ok {
		clearHerdrMarkers(ctx, deps, panes, now)
		return 0
	}
	tokenVal, label := formatMarkerValues(reqs)
	seq := strconv.FormatInt(now.UnixMilli(), 10)
	for _, pane := range panes {
		_ = reportHerdrMarker(ctx, deps, pane, tokenVal, label, ttlMs, seq)
	}

	// Step 5: wait for SIGINT/SIGTERM, bounded by the request's expiry when known.
	waitExpiry := requestExpiryForWait(reqs, id, fallbackExpires)
	if !waitExpiry.IsZero() {
		rem := waitExpiry.Sub(deps.now())
		if rem > 0 {
			_ = deps.wait(ctx, rem)
		}
	} else {
		<-ctx.Done()
	}

	// Step 6: clear or recompute within a 1.5s budget (fitting yolo's 2s KillWait grace).
	cleanCtx, cancel := context.WithTimeout(context.Background(), herdrCleanupBudget)
	defer cancel()
	cleanNow := deps.now()
	afterReqs, err := deps.pending(jailID)
	if err != nil || len(afterReqs) == 0 {
		clearHerdrMarkers(cleanCtx, deps, panes, cleanNow)
		return 0
	}
	afterTTL, ok := computeMarkerTTL(afterReqs, time.Time{}, cleanNow)
	if !ok {
		clearHerdrMarkers(cleanCtx, deps, panes, cleanNow)
		return 0
	}
	afterToken, afterLabel := formatMarkerValues(afterReqs)
	afterSeq := strconv.FormatInt(cleanNow.UnixMilli(), 10)
	for _, pane := range panes {
		if cleanCtx.Err() != nil {
			break
		}
		_ = reportHerdrMarker(cleanCtx, deps, pane, afterToken, afterLabel, afterTTL, afterSeq)
	}
	return 0
}

func raiseHerdrAlert(ctx context.Context, deps herdrDeps, title, body string, allowRetry bool, errs io.Writer) (bool, int) {
	if _, err := deps.lookPath("herdr"); err != nil {
		fmt.Fprintln(errs, `yolo herdr: herdr is not on PATH, so no alert was raised; install herdr, or remove "yolo herdr on-request" from on_request`)
		return false, herdrExitNoAlert
	}
	resp, runErr := callHerdrNotify(ctx, deps, title, body)
	if runErr != nil {
		if errors.Is(runErr, exec.ErrNotFound) {
			fmt.Fprintln(errs, `yolo herdr: herdr is not on PATH, so no alert was raised; install herdr, or remove "yolo herdr on-request" from on_request`)
			return false, herdrExitNoAlert
		}
		fmt.Fprintf(errs, "yolo herdr: no herdr server at %s; start herdr, or set HERDR_SESSION where yolo is launched\n", herdrSocketHint(deps.getenv))
		return false, herdrExitNoAlert
	}
	if resp.Shown {
		return true, 0
	}
	if resp.Reason == "rate_limited" && allowRetry {
		if err := deps.wait(ctx, herdrRateLimitWait); err != nil {
			return false, herdrExitNoAlert
		}
		return raiseHerdrAlert(ctx, deps, title, body, false, errs)
	}
	switch resp.Reason {
	case "rate_limited":
		fmt.Fprintln(errs, "yolo herdr: herdr limits alerts to one a second; this request has no alert, see yolo approve")
	case "no_foreground_client":
		fmt.Fprintln(errs, "yolo herdr: no herdr client is attached, so the alert had no one to reach; attach with herdr, or chain a fallback: on_request = 'yolo herdr on-request || exec yolo internal approval-notify'")
	case "disabled":
		fmt.Fprintln(errs, "yolo herdr: herdr's toast delivery is off; set [ui.toast] delivery in the config of the machine that runs your herdr client")
	default:
		reason := termsafe.Visible(resp.Reason)
		if reason == "" {
			reason = "unknown"
		}
		fmt.Fprintf(errs, "yolo herdr: herdr did not show the alert (%s); see yolo approve\n", reason)
	}
	return false, herdrExitNoAlert
}

func callHerdrNotify(ctx context.Context, deps herdrDeps, title, body string) (herdrNotifyResp, error) {
	callCtx, cancel := context.WithTimeout(ctx, herdrCallTimeout)
	defer cancel()
	stdout, _, err := deps.runCmd(callCtx, "herdr", "notification", "show", title, "--body", body, "--sound", "request")
	if err != nil {
		return herdrNotifyResp{}, err
	}
	var resp herdrNotifyResp
	if err := json.Unmarshal(bytes.TrimSpace(stdout), &resp); err != nil {
		return herdrNotifyResp{}, fmt.Errorf("parse herdr notification response: %w", err)
	}
	return resp, nil
}

func parseHerdrPaneList(raw []byte) ([]herdrPaneInfo, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, nil
	}
	var panes []herdrPaneInfo
	if err := json.Unmarshal(trimmed, &panes); err == nil {
		return panes, nil
	}
	var wrapped struct {
		Panes []herdrPaneInfo `json:"panes"`
	}
	if err := json.Unmarshal(trimmed, &wrapped); err != nil {
		return nil, err
	}
	return wrapped.Panes, nil
}

func listHerdrPanesForJail(ctx context.Context, deps herdrDeps, jailID string) ([]string, error) {
	callCtx, cancel := context.WithTimeout(ctx, herdrCallTimeout)
	defer cancel()
	stdout, stderr, err := deps.runCmd(callCtx, "herdr", "pane", "list")
	if err != nil {
		msg := strings.TrimSpace(string(stderr))
		if msg == "" {
			msg = err.Error()
		}
		return nil, errors.New(msg)
	}
	panes, err := parseHerdrPaneList(stdout)
	if err != nil {
		return nil, fmt.Errorf("parse pane list: %w", err)
	}
	var out []string
	for _, p := range panes {
		if p.ID != "" && p.Tokens["yolo_jail"] == jailID {
			out = append(out, p.ID)
		}
	}
	return out, nil
}

func getHerdrPaneJail(ctx context.Context, deps herdrDeps, paneID string) (string, error) {
	callCtx, cancel := context.WithTimeout(ctx, herdrCallTimeout)
	defer cancel()
	stdout, stderr, err := deps.runCmd(callCtx, "herdr", "pane", "get", paneID)
	if err != nil {
		msg := strings.TrimSpace(string(stderr))
		if msg == "" {
			msg = err.Error()
		}
		return "", errors.New(msg)
	}
	var pane herdrPaneInfo
	if err := json.Unmarshal(bytes.TrimSpace(stdout), &pane); err != nil {
		return "", fmt.Errorf("parse pane get: %w", err)
	}
	return pane.Tokens["yolo_jail"], nil
}

func formatMarkerValues(reqs []brokerstore.RequestView) (tokenVal, label string) {
	oldest := termsafe.Visible(reqs[0].ID)
	tokenVal = oldest
	if len(reqs) > 1 {
		tokenVal = fmt.Sprintf("%s +%d", oldest, len(reqs)-1)
	}
	return tokenVal, "awaiting approval " + tokenVal
}

func computeMarkerTTL(reqs []brokerstore.RequestView, fallback time.Time, now time.Time) (int64, bool) {
	var latest time.Time
	for _, r := range reqs {
		if r.Expires.After(latest) {
			latest = r.Expires
		}
	}
	if latest.IsZero() {
		latest = fallback
	}
	if latest.IsZero() {
		return 0, false
	}
	rem := latest.Sub(now)
	if rem <= 0 {
		return 0, false
	}
	if rem < herdrMinTTL {
		rem = herdrMinTTL
	}
	if rem > herdrMaxTTL {
		rem = herdrMaxTTL
	}
	return rem.Milliseconds(), true
}

func requestExpiryForWait(reqs []brokerstore.RequestView, id string, fallback time.Time) time.Time {
	for _, r := range reqs {
		if r.ID == id && !r.Expires.IsZero() {
			return r.Expires
		}
	}
	return fallback
}

func reportHerdrMarker(ctx context.Context, deps herdrDeps, pane, tokenVal, label string, ttlMs int64, seq string) error {
	callCtx, cancel := context.WithTimeout(ctx, herdrCallTimeout)
	defer cancel()
	_, _, err := deps.runCmd(callCtx, "herdr", "pane", "report-metadata", pane,
		"--source", herdrApprovalSource,
		"--applies-to-source", herdrJailSource,
		"--token", "yolo_req="+tokenVal,
		"--state-label", "idle="+label,
		"--state-label", "working="+label,
		"--state-label", "blocked="+label,
		"--state-label", "done="+label,
		"--state-label", "unknown="+label,
		"--ttl-ms", strconv.FormatInt(ttlMs, 10),
		"--seq", seq,
	)
	return err
}

func clearHerdrMarkers(ctx context.Context, deps herdrDeps, panes []string, now time.Time) {
	seq := strconv.FormatInt(now.UnixMilli(), 10)
	for _, pane := range panes {
		if ctx.Err() != nil {
			break
		}
		callCtx, cancel := context.WithTimeout(ctx, herdrCallTimeout)
		_, _, _ = deps.runCmd(callCtx, "herdr", "pane", "report-metadata", pane,
			"--source", herdrApprovalSource,
			"--applies-to-source", herdrJailSource,
			"--clear-token", "yolo_req",
			"--clear-state-labels",
			"--seq", seq,
		)
		cancel()
	}
}

func herdrConfigPath(getenv func(string) string) string {
	if p := strings.TrimSpace(getenv("HERDR_CONFIG")); p != "" {
		return p
	}
	if xdg := strings.TrimSpace(getenv("XDG_CONFIG_HOME")); xdg != "" {
		return filepath.Join(xdg, "herdr", "config.toml")
	}
	if home := strings.TrimSpace(getenv("HOME")); home != "" {
		return filepath.Join(home, ".config", "herdr", "config.toml")
	}
	return ""
}

// herdrTerminalBackend reports which terminal notification dialect herdr v0.9.5 selects for the
// given environment (src/terminal_notify.rs:11-56): OSC 99 for kitty, OSC 9 for Ghostty, iTerm2
// and WezTerm, or empty string when none is detected.
func herdrTerminalBackend(term, termProgram, kittyWindowID string) string {
	tl := strings.ToLower(strings.TrimSpace(term))
	tp := strings.ToLower(strings.TrimSpace(termProgram))
	if strings.TrimSpace(kittyWindowID) != "" || strings.Contains(tl, "kitty") {
		return "OSC 99 (kitty)"
	}
	switch {
	case tp == "ghostty" || strings.Contains(tl, "ghostty"):
		return "OSC 9 (Ghostty)"
	case tp == "iterm.app" || tp == "iterm2":
		return "OSC 9 (iTerm2)"
	case tp == "wezterm" || strings.Contains(tl, "wezterm"):
		return "OSC 9 (WezTerm)"
	default:
		return ""
	}
}

func herdrCheck(ctx context.Context, args []string, deps herdrDeps, out, errs io.Writer) int {
	ring := false
	for _, a := range args {
		switch a {
		case "--ring":
			ring = true
		default:
			fmt.Fprintf(errs, "yolo herdr check: unexpected argument %q. Run `yolo herdr --help` for usage.\n", termsafe.Visible(a))
			return herdrExitUsage
		}
	}

	rc := 0

	// 1. herdr on PATH
	binPath, lookErr := deps.lookPath("herdr")
	if lookErr != nil {
		fmt.Fprintln(out, "herdr binary: missing on PATH")
		fmt.Fprintln(out, `  next: install herdr, or remove "yolo herdr on-request" from on_request`)
		rc = 1
	} else {
		fmt.Fprintf(out, "herdr binary: %s\n", termsafe.Visible(binPath))
	}

	// 2. herdr server reachable
	serverOK := false
	if lookErr == nil {
		callCtx, cancel := context.WithTimeout(ctx, herdrCallTimeout)
		_, _, err := deps.runCmd(callCtx, "herdr", "pane", "list")
		cancel()
		if err != nil {
			fmt.Fprintf(out, "herdr server: not reachable at %s\n", herdrSocketHint(deps.getenv))
			fmt.Fprintln(out, "  next: start herdr, or set HERDR_SESSION where yolo is launched")
			rc = 1
		} else {
			serverOK = true
			fmt.Fprintf(out, "herdr server: reachable (%s)\n", herdrSocketHint(deps.getenv))
		}
	}

	// 3 & 4. Host herdr config (read-only)
	cfgPath := herdrConfigPath(deps.getenv)
	var cfgText string
	if cfgPath != "" {
		if b, err := deps.readFile(cfgPath); err == nil {
			cfgText = string(b)
		}
	}
	if strings.Contains(cfgText, "$yolo_req") {
		fmt.Fprintf(out, "sidebar marker: $yolo_req present in %s\n", termsafe.Visible(cfgPath))
	} else {
		fmt.Fprintf(out, "sidebar marker: $yolo_req not found in %s\n", termsafe.Visible(cfgPath))
		fmt.Fprintln(out, "  add under [ui.sidebar.agents]:")
		fmt.Fprintln(out, `    rows = [["state_icon", "agent", "$yolo_req"]]`)
	}

	if strings.Contains(cfgText, "yolo approve") && strings.Contains(cfgText, "prefix+a") {
		fmt.Fprintf(out, "popup keybinding: prefix+a present in %s\n", termsafe.Visible(cfgPath))
	} else {
		fmt.Fprintf(out, "popup keybinding: prefix+a not found in %s\n", termsafe.Visible(cfgPath))
		fmt.Fprintln(out, "  add to the host's herdr config (and attach with --remote-keybindings server for herdr --remote):")
		fmt.Fprintln(out, "    [[keys.command]]")
		fmt.Fprintln(out, `    key = "prefix+a"`)
		fmt.Fprintln(out, `    type = "popup"`)
		fmt.Fprintln(out, `    command = "yolo approve --pick --pane \"$HERDR_ACTIVE_PANE_ID\""`)
	}

	// 5. Terminal notification facts (process environment)
	term := deps.getenv("TERM")
	termProgram := deps.getenv("TERM_PROGRAM")
	kittyID := deps.getenv("KITTY_WINDOW_ID")
	backend := herdrTerminalBackend(term, termProgram, kittyID)
	fmt.Fprintf(out, "terminal env: TERM=%q TERM_PROGRAM=%q KITTY_WINDOW_ID=%q\n",
		termsafe.Visible(term), termsafe.Visible(termProgram), termsafe.Visible(kittyID))
	if backend != "" {
		fmt.Fprintf(out, "terminal notification: %s\n", backend)
	} else {
		fmt.Fprintln(out, `terminal notification: herdr cannot raise a terminal notification here; set [ui.toast] delivery = "herdr", or start herdr with TERM_PROGRAM set`)
	}
	if deps.getenv("HERDR_ENV") == "1" || deps.getenv("HERDR_PANE_ID") != "" {
		fmt.Fprintln(out, "  note: running inside a herdr pane; run `yolo herdr check` in the outer terminal that starts your herdr client to check client terminal detection")
	}

	// 6. Optional --ring test alert
	if ring {
		if !serverOK {
			fmt.Fprintln(errs, "yolo herdr check --ring: skipped because no herdr server is reachable")
			return 1
		}
		shown, code := raiseHerdrAlert(ctx, deps, herdrTestAlertTitle, herdrTestAlertBody, false, errs)
		if !shown {
			return code
		}
		fmt.Fprintln(out, "ring: herdr accepted the test alert (check your outer terminal or desktop to confirm it appeared)")
	}
	return rc
}
