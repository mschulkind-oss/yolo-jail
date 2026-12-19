package config

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/testsupport"
)

func outcomesByStatus(ev WorkspacePacksResult, status WorkspacePackStatus) []WorkspacePackOutcome {
	var out []WorkspacePackOutcome
	for _, o := range ev.Outcomes {
		if o.Status == status {
			out = append(out, o)
		}
	}
	return out
}

func TestWorkspacePacksAdmitsShippedJailLocalPack(t *testing.T) {
	home := t.TempDir()
	ws := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("YOLO_VERSION", "")

	write(t, filepath.Join(home, ".config", "yolo-jail", paths.UserConfigTOMLName), "packs = ['pi']\n")
	write(t, filepath.Join(ws, paths.WorkspaceConfigTOMLName), "packs = ['guardrails', 'chrome-devtools']\n")

	cfg, err := LoadConfig(ws, true, nil)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	errs, warns := ValidateConfig(cfg, ws, nil)
	if len(errs) != 0 {
		t.Fatalf("ValidateConfig errors = %v, want none (warns=%v)", errs, warns)
	}
	launchErrs, launchWarns := ValidateConfigForLaunch(cfg, ws, nil)
	if len(launchErrs) != 0 {
		t.Fatalf("ValidateConfigForLaunch errors = %v, want none (warns=%v)", launchErrs, launchWarns)
	}

	entries, ev, err := LoadEffectivePacks(ws, nil)
	if err != nil {
		t.Fatalf("LoadEffectivePacks: %v", err)
	}
	if got := ev.AdmittedEntries(); len(got) != 2 {
		t.Fatalf("admitted = %+v, want 2", got)
	}
	// WP-D1 ordering: workspace packs precede user-selected packs.
	var order []string
	var wsGuardrails *PackEntry
	for i := range entries {
		e := &entries[i]
		if e.Implicit || e.ByDefault {
			continue
		}
		order = append(order, e.Name)
		if e.Name == "guardrails" {
			wsGuardrails = e
		}
	}
	if len(order) < 3 || order[0] != "guardrails" || order[1] != "chrome-devtools" || order[2] != "pi" {
		t.Fatalf("effective order = %v, want [guardrails chrome-devtools pi ...]", order)
	}
	if wsGuardrails == nil || wsGuardrails.WorkspaceFile != paths.WorkspaceConfigTOMLName {
		t.Fatalf("guardrails WorkspaceFile = %+v, want %q", wsGuardrails, paths.WorkspaceConfigTOMLName)
	}
}

func TestWorkspacePacksRefusesNonBareSourceEverywhere(t *testing.T) {
	cases := []struct {
		name, doc string
	}{
		{"file url", "packs = ['file:///tmp/my-pack']\n"},
		{"git url", "packs = ['git+https://example.invalid/repo.git']\n"},
		{"table form", "packs = [{ source = 'file:///tmp/my-pack' }]\n"},
		{"non-list", "packs = 'guardrails'\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			ws := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("YOLO_VERSION", "")
			write(t, filepath.Join(home, ".config", "yolo-jail", paths.UserConfigTOMLName), "")
			write(t, filepath.Join(ws, paths.WorkspaceConfigTOMLName), tc.doc)

			cfg, err := LoadConfig(ws, true, nil)
			if err != nil {
				// TOML reader rejects non-list / invalid table syntax directly.
				return
			}
			checkErrs, _ := ValidateConfig(cfg, ws, nil)
			if len(checkErrs) == 0 {
				t.Fatalf("ValidateConfig accepted %s", tc.name)
			}
			launchErrs, _ := ValidateConfigForLaunch(cfg, ws, nil)
			if len(launchErrs) == 0 {
				t.Fatalf("ValidateConfigForLaunch accepted %s (structural violations must error everywhere)", tc.name)
			}
		})
	}
}

