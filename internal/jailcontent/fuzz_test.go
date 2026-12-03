package jailcontent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// FuzzConfinedTreeLexical drives the two pure steps of the confined tree, underSpelling and
// excluded, with no filesystem access (FZ-D2). An absolute link target is accepted only when it
// names the root or sits under one of its spellings, and a real path is refused exactly when it is
// .git, .yolo or a per-side directory or below one. Run for longer than the seed corpus with
//
//	go test -run XXX -fuzz FuzzConfinedTreeLexical -fuzztime 30s ./internal/jailcontent/
func FuzzConfinedTreeLexical(f *testing.F) {
	for _, s := range [][3]string{
		{"/work/space", "/work/space/a/b", "a/b"},
		{"/work/space", "/work/space", ".git/x"},
		{"/work/space", "/work/spacex/a", ".yolo"},
		{"/work/space", "/work/space/../etc", ".gitx"},
		{"/work/space/", "/work//space/a", "skills/x/y"},
		{"/", "/etc/passwd", "skills"},
		{"/work/space", "relative/a", "a\x00b"},
		{"/work/space", "/work/space/.git/config", ".git"},
	} {
		f.Add(s[0], s[1], s[2])
	}
	f.Fuzz(func(t *testing.T, spelling, abs, real string) {
		tree := &confinedTree{perSide: []string{"skills/x", ".config/side"}}
		if spelling != "" && filepath.IsAbs(spelling) {
			tree.spellings = []string{filepath.Clean(spelling)}
		}

		inside, ok := tree.underSpelling(abs)
		if ok {
			if len(tree.spellings) == 0 {
				t.Fatalf("underSpelling accepted %q with no spelling", abs)
			}
			s := tree.spellings[0]
			prefix := s
			if !strings.HasSuffix(prefix, "/") {
				prefix += "/"
			}
			switch {
			case abs == s:
				if inside != "." {
					t.Fatalf("root spelling %q mapped to %q", abs, inside)
				}
			case strings.HasPrefix(abs, prefix):
				if inside != abs[len(prefix):] {
					t.Fatalf("%q under %q mapped to %q", abs, s, inside)
				}
			default:
				t.Fatalf("underSpelling accepted %q outside %q", abs, s)
			}
		} else if inside != "" {
			t.Fatalf("underSpelling refused %q but returned %q", abs, inside)
		}

		why := tree.excluded(real)
		first := strings.SplitN(real, "/", 2)[0]
		want := real != "." && (first == ".git" || first == ".yolo" ||
			real == "skills/x" || strings.HasPrefix(real, "skills/x/") ||
			real == ".config/side" || strings.HasPrefix(real, ".config/side/"))
		if want != (why != "") {
			t.Fatalf("excluded(%q) = %q, want refusal %v", real, why, want)
		}
	})
}

// FuzzConfinedTreeResolve builds at most eight entries under a root, beside an outside directory
// holding a secret, and checks that resolve and resolveEntry never return a real path outside the
// root or inside .git, .yolo or a per-side directory, and report an outside target as an escape
// without reading it (FZ-D2). The outside directory is mode 0, so any read of it would surface as
// unreadable rather than as an escape. The tree is removed at the end of every iteration.
func FuzzConfinedTreeResolve(f *testing.F) {
	f.Add("a\x00l:b:OUT/secret\x00d:c", "b")
	f.Add("l:a:../outside\x00l:b:a", "b/secret")
	f.Add("l:a:b\x00l:b:a", "a")
	f.Add("d:.git\x00f:.git/x\x00l:g:.git/x", "g")
	f.Add("d:skills\x00d:skills/x\x00l:s:skills/x", "s")
	f.Add("d:d\x00l:d/up:..\x00", "d/up/../../etc")
	f.Add("l:a:/ROOT/b\x00d:b", "a")
	f.Add("l:y:.yolo\x00d:.yolo", "y")
	f.Fuzz(func(t *testing.T, spec, probe string) {
		base, err := os.MkdirTemp("", "fuzz-confined-*")
		if err != nil {
			t.Fatal(err)
		}
		defer func() {
			_ = os.Chmod(filepath.Join(base, "outside"), 0o755)
			_ = os.RemoveAll(base)
		}()
		base, err = filepath.EvalSymlinks(base)
		if err != nil {
			t.Fatal(err)
		}
		root, outside := filepath.Join(base, "root"), filepath.Join(base, "outside")
		for _, d := range []string{root, outside} {
			if err := os.Mkdir(d, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(outside, "secret"), []byte("s"), 0o644); err != nil {
			t.Fatal(err)
		}
		var names []string
		for i, e := range strings.Split(spec, "\x00") {
			if i >= 8 {
				break
			}
			kind, rest, _ := strings.Cut(e, ":")
			name, target, _ := strings.Cut(rest, ":")
			if kind == "f" || kind == "d" {
				name = rest
			}
			if name == "" || strings.ContainsRune(name, 0) || filepath.IsAbs(name) || escapesLexically(name) {
				continue
			}
			p := filepath.Join(root, name)
			target = strings.ReplaceAll(strings.ReplaceAll(target, "OUT", outside), "ROOT", root)
			switch kind {
			case "d":
				_ = os.MkdirAll(p, 0o755)
			case "f":
				_ = os.MkdirAll(filepath.Dir(p), 0o755)
				_ = os.WriteFile(p, []byte("x"), 0o644)
			case "l":
				_ = os.MkdirAll(filepath.Dir(p), 0o755)
				_ = os.Symlink(target, p)
			default:
				continue
			}
			names = append(names, name)
		}
		if err := os.Chmod(outside, 0); err != nil {
			t.Fatal(err)
		}
		tree, err := openConfinedTree(&WorkspaceSkills{Root: root, PerSide: []string{"skills/x"}})
		if err != nil {
			t.Fatal(err)
		}
		defer tree.close()

		for _, rel := range append(names, probe) {
			real, res, err := tree.resolve(rel)
			if res == resolvedUnreadable && strings.Contains(errnoText(err), "denied") {
				t.Fatalf("resolve(%q) read the outside directory: %v", rel, err)
			}
			if res == resolvedOK {
				checkInside(t, root, rel, real)
			}
			real, reason := tree.resolveEntry(rel)
			if reason == "" && real != "" {
				checkInside(t, root, rel, real)
				if why := tree.excluded(real); why != "" {
					t.Fatalf("resolveEntry(%q) = %q, an excluded path: %s", rel, real, why)
				}
				first := strings.SplitN(real, "/", 2)[0]
				if first == ".git" || first == ".yolo" || real == "skills/x" || strings.HasPrefix(real, "skills/x/") {
					t.Fatalf("resolveEntry(%q) returned %q inside an excluded directory", rel, real)
				}
			}
		}
	})
}

func escapesLexically(name string) bool {
	for _, c := range strings.Split(filepath.ToSlash(name), "/") {
		if c == ".." {
			return true
		}
	}
	return false
}

// checkInside fails when real is not a clean root-relative path that, on disk, stays in root.
func checkInside(t *testing.T, root, rel, real string) {
	t.Helper()
	if filepath.IsAbs(real) || real == ".." || strings.HasPrefix(real, "../") || strings.Contains(real, "/../") {
		t.Fatalf("resolve(%q) returned %q, outside the root", rel, real)
	}
	got, err := filepath.EvalSymlinks(filepath.Join(root, filepath.FromSlash(real)))
	if err != nil {
		return
	}
	if got != root && !strings.HasPrefix(got, root+string(filepath.Separator)) {
		t.Fatalf("resolve(%q) returned %q, which is really %q, outside %q", rel, real, got, root)
	}
}
