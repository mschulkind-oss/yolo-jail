package check

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/configdoc"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
	"github.com/mschulkind-oss/yolo-jail/internal/testconfig"
)

func TestConfigCheckAcknowledgesWarningsInMergedConfigAndSummary(t *testing.T) {
	ws := testconfig.WorkspaceFormat(t, configdoc.TOML, "")
	user := testconfig.UserFormat(t, configdoc.TOML, "packs = [\"git\", \"github\", \"claude\", \"bedrock\"]\n")
	fragmentPath := filepath.Join(filepath.Dir(user.Path), "config.d", "work.toml")
	if err := os.MkdirAll(filepath.Dir(fragmentPath), 0o700); err != nil {
		t.Fatal(err)
	}
	fragment := "[active_provider]\ndefault = \"bedrock\"\n\n" +
		"[providers.bedrock.models.\"global.anthropic.claude-haiku-5-5\"]\n" +
		"name = \"Haiku 5.5\"\ncontext = 1000000\n"
	if err := os.WriteFile(fragmentPath, []byte(fragment), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", user.Root)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("YOLO_VERSION", "")
	t.Setenv("YOLO_WORKSPACE", "")
	t.Setenv("YOLO_HOST_DIR", "")
	loopholes.ResetPackModules()
	t.Cleanup(loopholes.ResetPackModules)

	var out, errw bytes.Buffer
	rc := ConfigCheck(Options{
		Workspace:   ws.Root,
		Getenv:      os.Getenv,
		Stdout:      &out,
		Stderr:      &errw,
		IsTTYStdout: func() bool { return false },
	})
	if rc != 0 {
		t.Fatalf("ConfigCheck rc=%d, want 0\nstdout:\n%s\nstderr:\n%s", rc, out.String(), errw.String())
	}
	got := out.String()
	if !strings.Contains(got, "[WARN]") || !strings.Contains(got, "claude-haiku-5-5") {
		t.Fatalf("expected [WARN] for priceless model, got:\n%s", got)
	}
	if strings.Contains(got, "[PASS] Merged config is semantically valid\n") {
		t.Fatalf("unqualified passing verdict emitted despite warnings:\n%s", got)
	}
	if !strings.Contains(got, "[PASS] Merged config is semantically valid (with 1 warning)") {
		t.Fatalf("expected warning-qualified verdict, got:\n%s", got)
	}
	if !strings.Contains(got, "1 warnings") {
		t.Fatalf("expected warning count in summary, got:\n%s", got)
	}
}

func TestConfigCheckCleanConfigEmitsUnqualifiedValidVerdict(t *testing.T) {
	ws := testconfig.WorkspaceFormat(t, configdoc.TOML, "[machine.resources]\ncpus = 2\n")
	user := testconfig.UserFormat(t, configdoc.TOML, "")
	t.Setenv("HOME", user.Root)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("YOLO_VERSION", "")
	t.Setenv("YOLO_WORKSPACE", "")
	t.Setenv("YOLO_HOST_DIR", "")

	var out, errw bytes.Buffer
	rc := ConfigCheck(Options{
		Workspace:   ws.Root,
		Getenv:      os.Getenv,
		Stdout:      &out,
		Stderr:      &errw,
		IsTTYStdout: func() bool { return false },
	})
	if rc != 0 {
		t.Fatalf("ConfigCheck rc=%d, want 0\nstdout:\n%s\nstderr:\n%s", rc, out.String(), errw.String())
	}
	got := out.String()
	if !strings.Contains(got, "[PASS] Merged config is semantically valid\n") {
		t.Fatalf("expected unqualified passing verdict on clean config, got:\n%s", got)
	}
	if strings.Contains(got, "warnings") {
		t.Fatalf("unexpected warnings in clean config summary:\n%s", got)
	}
}