func TestWorkspacePacksUnadmittableSkipsAtLaunchErrorsInCheck(t *testing.T) {
	home := t.TempDir()
	ws := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("YOLO_VERSION", "")
	write(t, filepath.Join(home, ".config", "yolo-jail", paths.UserConfigTOMLName), "")
	// `claude` needs `claude-auth` (loophole), so it is unadmittable from workspace scope.
	// `guardrails` is admitted.
	write(t, filepath.Join(ws, paths.WorkspaceConfigTOMLName), "packs = ['claude', 'guardrails']\n")

	cfg, err := LoadConfig(ws, true, nil)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	checkErrs, _ := ValidateConfig(cfg, ws, nil)
	if !anyContains(checkErrs, "claude") || !anyContains(checkErrs, "yolo pack add claude") {
		t.Fatalf("ValidateConfig errors = %v, want refusal naming claude and `yolo pack add claude`", checkErrs)
	}

	launchErrs, launchWarns := ValidateConfigForLaunch(cfg, ws, nil)
	if len(launchErrs) != 0 {
		t.Fatalf("ValidateConfigForLaunch errors = %v, want none for bare unadmittable pack (WP-D4)", launchErrs)
	}
	if !anyContains(launchWarns, "claude") || !anyContains(launchWarns, "yolo pack add claude") {
		t.Fatalf("ValidateConfigForLaunch warnings = %v, want loud skip warning for claude", launchWarns)
	}

	entries, ev, err := LoadEffectivePacks(ws, nil)
	if err != nil {
		t.Fatalf("LoadEffectivePacks: %v", err)
	}
	refused := outcomesByStatus(ev, WorkspacePackRefused)
	if len(refused) != 1 || refused[0].Name != "claude" {
		t.Fatalf("refused = %+v, want claude", refused)
	}
	for _, e := range entries {
		if e.Name == "claude" {
			t.Fatalf("unadmittable workspace pack claude leaked into effective packs: %+v", entries)
		}
	}
	foundGuardrails := false
	for _, e := range entries {
		if e.Name == "guardrails" {
			foundGuardrails = true
		}
	}
	if !foundGuardrails {
		t.Fatalf("admitted sibling guardrails was dropped when claude was skipped")
	}
}

func TestWorkspacePacksVetoKeyPolicy(t *testing.T) {
	t.Run("boolean false vetoes all workspace-only packs", func(t *testing.T) {
		home := t.TempDir()
		ws := t.TempDir()
		t.Setenv("HOME", home)
		t.Setenv("YOLO_VERSION", "")
		write(t, filepath.Join(home, ".config", "yolo-jail", paths.UserConfigTOMLName),
			"packs = ['pi']\nworkspace_packs = false\n")
		write(t, filepath.Join(ws, paths.WorkspaceConfigTOMLName),
			"packs = ['guardrails', 'pi']\n")

		entries, ev, err := LoadEffectivePacks(ws, nil)
		if err != nil {
			t.Fatalf("LoadEffectivePacks: %v", err)
		}
		vetoed := outcomesByStatus(ev, WorkspacePackVetoed)
		if len(vetoed) != 1 || vetoed[0].Name != "guardrails" {
			t.Fatalf("vetoed = %+v, want [guardrails]", vetoed)
		}
		// pi was also selected by user, so it stays active (and not vetoed).
		foundPi, foundGuardrails := false, false
		for _, e := range entries {
			if e.Name == "pi" {
				foundPi = true
			}
			if e.Name == "guardrails" {
				foundGuardrails = true
			}
		}
		if !foundPi || foundGuardrails {
			t.Fatalf("foundPi=%v foundGuardrails=%v, want true/false", foundPi, foundGuardrails)
		}
	})

	t.Run("per-pack map vetoes only named pack", func(t *testing.T) {
		home := t.TempDir()
		ws := t.TempDir()
		t.Setenv("HOME", home)
		t.Setenv("YOLO_VERSION", "")
		write(t, filepath.Join(home, ".config", "yolo-jail", paths.UserConfigTOMLName),
			"workspace_packs = { '*' = true, guardrails = false }\n")
		write(t, filepath.Join(ws, paths.WorkspaceConfigTOMLName),
			"packs = ['guardrails', 'chrome-devtools']\n")

		_, ev, err := LoadEffectivePacks(ws, nil)
		if err != nil {
			t.Fatalf("LoadEffectivePacks: %v", err)
		}
		vetoed := outcomesByStatus(ev, WorkspacePackVetoed)
		if len(vetoed) != 1 || vetoed[0].Name != "guardrails" {
			t.Fatalf("vetoed = %+v, want [guardrails]", vetoed)
		}
		admitted := ev.AdmittedEntries()
		if len(admitted) != 1 || admitted[0].Name != "chrome-devtools" {
			t.Fatalf("admitted = %+v, want [chrome-devtools]", admitted)
		}
	})

	t.Run("workspace_packs in workspace scope is refused", func(t *testing.T) {
		home := t.TempDir()
		ws := t.TempDir()
		t.Setenv("HOME", home)
		t.Setenv("YOLO_VERSION", "")
		write(t, filepath.Join(home, ".config", "yolo-jail", paths.UserConfigTOMLName), "")
		write(t, filepath.Join(ws, paths.WorkspaceConfigTOMLName), "workspace_packs = false\n")

		_, err := LoadConfig(ws, true, nil)
		if err == nil || !strings.Contains(err.Error(), "only your own config can set this") {
			t.Fatalf("LoadConfig error = %v, want a refusal saying only your own config can set it", err)
		}
	})
}

