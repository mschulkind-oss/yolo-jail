package run

// jailrootplugin_test.go pins how a jail delivers a Claude Code MOD in Claude's own shape: a pack
// whose root IS the plugin (.claude-plugin/plugin.json) and whose only component is a
// hooks/hooks.json naming a hooks module, with no skills/ folder at all
// (docs/research/claude-code-mods-management.md, G10).
//
// The host composition writes such a plugin before it looks at sources
// (hostskills.writeLayer), while the jail attached a root plugin only to the pack's skills
// sources, so a pack with no skills/ folder reached `yolo host apply` whole and no jail at all.
// The two notches delivering one pack differently is what the 2026-09-28 parity ruling removed
// (docs/plans/notch-convergence.md#7-decision-ledger).
//
// Driven through stagePacks and refreshJailBriefings, the launch's own staging path, for the
// reason skillcollision_test.go gives: a test of jailSkillSources alone stays green with the
// call site deleted.

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/jailcontent"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

// rootModFiles is a mod as Claude Code's own tutorial lays it out: a manifest declaring no
// component, and a hooks/hooks.json carrying a command hook and a `modules` entry naming the
// JavaScript hooks module beside it. Delivered, it passes `claude plugin validate` (2.1.288, with
// warnings for the missing version and author and for yolo's marker), which lists the module's
// `hooks: session.start` and `calls: $.ui.status`.
var rootModFiles = map[string]string{
	".claude-plugin/plugin.json": `{"name":"first-mod","description":"a mod in Claude Code's own shape"}`,
	"hooks/hooks.json": `{"hooks":{"PostToolUse":[{"matcher":"Write","hooks":[` +
		`{"type":"command","command":"echo written"}]}]},"modules":["./register.js"]}`,
	"hooks/register.js": "export function register(on) {\n  on(\"session.start\", ($) => {\n" +
		"    $.ui.status(\"first-mod is loaded\");\n  });\n}\n",
}

// writeRootMod writes the mod at <base>/<dir> with the given pack.json ("" writes none) and the
// manifest name `name`, and returns the `packs` entry naming it.
func writeRootMod(t *testing.T, base, dir, name, packJSON string) string {
	t.Helper()
	root := filepath.Join(base, dir)
	for rel, body := range rootModFiles {
		if rel == ".claude-plugin/plugin.json" {
			body = strings.Replace(body, `"first-mod"`, `"`+name+`"`, 1)
		}
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if packJSON != "" {
		writePack(t, root, packJSON)
	}
	return `{"source":"file://` + root + `","name":"` + dir + `"}`
}

// assertModDeliveredWhole checks every file of the mod sits under dest/<name>, byte for byte,
// except the manifest, which carries yolo's ownership marker beside the mod's own fields.
func assertModDeliveredWhole(t *testing.T, dest, name string) {
	t.Helper()
	for rel, body := range rootModFiles {
		got, err := os.ReadFile(filepath.Join(dest, name, filepath.FromSlash(rel)))
		if err != nil {
			t.Errorf("the mod's %s did not reach the jail's skills folder: %v", rel, err)
			continue
		}
		if rel == ".claude-plugin/plugin.json" {
			var m map[string]any
			if err := json.Unmarshal(got, &m); err != nil {
				t.Fatalf("the delivered manifest does not parse: %v", err)
			}
			if m["name"] != name || m["x-yolo-managed-by"] != "yolo-jail" {
				t.Errorf("the delivered manifest lost its name or lacks yolo's marker: %v", m)
			}
			continue
		}
		if string(got) != body {
			t.Errorf("the mod's %s arrived changed:\n%s", rel, got)
		}
	}
}

// A NAMESPACED pack whose root is a mod, with no skills/ folder, reaches the jail whole: the mod
// lands at ~/.claude/skills/first-mod/, its hooks module included, exactly as the host writes it.
// Three shapes: the pack declaring the destination itself, the pack declaring only its tier, and
// (MOD-D1) a manifest-less root plugin repository with no pack.json/pack.toml at all.
func TestAJailDeliversARootModWithNoSkillsFolder(t *testing.T) {
	for _, tc := range []struct{ name, packJSON string }{
		{"declaring its destination", `{"name":"first-mod","skills_tier":"namespaced",` +
			`"contributes":[{"kind":"skills","into":".claude/skills"}]}`},
		{"declaring only its tier", `{"name":"first-mod","skills_tier":"namespaced"}`},
		{"manifest-less root plugin", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := packHome(t)
			writeUserPacks(t, home, `["claude",`+writeRootMod(t, t.TempDir(), "first-mod", "first-mod", tc.packJSON)+`]`)
			staging, _ := stageJailSkills(t, goldenOptions(t.TempDir(), home), "yolo-test-g10-ns")
			assertModDeliveredWhole(t, filepath.Join(staging, jailcontent.SkillStagingName("claude")), "first-mod")
		})
	}
}

