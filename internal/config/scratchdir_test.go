package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

func scratchDirUserHome(t *testing.T, tomlContent string) string {
	t.Helper()
	home := evalTempDir(t)
	t.Setenv("HOME", home)
	t.Setenv("YOLO_VERSION", "")
	if tomlContent != "" {
		write(t, filepath.Join(home, ".config", "yolo-jail", "config.toml"), tomlContent)
	}
	return home
}

func TestLoadScratchDirUnset(t *testing.T) {
	scratchDirUserHome(t, `packs = []`+"\n")
	got, err := LoadScratchDir(nil)
	if err != nil {
		t.Fatalf("LoadScratchDir: %v", err)
	}
	if got.Set || got.Canonical != "" {
		t.Fatalf("got %+v, want unset", got)
	}
}

func TestLoadScratchDirValidAndTildeAndSpaces(t *testing.T) {
	home := scratchDirUserHome(t, "")
	target := mkdir(t, filepath.Join(home, "fast scratch", "yolo"))
	write(t, filepath.Join(home, ".config", "yolo-jail", "config.toml"),
		`scratch_dir = "~/fast scratch/yolo"`+"\n")

	got, err := LoadScratchDir(nil)
	if err != nil {
		t.Fatalf("LoadScratchDir: %v", err)
	}
	if !got.Set || got.Canonical != target {
		t.Fatalf("got %+v, want Set=true Canonical=%q", got, target)
	}
}

func TestLoadScratchDirResolvesSymlinkCanonical(t *testing.T) {
	home := scratchDirUserHome(t, "")
	parent := evalTempDir(t)
	realTarget := mkdir(t, filepath.Join(parent, "real-scratch"))
	link := filepath.Join(parent, "link-scratch")
	if err := os.Symlink(realTarget, link); err != nil {
		t.Fatalf("Symlink: %v", err)
	}
	write(t, filepath.Join(home, ".config", "yolo-jail", "config.toml"),
		`scratch_dir = "`+link+`"`+"\n")

	got, err := LoadScratchDir(nil)
	if err != nil {
		t.Fatalf("LoadScratchDir: %v", err)
	}
	if !got.Set || got.Canonical != realTarget {
		t.Fatalf("got %+v, want Canonical=%q", got, realTarget)
	}
}

func TestLoadScratchDirInertInJail(t *testing.T) {
	home := scratchDirUserHome(t, `scratch_dir = "/nonexistent/in/jail/scratch"`+"\n")
	_ = home
	t.Setenv("YOLO_VERSION", "9.9.9")

	got, err := LoadScratchDir(nil)
	if err != nil {
		t.Fatalf("LoadScratchDir in jail: %v", err)
	}
	if got.Set || got.Canonical != "" {
		t.Fatalf("LoadScratchDir in jail = %+v, want zero", got)
	}
	if _, present, err := HasExplicitScratchDir(); err != nil || present {
		t.Fatalf("HasExplicitScratchDir in jail = (%v, %v), want (false, nil)", present, err)
	}
}

func TestValidateScratchDirRejectsInvalidInputs(t *testing.T) {
	scratchDirUserHome(t, "")
	parent := evalTempDir(t)
	fileTarget := filepath.Join(parent, "not-a-dir")
	write(t, fileTarget, "file\n")
	danglingLink := filepath.Join(parent, "dangling")
	if err := os.Symlink(filepath.Join(parent, "missing"), danglingLink); err != nil {
		t.Fatalf("Symlink: %v", err)
	}
	loopA := filepath.Join(parent, "loop-a")
	loopB := filepath.Join(parent, "loop-b")
	_ = os.Symlink(loopB, loopA)
	_ = os.Symlink(loopA, loopB)

	cases := []struct {
		name      string
		val       any
		want      string
		skipUnset bool
	}{
		{"empty", "", "must not be empty", false},
		{"whitespace", "   ", "must not be empty", false},
		{"non-string", 42, "expected a non-empty absolute folder path", false},
		{"relative", "relative/scratch", "must be an absolute host path", false},
		{"tilde-user", "~otheruser/scratch", "must be an absolute host path", false},
		{"colon", filepath.Join(parent, "bad:colon"), "must not contain ':'", false},
		{"missing", filepath.Join(parent, "missing-dir"), "does not exist", false},
		{"dangling-symlink", danglingLink, "does not exist", false},
		{"symlink-loop", loopA, "cannot resolve", false},
		{"non-directory", fileTarget, "is not a directory", false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ValidateScratchDirValue(tc.val, "", true)
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error %q missing %q", err.Error(), tc.want)
			}
			if !tc.skipUnset && !strings.Contains(err.Error(), "yolo config unset --user scratch_dir") {
				t.Errorf("error %q missing next step `yolo config unset --user scratch_dir`", err.Error())
			}
		})
	}
}

