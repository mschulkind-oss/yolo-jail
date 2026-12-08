package cli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
)

func TestHerdrInJailRefused(t *testing.T) {
	for _, sub := range [][]string{{"on-request"}, {"check"}, {"check", "--ring"}} {
		t.Run(strings.Join(sub, "_"), func(t *testing.T) {
			deps := defaultHerdrDeps()
			deps.inJail = true
			var out, errs bytes.Buffer
			rc := herdrMain(context.Background(), sub, deps, &out, &errs)
			if rc != herdrExitUsage {
				t.Fatalf("rc = %d, want %d", rc, herdrExitUsage)
			}
			want := "yolo herdr is host-only: herdr runs on the host and its socket is never mounted into a jail. Run `yolo herdr` in a terminal on the host."
			if !strings.Contains(errs.String(), want) {
				t.Errorf("stderr = %q, want %q", errs.String(), want)
			}
		})
	}
}

func TestHerdrOnRequestMissingEnv(t *testing.T) {
	deps := defaultHerdrDeps()
	deps.inJail = false
	deps.getenv = func(string) string { return "" }
	var out, errs bytes.Buffer
	rc := herdrMain(context.Background(), []string{"on-request"}, deps, &out, &errs)
	if rc != herdrExitUsage {
		t.Fatalf("rc = %d, want %d", rc, herdrExitUsage)
	}
	want := "yolo herdr on-request: YOLO_REQUEST_ID and YOLO_REQUEST_HEADLINE are required; configure it as on_request in user config or run yolo herdr check --ring to test"
	if !strings.Contains(errs.String(), want) {
		t.Errorf("stderr = %q, want %q", errs.String(), want)
	}
}

func TestHerdrOnRequestExit3Contract(t *testing.T) {
	baseEnv := map[string]string{
		"YOLO_REQUEST_ID":       "r-3f9a",
		"YOLO_REQUEST_HEADLINE": "git push origin main",
		"HERDR_SOCKET_PATH":     "/run/user/1000/herdr.sock",
	}

	for _, tc := range []struct {
		name     string
		lookErr  error
		resps    []string
		runErr   error
		wantRC   int
		wantText string
		wantWait int
	}{
		{
			name:     "missing_herdr",
			lookErr:  exec.ErrNotFound,
			wantRC:   herdrExitNoAlert,
			wantText: `herdr is not on PATH, so no alert was raised`,
		},
		{
			name:     "no_server",
			runErr:   errors.New("connect: no such file"),
			wantRC:   herdrExitNoAlert,
			wantText: "no herdr server at /run/user/1000/herdr.sock; start herdr, or set HERDR_SESSION",
		},
		{
			name:     "no_foreground_client",
			resps:    []string{`{"shown":false,"reason":"no_foreground_client"}`},
			wantRC:   herdrExitNoAlert,
			wantText: "on_request = 'yolo herdr on-request || exec yolo internal approval-notify'",
		},
		{
			name:     "disabled",
			resps:    []string{`{"shown":false,"reason":"disabled"}`},
			wantRC:   herdrExitNoAlert,
			wantText: "set [ui.toast] delivery in the config of the machine that runs your herdr client",
		},
		{
			name:     "rate_limited_twice",
			resps:    []string{`{"shown":false,"reason":"rate_limited"}`, `{"shown":false,"reason":"rate_limited"}`},
			wantRC:   herdrExitNoAlert,
			wantText: "herdr limits alerts to one a second; this request has no alert, see yolo approve",
			wantWait: 1,
		},
		{
			name:     "rate_limited_then_shown",
			resps:    []string{`{"shown":false,"reason":"rate_limited"}`, `{"shown":true}`},
			wantRC:   0,
			wantWait: 1,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			waits := 0
			deps := herdrDeps{
				inJail: false,
				getenv: func(k string) string { return baseEnv[k] },
				lookPath: func(string) (string, error) {
					if tc.lookErr != nil {
						return "", tc.lookErr
					}
					return "/usr/bin/herdr", nil
				},
				runCmd: func(_ context.Context, _ string, _ ...string) ([]byte, []byte, error) {
					if tc.runErr != nil {
						return nil, []byte(tc.runErr.Error()), tc.runErr
					}
					idx := calls
					if idx >= len(tc.resps) {
						idx = len(tc.resps) - 1
					}
					calls++
					return []byte(tc.resps[idx]), nil, nil
				},
				wait: func(_ context.Context, d time.Duration) error {
					if d != herdrRateLimitWait {
						t.Errorf("wait duration = %v, want %v", d, herdrRateLimitWait)
					}
					waits++
					return nil
				},
				now: time.Now,
			}
			var out, errs bytes.Buffer
			rc := herdrMain(context.Background(), []string{"on-request"}, deps, &out, &errs)
			if rc != tc.wantRC {
				t.Fatalf("rc = %d, want %d; stderr=%q", rc, tc.wantRC, errs.String())
			}
			if tc.wantText != "" && !strings.Contains(errs.String(), tc.wantText) {
				t.Errorf("stderr = %q, want substring %q", errs.String(), tc.wantText)
			}
			if waits != tc.wantWait {
				t.Errorf("waits = %d, want %d", waits, tc.wantWait)
			}
		})
	}
}

