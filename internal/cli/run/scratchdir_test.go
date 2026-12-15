package run

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/setupcensus"
)

func TestAssembleRunCmdScratchDirMountAndEnv(t *testing.T) {
	scratchHost := "/mnt/fast-ext4/yolo-scratch"
	for _, rt := range paths.SupportedRuntimes {
		t.Run(rt+"/configured", func(t *testing.T) {
			o := goldenOptions("/ws", t.TempDir())
			in := relocationInput(t, rt, "/ws/.yolo/home", nil)
			in.scratchID = "0123456789abcdef"
			in.scratchDir = scratchHost

			argv := o.assembleRunCmd(in)
			wantBind := scratchHost + ":" + paths.ContainerScratchDir
			if !slices.Contains(argv, wantBind) {
				t.Errorf("%s argv missing scratch bind %q\nargv: %v", rt, wantBind, argv)
			}
			gotEnv, ok := envValue(argv, paths.ScratchDirEnv)
			if !ok || gotEnv != paths.ContainerScratchDir {
				t.Errorf("%s argv %s=%q (present=%v), want %q", rt, paths.ScratchDirEnv, gotEnv, ok, paths.ContainerScratchDir)
			}
		})

		t.Run(rt+"/unconfigured", func(t *testing.T) {
			o := goldenOptions("/ws", t.TempDir())
			in := relocationInput(t, rt, "/ws/.yolo/home", nil)
			in.scratchID = "0123456789abcdef"
			in.scratchDir = ""

			argv := o.assembleRunCmd(in)
			for _, arg := range argv {
				if strings.HasSuffix(arg, ":"+paths.ContainerScratchDir) {
					t.Errorf("%s argv unexpectedly mounted %q when scratchDir is unset", rt, arg)
				}
			}
			if v, ok := envValue(argv, paths.ScratchDirEnv); ok {
				t.Errorf("%s argv unexpectedly exported %s=%q when scratchDir is unset", rt, paths.ScratchDirEnv, v)
			}
		})

		t.Run(rt+"/sealed", func(t *testing.T) {
			o := goldenOptions("/ws", t.TempDir())
			in := relocationInput(t, rt, "/ws/.yolo/home", nil)
			in.scratchID = "0123456789abcdef"
			in.sealed = true
			in.scratchDir = scratchHost

			argv := o.assembleRunCmd(in)
			for _, arg := range argv {
				if strings.HasSuffix(arg, ":"+paths.ContainerScratchDir) {
					t.Errorf("%s sealed argv unexpectedly mounted %q", rt, arg)
				}
			}
			if v, ok := envValue(argv, paths.ScratchDirEnv); ok {
				t.Errorf("%s sealed argv unexpectedly exported %s=%q", rt, paths.ScratchDirEnv, v)
			}
		})
	}
}

func TestNoteMacosUserPlatformGapsScratchDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("YOLO_VERSION", "")

	cfgDir := filepath.Join(home, ".config", "yolo-jail")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	scratch := t.TempDir()

	// Unconfigured: no scratch_dir warning.
	if err := os.WriteFile(filepath.Join(cfgDir, "config.toml"), []byte("packs = []\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	o := &Options{Stderr: &buf}
	o.noteMacosUserPlatformGaps(newConfig())
	if strings.Contains(buf.String(), "scratch_dir") {
		t.Errorf("unexpected scratch_dir warning when unconfigured:\n%s", buf.String())
	}

	// Configured: emits the setupcensus warning for scratch_dir.
	if err := os.WriteFile(filepath.Join(cfgDir, "config.toml"), []byte("scratch_dir = \""+scratch+"\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	buf.Reset()
	o.noteMacosUserPlatformGaps(newConfig())
	want := setupcensus.Warning(setupcensus.MacosUser, "scratch_dir").Says
	if !strings.Contains(buf.String(), want) {
		t.Errorf("expected warning containing %q, got:\n%s", want, buf.String())
	}
}