func TestValidateScratchDirBoundariesAndWorkspaceOverlap(t *testing.T) {
	home := scratchDirUserHome(t, "")
	wsParent := evalTempDir(t)
	ws := mkdir(t, filepath.Join(wsParent, "ws"))
	wsSub := mkdir(t, filepath.Join(ws, "sub"))
	ext := evalTempDir(t)

	// Credential boundary: HOME itself and ~/.config/yolo-jail.
	if err := CheckScratchDirBoundaries(home, ws); err == nil {
		t.Error("expected boundary error for HOME")
	}
	yoloCfg := mkdir(t, filepath.Dir(paths.UserConfigPath()))
	if err := CheckScratchDirBoundaries(yoloCfg, ws); err == nil {
		t.Error("expected boundary error for UserConfigDir")
	}

	// Workspace overlap: inside workspace.
	if err := CheckScratchDirBoundaries(wsSub, ws); err == nil || !strings.Contains(err.Error(), "inside the workspace") {
		t.Errorf("expected inside-workspace error, got %v", err)
	}
	// Workspace overlap: contains workspace.
	if err := CheckScratchDirBoundaries(wsParent, ws); err == nil || !strings.Contains(err.Error(), "contains the workspace") {
		t.Errorf("expected contains-workspace error, got %v", err)
	}
	// Disjoint succeeds.
	if err := CheckScratchDirBoundaries(ext, ws); err != nil {
		t.Errorf("unexpected error for disjoint path: %v", err)
	}
}

func TestValidateConfigRejectsScratchDirInWorkspaceScope(t *testing.T) {
	scratchDirUserHome(t, "")
	ws := evalTempDir(t)
	ext := evalTempDir(t)

	// TOML workspace-scope refusal (at parse time).
	write(t, filepath.Join(ws, "yolo-jail.toml"), `scratch_dir = "`+ext+`"`+"\n")
	if _, err := LoadConfig(ws, false, nil); err == nil || !strings.Contains(err.Error(), "only your own config can set this") {
		t.Errorf("expected TOML workspace-scope refusal, got err=%v", err)
	}

	// Legacy JSONC workspace-scope refusal (ValidateConfig defense-in-depth).
	if err := os.Remove(filepath.Join(ws, "yolo-jail.toml")); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(ws, WorkspaceConfigName), `{"scratch_dir": "`+ext+`"}`)
	merged, err := LoadConfig(ws, false, nil)
	if err != nil {
		t.Fatalf("LoadConfig JSONC: %v", err)
	}
	errs, _ := ValidateConfig(merged, ws, nil)
	joined := strings.Join(errs, "\n")
	if !strings.Contains(joined, "config.scratch_dir: only your own config can set this") {
		t.Errorf("expected JSONC workspace-scope refusal, got:\n%s", joined)
	}
}

func TestValidateConfigInJailSkipsHostScratchDirStat(t *testing.T) {
	scratchDirUserHome(t, "")
	t.Setenv("YOLO_VERSION", "9.9.9")
	ws := evalTempDir(t)
	cfg := decode(t, `{"scratch_dir": "/host-only/nonexistent-in-jail"}`)
	errs, _ := ValidateConfig(cfg, ws, nil)
	for _, e := range errs {
		if strings.Contains(e, "scratch_dir") {
			t.Errorf("in-jail validation should not stat host scratch_dir, got error: %s", e)
		}
	}
}
