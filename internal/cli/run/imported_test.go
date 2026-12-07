package run

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/setup"
)

func setupRunImportedEnv(t *testing.T) (home, ws string) {
	t.Helper()
	tmp := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(tmp); err == nil {
		tmp = resolved
	}
	home = filepath.Join(tmp, "home")
	ws = filepath.Join(tmp, "ws")
	if err := os.MkdirAll(filepath.Join(home, ".config", "yolo-jail", "workspaces"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("XDG_DATA_HOME", "")
	return home, ws
}

func hostRunOptions(ws string, stderr *bytes.Buffer) Options {
	o := NewDefaultOptions()
	o.Workspace = ws
	o.Stderr = stderr
	o.Stdout = &bytes.Buffer{}
	o.Getenv = func(k string) string {
		if k == "YOLO_JAIL" || k == "container" {
			return ""
		}
		return os.Getenv(k)
	}
	o.PathExists = func(p string) bool {
		if p == "/.dockerenv" || p == "/run/.containerenv" {
			return false
		}
		_, err := os.Stat(p)
		return err == nil
	}
	o.LookPath = func(string) (string, bool) { return "/usr/local/bin/container", true }
	return o
}

func TestImportedLayerLaunchReadsPacksAndRWMounts(t *testing.T) {
	_, ws := setupRunImportedEnv(t)
	rwDir := filepath.Join(filepath.Dir(ws), "rw-ctx")
	if err := os.MkdirAll(rwDir, 0o755); err != nil {
		t.Fatal(err)
	}

	impPath := config.ImportedFilePath(ws)
	impBody := `workspace = "` + ws + `"
packs = ["codex"]

[[mounts]]
host = "` + rwDir + `"
at = "/ctx/rw-ctx"
write = true

[imported]
tool = "safehouse"
`
	if err := os.WriteFile(impPath, []byte(impBody), 0o600); err != nil {
		t.Fatal(err)
	}

	var stderr bytes.Buffer
	o := hostRunOptions(ws, &stderr)
	cfg, ok := o.loadAndValidateConfig()
	if !ok {
		t.Fatalf("loadAndValidateConfig failed:\n%s", stderr.String())
	}

	// Production call site: configCtxMounts -> LoadRWMountsWithTrial
	mounts := o.configCtxMounts("podman", cfg, func(string) {})
	foundRW := false
	for _, m := range mounts {
		if m.dest == "/ctx/rw-ctx" && m.rw {
			foundRW = true
		}
	}
	if !foundRW {
		t.Fatalf("configCtxMounts did not include imported RW mount: %+v", mounts)
	}

	// Production call site: warnIfNoPacks -> LoadEffectivePacksWithTrial
	stderr.Reset()
	o.warnIfNoPacks()
	if strings.Contains(stderr.String(), config.NoPacksMessage) {
		t.Fatalf("warnIfNoPacks emitted NoPacksMessage despite imported codex pack:\n%s", stderr.String())
	}

	// Production call site: stagePacks -> LoadEffectivePacksWithTrial
	_, packs, _, err := o.stagePacks("test-imported-jail")
	if err != nil {
		t.Fatalf("stagePacks failed: %v", err)
	}
	foundCodex := false
	for _, p := range packs {
		if p.Name == "codex" {
			foundCodex = true
		}
	}
	if !foundCodex {
		t.Fatalf("stagePacks did not stage imported codex pack: %+v", packs)
	}

	// TrialLayer exercises the same production call sites without .imported.toml on disk.
	if err := os.Remove(impPath); err != nil {
		t.Fatal(err)
	}
	o.TrialLayer = &config.TrialLayer{
		Workspace: ws,
		Tool:      "safehouse",
		TOML:      []byte(impBody),
	}
	trialMounts := o.configCtxMounts("podman", cfg, func(string) {})
	foundTrialRW := false
	for _, m := range trialMounts {
		if m.dest == "/ctx/rw-ctx" && m.rw {
			foundTrialRW = true
		}
	}
	if !foundTrialRW {
		t.Fatalf("configCtxMounts did not include trial RW mount: %+v", trialMounts)
	}
}

func TestImportedLaunchPrintsDisclosure(t *testing.T) {
	_, ws := setupRunImportedEnv(t)
	impPath := config.ImportedFilePath(ws)
	impBody := `workspace = "` + ws + `"
packs = ["claude"]

[imported]
tool = "safehouse"
`
	if err := os.WriteFile(impPath, []byte(impBody), 0o600); err != nil {
		t.Fatal(err)
	}

	var stderr bytes.Buffer
	o := hostRunOptions(ws, &stderr)
	if _, ok := o.loadAndValidateConfig(); !ok {
		t.Fatalf("loadAndValidateConfig failed:\n%s", stderr.String())
	}
	got := stderr.String()
	if !strings.Contains(got, "safehouse") || !strings.Contains(got, filepath.Base(impPath)) {
		t.Fatalf("expected one-line disclosure naming tool and file, got:\n%s", got)
	}
}

func TestImportedAndTrialRefuseSeatbeltSetups(t *testing.T) {
	_, ws := setupRunImportedEnv(t)
	impPath := config.ImportedFilePath(ws)
	impBody := `workspace = "` + ws + `"
packs = ["claude"]

[imported]
tool = "sandvault"
`
	if err := os.WriteFile(impPath, []byte(impBody), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, name := range []string{"seatbelt-self", "seatbelt-yolo-account"} {
		var stderr bytes.Buffer
		o := hostRunOptions(ws, &stderr)
		o.Setup = setup.MustBuiltIn(name)
		if !o.refuseImportedSeatbeltSetup() {
			t.Fatalf("expected refuseImportedSeatbeltSetup=true for %s with .imported.toml", name)
		}
		if !strings.Contains(stderr.String(), name) || !strings.Contains(stderr.String(), "podman-self") {
			t.Fatalf("expected refusal naming %s and container next step, got:\n%s", name, stderr.String())
		}
	}

	// TrialLayer also refuses Seatbelt setups.
	if err := os.Remove(impPath); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	o := hostRunOptions(ws, &stderr)
	o.TrialLayer = &config.TrialLayer{Workspace: ws, Tool: "sandvault", TOML: []byte(impBody)}
	o.Setup = setup.MustBuiltIn("seatbelt-yolo-account")
	if !o.refuseImportedSeatbeltSetup() {
		t.Fatalf("expected refuseImportedSeatbeltSetup=true for TrialLayer")
	}

	// Container setups are allowed.
	stderr.Reset()
	o.Setup = setup.MustBuiltIn("podman-self")
	if o.refuseImportedSeatbeltSetup() {
		t.Fatalf("unexpected refusal for podman-self:\n%s", stderr.String())
	}
}

func TestRequiredSourceLocksRefuseBeforeLaunch(t *testing.T) {
	_, ws := setupRunImportedEnv(t)
	shPath := filepath.Join(ws, ".safehouse")
	if err := os.WriteFile(shPath, []byte("add-dirs-ro=.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Workspace sets legacy JSONC null for workspace_readonly — lock must still be enforced.
	if err := os.WriteFile(filepath.Join(ws, "yolo-jail.jsonc"), []byte(`{"workspace_readonly": null}`), 0o600); err != nil {
		t.Fatal(err)
	}

	impPath := config.ImportedFilePath(ws)
	impBody := `workspace = "` + ws + `"
workspace_readonly = [".safehouse"]

[imported]
tool = "safehouse"
[imported.lock_hashes]
".safehouse" = "deadbeef"
`
	if err := os.WriteFile(impPath, []byte(impBody), 0o600); err != nil {
		t.Fatal(err)
	}

	// 1. Valid target on podman passes and emits :ro bind arg.
	var stderr bytes.Buffer
	o := hostRunOptions(ws, &stderr)
	cfg, ok := o.loadAndValidateConfig()
	if !ok {
		t.Fatalf("loadAndValidateConfig failed:\n%s", stderr.String())
	}
	if o.validateRequiredSourceLocks("podman") {
		t.Fatalf("unexpected refusal on podman:\n%s", stderr.String())
	}
	args := o.workspaceReadonlyMountArgs(cfg, "podman")
	if !strings.Contains(strings.Join(args, " "), shPath+":/workspace/.safehouse:ro") {
		t.Fatalf("missing :ro bind arg for required source lock: %v", args)
	}

	// 2. Apple Container < 1.1.0 refuses (never warns and skips).
	stderr.Reset()
	oACOld := hostRunOptions(ws, &stderr)
	oACOld.Exec = func(argv []string, dir string, env []string, timeout time.Duration) ExecResult {
		return ExecResult{Ran: true, RC: 0, Stdout: "container CLI version 1.0.9\n"}
	}
	if !oACOld.validateRequiredSourceLocks("container") {
		t.Fatalf("expected refusal for Apple Container 1.0.9")
	}
	if !strings.Contains(stderr.String(), "Refusing launch") || !strings.Contains(stderr.String(), "podman-self") {
		t.Fatalf("unexpected Apple Container 1.0.9 refusal:\n%s", stderr.String())
	}

	// 3. Apple Container unknown version refuses.
	stderr.Reset()
	oACUnknown := hostRunOptions(ws, &stderr)
	oACUnknown.Exec = func(argv []string, dir string, env []string, timeout time.Duration) ExecResult {
		return ExecResult{Ran: true, RC: 1, Stderr: "failed"}
	}
	if !oACUnknown.validateRequiredSourceLocks("container") {
		t.Fatalf("expected refusal for unknown Apple Container version")
	}

	// 4. Apple Container >= 1.1.0 succeeds.
	stderr.Reset()
	oACNew := hostRunOptions(ws, &stderr)
	oACNew.Exec = func(argv []string, dir string, env []string, timeout time.Duration) ExecResult {
		return ExecResult{Ran: true, RC: 0, Stdout: "container CLI version 1.1.0\n"}
	}
	if oACNew.validateRequiredSourceLocks("container") {
		t.Fatalf("unexpected refusal for Apple Container 1.1.0:\n%s", stderr.String())
	}

	// 5. Missing target refuses (never warns and skips).
	if err := os.Remove(shPath); err != nil {
		t.Fatal(err)
	}
	stderr.Reset()
	if !o.validateRequiredSourceLocks("podman") {
		t.Fatalf("expected refusal for missing required source lock")
	}
	if !strings.Contains(stderr.String(), "does not exist") {
		t.Fatalf("expected missing target refusal message, got:\n%s", stderr.String())
	}

	// 6. Escaping target refuses.
	stderr.Reset()
	oEscape := hostRunOptions(ws, &stderr)
	oEscape.TrialLayer = &config.TrialLayer{
		Workspace:     ws,
		Tool:          "safehouse",
		TOML:          []byte(`workspace = "` + ws + `"` + "\n"),
		RequiredLocks: []string{"../escape.txt"},
	}
	if !oEscape.validateRequiredSourceLocks("podman") {
		t.Fatalf("expected refusal for escaping required source lock")
	}
	if !strings.Contains(stderr.String(), "escapes workspace") {
		t.Fatalf("expected escaping target refusal message, got:\n%s", stderr.String())
	}
}