// THE FLAT DEFAULT STILL HOLDS FOR MANIFESTED PACKS (PN-D14, MOD-D1): a manifested pack that
// omits `skills_tier` or sets `skills_tier = "flat"` stays flat, and a flat skills folder can
// carry a plugin's skills and nothing else (hostskills.deliverPluginFlat). So the mod does not
// arrive — and the launch SAYS so, naming the hooks that cannot and the setting that would carry
// them. The setting has to read as it does at the host: a detail holding a double quote is
// printed Go-quoted here (displaySafe), so `"skills_tier"` reached the launch as `\"skills_tier\"`.
func TestAJailNamesAFlatRootModThatCannotArrive(t *testing.T) {
	for _, tc := range []struct{ name, packJSON string }{
		{"omitted skills_tier", `{"name":"first-mod"}`},
		{"explicit flat skills_tier", `{"name":"first-mod","skills_tier":"flat"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := packHome(t)
			writeUserPacks(t, home, `["claude",`+writeRootMod(t, t.TempDir(), "first-mod", "first-mod", tc.packJSON)+`]`)
			staging, said := stageJailSkills(t, goldenOptions(t.TempDir(), home), "yolo-test-g10-flat")
			dest := filepath.Join(staging, jailcontent.SkillStagingName("claude"))
			if _, err := os.Stat(filepath.Join(dest, "first-mod")); !os.IsNotExist(err) {
				t.Errorf("a flat pack's mod was copied whole into the jail's skills folder (%v)", err)
			}
			if _, err := os.Stat(filepath.Join(dest, "hooks")); !os.IsNotExist(err) {
				t.Errorf("a flat pack's mod spilled its hooks/ into the jail's skills folder (%v)", err)
			}
			for _, want := range []string{"Skills:", "first-mod:hooks", "cannot arrive", "~/.claude/skills",
				"set `skills_tier` to `namespaced` in pack first-mod's pack.json"} {
				if !strings.Contains(said, want) {
					t.Errorf("the launch did not say %q about the mod a flat pack cannot deliver:\n%s", want, said)
				}
			}
			if strings.Contains(said, `\"`) {
				t.Errorf("the launch printed a refusal Go-quoted, its fix backslash-escaped:\n%s", said)
			}
		})
	}
}

