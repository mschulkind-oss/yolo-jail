package configmigrate

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"syscall"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
)

// commitFixture is a layout every kind of commit step touches: a user config that is a symlink
// into a dotfiles tree and includes an old file, and a workspace whose TOML file includes an old
// file (a respelled parent). It returns home, the workspace and the request.
func commitFixture(t *testing.T) (string, string, Request) {
	t.Helper()
	home := env(t)
	dir := filepath.Join(home, ".config", "yolo-jail")
	dots := filepath.Join(home, "dotfiles", "yolo")
	write(t, filepath.Join(dots, "config.jsonc"), `{"packages": ["just"], "include_if_found": ["overrides.jsonc"]}`+"\n")
	write(t, filepath.Join(dir, "overrides.jsonc"), `{"packages": ["jq"]}`+"\n")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../../dotfiles/yolo/config.jsonc", filepath.Join(dir, "config.jsonc")); err != nil {
		t.Fatal(err)
	}
	ws := realDir(t)
	// The workspace's TOML file is a link too, so a respelled parent that is a link is written
	// through to its target and stays a link (RC-D75); the local file is a regular respelled parent.
	write(t, filepath.Join(home, "dotfiles", "ws", "yolo-jail.toml"), "include_if_found = [\"extra.jsonc\"]\n")
	if err := os.Symlink(filepath.Join(home, "dotfiles", "ws", "yolo-jail.toml"), filepath.Join(ws, "yolo-jail.toml")); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(ws, "extra.jsonc"), `{"mise_tools": {"lua": "5.4.9"}}`+"\n")
	write(t, filepath.Join(ws, "yolo-jail.local.toml"), "include_if_found = [\"local.jsonc\"]\n")
	write(t, filepath.Join(ws, "local.jsonc"), `{"packages": ["htop"]}`+"\n")
	return home, ws, Request{UserConfigDir: dir, Workspace: ws}
}

// normalized is treeState over home and ws with each root spelled the same, so two fixtures
// compare.
func normalized(t *testing.T, home, ws string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for root, state := range map[string]map[string]string{"home": treeState(t, home), "ws": treeState(t, ws)} {
		for k, v := range state {
			v = strings.ReplaceAll(strings.ReplaceAll(v, home, "<home>"), ws, "<ws>")
			if strings.HasSuffix(k, ConfigChangesLogName) { // each line starts with its time
				v = regexp.MustCompile(`(?m)^\S+ `).ReplaceAllString(v, "<time> ")
			}
			out[root+"/"+k] = v
		}
	}
	return out
}

