package check

import (
	"bytes"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/configdoc"
	"github.com/mschulkind-oss/yolo-jail/internal/testconfig"
)

func TestFinishConfigCheckSummary(t *testing.T) {
	t.Run("all passed with color", func(t *testing.T) {
		var out, errw bytes.Buffer
		r := newReporter(&out, true)
		r.passed = 3
		rc := finishConfigCheck(Options{Stdout: &out, Stderr: &errw}, r)
		if rc != 0 {
			t.Fatalf("rc = %d, want 0", rc)
		}
		got := out.String()
		if !strings.Contains(got, ansiGreen+"3 passed"+ansiReset) {
			t.Errorf("expected green '3 passed' in summary:\n%q", got)
		}
		if strings.Contains(got, "0 failed") || strings.Contains(got, ansiRed) {
			t.Errorf("summary must not contain '0 failed' or red ANSI:\n%q", got)
		}
	})

	t.Run("all passed with warnings and skipped", func(t *testing.T) {
		var out, errw bytes.Buffer
		r := newReporter(&out, true)
		r.passed = 2
		r.warned = 1
		r.skipped = 4
		rc := finishConfigCheck(Options{Stdout: &out, Stderr: &errw}, r)
		if rc != 0 {
			t.Fatalf("rc = %d, want 0", rc)
		}
		got := out.String()
		want := ansiGreen + "2 passed" + ansiReset + ", " +
			ansiYellow + "1 warnings" + ansiReset + ", " +
			ansiDimBadge + "4 pack checks skipped" + ansiReset
		if !strings.Contains(got, want) {
			t.Errorf("summary = %q, want substring %q", got, want)
		}
		if strings.Contains(got, "0 failed") {
			t.Errorf("summary must not contain '0 failed':\n%q", got)
		}
	})

	t.Run("zero passed and zero failed", func(t *testing.T) {
		var out, errw bytes.Buffer
		r := newReporter(&out, true)
		rc := finishConfigCheck(Options{Stdout: &out, Stderr: &errw}, r)
		if rc != 0 {
			t.Fatalf("rc = %d, want 0", rc)
		}
		got := out.String()
		if !strings.Contains(got, ansiGreen+"0 passed"+ansiReset) {
			t.Errorf("expected green '0 passed' in summary:\n%q", got)
		}
		if strings.Contains(got, "0 failed") || strings.Contains(got, ansiRed) {
			t.Errorf("summary must not contain '0 failed' or red ANSI:\n%q", got)
		}
	})

	t.Run("passed and failed", func(t *testing.T) {
		var out, errw bytes.Buffer
		r := newReporter(&out, true)
		r.passed = 2
		r.failed = 1
		r.warned = 1
		rc := finishConfigCheck(Options{Stdout: &out, Stderr: &errw}, r)
		if rc != 1 {
			t.Fatalf("rc = %d, want 1", rc)
		}
		got := out.String()
		want := ansiGreen + "2 passed" + ansiReset + ", " +
			ansiRed + "1 failed" + ansiReset + ", " +
			ansiYellow + "1 warnings" + ansiReset
		if !strings.Contains(got, want) {
			t.Errorf("summary = %q, want substring %q", got, want)
		}
	})

	t.Run("zero passed and failed", func(t *testing.T) {
		var out, errw bytes.Buffer
		r := newReporter(&out, true)
		r.failed = 2
		rc := finishConfigCheck(Options{Stdout: &out, Stderr: &errw}, r)
		if rc != 1 {
			t.Fatalf("rc = %d, want 1", rc)
		}
		got := out.String()
		if !strings.Contains(got, ansiRed+"2 failed"+ansiReset) {
			t.Errorf("expected red '2 failed' in summary:\n%q", got)
		}
		if strings.Contains(got, "0 passed") {
			t.Errorf("summary must not contain '0 passed' when r.passed == 0 and r.failed > 0:\n%q", got)
		}
	})
}

func TestConfigCheckSummaryColor(t *testing.T) {
	workspace := testconfig.WorkspaceFormat(t, configdoc.TOML, "[machine.resources]\ncpus = 2\n")
	user := testconfig.UserFormat(t, configdoc.TOML, "")
	t.Setenv("HOME", user.Root)
	t.Setenv("NO_COLOR", "")

	var out, errw bytes.Buffer
	rc := ConfigCheck(Options{
		Workspace:   workspace.Root,
		Stdout:      &out,
		Stderr:      &errw,
		Color:       true,
		IsTTYStdout: func() bool { return true },
		Getenv:      func(key string) string { return "" },
	})
	if rc != 0 {
		t.Fatalf("valid ConfigCheck rc=%d:\n%s\n%s", rc, out.String(), errw.String())
	}
	got := out.String()
	if !strings.Contains(got, ansiGreen+"3 passed"+ansiReset) {
		t.Errorf("clean ConfigCheck expected green '3 passed':\n%q", got)
	}
	if strings.Contains(got, "0 failed") {
		t.Errorf("clean ConfigCheck must not print '0 failed':\n%q", got)
	}

	badWorkspace := testconfig.WorkspaceFormat(t, configdoc.TOML, "unknown_config_key = true\n")
	out.Reset()
	errw.Reset()
	rc = ConfigCheck(Options{
		Workspace:   badWorkspace.Root,
		Stdout:      &out,
		Stderr:      &errw,
		Color:       true,
		IsTTYStdout: func() bool { return true },
		Getenv:      func(key string) string { return "" },
	})
	if rc != 1 {
		t.Fatalf("invalid ConfigCheck rc=%d, want 1:\n%s", rc, out.String())
	}
	got = out.String()
	if !strings.Contains(got, ansiRed+"1 failed"+ansiReset) {
		t.Errorf("failing ConfigCheck expected red '1 failed':\n%q", got)
	}
}