func TestHerdrOnRequestControlByteSafety(t *testing.T) {
	dirtyHeadline := "git push\x1b]9;spoof\x07\x00\x7f\u0080\u009b31m\u009f\nmain"
	dirtyID := "r-3f9a\x1b[2J\x07\x7f\u009c"
	var gotArgs []string
	deps := herdrDeps{
		inJail: false,
		getenv: func(k string) string {
			switch k {
			case "YOLO_REQUEST_ID":
				return dirtyID
			case "YOLO_REQUEST_HEADLINE":
				return dirtyHeadline
			}
			return ""
		},
		lookPath: func(string) (string, error) { return "/usr/bin/herdr", nil },
		runCmd: func(_ context.Context, _ string, args ...string) ([]byte, []byte, error) {
			gotArgs = append([]string(nil), args...)
			return []byte(`{"shown":true}`), nil, nil
		},
		now: time.Now,
	}
	var out, errs bytes.Buffer
	if rc := herdrMain(context.Background(), []string{"on-request"}, deps, &out, &errs); rc != 0 {
		t.Fatalf("rc = %d, stderr = %q", rc, errs.String())
	}
	if len(gotArgs) == 0 {
		t.Fatal("herdr was not called")
	}
	for _, arg := range gotArgs {
		for i := 0; i < len(arg); {
			r, n := utf8.DecodeRuneInString(arg[i:])
			if r < 0x20 || (r >= 0x7f && r <= 0x9f) {
				t.Errorf("unsafe control rune U+%04X reached herdr argv %q", r, arg)
			}
			i += n
		}
	}
}