// The commit never restores and never rewrites an original: a kill after ANY step leaves a state
// that either still loads as before, or that the launch refuses naming `yolo config migrate`,
// which finishes the moves (Resume) to exactly the layout an uninterrupted run leaves.
func TestAKillAtEveryCommitStepRollsForward(t *testing.T) {
	var want map[string]string
	var steps int
	t.Run("uninterrupted", func(t *testing.T) {
		home, ws, req := commitFixture(t)
		dots := treeState(t, filepath.Join(home, "dotfiles"))
		p := plan(t, req)
		kinds := map[string]bool{}
		for _, s := range commitSteps(p.Targets) {
			kinds[s.Kind+map[bool]string{true: "+link"}[s.Text != ""]] = true
		}
		for _, k := range []string{stepPlace, stepBackup, stepBackup + "+link", stepReplace} {
			if !kinds[k] {
				t.Errorf("the fixture makes no %s step; it must reach every kind (%v)", k, kinds)
			}
		}
		if _, err := Apply(p, ApplyOptions{StopAfter: func(i int, _ string) bool { steps = i + 1; return false }}); err != nil {
			t.Fatal(err)
		}
		want = normalized(t, home, ws)
		// Only the respelled link's target, and its backup beside it, change in the dotfiles tree;
		// the renamed link's target is untouched, and the respelled link is still a link.
		got := treeState(t, filepath.Join(home, "dotfiles"))
		for k, v := range dots {
			if k != "ws/yolo-jail.toml" && got[k] != v {
				t.Errorf("the conversion changed %s in the dotfiles tree: %q, want %q", k, got[k], v)
			}
		}
		if got["ws/yolo-jail.toml"] != `include_if_found = ["extra.toml"]`+"\n" || got["ws/yolo-jail.toml.pre-migrate"] != dots["ws/yolo-jail.toml"] {
			t.Errorf("the linked respell was not written through to its target: %v", got)
		}
		if _, err := os.Readlink(filepath.Join(ws, "yolo-jail.toml")); err != nil {
			t.Errorf("the respelled workspace file is no longer a link: %v", err)
		}
	})
	if steps < 8 {
		t.Fatalf("the fixture makes %d commit steps; it must reach every kind", steps)
	}
	for n := 0; n < steps; n++ {
		t.Run("", func(t *testing.T) {
			home, ws, req := commitFixture(t)
			before := launchGateProblems(t, ws)
			p := plan(t, req)
			var stoppedAt string
			_, err := Apply(p, ApplyOptions{StopAfter: func(i int, name string) bool {
				if i == n {
					stoppedAt = name
					return true
				}
				return false
			}})
			if !errors.Is(err, ErrInterrupted) {
				t.Fatalf("Apply = %v, want it stopped after step %d", err, n)
			}
			journal := Interrupted(req)
			if journal == "" {
				t.Fatalf("killed after %q, and no journal says so", stoppedAt)
			}
			// The launch names the half-done state and its one step.
			problems := launchGateProblems(t, ws)
			named := false
			for _, e := range problems {
				if strings.Contains(e, "stopped part way") && strings.Contains(e, "`yolo config migrate`") {
					named = true
				}
			}
			if !named {
				t.Fatalf("killed after %q: the launch does not name the interrupted migration: %v (before: %v)", stoppedAt, problems, before)
			}
			if _, err := Resume(journal); err != nil {
				t.Fatalf("killed after %q: Resume: %v", stoppedAt, err)
			}
			if got := normalized(t, home, ws); !reflect.DeepEqual(got, want) {
				t.Fatalf("killed after %q and resumed:\ngot  %v\nwant %v", stoppedAt, got, want)
			}
			if problems := launchGateProblems(t, ws); len(problems) != len(before) {
				t.Fatalf("killed after %q and resumed, the launch says %v (before: %v)", stoppedAt, problems, before)
			}
		})
	}
}

// A kill before the journal (while staging) changes nothing a reader reads: the old layout loads
// as before, and the next run plans and applies over the staged leftovers.
func TestAKillWhileStagingLeavesTheOldLayout(t *testing.T) {
	home, ws, req := commitFixture(t)
	p := plan(t, req)
	for _, tg := range p.Targets {
		write(t, stagedPath(tg.New), "left by a killed run\n")
	}
	if Interrupted(req) != "" {
		t.Fatal("staged files alone read as an interrupted commit")
	}
	if problems := launchGateProblems(t, ws); len(problems) != 0 {
		t.Fatalf("the old layout no longer loads: %v", problems)
	}
	if _, err := Apply(plan(t, req), ApplyOptions{}); err != nil {
		t.Fatal(err)
	}
	for k := range normalized(t, home, ws) {
		if strings.HasSuffix(k, ".migrate-staged") {
			t.Errorf("a staged file outlived the migration: %s", k)
		}
	}
}

// MINOR 5 of the review of 825892281: a staged file a kill left before the journal is removed by
// the next discovery that may write (`yolo config migrate`, the launch's offer), not only by a
// later migrate of the same files; while a journal stands it is the migration's own and stays.
func TestStaleStagedFilesAreRemovedOnlyWithoutAJournal(t *testing.T) {
	_, _, req := commitFixture(t)
	p := plan(t, req)
	var staged []string
	for _, tg := range p.Targets {
		staged = append(staged, stagedPath(tg.New))
		write(t, stagedPath(tg.New), "left by a killed run\n")
	}
	journal := journalPathFor(req)
	write(t, journal, "{}\n")
	if got := RemoveStaleStaged(req); len(got) != 0 {
		t.Fatalf("staged files were removed while a journal stands: %v", got)
	}
	if err := os.Remove(journal); err != nil {
		t.Fatal(err)
	}
	got := RemoveStaleStaged(req)
	if len(got) != len(staged) {
		t.Errorf("removed %v, want every staged file %v", got, staged)
	}
	for _, s := range staged {
		if exists(s) {
			t.Errorf("%s outlived the cleanup", s)
		}
	}
}