func TestWorkspacePacksApprovalBlockRenderedInChangeReport(t *testing.T) {
	home := t.TempDir()
	ws := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("YOLO_VERSION", "")
	write(t, filepath.Join(home, ".config", "yolo-jail", paths.UserConfigTOMLName), "")
	write(t, filepath.Join(ws, paths.WorkspaceConfigTOMLName), "packs = ['guardrails', 'chrome-devtools']\n")

	cfg, err := LoadConfig(ws, true, nil)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	_, err = CheckConfigChanges(ws, cfg, false, false, nil)
	var changed *ChangedNonInteractiveError
	if err == nil {
		t.Fatalf("expected ChangedNonInteractiveError on first non-interactive launch")
	}
	if !strings.Contains(err.Error(), "config changed") {
		t.Fatalf("unexpected error: %v", err)
	}
	if c, ok := err.(*ChangedNonInteractiveError); ok {
		changed = c
	} else {
		t.Fatalf("expected *ChangedNonInteractiveError, got %T: %v", err, err)
	}
	block := strings.Join(changed.WorkspacePacksBlock, "\n")
	for _, want := range []string{"Workspace packs:", "+ guardrails", "+ chrome-devtools", "blocked-tool shim grep", "MCP server chrome-devtools"} {
		if !strings.Contains(block, want) {
			t.Errorf("WorkspacePacksBlock missing %q:\n%s", want, block)
		}
	}
}

func TestWorkspacePacksShippedPartitionMatchesDesign(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("YOLO_VERSION", "")
	write(t, filepath.Join(home, ".config", "yolo-jail", paths.UserConfigTOMLName), "")

	admittedExpected := []string{"guardrails", "chrome-devtools", "opencode", "omp"}
	for _, name := range admittedExpected {
		ws := t.TempDir()
		write(t, filepath.Join(ws, paths.WorkspaceConfigTOMLName), "packs = ['"+name+"']\n")
		_, ev, err := LoadEffectivePacks(ws, nil)
		if err != nil {
			t.Fatalf("LoadEffectivePacks(%q): %v", name, err)
		}
		admitted := ev.AdmittedEntries()
		if len(admitted) != 1 || admitted[0].Name != name {
			t.Errorf("expected shipped pack %q to be workspace-admitted; got admitted=%+v outcomes=%+v errs=%v",
				name, admitted, ev.Outcomes, ev.StructuralErrors)
		}
	}

	unadmittableExpected := []string{
		"claude", "claude-auth", "pi", "codex", "codex-auth", "copilot", "copilot-auth",
		"wire-bridge", "github", "git", "journal", "aws", "aws-auth", "bedrock",
		"host-processes", "cgroup-delegate", "serial", "macos-log", "podman-workloads",
		"cerebras", "kilo", "zai",
	}
	for _, name := range unadmittableExpected {
		ws := t.TempDir()
		write(t, filepath.Join(ws, paths.WorkspaceConfigTOMLName), "packs = ['"+name+"']\n")
		_, ev, err := LoadEffectivePacks(ws, nil)
		if err != nil {
			t.Fatalf("LoadEffectivePacks(%q): %v", name, err)
		}
		refused := outcomesByStatus(ev, WorkspacePackRefused)
		if len(ev.AdmittedEntries()) != 0 || len(refused) != 1 || refused[0].Name != name {
			t.Errorf("expected shipped pack %q to be workspace-unadmittable; got admitted=%+v outcomes=%+v errs=%v",
				name, ev.AdmittedEntries(), ev.Outcomes, ev.StructuralErrors)
		}
	}
}

