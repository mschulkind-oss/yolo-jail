package jailcontent

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/jailcontent/builtinskills"
)

// repoBuiltinSkillsDir is the checkout's live builtinskills tree (tests run in
// the package directory).
func repoBuiltinSkillsDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.Abs(filepath.Join("builtinskills"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); err != nil {
		t.Skipf("no checkout tree at %s: %v", dir, err)
	}
	return dir
}

// TestBuiltinSkillsEmbedMatchesTree is the sync guard for embed.go's EXPLICIT
// skill list: every skill dir on disk (a non-hidden subdir with a SKILL.md)
// must exist in the embed with byte-identical recursive contents, and vice
// versa. Adding a new built-in skill without extending the go:embed directive
// fails here. Mirrors internal/packload/TestEmbedMatchesTree (which lived in
// internal/loopholes while `bundled_loopholes/` was a channel, and moved with the
// embed when that channel was deleted on 2026-08-19).
func TestBuiltinSkillsEmbedMatchesTree(t *testing.T) {
	treeRoot := repoBuiltinSkillsDir(t)

	treeFiles := map[string][]byte{}
	entries, err := os.ReadDir(treeRoot)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if !e.IsDir() || e.Name()[0] == '.' {
			continue
		}
		if _, err := os.Stat(filepath.Join(treeRoot, e.Name(), "SKILL.md")); err != nil {
			continue // not a skill dir
		}
		err := filepath.WalkDir(filepath.Join(treeRoot, e.Name()), func(p string, d fs.DirEntry, werr error) error {
			if werr != nil || d.IsDir() {
				return werr
			}
			rel, rerr := filepath.Rel(treeRoot, p)
			if rerr != nil {
				return rerr
			}
			b, rerr := os.ReadFile(p)
			if rerr != nil {
				return rerr
			}
			treeFiles[filepath.ToSlash(rel)] = b
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(treeFiles) == 0 {
		t.Fatal("found no skill files in the checkout tree — test is broken")
	}

	if err := filepath.WalkDir(filepath.Join(treeRoot, "templates"), func(p string, d fs.DirEntry, werr error) error {
		if werr != nil || d.IsDir() {
			return werr
		}
		rel, rerr := filepath.Rel(treeRoot, p)
		if rerr != nil {
			return rerr
		}
		b, rerr := os.ReadFile(p)
		if rerr != nil {
			return rerr
		}
		treeFiles[filepath.ToSlash(rel)] = b
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	embedFiles := map[string][]byte{}
	err = fs.WalkDir(builtinskills.FS, ".", func(p string, d fs.DirEntry, werr error) error {
		if werr != nil || d.IsDir() {
			return werr
		}
		b, rerr := fs.ReadFile(builtinskills.FS, p)
		if rerr != nil {
			return rerr
		}
		embedFiles[p] = b
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	var treeNames, embedNames []string
	for k := range treeFiles {
		treeNames = append(treeNames, k)
	}
	for k := range embedFiles {
		embedNames = append(embedNames, k)
	}
	sort.Strings(treeNames)
	sort.Strings(embedNames)
	if !reflect.DeepEqual(treeNames, embedNames) {
		t.Fatalf("embed/tree file sets differ (extend embed.go's go:embed list?)\ntree:  %v\nembed: %v", treeNames, embedNames)
	}
	for _, name := range treeNames {
		if !bytes.Equal(treeFiles[name], embedFiles[name]) {
			t.Errorf("embed/tree bytes differ for %s", name)
		}
	}
}

// TestBuiltinSkillSuiteIsGeneralPurpose keeps repository-specific developer
// instructions out of the globally staged built-in suite. Repository guidance
// belongs in a workspace briefing or a pack, where every workspace can opt in.
func TestBuiltinSkillSuiteIsGeneralPurpose(t *testing.T) {
	entries, err := fs.ReadDir(builtinskills.FS, ".")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, entry := range entries {
		if entry.IsDir() && entry.Name() != "templates" {
			got = append(got, entry.Name())
		}
	}
	sort.Strings(got)
	want := []string{"configuring-the-jail", "diagnosing-the-jail", "explaining-what-happened"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("built-in skills = %v, want %v", got, want)
	}
}

// maxDescBytes caps each shipped skill description. Descriptions are always-on
// context (only name+description load until a skill triggers), so this is a CI
// budget contract, replacing the old self-referential const-byte pin.
const maxDescBytes = 280

// maxFleetDescBytes bounds the SUM of built-in descriptions — a guard on OUR
// additions only (host user-level skills add their own always-on descriptions,
// which this cannot bound). Keep new built-ins tight or justify raising it.
const maxFleetDescBytes = 1400

// TestSkillFrontmatter enforces the shipped-skill contract with stdlib parsing
// only (no YAML dep — vendor/ is hermetic; a new module would break the image
// build while go test passes): valid name+description, name == dir name, no
// angle brackets, description within the per-skill and fleet byte budgets.
func TestSkillFrontmatter(t *testing.T) {
	entries, err := fs.ReadDir(builtinskills.FS, ".")
	if err != nil {
		t.Fatal(err)
	}
	total := 0
	seen := 0
	for _, e := range entries {
		if !e.IsDir() || e.Name() == "templates" {
			continue
		}
		dir := e.Name()
		raw, err := fs.ReadFile(builtinskills.FS, dir+"/SKILL.md")
		if err != nil {
			t.Errorf("skill %q has no SKILL.md: %v", dir, err)
			continue
		}
		seen++
		name, desc := parseFrontmatter(t, dir, string(raw))
		if name != dir {
			t.Errorf("skill %q: frontmatter name %q must equal dir name", dir, name)
		}
		if desc == "" {
			t.Errorf("skill %q: empty description", dir)
		}
		if strings.ContainsAny(desc, "<>") {
			t.Errorf("skill %q: description contains angle brackets", dir)
		}
		if n := len(desc); n > maxDescBytes {
			t.Errorf("skill %q: description %d bytes exceeds cap %d", dir, n, maxDescBytes)
		}
		total += len(desc)
	}
	if seen == 0 {
		t.Fatal("no built-in skills found — test is broken")
	}
	if total > maxFleetDescBytes {
		t.Errorf("built-in description fleet %d bytes exceeds budget %d (keep new skills tight)", total, maxFleetDescBytes)
	}
}

// parseFrontmatter extracts the name and description from a SKILL.md's leading
// `---`-delimited YAML block using plain string ops (the frontmatter we ship is
// a flat set of single-line key: value pairs — no nesting, no multiline).
func parseFrontmatter(t *testing.T, dir, content string) (name, desc string) {
	t.Helper()
	if !strings.HasPrefix(content, "---\n") {
		t.Errorf("skill %q: missing leading frontmatter fence", dir)
		return "", ""
	}
	rest := content[len("---\n"):]
	end := strings.Index(rest, "\n---\n")
	if end < 0 {
		t.Errorf("skill %q: unterminated frontmatter", dir)
		return "", ""
	}
	for _, line := range strings.Split(rest[:end], "\n") {
		key, val, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		switch strings.TrimSpace(key) {
		case "name":
			name = strings.TrimSpace(val)
		case "description":
			trimmed := strings.TrimSpace(val)
			if !strings.HasPrefix(trimmed, `"`) || !strings.HasSuffix(trimmed, `"`) {
				if strings.Contains(trimmed, ": ") {
					t.Errorf("skill %q: unquoted description contains ': ', which breaks YAML frontmatter parsers in agy/claude/copilot", dir)
				}
			}
			desc = strings.Trim(trimmed, `"`)
		}
	}
	return name, desc
}

// TestTheJailSkillTellsTheTruthAboutTheBrokeredKeysAndTheLocalFile pins two things the
// configuring-the-jail skill tells every agent (docs/reference/workspace-widening.md, What the agent is told). A
// brokered loophole's switch is the human's, but its `brokered.<source>.repos` list is a
// workspace key the agent may write, approved at the next fresh launch. And the local file is
// NOT git-ignored by yolo, which adds only `.yolo/` to a project's .gitignore: an agent told it
// was would trust `git add -A` to leave a private repository name out of a commit.
func TestTheJailSkillTellsTheTruthAboutTheBrokeredKeysAndTheLocalFile(t *testing.T) {
	raw, err := fs.ReadFile(builtinskills.FS, "configuring-the-jail/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	flat := strings.Join(strings.Fields(string(raw)), " ")
	for _, want := range []string{
		"each repository is a `[repos.<name>]` table, `repo = \"github.com/OWNER/REPO\"`, a workspace key you may write",
		"Write it with `yolo request repos <name> github.com/OWNER/REPO`",
		"ask the human to run the same command on the host",
		"`yolo config apply` on the host in this workspace",
		"Approval is still required; this check never approves a change.",
		"`yolo config apply` uses the launch's same approval gate;",
		"approved read-only and user-scope read-write mounts under `/ctx`, and a running GitHub broker's repository scope, can apply live",
		"a running broker that supports live scope takes the change at its next request",
		"It never restarts the jail or offers to do so.",
		"yolo does not git-ignore it",
		"`git check-ignore yolo-jail.local.toml`",
	} {
		if !strings.Contains(flat, want) {
			t.Errorf("the configuring-the-jail skill lacks %q", want)
		}
	}
	if strings.Contains(flat, "gitignored per-machine") {
		t.Error("the configuring-the-jail skill still calls the local file gitignored")
	}
}

// An approval (`yolo allow`, `yolo approve`, `yolo config apply`) is the human's own answer, run
// directly in a host terminal (the jail briefing's "Approvals are not host-run"): no built-in
// skill hands one over as a `yolo host-run` line, and configuring-the-jail hands the allow a
// request outside the ceiling needs over as the bare command.
func TestNoBuiltinSkillRoutesAnApprovalThroughHostRun(t *testing.T) {
	routed := regexp.MustCompile("yolo host-run[^`\n]*--\\s+yolo\\s+(allow|approve|config\\s+apply)")
	err := fs.WalkDir(builtinskills.FS, ".", func(p string, d fs.DirEntry, werr error) error {
		if werr != nil || d.IsDir() {
			return werr
		}
		b, err := builtinskills.FS.ReadFile(p)
		if err != nil {
			return err
		}
		if m := routed.Find(b); m != nil {
			t.Errorf("%s routes an approval through host-run: %q", p, m)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	skill, _ := builtinskills.FS.ReadFile("configuring-the-jail/SKILL.md")
	flat := strings.Join(strings.Fields(string(skill)), " ")
	if !strings.Contains(flat, "`yolo allow <pack> on_request <kind>`, alone on its own line, to run directly in a host terminal") {
		t.Error("configuring-the-jail does not hand the out-of-ceiling allow over as the bare command to run directly on the host")
	}
}
