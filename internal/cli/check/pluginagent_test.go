package check

// pluginagent_test.go drives the host's skills composition through `yolo check` with the real
// claude and pi packs (pack-naming second review, major 3). A whole wrapped plugin's inner skill
// `review` meets a bare pack's `review`: pi lists the inner skill by its own name, so the clash is
// refused at pi's skills dir; Claude Code shows it as /<plugin>:review, so Claude's dir is clean.
// The agent comes from the shipped packs' own `skills` contributions (compose.go, `d.Agent =
// c.Agent`), which this test fails without.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFixtureFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for rel, body := range files {
		path := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCheckRefusesAPluginsInnerSkillAtPiButNotAtClaude(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	cfg := filepath.Join(home, ".config", "yolo-jail")
	both := `{"kind":"skills","from":"skills","agents":["claude","pi"]}`
	writeFixtureFiles(t, filepath.Join(cfg, "packs"), map[string]string{
		"kit/pack.json": `{"skills_tier":"namespaced","contributes":[` + both + `]}`,
		"kit/skills/kit/.claude-plugin/plugin.json": `{"name":"kit"}`,
		"kit/skills/kit/skills/rev/SKILL.md":        "---\nname: review\n---\nR.\n",
		"other/pack.json":                           `{"contributes":[` + both + `]}`,
		"other/skills/review/SKILL.md":              "---\nname: review\n---\nO.\n",
	})
	writeFixtureFiles(t, cfg, map[string]string{"config.toml": `packs = ["claude", "pi", "local/kit", ` +
		`{ pack = "local/other", bare = true }]` + "\n"})

	_, out := runSectionPacks()
	var clashes []string
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, `deliver the name "review"`) {
			clashes = append(clashes, line)
		}
	}
	if len(clashes) != 1 || !strings.Contains(clashes[0], filepath.Join(".pi", "agent", "skills")) {
		t.Fatalf("want exactly one clash on review, at pi's skills dir; got %q in:\n%s", clashes, out)
	}
	if strings.Contains(out, "packs/trees") || !strings.Contains(out, "`yolo pack remove ") {
		t.Errorf("want no store SHA path and a concrete `yolo pack remove`:\n%s", out)
	}
}

// ONE COLLIDING SKILL, FOUR AGENT DIRECTORIES, ONE `yolo check`: two bare packs from a
// `[pack_sources]` entry both ship `dup` to the claude, codex, copilot and pi skills directories.
// The check reports it once, with every directory on that one entry, the concrete `yolo config set`
// and `yolo pack remove` commands, and the pack-relative source path.
func TestCheckGroupsOneCollisionAcrossAgentDirs(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	cfg := filepath.Join(home, ".config", "yolo-jail")
	src := filepath.Join(t.TempDir(), "dots")
	files := map[string]string{}
	for _, name := range []string{"one", "two"} {
		files[name+"/pack.json"] = `{"contributes":[{"kind":"skills","from":"skills",` +
			`"agents":["claude","codex","copilot","pi"]}]}`
		files[name+"/skills/dup/SKILL.md"] = "---\nname: dup\n---\n" + name + "\n"
	}
	writeFixtureFiles(t, src, files)
	writeFixtureFiles(t, cfg, map[string]string{"config.toml": `packs = ["claude", "codex", "copilot", "pi", ` +
		`"dots/one", "dots/two"]` + "\n[pack_sources.dots]\npath = \"" + src + "\"\nbare = true\n"})

	_, out := runSectionPacks()
	if n := strings.Count(out, `deliver the name "dup"`); n != 1 {
		t.Fatalf("the collision is reported %d times, want once:\n%s", n, out)
	}
	for _, rel := range []string{".claude/skills", ".codex/skills", ".copilot/skills", ".pi/agent/skills"} {
		if n := strings.Count(out, filepath.Join(home, rel)); n != 1 {
			t.Errorf("%s appears %d times, want once on the grouped entry:\n%s", rel, n, out)
		}
	}
	for _, want := range []string{
		"skills/dup",
		"yolo config set pack_sources.dots.bare false --user",
		"`yolo pack remove dots/one`",
		"`yolo pack remove dots/two`",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the check does not say %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "packs/trees") {
		t.Errorf("the check leaks the pack store's SHA cache path:\n%s", out)
	}
}
