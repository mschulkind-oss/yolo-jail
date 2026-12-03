package packstage

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// FuzzPackStageSymlink checks targetInsideRoot against links a pack could carry (FZ-D2): a
// dangling link and a link whose target is outside the pack root never pass, and a link that
// passes really resolves inside the root. It also fuzzes Matches lexically: no filter may panic,
// and an exclude glob naming the path itself always removes it. Run for longer than the seed
// corpus with
//
//	go test -run XXX -fuzz FuzzPackStageSymlink -fuzztime 30s ./internal/packstage/
func FuzzPackStageSymlink(f *testing.F) {
	f.Add("in/target", "link", "in/target", "skills/*", "skills/a")
	f.Add("in/target", "link", "OUT/secret", "*", "a/b")
	f.Add("in/target", "link", "../outside/secret", "[", "x")
	f.Add("in/target", "link", "missing", "a/**", "a/b/c")
	f.Add("in/target", "link", "link", "", "")
	f.Add("in/d/f", "d2/link", "../in/d", "d", "d/f")
	f.Fuzz(func(t *testing.T, file, link, target, glob, rel string) {
		base, err := os.MkdirTemp("", "fuzz-packstage-*")
		if err != nil {
			t.Fatal(err)
		}
		defer os.RemoveAll(base)
		if base, err = filepath.EvalSymlinks(base); err != nil {
			t.Fatal(err)
		}
		root, outside := filepath.Join(base, "root"), filepath.Join(base, "outside")
		if err := os.MkdirAll(root, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(outside, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(outside, "secret"), []byte("s"), 0o644); err != nil {
			t.Fatal(err)
		}
		clean := func(s string) bool {
			return s != "" && !strings.ContainsRune(s, 0) && !filepath.IsAbs(s) &&
				!strings.Contains("/"+filepath.ToSlash(s)+"/", "/../") && !strings.HasSuffix(s, "/")
		}
		if clean(file) {
			p := filepath.Join(root, file)
			if os.MkdirAll(filepath.Dir(p), 0o755) == nil {
				_ = os.WriteFile(p, []byte("x"), 0o644)
			}
		}
		if clean(link) {
			p := filepath.Join(root, link)
			if os.MkdirAll(filepath.Dir(p), 0o755) == nil {
				tgt := strings.ReplaceAll(target, "OUT", outside)
				if os.Symlink(tgt, p) == nil {
					ok, err := targetInsideRoot(root, p)
					real, rerr := filepath.EvalSymlinks(p)
					switch {
					case rerr != nil:
						if ok {
							t.Fatalf("dangling link %q -> %q passed", link, tgt)
						}
					case !strings.HasPrefix(real+"/", root+"/"):
						if ok && err == nil {
							t.Fatalf("link %q -> %q resolves to %q outside the root but passed", link, tgt, real)
						}
					default:
						if err == nil && !ok {
							t.Fatalf("link %q -> %q resolves inside the root (%q) but was refused", link, tgt, real)
						}
					}
				}
			}
		}

		got := Matches(rel, []string{glob}, nil)
		if got != Matches(rel, []string{glob}, nil) {
			t.Fatal("Matches is not deterministic")
		}
		if glob != "" && strings.Trim(glob, "/") == rel && rel != "" && !strings.ContainsAny(rel, `*?[\`) {
			if Matches(rel, nil, []string{glob}) {
				t.Fatalf("exclude %q did not remove %q", glob, rel)
			}
		}
	})
}
