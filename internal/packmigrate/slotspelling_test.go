package packmigrate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

func TestRewriteSlotSpellingsAgentPack(t *testing.T) {
	src := `# My custom agent pack.
name = "my-agent"

[[briefing]]
# Keep this comment.
after = "host:.my/AGENTS.md"
agent = "my-agent"
into = ".my/AGENTS.md"

[[skills]]
agent = "my-agent"
into = ".my/skills"
project_dirs = [".my/skills"]

[[files]]
agent = "my-agent"
into = ".my/plugins"
expects = ["index.ts"]
`
	res, err := RewriteSlotSpellings([]byte(src))
	if err != nil {
		t.Fatalf("RewriteSlotSpellings: %v", err)
	}
	if res == nil {
		t.Fatal("expected a rewrite, got nil")
	}
	if res.Exposes != 3 || res.LiftedName != "my-agent" {
		t.Fatalf("got Exposes=%d LiftedName=%q, want 3 and my-agent", res.Exposes, res.LiftedName)
	}
	got := string(res.Manifest)
	for _, want := range []string{
		`agent = "my-agent"`,
		`[[exposes]]`,
		`name = "briefing"`,
		`name = "skills"`,
		`name = "files"`,
		`accepts = "tree"`,
		`# Keep this comment.`,
		`# My custom agent pack.`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("rewritten pack.toml missing %q:\n%s", want, got)
		}
	}
	// Idempotent: a second pass finds nothing to rewrite.
	again, err := RewriteSlotSpellings(res.Manifest)
	if err != nil {
		t.Fatalf("second RewriteSlotSpellings: %v", err)
	}
	if again != nil {
		t.Fatalf("expected nil on already-migrated manifest, got %+v", again)
	}
}

func TestRewriteSlotSpellingsContentPackAndApply(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "briefing"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "skills", "demo"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "pi-ext"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "briefing", "claude.md"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "skills", "demo", "SKILL.md"), []byte("---\nname: demo\ndescription: d\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "pi-ext", "index.ts"), []byte("export default {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	manifest := `name = "my-content"

# Claude-only briefing.
[[briefing]]
agents = ["claude"]
from = "briefing/claude.md"

[[skills]]
agents = ["claude", "pi"]

[[files]]
agents = ["pi"]
from = "pi-ext"
`
	if err := os.WriteFile(filepath.Join(dir, packdecl.ManifestTOMLName), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}

	m, err := Plan(dir, Options{})
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	if err := Apply(m); err != nil {
		t.Fatalf("Apply: %v", err)
	}

	afterBytes, err := os.ReadFile(filepath.Join(dir, packdecl.ManifestTOMLName))
	if err != nil {
		t.Fatal(err)
	}
	after := string(afterBytes)
	for _, want := range []string{
		`# Claude-only briefing.`,
		`to = "claude/briefing"`,
		`to = ["claude/skills", "pi/skills"]`,
		`to = "pi/packages"`,
	} {
		if !strings.Contains(after, want) {
			t.Errorf("migrated pack.toml missing %q:\n%s", want, after)
		}
	}
	if strings.Contains(after, "agents =") {
		t.Errorf("migrated pack.toml still contains legacy agents:\n%s", after)
	}

	p, problems := packload.LoadDir(dir, "")
	if len(problems) != 0 || p == nil {
		t.Fatalf("LoadDir after migration: problems=%v", problems)
	}
}

func TestRewriteSlotSpellingsRefusesMultipleAgents(t *testing.T) {
	src := `name = "two-agents"

[[briefing]]
agent = "alpha"
into = ".alpha/AGENTS.md"

[[skills]]
agent = "beta"
into = ".beta/skills"
`
	_, err := RewriteSlotSpellings([]byte(src))
	if err == nil || !strings.Contains(err.Error(), "two different agents") {
		t.Fatalf("expected refusal for two different agents, got: %v", err)
	}
}