func TestHerdrOnRequestMarksPanesAndRecomputesOrClearsOnSIGINT(t *testing.T) {
	fixedNow := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

	for _, tc := range []struct {
		name           string
		afterReqs      []brokerstore.RequestView
		afterErr       error
		wantClear      bool
		wantAfterToken string
	}{
		{
			name:      "clear_when_none_left",
			afterReqs: nil,
			wantClear: true,
		},
		{
			name:      "clear_when_store_read_fails",
			afterErr:  errors.New("store unreadable"),
			wantClear: true,
		},
		{
			name: "rewrite_when_one_left",
			afterReqs: []brokerstore.RequestView{
				{ID: "r-second", Jail: "abcd1234", State: "pending", Filed: fixedNow.Add(time.Second), Expires: fixedNow.Add(5 * time.Minute)},
			},
			wantAfterToken: "yolo_req=r-second",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			var mu sync.Mutex
			var calls [][]string
			pendingCall := 0

			deps := herdrDeps{
				inJail: false,
				getenv: func(k string) string {
					switch k {
					case "YOLO_REQUEST_ID":
						return "r-first"
					case "YOLO_REQUEST_HEADLINE":
						return "git push origin main"
					case "YOLO_REQUEST_JAIL":
						return "abcd1234"
					case "YOLO_REQUEST_EXPIRES":
						return fixedNow.Add(10 * time.Minute).Format(time.RFC3339)
					}
					return ""
				},
				lookPath: func(string) (string, error) { return "/usr/bin/herdr", nil },
				runCmd: func(_ context.Context, _ string, args ...string) ([]byte, []byte, error) {
					mu.Lock()
					calls = append(calls, append([]string(nil), args...))
					mu.Unlock()
					if len(args) >= 2 && args[0] == "notification" && args[1] == "show" {
						return []byte(`{"shown":true}`), nil, nil
					}
					if len(args) >= 2 && args[0] == "pane" && args[1] == "list" {
						return []byte(`[
							{"id":"p1","tokens":{"yolo_jail":"abcd1234"}},
							{"id":"p2","tokens":{"yolo_jail":"99999999"}},
							{"id":"p3","tokens":{"yolo_jail":"abcd1234"}}
						]`), nil, nil
					}
					return []byte(`{}`), nil, nil
				},
				pending: func(jailID string) ([]brokerstore.RequestView, error) {
					if jailID != "abcd1234" {
						t.Errorf("pending jailID = %q, want abcd1234", jailID)
					}
					pendingCall++
					if pendingCall == 1 {
						return []brokerstore.RequestView{
							{ID: "r-first", Jail: "abcd1234", State: "pending", Filed: fixedNow, Expires: fixedNow.Add(4 * time.Minute)},
							{ID: "r-second", Jail: "abcd1234", State: "pending", Filed: fixedNow.Add(time.Second), Expires: fixedNow.Add(10 * time.Minute)},
						}, nil
					}
					return tc.afterReqs, tc.afterErr
				},
				now: func() time.Time { return fixedNow },
				wait: func(waitCtx context.Context, _ time.Duration) error {
					cancel()
					return waitCtx.Err()
				},
			}

			var out, errs bytes.Buffer
			rc := herdrMain(ctx, []string{"on-request"}, deps, &out, &errs)
			if rc != 0 {
				t.Fatalf("rc = %d, stderr = %q", rc, errs.String())
			}

			// Expect: notification show, pane list, 2 initial marks (p1, p3), 2 cleanup calls (p1, p3)
			if len(calls) != 6 {
				t.Fatalf("got %d herdr calls (%q), want 6", len(calls), calls)
			}
			for _, idx := range []int{2, 3} {
				joined := strings.Join(calls[idx], " ")
				for _, want := range []string{
					"--source yolo-approvals",
					"--applies-to-source yolo-jail",
					"--token yolo_req=r-first +1",
					"--state-label idle=awaiting approval r-first +1",
					"--state-label working=awaiting approval r-first +1",
					"--state-label blocked=awaiting approval r-first +1",
					"--state-label done=awaiting approval r-first +1",
					"--state-label unknown=awaiting approval r-first +1",
					"--ttl-ms 600000",
				} {
					if !strings.Contains(joined, want) {
						t.Errorf("mark call %d = %q, want %q", idx, joined, want)
					}
				}
				if strings.Contains(joined, " p2 ") {
					t.Errorf("mark call %d touched unrelated pane p2: %q", idx, joined)
				}
			}
			for _, idx := range []int{4, 5} {
				joined := strings.Join(calls[idx], " ")
				if tc.wantClear {
					if !strings.Contains(joined, "--clear-token yolo_req --clear-state-labels") {
						t.Errorf("cleanup call %d = %q, want clear flags", idx, joined)
					}
				} else if !strings.Contains(joined, tc.wantAfterToken) {
					t.Errorf("cleanup call %d = %q, want %q", idx, joined, tc.wantAfterToken)
				}
			}
		})
	}
}

func TestHerdrOnRequestPaneListFailureStaysExit0(t *testing.T) {
	deps := herdrDeps{
		inJail: false,
		getenv: func(k string) string {
			switch k {
			case "YOLO_REQUEST_ID":
				return "r-1"
			case "YOLO_REQUEST_HEADLINE":
				return "git push"
			case "YOLO_REQUEST_JAIL":
				return "abcd1234"
			}
			return ""
		},
		lookPath: func(string) (string, error) { return "/usr/bin/herdr", nil },
		runCmd: func(_ context.Context, _ string, args ...string) ([]byte, []byte, error) {
			if args[0] == "notification" {
				return []byte(`{"shown":true}`), nil, nil
			}
			return nil, []byte("socket error"), errors.New("exit 1")
		},
		now: time.Now,
	}
	var out, errs bytes.Buffer
	if rc := herdrMain(context.Background(), []string{"on-request"}, deps, &out, &errs); rc != 0 {
		t.Fatalf("rc = %d, want 0 (must never re-trigger chained fallback)", rc)
	}
	if !strings.Contains(errs.String(), "alert raised, but could not list panes to mark") {
		t.Errorf("stderr = %q, want pane list diagnostic", errs.String())
	}
}

