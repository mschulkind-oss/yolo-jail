package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

func setupImportedTestEnv(t *testing.T) (home, ws string) {
	t.Helper()
	tmp := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(tmp); err == nil {
		tmp = resolved
	}
	home = filepath.Join(tmp, "home")
	ws = filepath.Join(tmp, "work", "My-Repo")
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

func TestImportedFilePathMatchesWorkspaceFileStem(t *testing.T) {
	_, ws := setupImportedTestEnv(t)
	wfPath := WorkspaceFilePath(ws)
	impPath := ImportedFilePath(ws)
	wfStem := strings.TrimSuffix(wfPath, ".jsonc")
	impStem := strings.TrimSuffix(impPath, ".imported.toml")
	if wfStem != impStem {
		t.Fatalf("stem mismatch: WorkspaceFilePath=%q ImportedFilePath=%q", wfPath, impPath)
	}
	if !strings.HasPrefix(filepath.Base(impPath), "My-Repo-") || !strings.HasSuffix(impPath, ".imported.toml") {
		t.Fatalf("unexpected ImportedFilePath shape: %q", impPath)
	}

	// Symlink to workspace resolves to the exact same .imported.toml path.
	link := filepath.Join(filepath.Dir(ws), "repo-link")
	if err := os.Symlink(ws, link); err != nil {
		t.Fatal(err)
	}
	if got := ImportedFilePath(link); got != impPath {
		t.Fatalf("symlink ImportedFilePath = %q, want %q", got, impPath)
	}
}

func TestImportedFileSchemaUnknownKeysAndWorkspaceMismatch(t *testing.T) {
	_, ws := setupImportedTestEnv(t)
	impPath := ImportedFilePath(ws)

	// Unknown top-level key and unknown env key are refused with a next step.
	badTOML := `workspace = "` + ws + `"
packs = ["claude"]
unknown_top = true

[env]
vars = { SECRET = "no" }

[imported]
tool = "safehouse"
`
	if err := os.WriteFile(impPath, []byte(badTOML), 0o600); err != nil {
		t.Fatal(err)
	}
	imp := ReadImportedFile(ws)
	if imp.Applies {
		t.Fatalf("expected Applies=false for invalid keys")
	}
	if len(imp.Problems) < 2 {
		t.Fatalf("expected >= 2 problems, got %v", imp.Problems)
	}
	joined := strings.Join(imp.Problems, "\n")
	if !strings.Contains(joined, "unknown_top") || !strings.Contains(joined, "Remove it") {
		t.Fatalf("missing unknown_top refusal with next step: %s", joined)
	}
	if !strings.Contains(joined, "env.vars") || !strings.Contains(joined, "Remove it") {
		t.Fatalf("missing env.vars refusal with next step: %s", joined)
	}
	if errs, _ := ValidateConfig(jsonx.NewOrderedMap(), ws, nil); len(errs) == 0 {
		t.Fatalf("ValidateConfig did not report .imported.toml unknown key errors")
	}

	// Workspace mismatch is ignored with a warning (not an error).
	otherWS := filepath.Join(filepath.Dir(ws), "other-repo")
	if err := os.MkdirAll(otherWS, 0o755); err != nil {
		t.Fatal(err)
	}
	mismatchTOML := `workspace = "` + otherWS + `"
packs = ["claude"]

[imported]
tool = "safehouse"
`
	if err := os.WriteFile(impPath, []byte(mismatchTOML), 0o600); err != nil {
		t.Fatal(err)
	}
	imp = ReadImportedFile(ws)
	if imp.Applies {
		t.Fatalf("expected Applies=false for workspace mismatch")
	}
	if imp.MismatchWarning == "" {
		t.Fatalf("expected MismatchWarning for workspace mismatch")
	}
	errs, warns := ValidateConfig(jsonx.NewOrderedMap(), ws, nil)
	if len(errs) != 0 {
		t.Fatalf("unexpected ValidateConfig errors on mismatch: %v", errs)
	}
	if !strings.Contains(strings.Join(warns, "\n"), "does not match") {
		t.Fatalf("expected mismatch warning in ValidateConfig, got %v", warns)
	}
}

func TestImportedFileUserLayerPrecedenceDedupAndTrialParity(t *testing.T) {
	home, ws := setupImportedTestEnv(t)
	rwDir := filepath.Join(filepath.Dir(ws), "shared-rw")
	roFile := filepath.Join(filepath.Dir(ws), "shared-ro.txt")
	if err := os.MkdirAll(rwDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(roFile, []byte("ro\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	envFile := filepath.Join(ws, ".env.imported")
	if err := os.WriteFile(envFile, []byte("FOO=bar\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	shFile := filepath.Join(ws, ".safehouse")
	if err := os.WriteFile(shFile, []byte("add-dirs-ro=.\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// User config already selects `claude` and mounts `roFile` -> `/ctx/shared-ro.txt`.
	userTOML := `packs = ["claude"]

[[mounts]]
host = "` + roFile + `"
at = "/ctx/shared-ro.txt"
mode = "ro"
`
	if err := os.WriteFile(filepath.Join(home, ".config", "yolo-jail", paths.UserConfigTOMLName), []byte(userTOML), 0o600); err != nil {
		t.Fatal(err)
	}

	impBody := `workspace = "` + ws + `"
packs = ["claude", "codex"]
workspace_readonly = [".safehouse"]
setup = "podman-self"

[[mounts]]
host = "` + roFile + `"
at = "/ctx/shared-ro.txt"
mode = "ro"

[[mounts]]
host = "` + rwDir + `"
at = "/ctx/shared-rw"
write = true

[env]
files = ["` + envFile + `"]

[imported]
tool = "safehouse"
version = "1.0.0"
date = "2026-12-07"
[imported.lock_hashes]
".safehouse" = "deadbeef"
`
	impPath := ImportedFilePath(ws)
	if err := os.WriteFile(impPath, []byte(impBody), 0o600); err != nil {
		t.Fatal(err)
	}

	var warnings []string
	cfg, src, err := LoadConfigWithSources(ws, true, func(msg string) {
		warnings = append(warnings, msg)
	})
	if err != nil {
		t.Fatalf("LoadConfigWithSources failed: %v", err)
	}
	wJoined := strings.Join(warnings, "\n")
	if !strings.Contains(wJoined, `dropped duplicate pack "claude"`) {
		t.Fatalf("expected duplicate pack warning, got %v", warnings)
	}
	if !strings.Contains(wJoined, "dropped duplicate mount") {
		t.Fatalf("expected duplicate mount warning, got %v", warnings)
	}
	if src == nil || len(src.Locations("config.setup")) == 0 {
		t.Fatalf("expected source provenance for imported setup")
	}

	// LoadPacksForWorkspace and LoadEffectivePacks include codex from .imported.toml.
	packs, err := LoadPacksForWorkspace(ws, func(string) {})
	if err != nil {
		t.Fatalf("LoadPacksForWorkspace: %v", err)
	}
	hasCodex := false
	for _, p := range packs {
		if p.Name == "codex" || p.EmbeddedName == "codex" {
			hasCodex = true
		}
	}
	if !hasCodex {
		t.Fatalf("LoadPacksForWorkspace did not include codex from .imported.toml: %+v", packs)
	}

	effPacks, _, err := LoadEffectivePacks(ws, func(string) {})
	if err != nil {
		t.Fatalf("LoadEffectivePacks: %v", err)
	}
	hasEffCodex := false
	for _, p := range effPacks {
		if p.Name == "codex" || p.EmbeddedName == "codex" {
			hasEffCodex = true
		}
	}
	if !hasEffCodex {
		t.Fatalf("LoadEffectivePacks did not include codex: %+v", effPacks)
	}

	// LoadRWMountsForWorkspace includes imported RW mount with user-scope provenance,
	// and ValidateConfig (validateMountScope) accepts it without workspace-request refusal.
	rwMounts, err := LoadRWMountsForWorkspace(ws, func(string) {})
	if err != nil {
		t.Fatalf("LoadRWMountsForWorkspace: %v", err)
	}
	if len(rwMounts) != 1 || rwMounts[0].At != "/ctx/shared-rw" || !rwMounts[0].RW {
		t.Fatalf("LoadRWMountsForWorkspace = %+v, want /ctx/shared-rw rw", rwMounts)
	}
	if errs, _ := ValidateConfig(cfg, ws, nil); len(errs) != 0 {
		t.Fatalf("ValidateConfig rejected imported RW mount: %v", errs)
	}

	// Trial in-memory layer via the exact same reader (with .imported.toml removed) produces
	// equivalent merged config, packs, and RW mounts.
	if err := os.Remove(impPath); err != nil {
		t.Fatal(err)
	}
	trial := &TrialLayer{
		Workspace:     ws,
		Tool:          "safehouse",
		TOML:          []byte(impBody),
		RequiredLocks: []string{".safehouse"},
	}
	trialCfg, _, err := LoadConfigWithSourcesAndTrial(ws, true, func(string) {}, trial)
	if err != nil {
		t.Fatalf("LoadConfigWithSourcesAndTrial: %v", err)
	}
	gotSnap, err := SnapshotJSON(cfg)
	if err != nil {
		t.Fatal(err)
	}
	trialSnap, err := SnapshotJSON(trialCfg)
	if err != nil {
		t.Fatal(err)
	}
	if gotSnap != trialSnap {
		t.Fatalf("trial vs imported snapshot mismatch:\nimported:\n%s\ntrial:\n%s", gotSnap, trialSnap)
	}
}

func TestImportedFileExcludedFromInheritedScope(t *testing.T) {
	_, ws := setupImportedTestEnv(t)
	impPath := ImportedFilePath(ws)
	impBody := `workspace = "` + ws + `"
packs = ["codex"]
workspace_readonly = [".safehouse"]
setup = "podman-self"

[imported]
tool = "safehouse"
[imported.lock_hashes]
".safehouse" = "abc"
`
	if err := os.WriteFile(impPath, []byte(impBody), 0o600); err != nil {
		t.Fatal(err)
	}

	inherited, err := LoadConfigWithoutWorkspaceFile(ws, true, func(string) {})
	if err != nil {
		t.Fatalf("LoadConfigWithoutWorkspaceFile: %v", err)
	}
	if _, ok := inherited.Get("setup"); ok {
		t.Fatalf("LoadConfigWithoutWorkspaceFile leaked imported setup")
	}
	if _, ok := inherited.Get("packs"); ok {
		t.Fatalf("LoadConfigWithoutWorkspaceFile leaked imported packs")
	}
	if _, ok := inherited.Get("workspace_readonly"); ok {
		t.Fatalf("LoadConfigWithoutWorkspaceFile leaked imported workspace_readonly")
	}

	inheritedSrc, _, err := LoadConfigWithoutWorkspaceFileWithSources(ws, true, func(string) {})
	if err != nil {
		t.Fatalf("LoadConfigWithoutWorkspaceFileWithSources: %v", err)
	}
	if _, ok := inheritedSrc.Get("setup"); ok {
		t.Fatalf("LoadConfigWithoutWorkspaceFileWithSources leaked imported setup")
	}

	// LoadPacks (without workspace) also excludes .imported.toml.
	hostPacks, err := LoadPacks(func(string) {})
	if err != nil {
		t.Fatalf("LoadPacks: %v", err)
	}
	for _, p := range hostPacks {
		if p.Name == "codex" || p.EmbeddedName == "codex" {
			t.Fatalf("LoadPacks leaked imported codex pack: %+v", hostPacks)
		}
	}
}

func TestRequiredSourceLocksSurviveWorkspaceNullAndEmptyList(t *testing.T) {
	_, ws := setupImportedTestEnv(t)
	impPath := ImportedFilePath(ws)
	impBody := `workspace = "` + ws + `"
workspace_readonly = [".safehouse"]

[imported]
tool = "safehouse"
[imported.lock_hashes]
".safehouse" = "deadbeef"
".env.safehouse" = "cafebabe"
`
	if err := os.WriteFile(impPath, []byte(impBody), 0o600); err != nil {
		t.Fatal(err)
	}

	// Case 1: legacy JSONC workspace config sets workspace_readonly to null.
	wsJSONC := filepath.Join(ws, "yolo-jail.jsonc")
	if err := os.WriteFile(wsJSONC, []byte(`{"workspace_readonly": null}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(ws, true, func(string) {})
	if err != nil {
		t.Fatalf("LoadConfig with JSONC null: %v", err)
	}
	v, ok := cfg.Get("workspace_readonly")
	if !ok {
		t.Fatalf("workspace_readonly missing after JSONC null")
	}
	list, _ := asList(v)
	if len(list) != 2 {
		t.Fatalf("workspace_readonly = %v, want [.env.safehouse .safehouse]", list)
	}

	// Case 2: workspace config sets workspace_readonly to [].
	if err := os.WriteFile(wsJSONC, []byte(`{"workspace_readonly": []}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err = LoadConfig(ws, true, func(string) {})
	if err != nil {
		t.Fatalf("LoadConfig with JSONC []: %v", err)
	}
	v, _ = cfg.Get("workspace_readonly")
	list, _ = asList(v)
	if len(list) != 2 {
		t.Fatalf("workspace_readonly = %v, want [.env.safehouse .safehouse]", list)
	}
}
