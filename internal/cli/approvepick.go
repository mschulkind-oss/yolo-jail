package cli

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
	"github.com/mschulkind-oss/yolo-jail/internal/termsafe"
	"github.com/mschulkind-oss/yolo-jail/internal/tty"
)

type pickKeyKind int

const (
	pickKeyRune pickKeyKind = iota
	pickKeyUp
	pickKeyDown
	pickKeyEnter
	pickKeyEsc
	pickKeyBackspace
	pickKeyCtrlC
)

type pickKey struct {
	kind pickKeyKind
	r    rune
}

type approvePickDeps struct {
	in      io.Reader
	out     io.Writer
	errs    io.Writer
	isTTY   func() bool
	makeRaw func() (func(), error)
	herdr   herdrDeps
	decide  func(ctx context.Context, args []string, out, errs io.Writer) int
}

func defaultApprovePickDeps(stores []*brokerstore.Store, out, errs io.Writer) approvePickDeps {
	return approvePickDeps{
		in:   os.Stdin,
		out:  out,
		errs: errs,
		isTTY: func() bool {
			return tty.IsTerminalFile(os.Stdin) && tty.IsTerminalFile(tty.FileForTTY(out))
		},
		makeRaw: func() (func(), error) {
			return tty.MakeRaw(os.Stdin.Fd())
		},
		herdr: defaultHerdrDeps(),
		decide: func(ctx context.Context, args []string, o, e io.Writer) int {
			return approveAllWithDiagnostics(ctx, args, false, stores, nil, o, e)
		},
	}
}

func approvePick(ctx context.Context, stores []*brokerstore.Store, jailFilter, paneID string, out, errs io.Writer) int {
	return approvePickWithDeps(ctx, stores, jailFilter, paneID, defaultApprovePickDeps(stores, out, errs))
}

