package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/macosuser"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/perf"
	"github.com/mschulkind-oss/yolo-jail/internal/setup"
)

func TestHostYoloAccountLinuxRefusedDarwinDispatchesUnconfined(t *testing.T) {
	home, ws := withHomeAndCwd(t)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("YOLO_RUNTIME", "")
	t.Setenv("YOLO_SETUP", "")
	if err := os.WriteFile(filepath.Join(ws, paths.WorkspaceConfigTOMLName), []byte(""), 0o644); err != nil {
		t.Fatal(err)
	}

	if runtime.GOOS == "linux" {
		var out, errw bytes.Buffer
		rc := hostExec([]string{"--setup", "host-yolo-account"}, []string{"mytool"}, &out, &errw, strings.NewReader(""))
		if rc != 2 || !strings.Contains(errw.String(), `setup "host-yolo-account" is not built yet on Linux`) {
			t.Fatalf("linux hostExec rc=%d, err=%q", rc, errw.String())
		}
		return
	}

	var seen run.Options
	prev := launchRunPipeline
	launchRunPipeline = func(o run.Options) int {
		seen = o
		return 0
	}
	t.Cleanup(func() { launchRunPipeline = prev })

	var out, errw bytes.Buffer
	rc := hostExec([]string{"--setup", "host-yolo-account"}, []string{"mytool"}, &out, &errw, strings.NewReader(""))
	if rc != 0 {
		t.Fatalf("darwin hostExec rc=%d, err=%q", rc, errw.String())
	}
	if !seen.AllowHostSetup || seen.SetupName != "host-yolo-account" {
		t.Errorf("launchRunPipeline got AllowHostSetup=%v SetupName=%q", seen.AllowHostSetup, seen.SetupName)
	}
}

func TestMacosUserRunSetsUnconfinedForHostYoloAccount(t *testing.T) {
	var got macosuser.Options
	prev := runMacosUserBackend
	runMacosUserBackend = func(_ macosuser.Deps, opts macosuser.Options) int {
		got = opts
		return 0
	}
	t.Cleanup(func() { runMacosUserBackend = prev })

	arm := run.NewMacosUserArm()
	rc := macosUserRun(jsonx.NewOrderedMap(), "/Users/Shared/ws", []string{"claude"}, []string{"claude"},
		"", "", macosuser.HomeOverlay{}, macosuser.HostContext{}, true,
		jsonx.NewOrderedMap(), []packload.BlockedTool{}, macosuser.JailDaemons{},
		arm, &perf.Log{}, macosUserIdentity{
			Mode:  macosuser.ModeAccount,
			Setup: setup.MustBuiltIn("host-yolo-account"),
		})
	if rc != 0 {
		t.Fatalf("macosUserRun rc = %d", rc)
	}
	if !got.Unconfined || got.Mode != macosuser.ModeAccount {
		t.Errorf("macosuser.Options got Unconfined=%v Mode=%v, want true, ModeAccount", got.Unconfined, got.Mode)
	}
}