func TestWorkspaceGitPackLocalAdmissionAndRefusal(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	t.Setenv("YOLO_VERSION", "")
	write(t, filepath.Join(home, ".config", "yolo-jail", paths.UserConfigTOMLName), "")

	t.Run("admits jail-only git pack with local clone", func(t *testing.T) {
		ws := t.TempDir()
		localPack := t.TempDir()
		write(t, filepath.Join(localPack, "pack.toml"), "name = \"tillr-charters\"\n")
		write(t, filepath.Join(ws, paths.WorkspaceConfigTOMLName),
			"packs = [{ git = \"https://github.com/mschulkind-oss/tillr-charters\", ref = \"main\", local = "+fmt.Sprintf("%q", localPack)+" }]\n")

		entries, ev, err := LoadEffectivePacks(ws, nil)
		if err != nil {
			t.Fatalf("LoadEffectivePacks: %v", err)
		}
		if len(ev.StructuralErrors) != 0 {
			t.Fatalf("unexpected structural errors: %v", ev.StructuralErrors)
		}
		admitted := ev.AdmittedEntries()
		if len(admitted) != 1 || admitted[0].Name != "mschulkind-oss/tillr-charters" || admitted[0].Local != localPack {
			t.Fatalf("admitted = %+v, want mschulkind-oss/tillr-charters with local=%s", admitted, localPack)
		}
		if len(entries) == 0 || entries[0].WorkspaceFile == "" {
			t.Fatalf("expected admitted entry with WorkspaceFile set, got %+v", entries)
		}
	})

	t.Run("refuses git pack with machine-scope state", func(t *testing.T) {
		ws := t.TempDir()
		origin := gitPackRepo(t, map[string]string{
			"pack.toml": "name = \"bad-pack\"\n\n[[state]]\nat = \".bad-shared\"\nbecause = \"shared across workspaces\"\nscope = \"machine\"\n",
		}, nil)
		clone := filepath.Join(t.TempDir(), "clone")
		cmd := exec.Command("git", "clone", "-q", origin, clone)
		cmd.Env = testsupport.HermeticGitEnv(packsrc.CleanGitEnv(os.Environ()))
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git clone: %v\n%s", err, out)
		}
		store := &packsrc.Store{Dir: paths.PacksDir(), Getenv: noPackRoot}
		if err := store.SaveLocalCopyRecord(packsrc.LocalCopyDecision{
			Name: "acme/bad-pack", Ref: "main", Clone: clone, Copy: packsrc.CopyWorkingTree,
		}); err != nil {
			t.Fatalf("SaveLocalCopyRecord: %v", err)
		}
		write(t, filepath.Join(ws, paths.WorkspaceConfigTOMLName),
			"packs = [{ git = \"https://github.com/acme/bad-pack\", ref = \"main\", local = "+fmt.Sprintf("%q", clone)+" }]\n")

		_, ev, err := LoadEffectivePacks(ws, nil)
		if err != nil {
			t.Fatalf("LoadEffectivePacks: %v", err)
		}
		refused := outcomesByStatus(ev, WorkspacePackRefused)
		if len(ev.AdmittedEntries()) != 0 || len(refused) != 1 {
			t.Fatalf("expected WorkspacePackRefused, got admitted=%+v outcomes=%+v", ev.AdmittedEntries(), ev.Outcomes)
		}
	})
}

