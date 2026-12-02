package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/dirmap"
)

func setupPiDirMapHome(t *testing.T) string {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	t.Setenv("YOLO_VERSION", "")
	t.Setenv("PI_CODING_AGENT_DIR", "")
	t.Setenv("PI_CODING_AGENT_SESSION_DIR", "")

	// User config selecting pi with host_management = "own".
	cfgDir := filepath.Join(home, ".config", "yolo-jail")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := "packs = [\"pi\"]\nhost_management = \"own\"\n"
	if err := os.WriteFile(filepath.Join(cfgDir, "config.toml"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	return home
}

func TestPackMapVerbPrintsClassesAndWipeAnswerWithoutTouchingSeenRecord(t *testing.T) {
	home := setupPiDirMapHome(t)
	agentDir := filepath.Join(home, ".pi", "agent")
	if err := os.MkdirAll(filepath.Join(agentDir, "npm"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(agentDir, "auth.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(agentDir, "mystery.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	var out, errw bytes.Buffer
	rc := packMain([]string{"map", "pi"}, &out, &errw, false)
	if rc != 0 {
		t.Fatalf("yolo pack map pi rc=%d, stderr=%s", rc, errw.String())
	}
	got := out.String()
	for _, want := range []string{
		"Notch: host",
		"~/.pi (pack pi",
		"agent/auth.json",
		"[credential]",
		"Wiping ~/.pi",
		"auth.json [credential: logout]",
		"Regenerates:",
		"agent/npm/",
		"agent/mystery.txt",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("pack map output missing %q:\n%s", want, got)
		}
	}
	// pack map must NEVER write the host seen record (§4.5).
	if _, err := os.Stat(dirmap.SeenRecordPath()); !os.IsNotExist(err) {
		t.Fatalf("yolo pack map must not write seen record %s", dirmap.SeenRecordPath())
	}
}

func TestHostDirMapPreflightIncidentAndSeenRecordAndBudget(t *testing.T) {
	home := setupPiDirMapHome(t)
	agentDir := filepath.Join(home, ".pi", "agent")
	if err := os.MkdirAll(agentDir, 0o755); err != nil {
		t.Fatal(err)
	}
	dotfiles := filepath.Join(home, ".dotfiles", "pi")
	for _, name := range []string{"settings.json", "models-store.json", "npm"} {
		if err := os.Symlink(filepath.Join(dotfiles, name), filepath.Join(agentDir, name)); err != nil {
			t.Fatal(err)
		}
	}

	// First preflight: prints all three dangling links.
	var errw1 bytes.Buffer
	hostDirMapPreflight(&errw1, "pi")
	got1 := errw1.String()
	for _, want := range []string{"settings.json", "models-store.json", "npm"} {
		if !strings.Contains(got1, want) {
			t.Errorf("preflight missing dangling link %q:\n%s", want, got1)
		}
	}

	// Drop an unknown file: prints once at next preflight, NOT at the one after, even if pack map ran in between.
	if err := os.WriteFile(filepath.Join(agentDir, "unknown-drop.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	var mapOut, mapErr bytes.Buffer
	if rc := packMain([]string{"map", "pi"}, &mapOut, &mapErr, false); rc != 0 {
		t.Fatalf("pack map failed: %s", mapErr.String())
	}
	var errw2 bytes.Buffer
	hostDirMapPreflight(&errw2, "pi")
	if !strings.Contains(errw2.String(), "unknown-drop.txt") {
		t.Fatalf("expected unknown-drop.txt on preflight after pack map:\n%s", errw2.String())
	}
	var errw3 bytes.Buffer
	hostDirMapPreflight(&errw3, "pi")
	if strings.Contains(errw3.String(), "unknown-drop.txt") {
		t.Fatalf("unknown-drop.txt must not repeat on second preflight:\n%s", errw3.String())
	}
	// Dangling links STILL repeat (P5).
	if !strings.Contains(errw3.String(), "models-store.json") {
		t.Fatalf("dangling link must repeat on every preflight:\n%s", errw3.String())
	}

	// Budget overrun prints one skip line and returns cleanly (AM-D11).
	prevNow := hostDirMapNow
	base := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	ticks := 0
	hostDirMapNow = func() time.Time {
		ticks++
		if ticks > 1 {
			return base.Add(time.Second)
		}
		return base
	}
	t.Cleanup(func() { hostDirMapNow = prevNow })

	var errwBudget bytes.Buffer
	hostDirMapPreflight(&errwBudget, "pi")
	if !strings.Contains(errwBudget.String(), "skipped (exceeded") {
		t.Fatalf("expected budget overrun skip line, got:\n%s", errwBudget.String())
	}
}

func TestHostApplyReportsAgentDirectoriesAfterVerdictAndInJSON(t *testing.T) {
	home := setupPiDirMapHome(t)
	agentDir := filepath.Join(home, ".pi", "agent")
	if err := os.MkdirAll(agentDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(agentDir, "AGENTS.override.md"), []byte("override"), 0o644); err != nil {
		t.Fatal(err)
	}

	var out, errw bytes.Buffer
	rc := hostApply([]string{}, &out, &errw, false, nil)
	if rc != 0 {
		t.Fatalf("host apply dry-run rc=%d, stderr=%s", rc, errw.String())
	}
	got := out.String()
	if !strings.Contains(got, "In your agent directories:") || !strings.Contains(got, "AGENTS.override.md") {
		t.Fatalf("host apply missing agent directory group:\n%s", got)
	}

	// JSON output carries agent_directories too.
	doc, raw, _ := hostApplyJSON(t, "--json")
	if len(doc.AgentDirectories) == 0 || !strings.Contains(raw, "AGENTS.override.md") {
		t.Fatalf("host apply --json missing agent_directories:\n%s", raw)
	}
}

func TestConfigLSPrintsDirMapFooterAndShadowNotice(t *testing.T) {
	home := setupPiDirMapHome(t)
	agentDir := filepath.Join(home, ".pi", "agent")
	if err := os.MkdirAll(agentDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(agentDir, "AGENTS.override.md"), []byte("override"), 0o644); err != nil {
		t.Fatal(err)
	}

	var out, errw bytes.Buffer
	rc := surfaceRunW([]string{"ls"}, &out, &errw)
	if rc != 0 {
		t.Fatalf("surface ls rc=%d, stderr=%s", rc, errw.String())
	}
	got := out.String()
	if !strings.Contains(got, "shadowed by ~/.pi/agent/AGENTS.override.md") {
		t.Errorf("surface ls missing shadow notice:\n%s", got)
	}
	if !strings.Contains(got, "yolo pack map pi") {
		t.Errorf("surface ls missing dirmap footer:\n%s", got)
	}
}