// Staging writes nothing to git's ignore files: the staged names are transient, and the user's
// own .git/info/exclude is theirs (RC-D71).
func TestStagingWritesNoGitIgnoreFile(t *testing.T) {
	_, ws, req := commitFixture(t)
	if out, err := exec.Command("git", "init", "-q", ws).CombinedOutput(); err != nil {
		t.Skipf("no git here: %v %s", err, out)
	}
	exclude := filepath.Join(ws, ".git", "info", "exclude")
	before, _ := os.ReadFile(exclude)
	p := plan(t, req)
	if _, err := Apply(p, ApplyOptions{StopAfter: func(int, string) bool { return true }}); err == nil {
		t.Fatal("the seam did not stop the migration")
	}
	if after, _ := os.ReadFile(exclude); string(after) != string(before) {
		t.Errorf("staging wrote .git/info/exclude:\nbefore %q\nafter  %q", before, after)
	}
}

// A collision a kill left (config.toml beside config.jsonc) names the interrupted migration rather
// than asking the user to choose one by hand.
func TestTheCollisionAKillLeavesNamesTheInterruptedMigration(t *testing.T) {
	_, ws, req := commitFixture(t)
	p := plan(t, req)
	_, err := Apply(p, ApplyOptions{StopAfter: func(_ int, name string) bool {
		return strings.HasPrefix(name, "placing ") && strings.HasSuffix(name, filepath.Join(".config", "yolo-jail", "config.toml"))
	}})
	if !errors.Is(err, ErrInterrupted) {
		t.Fatalf("Apply = %v", err)
	}
	_, _, err = config.LoadConfigWithSources(ws, true, func(string) {})
	if err == nil || !strings.Contains(err.Error(), "stopped part way") || !strings.Contains(err.Error(), "`yolo config migrate`") {
		t.Fatalf("the collision does not name the interrupted migration: %v", err)
	}
}

// A kill inside a move (the hard link made, the old name not yet removed) is finished too, and a
// step run over its own result finds it made.
func TestAStepCutOffInsideIsFinished(t *testing.T) {
	dir := realDir(t)
	from, to := filepath.Join(dir, "a.jsonc"), filepath.Join(dir, "a.jsonc.pre-migrate")
	write(t, from, "old\n")
	if err := os.Link(from, to); err != nil {
		t.Fatal(err)
	}
	s := commitStep{Kind: stepBackup, From: from, To: to, Hash: hashOf([]byte("old\n"))}
	for i := 0; i < 2; i++ {
		if err := s.do(); err != nil {
			t.Fatalf("run %d: %v", i, err)
		}
	}
	if exists(from) || readFile(t, to) != "old\n" {
		t.Fatalf("backup not finished: from exists %v", exists(from))
	}

	staged, dest := filepath.Join(dir, ".b.toml.migrate-staged"), filepath.Join(dir, "b.toml")
	write(t, staged, "new\n")
	if err := os.Link(staged, dest); err != nil {
		t.Fatal(err)
	}
	p := commitStep{Kind: stepPlace, From: staged, To: dest, Hash: hashOf([]byte("new\n"))}
	for i := 0; i < 2; i++ {
		if err := p.do(); err != nil {
			t.Fatalf("place run %d: %v", i, err)
		}
	}
	if exists(staged) || readFile(t, dest) != "new\n" {
		t.Fatal("place not finished")
	}

	// A link moved part way (its backup made, the old name not yet removed) is finished, and a
	// link whose text changed since the plan is refused, never moved.
	link, kept := filepath.Join(dir, "l.jsonc"), filepath.Join(dir, "l.jsonc.pre-migrate")
	for _, name := range []string{link, kept} {
		if err := os.Symlink("../elsewhere/l.jsonc", name); err != nil {
			t.Fatal(err)
		}
	}
	l := commitStep{Kind: stepBackup, From: link, To: kept, Text: "../elsewhere/l.jsonc"}
	for i := 0; i < 2; i++ {
		if err := l.do(); err != nil {
			t.Fatalf("link move run %d: %v", i, err)
		}
	}
	if text, err := os.Readlink(kept); exists(link) || err != nil || text != "../elsewhere/l.jsonc" {
		t.Fatalf("link move not finished: old name exists %v, backup %q (%v)", exists(link), text, err)
	}
	if err := os.Symlink("../elsewhere/other.jsonc", filepath.Join(dir, "m.jsonc")); err != nil {
		t.Fatal(err)
	}
	m := commitStep{Kind: stepBackup, From: filepath.Join(dir, "m.jsonc"), To: filepath.Join(dir, "m.jsonc.pre-migrate"), Text: "../elsewhere/m.jsonc"}
	if err := m.do(); err == nil || exists(filepath.Join(dir, "m.jsonc.pre-migrate")) {
		t.Fatalf("a link repointed since the plan was moved: %v", err)
	}

	// A file changed since the plan is refused, never moved.
	write(t, filepath.Join(dir, "c.jsonc"), "edited\n")
	c := commitStep{Kind: stepBackup, From: filepath.Join(dir, "c.jsonc"), To: filepath.Join(dir, "c.jsonc.pre-migrate"), Hash: hashOf([]byte("old\n"))}
	if err := c.do(); err == nil || !strings.Contains(err.Error(), "changed since") {
		t.Fatalf("a changed original was moved: %v", err)
	}
}