// MANIFEST-LESS ROOT PLUGINS ONLY (MOD-D1): a manifest-less pack whose root has NO
// .claude-plugin/plugin.json stays flat even when it holds a plugin nested under skills/<name>/.
func TestAJailKeepsAManifestlessPackWithANestedPluginFlat(t *testing.T) {
	home := packHome(t)
	root := filepath.Join(t.TempDir(), "nested-wrap")
	for rel, body := range rootModFiles {
		p := filepath.Join(root, "skills", "first-mod", filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeUserPacks(t, home, `["claude",{"source":"file://`+root+`","name":"nested-wrap"}]`)
	staging, said := stageJailSkills(t, goldenOptions(t.TempDir(), home), "yolo-test-mod-d1-nested")
	dest := filepath.Join(staging, jailcontent.SkillStagingName("claude"))
	if _, err := os.Stat(filepath.Join(dest, "first-mod")); !os.IsNotExist(err) {
		t.Errorf("a manifest-less pack's nested plugin was copied whole into the jail's skills folder (%v)", err)
	}
	for _, want := range []string{"first-mod:hooks", "cannot arrive"} {
		if !strings.Contains(said, want) {
			t.Errorf("the launch did not say %q about the nested plugin in a flat manifest-less pack:\n%s", want, said)
		}
	}
}

// Copy the actual test binary outside cmd/go's work tree and invoke the real two-subtest caller in
// a fresh process. That makes its first Embedded call independent of the parent test binary's cache.
func TestAJailRefusesARootModWhoseNameIsAPathFirstCall(t *testing.T) {
	const childEnv = "YOLO_TEST_JAIL_ROOT_MOD_EXTERNAL_FIRSTCALL"
	if os.Getenv(childEnv) == "1" {
		return
	}

	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	source, err := os.Open(executable)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	info, err := source.Stat()
	if err != nil {
		t.Fatal(err)
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	copyPath := filepath.Join(dir, "jailroot-first-call.test")
	copy, err := os.OpenFile(copyPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, info.Mode().Perm())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(copy, source); err != nil {
		copy.Close()
		t.Fatal(err)
	}
	if err := copy.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(copyPath, info.Mode().Perm()); err != nil {
		t.Fatal(err)
	}

	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, copyPath,
		"-test.run=^TestAJailRefusesARootModWhoseNameIsAPath(FirstCall)?$", "-test.count=1", "-test.timeout=50s")
	cmd.Dir = cwd
	cmd.Env = make([]string, 0, len(os.Environ())+1)
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(entry, childEnv+"=") {
			cmd.Env = append(cmd.Env, entry)
		}
	}
	cmd.Env = append(cmd.Env, childEnv+"=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("fresh external test binary failed (%v):\n%s", err, out)
	}
}

// THE RESERVED CHILD STILL HOLDS on the new path: a mod that calls itself `synced`, the name
// packs/claude reserves for Claude Code's sync root, is withheld from ~/.claude/skills and said.
func TestAJailWithholdsARootModUnderAReservedName(t *testing.T) {
	home := packHome(t)
	writeUserPacks(t, home, `["claude",`+writeRootMod(t, t.TempDir(), "sync-mod", "synced",
		`{"name":"sync-mod","skills_tier":"namespaced"}`)+`]`)
	staging, said := stageJailSkills(t, goldenOptions(t.TempDir(), home), "yolo-test-g10-reserved")
	dest := filepath.Join(staging, jailcontent.SkillStagingName("claude"))
	if _, err := os.Lstat(filepath.Join(dest, "synced")); !os.IsNotExist(err) {
		t.Errorf("a mod named for the reserved child reached the jail's ~/.claude/skills (%v)", err)
	}
	for _, want := range []string{"synced", "pack sync-mod", "withheld"} {
		if !strings.Contains(said, want) {
			t.Errorf("the launch did not say %q about the withheld mod:\n%s", want, said)
		}
	}
}

// THE AUDIENCE STILL HOLDS: a pack that addresses its skills to one agent sends its root mod to
// that agent's destination only, as it would had its skills/ folder existed for the mod to ride.
func TestAJailSendsARootModOnlyToTheAgentItsPackAddresses(t *testing.T) {
	home := packHome(t)
	base := t.TempDir()
	writeUserPacks(t, home, "["+agentSkillsPack(t, base, "alphacli")+`,"claude",`+
		writeRootMod(t, base, "first-mod", "first-mod", `{"name":"first-mod","skills_tier":"namespaced",`+
			`"contributes":[{"kind":"skills","agents":["claude"]}]}`)+`]`)
	staging, _ := stageJailSkills(t, goldenOptions(t.TempDir(), home), "yolo-test-g10-audience")
	assertModDeliveredWhole(t, filepath.Join(staging, jailcontent.SkillStagingName("claude")), "first-mod")
	if _, err := os.Stat(filepath.Join(staging, jailcontent.SkillStagingName("alphacli"), "first-mod")); !os.IsNotExist(err) {
		t.Errorf("a mod whose pack addresses its skills to claude reached alphacli's skills folder (%v)", err)
	}
}

// A MOD'S NAME IS ONE FOLDER: the staging joins the manifest's name onto a scratch skills dir in
// the HOST's temp dir, so "../../<x>" used to land in that temp dir itself, outside everything the
// staging owns, and "synced/<x>" inside the child packs/claude reserves. Both are refused, and the
// launch names the rename to make.
func TestAJailRefusesARootModWhoseNameIsAPath(t *testing.T) {
	// Load the process-lifetime embedded tree before either subtest redirects TMPDIR. An external
	// test binary keys its shared cache from TMPDIR, so loading it inside the first fixture would
	// leave the second subtest holding Pack.Roots in that fixture's directory after cleanup.
	if packs := packload.Embedded(); len(packs) == 0 {
		t.Fatalf("Embedded() is empty: %v", packload.EmbeddedProblems())
	}

	for _, tc := range []struct{ label, name string }{
		{"leaving the staging", "../../zz-escaped-mod"},
		{"entering a reserved child", "synced/planted"},
	} {
		name := tc.name
		t.Run(tc.label, func(t *testing.T) {
			home := packHome(t)
			tmp := t.TempDir()
			mods := t.TempDir()
			t.Setenv("TMPDIR", tmp)
			writeUserPacks(t, home, `["claude",`+writeRootMod(t, mods, "first-mod", name,
				`{"name":"first-mod","skills_tier":"namespaced"}`)+`]`)
			staging, said := stageJailSkills(t, goldenOptions(t.TempDir(), home), "yolo-test-g10-pathname")
			for _, p := range []string{
				filepath.Join(tmp, "zz-escaped-mod"),
				filepath.Join(staging, jailcontent.SkillStagingName("claude"), "synced", "planted"),
			} {
				if _, err := os.Lstat(p); !os.IsNotExist(err) {
					t.Errorf("a mod named %q was written to %s (%v)", name, p, err)
				}
			}
			for _, want := range []string{"Skills:", "not a plain folder name",
				"set `name` in its .claude-plugin/plugin.json to one with no `/` and no `..`"} {
				if !strings.Contains(said, want) {
					t.Errorf("the launch did not say %q about a mod named %q:\n%s", want, name, said)
				}
			}
			// The mod's own name is quoted on purpose (quoteSafe); the refusal after it is not.
			if strings.Contains(said, `\"`) {
				t.Errorf("the launch printed the rename Go-quoted, backslash-escaped:\n%s", said)
			}
		})
	}
}

// A manifest-less skills-only root Claude plugin (.claude-plugin/plugin.json + skills/ with no
// non-skill components) stays flat everywhere—including claude—while one WITH components (e.g.
// hooks/hooks.json) delivers whole to claude and unpacks its skills flat for agy/pi/codex.
func TestAJailDeliversAManifestLessRootPluginSkillsFlatToNonPluginAgents(t *testing.T) {
	t.Run("skills-only stays flat everywhere", func(t *testing.T) {
		home := packHome(t)
		root := filepath.Join(t.TempDir(), "matt-craft")
		files := map[string]string{
			".claude-plugin/plugin.json":   `{"name":"matt-craft","skills":"./skills"}`,
			"skills/design-doc/SKILL.md":   "---\nname: design-doc\n---\nDesign doc.\n",
			"skills/vantage-docs/SKILL.md": "---\nname: vantage-docs\n---\nVantage docs.\n",
		}
		for rel, body := range files {
			p := filepath.Join(root, filepath.FromSlash(rel))
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		entry := `{"source":"file://` + root + `","name":"matt-craft"}`
		writeUserPacks(t, home, `["claude","agy","pi","codex",`+entry+`]`)
		staging, said := stageJailSkills(t, goldenOptions(t.TempDir(), home), "yolo-test-root-plugin-flat")

		for _, agent := range []string{"claude", "agy", "pi", "codex"} {
			dest := filepath.Join(staging, jailcontent.SkillStagingName(agent))
			for _, skill := range []string{"design-doc", "vantage-docs"} {
				if _, err := os.Stat(filepath.Join(dest, skill, "SKILL.md")); err != nil {
					t.Errorf("%s did not receive flat skill %s: %v\nsaid:\n%s", agent, skill, err, said)
				}
			}
			if _, err := os.Stat(filepath.Join(dest, "matt-craft")); !os.IsNotExist(err) {
				t.Errorf("%s received nested matt-craft/ plugin dir instead of flat skills (%v)", agent, err)
			}
		}
	})

	t.Run("with components delivers whole to claude and flat to non-plugin agents", func(t *testing.T) {
		home := packHome(t)
		root := filepath.Join(t.TempDir(), "root-mod")
		files := map[string]string{
			".claude-plugin/plugin.json": `{"name":"root-mod","skills":"./skills"}`,
			"hooks/hooks.json":           `{"hooks":{}}`,
			"skills/design-doc/SKILL.md": "---\nname: design-doc\n---\nDesign doc.\n",
		}
		for rel, body := range files {
			p := filepath.Join(root, filepath.FromSlash(rel))
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		entry := `{"source":"file://` + root + `","name":"root-mod"}`
		writeUserPacks(t, home, `["claude","agy","pi","codex",`+entry+`]`)
		staging, said := stageJailSkills(t, goldenOptions(t.TempDir(), home), "yolo-test-root-mod-mixed")

		claudeDest := filepath.Join(staging, jailcontent.SkillStagingName("claude"))
		if _, err := os.Stat(filepath.Join(claudeDest, "root-mod", ".claude-plugin", "plugin.json")); err != nil {
			t.Errorf("claude did not receive whole plugin tree: %v\nsaid:\n%s", err, said)
		}
		for _, agent := range []string{"agy", "pi", "codex"} {
			dest := filepath.Join(staging, jailcontent.SkillStagingName(agent))
			if _, err := os.Stat(filepath.Join(dest, "design-doc", "SKILL.md")); err != nil {
				t.Errorf("%s did not receive flat skill design-doc: %v", agent, err)
			}
			if _, err := os.Stat(filepath.Join(dest, "root-mod")); !os.IsNotExist(err) {
				t.Errorf("%s received nested root-mod/ plugin dir instead of flat skills (%v)", agent, err)
			}
		}
	})
}
