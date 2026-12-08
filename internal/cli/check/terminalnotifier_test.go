package check

import (
	"bytes"
	"os"
	"strings"
	"testing"
	"time"
)

func TestCheckDarwinTerminalNotifierWarningRow(t *testing.T) {
	t.Setenv("YOLO_VERSION", "")
	os.Unsetenv("YOLO_VERSION")

	for _, tc := range []struct {
		name         string
		isMacOS      bool
		brokeredPack bool
		hasTN        bool
		tnVersion    string
		wantWarn     bool
	}{
		{
			name:         "darwin-brokered-missing-tn",
			isMacOS:      true,
			brokeredPack: true,
			hasTN:        false,
			wantWarn:     true,
		},
		{
			name:         "darwin-brokered-old-tn-2x",
			isMacOS:      true,
			brokeredPack: true,
			hasTN:        true,
			tnVersion:    "2.0.0\n",
			wantWarn:     true,
		},
		{
			name:         "darwin-brokered-tn-3x-present",
			isMacOS:      true,
			brokeredPack: true,
			hasTN:        true,
			tnVersion:    "3.1.0\n",
			wantWarn:     false,
		},
		{
			name:         "darwin-no-brokered-pack",
			isMacOS:      true,
			brokeredPack: false,
			hasTN:        false,
			wantWarn:     false,
		},
		{
			name:         "linux-brokered-missing-tn",
			isMacOS:      false,
			brokeredPack: true,
			hasTN:        false,
			wantWarn:     false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			moduleRoot := isolatedModuleDir(t)
			if tc.brokeredPack {
				writeLoopholeManifest(t, moduleRoot, "acme-broker",
					`"name":"acme-broker","description":"d","transport":"none",`+
						`"brokered":{"source":"acme","remote_host":"acme.example"},`+
						`"host_daemon":{"publishes":"socket","cmd":["/bin/true","{socket}","{repository_scope}"]}`)
			} else {
				writeLoopholeManifest(t, moduleRoot, "plain-tool",
					`"name":"plain-tool","description":"d","transport":"none"`)
			}

			var buf bytes.Buffer
			r := newReporter(&buf, false)
			o := &Options{
				Workspace: t.TempDir(),
				IsMacOS:   tc.isMacOS,
				Getenv:    func(string) string { return "" },
				LookPath: func(name string) (string, bool) {
					if name == "terminal-notifier" && tc.hasTN {
						return "/opt/homebrew/bin/terminal-notifier", true
					}
					return "", false
				},
				Exec: func(argv []string, _ string, _ []string, _ time.Duration) ExecResult {
					if len(argv) >= 2 && argv[0] == "/opt/homebrew/bin/terminal-notifier" && argv[1] == "-version" {
						return ExecResult{Ran: true, RC: 0, Stdout: tc.tnVersion}
					}
					return ExecResult{Ran: true, RC: 0}
				},
			}
			fillDefaults(o)
			o.checkLoopholes(r)
			out := buf.String()

			hasRow := strings.Contains(out, "terminal-notifier")
			if tc.wantWarn {
				if !hasRow {
					t.Fatalf("expected terminal-notifier warning row, got:\n%s", out)
				}
				for _, want := range []string{
					"brew install terminal-notifier",
					"Intel",
					"macOS < 14",
					"full Xcode",
					"yolo approve",
				} {
					if !strings.Contains(out, want) {
						t.Errorf("warning row missing %q:\n%s", want, out)
					}
				}
			} else if hasRow {
				t.Fatalf("expected no terminal-notifier row, got:\n%s", out)
			}
		})
	}
}
