package check

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

func loadOfficialPacks(t *testing.T, names ...string) []*packload.Pack {
	t.Helper()
	emb := packload.Embedded()
	byName := map[string]*packload.Pack{}
	for _, p := range emb {
		byName[p.Name] = p
	}
	var out []*packload.Pack
	for _, n := range names {
		p, ok := byName[n]
		if !ok {
			t.Fatalf("official pack %q not found in packload.Embedded()", n)
		}
		out = append(out, p)
	}
	resolved, _ := packload.ResolveDestinations(out)
	return resolved
}

func writeFakeHerdr(t *testing.T, script string) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "herdr")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin
}

func TestHerdrProbeReportWithStandInBinary(t *testing.T) {
	resolved := loadOfficialPacks(t, "pi", "herdr")

	t.Run("current and no-op install reports PASS", func(t *testing.T) {
		fake := writeFakeHerdr(t, `
case "$1" in
  --version) echo "herdr 0.9.5" ;;
  integration)
    case "$2" in
      status) echo "pi: current (v9) ($HOME/.pi/agent/extensions/herdr-agent-state.ts)" ;;
      install) exit 0 ;;
    esac
    ;;
esac
`)
		var out bytes.Buffer
		o := &Options{
			Stdout:   &out,
			Getenv:   func(string) string { return "" },
			LookPath: func(name string) (string, bool) { return fake, name == "herdr" },
			Exec:     realExec,
		}
		r := newReporter(&out, false)
		o.herdrProbeReport(r, resolved)
		if r.failed != 0 || r.warned != 0 || r.passed != 1 {
			t.Fatalf("passed=%d warned=%d failed=%d\nout:\n%s", r.passed, r.warned, r.failed, out.String())
		}
		if !strings.Contains(out.String(), "pi integration is current") {
			t.Errorf("unexpected output:\n%s", out.String())
		}
	})

	t.Run("behind status reports WARN naming yolo update", func(t *testing.T) {
		fake := writeFakeHerdr(t, `
case "$1" in
  --version) echo "herdr 0.9.8" ;;
  integration)
    case "$2" in
      status) echo "pi: outdated (v9 < v12) ($HOME/.pi/agent/extensions/herdr-agent-state.ts)" ;;
      install) exit 0 ;;
    esac
    ;;
esac
`)
		var out bytes.Buffer
		o := &Options{
			Stdout:   &out,
			Getenv:   func(string) string { return "" },
			LookPath: func(name string) (string, bool) { return fake, name == "herdr" },
			Exec:     realExec,
		}
		r := newReporter(&out, false)
		o.herdrProbeReport(r, resolved)
		if r.failed != 0 || r.warned != 1 {
			t.Fatalf("passed=%d warned=%d failed=%d\nout:\n%s", r.passed, r.warned, r.failed, out.String())
		}
		if !strings.Contains(out.String(), "herdr 0.9.8 expects the pi integration at v12") || !strings.Contains(out.String(), "run yolo update") {
			t.Errorf("unexpected output:\n%s", out.String())
		}
	})

	t.Run("installer modifying scratch tree reports differs WARN", func(t *testing.T) {
		fake := writeFakeHerdr(t, `
case "$1" in
  --version) echo "herdr 0.9.8" ;;
  integration)
    case "$2" in
      status) echo "pi: current (v9) ($HOME/.pi/agent/extensions/herdr-agent-state.ts)" ;;
      install) echo "// modified" >> "$HOME/.pi/agent/extensions/herdr-agent-state.ts" ;;
    esac
    ;;
esac
`)
		var out bytes.Buffer
		o := &Options{
			Stdout:   &out,
			Getenv:   func(string) string { return "" },
			LookPath: func(name string) (string, bool) { return fake, name == "herdr" },
			Exec:     realExec,
		}
		r := newReporter(&out, false)
		o.herdrProbeReport(r, resolved)
		if r.failed != 0 || r.warned != 1 {
			t.Fatalf("passed=%d warned=%d failed=%d\nout:\n%s", r.passed, r.warned, r.failed, out.String())
		}
		if !strings.Contains(out.String(), "differs from herdr's") || !strings.Contains(out.String(), "This is a yolo bug") {
			t.Errorf("unexpected output:\n%s", out.String())
		}
	})

	t.Run("timeout or missing binary reports inconclusive without failing", func(t *testing.T) {
		var out bytes.Buffer
		o := &Options{
			Stdout:   &out,
			Getenv:   func(string) string { return "" },
			LookPath: func(string) (string, bool) { return "", false },
		}
		r := newReporter(&out, false)
		o.herdrProbeReport(r, resolved)
		if r.failed != 0 || r.warned != 1 || !strings.Contains(out.String(), "inconclusive") {
			t.Fatalf("missing binary: passed=%d warned=%d failed=%d\nout:\n%s", r.passed, r.warned, r.failed, out.String())
		}

		out.Reset()
		o2 := &Options{
			Stdout:   &out,
			Getenv:   func(string) string { return "" },
			LookPath: func(name string) (string, bool) { return "/bin/herdr", name == "herdr" },
			Exec: func(argv []string, _ string, _ []string, _ time.Duration) ExecResult {
				if len(argv) > 1 && argv[1] == "--version" {
					return ExecResult{Ran: true, RC: 0, Stdout: "herdr 0.9.5\n"}
				}
				return ExecResult{Ran: true, Timeout: true}
			},
		}
		r2 := newReporter(&out, false)
		o2.herdrProbeReport(r2, resolved)
		if r2.failed != 0 || r2.warned != 1 || !strings.Contains(out.String(), "timed out") {
			t.Fatalf("timeout: passed=%d warned=%d failed=%d\nout:\n%s", r2.passed, r2.warned, r2.failed, out.String())
		}
	})

	t.Run("inside a jail names the host", func(t *testing.T) {
		var out bytes.Buffer
		o := &Options{
			Stdout: &out,
			Getenv: func(k string) string {
				if k == "YOLO_VERSION" {
					return "0.21.0"
				}
				return ""
			},
		}
		r := newReporter(&out, false)
		o.herdrProbeReport(r, resolved)
		if r.failed != 0 || r.warned != 1 || !strings.Contains(out.String(), "on the host") {
			t.Fatalf("in-jail: passed=%d warned=%d failed=%d\nout:\n%s", r.passed, r.warned, r.failed, out.String())
		}
	})

	t.Run("herdr selected without pi reports nothing rendered", func(t *testing.T) {
		herdrOnly := loadOfficialPacks(t, "herdr")
		var out bytes.Buffer
		o := &Options{
			Stdout: &out,
			Getenv: func(string) string { return "" },
		}
		r := newReporter(&out, false)
		o.herdrProbeReport(r, herdrOnly)
		if r.failed != 0 || r.warned != 0 || r.passed != 1 || !strings.Contains(out.String(), "no covered agent pack") {
			t.Fatalf("herdr-only: passed=%d warned=%d failed=%d\nout:\n%s", r.passed, r.warned, r.failed, out.String())
		}
	})
}
