package stores

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packworktree"
	"github.com/mschulkind-oss/yolo-jail/internal/richtext"
)

// claudeDecl is the one declaration the shipped claude pack makes.
func claudeDecl(string) []packworktree.PackRoots {
	return []packworktree.PackRoots{{Pack: "claude", Roots: []packdecl.WorktreeRoot{
		{Path: ".claude/worktrees", Pattern: "agent-*", Label: "Claude agent worktrees"},
	}}}
}

// pwWorkspace is a git-shaped workspace with the given agent worktree directories under
// .claude/worktrees, each holding one 100-byte file.
func pwWorkspace(t *testing.T, names ...string) string {
	t.Helper()
	ws := t.TempDir()
	if err := os.MkdirAll(filepath.Join(ws, ".git", "worktrees"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, n := range names {
		writeTestFile(t, filepath.Join(ws, ".claude", "worktrees", n, "f.txt"), 100)
	}
	return ws
}

func writeTestFile(t *testing.T, path string, size int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, make([]byte, size), 0o644); err != nil {
		t.Fatal(err)
	}
}

func pwOptions(t *testing.T, ws string) Options {
	t.Helper()
	o, _ := testOptions(t)
	o.Workspace = ws
	o.PackWorktreeRoots = claudeDecl
	return o
}

func pwRows(rep Report) []Store {
	var out []Store
	for _, s := range rep.Stores {
		if s.Section == SectionPackWorktrees {
			out = append(out, s)
		}
	}
	return out
}

func TestPackWorktreeRowIsAdvisoryAndMeasuresMatchedChildren(t *testing.T) {
	ws := pwWorkspace(t, "agent-a", "agent-b")
	writeTestFile(t, filepath.Join(ws, ".claude", "worktrees", "keepme", "big.bin"), 9000)
	rep := Inventory(pwOptions(t, ws))
	rows := pwRows(rep)
	if len(rows) != 1 {
		t.Fatalf("got %d pack-worktree rows, want 1: %+v", len(rows), rows)
	}
	s := rows[0]
	if s.Verdict != VerdictNotOurs {
		t.Fatalf("Verdict = %q, want %q", s.Verdict, VerdictNotOurs)
	}
	if s.Bytes != 200 || s.Count != 2 || s.CountLabel != "worktrees" || s.Sizing != SizingMeasured {
		t.Fatalf("row = %+v, want 200 bytes over 2 worktrees, measured", s)
	}
	if s.Reclaimer.Func != "" {
		t.Fatalf("Reclaimer.Func = %q, want empty: yolo never reclaims these", s.Reclaimer.Func)
	}
	if !strings.Contains(s.Reclaimer.Detail, "advisory") || !strings.Contains(s.Reclaimer.Detail, "claude") {
		t.Fatalf("Reclaimer.Detail = %q, want advisory guidance naming the pack", s.Reclaimer.Detail)
	}
	if !strings.Contains(s.Note, "oldest idle") {
		t.Fatalf("Note = %q, want the oldest idle age", s.Note)
	}
}

func TestPackWorktreeOmitsAbsentAndEmptyRoots(t *testing.T) {
	ws := t.TempDir() // no .git, no .claude at all
	if rows := pwRows(Inventory(pwOptions(t, ws))); len(rows) != 0 {
		t.Fatalf("absent root produced rows: %+v", rows)
	}
	empty := pwWorkspace(t) // .claude/worktrees never created
	if rows := pwRows(Inventory(pwOptions(t, empty))); len(rows) != 0 {
		t.Fatalf("empty workspace produced rows: %+v", rows)
	}
	// A root holding only non-matching siblings is also empty.
	sibling := pwWorkspace(t)
	writeTestFile(t, filepath.Join(sibling, ".claude", "worktrees", "scratch", "f.txt"), 10)
	if rows := pwRows(Inventory(pwOptions(t, sibling))); len(rows) != 0 {
		t.Fatalf("non-matching siblings produced rows: %+v", rows)
	}
}

func TestPackWorktreeSymlinkRefusalIsUnknownNotZero(t *testing.T) {
	ws := pwWorkspace(t)
	outside := t.TempDir()
	writeTestFile(t, filepath.Join(outside, "f.txt"), 5000)
	if err := os.MkdirAll(filepath.Join(ws, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(ws, ".claude", "worktrees")); err != nil {
		t.Fatal(err)
	}
	rows := pwRows(Inventory(pwOptions(t, ws)))
	if len(rows) != 1 {
		t.Fatalf("a refused root must still get a row: %+v", rows)
	}
	if rows[0].Sizing != SizingUnknown || rows[0].Bytes != 0 || rows[0].Reason == "" {
		t.Fatalf("refused root row = %+v, want unknown sizing with a reason", rows[0])
	}
}

func TestPackWorktreeNonGitNoteSaysRegistrationsUnverified(t *testing.T) {
	ws := t.TempDir()
	writeTestFile(t, filepath.Join(ws, ".claude", "worktrees", "agent-a", "f.txt"), 10)
	rows := pwRows(Inventory(pwOptions(t, ws)))
	if len(rows) != 1 || !strings.Contains(rows[0].Note, "not a git repository; registrations not verified") {
		t.Fatalf("non-git note missing: %+v", rows)
	}
}

func TestPackWorktreeSectionRendersAfterDurableAndIsNotReclaimable(t *testing.T) {
	// A synthetic report holding one durable row and one pack-worktree row, so the order is
	// asserted against both headings being printed.
	var b strings.Builder
	o := Options{Out: &b, Now: func() time.Time { return time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC) }}
	fillDefaults(&o)
	rep := Report{Stores: []Store{
		{Key: "durable.x", Section: SectionDurable, Name: "ws/.yolo/durable", Path: "/ws/.yolo/durable",
			Sizing: SizingMeasured, Bytes: 5, Verdict: VerdictHuman,
			Reclaimer: Reclaimer{Detail: "the user's work"}},
		{Key: "pack-worktrees.x", Section: SectionPackWorktrees, Name: "ws/.claude/worktrees",
			Path: "/ws/.claude/worktrees", Sizing: SizingMeasured, Bytes: 100, Count: 1, CountLabel: "worktrees",
			Verdict: VerdictNotOurs, Reclaimer: Reclaimer{Detail: "advisory"},
			Note: "workspace /ws; not yolo's bytes"},
	}}
	renderText(rep, o)
	out := b.String()

	durable := strings.Index(out, SectionDurable)
	pack := strings.Index(out, SectionPackWorktrees)
	reclaims := strings.Index(out, "What nothing reclaims")
	if durable < 0 || pack < 0 || reclaims < 0 {
		t.Fatalf("missing a heading (durable %d, pack %d, reclaims %d):\n%s", durable, pack, reclaims, out)
	}
	if pack < durable {
		t.Fatalf("pack-worktree section printed before the durable section:\n%s", out)
	}
	if strings.Contains(out[reclaims:], "ws/.claude/worktrees") {
		t.Fatalf("a not-yolo's row is listed under 'What nothing reclaims':\n%s", out[reclaims:])
	}
}

func TestPackWorktreeMarkupInNamesIsEscaped(t *testing.T) {
	// A child directory name is workspace-controlled and reaches the note line as markup.
	const hostile = "agent-[bold]x"
	ws := pwWorkspace(t, hostile)
	rows := pwRows(Inventory(pwOptions(t, ws)))
	if len(rows) != 1 {
		t.Fatalf("got %d rows, want 1", len(rows))
	}
	note := rows[0].Note
	// Sanity: the raw spelling really does restyle, so the next check can fail.
	if !strings.Contains(richtext.Render("[bold]x", true), "\x1b[1m") {
		t.Fatal("the raw [bold] tag no longer restyles: this check has no baseline")
	}
	if strings.Contains(richtext.Render(note, true), "\x1b[1m") {
		t.Fatalf("a worktree directory name with markup restyled the note: %q", note)
	}
	if !strings.Contains(note, "bold]x") {
		t.Fatalf("escaping must keep the directory name readable in the note, got %q", note)
	}
}

func TestPackWorktreeJSONCarriesVerdictAndSection(t *testing.T) {
	ws := pwWorkspace(t, "agent-a")
	rep := Inventory(pwOptions(t, ws))
	b, err := json.Marshal(rep)
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, want := range []string{`"section":"` + SectionPackWorktrees + `"`, `"verdict":"not yolo's"`} {
		if !strings.Contains(s, want) {
			t.Fatalf("JSON lacks %s", want)
		}
	}
}

func TestPackWorktreeAgeFromRegistrationIsCarried(t *testing.T) {
	ws := pwWorkspace(t, "agent-a")
	admin := filepath.Join(ws, ".git", "worktrees", "agent-a")
	writeTestFile(t, filepath.Join(admin, "HEAD"), 0)
	if err := os.WriteFile(filepath.Join(admin, "gitdir"), []byte(filepath.Join(ws, ".claude", "worktrees", "agent-a", ".git")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	old := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(filepath.Join(admin, "HEAD"), old, old); err != nil {
		t.Fatal(err)
	}
	o := pwOptions(t, ws)
	o.Now = func() time.Time { return time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC) }
	rows := pwRows(Inventory(o))
	if len(rows) != 1 || !strings.Contains(rows[0].Note, "oldest idle") || strings.Contains(rows[0].Note, "(dir mtime)") {
		t.Fatalf("registered worktree note should age from its admin entry: %+v", rows)
	}
}

// A root whose only matched entry is a symlink measured nothing. It must read as unknown with a
// reason, never as a measured 0 B.
func TestPackWorktreeSymlinkOnlyMatchIsUnknownNotZero(t *testing.T) {
	ws := pwWorkspace(t)
	outside := t.TempDir()
	writeTestFile(t, filepath.Join(outside, "f.txt"), 5000)
	if err := os.MkdirAll(filepath.Join(ws, ".claude", "worktrees"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(ws, ".claude", "worktrees", "agent-link")); err != nil {
		t.Fatal(err)
	}
	rows := pwRows(Inventory(pwOptions(t, ws)))
	if len(rows) != 1 {
		t.Fatalf("got %d rows, want 1: %+v", len(rows), rows)
	}
	s := rows[0]
	if s.Sizing != SizingUnknown || s.Bytes != 0 || s.Reason == "" {
		t.Fatalf("row = %+v, want unknown sizing with a reason", s)
	}
}

// A matched entry that could not be opened measures nothing, so the row is unknown.
func TestPackWorktreeNothingMeasuredIsUnknown(t *testing.T) {
	sc := packworktree.Scan{
		Root:       packworktree.ResolvedRoot{Path: ".claude/worktrees", Pattern: "agent-*", Packs: []string{"claude"}},
		Children:   []packworktree.Child{{Name: "agent-a"}},
		Unreadable: 1,
		Partial:    true,
	}
	s := packWorktreeStore("/ws", sc, pwOptions(t, t.TempDir()))
	if s.Sizing != SizingUnknown || s.Reason == "" {
		t.Fatalf("row = %+v, want unknown sizing with a reason when nothing was measured", s)
	}
}

// With no PackWorktreeRoots injected, the production default must find the shipped claude
// declaration. Every other test injects one, so this is the only check the default is wired.
func TestPackWorktreeDefaultProviderFindsShippedClaudeRoot(t *testing.T) {
	ws := pwWorkspace(t, "agent-a")
	o, _ := testOptions(t)
	o.Workspace = ws
	o.PackWorktreeRoots = nil
	rows := pwRows(Inventory(o))
	if len(rows) != 1 || rows[0].Count != 1 {
		t.Fatalf("default provider rows = %+v, want one row for the shipped claude root", rows)
	}
}