func TestCrossDeviceBackupAndReplaceFallback(t *testing.T) {
	ws := realDir(t)
	backupDir := filepath.Join(ws, ".yolo", "pre-migrate")
	if err := os.MkdirAll(backupDir, 0o755); err != nil {
		t.Fatal(err)
	}

	origLink := osLink
	osLink = func(oldname, newname string) error {
		if filepath.Dir(oldname) != filepath.Dir(newname) {
			return &os.LinkError{Op: "link", Old: oldname, New: newname, Err: syscall.EXDEV}
		}
		return origLink(oldname, newname)
	}
	t.Cleanup(func() { osLink = origLink })

	// stepBackup across filesystems: copies atomically to .yolo/pre-migrate and removes original.
	from := filepath.Join(ws, "yolo-jail.jsonc")
	backup := filepath.Join(backupDir, "yolo-jail.jsonc.pre-migrate")
	write(t, from, "{\"packages\":[\"jq\"]}\n")
	if err := os.Chmod(from, 0o640); err != nil {
		t.Fatal(err)
	}
	s := commitStep{Kind: stepBackup, From: from, To: backup, Hash: hashOf([]byte("{\"packages\":[\"jq\"]}\n"))}
	if err := s.do(); err != nil {
		t.Fatalf("stepBackup EXDEV fallback failed: %v", err)
	}
	if exists(from) || readFile(t, backup) != "{\"packages\":[\"jq\"]}\n" {
		t.Fatalf("stepBackup EXDEV result: fromExists=%v backup=%q", exists(from), readFile(t, backup))
	}
	if info, err := os.Stat(backup); err != nil || info.Mode().Perm() != 0o640 {
		t.Fatalf("backup mode = %v (%v), want 0640", info.Mode().Perm(), err)
	}

	// No-replace guarantee still holds on EXDEV when backup already exists.
	other := filepath.Join(ws, "other.jsonc")
	write(t, other, "other\n")
	if err := renameNoReplace(other, backup); !errors.Is(err, os.ErrExist) {
		t.Fatalf("renameNoReplace over existing backup = %v, want ErrExist", err)
	}
	if !exists(other) {
		t.Fatal("other.jsonc was removed despite failed no-replace link")
	}

	// stepReplace across filesystems: backs up existing target into .yolo/pre-migrate and renames staged file.
	target := filepath.Join(ws, "yolo-jail.toml")
	staged := filepath.Join(ws, ".yolo-jail.toml.migrate-staged")
	replaceBackup := filepath.Join(backupDir, "yolo-jail.toml.pre-migrate")
	write(t, target, "old = true\n")
	write(t, staged, "new = true\n")
	r := commitStep{
		Kind:    stepReplace,
		From:    staged,
		To:      target,
		Backup:  replaceBackup,
		Hash:    hashOf([]byte("new = true\n")),
		OldHash: hashOf([]byte("old = true\n")),
	}
	if err := r.do(); err != nil {
		t.Fatalf("stepReplace EXDEV fallback failed: %v", err)
	}
	if exists(staged) || readFile(t, target) != "new = true\n" || readFile(t, replaceBackup) != "old = true\n" {
		t.Fatalf("stepReplace EXDEV result: stagedExists=%v target=%q backup=%q", exists(staged), readFile(t, target), readFile(t, replaceBackup))
	}
}
