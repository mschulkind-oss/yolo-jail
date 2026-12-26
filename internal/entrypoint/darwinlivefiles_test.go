package entrypoint

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstallHomeOverlayLiveFilesLinksInAccountHome(t *testing.T) {
	for _, mode := range []string{"fresh", "prior-launch", "user-link", "arbitrary-overlay", "escape", "anchor-root", "unset"} {
		t.Run(mode, func(t *testing.T) {
			base, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			home, sidecar, overlay := filepath.Join(base, "home"), filepath.Join(base, "sidecar"), filepath.Join(base, "overlay")
			live := filepath.Join(base, "live-files", "workspace", "L-current")
			target := filepath.Join(live, "pack", "current", "slot")
			for _, dir := range []string{home, sidecar, overlay, filepath.Dir(target)} {
				if err := os.MkdirAll(dir, 0755); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(target, []byte("live"), 0644); err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "arbitrary-overlay":
				target = filepath.Join(base, "outside")
			case "escape":
				target = live + "/../escape"
			case "anchor-root":
				target = live
			}
			if err := os.Symlink(target, filepath.Join(overlay, "companion")); err != nil {
				t.Fatal(err)
			}
			if _, err := WriteHomeOverlayManifest(overlay, []string{"companion"}); err != nil {
				t.Fatal(err)
			}

			if mode == "prior-launch" || mode == "user-link" {
				old := filepath.Join(filepath.Dir(live), "L-old", "pack", "current", "slot")
				if mode == "user-link" {
					old = filepath.Join(base, "user-content")
				}
				if err := os.Symlink(old, filepath.Join(home, "companion")); err != nil {
					t.Fatal(err)
				}
			}
			vars := map[string]string{"HOME": home, "JAIL_HOME": home, DarwinHomeSidecarEnv: sidecar, "YOLO_DARWIN_HOME_OVERLAY": overlay, DarwinLiveFilesDirEnv: live}
			if mode == "unset" {
				delete(vars, DarwinLiveFilesDirEnv)
			}
			e := DarwinEnvFrom(vars, home)
			e.Stderr = &strings.Builder{}
			err = InstallHomeOverlay(e, nil)
			good := mode == "fresh" || mode == "prior-launch"
			if good && err != nil {
				t.Fatal(err)
			}
			if !good && err == nil {
				t.Fatal("unsafe link admitted")
			}
			if good {
				got, err := os.Readlink(filepath.Join(home, "companion"))
				if err != nil || got != target {
					t.Fatalf("installed %q %v", got, err)
				}
				body, err := os.ReadFile(filepath.Join(home, "companion"))
				if err != nil || string(body) != "live" {
					t.Fatalf("%q %v", body, err)
				}
				if err := InstallHomeOverlay(e, nil); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestDarwinHomeLayoutForLivePrograms(t *testing.T) {
	home, sidecar, live := t.TempDir(), t.TempDir(), t.TempDir()
	e := DarwinEnvFrom(map[string]string{"HOME": home, DarwinHomeSidecarEnv: sidecar, DarwinLiveProgramsDirEnv: live}, home)
	layout, _ := darwinHomeLayoutFor(e, nil)
	found := false
	for _, l := range layout.Links {
		if l.Path == filepath.Join(home, ".yolo/bin/live") && l.Target == live {
			found = true
		}
	}
	if !found {
		t.Fatalf("bootstrap omitted live link: %+v", layout.Links)
	}
	for i := 0; i < 2; i++ {
		if err := layout.Apply(); err != nil {
			t.Fatal(err)
		}
		if target, err := os.Readlink(filepath.Join(home, ".yolo/bin/live")); err != nil || target != live {
			t.Fatalf("%s %v", target, err)
		}
	}
}