func approvePickWithDeps(ctx context.Context, stores []*brokerstore.Store, jailFilter, paneID string, deps approvePickDeps) int {
	if !deps.isTTY() {
		fmt.Fprintln(deps.errs, "yolo approve --pick needs a terminal; use yolo approve r-<id>")
		return approveExitUsage
	}

	banner := ""
	if paneID != "" {
		token, err := getHerdrPaneJail(ctx, deps.herdr, paneID)
		if err != nil {
			banner = fmt.Sprintf("pane %s: %s; showing every request", termsafe.Visible(paneID), termsafe.Visible(err.Error()))
		} else if token == "" {
			banner = fmt.Sprintf("pane %s runs no jail yolo knows; showing every request", termsafe.Visible(paneID))
		} else {
			jailFilter = token
		}
	}

	loadPending := func() ([]brokerstore.RequestView, []brokerstore.Snapshot, error) {
		snaps := make([]brokerstore.Snapshot, len(stores))
		for i, s := range stores {
			snap, err := s.Snapshot()
			if err != nil {
				return nil, nil, err
			}
			snaps[i] = snap
		}
		state := mergedStateWithEnded(stores, snaps, nil, false)
		var out []brokerstore.RequestView
		for _, r := range state.Requests {
			if r.State != "pending" {
				continue
			}
			if jailFilter != "" && r.Jail != jailFilter {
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
		return out, snaps, nil
	}

	reqs, initSnaps, err := loadPending()
	if err != nil {
		return approveFailure(err, deps.errs)
	}

	restore, err := deps.makeRaw()
	if err != nil {
		fmt.Fprintf(deps.errs, "yolo approve --pick: cannot configure terminal: %v\n", err)
		return approveExitFailed
	}
	defer restore()

	watchCtx, cancelWatch := context.WithCancel(ctx)
	defer cancelWatch()

	refreshCh := make(chan struct{}, 1)
	triggerRefresh := func() {
		select {
		case refreshCh <- struct{}{}:
		default:
		}
	}

	for i, s := range stores {
		s, prev := s, initSnaps[i]
		go func() {
			s.WatchFrom(watchCtx, prev, approveWatchInterval, func(_ brokerstore.Event) {
				triggerRefresh()
			}, nil)
		}()
	}

	keyCh := make(chan pickKey, 16)
	go readPickKeys(deps.in, keyCh)

	selected := 0
	status := ""
	promptFor := false
	forInput := ""

	clamp := func() {
		if len(reqs) == 0 {
			selected = 0
			return
		}
		if selected >= len(reqs) {
			selected = len(reqs) - 1
		}
		if selected < 0 {
			selected = 0
		}
	}

	render := func() {
		clamp()
		writePickScreen(deps.out, banner, jailFilter, reqs, selected, status, promptFor, forInput)
	}

	runDecision := func(args []string) {
		var buf bytes.Buffer
		_ = deps.decide(ctx, args, &buf, &buf)
		status = strings.TrimSpace(buf.String())
		if updated, _, rerr := loadPending(); rerr == nil {
			reqs = updated
		}
	}

	render()

	for {
		select {
		case <-ctx.Done():
			return 0
		case <-refreshCh:
			if updated, _, rerr := loadPending(); rerr == nil {
				reqs = updated
			}
			render()
		case k, ok := <-keyCh:
			if !ok {
				return 0
			}
			if k.kind == pickKeyCtrlC {
				return 0
			}
			if promptFor {
				switch k.kind {
				case pickKeyEsc:
					promptFor = false
					forInput = ""
				case pickKeyBackspace:
					if len(forInput) > 0 {
						forInput = forInput[:len(forInput)-1]
					}
				case pickKeyEnter:
					dur := strings.TrimSpace(forInput)
					if dur == "" {
						dur = "15m"
					}
					promptFor = false
					forInput = ""
					if len(reqs) > 0 && selected < len(reqs) {
						runDecision([]string{reqs[selected].ID, "--for", dur})
					}
				case pickKeyRune:
					if k.r >= 0x20 && k.r < 0x7f {
						forInput += string(k.r)
					}
				}
				render()
				continue
			}

			switch k.kind {
			case pickKeyEsc:
				return 0
			case pickKeyUp:
				if selected > 0 {
					selected--
				}
			case pickKeyDown:
				if selected+1 < len(reqs) {
					selected++
				}
			case pickKeyEnter:
				if len(reqs) > 0 && slices.Contains(reqs[selected].Answers, "once") {
					runDecision([]string{reqs[selected].ID})
				}
			case pickKeyRune:
				switch k.r {
				case 'q':
					return 0
				case 'k':
					if selected > 0 {
						selected--
					}
				case 'j':
					if selected+1 < len(reqs) {
						selected++
					}
				case 'o':
					if len(reqs) > 0 && slices.Contains(reqs[selected].Answers, "once") {
						runDecision([]string{reqs[selected].ID})
					}
				case 'f':
					if len(reqs) > 0 && slices.Contains(reqs[selected].Answers, "for") {
						promptFor = true
						forInput = ""
					}
				case 'd':
					if len(reqs) > 0 && slices.Contains(reqs[selected].Answers, "deny") {
						runDecision([]string{reqs[selected].ID, "--deny"})
					}
				case 'g':
					if len(reqs) > 0 {
						status = focusHerdrJailPane(ctx, deps.herdr, reqs[selected].Jail)
					}
				}
			}
			render()
		}
	}
}

func focusHerdrJailPane(ctx context.Context, deps herdrDeps, jailID string) string {
	panes, err := listHerdrPanesForJail(ctx, deps, jailID)
	if err != nil {
		return fmt.Sprintf("herdr focus failed: %s", termsafe.Visible(err.Error()))
	}
	if len(panes) == 0 {
		return fmt.Sprintf("no herdr pane runs jail %s", termsafe.Visible(jailID))
	}
	callCtx, cancel := context.WithTimeout(ctx, herdrCallTimeout)
	defer cancel()
	_, stderr, err := deps.runCmd(callCtx, "herdr", "agent", "focus", panes[0])
	if err != nil {
		msg := strings.TrimSpace(string(stderr))
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Sprintf("herdr focus %s failed: %s", termsafe.Visible(panes[0]), termsafe.Visible(msg))
	}
	return fmt.Sprintf("focused pane %s", termsafe.Visible(panes[0]))
}

func writePickScreen(w io.Writer, banner, jailFilter string, reqs []brokerstore.RequestView, selected int, status string, promptFor bool, forInput string) {
	var b strings.Builder
	b.WriteString("\x1b[2J\x1b[H")
	if banner != "" {
		b.WriteString(termsafe.Visible(banner) + "\r\n")
	} else if jailFilter != "" {
		b.WriteString(fmt.Sprintf("yolo approve --pick (jail %s)\r\n", termsafe.Visible(jailFilter)))
	} else {
		b.WriteString("yolo approve --pick\r\n")
	}
	b.WriteString("\r\n")

	if len(reqs) == 0 {
		b.WriteString("no pending requests (waiting; q to close)\r\n")
		if status != "" {
			b.WriteString("\r\n" + strings.ReplaceAll(termsafe.VisibleLines(status), "\n", "\r\n") + "\r\n")
		}
		_, _ = io.WriteString(w, b.String())
		return
	}

	for i, r := range reqs {
		cursor := "  "
		if i == selected {
			cursor = "> "
		}
		b.WriteString(fmt.Sprintf("%s%s  jail %s  %s\r\n", cursor, termsafe.Visible(r.ID), termsafe.Visible(r.Jail), termsafe.Visible(r.Headline)))
	}

	cur := reqs[selected]
	b.WriteString("\r\n--- Details ---\r\n")
	b.WriteString(fmt.Sprintf("Headline:   %s\r\n", termsafe.Visible(cur.Headline)))
	project := filepath.Base(cur.Workspace)
	if project == "." || project == "" {
		project = cur.Workspace
	}
	b.WriteString(fmt.Sprintf("Project:    %s (%s)\r\n", termsafe.Visible(project), termsafe.Visible(cur.Workspace)))
	b.WriteString(fmt.Sprintf("Jail:       %s\r\n", termsafe.Visible(cur.Jail)))
	if cur.Repo != "" {
		b.WriteString(fmt.Sprintf("Repository: %s\r\n", termsafe.Visible(cur.Repo)))
	}
	b.WriteString(fmt.Sprintf("Command:    %s\r\n", termsafe.Visible(cur.Command)))
	if len(cur.NeedsApproval) > 0 {
		refs := make([]string, len(cur.NeedsApproval))
		for i, ref := range cur.NeedsApproval {
			refs[i] = termsafe.Visible(ref)
		}
		b.WriteString(fmt.Sprintf("Refs:       %s\r\n", strings.Join(refs, ", ")))
	}
	if !cur.Expires.IsZero() {
		b.WriteString(fmt.Sprintf("Expires:    %s\r\n", cur.Expires.Format(time.RFC3339)))
	}
	if cur.HookFailure != "" {
		b.WriteString(fmt.Sprintf("Hook error: %s\r\n", termsafe.Visible(cur.HookFailure)))
	}
	if status != "" {
		b.WriteString("\r\n" + strings.ReplaceAll(termsafe.VisibleLines(status), "\n", "\r\n") + "\r\n")
	}

	b.WriteString("\r\n")
	if promptFor {
		b.WriteString(fmt.Sprintf("Allow %s for [15m]: %s", termsafe.Visible(cur.ID), termsafe.Visible(forInput)))
	} else {
		var keys []string
		if slices.Contains(cur.Answers, "once") {
			keys = append(keys, "[Enter/o] allow once")
		}
		if slices.Contains(cur.Answers, "for") {
			keys = append(keys, "[f] allow for")
		}
		if slices.Contains(cur.Answers, "deny") {
			keys = append(keys, "[d] deny")
		}
		if cur.Kind != "" && cur.Kind != brokerstore.KindHostGrant {
			keys = append(keys, "answer in a terminal: yolo approve "+termsafe.Visible(cur.ID))
		}
		keys = append(keys, "[g] jump to pane", "[q/Esc] close")
		b.WriteString(strings.Join(keys, "  ") + "\r\n")
	}
	_, _ = io.WriteString(w, b.String())
}

func readPickKeys(r io.Reader, out chan<- pickKey) {
	defer close(out)
	buf := make([]byte, 32)
	for {
		n, err := r.Read(buf)
		if n > 0 {
			for i := 0; i < n; {
				b := buf[i]
				switch {
				case b == 0x03:
					out <- pickKey{kind: pickKeyCtrlC}
					i++
				case b == '\r' || b == '\n':
					out <- pickKey{kind: pickKeyEnter}
					i++
				case b == 0x7f || b == 0x08:
					out <- pickKey{kind: pickKeyBackspace}
					i++
				case b == 0x1b:
					if i+2 < n && buf[i+1] == '[' {
						switch buf[i+2] {
						case 'A':
							out <- pickKey{kind: pickKeyUp}
							i += 3
							continue
						case 'B':
							out <- pickKey{kind: pickKeyDown}
							i += 3
							continue
						}
					}
					out <- pickKey{kind: pickKeyEsc}
					i++
				default:
					out <- pickKey{kind: pickKeyRune, r: rune(b)}
					i++
				}
			}
		}
		if err != nil {
			return
		}
	}
}
