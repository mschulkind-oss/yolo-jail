package entrypoint

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/jailtrace"
)

const darwinTestTraceparent = "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01"

func TestDarwinBootstrapReadsTraceContextFromSessionEnvFileOnly(t *testing.T) {
	t.Run("session env file opens streaming trace after darwin_home_layout alongside boot-perf.log", func(t *testing.T) {
		ws := t.TempDir()
		home := t.TempDir()
		sidecar := filepath.Join(ws, ".yolo", "home")
		envFile := filepath.Join(t.TempDir(), "session.env")
		if err := os.WriteFile(envFile, []byte("export "+jailtrace.Env+"='"+darwinTestTraceparent+"'\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		e := DarwinEnvFrom(map[string]string{
			"YOLO_DARWIN_WORKSPACE":    ws,
			"YOLO_DARWIN_HOME_SIDECAR": sidecar,
			DarwinSessionEnvFileEnv:    envFile,
			"YOLO_GIT_NAME":            "Test",
			"YOLO_GIT_EMAIL":           "test@example.com",
		}, home)

		_ = RunDarwinBootstrap(e, DarwinBootstrapOptions{Version: "0.12.0"})

		// ~/.local was symlinked to sidecar/local, and the trace file landed there.
		tracePath := filepath.Join(sidecar, "local", "state", "yolo-jail-traces", jailtrace.FileName("0af7651916cd43dd8448eb211c80319c"))
		raw, err := os.ReadFile(tracePath)
		if err != nil {
			t.Fatalf("read darwin streaming trace %s: %v", tracePath, err)
		}
		body := string(raw)
		if !strings.Contains(body, `"name":"boot.generate_shims"`) || !strings.Contains(body, `"k":"start"`) || !strings.Contains(body, `"k":"end"`) {
			t.Errorf("streaming trace missing boot spans:\n%s", body)
		}
		// boot-perf.log is still written unchanged alongside the streaming trace.
		perfRaw, err := os.ReadFile(BootPerfPath(ws))
		if err != nil {
			t.Fatalf("read boot-perf.log: %v", err)
		}
		if !strings.Contains(string(perfRaw), "\tdarwin_home_layout\n") {
			t.Errorf("boot-perf.log missing darwin_home_layout:\n%s", string(perfRaw))
		}
	})

	t.Run("ordinary process env YOLO_TRACEPARENT is ignored without session env file", func(t *testing.T) {
		ws := t.TempDir()
		home := t.TempDir()
		sidecar := filepath.Join(ws, ".yolo", "home")
		e := DarwinEnvFrom(map[string]string{
			"YOLO_DARWIN_WORKSPACE":    ws,
			"YOLO_DARWIN_HOME_SIDECAR": sidecar,
			jailtrace.Env:              darwinTestTraceparent,
			"YOLO_GIT_NAME":            "Test",
			"YOLO_GIT_EMAIL":           "test@example.com",
		}, home)

		_ = RunDarwinBootstrap(e, DarwinBootstrapOptions{Version: "0.12.0"})

		tracePath := filepath.Join(sidecar, "local", "state", "yolo-jail-traces", jailtrace.FileName("0af7651916cd43dd8448eb211c80319c"))
		if _, err := os.Stat(tracePath); !os.IsNotExist(err) {
			t.Errorf("ordinary process env %s created streaming trace %s (err=%v)", jailtrace.Env, tracePath, err)
		}
	})
}
