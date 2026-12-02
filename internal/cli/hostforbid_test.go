package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

func TestForbidHostRefusesHostMainAndApplyHostSelf(t *testing.T) {
	home := t.TempDir()
	ws := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	t.Setenv("YOLO_VERSION", "")
	t.Chdir(ws)

	cfgDir := filepath.Join(home, ".config", "yolo-jail")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "config.toml"), []byte("forbid_host = true\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// `yolo host -- true` refuses naming forbid_host.
	var out, errw bytes.Buffer
	rc := hostMain([]string{"--", "true"}, &out, &errw, false, nil)
	if rc != 1 {
		t.Fatalf("hostMain(-- true) rc = %d, want 1; err = %s", rc, errw.String())
	}
	if !strings.Contains(errw.String(), "forbid_host = true") {
		t.Errorf("expected refusal naming forbid_host = true, got: %s", errw.String())
	}
	if !strings.Contains(errw.String(), "yolo config set forbid_host false --user") {
		t.Errorf("expected next-step command in refusal, got: %s", errw.String())
	}

	// `yolo host --help` is still allowed.
	out.Reset()
	errw.Reset()
	if rc := hostMain([]string{"--help"}, &out, &errw, false, nil); rc != 0 {
		t.Fatalf("hostMain(--help) rc = %d, want 0; err = %s", rc, errw.String())
	}

	// `yolo apply --setup host-self` also refuses.
	out.Reset()
	errw.Reset()
	rc = applyMain([]string{"--setup", "host-self"}, &out, &errw, false, nil)
	if rc != 1 {
		t.Fatalf("applyMain(--setup host-self) rc = %d, want 1; err = %s", rc, errw.String())
	}
	if !strings.Contains(errw.String(), "forbid_host = true") {
		t.Errorf("expected apply refusal naming forbid_host = true, got: %s", errw.String())
	}
}

func TestAppendHostRunAuditLog(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))

	fixed := time.Date(2026, 12, 2, 15, 4, 5, 0, time.UTC)
	prevNow := hostRunsAuditNow
	hostRunsAuditNow = func() time.Time { return fixed }
	t.Cleanup(func() { hostRunsAuditNow = prevNow })

	var errw bytes.Buffer
	appendHostRunAuditLog("/tmp/ws", "host-self", []string{"claude", "--version"}, &errw)
	if errw.Len() != 0 {
		t.Fatalf("unexpected stderr: %s", errw.String())
	}

	data, err := os.ReadFile(paths.HostRunsLogPath())
	if err != nil {
		t.Fatalf("read audit log: %v", err)
	}
	line := string(data)
	for _, want := range []string{
		"2026-12-02T15:04:05Z",
		"workspace=/tmp/ws",
		"setup=host-self",
		"argv=claude --version",
	} {
		if !strings.Contains(line, want) {
			t.Errorf("audit log %q missing %q", line, want)
		}
	}
}
