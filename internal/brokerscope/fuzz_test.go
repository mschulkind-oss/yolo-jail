package brokerscope

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const fuzzOutsideURL = "https://outside.example/leak/repo"

// fuzzEntry is one slot of the bounded .git tree: its path under the workspace, and whether
// it is a directory.
type fuzzEntry struct {
	rel string
	dir bool
}

// The tree is at most 8 entries (it has 7): a checkout's .git and its config, a worktree's
// gitdir with its two pointer files, and a common directory with its worktrees/ and config.
var fuzzLayout = [...]fuzzEntry{
	{".git", true},
	{".git/config", false},
	{"c/worktrees", true},
	{"c/worktrees/g", true},
	{"c/worktrees/g/gitdir", false},
	{"c/worktrees/g/commondir", false},
	{"c/config", false},
}

// FuzzReadRemotes builds a bounded .git tree under a fresh workspace each iteration and reads
// it with ReadAllRemotes and worktreeConfig. Each entry is absent, real, or a symlink into an
// "outside" tree that a followed link would make the reader trust (its own gitdir and
// commondir pointers, and a config naming fuzzOutsideURL). The reader must follow no symlink:
// no remote from outside, and any config path it names must sit inside the workspace with no
// symlinked component, under its common directory.
func FuzzReadRemotes(f *testing.F) {
	cfg := "[remote \"origin\"]\n\turl = git@github.com:o/r.git\n"
	wt := "gitdir: @WS@/c/worktrees/g\n"
	for _, s := range []struct {
		kinds                         []byte
		gitFile, back, common, config string
	}{
		{[]byte{1, 1, 0, 0, 0, 0, 0}, "", "", "", cfg},
		{[]byte{2, 0, 0, 0, 0, 0, 0}, "", "", "", cfg},
		{[]byte{1, 2, 0, 0, 0, 0, 0}, "", "", "", cfg},
		{[]byte{3, 0, 1, 1, 1, 1, 1}, wt, "@WS@/.git\n", "../..\n", cfg},
		{[]byte{3, 0, 1, 2, 1, 1, 1}, wt, "@WS@/.git\n", "../..\n", cfg},
		{[]byte{3, 0, 1, 1, 2, 1, 1}, wt, "@WS@/.git\n", "../..\n", cfg},
		{[]byte{3, 0, 1, 1, 1, 2, 1}, wt, "@WS@/.git\n", "../..\n", cfg},
		{[]byte{3, 0, 1, 1, 1, 1, 2}, wt, "@WS@/.git\n", "../..\n", cfg},
		{[]byte{3, 0, 2, 1, 1, 1, 1}, wt, "@WS@/.git\n", "../..\n", cfg},
		{[]byte{3, 0, 1, 1, 1, 1, 1}, wt, "@WS@/.git\n", "@OUT@\n", cfg},
		{[]byte{3, 0, 1, 1, 1, 1, 1}, "gitdir: @OUT@/g\n", "@WS@/.git\n", "../..\n", cfg},
		{[]byte{3, 0, 1, 1, 1, 1, 1}, wt, "@WS@/.git\n", "../../..\n", cfg},
	} {
		f.Add(s.kinds, s.gitFile, s.back, s.common, s.config)
	}
	f.Fuzz(func(t *testing.T, kinds []byte, gitFile, back, common, config string) {
		root, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		ws := filepath.Join(root, "ws")
		out := filepath.Join(root, "outside")
		if err := os.MkdirAll(filepath.Join(ws), 0o755); err != nil {
			t.Fatal(err)
		}
		// The outside tree: a workspace-shaped git dir whose pointers all agree with each other.
		mustWrite(t, filepath.Join(out, "dir", "config"), "[remote \"x\"]\n\turl = "+fuzzOutsideURL+"\n")
		mustWrite(t, filepath.Join(out, "dir", "gitdir"), filepath.Join(ws, ".git")+"\n")
		mustWrite(t, filepath.Join(out, "dir", "commondir"), "..\n")
		mustWrite(t, filepath.Join(out, "config"), "[remote \"x\"]\n\turl = "+fuzzOutsideURL+"\n")
		subst := strings.NewReplacer("@WS@", ws, "@OUT@", out)

		kind := func(i int) byte {
			if i < len(kinds) {
				return kinds[i] % 4
			}
			return 0
		}
		content := map[string]string{".git": gitFile, ".git/config": config,
			"c/worktrees/g/gitdir": back, "c/worktrees/g/commondir": common, "c/config": config}
		for i, e := range fuzzLayout {
			p := filepath.Join(ws, e.rel)
			switch k := kind(i); {
			case k == 0 || (k == 3 && i != 0):
				continue
			case i == 1 && kind(0) != 1:
				continue // .git/config needs a real .git directory to sit in
			case k == 2:
				target := filepath.Join(out, "config")
				if e.dir {
					target = filepath.Join(out, "dir")
				}
				if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(target, p); err != nil {
					t.Skip(err)
				}
			case e.dir && !(i == 0 && k == 3):
				if err := os.MkdirAll(p, 0o755); err != nil {
					t.Skip(err)
				}
			default:
				// A regular file; entry 0 as a file is a worktree pointer.
				if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
					t.Skip(err)
				}
				if err := os.WriteFile(p, []byte(subst.Replace(content[e.rel])), 0o644); err != nil {
					t.Skip(err)
				}
			}
		}

		check := func(who, cfgPath string, finalLinkOK bool, remotes []Remote) {
			for _, rm := range remotes {
				if strings.Contains(rm.Repo, "outside.example") {
					t.Fatalf("%s read a remote %q from outside the workspace", who, rm.Repo)
				}
			}
			if cfgPath == "" {
				return
			}
			rel, err := filepath.Rel(root, cfgPath)
			if err != nil || rel == "." || strings.HasPrefix(rel, "..") || strings.HasPrefix(rel, "outside") {
				t.Fatalf("%s named %q, outside the workspace tree", who, cfgPath)
			}
			// No directory on the named path, from the tree's root down, is a symlink. The
			// config file itself may be one only when the read says it was not followed (a Problem).
			cur := root
			parts := strings.Split(rel, string(filepath.Separator))
			for i, part := range parts {
				cur = filepath.Join(cur, part)
				if fi, err := os.Lstat(cur); err == nil && fi.Mode()&os.ModeSymlink != 0 {
					if i == len(parts)-1 && finalLinkOK {
						continue
					}
					t.Fatalf("%s named %q, which goes through the symlink %q", who, cfgPath, cur)
				}
			}
			if filepath.Base(cfgPath) != "config" {
				t.Fatalf("%s named %q, not a config file", who, cfgPath)
			}
		}

		r := ReadAllRemotes(ws)
		check("ReadAllRemotes", r.GitConfig, r.Problem != "", r.Remotes)

		dotGit := filepath.Join(ws, ".git")
		if fi, err := os.Lstat(dotGit); err == nil && fi.Mode().IsRegular() {
			cfgPath, _ := worktreeConfig(dotGit)
			// worktreeConfig only names the file; readCapped refuses a link there (ReadAllRemotes above).
			check("worktreeConfig", cfgPath, true, nil)
			if cfgPath != "" {
				// The config is C/config for a common directory C whose worktrees/ holds the
				// worktree's gitdir.
				c := filepath.Dir(cfgPath)
				line, err := readSmallRegular(dotGit)
				if err != nil {
					t.Fatalf("worktreeConfig accepted %q that cannot be read: %v", dotGit, err)
				}
				g := filepath.Clean(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "gitdir:")))
				if !filepath.IsAbs(g) {
					g = filepath.Join(ws, g)
				}
				if filepath.Dir(g) != filepath.Join(c, "worktrees") {
					t.Fatalf("worktreeConfig named %q although its gitdir %q is not under %q", cfgPath, g, filepath.Join(c, "worktrees"))
				}
			}
		}
	})
}

func mustWrite(t *testing.T, path, s string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}