func TestWorkspaceStandaloneLocalPackAdmissionAndRefusal(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	t.Setenv("YOLO_VERSION", "")
	write(t, filepath.Join(home, ".config", "yolo-jail", paths.UserConfigTOMLName), "")

	t.Run("admits jail-only standalone local pack in yolo-jail.local.toml", func(t *testing.T) {
		ws := t.TempDir()
		localPack := t.TempDir()
		write(t, filepath.Join(localPack, "pack.toml"), "name = \"tillr-charters\"\n")
		write(t, filepath.Join(ws, WorkspaceLocalTOMLConfigName),
			"packs = [{ local = "+fmt.Sprintf("%q", localPack)+" }]\n")

		entries, ev, err := LoadEffectivePacks(ws, nil)
		if err != nil {
			t.Fatalf("LoadEffectivePacks: %v", err)
		}
		if len(ev.StructuralErrors) != 0 {
			t.Fatalf("unexpected structural errors: %v", ev.StructuralErrors)
		}
		admitted := ev.AdmittedEntries()
		if len(admitted) != 1 || admitted[0].LocalPath != localPack || admitted[0].WorkspaceFile != WorkspaceLocalTOMLConfigName {
			t.Fatalf("admitted = %+v, want LocalPath=%s WorkspaceFile=%s", admitted, localPack, WorkspaceLocalTOMLConfigName)
		}
		if len(entries) == 0 || entries[0].WorkspaceFile != WorkspaceLocalTOMLConfigName {
			t.Fatalf("expected admitted entry with WorkspaceFile set, got %+v", entries)
		}
	})

	t.Run("refuses standalone local pack with machine-scope state in yolo-jail.local.toml", func(t *testing.T) {
		ws := t.TempDir()
		localPack := t.TempDir()
		write(t, filepath.Join(localPack, "pack.toml"),
			"name = \"bad-local\"\n\n[[state]]\nat = \".bad-shared\"\nbecause = \"shared across workspaces\"\nscope = \"machine\"\n")
		write(t, filepath.Join(ws, WorkspaceLocalTOMLConfigName),
			"packs = [{ local = "+fmt.Sprintf("%q", localPack)+" }]\n")

		_, ev, err := LoadEffectivePacks(ws, nil)
		if err != nil {
			t.Fatalf("LoadEffectivePacks: %v", err)
		}
		refused := outcomesByStatus(ev, WorkspacePackRefused)
		if len(ev.AdmittedEntries()) != 0 || len(refused) != 1 {
			t.Fatalf("expected WorkspacePackRefused, got admitted=%+v outcomes=%+v", ev.AdmittedEntries(), ev.Outcomes)
		}
	})

	t.Run("rejects standalone local pack in shared yolo-jail.toml", func(t *testing.T) {
		ws := t.TempDir()
		localPack := t.TempDir()
		write(t, filepath.Join(localPack, "pack.toml"), "name = \"tillr-charters\"\n")
		write(t, filepath.Join(ws, paths.WorkspaceConfigTOMLName),
			"packs = [{ local = "+fmt.Sprintf("%q", localPack)+" }]\n")

		_, ev, err := LoadEffectivePacks(ws, nil)
		if err != nil {
			t.Fatalf("LoadEffectivePacks: %v", err)
		}
		if len(ev.AdmittedEntries()) != 0 || len(ev.StructuralErrors) == 0 || !strings.Contains(ev.StructuralErrors[0], "--project-local") {
			t.Fatalf("expected structural error pointing to --project-local, got admitted=%+v errs=%v", ev.AdmittedEntries(), ev.StructuralErrors)
		}
	})
}
