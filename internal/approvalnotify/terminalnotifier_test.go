package approvalnotify

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
)

type fakeTNConfig struct {
	version     string
	versionRC   int
	outcomes    []fakeTNOutcome
	logFile     string
	counterFile string
	readyFIFO   string
	removeLog   string
	bundleID    string // if non-empty, places binary inside Foo.app/Contents/MacOS/terminal-notifier with Info.plist
}

type fakeTNOutcome struct {
	stdout string
	rc     int
	wait   bool // block until signal if true
}

func writeFakeTerminalNotifier(t *testing.T, cfg fakeTNConfig) string {
	t.Helper()
	dir := t.TempDir()
	binPath := filepath.Join(dir, "terminal-notifier")
	if cfg.bundleID != "" {
		appContents := filepath.Join(dir, "FakeNotifier.app", "Contents")
		macosDir := filepath.Join(appContents, "MacOS")
		if err := os.MkdirAll(macosDir, 0o755); err != nil {
			t.Fatal(err)
		}
		plist := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>%s</string>
</dict></plist>
`, cfg.bundleID)
		if err := os.WriteFile(filepath.Join(appContents, "Info.plist"), []byte(plist), 0o644); err != nil {
			t.Fatal(err)
		}
		binPath = filepath.Join(macosDir, "terminal-notifier")
	}

	if cfg.logFile == "" {
		cfg.logFile = filepath.Join(dir, "invocations.log")
	}
	if cfg.counterFile == "" {
		cfg.counterFile = filepath.Join(dir, "count")
	}
	if cfg.removeLog == "" {
		cfg.removeLog = filepath.Join(dir, "remove.log")
	}

	var cases strings.Builder
	for i, o := range cfg.outcomes {
		cases.WriteString(fmt.Sprintf("  %d)\n", i+1))
		if o.wait {
			if cfg.readyFIFO != "" {
				cases.WriteString(fmt.Sprintf("    trap 'exit 0' INT TERM\n    printf 'ready\\n' > %q\n    while :; do sleep 1; done\n", cfg.readyFIFO))
			} else {
				cases.WriteString("    trap 'exit 0' INT TERM\n    while :; do sleep 1; done\n")
			}
		} else {
			if o.stdout != "" {
				cases.WriteString(fmt.Sprintf("    printf '%%s\\n' %q\n", o.stdout))
			}
			cases.WriteString(fmt.Sprintf("    exit %d\n", o.rc))
		}
		cases.WriteString("    ;;\n")
	}

	script := fmt.Sprintf(`#!/bin/sh
if [ "$1" = "-version" ]; then
  printf '%%s\n' %q
  exit %d
fi
if [ "$1" = "-remove" ]; then
  printf '%%s\n' "$2" >> %q
  exit 0
fi
count=0
if [ -f %q ]; then
  count=$(cat %q)
fi
count=$((count + 1))
printf '%%s' "$count" > %q
{
  printf 'CALL %%s:' "$count"
  for a in "$@"; do
    printf ' [%%s]' "$a"
  done
  printf '\n'
} >> %q
case "$count" in
%s  *)
    exit 0
    ;;
esac
`, cfg.version, cfg.versionRC, cfg.removeLog, cfg.counterFile, cfg.counterFile, cfg.counterFile, cfg.logFile, cases.String())

	if err := os.WriteFile(binPath, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return binPath
}

func darwinTestEvent(t *testing.T) brokerstore.EventView {
	t.Helper()
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	return brokerstore.EventView{
		Schema: 1,
		Event:  "request-filed",
		Request: &brokerstore.RequestView{
			Schema:      1,
			ID:          "r-0123456789abcdef0123456789abcdef",
			State:       "pending",
			Workspace:   "/workspace/app",
			Set:         "read-write",
			Headline:    "write to PR o/r#32",
			Description: "write to PR o/r#32\npost comment",
			Expires:     now.Add(time.Hour),
		},
	}
}

func TestDarwinEntryDispatchesAndRefusesInJail(t *testing.T) {
	binPath := writeFakeTerminalNotifier(t, fakeTNConfig{
		version:  "3.1.0",
		outcomes: []fakeTNOutcome{{stdout: "@CLOSED", rc: 0}},
	})
	dir := t.TempDir()
	yoloStub := filepath.Join(dir, "yolo")
	decidedFile := filepath.Join(dir, "decided")
	stubScript := fmt.Sprintf("#!/bin/sh\nprintf '%%s\\n' \"$*\" > %q\n", decidedFile)
	if err := os.WriteFile(yoloStub, []byte(stubScript), 0o755); err != nil {
		t.Fatal(err)
	}

	ev := darwinTestEvent(t)
	data, _ := json.Marshal(ev)

	t.Setenv("PATH", filepath.Dir(binPath)+":"+os.Getenv("PATH"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(dir, "xdg-data"))

	var stderr bytes.Buffer
	dialed := false
	rc := entry(nil, bytes.NewReader(data), &stderr, func(k string) string {
		if k == "YOLO_BIN" {
			return yoloStub
		}
		return ""
	}, "darwin", false, func(context.Context, string) (Bus, error) {
		dialed = true
		return nil, nil
	})
	if rc != 0 || dialed {
		t.Fatalf("rc=%d dialed=%v stderr=%s", rc, dialed, stderr.String())
	}
	gotDecide, err := os.ReadFile(decidedFile)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(gotDecide)) != "approve "+ev.Request.ID+" --deny" {
		t.Fatalf("decided=%q", string(gotDecide))
	}

	// Refuses in-jail execution on darwin.
	stderr.Reset()
	rc = entry(nil, bytes.NewReader(data), &stderr, func(k string) string {
		if k == "YOLO_BIN" {
			return yoloStub
		}
		return ""
	}, "darwin", true, nil)
	if rc == 0 || !strings.Contains(stderr.String(), "not a jail") {
		t.Fatalf("in-jail darwin should fail: rc=%d stderr=%s", rc, stderr.String())
	}
}

func TestDarwinActionClicksAndFlags(t *testing.T) {
	ev := darwinTestEvent(t)
	now := ev.Request.Expires.Add(-time.Hour)

	for _, tc := range []struct {
		name     string
		output   string
		wantArgs []string
	}{
		{"once", "Allow once: this request only", []string{"approve", ev.Request.ID}},
		{"15m", "Allow 15 min: whole read-write set", []string{"approve", ev.Request.ID, "--for", "15m"}},
		{"deny", "Deny", []string{"approve", ev.Request.ID, "--deny"}},
		{"closed", "@CLOSED", []string{"approve", ev.Request.ID, "--deny"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logFile := filepath.Join(t.TempDir(), "invocations.log")
			binPath := writeFakeTerminalNotifier(t, fakeTNConfig{
				version:  "3.1.0",
				logFile:  logFile,
				outcomes: []fakeTNOutcome{{stdout: tc.output, rc: 0}},
			})
			var lookCalls atomic.Int32
			var gotArgs []string
			err := RunDarwin(context.Background(), ev, DarwinDependencies{
				Bin:       "/fake/yolo",
				BrokerDir: t.TempDir(),
				LookPath: func(name string) (string, error) {
					if name != "terminal-notifier" {
						t.Fatalf("unexpected LookPath(%q)", name)
					}
					lookCalls.Add(1)
					return binPath, nil
				},
				Decide: func(_ context.Context, _ string, args []string) (int, string, error) {
					gotArgs = append([]string(nil), args...)
					return 0, "", nil
				},
				Now: func() time.Time { return now },
			})
			if err != nil {
				t.Fatalf("RunDarwin: %v", err)
			}
			if lookCalls.Load() != 1 {
				t.Fatalf("LookPath called %d times, want 1", lookCalls.Load())
			}
			if !reflect.DeepEqual(gotArgs, tc.wantArgs) {
				t.Fatalf("Decide args = %v, want %v", gotArgs, tc.wantArgs)
			}
			inv, err := os.ReadFile(logFile)
			if err != nil {
				t.Fatal(err)
			}
			line := string(inv)
			if strings.Contains(line, "[-timeout]") {
				t.Fatalf("must not pass -timeout: %s", line)
			}
			for _, wantAction := range []string{
				"[-action] [Allow once: this request only]",
				"[-action] [Allow 15 min: whole read-write set]",
				"[-action] [Deny]",
			} {
				if !strings.Contains(line, wantAction) {
					t.Fatalf("missing %s in %s", wantAction, line)
				}
			}
		})
	}
}

func TestDarwinTimeoutAndUnexpectedOutcomeReshowOnceThenFallback(t *testing.T) {
	ev := darwinTestEvent(t)
	now := ev.Request.Expires.Add(-time.Hour)

	for _, tc := range []struct {
		name     string
		outcomes []fakeTNOutcome
	}{
		{
			name: "timeout-twice-falls-back",
			outcomes: []fakeTNOutcome{
				{stdout: "@TIMEOUT", rc: 6},
				{stdout: "@TIMEOUT", rc: 6},
			},
		},
		{
			name: "unexpected-output-twice-falls-back",
			outcomes: []fakeTNOutcome{
				{stdout: "@CONTENTCLICKED", rc: 0},
				{stdout: "unexpected", rc: 0},
			},
		},
		{
			name: "non-3-4-empty-exit-twice-falls-back",
			outcomes: []fakeTNOutcome{
				{stdout: "", rc: 1},
				{stdout: "", rc: 2},
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logFile := filepath.Join(t.TempDir(), "invocations.log")
			binPath := writeFakeTerminalNotifier(t, fakeTNConfig{
				version:  "3.0.0",
				logFile:  logFile,
				outcomes: tc.outcomes,
			})
			decideCalled := false
			err := RunDarwin(context.Background(), ev, DarwinDependencies{
				Bin:       "/fake/yolo",
				BrokerDir: t.TempDir(),
				LookPath:  func(string) (string, error) { return binPath, nil },
				Decide: func(context.Context, string, []string) (int, string, error) {
					decideCalled = true
					return 0, "", nil
				},
				Now: func() time.Time { return now },
			})
			if err != nil {
				t.Fatalf("expected clean fallback, got err: %v", err)
			}
			if decideCalled {
				t.Fatal("Decide must never be called on timeout/unexpected/empty-exit fallback")
			}
			inv, err := os.ReadFile(logFile)
			if err != nil {
				t.Fatal(err)
			}
			calls := strings.Count(string(inv), "CALL ")
			if calls != 2 {
				t.Fatalf("expected 2 calls (initial + 1 re-show), got %d:\n%s", calls, string(inv))
			}
		})
	}

	t.Run("timeout-then-allow-on-reshow", func(t *testing.T) {
		binPath := writeFakeTerminalNotifier(t, fakeTNConfig{
			version: "3.1.0",
			outcomes: []fakeTNOutcome{
				{stdout: "@TIMEOUT", rc: 6},
				{stdout: "Allow once: this request only", rc: 0},
			},
		})
		var gotArgs []string
		err := RunDarwin(context.Background(), ev, DarwinDependencies{
			Bin:       "/fake/yolo",
			BrokerDir: t.TempDir(),
			LookPath:  func(string) (string, error) { return binPath, nil },
			Decide: func(_ context.Context, _ string, args []string) (int, string, error) {
				gotArgs = append([]string(nil), args...)
				return 0, "", nil
			},
			Now: func() time.Time { return now },
		})
		if err != nil {
			t.Fatalf("RunDarwin: %v", err)
		}
		if !reflect.DeepEqual(gotArgs, []string{"approve", ev.Request.ID}) {
			t.Fatalf("Decide args = %v", gotArgs)
		}
	})
}

func TestDarwinExit3And4FallbackCleanly(t *testing.T) {
	ev := darwinTestEvent(t)
	now := ev.Request.Expires.Add(-time.Hour)

	for _, code := range []int{3, 4} {
		t.Run(fmt.Sprintf("exit-%d", code), func(t *testing.T) {
			logFile := filepath.Join(t.TempDir(), "invocations.log")
			brokerDir := t.TempDir()
			binPath := writeFakeTerminalNotifier(t, fakeTNConfig{
				version:  "3.1.0",
				logFile:  logFile,
				outcomes: []fakeTNOutcome{{stdout: "", rc: code}},
			})
			decideCalled := false
			err := RunDarwin(context.Background(), ev, DarwinDependencies{
				Bin:       "/fake/yolo",
				BrokerDir: brokerDir,
				LookPath:  func(string) (string, error) { return binPath, nil },
				Decide: func(context.Context, string, []string) (int, string, error) {
					decideCalled = true
					return 0, "", nil
				},
				Now: func() time.Time { return now },
			})
			if err != nil {
				t.Fatalf("exit %d should fall back cleanly, got: %v", code, err)
			}
			if decideCalled {
				t.Fatalf("exit %d must not call Decide", code)
			}
			inv, _ := os.ReadFile(logFile)
			if calls := strings.Count(string(inv), "CALL "); calls != 1 {
				t.Fatalf("exit %d must not re-show, got %d calls", code, calls)
			}
			entries, _ := os.ReadDir(brokerDir)
			if len(entries) != 0 {
				t.Fatalf("exit %d must not persist alerts marker, got %v", code, entries)
			}
		})
	}
}

func TestDarwinVersionBelow3TreatedAsAbsent(t *testing.T) {
	ev := darwinTestEvent(t)
	now := ev.Request.Expires.Add(-time.Hour)

	for _, ver := range []string{"2.0.0", "2.1.0", "1.8.0", "garbage"} {
		t.Run(ver, func(t *testing.T) {
			logFile := filepath.Join(t.TempDir(), "invocations.log")
			binPath := writeFakeTerminalNotifier(t, fakeTNConfig{
				version:  ver,
				logFile:  logFile,
				outcomes: []fakeTNOutcome{{stdout: "Allow once: this request only", rc: 0}},
			})
			err := RunDarwin(context.Background(), ev, DarwinDependencies{
				Bin:       "/fake/yolo",
				BrokerDir: t.TempDir(),
				LookPath:  func(string) (string, error) { return binPath, nil },
				Now:       func() time.Time { return now },
			})
			if err == nil || !strings.Contains(err.Error(), "terminal-notifier >= 3.0 not found") {
				t.Fatalf("expected absent error for version %q, got: %v", ver, err)
			}
			if _, statErr := os.Stat(logFile); !os.IsNotExist(statErr) {
				t.Fatalf("version %q must not invoke notification post", ver)
			}
		})
	}
}

func TestDarwinOneTimeAlertsMarkerKeyedByBundleID(t *testing.T) {
	ev := darwinTestEvent(t)
	now := ev.Request.Expires.Add(-time.Hour)
	brokerDir := t.TempDir()

	// Notifier A (default bundle ID): 1st call shows hint, 2nd call omits hint.
	logA := filepath.Join(t.TempDir(), "invA.log")
	binA := writeFakeTerminalNotifier(t, fakeTNConfig{
		version: "3.1.0",
		logFile: logA,
		outcomes: []fakeTNOutcome{
			{stdout: "Deny", rc: 0},
			{stdout: "Deny", rc: 0},
		},
	})
	depsA := DarwinDependencies{
		Bin:       "/fake/yolo",
		BrokerDir: brokerDir,
		LookPath:  func(string) (string, error) { return binA, nil },
		Decide:    func(context.Context, string, []string) (int, string, error) { return 0, "", nil },
		Now:       func() time.Time { return now },
	}
	if err := RunDarwin(context.Background(), ev, depsA); err != nil {
		t.Fatal(err)
	}
	if err := RunDarwin(context.Background(), ev, depsA); err != nil {
		t.Fatal(err)
	}
	invA, _ := os.ReadFile(logA)
	blocksA := strings.Split(strings.TrimSpace(string(invA)), "CALL ")
	if len(blocksA) != 3 { // leading empty + 2 calls
		t.Fatalf("expected 2 calls for A, got %d:\n%s", len(blocksA)-1, string(invA))
	}
	if !strings.Contains(blocksA[1], alertsHintLine) {
		t.Fatalf("first call for A missing alerts hint: %s", blocksA[1])
	}
	if strings.Contains(blocksA[2], alertsHintLine) {
		t.Fatalf("second call for A must not include alerts hint: %s", blocksA[2])
	}

	// Notifier B (distinct bundle ID in Info.plist): 1st call shows hint again!
	logB := filepath.Join(t.TempDir(), "invB.log")
	binB := writeFakeTerminalNotifier(t, fakeTNConfig{
		version:  "3.1.0",
		logFile:  logB,
		bundleID: "dev.yolo-jail.helper-app",
		outcomes: []fakeTNOutcome{{stdout: "Deny", rc: 0}},
	})
	depsB := DarwinDependencies{
		Bin:       "/fake/yolo",
		BrokerDir: brokerDir,
		LookPath:  func(string) (string, error) { return binB, nil },
		Decide:    func(context.Context, string, []string) (int, string, error) { return 0, "", nil },
		Now:       func() time.Time { return now },
	}
	if err := RunDarwin(context.Background(), ev, depsB); err != nil {
		t.Fatal(err)
	}
	invB, _ := os.ReadFile(logB)
	if !strings.Contains(string(invB), alertsHintLine) {
		t.Fatalf("first call for distinct bundle ID B must include alerts hint: %s", string(invB))
	}

	entries, err := os.ReadDir(brokerDir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	slices.Sort(names)
	if len(names) != 2 {
		t.Fatalf("expected 2 bundle-keyed markers in %s, got %v", brokerDir, names)
	}
}

func TestDarwinCancelWithdrawsNotification(t *testing.T) {
	ev := darwinTestEvent(t)
	now := ev.Request.Expires.Add(-time.Hour)
	dir := t.TempDir()
	readyFIFO := filepath.Join(dir, "ready")
	if err := syscall.Mkfifo(readyFIFO, 0o600); err != nil {
		t.Fatal(err)
	}
	removeLog := filepath.Join(dir, "remove.log")
	binPath := writeFakeTerminalNotifier(t, fakeTNConfig{
		version:   "3.1.0",
		readyFIFO: readyFIFO,
		removeLog: removeLog,
		outcomes:  []fakeTNOutcome{{wait: true}},
	})

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- RunDarwin(ctx, ev, DarwinDependencies{
			Bin:       "/fake/yolo",
			BrokerDir: t.TempDir(),
			LookPath:  func(string) (string, error) { return binPath, nil },
			Now:       func() time.Time { return now },
		})
	}()

	r, err := os.Open(readyFIFO)
	if err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(r).ReadString('\n')
	r.Close()
	if err != nil || strings.TrimSpace(line) != "ready" {
		t.Fatalf("notifier not ready: %q %v", line, err)
	}
	cancel()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("cancelled RunDarwin returned err: %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("RunDarwin did not return after cancellation")
	}

	removed, err := os.ReadFile(removeLog)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(removed)) != ev.Request.ID {
		t.Fatalf("expected -remove %s, got %q", ev.Request.ID, string(removed))
	}
}