func TestHerdrOnRequestDoesNotConsumeStdinOnFallback(t *testing.T) {
	// Pin HA-D2 (docs/reference/herdr-approvals.md): a chained hook (`yolo herdr on-request || fallback`) must still receive
	// the request JSON on stdin when herdr answers no_foreground_client and on-request exits 3.
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	payload := `{"schema":1,"event":"request-filed","request":{"id":"r-chain"}}`
	if _, err := w.WriteString(payload); err != nil {
		t.Fatal(err)
	}
	w.Close()

	origStdin := os.Stdin
	os.Stdin = r
	defer func() { os.Stdin = origStdin }()

	deps := herdrDeps{
		inJail: false,
		getenv: func(k string) string {
			switch k {
			case "YOLO_REQUEST_ID":
				return "r-chain"
			case "YOLO_REQUEST_HEADLINE":
				return "git push"
			}
			return ""
		},
		lookPath: func(string) (string, error) { return "/usr/bin/herdr", nil },
		runCmd: func(_ context.Context, _ string, _ ...string) ([]byte, []byte, error) {
			return []byte(`{"shown":false,"reason":"no_foreground_client"}`), nil, nil
		},
		now: time.Now,
	}
	var out, errs bytes.Buffer
	rc := herdrMain(context.Background(), []string{"on-request"}, deps, &out, &errs)
	if rc != herdrExitNoAlert {
		t.Fatalf("rc = %d, want %d", rc, herdrExitNoAlert)
	}
	var remaining bytes.Buffer
	if _, err := remaining.ReadFrom(r); err != nil {
		t.Fatal(err)
	}
	if remaining.String() != payload {
		t.Fatalf("stdin after on-request = %q, want intact %q", remaining.String(), payload)
	}
}

func TestHerdrCheckReportsConfigTerminalAndRing(t *testing.T) {
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "herdr", "config.toml")
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgPath, []byte("[ui.toast]\ndelivery = \"terminal\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	var calls [][]string
	deps := herdrDeps{
		inJail: false,
		getenv: func(k string) string {
			switch k {
			case "XDG_CONFIG_HOME":
				return tmp
			case "TERM":
				return "xterm-256color"
			}
			return ""
		},
		lookPath: func(string) (string, error) { return "/usr/bin/herdr", nil },
		runCmd: func(_ context.Context, _ string, args ...string) ([]byte, []byte, error) {
			calls = append(calls, append([]string(nil), args...))
			if args[0] == "notification" {
				return []byte(`{"shown":true}`), nil, nil
			}
			return []byte(`[]`), nil, nil
		},
		readFile: os.ReadFile,
		now:      time.Now,
	}

	var out, errs bytes.Buffer
	rc := herdrMain(context.Background(), []string{"check", "--ring"}, deps, &out, &errs)
	if rc != 0 {
		t.Fatalf("rc = %d, stderr = %q", rc, errs.String())
	}
	got := out.String()
	for _, want := range []string{
		`rows = [["state_icon", "agent", "$yolo_req"]]`,
		`--remote-keybindings server`,
		`herdr cannot raise a terminal notification here; set [ui.toast] delivery = "herdr", or start herdr with TERM_PROGRAM set`,
		`ring: herdr accepted the test alert`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("check output missing %q:\n%s", want, got)
		}
	}
	wantRing := []string{"notification", "show", herdrTestAlertTitle, "--body", herdrTestAlertBody, "--sound", "request"}
	foundRing := false
	for _, c := range calls {
		if slices.Equal(c, wantRing) {
			foundRing = true
		}
	}
	if !foundRing {
		t.Errorf("expected ring call %q, got %q", wantRing, calls)
	}
}

func TestHerdrTerminalBackendDetection(t *testing.T) {
	for _, tc := range []struct {
		term, termProgram, kitty string
		want                     string
	}{
		{"xterm-ghostty", "", "", "OSC 9 (Ghostty)"},
		{"xterm-256color", "iTerm.app", "", "OSC 9 (iTerm2)"},
		{"xterm-256color", "WezTerm", "", "OSC 9 (WezTerm)"},
		{"xterm-kitty", "", "", "OSC 99 (kitty)"},
		{"xterm-256color", "", "42", "OSC 99 (kitty)"},
		{"xterm-256color", "", "", ""},
	} {
		if got := herdrTerminalBackend(tc.term, tc.termProgram, tc.kitty); got != tc.want {
			t.Errorf("herdrTerminalBackend(%q,%q,%q) = %q, want %q", tc.term, tc.termProgram, tc.kitty, got, tc.want)
		}
	}
}
